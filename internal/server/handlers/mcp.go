package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/server/middleware"
	"github.com/alvindingpeng/switchyard/internal/server/resp"
	"github.com/alvindingpeng/switchyard/internal/server/router"
	"github.com/gin-gonic/gin"
)

func init() {
	// Unified MCP Gateway proxy (API key authenticated).
	router.NewGroupRouter("/mcp").
		Use(middleware.APIKeyAuth()).
		AddRoute(
			router.NewRoute("/:slug", http.MethodPost).
				Handle(proxyMCPRequest),
		).
		AddRoute(
			router.NewRoute("/:slug/tools", http.MethodGet).
				Handle(listMCPServerTools),
		)

	// User-facing MCP directory and call logs.
	router.NewGroupRouter("/api/v1/mcp").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("/servers", http.MethodGet).
				Handle(listPublicMCPServers),
		).
		AddRoute(
			router.NewRoute("/logs", http.MethodGet).
				Handle(listMCPCallLogs),
		)

	// Admin MCP management endpoints.
	router.NewGroupRouter("/api/v1/admin/mcp").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("/servers", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(adminListMCPServers),
		).
		AddRoute(
			router.NewRoute("/servers", http.MethodPost).
				Use(middleware.RequireJSON()).
				Allow(model.RoleAdmin).
				Handle(adminCreateMCPServer),
		).
		AddRoute(
			router.NewRoute("/servers/:id", http.MethodPut).
				Use(middleware.RequireJSON()).
				Allow(model.RoleAdmin).
				Handle(adminUpdateMCPServer),
		).
		AddRoute(
			router.NewRoute("/servers/:id", http.MethodDelete).
				Allow(model.RoleAdmin).
				Handle(adminDeleteMCPServer),
		).
		AddRoute(
			router.NewRoute("/servers/:id/sync", http.MethodPost).
				Allow(model.RoleAdmin).
				Handle(adminSyncMCPTools),
		)
}

func proxyMCPRequest(c *gin.Context) {
	server, err := op.MCPServerGetBySlug(c.Request.Context(), c.Param("slug"))
	if err != nil || !server.Enabled {
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "MCP server not found or disabled"}})
		return
	}

	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 8<<20))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "failed to read request body"}})
		return
	}

	var rpc struct {
		Method string `json:"method"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	_ = json.Unmarshal(body, &rpc)
	method := strings.TrimSpace(rpc.Method)
	toolName := strings.TrimSpace(rpc.Params.Name)

	userID := uint(c.GetInt("api_key_user_id"))
	orgID := uint(c.GetInt("api_key_org_id"))
	keyID := c.GetInt("api_key_id")

	if method == "tools/call" && server.PricePerCall > 0 {
		if err := op.MCPCheckBalance(c.Request.Context(), userID, orgID, server.PricePerCall); err != nil {
			c.JSON(http.StatusPaymentRequired, gin.H{"error": gin.H{"message": "insufficient balance for MCP tool call"}})
			return
		}
	}

	timeout := time.Duration(server.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, server.EndpointURL, bytes.NewReader(body))
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": gin.H{"message": err.Error()}})
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	op.MCPApplyAuth(req, server)

	start := time.Now()
	upstreamResp, doErr := client.Do(req)
	durMs := time.Since(start).Milliseconds()

	if doErr != nil {
		_, _ = op.MCPChargeAndLog(c.Request.Context(), userID, orgID, keyID, server, method, toolName, http.StatusBadGateway, durMs, doErr.Error())
		c.JSON(http.StatusBadGateway, gin.H{"error": gin.H{"message": doErr.Error()}})
		return
	}
	defer upstreamResp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(upstreamResp.Body, 16<<20))

	errMsg := ""
	if upstreamResp.StatusCode >= 400 {
		errMsg = fmt.Sprintf("HTTP %d", upstreamResp.StatusCode)
	}
	billed, chargeErr := op.MCPChargeAndLog(c.Request.Context(), userID, orgID, keyID, server, method, toolName, upstreamResp.StatusCode, durMs, errMsg)
	if chargeErr != nil {
		c.JSON(http.StatusPaymentRequired, gin.H{"error": gin.H{"message": chargeErr.Error()}})
		return
	}

	c.Header("X-Switchyard-MCP-Server", server.Slug)
	c.Header("X-Switchyard-MCP-Cost", fmt.Sprintf("%.6f", billed))
	ct := upstreamResp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/json"
	}
	c.Data(upstreamResp.StatusCode, ct, respBody)
}

func listMCPServerTools(c *gin.Context) {
	server, err := op.MCPServerGetBySlug(c.Request.Context(), c.Param("slug"))
	if err != nil || !server.Enabled {
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "MCP server not found"}})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"server":         server.Slug,
		"price_per_call": server.PricePerCall,
		"tools":          server.Tools,
	})
}

func listPublicMCPServers(c *gin.Context) {
	views, err := op.MCPServerList(c.Request.Context(), true)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, views)
}

func listMCPCallLogs(c *gin.Context) {
	userID, role := middleware.CurrentUser(c)
	limit, _ := strconv.Atoi(c.Query("limit"))
	logs, err := op.MCPCallLogList(c.Request.Context(), userID, role == model.RoleAdmin, limit)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, logs)
}

func adminListMCPServers(c *gin.Context) {
	views, err := op.MCPServerList(c.Request.Context(), false)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, views)
}

func adminCreateMCPServer(c *gin.Context) {
	var in op.MCPServerInput
	if err := c.ShouldBindJSON(&in); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	s, err := op.MCPServerCreate(c.Request.Context(), in)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, s.View())
}

func adminUpdateMCPServer(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	var in op.MCPServerInput
	if err := c.ShouldBindJSON(&in); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	s, err := op.MCPServerUpdate(c.Request.Context(), uint(id), in)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, s.View())
}

func adminDeleteMCPServer(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	if err := op.MCPServerDelete(c.Request.Context(), uint(id)); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, gin.H{"deleted": true})
}

func adminSyncMCPTools(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	s, err := op.MCPServerSyncTools(c.Request.Context(), uint(id))
	if err != nil {
		resp.Error(c, http.StatusBadGateway, err.Error())
		return
	}
	resp.Success(c, s.View())
}
