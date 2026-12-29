package op

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"gorm.io/gorm"
)

// ContextCompactRuleInput holds validated fields for creating or updating a context compression rule.
type ContextCompactRuleInput struct {
	ModelPattern       string `json:"model_pattern"`
	Enabled            *bool  `json:"enabled"`
	Strategy           string `json:"strategy"`
	TriggerTokens      int    `json:"trigger_tokens"`
	KeepRecentTurns    int    `json:"keep_recent_turns"`
	MaxToolResultChars int    `json:"max_tool_result_chars"`
	SummaryModel       string `json:"summary_model"`
	SummaryMaxTokens   int    `json:"summary_max_tokens"`
	SummaryPrompt      string `json:"summary_prompt"`
}

var (
	compactRuleCacheMu sync.RWMutex
	compactRuleCache   = make(map[string][]model.ContextCompactRule)
)

func compactCacheKey(userID uint) string {
	return db.Fingerprint() + ":" + strconv.FormatUint(uint64(userID), 10)
}

func invalidateCompactRuleCache(userID uint) {
	compactRuleCacheMu.Lock()
	delete(compactRuleCache, compactCacheKey(userID))
	compactRuleCacheMu.Unlock()
}

func clampInt(v, def, minVal, maxVal int) int {
	if v <= 0 {
		v = def
	}
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func normalizeCompactRuleInput(in ContextCompactRuleInput) (ContextCompactRuleInput, error) {
	in.ModelPattern = strings.TrimSpace(in.ModelPattern)
	if in.ModelPattern == "" || len(in.ModelPattern) > 160 {
		return in, fmt.Errorf("model_pattern is required (max 160 chars)")
	}
	in.Strategy = strings.ToLower(strings.TrimSpace(in.Strategy))
	if in.Strategy == "" {
		in.Strategy = model.CompactStrategyHybrid
	}
	if !model.ValidCompactStrategy(in.Strategy) {
		return in, fmt.Errorf("invalid strategy: must be prune, summarize, or hybrid")
	}
	in.TriggerTokens = clampInt(in.TriggerTokens, 32000, 1000, 2000000)
	in.KeepRecentTurns = clampInt(in.KeepRecentTurns, 6, 1, 100)
	in.MaxToolResultChars = clampInt(in.MaxToolResultChars, 1200, 200, 50000)
	in.SummaryMaxTokens = clampInt(in.SummaryMaxTokens, 1024, 128, 8192)
	in.SummaryModel = strings.TrimSpace(in.SummaryModel)
	in.SummaryPrompt = strings.TrimSpace(in.SummaryPrompt)
	return in, nil
}

// ContextCompactRuleList returns all context compression rules owned by userID.
func ContextCompactRuleList(ctx context.Context, userID uint) ([]model.ContextCompactRule, error) {
	items := []model.ContextCompactRule{}
	if err := db.GetDB().WithContext(ctx).
		Where("user_id = ?", userID).
		Order("id ASC").
		Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func loadUserCompactRulesCached(ctx context.Context, userID uint) []model.ContextCompactRule {
	key := compactCacheKey(userID)
	compactRuleCacheMu.RLock()
	cached, ok := compactRuleCache[key]
	compactRuleCacheMu.RUnlock()
	if ok {
		return cached
	}
	items, err := ContextCompactRuleList(ctx, userID)
	if err != nil {
		return nil
	}
	compactRuleCacheMu.Lock()
	compactRuleCache[key] = items
	compactRuleCacheMu.Unlock()
	return items
}

// ContextCompactRuleCreate creates a per-model context compression rule for userID.
func ContextCompactRuleCreate(ctx context.Context, userID uint, in ContextCompactRuleInput) (model.ContextCompactRule, error) {
	norm, err := normalizeCompactRuleInput(in)
	if err != nil {
		return model.ContextCompactRule{}, err
	}
	enabled := true
	if norm.Enabled != nil {
		enabled = *norm.Enabled
	}
	rule := model.ContextCompactRule{
		UserID:             userID,
		ModelPattern:       norm.ModelPattern,
		Enabled:            enabled,
		Strategy:           norm.Strategy,
		TriggerTokens:      norm.TriggerTokens,
		KeepRecentTurns:    norm.KeepRecentTurns,
		MaxToolResultChars: norm.MaxToolResultChars,
		SummaryModel:       norm.SummaryModel,
		SummaryMaxTokens:   norm.SummaryMaxTokens,
		SummaryPrompt:      norm.SummaryPrompt,
	}
	if err := db.GetDB().WithContext(ctx).Create(&rule).Error; err != nil {
		return model.ContextCompactRule{}, err
	}
	invalidateCompactRuleCache(userID)
	return rule, nil
}

// ContextCompactRuleUpdate updates a rule owned by userID.
func ContextCompactRuleUpdate(ctx context.Context, userID uint, id uint, in ContextCompactRuleInput) (model.ContextCompactRule, error) {
	norm, err := normalizeCompactRuleInput(in)
	if err != nil {
		return model.ContextCompactRule{}, err
	}
	var rule model.ContextCompactRule
	if err := db.GetDB().WithContext(ctx).First(&rule, id).Error; err != nil {
		return model.ContextCompactRule{}, err
	}
	if rule.UserID != userID {
		return model.ContextCompactRule{}, gorm.ErrRecordNotFound
	}
	rule.ModelPattern = norm.ModelPattern
	if norm.Enabled != nil {
		rule.Enabled = *norm.Enabled
	}
	rule.Strategy = norm.Strategy
	rule.TriggerTokens = norm.TriggerTokens
	rule.KeepRecentTurns = norm.KeepRecentTurns
	rule.MaxToolResultChars = norm.MaxToolResultChars
	rule.SummaryModel = norm.SummaryModel
	rule.SummaryMaxTokens = norm.SummaryMaxTokens
	rule.SummaryPrompt = norm.SummaryPrompt
	if err := db.GetDB().WithContext(ctx).Save(&rule).Error; err != nil {
		return model.ContextCompactRule{}, err
	}
	invalidateCompactRuleCache(userID)
	return rule, nil
}

// ContextCompactRuleDelete removes a rule owned by userID.
func ContextCompactRuleDelete(ctx context.Context, userID uint, id uint) error {
	res := db.GetDB().WithContext(ctx).Where("id = ? AND user_id = ?", id, userID).Delete(&model.ContextCompactRule{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	invalidateCompactRuleCache(userID)
	return nil
}

// ContextCompactMatchRule finds the best matching enabled rule for (userID, modelName).
// Priority: exact match (case-insensitive) > longest prefix wildcard ("foo-*") > global "*".
func ContextCompactMatchRule(ctx context.Context, userID uint, modelName string) (model.ContextCompactRule, bool) {
	if userID == 0 {
		return model.ContextCompactRule{}, false
	}
	rules := loadUserCompactRulesCached(ctx, userID)
	if len(rules) == 0 {
		return model.ContextCompactRule{}, false
	}
	target := strings.ToLower(strings.TrimSpace(modelName))
	var best model.ContextCompactRule
	bestScore := -1
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		pat := strings.ToLower(strings.TrimSpace(r.ModelPattern))
		score := -1
		switch {
		case pat == target && target != "":
			score = 1_000_000
		case strings.HasSuffix(pat, "*") && len(pat) > 1:
			prefix := strings.TrimSuffix(pat, "*")
			if strings.HasPrefix(target, prefix) {
				score = 1000 + len(prefix)
			}
		case pat == "*":
			score = 1
		}
		if score > bestScore {
			bestScore = score
			best = r
		}
	}
	if bestScore < 0 {
		return model.ContextCompactRule{}, false
	}
	return best, true
}

// ContextCompactRecordSavings updates aggregate savings counters in a single SQL UPDATE.
func ContextCompactRecordSavings(ruleID uint, savedTokens int64) {
	if ruleID == 0 || savedTokens <= 0 {
		return
	}
	now := time.Now()
	_ = db.GetDB().Model(&model.ContextCompactRule{}).
		Where("id = ?", ruleID).
		Updates(map[string]any{
			"trigger_count":     gorm.Expr("trigger_count + 1"),
			"tokens_saved":      gorm.Expr("tokens_saved + ?", savedTokens),
			"last_triggered_at": &now,
		}).Error
}
