package pluginhost

import (
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
)

const (
	CloudSupportNative        = "native"
	CloudSupportPasteCallback = "paste_callback"
	CloudSupportDesktopOnly   = "desktop_only"
)

// MarketListing describes a provider plugin from the Magpie community registry or offline snapshot.
type MarketListing struct {
	Package      string            `json:"package"`
	Name         string            `json:"name"`
	Icon         string            `json:"icon,omitempty"`
	Providers    []string          `json:"providers,omitempty"`
	Community    bool              `json:"community,omitempty"`
	Kind         string            `json:"kind,omitempty"`
	Summary      map[string]string `json:"summary,omitempty"`
	CloudSupport string            `json:"cloud_support"`
	Repo         string            `json:"repo,omitempty"`
	URL          string            `json:"url,omitempty"`
	Stars        int               `json:"stars,omitempty"`
	CatalogTier  string            `json:"catalog_tier,omitempty"` // "official" | "discover"
}

// AuthPrompt describes an additional form input requested by a plugin auth method.
type AuthPrompt struct {
	Type        string            `json:"type"`
	Key         string            `json:"key"`
	Message     string            `json:"message"`
	Messages    map[string]string `json:"messages,omitempty"`
	Placeholder string            `json:"placeholder,omitempty"`
}

// AuthMethod describes a sign-in method exposed by a Magpie provider plugin.
type AuthMethod struct {
	Index       int               `json:"index"`
	Type        string            `json:"type"` // "oauth" | "api"
	Label       string            `json:"label"`
	Labels      map[string]string `json:"labels,omitempty"`
	Placeholder string            `json:"placeholder,omitempty"`
	Keyless     bool              `json:"keyless,omitempty"`
	KeyAsked    bool              `json:"key_asked,omitempty"`
	Prompts     []AuthPrompt      `json:"prompts,omitempty"`
}

// ProviderOption describes a boolean toggle declared under auth.options.
type ProviderOption struct {
	Key          string            `json:"key"`
	Label        string            `json:"label"`
	Labels       map[string]string `json:"labels,omitempty"`
	Description  string            `json:"description,omitempty"`
	Descriptions map[string]string `json:"descriptions,omitempty"`
	Default      bool              `json:"default,omitempty"`
}

// DiscoveredModel describes a model returned by config() or provider.models().
type DiscoveredModel struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Protocols     model.Protocol `json:"protocols"`
	ContextLength int            `json:"context_length,omitempty"`
	RawAPINpm     string         `json:"api_npm,omitempty"`
}

// ProviderDescriptor summarizes an active provider registered by an installed plugin.
type ProviderDescriptor struct {
	ID           string            `json:"id"`
	Package      string            `json:"package"`
	Name         string            `json:"name"`
	Icon         string            `json:"icon,omitempty"`
	BaseURL      string            `json:"base_url,omitempty"`
	Methods      []AuthMethod      `json:"methods"`
	Options      []ProviderOption  `json:"options,omitempty"`
	HasUsage     bool              `json:"has_usage"`
	HasCheckin   bool              `json:"has_checkin"`
	StaticModels []DiscoveredModel `json:"static_models,omitempty"`
}

// PluginSpec defines an enabled plugin passed to the Bun host process on reload.
type PluginSpec struct {
	Package string         `json:"package"`
	Dir     string         `json:"dir"`
	Options map[string]any `json:"options,omitempty"`
}

// ReloadPluginStatus reports per-plugin load result from host.mjs.
type ReloadPluginStatus struct {
	Package string `json:"package"`
	Error   string `json:"error,omitempty"`
}

// RuntimeStatus describes the JS host runtime availability on this server.
type RuntimeStatus struct {
	Available bool   `json:"available"`
	Runtime   string `json:"runtime"` // "bun" | "node" | ""
	Version   string `json:"version,omitempty"`
	Path      string `json:"path,omitempty"`
	Running   bool   `json:"running"`
}

// AuthorizeStartResult is returned when initiating a plugin sign-in flow.
type AuthorizeStartResult struct {
	Done         bool           `json:"done"`
	Session      string         `json:"session,omitempty"`
	URL          string         `json:"url,omitempty"`
	Instructions string         `json:"instructions,omitempty"`
	WaitMode     string         `json:"wait_mode,omitempty"` // "auto" | "code"
	Auth         map[string]any `json:"auth,omitempty"`
	Error        string         `json:"error,omitempty"`
}

// UsageResult captures normalized allowance/balance probed from a plugin's auth.usage hook.
type UsageResult struct {
	Remaining float64    `json:"remaining"`
	Limit     *float64   `json:"limit,omitempty"`
	Used      *float64   `json:"used,omitempty"`
	Currency  string     `json:"currency"`
	ResetAt   *time.Time `json:"reset_at,omitempty"`
	Detail    string     `json:"detail,omitempty"`
	User      string     `json:"user,omitempty"`
	Exhausted bool       `json:"exhausted"`
	Error     string     `json:"error,omitempty"`
}

// CheckinResult captures the outcome of calling auth.checkin on a plugin account.
type CheckinResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message,omitempty"`
}

// PreparedRequest describes upstream URL, auth headers, and whether custom loader.fetch must handle transport.
type PreparedRequest struct {
	CustomFetch bool              `json:"custom_fetch"`
	BaseURL     string            `json:"base_url,omitempty"`
	APIKey      string            `json:"api_key,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
}

// FetchParams specifies an HTTP call proxied through a plugin's custom loader.fetch.
type FetchParams struct {
	Provider   string
	AccountKey string
	Auth       map[string]any
	Proxy      string
	Options    map[string]any
	Method     string
	URL        string
	Headers    map[string]string
	Body       []byte
}
