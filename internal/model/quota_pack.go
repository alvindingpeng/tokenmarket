package model

import "time"

const (
	QuotaPackStatusActive    = "active"
	QuotaPackStatusExhausted = "exhausted"
	QuotaPackStatusExpired   = "expired"
)

// QuotaPackPlan defines a purchasable periodic/monthly quota bundle.
type QuotaPackPlan struct {
	ID            uint      `json:"id" gorm:"primaryKey"`
	Name          string    `json:"name" gorm:"size:128;not null"`
	Description   string    `json:"description" gorm:"size:512;not null;default:''"`
	Price         float64   `json:"price" gorm:"type:decimal(18,6);not null"`
	QuotaAmount   float64   `json:"quota_amount" gorm:"type:decimal(18,6);not null"`
	DurationDays  int       `json:"duration_days" gorm:"not null;default:30"`
	DailyLimit    float64   `json:"daily_limit" gorm:"type:decimal(18,6);not null;default:0"`
	AllowedModels []string  `json:"allowed_models" gorm:"serializer:json"`
	DiscountRatio float64   `json:"discount_ratio" gorm:"type:decimal(6,4);not null;default:1"`
	GrantTier     string    `json:"grant_tier" gorm:"size:32;not null;default:''"`
	AutoRenew     bool      `json:"auto_renew" gorm:"not null;default:false"`
	Enabled       bool      `json:"enabled" gorm:"not null;default:true"`
	SortOrder     int       `json:"sort_order" gorm:"not null;default:0"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// UserQuotaPack holds a user's active or historical quota bundle instance.
type UserQuotaPack struct {
	ID            uint64    `json:"id" gorm:"primaryKey"`
	UserID        uint      `json:"user_id" gorm:"index;not null"`
	PlanID        uint      `json:"plan_id" gorm:"index;not null"`
	PlanName      string    `json:"plan_name" gorm:"size:128;not null"`
	TotalQuota    float64   `json:"total_quota" gorm:"type:decimal(18,6);not null"`
	UsedQuota     float64   `json:"used_quota" gorm:"type:decimal(18,6);not null;default:0"`
	DailyLimit    float64   `json:"daily_limit" gorm:"type:decimal(18,6);not null;default:0"`
	DailyUsed     float64   `json:"daily_used" gorm:"type:decimal(18,6);not null;default:0"`
	DailyResetDay string    `json:"daily_reset_day" gorm:"size:10;not null;default:''"`
	AllowedModels []string  `json:"allowed_models" gorm:"serializer:json"`
	StartsAt      time.Time `json:"starts_at" gorm:"not null"`
	ExpiresAt     time.Time `json:"expires_at" gorm:"index;not null"`
	Status            string     `json:"status" gorm:"size:16;index;not null;default:'active'"`
	AutoRenewCanceled bool       `json:"auto_renew_canceled,omitempty" gorm:"not null;default:false"`
	RenewedAt         *time.Time `json:"renewed_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
}
