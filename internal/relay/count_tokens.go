package relay

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
)

func anthropicErrorJSON(c *gin.Context, status int, errType, message string) {
	c.JSON(status, gin.H{
		"type": "error",
		"error": gin.H{
			"type":    errType,
			"message": message,
		},
	})
}

// CountMessagesTokens handles POST /v1/messages/count_tokens using the local Unicode/CJK-aware
// tokenizer fallback so Claude Code and Anthropic SDK clients can estimate context usage at zero cost.
func CountMessagesTokens() gin.HandlerFunc {
	return func(c *gin.Context) {
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, 16<<20))
		if err != nil {
			anthropicErrorJSON(c, http.StatusBadRequest, "invalid_request_error", "failed to read request body")
			return
		}
		var req struct {
			Model    string          `json:"model"`
			Messages json.RawMessage `json:"messages"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			anthropicErrorJSON(c, http.StatusBadRequest, "invalid_request_error", "invalid JSON request body")
			return
		}
		req.Model = strings.TrimSpace(req.Model)
		if req.Model == "" || len(req.Messages) == 0 {
			anthropicErrorJSON(c, http.StatusBadRequest, "invalid_request_error", "model and messages are required")
			return
		}

		origModel := req.Model
		if rawMap, ok := c.Get("model_mapping"); ok {
			if mapping, _ := rawMap.(map[string]string); len(mapping) > 0 {
				if mapped := strings.TrimSpace(mapping[req.Model]); mapped != "" {
					req.Model = mapped
				}
			}
		}
		if allowedModels, ok := c.Get("supported_models"); ok {
			if allowedList, _ := allowedModels.([]string); len(allowedList) > 0 {
				if !slices.Contains(allowedList, req.Model) && !slices.Contains(allowedList, origModel) {
					anthropicErrorJSON(c, http.StatusForbidden, "permission_error", "model not supported by this api key")
					return
				}
			}
		}

		tokens := EstimateRequestInputTokens(body)
		if tokens < 1 {
			tokens = 1
		}
		c.JSON(http.StatusOK, gin.H{"input_tokens": tokens})
	}
}
