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
	router.NewGroupRouter("/api/v1/referral").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("/summary", http.MethodGet).
				Handle(getReferralSummary),
		)

	router.NewGroupRouter("/api/v1/admin/referral").
		Use(middleware.Auth(), middleware.RequireRole(model.RoleAdmin)).
		AddRoute(
			router.NewRoute("/rewards", http.MethodGet).
				Handle(adminListReferralRewards),
		)
}

func getReferralSummary(c *gin.Context) {
	userID, _ := middleware.CurrentUser(c)
	summary, err := op.ReferralSummaryForUser(c.Request.Context(), userID)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, summary)
}

func adminListReferralRewards(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	offset, _ := strconv.Atoi(c.Query("offset"))
	items, total, err := op.ReferralRewardsListAdmin(c.Request.Context(), limit, offset)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": items, "total": total})
}
