package model

import "time"

const (
	ReferralTriggerRegister = "register"
	ReferralTriggerRecharge = "recharge"
)

// ReferralReward records an idempotent referral reward or commission payout.
type ReferralReward struct {
	ID           uint64    `json:"id" gorm:"primaryKey"`
	InviterID    uint      `json:"inviter_id" gorm:"index;not null"`
	InviteeID    uint      `json:"invitee_id" gorm:"index;not null"`
	TriggerKind  string    `json:"trigger_kind" gorm:"size:16;not null"`
	SourceKey    string    `json:"source_key" gorm:"size:128;uniqueIndex;not null"`
	BaseAmount   float64   `json:"base_amount" gorm:"type:decimal(18,6);not null;default:0"`
	Rate         float64   `json:"rate" gorm:"type:decimal(10,6);not null;default:0"`
	RewardAmount float64   `json:"reward_amount" gorm:"type:decimal(18,6);not null;default:0"`
	CreatedAt    time.Time `json:"created_at" gorm:"index"`
}
