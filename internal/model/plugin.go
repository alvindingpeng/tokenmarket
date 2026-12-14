package model

import "time"

// InstalledPlugin records an installed Magpie / OpenCode provider plugin managed by the Bun host.
type InstalledPlugin struct {
	ID            int       `json:"id" gorm:"primaryKey"`
	Package       string    `json:"package" gorm:"size:191;uniqueIndex;not null"`
	Name          string    `json:"name" gorm:"size:128;not null;default:''"`
	Version       string    `json:"version" gorm:"size:64;not null;default:''"`
	Icon          string    `json:"icon" gorm:"size:512;not null;default:''"`
	Source        string    `json:"source" gorm:"size:32;not null;default:'npm'"`
	InstallDir    string    `json:"-" gorm:"size:512;not null;default:''"`
	Enabled       bool      `json:"enabled" gorm:"not null;default:true"`
	ProvidersJSON string    `json:"-" gorm:"type:text;not null;default:'[]'"`
	OptionsJSON   string    `json:"-" gorm:"type:text;not null;default:'{}'"`
	LoadError     string    `json:"load_error" gorm:"size:512;not null;default:''"`
	InstalledAt   time.Time `json:"installed_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}
