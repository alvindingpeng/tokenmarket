package handlers

import (
	"net/http"

	"github.com/alvindingpeng/switchyard/internal/cluster"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/relay"
	"github.com/alvindingpeng/switchyard/internal/server/middleware"
	"github.com/alvindingpeng/switchyard/internal/server/resp"
	"github.com/alvindingpeng/switchyard/internal/server/router"
	"github.com/alvindingpeng/switchyard/internal/telemetry"
	"github.com/gin-gonic/gin"
)

func init() {
	router.NewGroupRouter("/api/v1/cluster").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("/status", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(getClusterStatus),
		)

	router.NewGroupRouter("/api/v1/cache").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("/stats", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(getResponseCacheStats),
		).
		AddRoute(
			router.NewRoute("/clear", http.MethodPost).
				Allow(model.RoleAdmin).
				Handle(clearResponseCache),
		)

	router.NewGroupRouter("/api/v1/observability").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("/stats", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(getObservabilityStats),
		).
		AddRoute(
			router.NewRoute("/test", http.MethodPost).
				Use(middleware.RequireJSON()).
				Allow(model.RoleAdmin).
				Handle(testObservabilityTarget),
		)
}

func getClusterStatus(c *gin.Context) {
	resp.Success(c, cluster.Status(c.Request.Context()))
}

func getResponseCacheStats(c *gin.Context) {
	resp.Success(c, relay.ResponseCacheStats())
}

func clearResponseCache(c *gin.Context) {
	relay.ResponseCacheClear()
	resp.Success(c, gin.H{"cleared": true})
}

func getObservabilityStats(c *gin.Context) {
	resp.Success(c, telemetry.Stats())
}

func testObservabilityTarget(c *gin.Context) {
	var req struct {
		Target string `json:"target"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	if err := telemetry.TestConnectivity(c.Request.Context(), req.Target); err != nil {
		resp.Error(c, http.StatusBadGateway, err.Error())
		return
	}
	resp.Success(c, gin.H{"ok": true})
}
