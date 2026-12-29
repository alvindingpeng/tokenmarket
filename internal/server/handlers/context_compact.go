package handlers

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/relay"
	"github.com/alvindingpeng/switchyard/internal/server/middleware"
	"github.com/alvindingpeng/switchyard/internal/server/resp"
	"github.com/alvindingpeng/switchyard/internal/server/router"
	"github.com/gin-gonic/gin"
)

func init() {
	router.NewGroupRouter("/api/v1/context-compact").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("/rules", http.MethodGet).
				Handle(listContextCompactRules),
		).
		AddRoute(
			router.NewRoute("/rules", http.MethodPost).
				Use(middleware.RequireJSON()).
				Handle(createContextCompactRule),
		).
		AddRoute(
			router.NewRoute("/rules/:id", http.MethodPut).
				Use(middleware.RequireJSON()).
				Handle(updateContextCompactRule),
		).
		AddRoute(
			router.NewRoute("/rules/:id", http.MethodDelete).
				Handle(deleteContextCompactRule),
		).
		AddRoute(
			router.NewRoute("/preview", http.MethodPost).
				Use(middleware.RequireJSON()).
				Handle(previewContextCompactRule),
		)
}

func listContextCompactRules(c *gin.Context) {
	userID, _ := middleware.CurrentUser(c)
	items, err := op.ContextCompactRuleList(c.Request.Context(), userID)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	var totalTriggers, totalSaved int64
	for _, r := range items {
		totalTriggers += r.TriggerCount
		totalSaved += r.TokensSaved
	}
	resp.Success(c, gin.H{
		"items":              items,
		"total_triggers":     totalTriggers,
		"total_tokens_saved": totalSaved,
	})
}

func createContextCompactRule(c *gin.Context) {
	var input op.ContextCompactRuleInput
	if err := c.ShouldBindJSON(&input); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	rule, err := op.ContextCompactRuleCreate(c.Request.Context(), userID, input)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, rule)
}

func updateContextCompactRule(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	var input op.ContextCompactRuleInput
	if err := c.ShouldBindJSON(&input); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	rule, err := op.ContextCompactRuleUpdate(c.Request.Context(), userID, uint(id), input)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, rule)
}

func deleteContextCompactRule(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	if err := op.ContextCompactRuleDelete(c.Request.Context(), userID, uint(id)); err != nil {
		resp.Error(c, http.StatusNotFound, err.Error())
		return
	}
	resp.Success(c, gin.H{"deleted": id})
}

type contextCompactPreviewRequest struct {
	RuleID        uint                        `json:"rule_id"`
	Rule          *op.ContextCompactRuleInput `json:"rule"`
	Protocol      string                      `json:"protocol"`
	Payload       json.RawMessage             `json:"payload"`
	SampleTurns   int                         `json:"sample_turns"`
	SampleToolLen int                         `json:"sample_tool_len"`
}

func clampPreviewInt(v, def, minVal, maxVal int) int {
	if v <= 0 {
		return def
	}
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func buildPreviewSamplePayload(protocolName, modelName string, turns, toolLen int) []byte {
	const logLine = "2026-12-29T10:12:34Z INFO relay upstream request processed latency_ms=142 tokens_in=4821 tokens_out=312 status=200\n"
	repeats := max(1, (toolLen/len(logLine))+1)
	toolOutput := strings.Repeat(logLine, repeats)
	if len(toolOutput) > toolLen {
		toolOutput = toolOutput[:toolLen]
	}

	switch protocolName {
	case "openai":
		msgs := make([]map[string]any, 0, turns*2+2)
		msgs = append(msgs, map[string]any{"role": "system", "content": "You are a helpful coding assistant."})
		for i := 1; i <= turns; i++ {
			id := "call_" + strconv.Itoa(i)
			msgs = append(msgs,
				map[string]any{"role": "user", "content": "Analyze relay logs step " + strconv.Itoa(i) + " and summarize anomalies."},
				map[string]any{
					"role":    "assistant",
					"content": "",
					"tool_calls": []map[string]any{
						{"id": id, "type": "function", "function": map[string]any{"name": "read_log", "arguments": `{"segment":` + strconv.Itoa(i) + `}`}},
					},
				},
				map[string]any{"role": "tool", "tool_call_id": id, "content": toolOutput},
			)
		}
		msgs = append(msgs, map[string]any{"role": "user", "content": "Give me the final root-cause summary."})
		b, _ := json.Marshal(map[string]any{"model": modelName, "messages": msgs})
		return b
	case "anthropic":
		msgs := make([]map[string]any, 0, turns*2+1)
		for i := 1; i <= turns; i++ {
			id := "tu_" + strconv.Itoa(i)
			msgs = append(msgs,
				map[string]any{"role": "assistant", "content": []map[string]any{
					{"type": "thinking", "thinking": "Checking segment " + strconv.Itoa(i) + " for latency spikes."},
					{"type": "tool_use", "id": id, "name": "read_log", "input": map[string]any{"segment": i}},
				}},
				map[string]any{"role": "user", "content": []map[string]any{
					{"type": "tool_result", "tool_use_id": id, "content": toolOutput},
				}},
			)
		}
		msgs = append([]map[string]any{{"role": "user", "content": []map[string]any{{"type": "text", "text": "Start log audit."}}}}, msgs...)
		b, _ := json.Marshal(map[string]any{"model": modelName, "system": "You are a helpful coding assistant.", "messages": msgs})
		return b
	default: // "responses"
		items := make([]map[string]any, 0, turns*3+2)
		items = append(items, map[string]any{
			"type":    "message",
			"role":    "developer",
			"content": []map[string]any{{"type": "input_text", "text": "Follow coding and incident response standards."}},
		})
		for i := 1; i <= turns; i++ {
			id := "fc_" + strconv.Itoa(i)
			items = append(items,
				map[string]any{"type": "reasoning", "summary": []map[string]any{{"type": "summary_text", "text": "Inspecting log batch " + strconv.Itoa(i) + "."}}},
				map[string]any{"type": "function_call", "call_id": id, "name": "shell", "arguments": `{"cmd":"cat segment_` + strconv.Itoa(i) + `.log"}`},
				map[string]any{"type": "function_call_output", "call_id": id, "output": toolOutput},
			)
		}
		items = append(items, map[string]any{
			"type":    "message",
			"role":    "user",
			"content": []map[string]any{{"type": "input_text", "text": "Provide the final summary and fix recommendation."}},
		})
		b, _ := json.Marshal(map[string]any{
			"model":        modelName,
			"instructions": "You are a helpful coding assistant.",
			"input":        items,
		})
		return b
	}
}

func previewContextCompactRule(c *gin.Context) {
	var req contextCompactPreviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, _ := middleware.CurrentUser(c)

	var rule model.ContextCompactRule
	switch {
	case req.RuleID > 0:
		items, err := op.ContextCompactRuleList(c.Request.Context(), userID)
		if err != nil {
			resp.Error(c, http.StatusInternalServerError, err.Error())
			return
		}
		found := false
		for _, it := range items {
			if it.ID == req.RuleID {
				rule = it
				found = true
				break
			}
		}
		if !found {
			resp.Error(c, http.StatusNotFound, "rule not found")
			return
		}
	case req.Rule != nil:
		strategy := strings.ToLower(strings.TrimSpace(req.Rule.Strategy))
		if strategy == "" {
			strategy = model.CompactStrategyHybrid
		}
		if !model.ValidCompactStrategy(strategy) {
			resp.Error(c, http.StatusBadRequest, "invalid strategy: must be prune, summarize, or hybrid")
			return
		}
		pat := strings.TrimSpace(req.Rule.ModelPattern)
		if pat == "" {
			pat = "*"
		}
		rule = model.ContextCompactRule{
			UserID:             userID,
			ModelPattern:       pat,
			Enabled:            true,
			Strategy:           strategy,
			TriggerTokens:      clampPreviewInt(req.Rule.TriggerTokens, 32000, 1000, 2000000),
			KeepRecentTurns:    clampPreviewInt(req.Rule.KeepRecentTurns, 6, 1, 100),
			MaxToolResultChars: clampPreviewInt(req.Rule.MaxToolResultChars, 1200, 200, 50000),
			SummaryModel:       strings.TrimSpace(req.Rule.SummaryModel),
			SummaryMaxTokens:   clampPreviewInt(req.Rule.SummaryMaxTokens, 1024, 128, 8192),
			SummaryPrompt:      strings.TrimSpace(req.Rule.SummaryPrompt),
		}
	default:
		resp.Error(c, http.StatusBadRequest, "rule_id or rule is required")
		return
	}

	protoName := strings.ToLower(strings.TrimSpace(req.Protocol))
	var proto model.Protocol
	switch protoName {
	case "openai", "chat":
		protoName = "openai"
		proto = model.ProtocolOpenAIChatCompletion
	case "anthropic", "messages":
		protoName = "anthropic"
		proto = model.ProtocolAnthropicMessage
	default:
		protoName = "responses"
		proto = model.ProtocolOpenAIResponse
	}

	var body []byte
	if len(bytes.TrimSpace(req.Payload)) > 0 {
		body = req.Payload
	} else {
		sampleTurns := clampPreviewInt(req.SampleTurns, 18, 4, 60)
		sampleToolLen := clampPreviewInt(req.SampleToolLen, 10000, 1000, 40000)
		modelName := rule.ModelPattern
		if modelName == "" || strings.Contains(modelName, "*") {
			modelName = "gpt-5"
		}
		body = buildPreviewSamplePayload(protoName, modelName, sampleTurns, sampleToolLen)
	}

	_, res := relay.DryRunContextCompact(body, proto, rule)
	reason := res.SkipReason
	if res.Compacted {
		reason = "compacted"
	} else if reason == "" {
		reason = "no_reducible_content"
	}
	var savedPct float64
	if res.TokensBefore > 0 && res.TokensSaved > 0 {
		savedPct = math.Round(float64(res.TokensSaved)*1000.0/float64(res.TokensBefore)) / 10.0
	}

	resp.Success(c, gin.H{
		"protocol":          protoName,
		"model_pattern":     rule.ModelPattern,
		"trigger_tokens":    rule.TriggerTokens,
		"keep_recent_turns": rule.KeepRecentTurns,
		"tokens_before":     res.TokensBefore,
		"tokens_after":      res.TokensAfter,
		"tokens_saved":      res.TokensSaved,
		"saved_percent":     savedPct,
		"compacted":         res.Compacted,
		"strategy_used":     res.StrategyUsed,
		"would_summarize":   res.WouldSummarize,
		"reason":            reason,
	})
}
