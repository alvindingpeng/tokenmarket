package op

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/netguard"
	"github.com/charmbracelet/log"
	"github.com/tidwall/gjson"
)

const (
	balanceProbeMaxBodyBytes = 1 << 20 // 1 MiB cap on upstream balance responses
	balanceProbeTimeout      = 15 * time.Second
)

var balanceProbeClient = func() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = netguard.DialGuard{AllowPrivate: AllowPrivateUpstream, Next: transport.DialContext}.DialContext
	return &http.Client{
		Timeout:   balanceProbeTimeout,
		Transport: transport,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}()

type balanceProbeResult struct {
	Remaining float64
	Limit     *float64
	Used      *float64
	Currency  string
}

// ProbeChannelBalance actively queries upstream balance/subscription APIs for one or all keys of a channel.
// It persists runtime probed_* columns without modifying key credentials or triggering explicit DB transactions.
func ProbeChannelBalance(ctx context.Context, httpClient *http.Client, channelID int, keyName string, scope model.Scope) ([]ChannelKeyQuotaStatus, error) {
	ch, ok := channelCache.Get(channelID)
	if !ok || !scope.Owns(ch.UserID) {
		return nil, fmt.Errorf("channel not found")
	}
	if ch.BalanceProbePreset == "" {
		return nil, fmt.Errorf("balance probe preset is not configured on channel %s", ch.Name)
	}
	if err := probeChannelKeys(ctx, httpClient, ch, strings.TrimSpace(keyName)); err != nil {
		return nil, err
	}
	return ChannelKeyQuotaStatusList(channelID, scope)
}

// ChannelBalanceProbeScheduledRun periodically probes balances for enabled channels that have a probe interval set.
func ChannelBalanceProbeScheduledRun(ctx context.Context) error {
	now := time.Now()
	channels := channelCache.GetAll()
	for _, ch := range channels {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !ch.Enabled || ch.BalanceProbePreset == "" || ch.BalanceProbeIntervalMinutes <= 0 {
			continue
		}
		interval := time.Duration(ch.BalanceProbeIntervalMinutes) * time.Minute
		keys := ChannelKeysByChannel(ch.ID)
		due := false
		for _, k := range keys {
			if !k.Enabled || model.ChannelKeyToken(k) == "" {
				continue
			}
			if k.ProbedAt == nil || now.Sub(*k.ProbedAt) >= interval {
				due = true
				break
			}
		}
		if !due {
			continue
		}
		if err := probeChannelKeys(ctx, nil, ch, ""); err != nil {
			log.Warnf("scheduled balance probe channel=%d (%s): %v", ch.ID, ch.Name, err)
		}
	}
	return nil
}

func probeChannelKeys(ctx context.Context, httpClient *http.Client, ch model.Channel, keyName string) error {
	if httpClient == nil {
		httpClient = balanceProbeClient
	}
	keys := ChannelKeysByChannel(ch.ID)
	sort.Slice(keys, func(i, j int) bool { return keys[i].Name < keys[j].Name })

	matched := 0
	for _, k := range keys {
		if keyName != "" && k.Name != keyName {
			continue
		}
		matched++
		token := strings.TrimSpace(model.ChannelKeyToken(k))
		if token == "" {
			saveKeyProbeFailure(ctx, k.ID, "empty key token")
			continue
		}
		res, err := probeSingleKey(ctx, httpClient, ch, token)
		if err != nil {
			saveKeyProbeFailure(ctx, k.ID, err.Error())
			continue
		}
		saveKeyProbeSuccess(ctx, k.ID, res)
	}
	if keyName != "" && matched == 0 {
		return fmt.Errorf("channel key %q not found", keyName)
	}
	return nil
}

func saveKeyProbeSuccess(ctx context.Context, keyID int, res balanceProbeResult) {
	now := time.Now()
	rem := math.Max(0, res.Remaining)
	updates := map[string]any{
		"probed_balance":  &rem,
		"probed_limit":    res.Limit,
		"probed_used":     res.Used,
		"probed_currency": res.Currency,
		"probed_at":       &now,
		"probed_error":    "",
	}
	conn := db.GetDB()
	if conn != nil {
		if err := conn.WithContext(ctx).Model(&model.ChannelKey{}).Where("id = ?", keyID).Updates(updates).Error; err != nil {
			log.Warnf("save balance probe key=%d: %v", keyID, err)
			return
		}
	}
	updateChannelKeyBreakerCache(keyID, func(cached *model.ChannelKey) {
		cached.ProbedBalance = &rem
		cached.ProbedLimit = res.Limit
		cached.ProbedUsed = res.Used
		cached.ProbedCurrency = res.Currency
		cached.ProbedAt = &now
		cached.ProbedError = ""
	})
	resetChannelKeyProbedDelta(keyID)
}

func saveKeyProbeFailure(ctx context.Context, keyID int, errMsg string) {
	now := time.Now()
	if len(errMsg) > 250 {
		errMsg = errMsg[:247] + "..."
	}
	updates := map[string]any{
		"probed_at":    &now,
		"probed_error": errMsg,
	}
	conn := db.GetDB()
	if conn != nil {
		if err := conn.WithContext(ctx).Model(&model.ChannelKey{}).Where("id = ?", keyID).Updates(updates).Error; err != nil {
			log.Warnf("save balance probe error key=%d: %v", keyID, err)
			return
		}
	}
	updateChannelKeyBreakerCache(keyID, func(cached *model.ChannelKey) {
		cached.ProbedAt = &now
		cached.ProbedError = errMsg
	})
}

func probeOrigin(channelBase, fallback string) string {
	raw := strings.TrimSpace(channelBase)
	if raw == "" {
		return fallback
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		raw = strings.TrimRight(raw, "/")
		raw = strings.TrimSuffix(raw, "/v1")
		return raw
	}
	path := strings.TrimRight(parsed.Path, "/")
	path = strings.TrimSuffix(path, "/v1")
	return parsed.Scheme + "://" + parsed.Host + path
}

func fetchProbeJSON(ctx context.Context, client *http.Client, targetURL string, ch model.Channel, token string) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, balanceProbeTimeout)
	defer cancel()

	if err := netguard.CheckURL(reqCtx, targetURL, AllowPrivateUpstream()); err != nil {
		return nil, fmt.Errorf("blocked probe URL: %w", err)
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	for _, h := range ch.CustomHeader {
		if k := strings.TrimSpace(h.HeaderKey); k != "" {
			req.Header.Set(k, h.HeaderValue)
		}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, balanceProbeMaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 160 {
			msg = msg[:157] + "..."
		}
		if msg == "" {
			return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
	}
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("invalid JSON response")
	}
	return body, nil
}

func parseJSONFloat(res gjson.Result) (float64, bool) {
	if !res.Exists() || res.Type == gjson.Null {
		return 0, false
	}
	switch res.Type {
	case gjson.Number:
		return res.Float(), true
	case gjson.String:
		v, err := strconv.ParseFloat(strings.TrimSpace(res.String()), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return v, true
	default:
		return 0, false
	}
}

func probeSingleKey(ctx context.Context, client *http.Client, ch model.Channel, token string) (balanceProbeResult, error) {
	switch ch.BalanceProbePreset {
	case model.BalanceProbeOneAPI:
		origin := probeOrigin(ch.BaseURL, "")
		if origin == "" {
			return balanceProbeResult{}, fmt.Errorf("channel base_url is required")
		}
		subBody, err := fetchProbeJSON(ctx, client, origin+"/v1/dashboard/billing/subscription", ch, token)
		if err != nil {
			return balanceProbeResult{}, err
		}
		limit, ok := parseJSONFloat(gjson.GetBytes(subBody, "hard_limit_usd"))
		if !ok {
			limit, ok = parseJSONFloat(gjson.GetBytes(subBody, "system_hard_limit_usd"))
		}
		if !ok {
			return balanceProbeResult{}, fmt.Errorf("missing hard_limit_usd in subscription response")
		}
		endDate := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
		usageURL := fmt.Sprintf("%s/v1/dashboard/billing/usage?start_date=2000-01-01&end_date=%s", origin, endDate)
		usageBody, err := fetchProbeJSON(ctx, client, usageURL, ch, token)
		if err != nil {
			return balanceProbeResult{}, err
		}
		cents, ok := parseJSONFloat(gjson.GetBytes(usageBody, "total_usage"))
		if !ok {
			return balanceProbeResult{}, fmt.Errorf("missing total_usage in usage response")
		}
		used := math.Max(0, cents/100.0)
		rem := math.Max(0, limit-used)
		return balanceProbeResult{Remaining: rem, Limit: &limit, Used: &used, Currency: "USD"}, nil

	case model.BalanceProbeOpenRouter:
		origin := probeOrigin(ch.BaseURL, "https://openrouter.ai")
		body, err := fetchProbeJSON(ctx, client, origin+"/api/v1/key", ch, token)
		if err != nil {
			return balanceProbeResult{}, err
		}
		used, hasUsed := parseJSONFloat(gjson.GetBytes(body, "data.usage"))
		limit, hasLimit := parseJSONFloat(gjson.GetBytes(body, "data.limit"))
		rem, hasRem := parseJSONFloat(gjson.GetBytes(body, "data.limit_remaining"))
		if !hasRem {
			if hasLimit && hasUsed {
				rem = math.Max(0, limit-used)
				hasRem = true
			} else if hasLimit {
				rem = limit
				hasRem = true
			}
		}
		if !hasRem {
			return balanceProbeResult{}, fmt.Errorf("missing data.limit_remaining in response")
		}
		var limitPtr, usedPtr *float64
		if hasLimit {
			limitPtr = &limit
		}
		if hasUsed {
			usedPtr = &used
		}
		return balanceProbeResult{Remaining: rem, Limit: limitPtr, Used: usedPtr, Currency: "USD"}, nil

	case model.BalanceProbeDeepSeek:
		origin := probeOrigin(ch.BaseURL, "https://api.deepseek.com")
		body, err := fetchProbeJSON(ctx, client, origin+"/user/balance", ch, token)
		if err != nil {
			return balanceProbeResult{}, err
		}
		infos := gjson.GetBytes(body, "balance_infos")
		if !infos.IsArray() || len(infos.Array()) == 0 {
			return balanceProbeResult{}, fmt.Errorf("missing balance_infos in response")
		}
		picked := infos.Array()[0]
		for _, item := range infos.Array() {
			if strings.EqualFold(item.Get("currency").String(), "USD") {
				picked = item
				break
			}
		}
		bal, ok := parseJSONFloat(picked.Get("total_balance"))
		if !ok {
			return balanceProbeResult{}, fmt.Errorf("missing total_balance in response")
		}
		cur := strings.TrimSpace(picked.Get("currency").String())
		if cur == "" {
			cur = "USD"
		}
		return balanceProbeResult{Remaining: math.Max(0, bal), Currency: cur}, nil

	case model.BalanceProbeMoonshot:
		origin := probeOrigin(ch.BaseURL, "https://api.moonshot.cn")
		body, err := fetchProbeJSON(ctx, client, origin+"/v1/users/me/balance", ch, token)
		if err != nil {
			return balanceProbeResult{}, err
		}
		bal, ok := parseJSONFloat(gjson.GetBytes(body, "data.available_balance"))
		if !ok {
			return balanceProbeResult{}, fmt.Errorf("missing data.available_balance in response")
		}
		cur := "CNY"
		if strings.Contains(strings.ToLower(origin), ".ai") {
			cur = "USD"
		}
		return balanceProbeResult{Remaining: math.Max(0, bal), Currency: cur}, nil

	case model.BalanceProbeSiliconFlow:
		origin := probeOrigin(ch.BaseURL, "https://api.siliconflow.cn")
		body, err := fetchProbeJSON(ctx, client, origin+"/v1/user/info", ch, token)
		if err != nil {
			return balanceProbeResult{}, err
		}
		bal, ok := parseJSONFloat(gjson.GetBytes(body, "data.totalBalance"))
		if !ok {
			bal, ok = parseJSONFloat(gjson.GetBytes(body, "data.balance"))
		}
		if !ok {
			return balanceProbeResult{}, fmt.Errorf("missing data.totalBalance in response")
		}
		return balanceProbeResult{Remaining: math.Max(0, bal), Currency: "CNY"}, nil

	case model.BalanceProbeCustom:
		if strings.TrimSpace(ch.BalanceProbeURL) == "" || strings.TrimSpace(ch.BalanceProbePath) == "" {
			return balanceProbeResult{}, fmt.Errorf("custom balance_probe_url and balance_probe_path are required")
		}
		body, err := fetchProbeJSON(ctx, client, ch.BalanceProbeURL, ch, token)
		if err != nil {
			return balanceProbeResult{}, err
		}
		rem, ok := parseJSONFloat(gjson.GetBytes(body, ch.BalanceProbePath))
		if !ok {
			return balanceProbeResult{}, fmt.Errorf("path %q not numeric in response", ch.BalanceProbePath)
		}
		scale := ch.BalanceProbeScale
		if scale <= 0 {
			scale = 1
		}
		rem = math.Max(0, rem/scale)
		var limitPtr, usedPtr *float64
		if p := strings.TrimSpace(ch.BalanceProbeLimitPath); p != "" {
			if v, ok := parseJSONFloat(gjson.GetBytes(body, p)); ok {
				lv := math.Max(0, v/scale)
				limitPtr = &lv
			}
		}
		if p := strings.TrimSpace(ch.BalanceProbeUsedPath); p != "" {
			if v, ok := parseJSONFloat(gjson.GetBytes(body, p)); ok {
				uv := math.Max(0, v/scale)
				usedPtr = &uv
			}
		}
		return balanceProbeResult{Remaining: rem, Limit: limitPtr, Used: usedPtr, Currency: "USD"}, nil

	default:
		return balanceProbeResult{}, fmt.Errorf("unsupported balance probe preset %q", ch.BalanceProbePreset)
	}
}
