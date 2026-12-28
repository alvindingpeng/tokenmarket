package relay

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/alvindingpeng/switchyard/internal/cluster"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/looplj/axonhub/llm"
	"github.com/tidwall/gjson"
)

// CachedResponse holds a reusable non-streaming upstream response and its cost basis.
type CachedResponse struct {
	Body        []byte         `json:"body"`
	ContentType string         `json:"content_type"`
	Usage       *llm.Usage     `json:"usage,omitempty"`
	UserCost    float64        `json:"user_cost"`
	TargetModel string         `json:"target_model"`
	SupplyPrice model.LLMPrice `json:"supply_price"`
	UserPrice   model.LLMPrice `json:"user_price"`
	ExpiresAt   int64          `json:"expires_at"`
}

// ResponseCacheStatsSnapshot is served to the admin platform dashboard.
type ResponseCacheStatsSnapshot struct {
	Enabled           bool    `json:"enabled"`
	SemanticEnabled   bool    `json:"semantic_enabled"`
	TTLSeconds        int     `json:"ttl_seconds"`
	MaxEntries        int     `json:"max_entries"`
	PriceRatio        float64 `json:"price_ratio"`
	Entries           int     `json:"entries"`
	Hits              uint64  `json:"hits"`
	Misses            uint64  `json:"misses"`
	SavedUpstreamCost float64 `json:"saved_upstream_cost"`
	BilledCacheCost   float64 `json:"billed_cache_cost"`
}

type lruCacheItem struct {
	key   string
	entry CachedResponse
}

var (
	respCacheMu    sync.Mutex
	respCacheMap   = make(map[string]*list.Element)
	respCacheOrder = list.New()

	cacheHits        atomic.Uint64
	cacheMisses      atomic.Uint64
	cacheSavedCents  atomic.Uint64 // micro-USD (1e-6)
	cacheBilledMicro atomic.Uint64 // micro-USD (1e-6)
)

func responseCacheEnabled() bool {
	v, err := op.SettingGetBool(model.SettingKeyResponseCacheEnabled)
	return err == nil && v
}

func responseCacheSemanticEnabled() bool {
	v, err := op.SettingGetBool(model.SettingKeyResponseCacheSemantic)
	return err == nil && v
}

func responseCacheTTL() time.Duration {
	secs, err := op.SettingGetInt(model.SettingKeyResponseCacheTTLSeconds)
	if err != nil || secs <= 0 {
		secs = 3600
	}
	return time.Duration(secs) * time.Second
}

func responseCacheMaxEntries() int {
	n, err := op.SettingGetInt(model.SettingKeyResponseCacheMaxEntries)
	if err != nil || n <= 0 {
		n = 2000
	}
	return n
}

func responseCachePriceRatio() float64 {
	r := op.SettingGetFloat(model.SettingKeyResponseCachePriceRatio)
	if r <= 0 || r > 1 {
		r = 0.2
	}
	return r
}

// ComputeCacheKey decides eligibility and builds a deterministic SHA-256 key.
// Eligible when non-streaming AND (temperature == 0 OR explicit X-Switchyard-Cache: true),
// unless bypassed by X-Switchyard-Cache: bypass or Cache-Control: no-cache.
func ComputeCacheKey(scope, modelName string, protocol model.Protocol, body []byte, headers http.Header, semantic bool) (string, bool) {
	if headers != nil {
		sw := strings.ToLower(strings.TrimSpace(headers.Get("X-Switchyard-Cache")))
		cc := strings.ToLower(strings.TrimSpace(headers.Get("Cache-Control")))
		if sw == "bypass" || sw == "false" || strings.Contains(cc, "no-cache") || strings.Contains(cc, "no-store") {
			return "", false
		}
		if len(body) == 0 || !gjson.ValidBytes(body) {
			return "", false
		}
		if gjson.GetBytes(body, "stream").Bool() {
			return "", false
		}
		force := sw == "true" || sw == "1"
		tempRes := gjson.GetBytes(body, "temperature")
		if !force && (!tempRes.Exists() || tempRes.Float() != 0) {
			return "", false
		}
	} else {
		if len(body) == 0 || !gjson.ValidBytes(body) {
			return "", false
		}
		if gjson.GetBytes(body, "stream").Bool() {
			return "", false
		}
		tempRes := gjson.GetBytes(body, "temperature")
		if !tempRes.Exists() || tempRes.Float() != 0 {
			return "", false
		}
	}

	h := sha256.New()
	h.Write([]byte(scope))
	h.Write([]byte("|"))
	h.Write([]byte(modelName))
	h.Write([]byte("|"))
	h.Write([]byte(strconv.Itoa(int(protocol))))
	h.Write([]byte("|"))

	for _, field := range []string{"messages", "input", "prompt", "max_tokens", "top_p", "response_format", "tools", "system"} {
		res := gjson.GetBytes(body, field)
		if !res.Exists() {
			continue
		}
		h.Write([]byte(field))
		h.Write([]byte(":"))
		if semantic && (field == "messages" || field == "input" || field == "prompt") {
			h.Write([]byte(normalizeSemanticText(res.Raw)))
		} else {
			h.Write([]byte(res.Raw))
		}
		h.Write([]byte(";"))
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

func normalizeSemanticText(raw string) string {
	var b strings.Builder
	lastSpace := true
	for _, r := range strings.ToLower(raw) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if unicode.IsSpace(r) || unicode.IsPunct(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// ResponseCacheGet retrieves a cached response from Redis (if configured) or in-process LRU.
func ResponseCacheGet(key string) (*CachedResponse, bool) {
	now := time.Now().Unix()
	if rc := cluster.Redis(); rc != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		raw, err := rc.Get(ctx, "rcache:"+key)
		cancel()
		if err == nil && raw != "" {
			var entry CachedResponse
			if json.Unmarshal([]byte(raw), &entry) == nil && (entry.ExpiresAt == 0 || entry.ExpiresAt > now) {
				cacheHits.Add(1)
				return &entry, true
			}
		}
	}

	respCacheMu.Lock()
	defer respCacheMu.Unlock()
	el, ok := respCacheMap[key]
	if !ok {
		cacheMisses.Add(1)
		return nil, false
	}
	item := el.Value.(*lruCacheItem)
	if item.entry.ExpiresAt > 0 && item.entry.ExpiresAt <= now {
		respCacheOrder.Remove(el)
		delete(respCacheMap, key)
		cacheMisses.Add(1)
		return nil, false
	}
	respCacheOrder.MoveToFront(el)
	copyEntry := item.entry
	cacheHits.Add(1)
	return &copyEntry, true
}

// ResponseCacheSet stores a response in Redis (if configured) and in-process LRU.
func ResponseCacheSet(key string, entry CachedResponse, ttl time.Duration, maxEntries int) {
	if ttl <= 0 {
		ttl = time.Hour
	}
	if maxEntries <= 0 {
		maxEntries = 2000
	}
	entry.ExpiresAt = time.Now().Add(ttl).Unix()
	if rc := cluster.Redis(); rc != nil {
		if encoded, err := json.Marshal(entry); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			_ = rc.Set(ctx, "rcache:"+key, string(encoded), ttl)
			cancel()
		}
	}

	respCacheMu.Lock()
	defer respCacheMu.Unlock()
	if el, ok := respCacheMap[key]; ok {
		el.Value.(*lruCacheItem).entry = entry
		respCacheOrder.MoveToFront(el)
		return
	}
	el := respCacheOrder.PushFront(&lruCacheItem{key: key, entry: entry})
	respCacheMap[key] = el
	for respCacheOrder.Len() > maxEntries {
		oldest := respCacheOrder.Back()
		if oldest == nil {
			break
		}
		respCacheOrder.Remove(oldest)
		delete(respCacheMap, oldest.Value.(*lruCacheItem).key)
	}
}

// RecordCacheSavings adds saved upstream cost and billed cache cost (in USD).
func RecordCacheSavings(upstreamCost, billedCost float64) {
	if upstreamCost > 0 {
		cacheSavedCents.Add(uint64(upstreamCost * 1_000_000))
	}
	if billedCost > 0 {
		cacheBilledMicro.Add(uint64(billedCost * 1_000_000))
	}
}

// ResponseCacheClear removes all in-memory cache entries and resets counters.
func ResponseCacheClear() {
	respCacheMu.Lock()
	respCacheMap = make(map[string]*list.Element)
	respCacheOrder = list.New()
	respCacheMu.Unlock()
	cacheHits.Store(0)
	cacheMisses.Store(0)
	cacheSavedCents.Store(0)
	cacheBilledMicro.Store(0)
}

// ResponseCacheStats returns current cache metrics.
func ResponseCacheStats() ResponseCacheStatsSnapshot {
	respCacheMu.Lock()
	entries := respCacheOrder.Len()
	respCacheMu.Unlock()
	return ResponseCacheStatsSnapshot{
		Enabled:           responseCacheEnabled(),
		SemanticEnabled:   responseCacheSemanticEnabled(),
		TTLSeconds:        int(responseCacheTTL().Seconds()),
		MaxEntries:        responseCacheMaxEntries(),
		PriceRatio:        responseCachePriceRatio(),
		Entries:           entries,
		Hits:              cacheHits.Load(),
		Misses:            cacheMisses.Load(),
		SavedUpstreamCost: float64(cacheSavedCents.Load()) / 1_000_000,
		BilledCacheCost:   float64(cacheBilledMicro.Load()) / 1_000_000,
	}
}
