package model

import "time"

// Supported OAuth2 / OIDC provider identifiers.
const (
	OAuthProviderGitHub  = "github"
	OAuthProviderGoogle  = "google"
	OAuthProviderLinuxDO = "linuxdo"
	OAuthProviderOIDC    = "oidc"
)

// ValidOAuthProvider reports whether provider is a supported OAuth/OIDC identifier.
func ValidOAuthProvider(provider string) bool {
	switch provider {
	case OAuthProviderGitHub, OAuthProviderGoogle, OAuthProviderLinuxDO, OAuthProviderOIDC:
		return true
	default:
		return false
	}
}

// UserOAuthBinding maps an external OAuth2 / OIDC identity to a local user account.
type UserOAuthBinding struct {
	ID          uint      `json:"id" gorm:"primaryKey"`
	UserID      uint      `json:"user_id" gorm:"index;not null"`
	Provider    string    `json:"provider" gorm:"size:32;uniqueIndex:idx_oauth_provider_uid,priority:1;not null"`
	ProviderUID string    `json:"provider_uid" gorm:"size:191;uniqueIndex:idx_oauth_provider_uid,priority:2;not null"`
	Email       string    `json:"email" gorm:"size:254;not null;default:''"`
	DisplayName string    `json:"display_name" gorm:"size:191;not null;default:''"`
	AvatarURL   string    `json:"avatar_url" gorm:"size:512;not null;default:''"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}
