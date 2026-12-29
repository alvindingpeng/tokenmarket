package model

import "time"

// OrgRole defines a member's role inside an Organization.
type OrgRole string

const (
	OrgRoleOwner     OrgRole = "owner"
	OrgRoleAdmin     OrgRole = "admin"
	OrgRoleDeveloper OrgRole = "developer"
	OrgRoleBilling   OrgRole = "billing"
	OrgRoleViewer    OrgRole = "viewer"
)

// ValidOrgRole reports whether role is one of the 5 supported organization roles.
func ValidOrgRole(role OrgRole) bool {
	switch role {
	case OrgRoleOwner, OrgRoleAdmin, OrgRoleDeveloper, OrgRoleBilling, OrgRoleViewer:
		return true
	default:
		return false
	}
}

// Organization represents a team/company workspace with shared balance, credit limit, and members.
type Organization struct {
	ID              uint      `json:"id" gorm:"primaryKey"`
	Name            string    `json:"name" gorm:"size:120;not null"`
	Slug            string    `json:"slug" gorm:"size:120;uniqueIndex;not null"`
	Description     string    `json:"description" gorm:"size:500;not null;default:''"`
	OwnerUserID     uint      `json:"owner_user_id" gorm:"index;not null"`
	Balance         float64   `json:"balance" gorm:"type:decimal(18,6);not null;default:0"`
	Frozen          float64   `json:"frozen" gorm:"type:decimal(18,6);not null;default:0"`
	CreditLimit     float64   `json:"credit_limit" gorm:"type:decimal(18,6);not null;default:0"`
	TotalSpent      float64   `json:"total_spent" gorm:"type:decimal(18,6);not null;default:0"`
	MonthlyBudget   float64   `json:"monthly_budget" gorm:"type:decimal(18,6);not null;default:0"`
	SSOEmailDomains []string  `json:"sso_email_domains" gorm:"serializer:json"`
	InvoiceTitle    string    `json:"invoice_title,omitempty" gorm:"size:200;not null;default:''"`
	InvoiceTaxID    string    `json:"invoice_tax_id,omitempty" gorm:"size:100;not null;default:''"`
	InvoiceAddress  string    `json:"invoice_address,omitempty" gorm:"size:300;not null;default:''"`
	BillingEmail    string    `json:"billing_email,omitempty" gorm:"size:160;not null;default:''"`
	Enabled         bool      `json:"enabled" gorm:"not null;default:true"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// OrgMember links a user to an Organization with a specific RBAC role.
type OrgMember struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	OrgID     uint      `json:"org_id" gorm:"uniqueIndex:idx_org_user,priority:1;not null"`
	UserID    uint      `json:"user_id" gorm:"uniqueIndex:idx_org_user,priority:2;index;not null"`
	Role      OrgRole   `json:"role" gorm:"size:32;not null;default:developer"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
