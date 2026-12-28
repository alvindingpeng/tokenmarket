package op

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/alvindingpeng/switchyard/internal/alert"
	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/guard"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/charmbracelet/log"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// ErrContentBlocked is returned when the content safety gateway rejects a request or output.
var ErrContentBlocked = errors.New("content blocked by safety policy")

var guardMatcher atomic.Pointer[guard.Matcher]

// guardRefreshCache reloads all enabled GuardRule rows into the in-memory AC matcher.
func guardRefreshCache(ctx context.Context) error {
	var rules []model.GuardRule
	if err := db.GetDB().WithContext(ctx).Where("enabled = ?", true).Find(&rules).Error; err != nil {
		// During migrations or minimal unit-test fixtures the table might not exist yet.
		if strings.Contains(strings.ToLower(err.Error()), "no such table") {
			guardMatcher.Store(guard.NewMatcher(nil))
			return nil
		}
		return err
	}
	compiled := make([]guard.Rule, 0, len(rules))
	for _, r := range rules {
		compiled = append(compiled, guard.Rule{
			Word:     r.Word,
			Category: r.Category,
			Action:   r.Action,
		})
	}
	guardMatcher.Store(guard.NewMatcher(compiled))
	return nil
}

func currentGuardMatcher() *guard.Matcher {
	return guardMatcher.Load()
}

// GuardRuleList returns all configured guard rules ordered by newest first.
func GuardRuleList(ctx context.Context) ([]model.GuardRule, error) {
	var rules []model.GuardRule
	err := db.GetDB().WithContext(ctx).Order("id DESC").Find(&rules).Error
	return rules, err
}

// GuardRuleCreate creates a single keyword rule and rebuilds the matcher.
func GuardRuleCreate(ctx context.Context, word, category, action string, enabled bool) (model.GuardRule, error) {
	word = strings.TrimSpace(word)
	if word == "" {
		return model.GuardRule{}, errors.New("word is required")
	}
	if len([]rune(word)) > 128 {
		return model.GuardRule{}, errors.New("word is too long (max 128 characters)")
	}
	category = strings.TrimSpace(category)
	if category == "" {
		category = "custom"
	}
	action = strings.TrimSpace(action)
	if action == "" {
		action = model.GuardActionBlock
	}
	if !model.ValidGuardAction(action) {
		return model.GuardRule{}, errors.New("invalid action (block, redact, or audit)")
	}
	rule := model.GuardRule{
		Word:     word,
		Category: category,
		Action:   action,
		Enabled:  enabled,
	}
	if err := db.GetDB().WithContext(ctx).Create(&rule).Error; err != nil {
		return model.GuardRule{}, err
	}
	_ = guardRefreshCache(ctx)
	return rule, nil
}

// GuardRuleBatchImport imports newline-separated words, skipping blanks and duplicates.
func GuardRuleBatchImport(ctx context.Context, wordsText, category, action string) (created int, skipped int, err error) {
	category = strings.TrimSpace(category)
	if category == "" {
		category = "custom"
	}
	action = strings.TrimSpace(action)
	if action == "" {
		action = model.GuardActionBlock
	}
	if !model.ValidGuardAction(action) {
		return 0, 0, errors.New("invalid action (block, redact, or audit)")
	}
	lines := strings.Split(wordsText, "\n")
	seen := make(map[string]bool)
	for _, raw := range lines {
		word := strings.TrimSpace(raw)
		if word == "" || strings.HasPrefix(word, "#") {
			continue
		}
		key := strings.ToLower(word)
		if seen[key] {
			skipped++
			continue
		}
		seen[key] = true
		var existing int64
		if err := db.GetDB().WithContext(ctx).Model(&model.GuardRule{}).Where("lower(word) = ?", key).Count(&existing).Error; err != nil {
			return created, skipped, err
		}
		if existing > 0 {
			skipped++
			continue
		}
		rule := model.GuardRule{Word: word, Category: category, Action: action, Enabled: true}
		if err := db.GetDB().WithContext(ctx).Create(&rule).Error; err != nil {
			skipped++
			continue
		}
		created++
	}
	_ = guardRefreshCache(ctx)
	return created, skipped, nil
}

// GuardRuleUpdate updates an existing guard rule and refreshes the matcher.
func GuardRuleUpdate(ctx context.Context, id uint, word, category, action string, enabled bool) (model.GuardRule, error) {
	var rule model.GuardRule
	if err := db.GetDB().WithContext(ctx).First(&rule, id).Error; err != nil {
		return model.GuardRule{}, err
	}
	word = strings.TrimSpace(word)
	if word == "" {
		return model.GuardRule{}, errors.New("word is required")
	}
	if !model.ValidGuardAction(action) {
		return model.GuardRule{}, errors.New("invalid action (block, redact, or audit)")
	}
	category = strings.TrimSpace(category)
	if category == "" {
		category = "custom"
	}
	rule.Word = word
	rule.Category = category
	rule.Action = action
	rule.Enabled = enabled
	if err := db.GetDB().WithContext(ctx).Save(&rule).Error; err != nil {
		return model.GuardRule{}, err
	}
	_ = guardRefreshCache(ctx)
	return rule, nil
}

// GuardRuleDelete removes a guard rule and refreshes the matcher.
func GuardRuleDelete(ctx context.Context, id uint) error {
	if err := db.GetDB().WithContext(ctx).Delete(&model.GuardRule{}, id).Error; err != nil {
		return err
	}
	_ = guardRefreshCache(ctx)
	return nil
}

func settingStr(key model.SettingKey) string {
	v, _ := SettingGetString(key)
	return strings.TrimSpace(v)
}

// GuardExternalConfig reads external moderation config from settings.
func GuardExternalConfig() guard.ExternalConfig {
	return guard.ExternalConfig{
		Provider: settingStr(model.SettingKeyGuardExternalProvider),
		BaseURL:  settingStr(model.SettingKeyGuardExternalURL),
		APIKey:   settingStr(model.SettingKeyGuardExternalAPIKey),
		Model:    settingStr(model.SettingKeyGuardExternalModel),
	}
}

// GuardTestResult is returned by GuardTestText and /v1/moderations helpers.
type GuardTestResult struct {
	Local    guard.Result            `json:"local"`
	External *guard.ExternalResponse `json:"external,omitempty"`
	Flagged  bool                    `json:"flagged"`
}

// GuardTestText runs local AC rules and optional external moderation on sample text.
func GuardTestText(ctx context.Context, text string) GuardTestResult {
	localRes := currentGuardMatcher().Match(text)
	out := GuardTestResult{
		Local:   localRes,
		Flagged: localRes.Action == model.GuardActionBlock || localRes.Action == model.GuardActionRedact || len(localRes.Matches) > 0,
	}
	cfg := GuardExternalConfig()
	if cfg.Provider == "openai" && cfg.APIKey != "" && strings.TrimSpace(text) != "" {
		ext, err := guard.CheckExternal(ctx, cfg, []string{text})
		if err != nil {
			log.Warnf("guard external moderation error: %v", err)
		} else {
			out.External = &ext
			for _, r := range ext.Results {
				if r.Flagged {
					out.Flagged = true
				}
			}
		}
	}
	return out
}

// GuardModerateTexts evaluates one or more inputs for /v1/moderations.
func GuardModerateTexts(ctx context.Context, texts []string) ([]guard.ExternalResult, error) {
	results := make([]guard.ExternalResult, len(texts))
	matcher := currentGuardMatcher()
	for i, text := range texts {
		cats := make(map[string]bool)
		scores := make(map[string]float64)
		res := matcher.Match(text)
		flagged := false
		for cat := range res.Categories {
			cats[cat] = true
			scores[cat] = 1.0
		}
		if len(res.Matches) > 0 && res.Action != model.GuardActionAudit {
			flagged = true
		}
		results[i] = guard.ExternalResult{
			Flagged:        flagged,
			Categories:     cats,
			CategoryScores: scores,
		}
	}
	cfg := GuardExternalConfig()
	if cfg.Provider == "openai" && cfg.APIKey != "" && len(texts) > 0 {
		ext, err := guard.CheckExternal(ctx, cfg, texts)
		if err != nil {
			log.Warnf("moderations external check error (fail-open): %v", err)
		} else {
			for i := 0; i < len(ext.Results) && i < len(results); i++ {
				if ext.Results[i].Flagged {
					results[i].Flagged = true
				}
				for k, v := range ext.Results[i].Categories {
					if v {
						results[i].Categories[k] = true
					}
				}
				for k, v := range ext.Results[i].CategoryScores {
					if v > results[i].CategoryScores[k] {
						results[i].CategoryScores[k] = v
					}
				}
			}
		}
	}
	return results, nil
}

func guardEnabledForUser(userRole model.Role) bool {
	enabled, _ := SettingGetBool(model.SettingKeyGuardEnabled)
	if !enabled {
		return false
	}
	if userRole == model.RoleAdmin {
		exempt, err := SettingGetBool(model.SettingKeyGuardExemptAdmin)
		if err != nil || exempt {
			return false
		}
	}
	return true
}

func guardDefaultAction() string {
	a := settingStr(model.SettingKeyGuardDefaultAction)
	if a == model.GuardActionAudit {
		return model.GuardActionAudit
	}
	return model.GuardActionBlock
}

type textFieldRef struct {
	path string
	text string
}

func extractJSONTextFields(raw []byte) []textFieldRef {
	var fields []textFieldRef
	add := func(path string, val gjson.Result) {
		if val.Type == gjson.String && val.String() != "" {
			fields = append(fields, textFieldRef{path: path, text: val.String()})
		}
	}
	if p := gjson.GetBytes(raw, "prompt"); p.Exists() {
		add("prompt", p)
	}
	if sys := gjson.GetBytes(raw, "system"); sys.Exists() {
		if sys.Type == gjson.String {
			add("system", sys)
		} else if sys.IsArray() {
			sys.ForEach(func(k, v gjson.Result) bool {
				add(fmt.Sprintf("system.%d.text", k.Int()), v.Get("text"))
				return true
			})
		}
	}
	if inp := gjson.GetBytes(raw, "input"); inp.Exists() {
		if inp.Type == gjson.String {
			add("input", inp)
		} else if inp.IsArray() {
			inp.ForEach(func(k, v gjson.Result) bool {
				if v.Type == gjson.String {
					add(fmt.Sprintf("input.%d", k.Int()), v)
				} else if c := v.Get("content"); c.Exists() {
					if c.Type == gjson.String {
						add(fmt.Sprintf("input.%d.content", k.Int()), c)
					} else if c.IsArray() {
						c.ForEach(func(ck, cv gjson.Result) bool {
							add(fmt.Sprintf("input.%d.content.%d.text", k.Int(), ck.Int()), cv.Get("text"))
							return true
						})
					}
				}
				return true
			})
		}
	}
	if msgs := gjson.GetBytes(raw, "messages"); msgs.IsArray() {
		msgs.ForEach(func(k, v gjson.Result) bool {
			c := v.Get("content")
			if c.Type == gjson.String {
				add(fmt.Sprintf("messages.%d.content", k.Int()), c)
			} else if c.IsArray() {
				c.ForEach(func(ck, cv gjson.Result) bool {
					if cv.Get("type").String() == "text" || cv.Get("text").Type == gjson.String {
						add(fmt.Sprintf("messages.%d.content.%d.text", k.Int(), ck.Int()), cv.Get("text"))
					}
					return true
				})
			}
			return true
		})
	}
	return fields
}

func joinCategories(cats map[string]bool) string {
	keys := make([]string, 0, len(cats))
	for k, v := range cats {
		if v {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

func recordGuardEvent(ctx context.Context, action, direction string, userID uint, apiKeyID int, modelName, categories, detail string) {
	target := fmt.Sprintf("user:%d/key:%d/%s", userID, apiKeyID, modelName)
	_ = AuditLogAdd(ctx, userID, action, target, detail)
	RaiseAlertFacts(ctx, AlertFacts{
		Kind:    AlertKindContentGuardHit,
		Subject: target,
		Reason:  fmt.Sprintf("content guard %s hit (%s)", direction, categories),
		Fields: []alert.Field{
			{Label: "方向", Value: direction},
			{Label: "分类", Value: categories},
			{Label: "模型", Value: modelName},
			{Label: "用户/Key", Value: fmt.Sprintf("user=%d key=%d", userID, apiKeyID)},
			{Label: "详情", Value: detail},
		},
	})
}

// GuardEvaluateInput inspects text fields in an inbound LLM request body.
// If blocked, returns ErrContentBlocked and a human-readable reason.
// If redacted, returns the modified JSON body.
func GuardEvaluateInput(ctx context.Context, rawBody []byte, userID uint, userRole model.Role, apiKeyID int, modelName string) ([]byte, string, error) {
	if !guardEnabledForUser(userRole) || len(rawBody) == 0 || !json.Valid(rawBody) {
		return rawBody, "", nil
	}
	fields := extractJSONTextFields(rawBody)
	if len(fields) == 0 {
		return rawBody, "", nil
	}

	matcher := currentGuardMatcher()
	defaultAction := guardDefaultAction()
	modified := rawBody
	hitCats := make(map[string]bool)
	hitAction := ""
	hitWords := 0

	for _, f := range fields {
		res := matcher.Match(f.text)
		if len(res.Matches) == 0 {
			continue
		}
		hitWords += len(res.Matches)
		for k := range res.Categories {
			hitCats[k] = true
		}
		if res.Blocked {
			hitAction = model.GuardActionBlock
			break
		}
		if res.Action == model.GuardActionRedact {
			if hitAction != model.GuardActionBlock {
				hitAction = model.GuardActionRedact
			}
			if updated, err := sjson.SetBytes(modified, f.path, res.Redacted); err == nil {
				modified = updated
			}
		} else if hitAction == "" {
			hitAction = model.GuardActionAudit
		}
	}

	if hitAction == model.GuardActionBlock {
		cats := joinCategories(hitCats)
		recordGuardEvent(ctx, "guard.input_hit", "input", userID, apiKeyID, modelName, cats, fmt.Sprintf("blocked by local rule (%s, %d match(es))", cats, hitWords))
		if defaultAction == model.GuardActionAudit {
			return modified, "", nil
		}
		return nil, fmt.Sprintf("content blocked by safety policy (%s)", cats), ErrContentBlocked
	}
	if hitWords > 0 {
		cats := joinCategories(hitCats)
		recordGuardEvent(ctx, "guard.input_hit", "input", userID, apiKeyID, modelName, cats, fmt.Sprintf("action=%s (%s, %d match(es))", hitAction, cats, hitWords))
	}

	cfg := GuardExternalConfig()
	if cfg.Provider == "openai" && cfg.APIKey != "" {
		texts := make([]string, 0, len(fields))
		for _, f := range fields {
			texts = append(texts, f.text)
		}
		ext, err := guard.CheckExternal(ctx, cfg, texts)
		if err != nil {
			log.Warnf("guard external check failed (fail-open): %v", err)
		} else {
			extCats := make(map[string]bool)
			flagged := false
			for _, r := range ext.Results {
				if r.Flagged {
					flagged = true
					for k, v := range r.Categories {
						if v {
							extCats[k] = true
						}
					}
				}
			}
			if flagged {
				cats := joinCategories(extCats)
				recordGuardEvent(ctx, "guard.external_hit", "input", userID, apiKeyID, modelName, cats, fmt.Sprintf("external moderation flagged (%s)", cats))
				if defaultAction == model.GuardActionBlock {
					return nil, fmt.Sprintf("content blocked by moderation policy (%s)", cats), ErrContentBlocked
				}
			}
		}
	}

	return modified, "", nil
}

// GuardEvaluateOutput scans model output text when guard_check_output is enabled.
func GuardEvaluateOutput(ctx context.Context, text string, userID uint, userRole model.Role, apiKeyID int, modelName string) (string, bool) {
	if !guardEnabledForUser(userRole) || text == "" {
		return text, false
	}
	checkOut, _ := SettingGetBool(model.SettingKeyGuardCheckOutput)
	if !checkOut {
		return text, false
	}
	res := currentGuardMatcher().Match(text)
	if len(res.Matches) == 0 {
		return text, false
	}
	cats := joinCategories(res.Categories)
	recordGuardEvent(ctx, "guard.output_hit", "output", userID, apiKeyID, modelName, cats, fmt.Sprintf("action=%s (%s, %d match(es))", res.Action, cats, len(res.Matches)))
	if res.Blocked && guardDefaultAction() != model.GuardActionAudit {
		return "", true
	}
	if res.Action == model.GuardActionRedact {
		return res.Redacted, false
	}
	return text, false
}
