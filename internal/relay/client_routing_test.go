package relay

import (
	"testing"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/tidwall/gjson"
)

func TestParseClientRoutingHints(t *testing.T) {
	body := []byte(`{"model":"gpt-4o","models":["gpt-4o","claude-3-5-sonnet","gpt-4o"],"provider":{"order":["OpenAI","Anthropic"],"ignore":["SlowCh"],"sort":"latency"},"messages":[{"role":"user","content":"hi"}]}`)
	hints := ParseClientRoutingHints(body)

	if len(hints.FallbackModels) != 2 || hints.FallbackModels[0] != "gpt-4o" || hints.FallbackModels[1] != "claude-3-5-sonnet" {
		t.Fatalf("unexpected fallback models: %+v", hints.FallbackModels)
	}
	if hints.Provider.Sort != "latency" || len(hints.Provider.Order) != 2 || len(hints.Provider.Ignore) != 1 {
		t.Fatalf("unexpected provider pref: %+v", hints.Provider)
	}
	if gjson.GetBytes(hints.CleanBody, "models").Exists() || gjson.GetBytes(hints.CleanBody, "provider").Exists() {
		t.Fatalf("expected models and provider stripped from clean body: %s", string(hints.CleanBody))
	}
	if !gjson.GetBytes(hints.CleanBody, "messages").Exists() {
		t.Fatalf("expected messages preserved in clean body")
	}
	if got := providerSortToRoutingPreference("price"); got != model.RoutingPreferencePrice {
		t.Fatalf("sort price = %s", got)
	}
	if got := providerSortToRoutingPreference("throughput"); got != model.RoutingPreferenceSuccess {
		t.Fatalf("sort throughput = %s", got)
	}
}
