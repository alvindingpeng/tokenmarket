package handlers

import (
	"net/http"
	"strconv"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/server/middleware"
	"github.com/alvindingpeng/switchyard/internal/server/resp"
	"github.com/alvindingpeng/switchyard/internal/server/router"
	"github.com/gin-gonic/gin"
)

func init() {
	router.NewGroupRouter("/api/v1/orgs").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("", http.MethodGet).
				Handle(listOrgs),
		).
		AddRoute(
			router.NewRoute("", http.MethodPost).
				Use(middleware.RequireJSON()).
				Handle(createOrg),
		).
		AddRoute(
			router.NewRoute("/:id", http.MethodGet).
				Handle(getOrg),
		).
		AddRoute(
			router.NewRoute("/:id", http.MethodPut).
				Use(middleware.RequireJSON()).
				Handle(updateOrg),
		).
		AddRoute(
			router.NewRoute("/:id/members", http.MethodGet).
				Handle(listOrgMembers),
		).
		AddRoute(
			router.NewRoute("/:id/members", http.MethodPost).
				Use(middleware.RequireJSON()).
				Handle(addOrgMember),
		).
		AddRoute(
			router.NewRoute("/:id/members/:user_id", http.MethodPut).
				Use(middleware.RequireJSON()).
				Handle(updateOrgMemberRole),
		).
		AddRoute(
			router.NewRoute("/:id/members/:user_id", http.MethodDelete).
				Handle(removeOrgMember),
		).
		AddRoute(
			router.NewRoute("/:id/transfer", http.MethodPost).
				Use(middleware.RequireJSON()).
				Handle(transferToOrg),
		).
		AddRoute(
			router.NewRoute("/:id/admin-adjust", http.MethodPost).
				Use(middleware.RequireJSON()).
				Allow(model.RoleAdmin).
				Handle(adminAdjustOrg),
		)
}

func parseOrgID(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return 0, false
	}
	return uint(id), true
}

func listOrgs(c *gin.Context) {
	userID, role := middleware.CurrentUser(c)
	orgs, err := op.OrgListForUser(c.Request.Context(), userID, role == model.RoleAdmin)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, orgs)
}

func createOrg(c *gin.Context) {
	var req struct {
		Name            string   `json:"name"`
		Description     string   `json:"description"`
		SSOEmailDomains []string `json:"sso_email_domains"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	org, err := op.OrgCreate(c.Request.Context(), userID, req.Name, req.Description, req.SSOEmailDomains)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, org)
}

func getOrg(c *gin.Context) {
	orgID, ok := parseOrgID(c)
	if !ok {
		return
	}
	userID, role := middleware.CurrentUser(c)
	if role != model.RoleAdmin {
		if _, isMember := op.OrgMemberRole(c.Request.Context(), userID, orgID); !isMember {
			resp.Error(c, http.StatusForbidden, "not a member of this organization")
			return
		}
	}
	view, err := op.OrgSummary(c.Request.Context(), orgID, userID)
	if err != nil {
		resp.Error(c, http.StatusNotFound, "organization not found")
		return
	}
	resp.Success(c, view)
}

func updateOrg(c *gin.Context) {
	orgID, ok := parseOrgID(c)
	if !ok {
		return
	}
	var req op.OrgUpdateInput
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, role := middleware.CurrentUser(c)
	org, err := op.OrgUpdate(c.Request.Context(), orgID, userID, role == model.RoleAdmin, req)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, org)
}

func listOrgMembers(c *gin.Context) {
	orgID, ok := parseOrgID(c)
	if !ok {
		return
	}
	userID, role := middleware.CurrentUser(c)
	if role != model.RoleAdmin {
		if _, isMember := op.OrgMemberRole(c.Request.Context(), userID, orgID); !isMember {
			resp.Error(c, http.StatusForbidden, "not a member of this organization")
			return
		}
	}
	members, err := op.OrgListMembers(c.Request.Context(), orgID)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, members)
}

func addOrgMember(c *gin.Context) {
	orgID, ok := parseOrgID(c)
	if !ok {
		return
	}
	var req struct {
		Identifier string        `json:"identifier"`
		Role       model.OrgRole `json:"role"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, role := middleware.CurrentUser(c)
	member, err := op.OrgAddMember(c.Request.Context(), orgID, userID, role == model.RoleAdmin, req.Identifier, req.Role)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, member)
}

func updateOrgMemberRole(c *gin.Context) {
	orgID, ok := parseOrgID(c)
	if !ok {
		return
	}
	targetID, err := strconv.ParseUint(c.Param("user_id"), 10, 64)
	if err != nil || targetID == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	var req struct {
		Role model.OrgRole `json:"role"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, role := middleware.CurrentUser(c)
	if err := op.OrgUpdateMemberRole(c.Request.Context(), orgID, userID, role == model.RoleAdmin, uint(targetID), req.Role); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, gin.H{"updated": true})
}

func removeOrgMember(c *gin.Context) {
	orgID, ok := parseOrgID(c)
	if !ok {
		return
	}
	targetID, err := strconv.ParseUint(c.Param("user_id"), 10, 64)
	if err != nil || targetID == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	userID, role := middleware.CurrentUser(c)
	if err := op.OrgRemoveMember(c.Request.Context(), orgID, userID, role == model.RoleAdmin, uint(targetID)); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, gin.H{"removed": true})
}

func transferToOrg(c *gin.Context) {
	orgID, ok := parseOrgID(c)
	if !ok {
		return
	}
	var req struct {
		Amount float64 `json:"amount"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	org, err := op.OrgTransferFromPersonal(c.Request.Context(), orgID, userID, req.Amount)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, org)
}

func adminAdjustOrg(c *gin.Context) {
	orgID, ok := parseOrgID(c)
	if !ok {
		return
	}
	var req struct {
		BalanceDelta float64  `json:"balance_delta"`
		CreditLimit  *float64 `json:"credit_limit"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	org, err := op.OrgAdminAdjust(c.Request.Context(), orgID, req.BalanceDelta, req.CreditLimit)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, org)
}
