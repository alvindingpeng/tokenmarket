package op

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"gorm.io/gorm"
)

// MCPServerInput defines create/update payload for hosted MCP servers.
type MCPServerInput struct {
	Name           string  `json:"name"`
	Slug           string  `json:"slug"`
	Description    string  `json:"description"`
	EndpointURL    string  `json:"endpoint_url"`
	AuthType       string  `json:"auth_type"`
	AuthHeader     string  `json:"auth_header"`
	AuthSecret     string  `json:"auth_secret"`
	PricePerCall   float64 `json:"price_per_call"`
	TimeoutSeconds int     `json:"timeout_seconds"`
	Enabled        bool    `json:"enabled"`
	Public         bool    `json:"public"`
}

func normalizeMCPSlug(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func validateMCPInput(in *MCPServerInput, isCreate bool) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Slug = normalizeMCPSlug(in.Slug)
	if in.Slug == "" && in.Name != "" {
		in.Slug = normalizeMCPSlug(in.Name)
	}
	in.EndpointURL = strings.TrimSpace(in.EndpointURL)
	in.Description = strings.TrimSpace(in.Description)
	if in.Name == "" || len([]rune(in.Name)) > 80 {
		return errors.New("server name is required (max 80 chars)")
	}
	if in.Slug == "" || len(in.Slug) > 64 {
		return errors.New("valid server slug is required")
	}
	if !strings.HasPrefix(in.EndpointURL, "http://") && !strings.HasPrefix(in.EndpointURL, "https://") {
		return errors.New("endpoint_url must start with http:// or https://")
	}
	if in.AuthType == "" {
		in.AuthType = model.MCPAuthNone
	}
	if in.AuthType != model.MCPAuthNone && in.AuthType != model.MCPAuthBearer && in.AuthType != model.MCPAuthHeader {
		return errors.New("invalid auth_type (none, bearer, or header)")
	}
	if math.IsNaN(in.PricePerCall) || math.IsInf(in.PricePerCall, 0) || in.PricePerCall < 0 {
		return errors.New("price_per_call must be non-negative")
	}
	if in.TimeoutSeconds <= 0 || in.TimeoutSeconds > 300 {
		in.TimeoutSeconds = 30
	}
	_ = isCreate
	return nil
}

// MCPServerList lists MCP servers (filtered to enabled+public for regular users).
func MCPServerList(ctx context.Context, onlyPublicEnabled bool) ([]model.MCPServerView, error) {
	q := db.GetDB().WithContext(ctx).Order("id ASC")
	if onlyPublicEnabled {
		q = q.Where("enabled = ? AND public = ?", true, true)
	}
	var rows []model.MCPServer
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	views := make([]model.MCPServerView, 0, len(rows))
	for _, r := range rows {
		views = append(views, r.View())
	}
	return views, nil
}

// MCPServerGetByID fetches an MCP server by primary key.
func MCPServerGetByID(ctx context.Context, id uint) (model.MCPServer, error) {
	var s model.MCPServer
	err := db.GetDB().WithContext(ctx).First(&s, id).Error
	return s, err
}

// MCPServerGetBySlug fetches an MCP server by unique slug.
func MCPServerGetBySlug(ctx context.Context, slug string) (model.MCPServer, error) {
	var s model.MCPServer
	err := db.GetDB().WithContext(ctx).Where("slug = ?", normalizeMCPSlug(slug)).First(&s).Error
	return s, err
}

// MCPServerCreate inserts a new MCP server configuration.
func MCPServerCreate(ctx context.Context, in MCPServerInput) (model.MCPServer, error) {
	if err := validateMCPInput(&in, true); err != nil {
		return model.MCPServer{}, err
	}
	s := model.MCPServer{
		Name:           in.Name,
		Slug:           in.Slug,
		Description:    in.Description,
		EndpointURL:    in.EndpointURL,
		AuthType:       in.AuthType,
		AuthHeader:     strings.TrimSpace(in.AuthHeader),
		AuthSecret:     strings.TrimSpace(in.AuthSecret),
		PricePerCall:   in.PricePerCall,
		TimeoutSeconds: in.TimeoutSeconds,
		Enabled:        in.Enabled,
		Public:         in.Public,
		Tools:          []model.MCPToolSpec{},
	}
	if err := db.GetDB().WithContext(ctx).Create(&s).Error; err != nil {
		return model.MCPServer{}, err
	}
	return s, nil
}

// MCPServerUpdate modifies an existing MCP server (keeps AuthSecret if blank or masked).
func MCPServerUpdate(ctx context.Context, id uint, in MCPServerInput) (model.MCPServer, error) {
	s, err := MCPServerGetByID(ctx, id)
	if err != nil {
		return model.MCPServer{}, err
	}
	if err := validateMCPInput(&in, false); err != nil {
		return model.MCPServer{}, err
	}
	s.Name = in.Name
	s.Slug = in.Slug
	s.Description = in.Description
	s.EndpointURL = in.EndpointURL
	s.AuthType = in.AuthType
	s.AuthHeader = strings.TrimSpace(in.AuthHeader)
	if trimmed := strings.TrimSpace(in.AuthSecret); trimmed != "" && trimmed != model.TokenConfiguredMask {
		s.AuthSecret = trimmed
	}
	s.PricePerCall = in.PricePerCall
	s.TimeoutSeconds = in.TimeoutSeconds
	s.Enabled = in.Enabled
	s.Public = in.Public
	if err := db.GetDB().WithContext(ctx).Save(&s).Error; err != nil {
		return model.MCPServer{}, err
	}
	return s, nil
}

// MCPServerDelete deletes an MCP server by ID.
func MCPServerDelete(ctx context.Context, id uint) error {
	res := db.GetDB().WithContext(ctx).Delete(&model.MCPServer{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// MCPApplyAuth applies the server's configured upstream authentication header.
func MCPApplyAuth(req *http.Request, server model.MCPServer) {
	if server.AuthSecret == "" {
		return
	}
	switch server.AuthType {
	case model.MCPAuthBearer:
		req.Header.Set("Authorization", "Bearer "+server.AuthSecret)
	case model.MCPAuthHeader:
		h := strings.TrimSpace(server.AuthHeader)
		if h == "" {
			h = "X-API-Key"
		}
		req.Header.Set(h, server.AuthSecret)
	}
}

// MCPServerSyncTools calls JSON-RPC tools/list against the upstream MCP endpoint and saves discovered tools.
func MCPServerSyncTools(ctx context.Context, id uint) (model.MCPServer, error) {
	server, err := MCPServerGetByID(ctx, id)
	if err != nil {
		return model.MCPServer{}, err
	}
	timeout := time.Duration(server.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	client := &http.Client{Timeout: timeout}
	reqBody := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.EndpointURL, bytes.NewReader(reqBody))
	if err != nil {
		return model.MCPServer{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	MCPApplyAuth(req, server)

	resp, err := client.Do(req)
	if err != nil {
		return model.MCPServer{}, fmt.Errorf("mcp tools/list failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return model.MCPServer{}, fmt.Errorf("mcp tools/list HTTP %d", resp.StatusCode)
	}
	var rpcResp struct {
		Result struct {
			Tools []model.MCPToolSpec `json:"tools"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		return model.MCPServer{}, fmt.Errorf("invalid mcp JSON-RPC response: %w", err)
	}
	if rpcResp.Error != nil && rpcResp.Error.Message != "" {
		return model.MCPServer{}, errors.New(rpcResp.Error.Message)
	}
	server.Tools = rpcResp.Result.Tools
	if server.Tools == nil {
		server.Tools = []model.MCPToolSpec{}
	}
	if err := db.GetDB().WithContext(ctx).Model(&server).Select("tools").Updates(&server).Error; err != nil {
		return model.MCPServer{}, err
	}
	return server, nil
}

// MCPCheckBalance verifies the caller (or org) can afford price_per_call including credit limit.
func MCPCheckBalance(ctx context.Context, userID, orgID uint, price float64) error {
	if price <= 0 {
		return nil
	}
	if orgID > 0 {
		var org model.Organization
		if err := db.GetDB().WithContext(ctx).First(&org, orgID).Error; err != nil {
			return err
		}
		if org.Balance+org.CreditLimit-org.Frozen < price {
			return errInsufficientBalance
		}
		return nil
	}
	var u model.User
	if err := db.GetDB().WithContext(ctx).First(&u, userID).Error; err != nil {
		return err
	}
	if u.Balance+u.CreditLimit-u.Frozen < price {
		return errInsufficientBalance
	}
	return nil
}

// MCPChargeAndLog atomically deducts tool call cost (for successful tools/call), updates aggregates, and logs the call.
func MCPChargeAndLog(ctx context.Context, userID, orgID uint, apiKeyID int, server model.MCPServer, method, toolName string, statusCode int, durationMs int64, errMsg string) (float64, error) {
	shouldCharge := method == "tools/call" && statusCode >= 200 && statusCode < 300 && server.PricePerCall > 0
	var billed float64
	if shouldCharge {
		billed = server.PricePerCall
	}
	if len(errMsg) > 500 {
		errMsg = errMsg[:500]
	}

	err := db.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := db.AcquireWriteLock(tx); err != nil {
			return err
		}
		if billed > 0 {
			if orgID > 0 {
				res := tx.Exec(
					"UPDATE organizations SET balance = balance - ?, total_spent = total_spent + ? WHERE id = ? AND balance + credit_limit - frozen >= ?",
					billed, billed, orgID, billed,
				)
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected == 0 {
					return errInsufficientBalance
				}
			} else {
				res := tx.Exec(
					"UPDATE users SET balance = balance - ?, total_spent = total_spent + ? WHERE id = ? AND balance + credit_limit - frozen >= ?",
					billed, billed, userID, billed,
				)
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected == 0 {
					return errInsufficientBalance
				}
				if err := ledgerRecord(tx, model.BillingLedger{
					UserID:       userID,
					Kind:         model.LedgerKindSettle,
					Amount:       -billed,
					Cost:         billed,
					BalanceAfter: balanceOf(tx, userID),
					ModelName:    "mcp:" + server.Slug,
					Note:         "MCP " + toolName,
				}); err != nil {
					return err
				}
			}
		}
		if err := tx.Exec(
			"UPDATE mcp_servers SET total_calls = total_calls + 1, total_revenue = total_revenue + ? WHERE id = ?",
			billed, server.ID,
		).Error; err != nil {
			return err
		}
		return tx.Create(&model.MCPCallLog{
			ServerID:   server.ID,
			ServerSlug: server.Slug,
			UserID:     userID,
			OrgID:      orgID,
			APIKeyID:   apiKeyID,
			Method:     method,
			ToolName:   toolName,
			StatusCode: statusCode,
			DurationMs: durationMs,
			Cost:       billed,
			ErrorMsg:   errMsg,
			CreatedAt:  time.Now(),
		}).Error
	})
	if err == nil && billed > 0 && orgID == 0 {
		UserTouchBalance(userID)
	}
	return billed, err
}

// MCPCallLogList lists recent MCP gateway calls.
func MCPCallLogList(ctx context.Context, userID uint, isAdmin bool, limit int) ([]model.MCPCallLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := db.GetDB().WithContext(ctx).Order("id DESC").Limit(limit)
	if !isAdmin {
		q = q.Where("user_id = ?", userID)
	}
	rows := []model.MCPCallLog{}
	err := q.Find(&rows).Error
	return rows, err
}
