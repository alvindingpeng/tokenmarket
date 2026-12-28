package relay

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/gin-gonic/gin"
)

// ForwardModeration handles OpenAI-compatible POST /v1/moderations using the local AC engine
// and optional external moderation provider.
func ForwardModeration() gin.HandlerFunc {
	return func(c *gin.Context) {
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, 4<<20))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "failed to read request body", "type": "invalid_request_error"}})
			return
		}
		var req struct {
			Input json.RawMessage `json:"input"`
			Model string          `json:"model"`
		}
		if err := json.Unmarshal(body, &req); err != nil || len(req.Input) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "invalid moderation request", "type": "invalid_request_error"}})
			return
		}

		var texts []string
		var single string
		if err := json.Unmarshal(req.Input, &single); err == nil {
			texts = []string{single}
		} else {
			if err := json.Unmarshal(req.Input, &texts); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "input must be a string or array of strings", "type": "invalid_request_error"}})
				return
			}
		}

		results, err := op.GuardModerateTexts(c.Request.Context(), texts)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": err.Error(), "type": "server_error"}})
			return
		}
		modelName := strings.TrimSpace(req.Model)
		if modelName == "" {
			modelName = "switchyard-moderation-v1"
		}
		c.JSON(http.StatusOK, gin.H{
			"id":      fmt.Sprintf("modr-%d", time.Now().UnixNano()),
			"model":   modelName,
			"results": results,
		})
	}
}
