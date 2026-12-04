package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/server/resp"
	"github.com/gin-gonic/gin"
	"github.com/looplj/axonhub/llm/transformer"
)

func verifyChannelAnthropic(c *gin.Context, client *http.Client, channel model.Channel, key model.ChannelKey, name string) {
	if !key.Enabled || (channel.Dialect != "" && channel.Dialect != model.DialectGeneric) || strings.TrimSpace(channel.ParamOverride) != "" {
		resp.Error(c, http.StatusBadRequest, "verification requires an enabled key and a generic channel without parameter overrides")
		return
	}
	for _, header := range channel.CustomHeader {
		switch strings.ToLower(strings.TrimSpace(header.HeaderKey)) {
		case "authorization", "x-api-key":
			resp.Error(c, http.StatusBadRequest, "custom authentication headers prevent verifying the selected key")
			return
		}
	}
	listings, err := op.ChannelModelListingGet(channel.ID, scopeOf(c))
	if err != nil {
		resp.Error(c, http.StatusNotFound, "channel not found")
		return
	}
	for _, listing := range listings {
		if listing.Name != name || listing.Kind != model.MediaKindText {
			continue
		}
		if err := probeAnthropicText(c.Request.Context(), client, channel, key, name); err != nil {
			resp.Error(c, http.StatusBadGateway, err.Error())
			return
		}
		audit(c, "channel.verify-anthropic", fmt.Sprintf("channel#%d", channel.ID), fmt.Sprintf("key_id=%d model=%s", key.ID, name))
		resp.Success(c, []model.ChannelFetchModel{{Name: name, Protocols: model.ProtocolAnthropicMessage}})
		return
	}
	resp.Error(c, http.StatusBadRequest, "select a saved text model")
}

func probeAnthropicText(ctx context.Context, client *http.Client, channel model.Channel, key model.ChannelKey, name string) error {
	base, err := url.Parse(strings.TrimSpace(channel.BaseURL))
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") {
		return fmt.Errorf("invalid channel base URL")
	}
	endpoint := transformer.NormalizeBaseURL(channel.BaseURL, "v1") + "/messages"
	if channel.AnthropicMessagePath != "" {
		endpoint = transformer.NormalizeBaseURL(channel.BaseURL, "") + channel.AnthropicMessagePath
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	probeClient := *client
	probeClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	body, err := postToolProbe(ctx, &probeClient, endpoint, channel, model.ChannelKeyToken(key), map[string]any{
		"model": name, "max_tokens": 128, "stream": false,
		"messages": []map[string]string{{"role": "user", "content": "Reply OK."}},
	}, model.ProtocolAnthropicMessage)
	if err != nil {
		return fmt.Errorf("Anthropic Messages request failed for this key and model")
	}
	var reply struct {
		Type       string `json:"type"`
		StopReason string `json:"stop_reason"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(body, &reply) != nil || reply.Type != "message" {
		return fmt.Errorf("upstream did not return an Anthropic text message")
	}
	for _, block := range reply.Content {
		if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
			return nil
		}
	}
	if reply.StopReason == "max_tokens" {
		return fmt.Errorf("Anthropic Messages accepted the request but reached the probe token limit before returning text")
	}
	return fmt.Errorf("Anthropic Messages accepted the request but returned no text")
}
