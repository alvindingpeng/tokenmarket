package handlers

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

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

	catalogTotal := len(items)
	installedCount := 0
	for _, it := range items {
		if it.Installed {
			installedCount++
		}
	}

	tab := strings.TrimSpace(c.Query("tab"))
	kw := strings.ToLower(strings.TrimSpace(c.Query("q")))
	filtered := items
	if (tab != "" && tab != "all") || kw != "" {
		filtered = make([]op.PluginMarketView, 0, len(items))
		for _, it := range items {
			switch tab {
			case "official":
				if it.CatalogTier != "official" {
					continue
				}
			case "installed":
				if !it.Installed {
					continue
				}
			case "native":
				if it.CloudSupport != "native" {
					continue
				}
			case "paste_callback":
				if it.CloudSupport != "paste_callback" {
					continue
				}
			}
			if kw != "" && !pluginMarketMatchesQuery(it, kw) {
				continue
			}
			filtered = append(filtered, it)
		}
	}

	sortBy := strings.TrimSpace(c.Query("sort"))
	if sortBy == "stars" || sortBy == "name" {
		sorted := append([]op.PluginMarketView(nil), filtered...)
		sort.SliceStable(sorted, func(i, j int) bool {
			if sortBy == "stars" {
				if sorted[i].Stars != sorted[j].Stars {
					return sorted[i].Stars > sorted[j].Stars
				}
			}
			return strings.ToLower(sorted[i].Name) < strings.ToLower(sorted[j].Name)
		})
		filtered = sorted
	}

	total := len(filtered)
	page, _ := strconv.Atoi(strings.TrimSpace(c.Query("page")))
	pageSize, _ := strconv.Atoi(strings.TrimSpace(c.Query("page_size")))
	if page > 0 {
		if pageSize <= 0 {
			pageSize = 24
		}
		if pageSize > 100 {
			pageSize = 100
		}
		totalPages := (total + pageSize - 1) / pageSize
		if totalPages < 1 {
			totalPages = 1
		}
		if page > totalPages {
			page = totalPages
		}
		start := (page - 1) * pageSize
		end := start + pageSize
		if start > total {
			start = total
		}
		if end > total {
			end = total
		}
		resp.Success(c, gin.H{
			"runtime":         op.PluginRuntimeStatus(),
			"source":          source,
			"items":           filtered[start:end],
			"total":           total,
			"catalog_total":   catalogTotal,
			"installed_count": installedCount,
			"page":            page,
			"page_size":       pageSize,
			"total_pages":     totalPages,
		})
		return
	}

	resp.Success(c, gin.H{
		"runtime":         op.PluginRuntimeStatus(),
		"source":          source,
		"items":           filtered,
		"total":           total,
		"catalog_total":   catalogTotal,
		"installed_count": installedCount,
		"page":            1,
		"page_size":       total,
		"total_pages":     1,
	})
}

func pluginMarketMatchesQuery(item op.PluginMarketView, kw string) bool {
	if strings.Contains(strings.ToLower(item.Name), kw) ||
		strings.Contains(strings.ToLower(item.Package), kw) ||
		strings.Contains(strings.ToLower(item.Repo), kw) {
		return true
	}
	for _, p := range item.Providers {
		if strings.Contains(strings.ToLower(p), kw) {
			return true
		}
	}
	if strings.Contains(strings.ToLower(item.Summary["zh"]), kw) ||
		strings.Contains(strings.ToLower(item.Summary["en"]), kw) {
		return true
	}
	return false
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
