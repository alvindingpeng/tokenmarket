package pluginhost

import (
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	DefaultMarketURL       = "https://raw.githubusercontent.com/magpie-community/plugins/main/registry.json"
	DefaultTaggedMarketURL = "https://raw.githubusercontent.com/magpie-community/plugins/dist/tagged.json"
	marketCacheTTL         = 10 * time.Minute
	marketFetchMaxSize     = 4 << 20  // 4 MiB for registry.json
	taggedFetchMaxSize     = 32 << 20 // 32 MiB for dist/tagged.json (~12 MiB raw with inline icons)
	maxInlineIconBytes     = 4096     // drop huge inline base64 PNGs so /api/v1/plugins/market stays fast
)

//go:embed builtin_market.json
var builtinMarketBytes []byte

var (
	marketMu         sync.Mutex
	marketCachedAt   time.Time
	marketCachedList []MarketListing
)

type rawRegistry struct {
	Plugins []struct {
		Package   string            `json:"package"`
		Name      string            `json:"name"`
		Icon      string            `json:"icon"`
		Providers []string          `json:"providers"`
		Community bool              `json:"community"`
		Kind      string            `json:"kind"`
		Summary   map[string]string `json:"summary"`
	} `json:"plugins"`
}

type rawTaggedRegistry struct {
	Plugins []struct {
		Spec        string            `json:"spec"`
		Package     string            `json:"package"`
		Name        string            `json:"name"`
		Repo        string            `json:"repo"`
		URL         string            `json:"url"`
		Owner       string            `json:"owner"`
		OwnerAvatar string            `json:"ownerAvatar"`
		Description string            `json:"description"`
		Stars       int               `json:"stars"`
		Icon        string            `json:"icon"`
		Kind        string            `json:"kind"`
		Summary     map[string]string `json:"summary"`
	} `json:"plugins"`
}

// ClassifyCloudSupport classifies whether a Magpie provider plugin works natively headless,
// needs manual localhost callback URL paste in cloud deployments, or depends on local desktop GUIs.
func ClassifyCloudSupport(pkg string, providers []string, summary map[string]string) string {
	blob := strings.ToLower(pkg + " " + strings.Join(providers, " ") + " " + summary["en"] + " " + summary["zh"])
	desktopSignals := []string{
		"doubao-work", "kimi-work", "agy-tui", "agy-cli", "tabbit",
		"teleagent", "ujn-web", "stepcode", "catpaw", "xiaohuanxiong-bridge",
		"desktop gui", "desktop app", "local electron",
		"桌面版", "桌面端", "桌面客户端", "本地客户端", "本机客户端", "仅限桌面", "操作豆包", "浏览器窗口",
	}
	for _, sig := range desktopSignals {
		if strings.Contains(blob, sig) && !strings.Contains(blob, "粘贴") && !strings.Contains(blob, "token") {
			return CloudSupportDesktopOnly
		}
	}
	// Specific known desktop-only packages that cannot run headless cleanly even with token hints.
	for _, exact := range []string{
		"@magpie-community/opencode-doubao-work-auth",
		"@magpie-community/opencode-kimi-work-auth",
		"@magpie-community/opencode-agy-tui-auth",
		"@magpie-community/opencode-tabbit-auth",
		"opencode-teleagent-auth",
		"magpie-ujn-web",
	} {
		if pkg == exact {
			return CloudSupportDesktopOnly
		}
	}

	pasteSignals := []string{
		"cursor", "trae", "devin", "zed", "factory", "sensenova",
		"inkstone", "codearts", "lobsterai", "joycode", "agnes",
		"loopback", "callback", "回调",
	}
	for _, sig := range pasteSignals {
		if strings.Contains(blob, sig) {
			return CloudSupportPasteCallback
		}
	}
	return CloudSupportNative
}

// IsDesktopOnlyPackage reports whether a package spec targets a desktop-only plugin
// that cannot run under Switchyard's headless server architecture.
func IsDesktopOnlyPackage(spec string) bool {
	s := strings.TrimSpace(spec)
	if s == "" {
		return false
	}
	// Strip optional @version suffix on npm specs while keeping scoped @org/name intact.
	pkg := npmNameWithoutVersion(s)
	return ClassifyCloudSupport(pkg, nil, nil) == CloudSupportDesktopOnly
}

func sanitizeMarketIcon(icon, fallback string) string {
	ic := strings.TrimSpace(icon)
	if strings.HasPrefix(ic, "https://") {
		return ic
	}
	if strings.HasPrefix(ic, "data:image/") && len(ic) <= maxInlineIconBytes {
		return ic
	}
	fb := strings.TrimSpace(fallback)
	if strings.HasPrefix(fb, "https://") {
		return fb
	}
	return ""
}

func parseMarketBytes(raw []byte) ([]MarketListing, error) {
	var parsed rawRegistry
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	out := make([]MarketListing, 0, len(parsed.Plugins))
	for _, p := range parsed.Plugins {
		kind := strings.TrimSpace(p.Kind)
		if kind != "" && kind != "provider" {
			continue
		}
		pkg := strings.TrimSpace(p.Package)
		if pkg == "" {
			continue
		}
		support := ClassifyCloudSupport(pkg, p.Providers, p.Summary)
		if support == CloudSupportDesktopOnly {
			continue
		}
		out = append(out, MarketListing{
			Package:      pkg,
			Name:         strings.TrimSpace(p.Name),
			Icon:         sanitizeMarketIcon(p.Icon, ""),
			Providers:    p.Providers,
			Community:    p.Community,
			Kind:         "provider",
			Summary:      p.Summary,
			CloudSupport: support,
			CatalogTier:  "official",
		})
	}
	return out, nil
}

func parseTaggedBytes(raw []byte) ([]MarketListing, error) {
	var parsed rawTaggedRegistry
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	out := make([]MarketListing, 0, len(parsed.Plugins))
	for _, p := range parsed.Plugins {
		kind := strings.TrimSpace(p.Kind)
		if kind != "" && kind != "provider" {
			continue
		}
		pkg := strings.TrimSpace(p.Spec)
		if pkg == "" {
			pkg = strings.TrimSpace(p.Package)
		}
		if pkg == "" {
			continue
		}
		summary := make(map[string]string, len(p.Summary)+1)
		for k, v := range p.Summary {
			if tv := strings.TrimSpace(v); tv != "" {
				summary[k] = tv
			}
		}
		if summary["en"] == "" && summary["zh"] == "" {
			if desc := strings.TrimSpace(p.Description); desc != "" {
				summary["en"] = desc
			}
		}
		support := ClassifyCloudSupport(pkg+" "+p.Repo, nil, summary)
		if support == CloudSupportDesktopOnly {
			continue
		}
		name := strings.TrimSpace(p.Name)
		if name == "" {
			name = strings.TrimSpace(p.Package)
		}
		if name == "" {
			name = strings.TrimSpace(p.Repo)
		}
		if name == "" {
			name = pkg
		}
		out = append(out, MarketListing{
			Package:      pkg,
			Name:         name,
			Icon:         sanitizeMarketIcon(p.Icon, p.OwnerAvatar),
			Community:    true,
			Kind:         "provider",
			Summary:      summary,
			CloudSupport: support,
			Repo:         strings.TrimSpace(p.Repo),
			URL:          strings.TrimSpace(p.URL),
			Stars:        p.Stars,
			CatalogTier:  "discover",
		})
	}
	return out, nil
}

// mergeMarketListings places official curated plugins first, followed by deduplicated
// GitHub Discover (dist/tagged.json) provider plugins sorted by stars descending.
func mergeMarketListings(official, discover []MarketListing) []MarketListing {
	seen := make(map[string]struct{}, len(official)+len(discover))
	out := make([]MarketListing, 0, len(official)+len(discover))
	for _, item := range official {
		key := strings.ToLower(strings.TrimSpace(item.Package))
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, item)
	}

	extra := make([]MarketListing, 0, len(discover))
	for _, item := range discover {
		key := strings.ToLower(strings.TrimSpace(item.Package))
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		extra = append(extra, item)
	}
	sort.Slice(extra, func(i, j int) bool {
		if extra[i].Stars != extra[j].Stars {
			return extra[i].Stars > extra[j].Stars
		}
		return strings.ToLower(extra[i].Name) < strings.ToLower(extra[j].Name)
	})
	return append(out, extra...)
}

func fetchRawURL(ctx context.Context, client *http.Client, url string, maxBytes int64, timeout time.Duration) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Switchyard-PluginMarket/1.0")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, io.EOF
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}

// BuiltinMarket returns the offline built-in snapshot of popular Magpie provider plugins.
func BuiltinMarket() []MarketListing {
	items, err := parseMarketBytes(builtinMarketBytes)
	if err != nil {
		return nil
	}
	return items
}

// FetchMarket returns Magpie community provider plugins by merging registry.json and dist/tagged.json
// (using cache, falling back to BuiltinMarket when offline).
func FetchMarket(ctx context.Context, client *http.Client, forceRefresh bool) ([]MarketListing, string) {
	marketURL := strings.TrimSpace(os.Getenv("MAGPIE_PLUGIN_MARKET"))
	if strings.EqualFold(marketURL, "off") {
		return BuiltinMarket(), "builtin"
	}
	if marketURL == "" {
		marketURL = DefaultMarketURL
	}
	taggedURL := strings.TrimSpace(os.Getenv("MAGPIE_PLUGIN_TAGGED_MARKET"))
	if taggedURL == "" {
		taggedURL = DefaultTaggedMarketURL
	}

	marketMu.Lock()
	if !forceRefresh && len(marketCachedList) > 0 && time.Since(marketCachedAt) < marketCacheTTL {
		copied := append([]MarketListing(nil), marketCachedList...)
		marketMu.Unlock()
		return copied, "cache"
	}
	marketMu.Unlock()

	if client == nil {
		client = &http.Client{Timeout: 25 * time.Second}
	}

	var (
		wg          sync.WaitGroup
		official    []MarketListing
		discover    []MarketListing
		gotOfficial bool
		gotDiscover bool
	)

	wg.Add(1)
	go func() {
		defer wg.Done()
		if body, err := fetchRawURL(ctx, client, marketURL, marketFetchMaxSize, 12*time.Second); err == nil {
			if items, parseErr := parseMarketBytes(body); parseErr == nil && len(items) > 0 {
				official = items
				gotOfficial = true
			}
		}
	}()

	if !strings.EqualFold(taggedURL, "off") {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if body, err := fetchRawURL(ctx, client, taggedURL, taggedFetchMaxSize, 25*time.Second); err == nil {
				if items, parseErr := parseTaggedBytes(body); parseErr == nil && len(items) > 0 {
					discover = items
					gotDiscover = true
				}
			}
		}()
	}

	wg.Wait()

	if gotOfficial || gotDiscover {
		if !gotOfficial {
			official = BuiltinMarket()
		}
		merged := mergeMarketListings(official, discover)
		if len(merged) > 0 {
			marketMu.Lock()
			marketCachedList = merged
			marketCachedAt = time.Now()
			marketMu.Unlock()
			return merged, "remote"
		}
	}

	marketMu.Lock()
	if len(marketCachedList) > 0 {
		copied := append([]MarketListing(nil), marketCachedList...)
		marketMu.Unlock()
		return copied, "stale_cache"
	}
	marketMu.Unlock()

	return BuiltinMarket(), "builtin"
}
