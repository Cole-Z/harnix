// Package daemon implements the persistent local Mission Control API for Harnix Desktop.
package daemon

import (
	"time"
)

const (
	StatusIdle     = "idle"
	StatusWorking  = "working"
	StatusBlocked  = "blocked"
	StatusDone     = "done"
	StatusError    = "error"
	StatusCanceled = "canceled"
)

// DiscoveryFile is written to ~/.harnix/daemon.json (0o600).
type DiscoveryFile struct {
	PID     int    `json:"pid"`
	Addr    string `json:"addr"`
	Token   string `json:"token"`
	Version string `json:"version"`
}

// Workspace trust levels (enforced server-side in the daemon).
const (
	TrustUntrusted = "untrusted"
	TrustReadOnly  = "read_only"
	TrustTrusted   = "trusted"
)

// Space is a workspace folder managed by the desktop app.
type Space struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Path            string `json:"path"`
	DefaultProvider string `json:"default_provider,omitempty"`
	DefaultModel    string `json:"default_model,omitempty"`
	// Trust is untrusted | read_only | trusted. Empty means untrusted.
	// Always serialized so clients never miss a trust transition.
	Trust string `json:"trust"`
}

// SpaceStore is persisted as ~/.harnix/spaces.json.
type SpaceStore struct {
	Version int     `json:"version"`
	Spaces  []Space `json:"spaces"`
}

// RunSummary is the live/list view of a daemon-managed agent run.
type RunSummary struct {
	ID          string    `json:"id"`
	SpaceID     string    `json:"space_id"`
	SpacePath   string    `json:"space_path,omitempty"`
	SessionID   string    `json:"session_id,omitempty"`
	Status      string    `json:"status"`
	Provider    string    `json:"provider"`
	Model       string    `json:"model"`
	Prompt      string    `json:"prompt"`
	CostUSD     float64   `json:"cost_usd"`
	TokensIn    int       `json:"tokens_in"`
	TokensOut   int       `json:"tokens_out"`
	LatencyMs   int64     `json:"latency_ms"`
	CompareOf   string    `json:"compare_of,omitempty"`
	CompareWith string    `json:"compare_with,omitempty"`
	Error       string    `json:"error,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ApprovalDecision values accepted by POST /v1/approvals/:id.
const (
	DecisionAllow        = "allow"
	DecisionAllowSession = "allow_session"
	DecisionDeny         = "deny"
)

// Approval is an interactive ask-gated tool pause.
type Approval struct {
	ID        string         `json:"id"`
	RunID     string         `json:"run_id"`
	Tool      string         `json:"tool"`
	Args      map[string]any `json:"args"`
	CreatedAt time.Time      `json:"created_at"`
}

// StreamEvent is pushed over SSE and mirrored into the run event buffer.
type StreamEvent struct {
	TS      time.Time      `json:"ts"`
	Type    string         `json:"type"`
	RunID   string         `json:"run_id,omitempty"`
	Seq     int64          `json:"seq"`
	Payload map[string]any `json:"payload,omitempty"`
}

// ProviderConnection describes a vendor credential / availability card.
type ProviderConnection struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"` // provider | cli | mcp | subscription
	Auth        string `json:"auth"` // none | api_key | oauth | env | available | subscription
	Connected   bool   `json:"connected"`
	BaseURL     string `json:"base_url,omitempty"`
	Detail      string `json:"detail,omitempty"`
	Enabled     bool   `json:"enabled"`
	InstallCmd  string `json:"install_cmd,omitempty"`
	LoginCmd    string `json:"login_cmd,omitempty"`
	BinaryPath  string `json:"binary_path,omitempty"`
	Version     string `json:"version,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
}

// MCPConnection is a configured MCP server entry.
type MCPConnection struct {
	Name      string            `json:"name"`
	Transport string            `json:"transport"`
	Command   []string          `json:"command,omitempty"`
	URL       string            `json:"url,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	Enabled   bool              `json:"enabled"`
}

// ConnectionsResponse is GET /v1/connections.
type ConnectionsResponse struct {
	Providers     []ProviderConnection `json:"providers"`
	Subscriptions []ProviderConnection `json:"subscriptions"`
	MCP           []MCPConnection      `json:"mcp"`
	Agents        []ProviderConnection `json:"agents"`
}

// PolicyView is the visual guardrails payload.
type PolicyView struct {
	Allow []string `json:"allow"`
	Ask   []string `json:"ask"`
	Deny  []string `json:"deny"`
}

// CreateRunRequest is POST /v1/runs.
type CreateRunRequest struct {
	SpaceID     string `json:"space_id"`
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	Prompt      string `json:"prompt"`
	CompareWith string `json:"compare_with,omitempty"` // "provider/model"
	// SessionID groups multi-turn chat turns. Empty creates a new session.
	SessionID string `json:"session_id,omitempty"`
}

// CreateSpaceRequest is POST /v1/spaces.
type CreateSpaceRequest struct {
	Name            string `json:"name"`
	Path            string `json:"path"`
	DefaultProvider string `json:"default_provider,omitempty"`
	DefaultModel    string `json:"default_model,omitempty"`
	// Trust defaults to untrusted when empty.
	Trust string `json:"trust,omitempty"`
}

// SpaceTrustRequest is POST /v1/spaces/:id/trust.
type SpaceTrustRequest struct {
	Trust string `json:"trust"` // read_only | trusted | untrusted
}

// SubscriptionCLIRequest is POST /v1/connections/subscription.
type SubscriptionCLIRequest struct {
	// ID is claude | codex | gemini.
	ID string `json:"id"`
	// Action is recheck (default) | login_argv.
	Action string `json:"action,omitempty"`
}

// SubscriptionCLIResponse is returned for subscription CLI actions.
type SubscriptionCLIResponse struct {
	Status   ProviderConnection `json:"status"`
	LoginArgv []string          `json:"login_argv,omitempty"`
}

// ProviderConnectRequest is POST /v1/connections/provider.
type ProviderConnectRequest struct {
	Provider string `json:"provider"`
	APIKey   string `json:"api_key,omitempty"`
	BaseURL  string `json:"base_url,omitempty"`
	OAuth    bool   `json:"oauth,omitempty"`
	// Action is connect (default), disconnect/remove/delete, or oauth_login.
	Action string `json:"action,omitempty"`
}

// ProviderConnectResponse is returned by POST /v1/connections/provider.
type ProviderConnectResponse struct {
	OK        bool     `json:"ok"`
	LoginArgv []string `json:"login_argv,omitempty"`
	LoginCmd  string   `json:"login_cmd,omitempty"`
}

// MCPConnectRequest is POST /v1/connections/mcp.
type MCPConnectRequest struct {
	Action    string            `json:"action"` // add | toggle | remove
	Name      string            `json:"name"`
	Transport string            `json:"transport,omitempty"`
	Command   []string          `json:"command,omitempty"`
	URL       string            `json:"url,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	Enabled   *bool             `json:"enabled,omitempty"`
}

// ApprovalRequest is POST /v1/approvals/:id.
type ApprovalRequest struct {
	Decision string `json:"decision"`
}
