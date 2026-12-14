package relay

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/netguard"
	"github.com/alvindingpeng/switchyard/internal/op"
)

const pluginPlaceholderOrigin = "https://plugin.switchyard.internal"

type pluginRoundContextKey struct{}

type pluginRoundContext struct {
	channelKey model.ChannelKey
	modelName  string
	protocol   model.Protocol
}

func withPluginRoundContext(ctx context.Context, channelKey model.ChannelKey, modelName string, protocol model.Protocol) context.Context {
	return context.WithValue(ctx, pluginRoundContextKey{}, pluginRoundContext{
		channelKey: channelKey,
		modelName:  modelName,
		protocol:   protocol,
	})
}

func pluginRoundContextFrom(ctx context.Context) (pluginRoundContext, bool) {
	v, ok := ctx.Value(pluginRoundContextKey{}).(pluginRoundContext)
	return v, ok
}

func npmForProtocol(p model.Protocol) string {
	switch p {
	case model.ProtocolAnthropicMessage:
		return "@ai-sdk/anthropic"
	case model.ProtocolOpenAIResponse:
		return "@ai-sdk/openai"
	default:
		return "@ai-sdk/openai-compatible"
	}
}

func wrapPluginHTTPClient(base *http.Client, ch model.Channel, egress model.ChannelEgress) *http.Client {
	if base == nil {
		base = &http.Client{}
	}
	baseRT := base.Transport
	if baseRT == nil {
		baseRT = http.DefaultTransport
	}
	cloned := *base
	cloned.Transport = &pluginRoundTripper{
		base:    baseRT,
		channel: ch,
		egress:  egress,
	}
	return &cloned
}

type pluginRoundTripper struct {
	base    http.RoundTripper
	channel model.Channel
	egress  model.ChannelEgress
}

func rewritePluginURL(rawURL *url.URL, channelBaseURL, pluginBaseURL string) (*url.URL, error) {
	if rawURL == nil {
		return nil, fmt.Errorf("missing request URL")
	}
	// Explicit admin base_url override takes precedence when configured.
	if strings.TrimSpace(channelBaseURL) != "" && rawURL.Host != "plugin.switchyard.internal" {
		return rawURL, nil
	}
	if strings.TrimSpace(pluginBaseURL) == "" {
		if rawURL.Host == "plugin.switchyard.internal" {
			return nil, fmt.Errorf("plugin provider did not supply upstream baseURL")
		}
		return rawURL, nil
	}
	parsedBase, err := url.Parse(strings.TrimSpace(pluginBaseURL))
	if err != nil || parsedBase.Scheme == "" || parsedBase.Host == "" {
		return nil, fmt.Errorf("invalid plugin baseURL %q", pluginBaseURL)
	}
	out := *rawURL
	out.Scheme = parsedBase.Scheme
	out.Host = parsedBase.Host

	basePath := strings.TrimRight(parsedBase.Path, "/")
	reqPath := rawURL.Path
	if basePath != "" {
		if strings.HasSuffix(basePath, "/v1") && strings.HasPrefix(reqPath, "/v1/") {
			reqPath = strings.TrimPrefix(reqPath, "/v1")
		}
		if !strings.HasPrefix(reqPath, basePath+"/") && reqPath != basePath {
			reqPath = basePath + reqPath
		}
	}
	out.Path = reqPath
	out.RawPath = ""
	return &out, nil
}

func (t *pluginRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rc, ok := pluginRoundContextFrom(req.Context())
	if !ok {
		return nil, fmt.Errorf("plugin round context missing")
	}

	flatHeaders := make(map[string]string, len(req.Header))
	for k, vals := range req.Header {
		if len(vals) > 0 {
			flatHeaders[k] = vals[0]
		}
	}
	prep, err := op.PreparePluginRelayRequest(
		req.Context(), t.channel, t.egress, rc.channelKey, rc.modelName, npmForProtocol(rc.protocol), flatHeaders,
	)
	if err != nil {
		return nil, err
	}

	targetURL, err := rewritePluginURL(req.URL, t.channel.BaseURL, prep.BaseURL)
	if err != nil {
		return nil, err
	}
	if err := netguard.CheckURL(req.Context(), targetURL.String(), op.AllowPrivateUpstream()); err != nil {
		return nil, fmt.Errorf("blocked plugin upstream URL: %w", err)
	}

	cloned := req.Clone(req.Context())
	cloned.URL = targetURL
	cloned.Host = targetURL.Host

	// Avoid leaking JSON plugin credential blobs synthesized by generic outbound builders.
	if strings.HasPrefix(strings.TrimSpace(cloned.Header.Get("Authorization")), "Bearer {") {
		cloned.Header.Del("Authorization")
	}
	if strings.HasPrefix(strings.TrimSpace(cloned.Header.Get("x-api-key")), "{") {
		cloned.Header.Del("x-api-key")
	}
	if prep.APIKey != "" {
		if rc.protocol == model.ProtocolAnthropicMessage {
			cloned.Header.Set("x-api-key", prep.APIKey)
		} else {
			cloned.Header.Set("Authorization", "Bearer "+prep.APIKey)
		}
	}
	for k, v := range prep.Headers {
		if strings.TrimSpace(k) != "" {
			cloned.Header.Set(k, v)
		}
	}

	if !prep.CustomFetch {
		return t.base.RoundTrip(cloned)
	}

	var bodyBytes []byte
	if cloned.Body != nil {
		bodyBytes, err = io.ReadAll(io.LimitReader(cloned.Body, 32<<20))
		_ = cloned.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("read request body for plugin fetch: %w", err)
		}
	}
	fetchHeaders := make(map[string]string, len(cloned.Header))
	for k, vals := range cloned.Header {
		if len(vals) > 0 {
			fetchHeaders[k] = vals[0]
		}
	}
	return op.ExecutePluginRelayFetch(
		req.Context(),
		t.channel,
		t.egress,
		rc.channelKey,
		rc.modelName,
		npmForProtocol(rc.protocol),
		cloned.Method,
		targetURL.String(),
		fetchHeaders,
		bodyBytes,
	)
}
