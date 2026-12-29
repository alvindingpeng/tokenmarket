package model

import "time"

const (
	CompactStrategyPrune     = "prune"
	CompactStrategySummarize = "summarize"
	CompactStrategyHybrid    = "hybrid"
)

// ValidCompactStrategy reports whether s is a supported automatic context compression strategy.
func ValidCompactStrategy(s string) bool {
	switch s {
	case CompactStrategyPrune, CompactStrategySummarize, CompactStrategyHybrid:
		return true
	default:
		return false
	}
}

// ContextCompactRule stores a user's per-model automatic context compression configuration.
// ModelPattern supports exact model names (e.g. "claude-sonnet-4"), prefix wildcards ("claude-*"), or "*" global default.
type ContextCompactRule struct {
	ID                 uint       `json:"id" gorm:"primaryKey"`
	UserID             uint       `json:"user_id" gorm:"uniqueIndex:idx_compact_user_model,priority:1;index;not null"`
	ModelPattern       string     `json:"model_pattern" gorm:"uniqueIndex:idx_compact_user_model,priority:2;size:160;not null"`
	Enabled            bool       `json:"enabled" gorm:"not null;default:true"`
	Strategy           string     `json:"strategy" gorm:"size:24;not null;default:'hybrid'"`
	TriggerTokens      int        `json:"trigger_tokens" gorm:"not null;default:32000"`
	KeepRecentTurns    int        `json:"keep_recent_turns" gorm:"not null;default:6"`
	MaxToolResultChars int        `json:"max_tool_result_chars" gorm:"not null;default:1200"`
	SummaryModel       string     `json:"summary_model" gorm:"size:160;not null;default:''"`
	SummaryMaxTokens   int        `json:"summary_max_tokens" gorm:"not null;default:1024"`
	SummaryPrompt      string     `json:"summary_prompt" gorm:"type:text;not null;default:''"`
	TriggerCount       int64      `json:"trigger_count" gorm:"not null;default:0"`
	TokensSaved        int64      `json:"tokens_saved" gorm:"not null;default:0"`
	LastTriggeredAt    *time.Time `json:"last_triggered_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}
