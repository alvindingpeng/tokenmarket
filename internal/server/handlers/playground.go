package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/conf"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/server/middleware"
	"github.com/alvindingpeng/switchyard/internal/server/resp"
	"github.com/alvindingpeng/switchyard/internal/server/router"
	"github.com/gin-gonic/gin"
)

const (
	playgroundCredentialTTL = 5 * time.Minute
	playgroundErrorLimit    = 1 << 20
)

func init() {
	router.NewGroupRouter("/api/v1/playground").
		Use(middleware.Auth(), middleware.RequireJSON()).
		AddRoute(
			router.NewRoute("/chat", http.MethodPost).
				Handle(playgroundChat),
		)
}

type playgroundChatRequest struct {
	APIKeyID    int             `json:"api_key_id"`
	Model       string          `json:"model"`
	Messages    json.RawMessage `json:"messages"`
	Temperature *float64        `json:"temperature,omitempty"`
	MaxTokens   *int            `json:"max_tokens,omitempty"`
	TopP        *float64        `json:"top_p,omitempty"`
}

// playgroundChat proxies authenticated web playground prompts through the local relay
// using the caller's chosen API Key so routing, billing, quota packs, and call logs apply identically.
func playgroundChat(c *gin.Context) {
	var req playgroundChatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	req.Model = strings.TrimSpace(req.Model)
	if req.APIKeyID <= 0 || req.Model == "" || len(bytes.TrimSpace(req.Messages)) == 0 {
		resp.Error(c, http.StatusBadRequest, "api_key_id, model, and messages are required")
		return
	}

	userID, _ := middleware.CurrentUser(c)
	apiKey, err := op.APIKeyGet(req.APIKeyID, c.Request.Context())
	if err != nil {
		resp.Error(c, http.StatusBadRequest, "api key not found")
		return
	}
	if apiKey.UserID != userID {
		resp.Error(c, http.StatusForbidden, "api key does not belong to current user")
		return
	}
	if !apiKey.Enabled {
		resp.Error(c, http.StatusBadRequest, "api key is disabled")
		return
	}

	replayToken, err := op.APIKeyIssueReplayToken(apiKey.ID, playgroundCredentialTTL)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, "failed to issue playground credential")
		return
	}

	forwardPayload := map[string]any{
		"model":    req.Model,
		"messages": req.Messages,
		"stream":   true,
		"stream_options": map[string]bool{
			"include_usage": true,
		},
	}
	if req.Temperature != nil {
		forwardPayload["temperature"] = *req.Temperature
	}
	if req.MaxTokens != nil && *req.MaxTokens > 0 {
		forwardPayload["max_tokens"] = *req.MaxTokens
	}
	if req.TopP != nil {
		forwardPayload["top_p"] = *req.TopP
	}
	encodedBody, err := json.Marshal(forwardPayload)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, "failed to encode request body")
		return
	}

	target := fmt.Sprintf("http://127.0.0.1:%d/v1/chat/completions", conf.AppConfig.Server.Port)
	upstreamReq, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, target, bytes.NewReader(encodedBody))
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, "failed to create playground request")
		return
	}
	upstreamReq.Header.Set("Authorization", "Bearer "+replayToken)
	upstreamReq.Header.Set("Content-Type", "application/json")
	upstreamReq.Header.Set("Accept", "text/event-stream")

	client := &http.Client{Timeout: 0}
	upstreamResp, err := client.Do(upstreamReq)
	if err != nil {
		resp.Error(c, http.StatusBadGateway, "playground relay failed: "+err.Error())
		return
	}
	defer upstreamResp.Body.Close()

	if upstreamResp.StatusCode >= http.StatusBadRequest {
		errBody, _ := io.ReadAll(io.LimitReader(upstreamResp.Body, playgroundErrorLimit))
		ct := upstreamResp.Header.Get("Content-Type")
		if ct == "" {
			ct = "application/json"
		}
		c.Data(upstreamResp.StatusCode, ct, errBody)
		return
	}

	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	flusher, _ := c.Writer.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}

	buf := make([]byte, 4096)
	for {
		n, readErr := upstreamResp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := c.Writer.Write(buf[:n]); writeErr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			return
		}
	}
}
