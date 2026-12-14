package op

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestProbeChannelBalancePresetsAndSSRF(t *testing.T) {
	ctx, _, admin := reviewTestEnv(t)

	mux := http.NewServeMux()
	// One-API preset routes
	mux.HandleFunc("/v1/dashboard/billing/subscription", func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer sk-rich":
			_, _ = w.Write([]byte(`{"hard_limit_usd":100}`))
		default:
			_, _ = w.Write([]byte(`{"hard_limit_usd":10}`))
		}
	})
	mux.HandleFunc("/v1/dashboard/billing/usage", func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer sk-rich":
			_, _ = w.Write([]byte(`{"total_usage":1000}`)) // $10 spent => $90 left (90%)
		default:
			_, _ = w.Write([]byte(`{"total_usage":980}`)) // $9.80 spent => $0.20 left (2% <= 5% reserve => guard!)
		}
	})
	// OpenRouter preset
	mux.HandleFunc("/api/v1/key", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"limit":25,"usage":5,"limit_remaining":20}}`))
	})
	// DeepSeek preset
	mux.HandleFunc("/user/balance", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"50.0"},{"currency":"USD","total_balance":"12.5"}]}`))
	})
	// Moonshot preset
	mux.HandleFunc("/v1/users/me/balance", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"available_balance":42.25}}`))
	})
	// SiliconFlow preset
	mux.HandleFunc("/v1/user/info", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"totalBalance":"88.8"}}`))
	})
	// Custom JSONPath + scale
	mux.HandleFunc("/custom/quota", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"account":{"left":2500000,"total":5000000,"used":2500000}}`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	// SSRF check: when allow_private_upstream=false, localhost balance probe URL must be rejected.
	if err := SettingUpsert(model.SettingKeyAllowPrivateUpstream, "false"); err != nil {
		t.Fatalf("SettingUpsert: %v", err)
	}
	blockedDetail := reviewTestDetail("probe-ssrf")
	blockedDetail.BaseURL = "https://public.example.com"
	blockedDetail.BalanceProbePreset = model.BalanceProbeCustom
	blockedDetail.BalanceProbeURL = srv.URL + "/custom/quota"
	blockedDetail.BalanceProbePath = "account.left"
	if _, err := ChannelCreate(blockedDetail, admin, ctx); err == nil {
		t.Fatal("expected SSRF error when allow_private_upstream=false")
	}

	// Enable private upstream for local httptest server checks.
	if err := SettingUpsert(model.SettingKeyAllowPrivateUpstream, "true"); err != nil {
		t.Fatalf("SettingUpsert true: %v", err)
	}

	// 1. Test One-API two-key probing feeding directly into strict guard & quota_balance rotation!
	oneapiDetail := reviewTestDetail("probe-oneapi")
	oneapiDetail.BaseURL = srv.URL
	oneapiDetail.KeyRotationStrategy = model.KeyRotationQuotaBalance
	oneapiDetail.BalanceProbePreset = model.BalanceProbeOneAPI
	oneapiDetail.BalanceProbeIntervalMinutes = 15
	oneapiDetail.Keys = []model.ChannelKeyConfig{
		{Name: "key-low", Key: "sk-low", Enabled: true, QuotaGuardPercent: 95},
		{Name: "key-rich", Key: "sk-rich", Enabled: true, QuotaGuardPercent: 95},
	}
	oneapiDetail.Grants = []model.ChannelGrantConfig{
		{ModelName: "m1", KeyName: "key-low", Protocols: model.ProtocolOpenAIChatCompletion},
		{ModelName: "m1", KeyName: "key-rich", Protocols: model.ProtocolOpenAIChatCompletion},
	}
	chOneAPI, err := ChannelCreate(oneapiDetail, admin, ctx)
	if err != nil {
		t.Fatalf("create oneapi channel: %v", err)
	}
	statuses, err := ProbeChannelBalance(ctx, nil, chOneAPI.ID, "", admin)
	if err != nil {
		t.Fatalf("ProbeChannelBalance oneapi: %v", err)
	}
	if len(statuses) != 2 {
		t.Fatalf("want 2 statuses, got %d", len(statuses))
	}
	// key-low has $0.20 remaining out of $10 (2% left <= 5% reserve threshold => strictly exhausted!)
	avail := AvailableChannelKeys(chOneAPI.ID)
	if len(avail) != 1 || avail[0].Name != "key-rich" {
		t.Fatalf("AvailableChannelKeys after probe = %+v, want only key-rich", avail)
	}

	// Editing the channel must NOT overwrite runtime probed_* fields.
	edited := *chOneAPI
	edited.MatchRegex = "gpt.*"
	updated, err := ChannelUpdate(&edited, admin, ctx)
	if err != nil {
		t.Fatalf("ChannelUpdate: %v", err)
	}
	for _, k := range updated.Keys {
		if k.ProbedAt == nil || k.ProbedBalance == nil {
			t.Fatalf("probed fields lost on ChannelUpdate for %s: %+v", k.Name, k)
		}
	}

	// Spend $1 locally on key-rich -> effective probed remaining drops from $90 to $89.
	richKey := avail[0]
	RecordChannelKeyUsageBucket(richKey.ID, time.Now(), model.StatsMetrics{RequestSuccess: 1, InputCost: 1.0})
	snapRich := ChannelKeyQuotaSnapshot(richKey, time.Now())
	if snapRich.ProbedBalance == nil || *snapRich.ProbedBalance < 88.99 || *snapRich.ProbedBalance > 89.01 {
		t.Fatalf("probed balance after $1 delta = %+v, want ~89.00", snapRich.ProbedBalance)
	}

	// 2. Test OpenRouter, DeepSeek, Moonshot, SiliconFlow, Custom presets
	presets := []struct {
		preset   string
		url      string
		path     string
		scale    float64
		wantBal  float64
		wantCurr string
	}{
		{model.BalanceProbeOpenRouter, "", "", 0, 20.0, "USD"},
		{model.BalanceProbeDeepSeek, "", "", 0, 12.5, "USD"},
		{model.BalanceProbeMoonshot, "", "", 0, 42.25, "CNY"},
		{model.BalanceProbeSiliconFlow, "", "", 0, 88.8, "CNY"},
		{model.BalanceProbeCustom, srv.URL + "/custom/quota", "account.left", 500000, 5.0, "USD"},
	}
	for _, tc := range presets {
		d := reviewTestDetail(fmt.Sprintf("probe-%s", tc.preset))
		d.BaseURL = srv.URL
		d.BalanceProbePreset = tc.preset
		d.BalanceProbeURL = tc.url
		d.BalanceProbePath = tc.path
		d.BalanceProbeScale = tc.scale
		d.Keys = []model.ChannelKeyConfig{{Name: "k1", Key: "sk-test", Enabled: true}}
		ch, err := ChannelCreate(d, admin, ctx)
		if err != nil {
			t.Fatalf("create %s: %v", tc.preset, err)
		}
		res, err := ProbeChannelBalance(ctx, nil, ch.ID, "k1", admin)
		if err != nil {
			t.Fatalf("probe %s: %v", tc.preset, err)
		}
		if len(res) != 1 || res[0].ProbedError != "" || res[0].ProbedBalance == nil {
			t.Fatalf("preset %s failed: %+v", tc.preset, res)
		}
		if *res[0].ProbedBalance != tc.wantBal || !strings.EqualFold(res[0].ProbedCurrency, tc.wantCurr) {
			t.Fatalf("preset %s: got %v %s, want %v %s", tc.preset, *res[0].ProbedBalance, res[0].ProbedCurrency, tc.wantBal, tc.wantCurr)
		}
	}
}

func TestProbeChannelBalanceOpenDesignCodingPlan(t *testing.T) {
	ctx, _, admin := reviewTestEnv(t)
	if err := SettingUpsert(model.SettingKeyAllowPrivateUpstream, "true"); err != nil {
		t.Fatalf("SettingUpsert: %v", err)
	}

	future5h := time.Now().Add(3 * time.Hour).UTC().Format(time.RFC3339)
	future7d := time.Now().Add(5 * 24 * time.Hour).UTC().Format(time.RFC3339)

	var wsAlphaCalls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/workspaces", func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer ctrl-b":
			_, _ = w.Write([]byte(`{"workspaces":[{"id":"ws_beta","name":"Beta"}]}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
	mux.HandleFunc("/api/v1/workspaces/ws_alpha/billing/funding-check", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ctrl-a" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		wsAlphaCalls.Add(1)
		_, _ = w.Write([]byte(fmt.Sprintf(`{
			"schemaVersion": 1,
			"workspaceId": "ws_alpha",
			"balanceUsd": 12.5,
			"funding": "coding_plan",
			"fundingCheck": "available",
			"codingPlan": {
				"tier": "pro",
				"windows": [
					{"durationSeconds": 18000, "limitCredits": "1000", "remainingCredits": "800", "usedCredits": "200", "resetsAt": %q},
					{"durationSeconds": 604800, "limitCredits": "5000", "remainingCredits": "4500", "usedCredits": "500", "resetsAt": %q}
				]
			}
		}`, future5h, future7d)))
	})
	mux.HandleFunc("/api/v1/workspaces/ws_beta/billing/funding-check", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ctrl-b" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(fmt.Sprintf(`{
			"schemaVersion": 1,
			"workspaceId": "ws_beta",
			"balanceUsd": 2.0,
			"funding": "coding_plan",
			"fundingCheck": "available",
			"codingPlan": {
				"tier": "plus",
				"windows": [
					{"durationSeconds": 18000, "limitCredits": "1000", "remainingCredits": "300", "usedCredits": "700", "resetsAt": %q}
				]
			}
		}`, future5h)))
	})
	mux.HandleFunc("/api/v1/workspaces/ws_exhausted/billing/funding-check", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ctrl-c" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(fmt.Sprintf(`{
			"schemaVersion": 1,
			"workspaceId": "ws_exhausted",
			"balanceUsd": 0,
			"funding": "coding_plan",
			"fundingCheck": "insufficient",
			"codingPlan": {
				"tier": "go",
				"windows": [
					{"durationSeconds": 18000, "limitCredits": "100", "remainingCredits": "4", "usedCredits": "96", "resetsAt": %q}
				]
			}
		}`, future5h)))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	detail := reviewTestDetail("opendesign-probe")
	detail.BaseURL = "https://amr-link.open-design.ai/v1"
	detail.KeyRotationStrategy = model.KeyRotationQuotaBalance
	detail.BalanceProbePreset = model.BalanceProbeOpenDesign
	detail.BalanceProbeURL = srv.URL
	detail.BalanceProbeIntervalMinutes = 60
	detail.Keys = []model.ChannelKeyConfig{
		{Name: "key-a", Key: "sk-amr-a", ProbeToken: "ctrl-a", ProbeAccountID: "ws_alpha", Enabled: true, QuotaGuardPercent: 90},
		{Name: "key-b", Key: "sk-amr-b", ProbeToken: "ctrl-b", Enabled: true, QuotaGuardPercent: 90},
		{Name: "key-c", Key: "sk-amr-c", ProbeToken: "ctrl-c", ProbeAccountID: "ws_exhausted", Enabled: true, QuotaGuardPercent: 90},
	}
	detail.Models = []string{"claude-sonnet-4"}
	detail.Grants = []model.ChannelGrantConfig{
		{ModelName: "claude-sonnet-4", KeyName: "key-a", Protocols: model.ProtocolOpenAIChatCompletion},
		{ModelName: "claude-sonnet-4", KeyName: "key-b", Protocols: model.ProtocolOpenAIChatCompletion},
		{ModelName: "claude-sonnet-4", KeyName: "key-c", Protocols: model.ProtocolOpenAIChatCompletion},
	}

	ch, err := ChannelCreate(detail, admin, ctx)
	if err != nil {
		t.Fatalf("ChannelCreate: %v", err)
	}

	statuses, err := ProbeChannelBalance(ctx, nil, ch.ID, "", admin)
	if err != nil {
		t.Fatalf("ProbeChannelBalance: %v", err)
	}
	byName := make(map[string]ChannelKeyQuotaStatus, len(statuses))
	for _, s := range statuses {
		byName[s.KeyName] = s
	}

	stA := byName["key-a"]
	if stA.ProbedError != "" || stA.ProbedBalance == nil || *stA.ProbedBalance != 800 || stA.ProbedLimit == nil || *stA.ProbedLimit != 1000 || stA.ProbedCurrency != "CREDITS" {
		t.Fatalf("key-a unexpected probe status: %+v", stA)
	}
	if stA.ProbedResetAt == nil || !strings.Contains(stA.ProbedDetail, "Plan:pro") || !strings.Contains(stA.ProbedDetail, "5h 80%") || !strings.Contains(stA.ProbedDetail, "7d 90%") {
		t.Fatalf("key-a detail/reset missing: %+v", stA)
	}

	stB := byName["key-b"]
	if stB.ProbedError != "" || stB.ProbedBalance == nil || *stB.ProbedBalance != 300 || stB.ProbedCurrency != "CREDITS" {
		t.Fatalf("key-b workspace auto-discovery failed: %+v", stB)
	}

	stC := byName["key-c"]
	if !stC.Exhausted || stC.ProbedBalance == nil || *stC.ProbedBalance != 0 {
		t.Fatalf("key-c insufficient fundingCheck must clamp remaining to 0 and mark exhausted: %+v", stC)
	}

	// Verify quota_balance excludes key-c and prefers key-a (80% left) over key-b (30% left).
	avail := AvailableChannelKeys(ch.ID)
	if len(avail) != 2 {
		t.Fatalf("AvailableChannelKeys = %+v, want only key-a and key-b", avail)
	}
	picked := PickChannelKeyForModel(ch.ID, 1, model.KeyRotationQuotaBalance, avail)
	if picked == nil || picked.Name != "key-a" {
		t.Fatalf("PickChannelKeyForModel = %+v, want key-a", picked)
	}

	// Verify ChannelDetailGet masks ProbeToken and ChannelUpdate preserves masked token.
	gotDetail, err := ChannelDetailGet(ch.ID, admin)
	if err != nil {
		t.Fatalf("ChannelDetailGet: %v", err)
	}
	for _, k := range gotDetail.Keys {
		if k.Name == "key-a" {
			if k.ProbeToken == "ctrl-a" || !IsMaskedChannelSecret(k.ProbeToken) {
				t.Fatalf("ChannelDetailGet returned unmasked probe_token: %q", k.ProbeToken)
			}
		}
	}
	gotDetail.MatchRegex = "claude.*"
	if _, err := ChannelUpdate(&gotDetail, admin, ctx); err != nil {
		t.Fatalf("ChannelUpdate with masked probe_token: %v", err)
	}
	// Re-probing key-a must still succeed with the preserved DB ctrl-a token.
	reprobed, err := ProbeChannelBalance(ctx, nil, ch.ID, "key-a", admin)
	if err != nil || len(reprobed) != 3 {
		t.Fatalf("reprobe after ChannelUpdate failed: err=%v len=%d", err, len(reprobed))
	}
	for _, s := range reprobed {
		if s.KeyName == "key-a" && s.ProbedError != "" {
			t.Fatalf("key-a lost probe_token across ChannelUpdate: %s", s.ProbedError)
		}
	}

	// Simulate an elapsed ProbedResetAt (before 60m interval would otherwise trigger) and ensure scheduled runner re-probes.
	keys := ChannelKeysByChannel(ch.ID)
	var keyAID int
	for _, k := range keys {
		if k.Name == "key-a" {
			keyAID = k.ID
			break
		}
	}
	pastProbedAt := time.Now().Add(-10 * time.Minute)
	pastResetAt := time.Now().Add(-2 * time.Minute)
	if err := db.GetDB().Model(&model.ChannelKey{}).Where("id = ?", keyAID).Updates(map[string]any{
		"probed_at":       &pastProbedAt,
		"probed_reset_at": &pastResetAt,
	}).Error; err != nil {
		t.Fatalf("backdate key-a timestamps: %v", err)
	}
	updateChannelKeyBreakerCache(keyAID, func(cached *model.ChannelKey) {
		cached.ProbedAt = &pastProbedAt
		cached.ProbedResetAt = &pastResetAt
	})

	callsBefore := wsAlphaCalls.Load()
	var factoryCalled atomic.Bool
	if err := ChannelBalanceProbeScheduledRun(ctx, func(_ model.Channel) (*http.Client, error) {
		factoryCalled.Store(true)
		return srv.Client(), nil
	}); err != nil {
		t.Fatalf("ChannelBalanceProbeScheduledRun: %v", err)
	}
	if !factoryCalled.Load() {
		t.Fatal("expected ChannelBalanceProbeScheduledRun to invoke clientFactory")
	}
	if wsAlphaCalls.Load() <= callsBefore {
		t.Fatalf("expected overdue ProbedResetAt to trigger re-probe of ws_alpha")
	}

	// Verify OpenDesign key missing probe_token reports explicit error without aborting.
	missingDetail := reviewTestDetail("opendesign-missing-token")
	missingDetail.BaseURL = "https://amr-link.open-design.ai/v1"
	missingDetail.BalanceProbePreset = model.BalanceProbeOpenDesign
	missingDetail.Keys = []model.ChannelKeyConfig{{Name: "key-missing", Key: "sk-amr-m", Enabled: true}}
	missingDetail.Grants = nil
	chMissing, err := ChannelCreate(missingDetail, admin, ctx)
	if err != nil {
		t.Fatalf("ChannelCreate missing token: %v", err)
	}
	resMissing, err := ProbeChannelBalance(ctx, nil, chMissing.ID, "", admin)
	if err != nil || len(resMissing) != 1 || !strings.Contains(resMissing[0].ProbedError, "probe_token") {
		t.Fatalf("missing probe_token = (err=%v, res=%+v), want probe_token error", err, resMissing)
	}
}
