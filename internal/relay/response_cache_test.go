package relay

import (
	"net/http"
	"testing"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestResponseCacheExactSemanticAndLRU(t *testing.T) {
	ResponseCacheClear()
	defer ResponseCacheClear()

	bodyTemp0 := []byte(`{"model":"gpt-4o","temperature":0,"messages":[{"role":"user","content":"Hello, World!"}]}`)
	bodyTemp0Similar := []byte(`{"model":"gpt-4o","temperature":0,"messages":[{"role":"user","content":"hello   world"}]}`)
	bodyTemp07 := []byte(`{"model":"gpt-4o","temperature":0.7,"messages":[{"role":"user","content":"Hello, World!"}]}`)

	k1, ok := ComputeCacheKey("u1", "gpt-4o", model.ProtocolOpenAIChatCompletion, bodyTemp0, nil, false)
	if !ok || k1 == "" {
		t.Fatalf("expected temperature=0 to be cache-eligible")
	}
	if _, ok := ComputeCacheKey("u1", "gpt-4o", model.ProtocolOpenAIChatCompletion, bodyTemp07, nil, false); ok {
		t.Fatalf("expected temperature=0.7 to skip cache")
	}

	bypassHeaders := http.Header{"X-Switchyard-Cache": []string{"bypass"}}
	if _, ok := ComputeCacheKey("u1", "gpt-4o", model.ProtocolOpenAIChatCompletion, bodyTemp0, bypassHeaders, false); ok {
		t.Fatalf("expected bypass header to skip cache")
	}

	s1, ok := ComputeCacheKey("u1", "gpt-4o", model.ProtocolOpenAIChatCompletion, bodyTemp0, nil, true)
	s2, ok2 := ComputeCacheKey("u1", "gpt-4o", model.ProtocolOpenAIChatCompletion, bodyTemp0Similar, nil, true)
	if !ok || !ok2 || s1 != s2 {
		t.Fatalf("expected semantic normalization to produce identical keys: %s vs %s", s1, s2)
	}

	ResponseCacheSet(k1, CachedResponse{Body: []byte(`{"ok":1}`), UserCost: 1.5}, time.Minute, 2)
	if hit, ok := ResponseCacheGet(k1); !ok || string(hit.Body) != `{"ok":1}` {
		t.Fatalf("expected cache hit")
	}

	// Test LRU eviction (maxEntries = 2)
	ResponseCacheSet("k2", CachedResponse{Body: []byte(`2`)}, time.Minute, 2)
	ResponseCacheSet("k3", CachedResponse{Body: []byte(`3`)}, time.Minute, 2)
	if _, ok := ResponseCacheGet(k1); ok {
		t.Fatalf("expected oldest entry k1 evicted by LRU")
	}
}
