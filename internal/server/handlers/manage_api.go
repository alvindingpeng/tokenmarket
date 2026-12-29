package handlers

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/server/middleware"
	"github.com/alvindingpeng/switchyard/internal/server/resp"
	"github.com/alvindingpeng/switchyard/internal/server/router"
	"github.com/gin-gonic/gin"
)

func init() {
	router.NewGroupRouter("/api/v1/manage").
		Use(ManagementKeyAuth()).
		AddRoute(router.NewRoute("/account", http.MethodGet).Handle(manageGetAccount)).
		AddRoute(router.NewRoute("/apikeys", http.MethodGet).Handle(manageListAPIKeys)).
		AddRoute(router.NewRoute("/apikeys", http.MethodPost).Use(middleware.RequireJSON()).Handle(manageCreateAPIKey)).
		AddRoute(router.NewRoute("/apikeys/:id", http.MethodPatch).Use(middleware.RequireJSON()).Handle(manageUpdateAPIKey)).
		AddRoute(router.NewRoute("/apikeys/:id", http.MethodDelete).Handle(manageDeleteAPIKey)).
		AddRoute(router.NewRoute("/usage", http.MethodGet).Handle(manageGetUsage)).
		AddRoute(router.NewRoute("/org/members", http.MethodGet).Handle(manageListOrgMembers)).
		AddRoute(router.NewRoute("/org/members", http.MethodPost).Use(middleware.RequireJSON()).Handle(manageAddOrgMember)).
		AddRoute(router.NewRoute("/org/members/:uid", http.MethodDelete).Handle(manageRemoveOrgMember))
}

// ManagementKeyAuth authenticates `sk-admin-...` management API keys strictly scoped to /api/v1/manage/*.
func ManagementKeyAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		var rawKey string
		if k := c.Request.Header.Get("x-api-key"); k != "" {
			rawKey = k
		} else if authz := c.Request.Header.Get("Authorization"); authz != "" {
			rawKey = strings.TrimPrefix(authz, "Bearer ")
		}
		rawKey = strings.TrimSpace(rawKey)
		if rawKey == "" {
			resp.Error(c, http.StatusUnauthorized, resp.ErrUnauthorized)
			c.Abort()
			return
		}
		apiKeyObj, err := op.APIKeyResolveCredential(rawKey, c.Request.Context())
		if err != nil {
			resp.Error(c, http.StatusUnauthorized, resp.ErrUnauthorized)
			c.Abort()
			return
		}
		if !apiKeyObj.IsManagement {
			resp.Error(c, http.StatusForbidden, "management API key (sk-admin-...) is required")
			c.Abort()
			return
		}
		if !apiKeyObj.Enabled {
			resp.Error(c, http.StatusUnauthorized, "management key is disabled")
			c.Abort()
			return
		}
		if apiKeyObj.ExpireAt > 0 && apiKeyObj.ExpireAt < time.Now().Unix() {
			resp.Error(c, http.StatusUnauthorized, "management key has expired")
			c.Abort()
			return
		}
		if len(apiKeyObj.AllowedIPs) > 0 && !model.IPMatchesAllowed(c.ClientIP(), apiKeyObj.AllowedIPs) {
			resp.Error(c, http.StatusForbidden, "IP address not allowed for this management key")
			c.Abort()
			return
		}
		owner, err := op.UserGetByID(apiKeyObj.UserID)
		if err != nil || owner.Status != model.StatusActive {
			resp.Error(c, http.StatusUnauthorized, "management key owner is inactive")
			c.Abort()
			return
		}
		if apiKeyObj.OrgID > 0 && owner.Role != model.RoleAdmin && !op.OrgCanAdmin(c.Request.Context(), owner.ID, apiKeyObj.OrgID) {
			resp.Error(c, http.StatusForbidden, "management key owner no longer holds organization admin role")
			c.Abort()
			return
		}
		c.Set("manage_user_id", int(apiKeyObj.UserID))
		c.Set("manage_org_id", int(apiKeyObj.OrgID))
		c.Set("manage_key_id", apiKeyObj.ID)
		c.Next()
	}
}

func manageScope(c *gin.Context) (userID uint, orgID uint) {
	return uint(c.GetInt("manage_user_id")), uint(c.GetInt("manage_org_id"))
}

func manageGetAccount(c *gin.Context) {
	userID, orgID := manageScope(c)
	if orgID > 0 {
		org, err := op.OrgGet(c.Request.Context(), orgID)
		if err != nil {
			resp.Error(c, http.StatusNotFound, err.Error())
			return
		}
		resp.Success(c, gin.H{
			"scope":           "organization",
			"org_id":          org.ID,
			"name":            org.Name,
			"balance":         org.Balance,
			"frozen":          org.Frozen,
			"credit_limit":    org.CreditLimit,
			"total_spent":     org.TotalSpent,
			"invoice_title":   org.InvoiceTitle,
			"invoice_tax_id":  org.InvoiceTaxID,
			"invoice_address": org.InvoiceAddress,
			"billing_email":   org.BillingEmail,
		})
		return
	}
	user, err := op.UserGetByID(userID)
	if err != nil {
		resp.Error(c, http.StatusNotFound, err.Error())
		return
	}
	resp.Success(c, gin.H{
		"scope":           "personal",
		"user_id":         user.ID,
		"username":        user.Username,
		"email":           user.Email,
		"balance":         user.Balance,
		"frozen":          user.Frozen,
		"credit_limit":    user.CreditLimit,
		"total_spent":     user.TotalSpent,
		"invoice_title":   user.InvoiceTitle,
		"invoice_tax_id":  user.InvoiceTaxID,
		"invoice_address": user.InvoiceAddress,
		"billing_email":   user.BillingEmail,
	})
}

func manageListAPIKeys(c *gin.Context) {
	userID, orgID := manageScope(c)
	var keys []model.APIKey
	q := db.GetDB().WithContext(c.Request.Context()).Order("id DESC")
	if orgID > 0 {
		q = q.Where("org_id = ?", orgID)
	} else {
		q = q.Where("user_id = ? AND org_id = 0", userID)
	}
	if err := q.Find(&keys).Error; err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, keys)
}

func manageCreateAPIKey(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	userID, orgID := manageScope(c)
	var req model.APIKey
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		resp.Error(c, http.StatusBadRequest, "name is required")
		return
	}
	if !model.IsValidRoutingPreference(req.RoutingPreference) {
		resp.Error(c, http.StatusBadRequest, "invalid routing_preference")
		return
	}
	if req.RoutingPreference == "" {
		req.RoutingPreference = model.RoutingPreferenceInherit
	}
	// Management keys can only mint standard inference sub-keys (no recursive admin key escalation).
	req.ID = 0
	req.UserID = userID
	req.OrgID = orgID
	req.IsManagement = false
	req.APIKey = ""
	req.KeyHash, req.KeyPrefix, req.KeyLast4 = "", "", ""
	if err := op.APIKeyCreate(&req, c.Request.Context()); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, req)
}

func manageLoadScopedKey(c *gin.Context, id int) (model.APIKey, bool) {
	userID, orgID := manageScope(c)
	key, err := op.APIKeyGet(id, c.Request.Context())
	if err != nil {
		resp.Error(c, http.StatusNotFound, "API key not found")
		return model.APIKey{}, false
	}
	if orgID > 0 {
		if key.OrgID != orgID {
			resp.Error(c, http.StatusNotFound, "API key not found")
			return model.APIKey{}, false
		}
	} else {
		if key.UserID != userID || key.OrgID != 0 {
			resp.Error(c, http.StatusNotFound, "API key not found")
			return model.APIKey{}, false
		}
	}
	if key.IsManagement {
		resp.Error(c, http.StatusForbidden, "cannot modify or delete a management key via management API")
		return model.APIKey{}, false
	}
	return key, true
}

func manageUpdateAPIKey(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	existing, ok := manageLoadScopedKey(c, id)
	if !ok {
		return
	}
	var req model.APIKeyUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	updated, err := op.APIKeyUpdate(id, &req, model.Scope{ID: existing.UserID, Role: model.RoleUser}, c.Request.Context())
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, updated)
}

func manageDeleteAPIKey(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	existing, ok := manageLoadScopedKey(c, id)
	if !ok {
		return
	}
	if err := op.APIKeyDelete(id, model.Scope{ID: existing.UserID, Role: model.RoleUser}, c.Request.Context()); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, gin.H{"deleted": id})
}

func manageGetUsage(c *gin.Context) {
	userID, orgID := manageScope(c)
	stmt, err := op.BuildMonthlyStatement(c.Request.Context(), userID, orgID, strings.TrimSpace(c.Query("month")))
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, stmt)
}

func manageListOrgMembers(c *gin.Context) {
	_, orgID := manageScope(c)
	if orgID == 0 {
		resp.Error(c, http.StatusBadRequest, "this endpoint requires an organization-scoped management key")
		return
	}
	members, err := op.OrgListMembers(c.Request.Context(), orgID)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, members)
}

func manageAddOrgMember(c *gin.Context) {
	userID, orgID := manageScope(c)
	if orgID == 0 {
		resp.Error(c, http.StatusBadRequest, "this endpoint requires an organization-scoped management key")
		return
	}
	var req struct {
		Identifier string        `json:"identifier"`
		Role       model.OrgRole `json:"role"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Identifier) == "" {
		resp.Error(c, http.StatusBadRequest, "identifier is required")
		return
	}
	if req.Role == "" {
		req.Role = model.OrgRoleDeveloper
	}
	member, err := op.OrgAddMember(c.Request.Context(), orgID, userID, false, req.Identifier, req.Role)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, member)
}

func manageRemoveOrgMember(c *gin.Context) {
	userID, orgID := manageScope(c)
	if orgID == 0 {
		resp.Error(c, http.StatusBadRequest, "this endpoint requires an organization-scoped management key")
		return
	}
	targetID, err := strconv.ParseUint(c.Param("uid"), 10, 64)
	if err != nil || targetID == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	if err := op.OrgRemoveMember(c.Request.Context(), orgID, userID, false, uint(targetID)); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, gin.H{"removed": targetID})
}
