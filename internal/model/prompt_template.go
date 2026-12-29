package model

import "time"

// PromptTemplate stores a versioned server-hosted prompt template callable via `prompt_id` + `prompt_variables`.
type PromptTemplate struct {
	ID           uint      `json:"id" gorm:"primaryKey"`
	UserID       uint      `json:"user_id" gorm:"uniqueIndex:idx_prompt_user_slug,priority:1;index;not null"`
	OrgID        uint      `json:"org_id,omitempty" gorm:"index;not null;default:0"`
	Slug         string    `json:"slug" gorm:"uniqueIndex:idx_prompt_user_slug,priority:2;size:100;not null"`
	Name         string    `json:"name" gorm:"size:160;not null"`
	Description  string    `json:"description" gorm:"size:500;not null;default:''"`
	Version      int       `json:"version" gorm:"not null;default:1"`
	SystemPrompt string    `json:"system_prompt" gorm:"type:text;not null;default:''"`
	UserTemplate string    `json:"user_template" gorm:"type:text;not null;default:''"`
	DefaultModel string    `json:"default_model" gorm:"size:160;not null;default:''"`
	Temperature  *float64  `json:"temperature,omitempty"`
	MaxTokens    int       `json:"max_tokens,omitempty" gorm:"not null;default:0"`
	Variables    []string  `json:"variables" gorm:"serializer:json"`
	Enabled      bool      `json:"enabled" gorm:"not null;default:true"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}
