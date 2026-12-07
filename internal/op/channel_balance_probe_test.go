package op

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
