package ratelimit

import (
	"context"
	"strconv"
	"sync"
	"time"
)

// EvalClient matches cluster.RedisClient so ratelimit stays decoupled from cluster imports.
type EvalClient interface {
	Eval(ctx context.Context, script string, keys []string, args ...string) (any, error)
}

const redisLimiterCacheTTL = 250 * time.Millisecond

type cachedScopeState struct {
	expiresAt     time.Time
	blocked       bool
	forcedBlocked bool
	active        int64
	requests      int64
	tokens        int64
}

type redisScopeCache struct {
	mu    sync.RWMutex
	items map[string]cachedScopeState
}

func newRedisScopeCache() *redisScopeCache {
	return &redisScopeCache{items: make(map[string]cachedScopeState)}
}

func (c *redisScopeCache) get(key string, now time.Time) (cachedScopeState, bool) {
	c.mu.RLock()
	st, ok := c.items[key]
	c.mu.RUnlock()
	if !ok || !st.expiresAt.After(now) {
		return cachedScopeState{}, false
	}
	return st, true
}

func (c *redisScopeCache) set(key string, st cachedScopeState) {
	c.mu.Lock()
	c.items[key] = st
	c.mu.Unlock()
}

func (c *redisScopeCache) invalidate(key string) {
	c.mu.Lock()
	delete(c.items, key)
	c.mu.Unlock()
}

// luaReserveScript checks all scopes atomically and reserves RPM, TPM, and Concurrent slots if all pass.
// KEYS per scope i (stride 4): [reqKey, tokKey, activeKey, forcedKey]
// ARGV: [count, estimated, nowMs, windowTTL, skipForced(0|1), rpm_1, tpm_1, conc_1, ...]
// Return: {1, minRPM, minTPM} on allow; {0, blockedIdx(1-based), reasonCode(1=forced,2=conc,3=rpm,4=tpm), remainingMs}
const luaReserveScript = `
local count = tonumber(ARGV[1])
local est = tonumber(ARGV[2])
local nowMs = tonumber(ARGV[3])
local winTTL = tonumber(ARGV[4])
local skipForced = tonumber(ARGV[5])

for i = 0, count - 1 do
  local baseKey = i * 4
  local reqKey = KEYS[baseKey + 1]
  local tokKey = KEYS[baseKey + 2]
  local actKey = KEYS[baseKey + 3]
  local frcKey = KEYS[baseKey + 4]
  local baseArg = 6 + i * 3
  local rpm = tonumber(ARGV[baseArg])
  local tpm = tonumber(ARGV[baseArg + 1])
  local conc = tonumber(ARGV[baseArg + 2])

  local forcedUntil = tonumber(redis.call('GET', frcKey) or '0')
  if forcedUntil > nowMs and skipForced == 0 then
    return {0, i + 1, 1, forcedUntil - nowMs}
  end
  local curConc = tonumber(redis.call('GET', actKey) or '0')
  if conc > 0 and curConc >= conc then
    return {0, i + 1, 2, 0}
  end
  local curReq = tonumber(redis.call('GET', reqKey) or '0')
  if rpm > 0 and curReq + 1 > rpm then
    return {0, i + 1, 3, winTTL * 1000}
  end
  local curTok = tonumber(redis.call('GET', tokKey) or '0')
  if tpm > 0 and curTok + est > tpm then
    return {0, i + 1, 4, winTTL * 1000}
  end
end

local minRPM = -1
local minTPM = -1
for i = 0, count - 1 do
  local baseKey = i * 4
  local reqKey = KEYS[baseKey + 1]
  local tokKey = KEYS[baseKey + 2]
  local actKey = KEYS[baseKey + 3]
  local baseArg = 6 + i * 3
  local rpm = tonumber(ARGV[baseArg])
  local tpm = tonumber(ARGV[baseArg + 1])

  local newReq = redis.call('INCR', reqKey)
  if newReq == 1 then redis.call('EXPIRE', reqKey, winTTL) end
  local newTok = redis.call('INCRBY', tokKey, est)
  if newTok == est then redis.call('EXPIRE', tokKey, winTTL) end
  local newAct = redis.call('INCR', actKey)
  redis.call('EXPIRE', actKey, 600)

  if rpm > 0 then
    local rem = rpm - newReq
    if rem < 0 then rem = 0 end
    if minRPM < 0 or rem < minRPM then minRPM = rem end
  end
  if tpm > 0 then
    local rem = tpm - newTok
    if rem < 0 then rem = 0 end
    if minTPM < 0 or rem < minTPM then minTPM = rem end
  end
end

return {1, minRPM, minTPM}
`

// luaSettleScript releases concurrency and reconciles reserved tokens with actual usage.
// KEYS per scope (stride 3): [reqKey, tokKey, activeKey]
// ARGV: [count, est, actual, release(0|1)]
const luaSettleScript = `
local count = tonumber(ARGV[1])
local est = tonumber(ARGV[2])
local actual = tonumber(ARGV[3])
local release = tonumber(ARGV[4])
for i = 0, count - 1 do
  local baseKey = i * 3
  local reqKey = KEYS[baseKey + 1]
  local tokKey = KEYS[baseKey + 2]
  local actKey = KEYS[baseKey + 3]
  local act = tonumber(redis.call('GET', actKey) or '0')
  if act > 1 then
    redis.call('DECR', actKey)
  else
    redis.call('DEL', actKey)
  end
  if release == 1 then
    local req = tonumber(redis.call('GET', reqKey) or '0')
    if req > 1 then redis.call('DECR', reqKey) else redis.call('DEL', reqKey) end
    local tok = tonumber(redis.call('GET', tokKey) or '0') - est
    if tok > 0 then redis.call('SET', tokKey, tok, 'KEEPTTL') else redis.call('DEL', tokKey) end
  else
    local diff = actual - est
    if diff ~= 0 then
      local tok = tonumber(redis.call('GET', tokKey) or '0') + diff
      if tok > 0 then redis.call('SET', tokKey, tok, 'KEEPTTL') else redis.call('DEL', tokKey) end
    end
  end
end
return 1
`

// luaInspectScript returns {active, requests, tokens, forcedUntilMs} for one scope.
const luaInspectScript = `
local act = tonumber(redis.call('GET', KEYS[1]) or '0')
local req = tonumber(redis.call('GET', KEYS[2]) or '0')
local tok = tonumber(redis.call('GET', KEYS[3]) or '0')
local frc = tonumber(redis.call('GET', KEYS[4]) or '0')
return {act, req, tok, frc}
`

func redisScopeKeys(scope Scope, window int64) (reqKey, tokKey, actKey, frcKey string) {
	base := "rl:" + scope.Kind + ":" + itoa(scope.ID) + ":" + scope.Model
	w := itoa64(window)
	return base + ":r:" + w, base + ":t:" + w, base + ":a", base + ":f"
}

func (l *Limiter) getEvalClient() EvalClient {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.evalClient
}

// SetEvalClient attaches (or clears) a distributed Redis Eval client for cross-node rate limiting.
func (l *Limiter) SetEvalClient(client EvalClient) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.evalClient = client
	l.remoteCache = newRedisScopeCache()
}

func asInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case string:
		parsed, _ := strconv.ParseInt(n, 10, 64)
		return parsed
	default:
		return 0
	}
}

func (l *Limiter) reserveRedis(client EvalClient, scopes []Scope, window int64, estimated int64, skipForced bool) (Decision, bool) {
	if client == nil || len(scopes) == 0 {
		return Decision{}, false
	}
	now := l.now()
	winTTL := int64(windowEnd(window, now).Seconds()) + 5
	if winTTL < 5 {
		winTTL = windowSeconds
	}
	keys := make([]string, 0, len(scopes)*4)
	args := make([]string, 0, 5+len(scopes)*3)
	skipStr := "0"
	if skipForced {
		skipStr = "1"
	}
	args = append(args, itoa(len(scopes)), itoa64(estimated), itoa64(now.UnixMilli()), itoa64(winTTL), skipStr)
	for _, s := range scopes {
		rk, tk, ak, fk := redisScopeKeys(s, window)
		keys = append(keys, rk, tk, ak, fk)
		limits := l.policy(s)
		args = append(args, itoa64(limits.RPM), itoa64(limits.TPM), itoa64(limits.Concurrent))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	res, err := client.Eval(ctx, luaReserveScript, keys, args...)
	if err != nil {
		return Decision{}, false
	}
	arr, ok := res.([]any)
	if !ok || len(arr) < 3 {
		return Decision{}, false
	}
	if asInt64(arr[0]) == 1 {
		return Decision{
			Allowed:      true,
			RemainingRPM: asInt64(arr[1]),
			RemainingTPM: asInt64(arr[2]),
			Reservation: &Reservation{
				limiter:     l,
				window:      window,
				scopes:      append([]Scope(nil), scopes...),
				estTokens:   estimated,
				remoteEval:  client,
				remoteOwned: true,
			},
		}, true
	}
	idx := int(asInt64(arr[1])) - 1
	var blockedScope Scope
	if idx >= 0 && idx < len(scopes) {
		blockedScope = scopes[idx]
	}
	reason := asInt64(arr[2])
	remMs := int64(0)
	if len(arr) >= 4 {
		remMs = asInt64(arr[3])
	}
	switch reason {
	case 2:
		return Decision{Allowed: false, ConcurrentBlocked: true, BlockedScope: blockedScope}, true
	case 1, 3, 4:
		retry := time.Duration(remMs) * time.Millisecond
		if retry <= 0 {
			retry = windowEnd(window, now)
		}
		return Decision{Allowed: false, RetryAfter: retry, BlockedScope: blockedScope}, true
	default:
		return Decision{Allowed: false, RetryAfter: windowEnd(window, now), BlockedScope: blockedScope}, true
	}
}

func (r *Reservation) settleRedis(actualInput, actualOutput int64, release bool) {
	if r == nil || r.remoteEval == nil || len(r.scopes) == 0 {
		return
	}
	keys := make([]string, 0, len(r.scopes)*3)
	for _, s := range r.scopes {
		rk, tk, ak, _ := redisScopeKeys(s, r.window)
		keys = append(keys, rk, tk, ak)
	}
	relStr := "0"
	if release {
		relStr = "1"
	}
	actual := tokenSum(actualInput, actualOutput)
	args := []string{itoa(len(r.scopes)), itoa64(r.estTokens), itoa64(actual), relStr}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, _ = r.remoteEval.Eval(ctx, luaSettleScript, keys, args...)
	if r.limiter != nil && r.limiter.remoteCache != nil {
		for _, s := range r.scopes {
			r.limiter.remoteCache.invalidate(r.limiter.activeKey(s))
		}
	}
}

func (l *Limiter) syncForcedRedis(scopes []Scope, untilMs int64, ttlSec int64) {
	client := l.getEvalClient()
	if client == nil || len(scopes) == 0 {
		return
	}
	if ttlSec < 1 {
		ttlSec = windowSeconds
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	const setForcedLua = `
local untilMs = tonumber(ARGV[1])
local ttlSec = tonumber(ARGV[2])
for i = 1, #KEYS do
  if untilMs <= 0 then
    redis.call('DEL', KEYS[i])
  else
    local cur = tonumber(redis.call('GET', KEYS[i]) or '0')
    if untilMs > cur then
      redis.call('SET', KEYS[i], untilMs, 'EX', ttlSec)
    end
  end
end
return 1
`
	keys := make([]string, 0, len(scopes))
	for _, s := range scopes {
		_, _, _, fk := redisScopeKeys(s, l.now().Unix()/windowSeconds)
		keys = append(keys, fk)
		if l.remoteCache != nil {
			l.remoteCache.invalidate(l.activeKey(s))
		}
	}
	_, _ = client.Eval(ctx, setForcedLua, keys, itoa64(untilMs), itoa64(ttlSec))
}

func (l *Limiter) inspectScopeRedis(scope Scope) (cachedScopeState, bool) {
	client := l.getEvalClient()
	if client == nil {
		return cachedScopeState{}, false
	}
	now := l.now()
	ak := l.activeKey(scope)
	if l.remoteCache != nil {
		if st, ok := l.remoteCache.get(ak, now); ok {
			return st, true
		}
	}
	window := now.Unix() / windowSeconds
	rk, tk, actK, fk := redisScopeKeys(scope, window)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	res, err := client.Eval(ctx, luaInspectScript, []string{actK, rk, tk, fk})
	if err != nil {
		return cachedScopeState{}, false
	}
	arr, ok := res.([]any)
	if !ok || len(arr) < 4 {
		return cachedScopeState{}, false
	}
	limits := l.policy(scope)
	act := asInt64(arr[0])
	req := asInt64(arr[1])
	tok := asInt64(arr[2])
	forcedUntilMs := asInt64(arr[3])
	forcedBlocked := forcedUntilMs > now.UnixMilli()
	blocked := forcedBlocked ||
		(limits.Concurrent > 0 && act >= limits.Concurrent) ||
		(limits.RPM > 0 && req >= limits.RPM) ||
		(limits.TPM > 0 && tok >= limits.TPM)
	st := cachedScopeState{
		expiresAt:     now.Add(redisLimiterCacheTTL),
		blocked:       blocked,
		forcedBlocked: forcedBlocked,
		active:        act,
		requests:      req,
		tokens:        tok,
	}
	if l.remoteCache != nil {
		l.remoteCache.set(ak, st)
	}
	return st, true
}
