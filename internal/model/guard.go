package model

import "time"

const (
	GuardActionBlock  = "block"
	GuardActionRedact = "redact"
	GuardActionAudit  = "audit"
)

func ValidGuardAction(action string) bool {
	return action == GuardActionBlock || action == GuardActionRedact || action == GuardActionAudit
}

// GuardRule 本地内容安全敏感词规则。
type GuardRule struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	Word      string    `json:"word" gorm:"size:256;not null;uniqueIndex"`
	Category  string    `json:"category" gorm:"size:64;not null;default:'custom'"`
	Action    string    `json:"action" gorm:"size:16;not null;default:'block'"`
	Enabled   bool      `json:"enabled" gorm:"not null;default:true"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (GuardRule) TableName() string { return "guard_rules" }
