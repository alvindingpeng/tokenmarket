package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/alvindingpeng/switchyard/internal/conf"
	"github.com/alvindingpeng/switchyard/internal/geo"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/rhttp"
	"github.com/gin-gonic/gin"
	"github.com/looplj/axonhub/llm"
	"github.com/looplj/axonhub/llm/httpclient"
	"github.com/looplj/axonhub/llm/transformer/openai"
	"github.com/tidwall/sjson"
)

type passthroughEndpointKind int

const (
	passthroughKindEmbedding passthroughEndpointKind = iota + 1
	passthroughKindAudioSpeech
	passthroughKindAudioTranscription
	passthroughKindRerank
)

// ForwardEmbedding handles POST /v1/embeddings with group routing, failover, rate limiting, and billing.
func ForwardEmbedding() gin.HandlerFunc {
	return handlePassthroughEndpoint(passthroughKindEmbedding)
}

// ForwardAudioSpeech handles POST /v1/audio/speech (TTS) with binary response streaming and character-based billing.
func ForwardAudioSpeech() gin.HandlerFunc {
	return handlePassthroughEndpoint(passthroughKindAudioSpeech)
}

// ForwardAudioTranscription handles POST /v1/audio/transcriptions (STT multipart) with usage/duration billing.
func ForwardAudioTranscription() gin.HandlerFunc {
	return handlePassthroughEndpoint(passthroughKindAudioTranscription)
}

// ForwardRerank handles POST /v1/rerank with group routing, failover, rate limiting, and billing.
func ForwardRerank() gin.HandlerFunc {
	return handlePassthroughEndpoint(passthroughKindRerank)
}

func (k passthroughEndpointKind) protocol() model.Protocol {
	if k == passthroughKindEmbedding || k == passthroughKindRerank {
		return model.ProtocolOpenAIEmbedding
	}
	return model.ProtocolOpenAIAudio
}

func (k passthroughEndpointKind) channelPath(ch model.Channel) string {
	switch k {
	case passthroughKindEmbedding:
		if strings.TrimSpace(ch.OpenAIEmbeddingPath) != "" {
			return ch.OpenAIEmbeddingPath
		}
		return "/v1/embeddings"
	case passthroughKindRerank:
		return "/v1/rerank"
	case passthroughKindAudioSpeech:
		if strings.TrimSpace(ch.OpenAIAudioSpeechPath) != "" {
			return ch.OpenAIAudioSpeechPath
		}
		return "/v1/audio/speech"
	default:
		if strings.TrimSpace(ch.OpenAIAudioTranscriptionPath) != "" {
			return ch.OpenAIAudioTranscriptionPath
		}
		return "/v1/audio/transcriptions"
	}
}

func joinUpstreamPath(baseURL, endpointPath string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	p := "/" + strings.TrimLeft(strings.TrimSpace(endpointPath), "/")
	return base + p
}

func handlePassthroughEndpoint(kind passthroughEndpointKind) gin.HandlerFunc {
	inbound := openai.NewInboundTransformer()
	wantProtocol := kind.protocol()

	return func(c *gin.Context) {
		raw, err := httpclient.ReadHTTPRequest(c.Request)
		if err != nil {
			rejectRequest(c, inbound, err)
			return
		}
		stripDecodedRequestHeaders(raw.Headers)

		var modelName string
		var speechInput string
		var bodyForLog string
		isMultipart := strings.HasPrefix(strings.ToLower(raw.Headers.Get("Content-Type")), "multipart/form-data")

		if kind == passthroughKindAudioTranscription {
			if !isMultipart {
				rejectRequest(c, inbound, errors.New("audio transcription requires multipart/form-data"))
				return
			}
			form, parseErr := parseMultipartForm(raw)
			if parseErr != nil {
				rejectRequest(c, inbound, parseErr)
				return
			}
			modelName = strings.TrimSpace(firstFormValue(form.Value, "model"))
			bodyForLog = multipartBodySummary(form)
			form.RemoveAll()
		} else {
			var payload struct {
				Model string `json:"model"`
				Input any    `json:"input"`
			}
			if err := json.Unmarshal(raw.Body, &payload); err != nil {
				rejectRequest(c, inbound, err)
				return
			}
			modelName = strings.TrimSpace(payload.Model)
			if s, ok := payload.Input.(string); ok {
				speechInput = s
			}
			if op.ShouldStoreBody() {
				bodyForLog = string(raw.Body)
			}
		}

		if modelName == "" {
			rejectRequest(c, inbound, errors.New("model is required"))
			return
		}

		if allowed, ok := c.Get("supported_models"); ok {
			if names, _ := allowed.([]string); len(names) > 0 && !slices.Contains(names, modelName) {
				rejectRequest(c, inbound, errors.New("model not supported by this api key"))
				return
			}
		}

		keyUserID := uint(c.GetInt("api_key_user_id"))
		if policy, ok := op.UserTierLimitsForUser(keyUserID); ok && len(policy.AllowedModels) > 0 && !slices.Contains(policy.AllowedModels, modelName) {
			rejectRequest(c, inbound, errors.New("model not supported by this user tier"))
			return
		}
		group, err := op.GroupGetByName(modelName, keyUserID)
		if err != nil {
			rejectRequest(c, inbound, errors.New("model not found"))
			return
		}

		estIn := int64(1)
		if kind == passthroughKindAudioSpeech {
			if n := int64(utf8.RuneCountInString(speechInput)); n > 0 {
				estIn = n
			}
		} else if !isMultipart {
			estIn, _ = estimateTokens(raw.Body)
		}
		userScopes := userRateScopes(keyUserID, c.GetInt("api_key_id"), modelName)
		userDecision := limiter.Reserve(userScopes, estIn, 1)
		if !userDecision.Allowed {
			op.RateUsageAdd(model.RateScopeSystem, 0, 0, 0, 0, 1)
			op.RateUsageAdd(model.RateScopeUser, int(keyUserID), 0, 0, 0, 1)
			op.RateUsageAdd(model.RateScopeAPIKey, c.GetInt("api_key_id"), 0, 0, 0, 1)
			op.NotifyRateLimitHitAsync(keyUserID, modelName, userDecision.BlockedScope.Kind, uint64(userDecision.BlockedScope.ID))
			rejectRateLimited(c, inbound, userDecision)
			return
		}

		clientIP := c.ClientIP()
		clientCountry := geo.HeaderCountry(c.GetHeader, len(conf.AppConfig.Server.TrustedProxies) > 0)
		request := newRequestState(c.Request.Context(), modelName, "", group.ID, wantProtocol, bodyForLog, c.GetInt("api_key_id"), keyUserID, clientIP, clientCountry, group.RelayConfig.RequestTimeoutSeconds)
		request.orgID = uint(c.GetInt("api_key_org_id"))
		request.discountRatio = c.GetFloat64("batch_discount_ratio")
		request.setRateScopes(userScopes, userDecision.Reservation)
		ctx := request.requestCtx

		if err := reserveBalance(request, group); err != nil {
			userDecision.Reservation.Settle(0, 0, true)
			request.markFailed(err, "", nil)
			rejectRequest(c, inbound, err)
			return
		}

		candidates := selectPassthroughCandidates(group.Items, wantProtocol)
		if len(candidates) == 0 {
			err := errors.New("no available upstream channel for this protocol")
			request.markFailed(err, "", nil)
			response := inbound.TransformError(context.WithoutCancel(ctx), relayResponseError(err, http.StatusServiceUnavailable))
			c.Data(response.StatusCode, "application/json", response.Body)
			return
		}

		var lastErr error
		lastStatus := http.StatusBadGateway
		for _, item := range candidates {
			grant, gErr := op.ChannelGrantForRouting(item.ChannelGrantID)
			if gErr != nil || grant.ChannelModel == nil {
				continue
			}
			channel, cErr := op.ChannelGet(grant.ChannelModel.ChannelID)
			if cErr != nil || !channel.Enabled {
				continue
			}

			skippedKeys := make(map[int]bool)
			for {
				channelKey, _ := rotatingKey(channel, item, wantProtocol, skippedKeys, false)
				if channelKey == nil {
					break
				}
				skippedKeys[channelKey.ID] = true

				upstreamScopes := upstreamRateScopes(channel.ID, channelKey.ID, grant.ChannelModel.ID, grant.ChannelModel.Name)
				decision := limiter.Reserve(upstreamScopes, estIn, 1)
				if !decision.Allowed {
					recordScopeUsage(upstreamScopes, 0, 0, 0, 1)
					if decision.BlockedScope.Kind == model.RateScopeChannelKey {
						continue
					}
					break
				}
				upstreamRes := decision.Reservation

				reqClone := &httpclient.Request{
					Method:  http.MethodPost,
					URL:     joinUpstreamPath(channel.BaseURL, kind.channelPath(channel)),
					Headers: raw.Headers.Clone(),
					Body:    slices.Clone(raw.Body),
				}
				if isMultipart {
					if mErr := rewriteMultipartModel(reqClone, grant.ChannelModel.Name); mErr != nil {
						upstreamRes.Settle(0, 0, true)
						lastErr = mErr
						break
					}
				} else {
					updated, sErr := sjson.SetBytes(reqClone.Body, "model", grant.ChannelModel.Name)
					if sErr != nil {
						upstreamRes.Settle(0, 0, true)
						lastErr = sErr
						break
					}
					reqClone.Body = updated
				}
				reqClone.Headers.Set("Authorization", "Bearer "+channelKeyTokenOf(*channelKey))
				if err := applyChannelConfig(channel, reqClone); err != nil {
					upstreamRes.Settle(0, 0, true)
					lastErr = err
					break
				}

				egress, _, egressErr := pickEgress(channel, request.ClientCountry)
				if egressErr != nil {
					upstreamRes.Settle(0, 0, true)
					lastErr = egressErr
					break
				}
				httpClient, clErr := resolveUpstreamClient(channel, egress)
				if clErr != nil {
					upstreamRes.Settle(0, 0, true)
					lastErr = clErr
					break
				}

				roundCtx, cancelRoundCause := context.WithCancelCause(ctx)
				roundTiming := &rhttp.ConnTiming{}
				roundCtx = rhttp.WithTiming(roundCtx, roundTiming)
				if channel.Dialect == model.DialectPlugin {
					roundCtx = withPluginRoundContext(roundCtx, *channelKey, grant.ChannelModel.Name, wantProtocol)
				}
				cancelRound := func() { cancelRoundCause(context.Canceled) }
				request.startRound(cancelRound, channel.Name+" · "+channelKey.Name, grant.ChannelModel.Name, wantProtocol,
					channel.ID, channel.UserID, channel.ShareCode, grant.ChannelModel.SupplyPrice, grant.ChannelModel.PriceCurrency, item.ID)
				request.setTargetKeyID(channelKey.ID)

				roundStarted := time.Now()
				stdReq, bErr := httpclient.BuildHttpRequest(roundCtx, reqClone)
				if bErr != nil {
					cancelRound()
					upstreamRes.Settle(0, 0, true)
					request.finishRound(bErr.Error(), "error")
					lastErr = bErr
					break
				}
				resp, doErr := httpClient.Do(stdReq)
				roundWait := time.Since(roundStarted)
				timing := roundTiming.Snapshot()
				timing.EgressID = egress.ID
				request.setRoundTiming(timing)

				if doErr != nil {
					cancelRound()
					upstreamRes.Settle(0, 0, true)
					request.finishRound(doErr.Error(), attemptStatusOf(doErr))
					lastErr = doErr
					_ = op.ChannelKeyStatsUpdate(channelKey.ID, model.StatsMetrics{RequestFailed: 1})
					continue
				}
				respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 128<<20))
				_ = resp.Body.Close()
				cancelRound()
				if readErr != nil {
					upstreamRes.Settle(0, 0, true)
					request.finishRound(readErr.Error(), "error")
					lastErr = readErr
					_ = op.ChannelKeyStatsUpdate(channelKey.ID, model.StatsMetrics{RequestFailed: 1})
					continue
				}

				if resp.StatusCode >= http.StatusBadRequest {
					upstreamRes.Settle(0, 0, true)
					failure := &httpclient.Error{
						Method:     stdReq.Method,
						URL:        stdReq.URL.String(),
						StatusCode: resp.StatusCode,
						Status:     resp.Status,
						Body:       bytes.Clone(respBody),
						Headers:    resp.Header,
					}
					request.finishRound(failure.Error(), attemptStatusOf(failure))
					lastErr = failure
					lastStatus = resp.StatusCode
					class, _ := classifyUpstreamErrorForChannel(failure, channel.Dialect)
					if class == ErrorClassClient || class == ErrorClassContext || class == ErrorClassPolicy ||
						(resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 429 && resp.StatusCode != 401 && resp.StatusCode != 402 && resp.StatusCode != 403) {
						// Client 4xx error — pass back directly without spinning retries
						request.markFailed(failure, string(respBody), nil)
						contentType := resp.Header.Get("Content-Type")
						if contentType == "" {
							contentType = "application/json"
						}
						c.Data(resp.StatusCode, contentType, respBody)
						return
					}
					switch class {
					case ErrorClassRate:
						if hint := parseUpstreamRateHeaders(resp.Header, time.Now()); hint.RetryAfter > 0 {
							limiter.MarkBlockedFor(upstreamScopes[1:2], hint.RetryAfter)
						} else {
							limiter.MarkBlocked(upstreamScopes[1:2], estIn, 1)
						}
					case ErrorClassAuth, ErrorClassQuota:
						if class == ErrorClassQuota {
							hint := parseUpstreamRateHeaders(resp.Header, time.Now())
							op.RecordChannelKeyErrorUntil(channelKey.ID, string(class), hint.ResetAt)
						} else if isModelScopedAuthError(failure) && !op.ShouldEscalateKeyModelAuthError(channel.ID, channelKey.ID, grant.ChannelModel.ID) {
							op.RecordChannelModelError(grant.ChannelModel.ID, string(class))
						} else {
							op.RecordChannelKeyError(channelKey.ID, string(class))
						}
						_ = op.ChannelKeyStatsUpdate(channelKey.ID, model.StatsMetrics{RequestFailed: 1})
						if class == ErrorClassQuota && !channel.Dialect.Subscribable() && len(op.AvailableChannelKeys(channel.ID)) == 0 {
							_ = op.RecordChannelQuotaError(channel.ID)
						}
					default:
						op.RecordChannelModelError(grant.ChannelModel.ID, string(class))
						_ = op.ChannelKeyStatsUpdate(channelKey.ID, model.StatsMetrics{RequestFailed: 1})
					}
					continue
				}

				usage := extractPassthroughUsage(kind, speechInput, reqClone.Body, respBody)
				if usage != nil {
					upstreamRes.Settle(usage.PromptTokens, usage.CompletionTokens, false)
				} else {
					upstreamRes.Settle(0, 0, true)
				}
				metrics := usageMetrics(grant.ChannelModel.SupplyPrice, usage)
				metrics.WaitTime = roundWait.Milliseconds()
				metrics.RequestSuccess = 1
				_ = op.ChannelStatsUpdate(channel.ID, metrics)
				_ = op.ChannelModelStatsUpdate(grant.ChannelModel.ID, metrics)
				_ = op.ChannelKeyStatsUpdate(channelKey.ID, metrics)
				op.ChannelDailyStatsUpdate(channel.ID, metrics)
				op.ChannelModelDailyStatsUpdate(grant.ChannelModel.ID, metrics)
				if hint := parseUpstreamRateHeaders(resp.Header, time.Now()); hint.Exhausted {
					cool := hint.RetryAfter
					if cool <= 0 {
						cool = 30 * time.Second
					}
					limiter.MarkBlockedFor(upstreamScopes[1:2], cool)
				}

				contentType := resp.Header.Get("Content-Type")
				if contentType == "" {
					if kind == passthroughKindAudioSpeech {
						contentType = "audio/mpeg"
					} else {
						contentType = "application/json"
					}
				}
				logResp := string(respBody)
				if kind == passthroughKindAudioSpeech && !strings.Contains(strings.ToLower(contentType), "json") {
					logResp = fmt.Sprintf("[binary %s, %d bytes]", contentType, len(respBody))
				}
				request.finishRound("", "success")
				request.markSucceeded(logResp, usage)
				c.Header("X-Request-Id", fmt.Sprintf("%d", request.ID))
				c.Header("X-Switchyard-Channel", channel.Name)
				c.Header("X-Switchyard-Model", grant.ChannelModel.Name)
				c.Data(resp.StatusCode, contentType, respBody)
				return
			}
		}

		if lastErr == nil {
			lastErr = errors.New("no available upstream channel")
			lastStatus = http.StatusServiceUnavailable
		}
		request.markFailed(lastErr, "", nil)
		response := inbound.TransformError(context.WithoutCancel(ctx), relayResponseError(lastErr, lastStatus))
		c.Data(response.StatusCode, "application/json", response.Body)
	}
}

func selectPassthroughCandidates(items []model.GroupItem, want model.Protocol) []model.GroupItem {
	exact := make([]model.GroupItem, 0, len(items))
	fallback := make([]model.GroupItem, 0, len(items))
	for _, item := range items {
		grant, err := op.ChannelGrantForRouting(item.ChannelGrantID)
		if err != nil || grant.ChannelModel == nil {
			continue
		}
		ch, err := op.ChannelGet(grant.ChannelModel.ChannelID)
		if err != nil || !ch.Enabled {
			continue
		}
		keys, _ := op.AvailableRotationKeysForRequest(ch, grant.ChannelModel.ID, want)
		if len(keys) == 0 {
			continue
		}
		if item.Protocols&want != 0 {
			exact = append(exact, item)
			continue
		}
		// Allow OpenAI-compatible generic channels configured before Embedding/Audio bits were added.
		if item.Protocols&model.ProtocolOpenAIChatCompletion != 0 && (ch.Dialect == "" || ch.Dialect == model.DialectGeneric) {
			fallback = append(fallback, item)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return fallback
}

func extractPassthroughUsage(kind passthroughEndpointKind, speechInput string, reqBody, respBody []byte) *llm.Usage {
	if kind == passthroughKindAudioSpeech {
		chars := int64(utf8.RuneCountInString(speechInput))
		if chars < 1 {
			chars = 1
		}
		return &llm.Usage{PromptTokens: chars, TotalTokens: chars}
	}

	var parsed struct {
		Duration float64 `json:"duration"`
		Usage    *struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			InputTokens      int64 `json:"input_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
			OutputTokens     int64 `json:"output_tokens"`
			TotalTokens      int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(respBody, &parsed); err == nil {
		if parsed.Usage != nil {
			in := parsed.Usage.PromptTokens
			if in == 0 {
				in = parsed.Usage.InputTokens
			}
			out := parsed.Usage.CompletionTokens
			if out == 0 {
				out = parsed.Usage.OutputTokens
			}
			total := parsed.Usage.TotalTokens
			if in == 0 && total > 0 {
				in = max(0, total-out)
			}
			if total == 0 {
				total = in + out
			}
			if total > 0 {
				return &llm.Usage{PromptTokens: in, CompletionTokens: out, TotalTokens: total}
			}
		}
		if kind == passthroughKindAudioTranscription && parsed.Duration > 0 {
			equiv := int64(math.Ceil(parsed.Duration)) * 10
			if equiv < 1 {
				equiv = 1
			}
			return &llm.Usage{PromptTokens: equiv, TotalTokens: equiv}
		}
	}

	fallback := int64(len(reqBody) / 4)
	if kind == passthroughKindAudioTranscription {
		fallback = int64(len(respBody) / 4)
	}
	if fallback < 1 {
		fallback = 1
	}
	return &llm.Usage{PromptTokens: fallback, TotalTokens: fallback}
}
