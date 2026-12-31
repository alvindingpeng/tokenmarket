package relay

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/ratelimit"
)

func setupRelayChannelGroupEnv(t *testing.T) (freeGroupID, paidGroupID, chFreeID, chPaidID int) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "relay_cg.db")
	if err := db.InitDB("sqlite", path, false); err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := op.InitCache(); err != nil {
		t.Fatalf("InitCache failed: %v", err)
	}
	ctx := context.Background()
	admin := model.Scope{ID: 1, Role: model.RoleAdmin}

	chFree := model.Channel{UserID: 1, ChannelConfig: model.ChannelConfig{Name: "free", BaseURL: "https://free.example", Enabled: true}}
	chPaid := model.Channel{UserID: 1, ChannelConfig: model.ChannelConfig{Name: "paid", BaseURL: "https://paid.example", Enabled: true}}
	db.GetDB().Create(&chFree)
	db.GetDB().Create(&chPaid)
	if err := op.InitCache(); err != nil {
		t.Fatal(err)
	}

	gFree, err := op.ChannelGroupCreate(&model.ChannelGroup{Name: "公益站"}, []int{chFree.ID}, admin, ctx)
	if err != nil {
		t.Fatal(err)
	}
	gPaid, err := op.ChannelGroupCreate(&model.ChannelGroup{Name: "官转"}, []int{chPaid.ID}, admin, ctx)
	if err != nil {
		t.Fatal(err)
	}
	return gFree.ID, gPaid.ID, chFree.ID, chPaid.ID
}

func TestFilterGroupByChannelGroups(t *testing.T) {
	gFreeID, gPaidID, chFreeID, chPaidID := setupRelayChannelGroupEnv(t)
	group := model.Group{
		ID: 10,
		Items: []model.GroupItem{
			{ID: 1, ChannelID: chFreeID, ChannelGrantID: 11, Available: true},
			{ID: 2, ChannelID: chPaidID, ChannelGrantID: 22, Available: true},
		},
		ActiveItemID: 2,
		RelayConfig:  model.GroupRelayConfig{CanaryItemID: 2, StandbyGrantID: 22},
	}

	// Allow only free group -> clears paid ActiveItemID, CanaryItemID, StandbyGrantID
	onlyFree := filterGroupByChannelGroups(group, []int{gFreeID}, nil)
	if len(onlyFree.Items) != 1 || onlyFree.Items[0].ChannelID != chFreeID {
		t.Fatalf("expected only free item, got %+v", onlyFree.Items)
	}
	if onlyFree.ActiveItemID != 0 || onlyFree.RelayConfig.CanaryItemID != 0 || onlyFree.RelayConfig.StandbyGrantID != 0 {
		t.Fatalf("expected filtered-out references cleared, got active=%d canary=%d standby=%d",
			onlyFree.ActiveItemID, onlyFree.RelayConfig.CanaryItemID, onlyFree.RelayConfig.StandbyGrantID)
	}

	// Exclude free group -> only paid remains
	noFree := filterGroupByChannelGroups(group, nil, []int{gFreeID})
	if len(noFree.Items) != 1 || noFree.Items[0].ChannelID != chPaidID {
		t.Fatalf("expected only paid item, got %+v", noFree.Items)
	}
	if !op.ChannelInAnyGroup(chPaidID, []int{gPaidID}) {
		t.Fatalf("expected chPaid in paid group")
	}
}

func TestPrimaryChannelGroupOverflowDoesNotHijackRouteState(t *testing.T) {
	gFreeID, _, chFreeID, chPaidID := setupRelayChannelGroupEnv(t)
	ResetAllRouteStates()

	group := model.Group{
		ID:   77,
		Mode: model.GroupModeFailover,
		Items: []model.GroupItem{
			{ID: 1, ChannelID: chFreeID, Priority: 1, Available: true, ModelName: "m"},
			{ID: 2, ChannelID: chPaidID, Priority: 2, Available: true, ModelName: "m"},
		},
		RelayConfig: model.GroupRelayConfig{
			PrimaryChannelGroupIDs: []int{gFreeID},
		},
	}

	// When free channel is cooling, selection overflows to paid channel WITHOUT overwriting CurrentItemID.
	routeMu.Lock()
	r := groupRouteLocked(group)
	r.CurrentItemID = 1
	r.Cooldowns[1] = 9999999999999
	routeMu.Unlock()

	chosen, spill, _ := pickGroupItemWithOverflow(group, pickOptions{overflowAllowed: true})
	if chosen.ID != 2 || !spill {
		t.Fatalf("expected overflow spill to item 2, got item=%d spill=%v", chosen.ID, spill)
	}
	state := RouteStateOf(group)
	if state.CurrentItemID != 1 {
		t.Fatalf("overflow spill must not overwrite CurrentItemID, got %d", state.CurrentItemID)
	}
}

func TestUpstreamRateScopesIncludesChannelGroup(t *testing.T) {
	gFreeID, _, chFreeID, _ := setupRelayChannelGroupEnv(t)
	scopes := upstreamRateScopes(chFreeID, 1, 1, "gpt-5")
	found := false
	for _, s := range scopes {
		if s.Kind == model.RateScopeChannelGroup && s.ID == gFreeID && s.Model == "gpt-5" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected RateScopeChannelGroup(%d) in upstreamRateScopes, got %+v", gFreeID, scopes)
	}

	// Ensure shared limiter respects RateScopeChannelGroup policy
	policy := &model.RateLimitPolicy{
		ScopeType:  model.RateScopeChannelGroup,
		ScopeID:    gFreeID,
		Concurrent: 1,
		Enabled:    true,
	}
	if err := op.RatePolicySave(policy); err != nil {
		t.Fatal(err)
	}
	testLimiter := ratelimit.NewResolved(func(scope ratelimit.Scope) ratelimit.Limits {
		rpm, tpm, conc := op.RateLimitsFor(scope.Kind, scope.ID, scope.Model)
		return ratelimit.Limits{RPM: rpm, TPM: tpm, Concurrent: conc}
	}, func(scope ratelimit.Scope) []ratelimit.Scope {
		var res []ratelimit.Scope
		for _, name := range op.RateScopeModels(scope.Kind, scope.ID, scope.Model) {
			res = append(res, ratelimit.Scope{Kind: scope.Kind, ID: scope.ID, Model: name})
		}
		return res
	})
	d1 := testLimiter.Reserve([]ratelimit.Scope{{Kind: model.RateScopeChannelGroup, ID: gFreeID, Model: "gpt-5"}}, 10, 10)
	if !d1.Allowed {
		t.Fatalf("first reservation should be allowed")
	}
	d2 := testLimiter.Reserve([]ratelimit.Scope{{Kind: model.RateScopeChannelGroup, ID: gFreeID, Model: "gpt-5"}}, 10, 10)
	if d2.Allowed {
		t.Fatalf("second concurrent reservation should be blocked by channel_group pool limit")
	}
	d1.Reservation.Settle(10, 10, false)
}
