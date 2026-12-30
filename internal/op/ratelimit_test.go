package op

import (
	"github.com/alvindingpeng/switchyard/internal/model"
	"testing"
)

func TestRateScopeModelsSharedAndSpecific(t *testing.T) {
	ratePolicyMu.Lock()
	old := ratePolicyCache
	ratePolicyCache = []model.RateLimitPolicy{{ScopeType: "user", ScopeID: 1, Enabled: true, RPM: 5}, {ScopeType: "user", ScopeID: 1, ModelName: "a", Enabled: true, RPM: 2}, {ScopeType: "system", Enabled: true, RPM: 10}}
	ratePolicyMu.Unlock()
	defer func() { ratePolicyMu.Lock(); ratePolicyCache = old; ratePolicyMu.Unlock() }()
	a := RateScopeModels("user", 1, "a")
	if len(a) != 2 || a[0] != "" || a[1] != "a" {
		t.Fatalf("shared+specific=%v", a)
	}
	b := RateScopeModels("user", 1, "b")
	if len(b) != 1 || b[0] != "" {
		t.Fatalf("global not shared: %v", b)
	}
	c := RateScopeModels("user", 2, "b")
	if len(c) != 1 || c[0] != "" {
		t.Fatalf("fallback not shared: %v", c)
	}
	rpm, _, _ := RateLimitsFor("user", 1, "")
	if rpm != 5 {
		t.Fatal("shared limit")
	}
	rpm, _, _ = RateLimitsFor("user", 1, "a")
	if rpm != 2 {
		t.Fatal("specific limit")
	}
}

func TestChannelMaxConcurrencySharedAcrossModels(t *testing.T) {
	const chID = 987654
	channelCache.Set(chID, model.Channel{
		ID:            chID,
		ChannelConfig: model.ChannelConfig{Name: "conc-test", MaxConcurrency: 3},
	})
	defer channelCache.Del(chID)

	ratePolicyMu.Lock()
	old := ratePolicyCache
	ratePolicyCache = []model.RateLimitPolicy{
		{ScopeType: model.RateScopeChannel, ScopeID: chID, Enabled: true, Concurrent: 5},
		{ScopeType: model.RateScopeChannel, ScopeID: chID, ModelName: "gpt-5", Enabled: true, Concurrent: 2},
	}
	ratePolicyMu.Unlock()
	defer func() { ratePolicyMu.Lock(); ratePolicyCache = old; ratePolicyMu.Unlock() }()

	// Shared "" counter must always be enforced when Channel.MaxConcurrency > 0.
	models := RateScopeModels(model.RateScopeChannel, chID, "claude-4")
	if len(models) != 1 || models[0] != "" {
		t.Fatalf("expected shared empty model scope, got %v", models)
	}
	modelsBoth := RateScopeModels(model.RateScopeChannel, chID, "gpt-5")
	if len(modelsBoth) != 2 || modelsBoth[0] != "" || modelsBoth[1] != "gpt-5" {
		t.Fatalf("expected shared+specific scopes, got %v", modelsBoth)
	}

	// Stricter limit wins: channel policy=5 vs channel.MaxConcurrency=3 -> 3.
	if _, _, conc := RateLimitsFor(model.RateScopeChannel, chID, ""); conc != 3 {
		t.Fatalf("expected shared concurrency=3 (stricter of 5 and 3), got %d", conc)
	}
	// Model policy=2 vs channel.MaxConcurrency=3 -> 2.
	if _, _, conc := RateLimitsFor(model.RateScopeChannel, chID, "gpt-5"); conc != 2 {
		t.Fatalf("expected model concurrency=2 (stricter of 2 and 3), got %d", conc)
	}
}
