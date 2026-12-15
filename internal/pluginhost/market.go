package pluginhost

import (
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	DefaultMarketURL   = "https://raw.githubusercontent.com/magpie-community/plugins/main/registry.json"
	marketCacheTTL     = 10 * time.Minute
	marketFetchMaxSize = 4 << 20 // 4 MiB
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
			Icon:         strings.TrimSpace(p.Icon),
			Providers:    p.Providers,
			Community:    p.Community,
			Kind:         "provider",
			Summary:      p.Summary,
			CloudSupport: support,
		})
	}
	return out, nil
}

// BuiltinMarket returns the offline built-in snapshot of popular Magpie provider plugins.
func BuiltinMarket() []MarketListing {
	items, err := parseMarketBytes(builtinMarketBytes)
	if err != nil {
		return nil
	}
	return items
}

// FetchMarket returns Magpie community provider plugins (using cache, falling back to BuiltinMarket).
func FetchMarket(ctx context.Context, client *http.Client, forceRefresh bool) ([]MarketListing, string) {
	marketURL := strings.TrimSpace(os.Getenv("MAGPIE_PLUGIN_MARKET"))
	if strings.EqualFold(marketURL, "off") {
		return BuiltinMarket(), "builtin"
	}
	if marketURL == "" {
		marketURL = DefaultMarketURL
	}

	marketMu.Lock()
	if !forceRefresh && len(marketCachedList) > 0 && time.Since(marketCachedAt) < marketCacheTTL {
		copied := append([]MarketListing(nil), marketCachedList...)
		marketMu.Unlock()
		return copied, "cache"
	}
	marketMu.Unlock()

	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, marketURL, nil)
	if err == nil {
		req.Header.Set("User-Agent", "Switchyard-PluginMarket/1.0")
		req.Header.Set("Accept", "application/json")
		resp, doErr := client.Do(req)
		if doErr == nil {
			defer resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				body, readErr := io.ReadAll(io.LimitReader(resp.Body, marketFetchMaxSize))
				if readErr == nil {
					if items, parseErr := parseMarketBytes(body); parseErr == nil && len(items) > 0 {
						marketMu.Lock()
						marketCachedList = items
						marketCachedAt = time.Now()
						marketMu.Unlock()
						return items, "remote"
					}
				}
			}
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
