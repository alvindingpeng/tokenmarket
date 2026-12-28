package model

import "time"

// MCPToolSpec describes a single tool advertised by an upstream MCP server.
type MCPToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
}

// MCPServer auth types.
const (
	MCPAuthNone   = "none"
	MCPAuthBearer = "bearer"
	MCPAuthHeader = "header"
)

// MCPServer stores configuration and runtime aggregates for a hosted MCP endpoint.
type MCPServer struct {
	ID             uint          `json:"id" gorm:"primaryKey"`
	Name           string        `json:"name" gorm:"size:120;not null"`
	Slug           string        `json:"slug" gorm:"size:64;uniqueIndex;not null"`
	Description    string        `json:"description" gorm:"size:500;not null;default:''"`
	EndpointURL    string        `json:"endpoint_url" gorm:"size:512;not null"`
	AuthType       string        `json:"auth_type" gorm:"size:16;not null;default:'none'"`
	AuthHeader     string        `json:"auth_header,omitempty" gorm:"size:64;not null;default:''"`
	AuthSecret     string        `json:"-" gorm:"size:512;not null;default:''"`
	PricePerCall   float64       `json:"price_per_call" gorm:"type:decimal(18,6);not null;default:0"`
	TimeoutSeconds int           `json:"timeout_seconds" gorm:"not null;default:30"`
	Enabled        bool          `json:"enabled" gorm:"not null;default:true"`
	Public         bool          `json:"public" gorm:"not null;default:true"`
	Tools          []MCPToolSpec `json:"tools" gorm:"serializer:json"`
	TotalCalls     int64         `json:"total_calls" gorm:"not null;default:0"`
	TotalRevenue   float64       `json:"total_revenue" gorm:"type:decimal(18,6);not null;default:0"`
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
}

// MCPServerView is the JSON-safe representation masking AuthSecret.
type MCPServerView struct {
	MCPServer
	AuthConfigured bool `json:"auth_configured"`
}

// View returns an API-safe copy of MCPServer without exposing secrets.
func (s MCPServer) View() MCPServerView {
	return MCPServerView{
		MCPServer:      s,
		AuthConfigured: s.AuthSecret != "",
	}
}

// MCPCallLog records an individual proxied MCP JSON-RPC call and its billed amount.
type MCPCallLog struct {
	ID         uint64    `json:"id" gorm:"primaryKey"`
	ServerID   uint      `json:"server_id" gorm:"index;not null"`
	ServerSlug string    `json:"server_slug" gorm:"size:64;index;not null"`
	UserID     uint      `json:"user_id" gorm:"index;not null"`
	OrgID      uint      `json:"org_id,omitempty" gorm:"index;not null;default:0"`
	APIKeyID   int       `json:"api_key_id,omitempty" gorm:"not null;default:0"`
	Method     string    `json:"method" gorm:"size:64;not null"`
	ToolName   string    `json:"tool_name,omitempty" gorm:"size:128;not null;default:''"`
	StatusCode int       `json:"status_code" gorm:"not null"`
	DurationMs int64     `json:"duration_ms" gorm:"not null"`
	Cost       float64   `json:"cost" gorm:"type:decimal(18,6);not null;default:0"`
	ErrorMsg   string    `json:"error_msg,omitempty" gorm:"size:512;not null;default:''"`
	CreatedAt  time.Time `json:"created_at" gorm:"index"`
}
