package ratelimit

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeRedisEval struct {
	mu      sync.Mutex
	fail    bool
	req     map[string]int64
	tok     map[string]int64
	act     map[string]int64
	forced  map[string]int64
}

func newFakeRedisEval() *fakeRedisEval {
	return &fakeRedisEval{
		req:    map[string]int64{},
		tok:    map[string]int64{},
		act:    map[string]int64{},
		forced: map[string]int64{},
	}
}

func (f *fakeRedisEval) Eval(_ context.Context, script string, keys []string, args ...string) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return nil, errors.New("redis connection lost")
	}
	switch {
	case strings.Contains(script, "local skipForced"):
		count, _ := strconv.Atoi(args[0])
		est, _ := strconv.ParseInt(args[1], 10, 64)
		nowMs, _ := strconv.ParseInt(args[2], 10, 64)
		winTTL, _ := strconv.ParseInt(args[3], 10, 64)
		skipForced, _ := strconv.Atoi(args[4])
		for i := 0; i < count; i++ {
			base := i * 4
			rk, tk, ak, fk := keys[base], keys[base+1], keys[base+2], keys[base+3]
			rpm, _ := strconv.ParseInt(args[5+i*3], 10, 64)
			tpm, _ := strconv.ParseInt(args[6+i*3], 10, 64)
			conc, _ := strconv.ParseInt(args[7+i*3], 10, 64)
			if f.forced[fk] > nowMs && skipForced == 0 {
				return []any{int64(0), int64(i + 1), int64(1), f.forced[fk] - nowMs}, nil
			}
			if conc > 0 && f.act[ak] >= conc {
				return []any{int64(0), int64(i + 1), int64(2), int64(0)}, nil
			}
			if rpm > 0 && f.req[rk]+1 > rpm {
				return []any{int64(0), int64(i + 1), int64(3), winTTL * 1000}, nil
			}
			if tpm > 0 && f.tok[tk]+est > tpm {
				return []any{int64(0), int64(i + 1), int64(4), winTTL * 1000}, nil
			}
		}
		var minRPM, minTPM int64 = -1, -1
		for i := 0; i < count; i++ {
			base := i * 4
			rk, tk, ak := keys[base], keys[base+1], keys[base+2]
			rpm, _ := strconv.ParseInt(args[5+i*3], 10, 64)
			tpm, _ := strconv.ParseInt(args[6+i*3], 10, 64)
			f.req[rk]++
			f.tok[tk] += est
			f.act[ak]++
			if rpm > 0 {
				rem := max(0, rpm-f.req[rk])
				if minRPM < 0 || rem < minRPM {
					minRPM = rem
				}
			}
			if tpm > 0 {
				rem := max(0, tpm-f.tok[tk])
				if minTPM < 0 || rem < minTPM {
					minTPM = rem
				}
			}
		}
		return []any{int64(1), minRPM, minTPM}, nil
	case strings.Contains(script, "local diff = actual - est"):
		count, _ := strconv.Atoi(args[0])
		est, _ := strconv.ParseInt(args[1], 10, 64)
		actual, _ := strconv.ParseInt(args[2], 10, 64)
		rel, _ := strconv.Atoi(args[3])
		for i := 0; i < count; i++ {
			base := i * 3
			rk, tk, ak := keys[base], keys[base+1], keys[base+2]
			if f.act[ak] > 0 {
				f.act[ak]--
			}
			if rel == 1 {
				if f.req[rk] > 0 {
					f.req[rk]--
				}
				f.tok[tk] = max(0, f.tok[tk]-est)
			} else {
				f.tok[tk] = max(0, f.tok[tk]+(actual-est))
			}
		}
		return int64(1), nil
	case strings.Contains(script, "local untilMs"):
		untilMs, _ := strconv.ParseInt(args[0], 10, 64)
		for _, k := range keys {
			if untilMs <= 0 {
				delete(f.forced, k)
			} else if untilMs > f.forced[k] {
				f.forced[k] = untilMs
			}
		}
		return int64(1), nil
	default:
		return []any{f.act[keys[0]], f.req[keys[1]], f.tok[keys[2]], f.forced[keys[3]]}, nil
	}
}

func TestRedisDistributedLimiterAcrossNodes(t *testing.T) {
	shared := newFakeRedisEval()
	policy := func(Scope) Limits { return Limits{RPM: 2, TPM: 1000, Concurrent: 2} }

	nodeA := New(policy)
	nodeA.SetEvalClient(shared)
	nodeB := New(policy)
	nodeB.SetEvalClient(shared)

	sc := []Scope{{Kind: "user", ID: 42, Model: "gpt-4o"}}
	d1 := nodeA.Reserve(sc, 100, 100)
	if !d1.Allowed || d1.RemainingRPM != 1 {
		t.Fatalf("nodeA first reserve failed: %+v", d1)
	}
	d2 := nodeB.Reserve(sc, 100, 100)
	if !d2.Allowed || d2.RemainingRPM != 0 {
		t.Fatalf("nodeB second reserve failed: %+v", d2)
	}
	// Third request on nodeA must be rejected because combined quota (2 RPM) is exhausted.
	d3 := nodeA.Reserve(sc, 100, 100)
	if d3.Allowed {
		t.Fatalf("expected third request blocked across nodes")
	}

	// Releasing d1 frees one slot for nodeB.
	d1.Reservation.Settle(0, 0, true)
	d4 := nodeB.Reserve(sc, 50, 50)
	if !d4.Allowed {
		t.Fatalf("expected reserve allowed after release, got %+v", d4)
	}
	d2.Reservation.Settle(10, 20, false)
	d4.Reservation.Settle(10, 20, false)

	// Forced 429 block propagates via Redis, probe bypasses it (use fresh scope so RPM isn't already saturated).
	scForced := []Scope{{Kind: "user", ID: 99, Model: "gpt-4o"}}
	nodeA.MarkBlockedFor(scForced, 10*time.Second)
	time.Sleep(20 * time.Millisecond)
	if !nodeB.ForcedBlocked(scForced[0]) {
		t.Fatalf("expected nodeB to observe forced block")
	}
	if p := nodeB.ReserveProbe(scForced, 10, 10); !p.Allowed {
		t.Fatalf("expected probe to bypass forced block, got %+v", p)
	}

	// Transport error transparently falls back to in-memory limiter.
	shared.fail = true
	scFallback := []Scope{{Kind: "user", ID: 100, Model: "gpt-4o"}}
	if fb := nodeA.Reserve(scFallback, 10, 10); !fb.Allowed {
		t.Fatalf("expected graceful fallback to local limiter on redis error, got %+v", fb)
	}
}
