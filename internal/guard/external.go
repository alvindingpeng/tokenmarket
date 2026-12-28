package guard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ExternalConfig configures an OpenAI-compatible /v1/moderations endpoint.
type ExternalConfig struct {
	Provider string
	BaseURL  string
	APIKey   string
	Model    string
}

// ExternalResult mirrors a single OpenAI moderation result item.
type ExternalResult struct {
	Flagged        bool               `json:"flagged"`
	Categories     map[string]bool    `json:"categories"`
	CategoryScores map[string]float64 `json:"category_scores"`
}

// ExternalResponse is returned by CheckExternal.
type ExternalResponse struct {
	Results []ExternalResult `json:"results"`
}

var externalHTTPClient = &http.Client{Timeout: 3 * time.Second}

// CheckExternal calls an OpenAI-compatible moderation API. Callers should treat errors as fail-open.
func CheckExternal(ctx context.Context, cfg ExternalConfig, texts []string) (ExternalResponse, error) {
	if strings.TrimSpace(cfg.Provider) != "openai" || strings.TrimSpace(cfg.APIKey) == "" || len(texts) == 0 {
		return ExternalResponse{}, nil
	}
	endpoint := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if endpoint == "" {
		endpoint = "https://api.openai.com"
	}
	if !strings.HasSuffix(endpoint, "/moderations") {
		if strings.HasSuffix(endpoint, "/v1") {
			endpoint += "/moderations"
		} else {
			endpoint += "/v1/moderations"
		}
	}
	modelName := strings.TrimSpace(cfg.Model)
	if modelName == "" {
		modelName = "omni-moderation-latest"
	}

	payload, err := json.Marshal(map[string]any{
		"model": modelName,
		"input": texts,
	})
	if err != nil {
		return ExternalResponse{}, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return ExternalResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.APIKey))

	resp, err := externalHTTPClient.Do(req)
	if err != nil {
		return ExternalResponse{}, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ExternalResponse{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ExternalResponse{}, fmt.Errorf("external moderation HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out ExternalResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return ExternalResponse{}, fmt.Errorf("decode moderation response: %w", err)
	}
	return out, nil
}
