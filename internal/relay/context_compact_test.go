package relay

import (
	"context"
	"encoding/json"
	"errors"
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

func TestEstimateRequestInputTokens_ResponsesAPI(t *testing.T) {
	instructions := strings.Repeat("Follow repository coding standards. ", 10)
	args := `{"command":"git diff HEAD~1 --stat","path":"` + strings.Repeat("a/b/", 40) + `"}`
	output := strings.Repeat("modified: internal/relay/context_compact.go +120 -30\n", 40)
	summary := strings.Repeat("Evaluating diff structure before applying patch. ", 10)

	body, _ := json.Marshal(map[string]any{
		"model":        "gpt-6.3-astra",
		"instructions": instructions,
		"input": []map[string]any{
			{"type": "message", "role": "user", "content": []map[string]any{{"type": "input_text", "text": "Inspect changes"}}},
			{"type": "reasoning", "summary": []map[string]any{{"type": "summary_text", "text": summary}}},
			{"type": "function_call", "call_id": "fc_1", "name": "shell", "arguments": args},
			{"type": "function_call_output", "call_id": "fc_1", "output": output},
			{"type": "function_call_output", "call_id": "fc_2", "output": []map[string]any{{"type": "input_text", "text": output}}},
		},
	})
	tokens := EstimateRequestInputTokens(body)
	// Output alone (twice) + instructions + args + summary is well over 500 tokens.
	if tokens < 500 {
		t.Fatalf("expected Responses API tokens >= 500 including instructions/arguments/output/summary, got %d", tokens)
	}

	// Ensure stripping output drastically reduces the count.
	bodyNoOut, _ := json.Marshal(map[string]any{
		"model":        "gpt-6.3-astra",
		"instructions": instructions,
		"input": []map[string]any{
			{"type": "message", "role": "user", "content": []map[string]any{{"type": "input_text", "text": "Inspect changes"}}},
			{"type": "function_call", "call_id": "fc_1", "name": "shell", "arguments": args},
		},
	})
	tokensNoOut := EstimateRequestInputTokens(bodyNoOut)
	if tokensNoOut >= tokens/2 {
		t.Fatalf("expected function_call_output to account for majority of tokens: with=%d without=%d", tokens, tokensNoOut)
	}
}

func TestContextCompact_ResponsesPrune(t *testing.T) {
	bigOut := strings.Repeat("LOG_LINE_0123456789_PAYLOAD\n", 160)
	bigUser := strings.Repeat("Background context sentence for old turn. ", 160)
	body, _ := json.Marshal(map[string]any{
		"model":        "gpt-6.3-astra",
		"instructions": "System instructions must remain intact.",
		"input": []map[string]any{
			{"type": "message", "role": "developer", "content": []map[string]any{{"type": "input_text", "text": "Dev rule stays."}}},
			{"type": "message", "role": "user", "content": []map[string]any{{"type": "input_text", "text": bigUser}}},
			{"type": "reasoning", "summary": []map[string]any{{"type": "summary_text", "text": "Old reasoning trace"}}},
			{"type": "function_call", "call_id": "fc_old", "name": "read_file", "arguments": `{"path":"a.go"}`},
			{"type": "function_call_output", "call_id": "fc_old", "output": bigOut},
			{"type": "message", "role": "user", "content": []map[string]any{{"type": "input_text", "text": "Recent user turn"}}},
			{"type": "function_call", "call_id": "fc_new", "name": "read_file", "arguments": `{"path":"b.go"}`},
			{"type": "function_call_output", "call_id": "fc_new", "output": bigOut},
		},
	})
	rule := model.ContextCompactRule{
		ID:                 21,
		UserID:             7,
		ModelPattern:       "gpt-6.3-astra",
		Strategy:           model.CompactStrategyPrune,
		TriggerTokens:      200,
		KeepRecentTurns:    2,
		MaxToolResultChars: 300,
	}
	out, res := PreviewContextCompact(body, model.ProtocolOpenAIResponse, rule)
	if !res.Compacted || res.StrategyUsed != model.CompactStrategyPrune {
		t.Fatalf("expected responses prune compaction, got %+v", res)
	}
	if res.TokensAfter >= res.TokensBefore {
		t.Fatalf("expected reduction: before=%d after=%d", res.TokensBefore, res.TokensAfter)
	}
	if gjson.GetBytes(out, "instructions").String() != "System instructions must remain intact." {
		t.Fatalf("instructions not preserved")
	}
	if gjson.GetBytes(out, "input.0.role").String() != "developer" {
		t.Fatalf("leading developer item not preserved: %s", string(out))
	}
	// Verify older reasoning stripped, older function_call + output kept paired & truncated.
	items := gjson.GetBytes(out, "input").Array()
	foundOldReasoning := false
	foundOldCall := false
	foundOldOut := false
	foundNewOutUntouched := false
	for _, it := range items {
		itType := it.Get("type").String()
		callID := it.Get("call_id").String()
		if itType == "reasoning" {
			foundOldReasoning = true
		}
		if itType == "function_call" && callID == "fc_old" {
			foundOldCall = true
		}
		if itType == "function_call_output" && callID == "fc_old" {
			foundOldOut = true
			if !strings.Contains(it.Get("output").String(), "[compacted: omitted") {
				t.Fatalf("expected older function_call_output truncated")
			}
		}
		if itType == "function_call_output" && callID == "fc_new" {
			if it.Get("output").String() == bigOut {
				foundNewOutUntouched = true
			}
		}
	}
	if foundOldReasoning {
		t.Fatalf("expected older reasoning item stripped")
	}
	if !foundOldCall || !foundOldOut {
		t.Fatalf("expected older function_call/output pair preserved")
	}
	if !foundNewOutUntouched {
		t.Fatalf("expected recent function_call_output left untouched")
	}
}

func TestContextCompact_ResponsesSummarizeAndHybrid(t *testing.T) {
	orig := compactSummaryCaller
	defer func() { compactSummaryCaller = orig }()
	var calls atomic.Int32
	compactSummaryCaller = func(_ context.Context, _ int, _ string, prompt string, _ int, _ string) (string, error) {
		calls.Add(1)
		if !strings.Contains(prompt, "function_call") {
			t.Fatalf("expected responses transcript to include function_call details")
		}
		return "Summary: inspected logs and narrowed root cause.", nil
	}

	longText := strings.Repeat("Detailed Responses API technical discussion sentence. ", 40)
	body, _ := json.Marshal(map[string]any{
		"model":        "gpt-6.3-astra",
		"instructions": "Keep these instructions.",
		"input": []map[string]any{
			{"type": "message", "role": "developer", "content": []map[string]any{{"type": "input_text", "text": "Leading dev msg"}}},
			{"type": "message", "role": "user", "content": []map[string]any{{"type": "input_text", "text": longText}}},
			{"type": "function_call", "call_id": "fc_s1", "name": "grep", "arguments": `{"q":"err"}`},
			{"type": "function_call_output", "call_id": "fc_s1", "output": strings.Repeat("match line\n", 80)},
			{"type": "message", "role": "user", "content": []map[string]any{{"type": "input_text", "text": "Final recent question"}}},
		},
	})
	rule := model.ContextCompactRule{
		ID:                 22,
		UserID:             88,
		ModelPattern:       "gpt-6.3-astra",
		Strategy:           model.CompactStrategyHybrid,
		TriggerTokens:      150,
		KeepRecentTurns:    1,
		MaxToolResultChars: 300,
		SummaryModel:       "deepseek-v4.1-flash-1214",
		SummaryMaxTokens:   256,
	}

	out1, r1 := PreviewContextCompact(body, model.ProtocolOpenAIResponse, rule)
	if !r1.Compacted || r1.CacheHit || calls.Load() != 1 {
		t.Fatalf("expected first responses hybrid call to summarize with miss, got %+v calls=%d", r1, calls.Load())
	}
	if gjson.GetBytes(out1, "instructions").String() != "Keep these instructions." {
		t.Fatalf("instructions lost after summarize")
	}
	if gjson.GetBytes(out1, "input.0.role").String() != "developer" ||
		!strings.Contains(gjson.GetBytes(out1, "input.1.content.0.text").String(), compactSummaryPrefixTag) ||
		gjson.GetBytes(out1, "input.2.content.0.text").String() != "Final recent question" {
		t.Fatalf("unexpected responses compacted layout: %s", string(out1))
	}

	_, r2 := PreviewContextCompact(body, model.ProtocolOpenAIResponse, rule)
	if !r2.Compacted || !r2.CacheHit || calls.Load() != 1 {
		t.Fatalf("expected prefix cache hit on second responses summarize call, got %+v calls=%d", r2, calls.Load())
	}

	// Verify graceful fallback to prune when summary caller errors.
	compactSummaryCaller = func(_ context.Context, _ int, _ string, _ string, _ int, _ string) (string, error) {
		return "", errors.New("upstream 503")
	}
	fallbackRule := rule
	fallbackRule.UserID = 89 // avoid cache hit from user 88
	fbOut, fbRes := PreviewContextCompact(body, model.ProtocolOpenAIResponse, fallbackRule)
	if !fbRes.Compacted || fbRes.StrategyUsed != model.CompactStrategyPrune {
		t.Fatalf("expected fallback to prune on summary error, got %+v", fbRes)
	}
	if !strings.Contains(string(fbOut), "[compacted: omitted") {
		t.Fatalf("expected fallback pruned output to contain truncation marker")
	}
}

func TestDryRunContextCompact_NoLLMBilling(t *testing.T) {
	orig := compactSummaryCaller
	defer func() { compactSummaryCaller = orig }()
	var calls atomic.Int32
	compactSummaryCaller = func(_ context.Context, _ int, _ string, _ string, _ int, _ string) (string, error) {
		calls.Add(1)
		return "should never be called", nil
	}

	body, _ := json.Marshal(map[string]any{
		"model": "gpt-6.3-astra",
		"input": []map[string]any{
			{"type": "message", "role": "user", "content": []map[string]any{{"type": "input_text", "text": strings.Repeat("word ", 200)}}},
			{"type": "function_call", "call_id": "fc_d", "name": "read", "arguments": `{}`},
			{"type": "function_call_output", "call_id": "fc_d", "output": strings.Repeat("log payload line\n", 120)},
			{"type": "message", "role": "user", "content": []map[string]any{{"type": "input_text", "text": "Latest"}}},
		},
	})

	// Below trigger threshold.
	belowRule := model.ContextCompactRule{ID: 30, UserID: 1, Strategy: model.CompactStrategyHybrid, TriggerTokens: 500000, KeepRecentTurns: 1, MaxToolResultChars: 300}
	_, bRes := DryRunContextCompact(body, model.ProtocolOpenAIResponse, belowRule)
	if bRes.Compacted || bRes.SkipReason != "below_trigger_threshold" || calls.Load() != 0 {
		t.Fatalf("expected below_trigger_threshold with 0 calls, got %+v calls=%d", bRes, calls.Load())
	}

	// Within keep_recent_turns.
	recentRule := model.ContextCompactRule{ID: 31, UserID: 1, Strategy: model.CompactStrategyHybrid, TriggerTokens: 50, KeepRecentTurns: 10, MaxToolResultChars: 300}
	_, rRes := DryRunContextCompact(body, model.ProtocolOpenAIResponse, recentRule)
	if rRes.Compacted || rRes.SkipReason != "within_keep_recent_turns" || calls.Load() != 0 {
		t.Fatalf("expected within_keep_recent_turns with 0 calls, got %+v calls=%d", rRes, calls.Load())
	}

	// Above threshold hybrid escalation -> WouldSummarize=true, 0 LLM calls.
	hybRule := model.ContextCompactRule{ID: 32, UserID: 1, Strategy: model.CompactStrategyHybrid, TriggerTokens: 100, KeepRecentTurns: 1, MaxToolResultChars: 300, SummaryMaxTokens: 256}
	_, hRes := DryRunContextCompact(body, model.ProtocolOpenAIResponse, hybRule)
	if !hRes.Compacted || !hRes.WouldSummarize || calls.Load() != 0 {
		t.Fatalf("expected dry-run hybrid WouldSummarize=true with 0 calls, got %+v calls=%d", hRes, calls.Load())
	}
}
