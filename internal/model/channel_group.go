package model

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ChannelGroupPolicy defines optional default policies inherited by channels in a group
// when a channel or model rule leaves the setting unspecified.
type ChannelGroupPolicy struct {
	DefaultMaxConcurrency int64  `json:"default_max_concurrency,omitempty"` // Default upstream max concurrency for channels in this group.
	DefaultFillPrice      string `json:"default_fill_price,omitempty"`      // "" | "on" (reference) | "min" (0.000001) | "off".
	DefaultModelAutoAdd   *bool  `json:"default_model_auto_add,omitempty"`  // Default auto-add toggle suggested for channels added to this group.
}

// Validate checks policy field invariants before persisting.
func (p *ChannelGroupPolicy) Validate() error {
	if p.DefaultMaxConcurrency < 0 {
		return fmt.Errorf("default_max_concurrency must be non-negative")
	}
	p.DefaultFillPrice = strings.ToLower(strings.TrimSpace(p.DefaultFillPrice))
	switch p.DefaultFillPrice {
	case "", AutoAddRuleModeOn, AutoAddFillPriceMin, AutoAddRuleModeOff:
		return nil
	default:
		return fmt.Errorf("default_fill_price must be on, min, off, or empty")
	}
}

// ChannelGroup represents an upstream supply-pool classification (distinct from model.Group,
// which represents client-facing virtual model routing groups).
// A channel can belong to zero, one, or multiple ChannelGroups via channel_group_members.
type ChannelGroup struct {
	ID          int                `json:"id" gorm:"primaryKey"`
	UserID      uint               `json:"user_id" gorm:"index;not null;default:0"`
	Name        string             `json:"name" gorm:"size:64;not null"`
	Color       string             `json:"color" gorm:"size:32;not null;default:'#3b82f6'"`
	Description string             `json:"description" gorm:"size:256;not null;default:''"`
	SortOrder   int                `json:"sort_order" gorm:"not null;default:0"`
	Policy      ChannelGroupPolicy `json:"policy" gorm:"serializer:json"`
	CreatedAt   time.Time          `json:"created_at"`
	UpdatedAt   time.Time          `json:"updated_at"`

	// Hydrated from in-memory membership index; not persisted as columns.
	ChannelIDs   []int `json:"channel_ids" gorm:"-"`
	ChannelCount int   `json:"channel_count" gorm:"-"`
}

func (ChannelGroup) TableName() string { return "channel_groups" }

// ChannelGroupMember links a channel to a channel group (many-to-many).
type ChannelGroupMember struct {
	ChannelGroupID int       `json:"channel_group_id" gorm:"primaryKey;not null"`
	ChannelID      int       `json:"channel_id" gorm:"primaryKey;index;not null"`
	CreatedAt      time.Time `json:"created_at"`
}

func (ChannelGroupMember) TableName() string { return "channel_group_members" }

// NormalizePositiveIntIDs filters out non-positive IDs, deduplicates, and sorts ascending.
func NormalizePositiveIntIDs(ids []int) []int {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[int]struct{}, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return out
}

// ParsePositiveIntCSV parses a comma-separated list of positive integer IDs.
// Empty/whitespace input returns (nil, nil).
func ParsePositiveIntCSV(raw string) ([]int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	ids := make([]int, 0, len(parts))
	for _, part := range parts {
		token := strings.TrimSpace(part)
		if token == "" {
			continue
		}
		v, err := strconv.Atoi(token)
		if err != nil || v <= 0 {
			return nil, fmt.Errorf("invalid positive integer id %q", token)
		}
		ids = append(ids, v)
	}
	return NormalizePositiveIntIDs(ids), nil
}

// FormatPositiveIntCSV normalizes IDs and serializes them as a sorted comma-separated string.
func FormatPositiveIntCSV(ids []int) string {
	norm := NormalizePositiveIntIDs(ids)
	if len(norm) == 0 {
		return ""
	}
	parts := make([]string, len(norm))
	for i, id := range norm {
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, ",")
}
