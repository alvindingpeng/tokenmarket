package handlers

import (
	"fmt"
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
	router.NewGroupRouter("/api/v1/channel-group").
		Use(middleware.Auth()).
		Use(middleware.RequireJSON()).
		AddRoute(
			router.NewRoute("/list", http.MethodGet).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(listChannelGroups),
		).
		AddRoute(
			router.NewRoute("/create", http.MethodPost).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(createChannelGroup),
		).
		AddRoute(
			router.NewRoute("/update", http.MethodPost).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(updateChannelGroup),
		).
		AddRoute(
			router.NewRoute("/delete/:id", http.MethodDelete).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(deleteChannelGroup),
		).
		AddRoute(
			router.NewRoute("/members", http.MethodPost).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(setChannelGroupMembers),
		).
		AddRoute(
			router.NewRoute("/batch/enable", http.MethodPost).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(batchEnableChannelGroup),
		).
		AddRoute(
			router.NewRoute("/batch/concurrency", http.MethodPost).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(batchConcurrencyChannelGroup),
		).
		AddRoute(
			router.NewRoute("/batch/breaker-reset", http.MethodPost).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(batchBreakerResetChannelGroup),
		).
		AddRoute(
			router.NewRoute("/batch/auto-add", http.MethodPost).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(batchAutoAddChannelGroup),
		).
		AddRoute(
			router.NewRoute("/analytics", http.MethodGet).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(getChannelGroupAnalytics),
		)
}

func listChannelGroups(c *gin.Context) {
	resp.Success(c, op.ChannelGroupList(scopeOf(c)))
}

func createChannelGroup(c *gin.Context) {
	var req struct {
		Name        string                   `json:"name"`
		Color       string                   `json:"color"`
		Description string                   `json:"description"`
		SortOrder   int                      `json:"sort_order"`
		Policy      model.ChannelGroupPolicy `json:"policy"`
		ChannelIDs  []int                    `json:"channel_ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	group := &model.ChannelGroup{
		Name:        req.Name,
		Color:       req.Color,
		Description: req.Description,
		SortOrder:   req.SortOrder,
		Policy:      req.Policy,
	}
	created, err := op.ChannelGroupCreate(group, req.ChannelIDs, scopeOf(c), c.Request.Context())
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "channel-group.create", fmt.Sprintf("channel-group#%d", created.ID),
		fmt.Sprintf("name=%s channels=%d", created.Name, created.ChannelCount))
	resp.Success(c, created)
}

func updateChannelGroup(c *gin.Context) {
	var req struct {
		ID          int                      `json:"id"`
		Name        string                   `json:"name"`
		Color       string                   `json:"color"`
		Description string                   `json:"description"`
		SortOrder   int                      `json:"sort_order"`
		Policy      model.ChannelGroupPolicy `json:"policy"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	updated, err := op.ChannelGroupUpdate(&model.ChannelGroup{
		ID:          req.ID,
		Name:        req.Name,
		Color:       req.Color,
		Description: req.Description,
		SortOrder:   req.SortOrder,
		Policy:      req.Policy,
	}, scopeOf(c), c.Request.Context())
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "channel-group.update", fmt.Sprintf("channel-group#%d", updated.ID), fmt.Sprintf("name=%s", updated.Name))
	resp.Success(c, updated)
}

func deleteChannelGroup(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	if err := op.ChannelGroupDelete(id, scopeOf(c), c.Request.Context()); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "channel-group.delete", fmt.Sprintf("channel-group#%d", id), "deleted")
	resp.Success(c, nil)
}

func setChannelGroupMembers(c *gin.Context) {
	var req struct {
		ID         int   `json:"id"`
		ChannelIDs []int `json:"channel_ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ID <= 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	updated, err := op.ChannelGroupSetMembers(req.ID, req.ChannelIDs, scopeOf(c), c.Request.Context())
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "channel-group.members", fmt.Sprintf("channel-group#%d", updated.ID),
		fmt.Sprintf("channels=%d", updated.ChannelCount))
	resp.Success(c, updated)
}

func batchEnableChannelGroup(c *gin.Context) {
	var req struct {
		ID      int  `json:"id"`
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ID <= 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	count, err := op.ChannelGroupBatchEnable(req.ID, req.Enabled, scopeOf(c), c.Request.Context())
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "channel-group.batch-enable", fmt.Sprintf("channel-group#%d", req.ID),
		fmt.Sprintf("enabled=%v count=%d", req.Enabled, count))
	resp.Success(c, gin.H{"count": count})
}

func batchConcurrencyChannelGroup(c *gin.Context) {
	var req struct {
		ID             int   `json:"id"`
		MaxConcurrency int64 `json:"max_concurrency"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ID <= 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	count, err := op.ChannelGroupBatchSetMaxConcurrency(req.ID, req.MaxConcurrency, scopeOf(c), c.Request.Context())
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "channel-group.batch-concurrency", fmt.Sprintf("channel-group#%d", req.ID),
		fmt.Sprintf("max_concurrency=%d count=%d", req.MaxConcurrency, count))
	resp.Success(c, gin.H{"count": count})
}

func batchBreakerResetChannelGroup(c *gin.Context) {
	var req struct {
		ID int `json:"id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ID <= 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	count, err := op.ChannelGroupBatchResetBreaker(req.ID, scopeOf(c), c.Request.Context())
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "channel-group.batch-breaker-reset", fmt.Sprintf("channel-group#%d", req.ID),
		fmt.Sprintf("reset=%d", count))
	resp.Success(c, gin.H{"count": count})
}

func batchAutoAddChannelGroup(c *gin.Context) {
	var req struct {
		ID int `json:"id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ID <= 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	actorID, _ := middleware.CurrentUser(c)
	channels, added, failed, err := op.AutoAddChannelGroupRun(
		c.Request.Context(),
		req.ID,
		scopeOf(c),
		actorID,
		func(cfg model.ChannelConfig) (*http.Client, error) {
			return probeHTTPClient(cfg)
		},
	)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "channel-group.batch-auto-add", fmt.Sprintf("channel-group#%d", req.ID),
		fmt.Sprintf("channels=%d added=%d failed=%d", channels, added, failed))
	resp.Success(c, gin.H{
		"channels": channels,
		"added":    added,
		"failed":   failed,
	})
}

func getChannelGroupAnalytics(c *gin.Context) {
	items, err := op.ChannelGroupAnalytics(
		scopeOf(c),
		c.Query("start_date"),
		c.Query("end_date"),
		c.Request.Context(),
	)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": items})
}
