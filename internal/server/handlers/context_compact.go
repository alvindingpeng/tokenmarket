package handlers

import (
	"net/http"
	"strconv"

	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/server/middleware"
	"github.com/alvindingpeng/switchyard/internal/server/resp"
	"github.com/alvindingpeng/switchyard/internal/server/router"
	"github.com/gin-gonic/gin"
)

func init() {
	router.NewGroupRouter("/api/v1/context-compact").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("/rules", http.MethodGet).
				Handle(listContextCompactRules),
		).
		AddRoute(
			router.NewRoute("/rules", http.MethodPost).
				Use(middleware.RequireJSON()).
				Handle(createContextCompactRule),
		).
		AddRoute(
			router.NewRoute("/rules/:id", http.MethodPut).
				Use(middleware.RequireJSON()).
				Handle(updateContextCompactRule),
		).
		AddRoute(
			router.NewRoute("/rules/:id", http.MethodDelete).
				Handle(deleteContextCompactRule),
		)
}

func listContextCompactRules(c *gin.Context) {
	userID, _ := middleware.CurrentUser(c)
	items, err := op.ContextCompactRuleList(c.Request.Context(), userID)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	var totalTriggers, totalSaved int64
	for _, r := range items {
		totalTriggers += r.TriggerCount
		totalSaved += r.TokensSaved
	}
	resp.Success(c, gin.H{
		"items":              items,
		"total_triggers":     totalTriggers,
		"total_tokens_saved": totalSaved,
	})
}

func createContextCompactRule(c *gin.Context) {
	var input op.ContextCompactRuleInput
	if err := c.ShouldBindJSON(&input); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	rule, err := op.ContextCompactRuleCreate(c.Request.Context(), userID, input)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, rule)
}

func updateContextCompactRule(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	var input op.ContextCompactRuleInput
	if err := c.ShouldBindJSON(&input); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	rule, err := op.ContextCompactRuleUpdate(c.Request.Context(), userID, uint(id), input)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, rule)
}

func deleteContextCompactRule(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	if err := op.ContextCompactRuleDelete(c.Request.Context(), userID, uint(id)); err != nil {
		resp.Error(c, http.StatusNotFound, err.Error())
		return
	}
	resp.Success(c, gin.H{"deleted": id})
}
