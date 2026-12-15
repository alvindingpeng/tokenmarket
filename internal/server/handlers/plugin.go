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
	router.NewGroupRouter("/api/v1/plugins").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("/market", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listPluginMarket),
		).
		AddRoute(
			router.NewRoute("/installed", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listInstalledPlugins),
		).
		AddRoute(
			router.NewRoute("/install", http.MethodPost).
				Use(middleware.RequireJSON()).
				Allow(model.RoleAdmin).
				Handle(installPlugin),
		).
		AddRoute(
			router.NewRoute("/:id/toggle", http.MethodPost).
				Use(middleware.RequireJSON()).
				Allow(model.RoleAdmin).
				Handle(togglePlugin),
		).
		AddRoute(
			router.NewRoute("/:id/options", http.MethodPost).
				Use(middleware.RequireJSON()).
				Allow(model.RoleAdmin).
				Handle(updatePluginOptions),
		).
		AddRoute(
			router.NewRoute("/:id", http.MethodDelete).
				Allow(model.RoleAdmin).
				Handle(uninstallPlugin),
		).
		AddRoute(
			router.NewRoute("/providers", http.MethodGet).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(listPluginProviders),
		).
		AddRoute(
			router.NewRoute("/signin/begin", http.MethodPost).
				Use(middleware.RequireJSON()).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(beginPluginSignIn),
		).
		AddRoute(
			router.NewRoute("/signin/complete", http.MethodPost).
				Use(middleware.RequireJSON()).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(completePluginSignIn),
		).
		AddRoute(
			router.NewRoute("/checkin", http.MethodPost).
				Use(middleware.RequireJSON()).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(checkinPluginKey),
		).
		AddRoute(
			router.NewRoute("/ensure-channel", http.MethodPost).
				Use(middleware.RequireJSON()).
				Allow(model.RoleAdmin, model.RoleReseller).
				Handle(ensurePluginChannel),
		)
}

func listPluginMarket(c *gin.Context) {
	force := c.Query("refresh") == "1" || c.Query("refresh") == "true"
	items, source, err := op.PluginMarketList(c.Request.Context(), force)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{
		"runtime": op.PluginRuntimeStatus(),
		"source":  source,
		"items":   items,
	})
}

func listInstalledPlugins(c *gin.Context) {
	items, err := op.PluginInstalledList(c.Request.Context())
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{
		"runtime": op.PluginRuntimeStatus(),
		"items":   items,
	})
}

func installPlugin(c *gin.Context) {
	var req struct {
		Package string `json:"package"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	item, err := op.PluginInstall(c.Request.Context(), req.Package)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, item)
}

func togglePlugin(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	if err := op.PluginToggle(c.Request.Context(), id, req.Enabled); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, nil)
}

func updatePluginOptions(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	var req struct {
		Options map[string]any `json:"options"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	if err := op.PluginUpdateOptions(c.Request.Context(), id, req.Options); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, nil)
}

func uninstallPlugin(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	if err := op.PluginUninstall(c.Request.Context(), id); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, nil)
}

func listPluginProviders(c *gin.Context) {
	resp.Success(c, op.PluginProvidersList())
}

func beginPluginSignIn(c *gin.Context) {
	var req struct {
		ChannelID   int            `json:"channel_id"`
		Name        string         `json:"name"`
		MethodIndex int            `json:"method_index"`
		Inputs      map[string]any `json:"inputs"`
		Enabled     *bool          `json:"enabled"`
		Priority    int            `json:"priority"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ChannelID <= 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	res, saved, err := op.PluginSignInBegin(c.Request.Context(), scopeOf(c), req.ChannelID, req.Name, req.MethodIndex, req.Inputs, enabled, req.Priority)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, gin.H{
		"done":         res.Done,
		"session":      res.Session,
		"url":          res.URL,
		"instructions": res.Instructions,
		"wait_mode":    res.WaitMode,
		"error":        res.Error,
		"saved":        saved,
	})
}

func completePluginSignIn(c *gin.Context) {
	var req struct {
		ChannelID int    `json:"channel_id"`
		Name      string `json:"name"`
		Session   string `json:"session"`
		Code      string `json:"code"`
		Enabled   *bool  `json:"enabled"`
		Priority  int    `json:"priority"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ChannelID <= 0 || req.Session == "" {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	saved, err := op.PluginSignInComplete(c.Request.Context(), scopeOf(c), req.ChannelID, req.Name, req.Session, req.Code, enabled, req.Priority)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, saved)
}

func checkinPluginKey(c *gin.Context) {
	var req struct {
		ChannelID int    `json:"channel_id"`
		KeyName   string `json:"key_name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ChannelID <= 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	results, err := op.PluginCheckinKey(c.Request.Context(), scopeOf(c), req.ChannelID, req.KeyName)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, results)
}

func ensurePluginChannel(c *gin.Context) {
	var req struct {
		ProviderID string `json:"provider_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ProviderID == "" {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	res, err := op.PluginEnsureChannel(c.Request.Context(), scopeOf(c), req.ProviderID)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, res)
}
