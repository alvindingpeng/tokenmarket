package relay

import (
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/ratelimit"
	"testing"
	"time"
)

func TestEveryRoutingModeHonorsLimitsIncludingAffinity(t *testing.T) {
	original := limiter
	defer func() { limiter = original }()
	for i, mode := range []model.GroupMode{model.GroupModeManual, model.GroupModeFailover, model.GroupModePrice, model.GroupModeLatency, model.GroupModeSuccess, model.GroupModeScore, model.GroupModeRandom} {
		t.Run(string(mode), func(t *testing.T) {
			limiter = ratelimit.New(func(s ratelimit.Scope) ratelimit.Limits { return ratelimit.Limits{Concurrent: 1} })
			a := model.GroupItem{ID: 1, ChannelID: 1, ChannelKeyID: 1, ChannelModelID: 1, ModelName: "a", Available: true, Priority: 1}
			b := model.GroupItem{ID: 2, ChannelID: 2, ChannelKeyID: 2, ChannelModelID: 2, ModelName: "b", Available: true, Priority: 2}
			g := model.Group{ID: 900 + i, Mode: mode, ActiveItemID: 1, Items: []model.GroupItem{a, b}, RelayConfig: model.DefaultGroupRelayConfigForMode(mode)}
			defer ResetRouteState(g.ID)
			d := limiter.Reserve(upstreamItemScopes(a), 1, 1)
			routeMu.Lock()
			routes[g.ID] = &RouteState{GroupID: g.ID, CurrentItemID: 1, AffinityUntil: time.Now().Add(time.Minute).UnixMilli(), Cooldowns: map[int]int64{}}
			routeMu.Unlock()
			chosen := pickGroupItem(g)
			if mode == model.GroupModeManual {
				if chosen.ID != 0 {
					t.Fatal("manual target bypassed concurrency")
				}
			} else if chosen.ID != 2 {
				t.Fatalf("affinity bypassed concurrency: %d", chosen.ID)
			}
			e := limiter.Reserve(upstreamItemScopes(b), 1, 1)
			if chosen := pickGroupItem(g); chosen.ID != 0 {
				t.Fatal("fallback bypassed all-candidate limits")
			}
			d.Reservation.Settle(0, 0, true)
			e.Reservation.Settle(0, 0, true)
		})
	}
}

func TestChannelMaxConcurrencyAcrossDifferentModelsAndKeys(t *testing.T) {
	original := limiter
	defer func() { limiter = original }()

	// Channel 101 has shared MaxConcurrency=2 across ALL models & keys; Channel 102 is unlimited.
	limiter = ratelimit.NewResolved(func(s ratelimit.Scope) ratelimit.Limits {
		if s.Kind == model.RateScopeChannel && s.ID == 101 {
			return ratelimit.Limits{Concurrent: 2}
		}
		return ratelimit.Limits{}
	}, func(s ratelimit.Scope) []ratelimit.Scope {
		if s.Kind == model.RateScopeChannel && s.ID == 101 {
			return []ratelimit.Scope{{Kind: model.RateScopeChannel, ID: 101, Model: ""}}
		}
		return []ratelimit.Scope{s}
	})

	aModel1 := model.GroupItem{ID: 10, ChannelID: 101, ChannelKeyID: 1, ChannelModelID: 11, ModelName: "gpt-5", Available: true, Priority: 1}
	aModel2 := model.GroupItem{ID: 11, ChannelID: 101, ChannelKeyID: 2, ChannelModelID: 12, ModelName: "claude-4", Available: true, Priority: 1}
	bFallback := model.GroupItem{ID: 12, ChannelID: 102, ChannelKeyID: 3, ChannelModelID: 13, ModelName: "gpt-5", Available: true, Priority: 2}

	g := model.Group{
		ID:          999,
		Mode:        model.GroupModeFailover,
		Items:       []model.GroupItem{aModel1, bFallback},
		RelayConfig: model.DefaultGroupRelayConfigForMode(model.GroupModeFailover),
	}
	defer ResetRouteState(g.ID)

	r1 := limiter.Reserve(upstreamItemScopes(aModel1), 1, 1)
	if !r1.Allowed {
		t.Fatal("session 1 on channel 101 should be allowed")
	}
	r2 := limiter.Reserve(upstreamItemScopes(aModel2), 1, 1)
	if !r2.Allowed {
		t.Fatal("session 2 (different model/key) on channel 101 should be allowed")
	}
	// 3rd session on channel 101 must be blocked even though model/key differs.
	r3 := limiter.Reserve(upstreamItemScopes(aModel1), 1, 1)
	if r3.Allowed || !r3.ConcurrentBlocked {
		t.Fatalf("expected 3rd session on channel 101 to be concurrent-blocked, got %+v", r3)
	}
	// Routing must skip saturated channel 101 and pick channel 102.
	if chosen := pickGroupItem(g); chosen.ID != bFallback.ID {
		t.Fatalf("expected routing to failover to channel 102 (item %d), got %d", bFallback.ID, chosen.ID)
	}
	// Settling one session frees a slot immediately on channel 101.
	r1.Reservation.Settle(0, 0, true)
	if chosen := pickGroupItem(g); chosen.ID != aModel1.ID {
		t.Fatalf("expected channel 101 (item %d) eligible after settling 1 session, got %d", aModel1.ID, chosen.ID)
	}
	r2.Reservation.Settle(0, 0, true)
}
