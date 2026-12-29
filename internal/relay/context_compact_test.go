package relay

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/tidwall/gjson"
)

func TestContextCompactOpenAIPrunePreservesToolPairs(t *testing.T) {
	bigOutput := strings.Repeat("INFO line log output payload 0123456789\n", 120)
	body, _ := json.Marshal(map[string]any{
		"model": "gpt-4o",
		"messages": []map[string]any{
			{"role": "system", "content": "Always answer concisely."},
			{"role": "user", "content": "Run diagnostics"},
			{
				"role":    "assistant",
				"content": "",
				"tool_calls": []map[string]any{
					{"id": "call_1", "type": "function", "function": map[string]any{"name": "read_log", "arguments": "{}"}},
				},
			},
			{"role": "tool", "tool_call_id": "call_1", "content": bigOutput},
			{"role": "user", "content": "Recent question"},
			{"role": "assistant", "content": "Recent answer"},
		},
	})
	rule := model.ContextCompactRule{
		ID:                 1,
		UserID:             1,
		ModelPattern:       "gpt-4o",
		Strategy:           model.CompactStrategyPrune,
		TriggerTokens:      100,
		KeepRecentTurns:    2,
		MaxToolResultChars: 300,
	}
	out, res := PreviewContextCompact(body, model.ProtocolOpenAIChatCompletion, rule)
	if !res.Compacted || res.StrategyUsed != model.CompactStrategyPrune {
		t.Fatalf("expected prune compaction, got %+v", res)
	}
	if res.TokensAfter >= res.TokensBefore {
		t.Fatalf("expected token reduction: before=%d after=%d", res.TokensBefore, res.TokensAfter)
	}
	if gjson.GetBytes(out, "messages.0.content").String() != "Always answer concisely." {
		t.Fatalf("system prompt not preserved")
	}
	if gjson.GetBytes(out, "messages.2.tool_calls.0.id").String() != "call_1" || gjson.GetBytes(out, "messages.3.tool_call_id").String() != "call_1" {
		t.Fatalf("tool call/result pair was broken: %s", string(out))
	}
	if !strings.Contains(gjson.GetBytes(out, "messages.3.content").String(), "[compacted: omitted") {
		t.Fatalf("expected truncated marker in older tool output")
	}
	if gjson.GetBytes(out, "messages.4.content").String() != "Recent question" {
		t.Fatalf("recent turns modified unexpectedly")
	}
}

func TestContextCompactAnthropicAlternationAndThinkingStrip(t *testing.T) {
	orig := compactSummaryCaller
	defer func() { compactSummaryCaller = orig }()
	compactSummaryCaller = func(_ context.Context, _ int, _ string, _ string, _ int, _ string) (string, error) {
		return "Prior task: inspected repository and fixed build error.", nil
	}

	body, _ := json.Marshal(map[string]any{
		"model":  "claude-sonnet-4",
		"system": "System instructions stay intact.",
		"messages": []map[string]any{
			{"role": "user", "content": []map[string]any{{"type": "text", "text": strings.Repeat("old context ", 40)}}},
			{"role": "assistant", "content": []map[string]any{
				{"type": "thinking", "thinking": strings.Repeat("deep thought ", 30)},
				{"type": "tool_use", "id": "tu_1", "name": "bash", "input": map[string]any{"cmd": "ls"}},
			}},
			{"role": "user", "content": []map[string]any{
				{"type": "tool_result", "tool_use_id": "tu_1", "content": strings.Repeat("file.txt\n", 80)},
			}},
			{"role": "user", "content": []map[string]any{{"type": "text", "text": "Continue next step"}}},
		},
	})
	// Test prune first
	pruneRule := model.ContextCompactRule{
		ID:                 2,
		UserID:             2,
		ModelPattern:       "claude-*",
		Strategy:           model.CompactStrategyPrune,
		TriggerTokens:      50,
		KeepRecentTurns:    1,
		MaxToolResultChars: 200,
	}
	pruned, pres := PreviewContextCompact(body, model.ProtocolAnthropicMessage, pruneRule)
	if !pres.Compacted {
		t.Fatalf("expected anthropic prune compaction")
	}
	if strings.Contains(string(pruned), `"type":"thinking"`) {
		t.Fatalf("expected older thinking block stripped: %s", string(pruned))
	}
	if !strings.Contains(string(pruned), `"tool_use"`) || !strings.Contains(string(pruned), `"tool_result"`) {
		t.Fatalf("expected tool_use/tool_result preserved")
	}

	// Test summarize maintains alternating roles before trailing user turn.
	sumRule := model.ContextCompactRule{
		ID:               3,
		UserID:           2,
		ModelPattern:     "claude-*",
		Strategy:         model.CompactStrategySummarize,
		TriggerTokens:    50,
		KeepRecentTurns:  1,
		SummaryModel:     "gpt-4o-mini",
		SummaryMaxTokens: 256,
	}
	sumOut, sres := PreviewContextCompact(body, model.ProtocolAnthropicMessage, sumRule)
	if !sres.Compacted || sres.StrategyUsed != model.CompactStrategySummarize {
		t.Fatalf("expected summarize compaction, got %+v", sres)
	}
	if gjson.GetBytes(sumOut, "messages.0.role").String() != "user" ||
		gjson.GetBytes(sumOut, "messages.1.role").String() != "assistant" ||
		gjson.GetBytes(sumOut, "messages.2.role").String() != "user" {
		t.Fatalf("expected alternating user/assistant/user roles, got %s", string(sumOut))
	}
}

func TestContextCompactSummarizeCacheAndHybridEscalation(t *testing.T) {
	orig := compactSummaryCaller
	defer func() { compactSummaryCaller = orig }()
	var calls atomic.Int32
	compactSummaryCaller = func(_ context.Context, _ int, _ string, _ string, _ int, _ string) (string, error) {
		calls.Add(1)
		return "Summary: key facts preserved.", nil
	}

	longText := strings.Repeat("Detailed discussion sentence about architecture and API contracts. ", 30)
	body, _ := json.Marshal(map[string]any{
		"model": "gpt-5",
		"messages": []map[string]any{
			{"role": "user", "content": longText},
			{"role": "assistant", "content": longText},
			{"role": "user", "content": "Follow up question"},
		},
	})
	rule := model.ContextCompactRule{
		ID:                 10,
		UserID:             99,
		ModelPattern:       "gpt-5",
		Strategy:           model.CompactStrategyHybrid,
		TriggerTokens:      100,
		KeepRecentTurns:    1,
		MaxToolResultChars: 500,
		SummaryModel:       "gpt-4o-mini",
		SummaryMaxTokens:   256,
	}

	_, r1 := PreviewContextCompact(body, model.ProtocolOpenAIChatCompletion, rule)
	if !r1.Compacted || r1.CacheHit || calls.Load() != 1 {
		t.Fatalf("first hybrid call expected 1 summary call & miss, got %+v calls=%d", r1, calls.Load())
	}
	_, r2 := PreviewContextCompact(body, model.ProtocolOpenAIChatCompletion, rule)
	if !r2.Compacted || !r2.CacheHit || calls.Load() != 1 {
		t.Fatalf("second hybrid call expected prefix cache hit with no extra call, got %+v calls=%d", r2, calls.Load())
	}
}
