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
	router.NewGroupRouter("/api/v1/guard").
		Use(middleware.Auth()).
		Use(middleware.RequireJSON()).
		AddRoute(
			router.NewRoute("/rules", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listGuardRules),
		).
		AddRoute(
			router.NewRoute("/rules", http.MethodPost).
				Allow(model.RoleAdmin).
				Handle(createGuardRule),
		).
		AddRoute(
			router.NewRoute("/rules/import", http.MethodPost).
				Allow(model.RoleAdmin).
				Handle(importGuardRules),
		).
		AddRoute(
			router.NewRoute("/rules/:id", http.MethodPut).
				Allow(model.RoleAdmin).
				Handle(updateGuardRule),
		).
		AddRoute(
			router.NewRoute("/rules/:id", http.MethodDelete).
				Allow(model.RoleAdmin).
				Handle(deleteGuardRule),
		).
		AddRoute(
			router.NewRoute("/test", http.MethodPost).
				Allow(model.RoleAdmin).
				Handle(testGuardText),
		)
}

type guardRuleReq struct {
	Word     string `json:"word"`
	Category string `json:"category"`
	Action   string `json:"action"`
	Enabled  *bool  `json:"enabled"`
}

func listGuardRules(c *gin.Context) {
	rules, err := op.GuardRuleList(c.Request.Context())
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": rules})
}

func createGuardRule(c *gin.Context) {
	var req guardRuleReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	enabled := req.Enabled == nil || *req.Enabled
	rule, err := op.GuardRuleCreate(c.Request.Context(), req.Word, req.Category, req.Action, enabled)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "guard.rule_create", rule.Word, rule.Action)
	resp.Success(c, rule)
}

func importGuardRules(c *gin.Context) {
	var req struct {
		Words    string `json:"words"`
		Category string `json:"category"`
		Action   string `json:"action"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	created, skipped, err := op.GuardRuleBatchImport(c.Request.Context(), req.Words, req.Category, req.Action)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "guard.rule_import", req.Category, "created="+strconv.Itoa(created)+" skipped="+strconv.Itoa(skipped))
	resp.Success(c, gin.H{"created": created, "skipped": skipped})
}

func updateGuardRule(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	var req guardRuleReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	enabled := req.Enabled == nil || *req.Enabled
	rule, err := op.GuardRuleUpdate(c.Request.Context(), uint(id), req.Word, req.Category, req.Action, enabled)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "guard.rule_update", rule.Word, rule.Action)
	resp.Success(c, rule)
}

func deleteGuardRule(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	if err := op.GuardRuleDelete(c.Request.Context(), uint(id)); err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	audit(c, "guard.rule_delete", strconv.FormatUint(id, 10), "")
	resp.Success(c, nil)
}

func testGuardText(c *gin.Context) {
	var req struct {
		Text string `json:"text"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	resp.Success(c, op.GuardTestText(c.Request.Context(), req.Text))
}
