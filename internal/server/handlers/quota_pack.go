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
	router.NewGroupRouter("/api/v1/quota-packs").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("/plans", http.MethodGet).
				Handle(listEnabledQuotaPackPlans),
		).
		AddRoute(
			router.NewRoute("/my", http.MethodGet).
				Handle(listMyQuotaPacks),
		).
		AddRoute(
			router.NewRoute("/purchase", http.MethodPost).
				Use(middleware.RequireJSON()).
				Handle(purchaseQuotaPack),
		).
		AddRoute(
			router.NewRoute("/:id/auto-renew", http.MethodPost).
				Use(middleware.RequireJSON()).
				Handle(toggleQuotaPackAutoRenew),
		)

	router.NewGroupRouter("/api/v1/admin/quota-packs").
		Use(middleware.Auth(), middleware.RequireRole(model.RoleAdmin)).
		AddRoute(
			router.NewRoute("/plans", http.MethodGet).
				Handle(adminListQuotaPackPlans),
		).
		AddRoute(
			router.NewRoute("/plans", http.MethodPost).
				Use(middleware.RequireJSON()).
				Handle(adminCreateQuotaPackPlan),
		).
		AddRoute(
			router.NewRoute("/plans/:id", http.MethodPut).
				Use(middleware.RequireJSON()).
				Handle(adminUpdateQuotaPackPlan),
		).
		AddRoute(
			router.NewRoute("/plans/:id", http.MethodDelete).
				Handle(adminDeleteQuotaPackPlan),
		).
		AddRoute(
			router.NewRoute("/grant", http.MethodPost).
				Use(middleware.RequireJSON()).
				Handle(adminGrantQuotaPack),
		)
}

func listEnabledQuotaPackPlans(c *gin.Context) {
	plans, err := op.QuotaPackPlanList(c.Request.Context(), true)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": plans})
}

func listMyQuotaPacks(c *gin.Context) {
	userID, _ := middleware.CurrentUser(c)
	packs, err := op.QuotaPackListUser(c.Request.Context(), userID)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": packs})
}

func purchaseQuotaPack(c *gin.Context) {
	var body struct {
		PlanID uint `json:"plan_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.PlanID == 0 {
		resp.Error(c, http.StatusBadRequest, "plan_id is required")
		return
	}
	userID, _ := middleware.CurrentUser(c)
	pack, err := op.QuotaPackPurchase(c.Request.Context(), userID, body.PlanID)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "quota_pack.purchase", pack.PlanName, strconv.FormatUint(pack.ID, 10))
	resp.Success(c, pack)
}

func toggleQuotaPackAutoRenew(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	var body struct {
		AutoRenew bool `json:"auto_renew"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	pack, err := op.QuotaPackToggleAutoRenew(c.Request.Context(), userID, id, !body.AutoRenew)
	if err != nil {
		resp.Error(c, http.StatusNotFound, err.Error())
		return
	}
	resp.Success(c, pack)
}

func adminListQuotaPackPlans(c *gin.Context) {
	plans, err := op.QuotaPackPlanList(c.Request.Context(), false)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": plans})
}

func adminCreateQuotaPackPlan(c *gin.Context) {
	var input op.QuotaPackPlanInput
	if err := c.ShouldBindJSON(&input); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	plan, err := op.QuotaPackPlanCreate(c.Request.Context(), input)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "quota_pack.plan_create", plan.Name, strconv.FormatUint(uint64(plan.ID), 10))
	resp.Success(c, plan)
}

func adminUpdateQuotaPackPlan(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, "invalid plan id")
		return
	}
	var input op.QuotaPackPlanInput
	if err := c.ShouldBindJSON(&input); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	plan, err := op.QuotaPackPlanUpdate(c.Request.Context(), uint(id), input)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "quota_pack.plan_update", plan.Name, strconv.FormatUint(id, 10))
	resp.Success(c, plan)
}

func adminDeleteQuotaPackPlan(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, "invalid plan id")
		return
	}
	if err := op.QuotaPackPlanDelete(c.Request.Context(), uint(id)); err != nil {
		resp.Error(c, http.StatusNotFound, err.Error())
		return
	}
	audit(c, "quota_pack.plan_delete", strconv.FormatUint(id, 10), "")
	resp.Success(c, "deleted")
}

func adminGrantQuotaPack(c *gin.Context) {
	var body struct {
		UserID uint `json:"user_id"`
		PlanID uint `json:"plan_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.UserID == 0 || body.PlanID == 0 {
		resp.Error(c, http.StatusBadRequest, "user_id and plan_id are required")
		return
	}
	pack, err := op.QuotaPackGrantAdmin(c.Request.Context(), body.UserID, body.PlanID)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "quota_pack.grant", strconv.FormatUint(uint64(body.UserID), 10), pack.PlanName)
	resp.Success(c, pack)
}
