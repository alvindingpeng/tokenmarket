package handlers

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/server/middleware"
	"github.com/alvindingpeng/switchyard/internal/server/resp"
	"github.com/alvindingpeng/switchyard/internal/server/router"
	"github.com/gin-gonic/gin"
)

func init() {
	router.NewGroupRouter("/api/v1/prompts").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("", http.MethodGet).
				Handle(listPromptTemplates),
		).
		AddRoute(
			router.NewRoute("", http.MethodPost).
				Use(middleware.RequireJSON()).
				Handle(createPromptTemplate),
		).
		AddRoute(
			router.NewRoute("/:id", http.MethodPut).
				Use(middleware.RequireJSON()).
				Handle(updatePromptTemplate),
		).
		AddRoute(
			router.NewRoute("/:id", http.MethodDelete).
				Handle(deletePromptTemplate),
		)
}

func listPromptTemplates(c *gin.Context) {
	userID, _ := middleware.CurrentUser(c)
	var orgID uint
	if raw := strings.TrimSpace(c.Query("org_id")); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil {
			orgID = uint(parsed)
		}
	}
	items, err := op.PromptTemplateList(c.Request.Context(), userID, orgID)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": items})
}

func createPromptTemplate(c *gin.Context) {
	var input op.PromptTemplateInput
	if err := c.ShouldBindJSON(&input); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	tpl, err := op.PromptTemplateCreate(c.Request.Context(), userID, input)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, tpl)
}

func updatePromptTemplate(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	var input op.PromptTemplateInput
	if err := c.ShouldBindJSON(&input); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	tpl, err := op.PromptTemplateUpdate(c.Request.Context(), userID, uint(id), input)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, tpl)
}

func deletePromptTemplate(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	if err := op.PromptTemplateDelete(c.Request.Context(), userID, uint(id)); err != nil {
		resp.Error(c, http.StatusNotFound, err.Error())
		return
	}
	resp.Success(c, gin.H{"deleted": id})
}
