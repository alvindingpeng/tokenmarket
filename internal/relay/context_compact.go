package relay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alvindingpeng/switchyard/internal/cluster"
	"github.com/alvindingpeng/switchyard/internal/conf"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/charmbracelet/log"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	defaultCompactSummarySystemPrompt = "You are a precise technical context compressor. Summarize the prior conversation concisely, preserving key user goals, architectural decisions, exact file paths, symbol names, errors resolved, constraints, and pending tasks. Do not invent facts."
	compactSummaryCacheMax            = 512
	compactSummaryCacheTTL            = 2 * time.Hour
	compactSummaryPrefixTag           = "[Context Summary — Earlier conversation compacted]"
	compactInternalHeader             = "X-Switchyard-Internal-Compact"
)

// ContextCompactResult summarizes what the context compression engine did for a request.
type ContextCompactResult struct {
	Compacted      bool
	RuleID         uint
	StrategyUsed   string
	TokensBefore   int64
	TokensAfter    int64
	TokensSaved    int64
	CacheHit       bool
	WouldSummarize bool
	SkipReason     string
}

// summaryCallerFunc executes a summary LLM call; swappable in unit tests.
type summaryCallerFunc func(ctx context.Context, apiKeyID int, summaryModel string, promptText string, maxTokens int, customSystem string) (string, error)

var (
	compactSummaryCaller summaryCallerFunc = defaultSummaryCaller

	compactCacheMu  sync.Mutex
	compactCacheMap = make(map[string]compactCacheEntry)
)

type compactCacheEntry struct {
	summary   string
	expiresAt time.Time
}

func compactCacheGet(key string) (string, bool) {
	now := time.Now()
	compactCacheMu.Lock()
	if ent, ok := compactCacheMap[key]; ok {
		if ent.expiresAt.After(now) {
			compactCacheMu.Unlock()
			return ent.summary, true
		}
		delete(compactCacheMap, key)
	}
	compactCacheMu.Unlock()

	if rc := cluster.Redis(); rc != nil && rc.Enabled() {
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()
		if val, err := rc.Get(ctx, "compact:sum:"+key); err == nil && strings.TrimSpace(val) != "" {
			compactCacheMu.Lock()
			if len(compactCacheMap) >= compactSummaryCacheMax {
				for k := range compactCacheMap {
					delete(compactCacheMap, k)
					break
				}
			}
			compactCacheMap[key] = compactCacheEntry{summary: val, expiresAt: now.Add(compactSummaryCacheTTL)}
			compactCacheMu.Unlock()
			return val, true
		}
	}
	return "", false
}

func compactCacheSet(key, summary string) {
	if strings.TrimSpace(summary) == "" {
		return
	}
	now := time.Now()
	compactCacheMu.Lock()
	if len(compactCacheMap) >= compactSummaryCacheMax {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range compactCacheMap {
			if v.expiresAt.Before(now) {
				delete(compactCacheMap, k)
				continue
			}
			if oldestKey == "" || v.expiresAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.expiresAt
			}
		}
		if len(compactCacheMap) >= compactSummaryCacheMax && oldestKey != "" {
			delete(compactCacheMap, oldestKey)
		}
	}
	compactCacheMap[key] = compactCacheEntry{summary: summary, expiresAt: now.Add(compactSummaryCacheTTL)}
	compactCacheMu.Unlock()

	if rc := cluster.Redis(); rc != nil && rc.Enabled() {
		go func(k, v string) {
			ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
			defer cancel()
			_ = rc.Set(ctx, "compact:sum:"+k, v, compactSummaryCacheTTL)
		}(key, summary)
	}
}

func defaultSummaryCaller(ctx context.Context, apiKeyID int, summaryModel, promptText string, maxTokens int, customSystem string) (string, error) {
	if apiKeyID <= 0 || strings.TrimSpace(summaryModel) == "" {
		return "", fmt.Errorf("summary call requires api_key_id and summary_model")
	}
	token, err := op.APIKeyIssueReplayToken(apiKeyID, 2*time.Minute)
	if err != nil {
		return "", err
	}
	sys := strings.TrimSpace(customSystem)
	if sys == "" {
		sys = defaultCompactSummarySystemPrompt
	}
	if maxTokens < 128 {
		maxTokens = 1024
	}
	payload, err := json.Marshal(map[string]any{
		"model":       summaryModel,
		"temperature": 0.2,
		"max_tokens":  maxTokens,
		"stream":      false,
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": promptText},
		},
	})
	if err != nil {
		return "", err
	}
	callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	target := fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", conf.AppConfig.Server.Port)
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, target, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(compactInternalHeader, "1")
	req.Header.Set("X-Switchyard-Compact", "off")

	client := &http.Client{Timeout: 25 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("summary HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	text := strings.TrimSpace(gjson.GetBytes(body, "choices.0.message.content").String())
	if text == "" {
		return "", fmt.Errorf("summary response returned empty content")
	}
	return text, nil
}

func isCompactOptedOut(h http.Header) bool {
	if h == nil {
		return false
	}
	if h.Get(compactInternalHeader) == "1" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(h.Get("X-Switchyard-Compact"))) {
	case "off", "false", "0", "none", "skip":
		return true
	}
	return false
}

// ApplyContextCompact inspects a relay request against the user's per-model compression rules
// and applies prune/summarize/hybrid compaction when token count exceeds trigger_tokens.
func ApplyContextCompact(c *gin.Context, rawBody []byte, protocol model.Protocol, userID uint, apiKeyID int, modelName string) ([]byte, ContextCompactResult) {
	if c == nil || isCompactOptedOut(c.Request.Header) || userID == 0 || len(rawBody) == 0 {
		return rawBody, ContextCompactResult{}
	}
	if protocol != model.ProtocolOpenAIChatCompletion &&
		protocol != model.ProtocolAnthropicMessage &&
		protocol != model.ProtocolOpenAIResponse {
		return rawBody, ContextCompactResult{}
	}
	rule, ok := op.ContextCompactMatchRule(c.Request.Context(), userID, modelName)
	if !ok {
		return rawBody, ContextCompactResult{}
	}
	outBody, res := runContextCompact(c.Request.Context(), rawBody, protocol, rule, userID, apiKeyID, modelName, false)
	if res.Compacted {
		log.Info("context compact applied",
			"rule_id", res.RuleID,
			"user_id", userID,
			"model", modelName,
			"protocol", protocol,
			"strategy", res.StrategyUsed,
			"tokens_before", res.TokensBefore,
			"tokens_after", res.TokensAfter,
			"tokens_saved", res.TokensSaved,
			"cache_hit", res.CacheHit,
		)
		c.Header("X-Switchyard-Compacted", "1")
		c.Header("X-Switchyard-Tokens-Before", strconv.FormatInt(res.TokensBefore, 10))
		c.Header("X-Switchyard-Tokens-After", strconv.FormatInt(res.TokensAfter, 10))
		c.Header("X-Switchyard-Compact-Strategy", res.StrategyUsed)
		if res.TokensSaved > 0 {
			go op.ContextCompactRecordSavings(res.RuleID, res.TokensSaved)
		}
	}
	return outBody, res
}

// PreviewContextCompact executes compaction for a given rule without touching headers or DB stats.
func PreviewContextCompact(body []byte, protocol model.Protocol, rule model.ContextCompactRule) ([]byte, ContextCompactResult) {
	return runContextCompact(context.Background(), body, protocol, rule, rule.UserID, 0, rule.ModelPattern, false)
}

// DryRunContextCompact simulates compaction without invoking any upstream summary LLM or mutating DB/cache state.
func DryRunContextCompact(body []byte, protocol model.Protocol, rule model.ContextCompactRule) ([]byte, ContextCompactResult) {
	return runContextCompact(context.Background(), body, protocol, rule, rule.UserID, 0, rule.ModelPattern, true)
}

func dryRunPlaceholderSummary(maxTokens int) string {
	targetWords := min(max(maxTokens/4, 32), 180)
	var b strings.Builder
	b.WriteString("[Dry-run simulated summary placeholder preserving goals, file paths, decisions, and pending tasks.")
	for i := 0; i < targetWords/6; i++ {
		b.WriteString(" Key technical fact retained.")
	}
	b.WriteByte(']')
	return b.String()
}

func runContextCompact(ctx context.Context, rawBody []byte, protocol model.Protocol, rule model.ContextCompactRule, userID uint, apiKeyID int, requestModel string, dryRun bool) ([]byte, ContextCompactResult) {
	if !gjson.ValidBytes(rawBody) {
		return rawBody, ContextCompactResult{RuleID: rule.ID, SkipReason: "invalid_body"}
	}
	before := EstimateRequestInputTokens(rawBody)
	if before < int64(rule.TriggerTokens) {
		return rawBody, ContextCompactResult{
			RuleID:       rule.ID,
			TokensBefore: before,
			TokensAfter:  before,
			SkipReason:   "below_trigger_threshold",
		}
	}

	switch protocol {
	case model.ProtocolOpenAIResponse:
		return compactResponsesBody(ctx, rawBody, rule, userID, apiKeyID, requestModel, before, dryRun)
	case model.ProtocolAnthropicMessage:
		return compactMessagesBody(ctx, rawBody, true, rule, userID, apiKeyID, requestModel, before, dryRun)
	default:
		return compactMessagesBody(ctx, rawBody, false, rule, userID, apiKeyID, requestModel, before, dryRun)
	}
}

func truncateMiddle(s string, maxChars int) (string, bool) {
	if maxChars <= 0 {
		maxChars = 1200
	}
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s, false
	}
	headLen := (maxChars * 60) / 100
	tailLen := (maxChars * 25) / 100
	if headLen < 50 {
		headLen = min(len(runes), maxChars/2)
	}
	if tailLen < 20 {
		tailLen = 0
	}
	omitted := len(runes) - headLen - tailLen
	if omitted <= 0 {
		return s, false
	}
	marker := fmt.Sprintf("\n... [compacted: omitted %d chars] ...\n", omitted)
	if tailLen == 0 {
		return string(runes[:headLen]) + marker, true
	}
	return string(runes[:headLen]) + marker + string(runes[len(runes)-tailLen:]), true
}

func getRole(msg map[string]any) string {
	r, _ := msg["role"].(string)
	return strings.ToLower(strings.TrimSpace(r))
}

func hasOpenAIToolCalls(msg map[string]any) bool {
	if tc, ok := msg["tool_calls"].([]any); ok && len(tc) > 0 {
		return true
	}
	return false
}

func anthropicHasBlockType(msg map[string]any, target string) bool {
	arr, ok := msg["content"].([]any)
	if !ok {
		return false
	}
	for _, item := range arr {
		if m, ok := item.(map[string]any); ok {
			if t, _ := m["type"].(string); t == target {
				return true
			}
		}
	}
	return false
}

// groupTurns groups messages into indivisible units so tool call/result pairs are never split.
func groupTurns(msgs []map[string]any, isAnthropic bool) [][]map[string]any {
	var units [][]map[string]any
	for i := 0; i < len(msgs); {
		cur := msgs[i]
		role := getRole(cur)
		if !isAnthropic && role == "assistant" && hasOpenAIToolCalls(cur) {
			unit := []map[string]any{cur}
			j := i + 1
			for j < len(msgs) && getRole(msgs[j]) == "tool" {
				unit = append(unit, msgs[j])
				j++
			}
			units = append(units, unit)
			i = j
			continue
		}
		if isAnthropic && role == "assistant" && anthropicHasBlockType(cur, "tool_use") {
			unit := []map[string]any{cur}
			j := i + 1
			if j < len(msgs) && getRole(msgs[j]) == "user" && anthropicHasBlockType(msgs[j], "tool_result") {
				unit = append(unit, msgs[j])
				j++
			}
			units = append(units, unit)
			i = j
			continue
		}
		units = append(units, []map[string]any{cur})
		i++
	}
	return units
}

func cloneJSONMap(src map[string]any) map[string]any {
	b, err := json.Marshal(src)
	if err != nil {
		return src
	}
	var dst map[string]any
	if json.Unmarshal(b, &dst) != nil {
		return src
	}
	return dst
}

func pruneUnit(unit []map[string]any, isAnthropic bool, maxToolChars int) ([][]map[string]any, bool) {
	maxTextChars := max(4000, maxToolChars*3)
	changed := false
	out := make([]map[string]any, 0, len(unit))
	for _, rawMsg := range unit {
		msg := cloneJSONMap(rawMsg)
		role := getRole(msg)
		if !isAnthropic {
			if _, ok := msg["reasoning_content"]; ok {
				delete(msg, "reasoning_content")
				changed = true
			}
			if role == "tool" {
				if s, ok := msg["content"].(string); ok {
					if tr, did := truncateMiddle(s, maxToolChars); did {
						msg["content"] = tr
						changed = true
					}
				}
			} else if s, ok := msg["content"].(string); ok && len([]rune(s)) > maxTextChars {
				if tr, did := truncateMiddle(s, maxTextChars); did {
					msg["content"] = tr
					changed = true
				}
			}
		} else {
			if arr, ok := msg["content"].([]any); ok {
				nextArr := make([]any, 0, len(arr))
				for _, blk := range arr {
					bm, ok := blk.(map[string]any)
					if !ok {
						nextArr = append(nextArr, blk)
						continue
					}
					bType, _ := bm["type"].(string)
					if bType == "thinking" || bType == "redacted_thinking" {
						changed = true
						continue
					}
					if bType == "tool_result" {
						switch cv := bm["content"].(type) {
						case string:
							if tr, did := truncateMiddle(cv, maxToolChars); did {
								bm["content"] = tr
								changed = true
							}
						case []any:
							for _, inner := range cv {
								if im, ok := inner.(map[string]any); ok {
									if txt, ok := im["text"].(string); ok {
										if tr, did := truncateMiddle(txt, maxToolChars); did {
											im["text"] = tr
											changed = true
										}
									}
								}
							}
						}
					} else if bType == "text" {
						if txt, ok := bm["text"].(string); ok && len([]rune(txt)) > maxTextChars {
							if tr, did := truncateMiddle(txt, maxTextChars); did {
								bm["text"] = tr
								changed = true
							}
						}
					}
					nextArr = append(nextArr, bm)
				}
				if len(nextArr) == 0 {
					nextArr = append(nextArr, map[string]any{"type": "text", "text": "[omitted]"})
				}
				msg["content"] = nextArr
			} else if s, ok := msg["content"].(string); ok && len([]rune(s)) > maxTextChars {
				if tr, did := truncateMiddle(s, maxTextChars); did {
					msg["content"] = tr
					changed = true
				}
			}
		}
		out = append(out, msg)
	}
	return [][]map[string]any{out}, changed
}

func flattenUnits(units [][]map[string]any) []map[string]any {
	var out []map[string]any
	for _, u := range units {
		out = append(out, u...)
	}
	return out
}

func buildTranscriptForSummary(units [][]map[string]any) string {
	var b strings.Builder
	for _, u := range units {
		for _, m := range u {
			role := getRole(m)
			fmt.Fprintf(&b, "### %s\n", strings.ToUpper(role))
			switch c := m["content"].(type) {
			case string:
				tr, _ := truncateMiddle(c, 2500)
				b.WriteString(tr)
			case []any:
				for _, blk := range c {
					if bm, ok := blk.(map[string]any); ok {
						bt, _ := bm["type"].(string)
						if bt == "text" {
							if txt, ok := bm["text"].(string); ok {
								tr, _ := truncateMiddle(txt, 2500)
								b.WriteString(tr)
							}
						} else if bt == "tool_use" {
							name, _ := bm["name"].(string)
							fmt.Fprintf(&b, "[tool_use: %s]", name)
						} else if bt == "tool_result" {
							raw, _ := json.Marshal(bm["content"])
							tr, _ := truncateMiddle(string(raw), 1000)
							fmt.Fprintf(&b, "[tool_result: %s]", tr)
						}
						b.WriteByte('\n')
					}
				}
			}
			b.WriteString("\n\n")
			if b.Len() > 64000 {
				b.WriteString("... [transcript truncated for summary]\n")
				return b.String()
			}
		}
	}
	return b.String()
}

func compactMessagesBody(
	ctx context.Context,
	rawBody []byte,
	isAnthropic bool,
	rule model.ContextCompactRule,
	userID uint,
	apiKeyID int,
	requestModel string,
	before int64,
	dryRun bool,
) ([]byte, ContextCompactResult) {
	msgsRaw := gjson.GetBytes(rawBody, "messages")
	if !msgsRaw.IsArray() {
		return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "invalid_body"}
	}
	var allMsgs []map[string]any
	if err := json.Unmarshal([]byte(msgsRaw.Raw), &allMsgs); err != nil || len(allMsgs) == 0 {
		return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "invalid_body"}
	}

	var leadingSys []map[string]any
	convStart := 0
	if !isAnthropic {
		for convStart < len(allMsgs) {
			r := getRole(allMsgs[convStart])
			if r == "system" || r == "developer" {
				leadingSys = append(leadingSys, allMsgs[convStart])
				convStart++
				continue
			}
			break
		}
	}
	convMsgs := allMsgs[convStart:]
	units := groupTurns(convMsgs, isAnthropic)
	keepRecent := rule.KeepRecentTurns
	if keepRecent < 1 {
		keepRecent = 1
	}
	if len(units) <= keepRecent {
		return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "within_keep_recent_turns"}
	}
	splitIdx := len(units) - keepRecent
	olderUnits := units[:splitIdx]
	recentUnits := units[splitIdx:]

	buildBody := func(older [][]map[string]any, recent [][]map[string]any) ([]byte, bool) {
		merged := make([]map[string]any, 0, len(leadingSys)+len(convMsgs))
		merged = append(merged, leadingSys...)
		merged = append(merged, flattenUnits(older)...)
		merged = append(merged, flattenUnits(recent)...)
		next, err := sjson.SetBytes(rawBody, "messages", merged)
		if err != nil {
			return rawBody, false
		}
		return next, true
	}

	// Step A: Prune older units (used directly for prune, or first pass for hybrid).
	prunedOlder := olderUnits
	pruneChanged := false
	var prunedBody []byte
	var prunedOK bool
	var afterPrune int64 = before
	if rule.Strategy == model.CompactStrategyPrune || rule.Strategy == model.CompactStrategyHybrid {
		nextOlder := make([][]map[string]any, 0, len(olderUnits))
		for _, u := range olderUnits {
			pu, did := pruneUnit(u, isAnthropic, rule.MaxToolResultChars)
			nextOlder = append(nextOlder, pu...)
			if did {
				pruneChanged = true
			}
		}
		prunedOlder = nextOlder
		prunedBody, prunedOK = buildBody(prunedOlder, recentUnits)
		if prunedOK && pruneChanged {
			afterPrune = EstimateRequestInputTokens(prunedBody)
			if rule.Strategy == model.CompactStrategyPrune || afterPrune <= int64(rule.TriggerTokens) {
				if afterPrune < before {
					return prunedBody, ContextCompactResult{
						Compacted:    true,
						RuleID:       rule.ID,
						StrategyUsed: model.CompactStrategyPrune,
						TokensBefore: before,
						TokensAfter:  afterPrune,
						TokensSaved:  before - afterPrune,
					}
				}
				if rule.Strategy == model.CompactStrategyPrune {
					return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "no_reducible_content"}
				}
			}
		} else if rule.Strategy == model.CompactStrategyPrune {
			return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "no_reducible_content"}
		}
	}

	// Step B: Summarize older units using prefix-cached summary model call (skipped in dryRun).
	transcript := buildTranscriptForSummary(prunedOlder)
	summaryModel := strings.TrimSpace(rule.SummaryModel)
	if summaryModel == "" {
		summaryModel = requestModel
	}
	var summaryText string
	cacheHit := false
	if dryRun {
		if rule.Strategy == model.CompactStrategyHybrid && pruneChanged && prunedOK && afterPrune < before {
			return prunedBody, ContextCompactResult{
				Compacted:      true,
				RuleID:         rule.ID,
				StrategyUsed:   model.CompactStrategyHybrid,
				TokensBefore:   before,
				TokensAfter:    afterPrune,
				TokensSaved:    before - afterPrune,
				WouldSummarize: true,
			}
		}
		summaryText = dryRunPlaceholderSummary(rule.SummaryMaxTokens)
	} else {
		hashInput := fmt.Sprintf("%d|%s|%s|%s", userID, summaryModel, rule.SummaryPrompt, transcript)
		sum := sha256.Sum256([]byte(hashInput))
		cacheKey := hex.EncodeToString(sum[:])

		var ok bool
		summaryText, ok = compactCacheGet(cacheKey)
		if ok {
			cacheHit = true
		} else {
			var err error
			summaryText, err = compactSummaryCaller(
				ctx,
				apiKeyID,
				summaryModel,
				"Summarize the following earlier conversation turns:\n\n"+transcript,
				rule.SummaryMaxTokens,
				rule.SummaryPrompt,
			)
			if err != nil {
				log.Warn("context compact summary failed",
					"rule_id", rule.ID,
					"user_id", userID,
					"model", requestModel,
					"summary_model", summaryModel,
					"fallback_pruned", pruneChanged,
					"err", err,
				)
				// Graceful fallback to prune result so summarization failure never breaks inference.
				if pruneChanged && prunedOK && afterPrune < before {
					return prunedBody, ContextCompactResult{
						Compacted:    true,
						RuleID:       rule.ID,
						StrategyUsed: model.CompactStrategyPrune,
						TokensBefore: before,
						TokensAfter:  afterPrune,
						TokensSaved:  before - afterPrune,
					}
				}
				return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "no_reducible_content"}
			}
			compactCacheSet(cacheKey, summaryText)
		}
	}

	summaryContent := compactSummaryPrefixTag + "\n" + strings.TrimSpace(summaryText)
	var summaryMsgs []map[string]any
	if isAnthropic {
		summaryMsgs = append(summaryMsgs, map[string]any{
			"role":    "user",
			"content": []map[string]any{{"type": "text", "text": summaryContent}},
		})
		// Maintain Anthropic's strict alternating user/assistant turn invariant.
		if len(recentUnits) > 0 && len(recentUnits[0]) > 0 && getRole(recentUnits[0][0]) == "user" {
			summaryMsgs = append(summaryMsgs, map[string]any{
				"role":    "assistant",
				"content": []map[string]any{{"type": "text", "text": "Understood. I have the context summary and will continue from here."}},
			})
		}
	} else {
		summaryMsgs = append(summaryMsgs, map[string]any{
			"role":    "system",
			"content": summaryContent,
		})
	}

	nextBody, built := buildBody([][]map[string]any{summaryMsgs}, recentUnits)
	if !built {
		return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "no_reducible_content"}
	}
	after := EstimateRequestInputTokens(nextBody)
	if after >= before {
		return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "no_reducible_content"}
	}
	used := model.CompactStrategySummarize
	if rule.Strategy == model.CompactStrategyHybrid && pruneChanged {
		used = model.CompactStrategyHybrid
	}
	return nextBody, ContextCompactResult{
		Compacted:      true,
		RuleID:         rule.ID,
		StrategyUsed:   used,
		TokensBefore:   before,
		TokensAfter:    after,
		TokensSaved:    before - after,
		CacheHit:       cacheHit,
		WouldSummarize: dryRun,
	}
}

func getItemType(item map[string]any) string {
	t, _ := item["type"].(string)
	return strings.ToLower(strings.TrimSpace(t))
}

func isResponsesToolCall(item map[string]any) bool {
	t := getItemType(item)
	return t == "function_call" || t == "custom_tool_call"
}

func isResponsesToolOutput(item map[string]any) bool {
	t := getItemType(item)
	return t == "function_call_output" || t == "custom_tool_call_output"
}

// groupResponsesTurns groups OpenAI Responses API input[] items into indivisible atomic units
// so reasoning + function_call/custom_tool_call + function_call_output/custom_tool_call_output
// sequences are never split mid-pair.
func groupResponsesTurns(items []map[string]any) [][]map[string]any {
	var units [][]map[string]any
	for i := 0; i < len(items); {
		t := getItemType(items[i])
		if t == "reasoning" && i+1 < len(items) && isResponsesToolCall(items[i+1]) {
			unit := []map[string]any{items[i]}
			j := i + 1
			for j < len(items) && isResponsesToolCall(items[j]) {
				unit = append(unit, items[j])
				j++
			}
			for j < len(items) && isResponsesToolOutput(items[j]) {
				unit = append(unit, items[j])
				j++
			}
			units = append(units, unit)
			i = j
			continue
		}
		if isResponsesToolCall(items[i]) {
			unit := []map[string]any{items[i]}
			j := i + 1
			for j < len(items) && isResponsesToolCall(items[j]) {
				unit = append(unit, items[j])
				j++
			}
			for j < len(items) && isResponsesToolOutput(items[j]) {
				unit = append(unit, items[j])
				j++
			}
			units = append(units, unit)
			i = j
			continue
		}
		units = append(units, []map[string]any{items[i]})
		i++
	}
	return units
}

func truncateTextParts(arr []any, maxChars int, partTypes map[string]bool) bool {
	changed := false
	for _, blk := range arr {
		bm, ok := blk.(map[string]any)
		if !ok {
			continue
		}
		bt, _ := bm["type"].(string)
		if partTypes != nil && !partTypes[strings.ToLower(strings.TrimSpace(bt))] {
			continue
		}
		if txt, ok := bm["text"].(string); ok {
			if tr, did := truncateMiddle(txt, maxChars); did {
				bm["text"] = tr
				changed = true
			}
		}
	}
	return changed
}

var responsesTextPartTypes = map[string]bool{
	"input_text":  true,
	"output_text": true,
	"text":        true,
}

func pruneResponsesUnit(unit []map[string]any, maxToolChars int) ([][]map[string]any, bool) {
	maxTextChars := max(4000, maxToolChars*3)
	changed := false
	out := make([]map[string]any, 0, len(unit))
	for _, rawItem := range unit {
		itemType := getItemType(rawItem)
		if itemType == "reasoning" {
			changed = true
			continue
		}
		item := cloneJSONMap(rawItem)
		if isResponsesToolOutput(item) {
			switch ov := item["output"].(type) {
			case string:
				if tr, did := truncateMiddle(ov, maxToolChars); did {
					item["output"] = tr
					changed = true
				}
			case []any:
				if truncateTextParts(ov, maxToolChars, nil) {
					changed = true
				}
			}
		}
		switch cv := item["content"].(type) {
		case string:
			if len([]rune(cv)) > maxTextChars {
				if tr, did := truncateMiddle(cv, maxTextChars); did {
					item["content"] = tr
					changed = true
				}
			}
		case []any:
			if truncateTextParts(cv, maxTextChars, responsesTextPartTypes) {
				changed = true
			}
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil, changed
	}
	return [][]map[string]any{out}, changed
}

func buildResponsesTranscriptForSummary(units [][]map[string]any) string {
	var b strings.Builder
	for _, u := range units {
		for _, item := range u {
			t := getItemType(item)
			switch {
			case t == "function_call" || t == "custom_tool_call":
				name, _ := item["name"].(string)
				argRaw := ""
				if s, ok := item["arguments"].(string); ok {
					argRaw = s
				} else if s, ok := item["input"].(string); ok {
					argRaw = s
				}
				tr, _ := truncateMiddle(argRaw, 500)
				fmt.Fprintf(&b, "### %s\n[%s: %s(%s)]\n\n", strings.ToUpper(t), t, name, tr)
			case isResponsesToolOutput(item):
				var raw string
				switch ov := item["output"].(type) {
				case string:
					raw = ov
				default:
					mb, _ := json.Marshal(ov)
					raw = string(mb)
				}
				tr, _ := truncateMiddle(raw, 1000)
				fmt.Fprintf(&b, "### %s\n[%s: %s]\n\n", strings.ToUpper(t), t, tr)
			case t == "reasoning":
				continue
			default:
				role := getRole(item)
				if role == "" {
					role = t
				}
				fmt.Fprintf(&b, "### %s\n", strings.ToUpper(role))
				switch c := item["content"].(type) {
				case string:
					tr, _ := truncateMiddle(c, 2500)
					b.WriteString(tr)
				case []any:
					for _, blk := range c {
						if bm, ok := blk.(map[string]any); ok {
							if txt, ok := bm["text"].(string); ok {
								tr, _ := truncateMiddle(txt, 2500)
								b.WriteString(tr)
								b.WriteByte('\n')
							}
						}
					}
				}
				b.WriteString("\n\n")
			}
			if b.Len() > 64000 {
				b.WriteString("... [transcript truncated for summary]\n")
				return b.String()
			}
		}
	}
	return b.String()
}

func compactResponsesBody(
	ctx context.Context,
	rawBody []byte,
	rule model.ContextCompactRule,
	userID uint,
	apiKeyID int,
	requestModel string,
	before int64,
	dryRun bool,
) ([]byte, ContextCompactResult) {
	inp := gjson.GetBytes(rawBody, "input")
	if !inp.IsArray() {
		return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "invalid_body"}
	}
	var allItems []map[string]any
	if err := json.Unmarshal([]byte(inp.Raw), &allItems); err != nil || len(allItems) == 0 {
		return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "invalid_body"}
	}

	var leadingSys []map[string]any
	convStart := 0
	for convStart < len(allItems) {
		t := getItemType(allItems[convStart])
		r := getRole(allItems[convStart])
		if (t == "" || t == "message") && (r == "system" || r == "developer") {
			leadingSys = append(leadingSys, allItems[convStart])
			convStart++
			continue
		}
		break
	}
	convItems := allItems[convStart:]
	units := groupResponsesTurns(convItems)
	keepRecent := rule.KeepRecentTurns
	if keepRecent < 1 {
		keepRecent = 1
	}
	if len(units) <= keepRecent {
		return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "within_keep_recent_turns"}
	}
	splitIdx := len(units) - keepRecent
	olderUnits := units[:splitIdx]
	recentUnits := units[splitIdx:]

	buildBody := func(older [][]map[string]any, recent [][]map[string]any) ([]byte, bool) {
		merged := make([]map[string]any, 0, len(leadingSys)+len(convItems))
		merged = append(merged, leadingSys...)
		merged = append(merged, flattenUnits(older)...)
		merged = append(merged, flattenUnits(recent)...)
		next, err := sjson.SetBytes(rawBody, "input", merged)
		if err != nil {
			return rawBody, false
		}
		return next, true
	}

	// Step A: Prune older Responses units.
	prunedOlder := olderUnits
	pruneChanged := false
	var prunedBody []byte
	var prunedOK bool
	var afterPrune int64 = before
	if rule.Strategy == model.CompactStrategyPrune || rule.Strategy == model.CompactStrategyHybrid {
		nextOlder := make([][]map[string]any, 0, len(olderUnits))
		for _, u := range olderUnits {
			pu, did := pruneResponsesUnit(u, rule.MaxToolResultChars)
			nextOlder = append(nextOlder, pu...)
			if did {
				pruneChanged = true
			}
		}
		prunedOlder = nextOlder
		prunedBody, prunedOK = buildBody(prunedOlder, recentUnits)
		if prunedOK && pruneChanged {
			afterPrune = EstimateRequestInputTokens(prunedBody)
			if rule.Strategy == model.CompactStrategyPrune || afterPrune <= int64(rule.TriggerTokens) {
				if afterPrune < before {
					return prunedBody, ContextCompactResult{
						Compacted:    true,
						RuleID:       rule.ID,
						StrategyUsed: model.CompactStrategyPrune,
						TokensBefore: before,
						TokensAfter:  afterPrune,
						TokensSaved:  before - afterPrune,
					}
				}
				if rule.Strategy == model.CompactStrategyPrune {
					return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "no_reducible_content"}
				}
			}
		} else if rule.Strategy == model.CompactStrategyPrune {
			return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "no_reducible_content"}
		}
	}

	// Step B: Summarize older Responses units (skipped in dryRun).
	transcript := buildResponsesTranscriptForSummary(prunedOlder)
	summaryModel := strings.TrimSpace(rule.SummaryModel)
	if summaryModel == "" {
		summaryModel = requestModel
	}
	var summaryText string
	cacheHit := false
	if dryRun {
		if rule.Strategy == model.CompactStrategyHybrid && pruneChanged && prunedOK && afterPrune < before {
			return prunedBody, ContextCompactResult{
				Compacted:      true,
				RuleID:         rule.ID,
				StrategyUsed:   model.CompactStrategyHybrid,
				TokensBefore:   before,
				TokensAfter:    afterPrune,
				TokensSaved:    before - afterPrune,
				WouldSummarize: true,
			}
		}
		summaryText = dryRunPlaceholderSummary(rule.SummaryMaxTokens)
	} else {
		hashInput := fmt.Sprintf("responses|%d|%s|%s|%s", userID, summaryModel, rule.SummaryPrompt, transcript)
		sum := sha256.Sum256([]byte(hashInput))
		cacheKey := hex.EncodeToString(sum[:])

		var ok bool
		summaryText, ok = compactCacheGet(cacheKey)
		if ok {
			cacheHit = true
		} else {
			var err error
			summaryText, err = compactSummaryCaller(
				ctx,
				apiKeyID,
				summaryModel,
				"Summarize the following earlier conversation turns:\n\n"+transcript,
				rule.SummaryMaxTokens,
				rule.SummaryPrompt,
			)
			if err != nil {
				log.Warn("context compact summary failed",
					"rule_id", rule.ID,
					"user_id", userID,
					"model", requestModel,
					"summary_model", summaryModel,
					"fallback_pruned", pruneChanged,
					"err", err,
				)
				if pruneChanged && prunedOK && afterPrune < before {
					return prunedBody, ContextCompactResult{
						Compacted:    true,
						RuleID:       rule.ID,
						StrategyUsed: model.CompactStrategyPrune,
						TokensBefore: before,
						TokensAfter:  afterPrune,
						TokensSaved:  before - afterPrune,
					}
				}
				return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "no_reducible_content"}
			}
			compactCacheSet(cacheKey, summaryText)
		}
	}

	summaryItem := map[string]any{
		"type": "message",
		"role": "developer",
		"content": []map[string]any{
			{"type": "input_text", "text": compactSummaryPrefixTag + "\n" + strings.TrimSpace(summaryText)},
		},
	}
	nextBody, built := buildBody([][]map[string]any{{summaryItem}}, recentUnits)
	if !built {
		return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "no_reducible_content"}
	}
	after := EstimateRequestInputTokens(nextBody)
	if after >= before {
		return rawBody, ContextCompactResult{RuleID: rule.ID, TokensBefore: before, TokensAfter: before, SkipReason: "no_reducible_content"}
	}
	used := model.CompactStrategySummarize
	if rule.Strategy == model.CompactStrategyHybrid && pruneChanged {
		used = model.CompactStrategyHybrid
	}
	return nextBody, ContextCompactResult{
		Compacted:      true,
		RuleID:         rule.ID,
		StrategyUsed:   used,
		TokensBefore:   before,
		TokensAfter:    after,
		TokensSaved:    before - after,
		CacheHit:       cacheHit,
		WouldSummarize: dryRun,
	}
}
