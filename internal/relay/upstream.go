package relay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/relay/xfyun"
	"github.com/alvindingpeng/switchyard/internal/rhttp"
	"github.com/looplj/axonhub/llm"
	"github.com/looplj/axonhub/llm/httpclient"
	"github.com/looplj/axonhub/llm/pipeline"
	"github.com/looplj/axonhub/llm/streams"
	"github.com/looplj/axonhub/llm/transformer"
	"github.com/looplj/axonhub/llm/transformer/anthropic"
	"github.com/looplj/axonhub/llm/transformer/openai"
	"github.com/looplj/axonhub/llm/transformer/openai/responses"
)

// upstreamResponse 是已验证但尚未写给客户端的上游成功响应; events 为 nil 表示非流式响应。
// 透传响应保留上游响应头; 跨协议响应由客户端协议决定响应头。失败一律以 error 返回。
type upstreamResponse struct {
	body            []byte                                  // 非流式响应的完整正文。
	header          http.Header                             // 同协议透传时需要原样返回的上游响应头。
	upstreamHeaders http.Header                             // 上游原始响应头(仅用于被动限流/配额探测, 不一定返回客户端)。
	events          streams.Stream[*httpclient.StreamEvent] // 流式响应中首个事件之后的剩余事件。
	first           *httpclient.StreamEvent                 // 已预读并验证的首个事件。
	last            bool                                    // 首个事件已经终止整个响应流。
	usage           *llm.Usage                              // 上游本次可确认的用量。
}

// resolveUpstreamClient 按渠道代理配置取得本轮上游请求使用的客户端。
// 三种配置各自对应一个共享连接池: 直连、应用级代理、渠道专用代理。
// 连接池按代理地址缓存(见 rhttp.Shared), 因此这里不再有"用完归还空闲连接"的返回值:
// 归还连接池等于每个请求都要重新建连握手。
//
// egress 非空时由出口池决定本轮走哪条线路, 渠道自身的代理配置不再参与 ——
// 出口是"更具体的配置", 两者同时生效会让人分不清流量到底从哪出去。
func resolveUpstreamClient(channel model.Channel, egress model.ChannelEgress) (*http.Client, error) {
	var (
		client *http.Client
		err    error
	)
	if egress.ID != 0 {
		switch egress.Kind {
		case model.EgressKindDirect:
			client, err = rhttp.Direct()
		default:
			client, err = rhttp.Shared(egress.URL)
		}
	} else {
		switch {
		case !channel.Proxy:
			client, err = rhttp.Direct()
		case channel.ChannelProxy == "":
			client, err = rhttp.Proxy()
		default:
			client, err = rhttp.Shared(channel.ChannelProxy)
		}
	}
	if err != nil {
		return nil, err
	}
	if channel.Dialect == model.DialectPlugin {
		return wrapPluginHTTPClient(client, channel, egress), nil
	}
	return client, nil
}

// sendPassthrough 以同协议透传方式请求上游, 取得的响应无需转换即可回给客户端。
func sendPassthrough(ctx context.Context, format llm.APIFormat, raw *httpclient.Request, channel model.Channel, egress model.ChannelEgress, outbound transformer.Outbound, streaming bool, modelName string) (*upstreamResponse, error) {
	request, err := buildPassthroughRequest(format, raw, channel, outbound, modelName)
	if err != nil {
		return nil, err
	}
	httpClient, err := resolveUpstreamClient(channel, egress)
	if err != nil {
		return nil, err
	}
	if streaming {
		return sendPassthroughStream(ctx, format, request, httpClient)
	}

	response, err := httpclient.NewHttpClientWithClient(httpClient).Do(ctx, request)
	if err != nil {
		var failure *httpclient.Error
		if errors.As(err, &failure) && len(failure.Body) > 0 {
			return nil, fmt.Errorf("%w: %s", err, failure.Body)
		}
		return nil, err
	}
	// 同协议下响应可原样回给客户端, 仍需解析一次以取得用量并识别以 200 下发的失败终态。
	parsed, err := outbound.TransformResponse(ctx, response)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, response.Body)
	}
	if err := validateResponse(format, parsed); err != nil {
		return nil, fmt.Errorf("%w: %s", err, response.Body)
	}
	return &upstreamResponse{
		body:            slices.Clone(response.Body),
		header:          response.Headers.Clone(),
		upstreamHeaders: response.Headers.Clone(),
		usage:           parsed.Usage,
	}, nil
}

// sendPassthroughStream 发起同协议流式请求并预读首个有效事件, 首个事件通过验证才算本轮取得可提交响应。
func sendPassthroughStream(ctx context.Context, format llm.APIFormat, request *httpclient.Request, client *http.Client) (*upstreamResponse, error) {
	rawRequest, err := httpclient.BuildHttpRequest(ctx, request)
	if err != nil {
		return nil, err
	}
	// 客户端的 Accept 属于库自管头不会透传, 需显式声明才能让上游按 SSE 返回。
	rawRequest.Header.Set("Accept", "text/event-stream")

	response, err := client.Do(rawRequest)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= http.StatusBadRequest {
		body, readErr := io.ReadAll(io.LimitReader(response.Body, httpclient.MaxErrorBodySize))
		closeErr := response.Body.Close()
		failure := &httpclient.Error{
			Method:     rawRequest.Method,
			URL:        rawRequest.URL.String(),
			StatusCode: response.StatusCode,
			Status:     response.Status,
			Body:       body,
			Headers:    response.Header,
		}
		// 已知的 HTTP 失败不能被正文读取/关闭错误覆盖; 保留部分正文与底层错误供诊断。
		if readErr != nil || closeErr != nil {
			return nil, errors.Join(failure, readErr, closeErr)
		}
		return nil, failure
	}

	events := httpclient.NewDefaultSSEDecoder(ctx, response.Body)
	for events.Next() {
		event := events.Current()
		if event == nil || len(event.Data) == 0 {
			continue
		}
		last, err := inspectStreamEvent(format, event)
		if err != nil {
			events.Close()
			return nil, fmt.Errorf("%w: %s", err, event.Data)
		}
		return &upstreamResponse{
			header:          response.Header.Clone(),
			upstreamHeaders: response.Header.Clone(),
			events:          events,
			first:           event,
			last:            last,
		}, nil
	}

	err = events.Err()
	events.Close()
	if err == nil {
		err = errors.New("upstream stream ended before first event")
	}
	return nil, err
}

// conversionMiddleware 保存跨协议 pipeline 单次调用需要应用和取得的状态。
type conversionMiddleware struct {
	pipeline.DummyMiddleware               // 提供本次无需处理的其余 pipeline 中间件方法。
	channel                  model.Channel // 本轮上游请求使用的渠道配置。
	format                   llm.APIFormat // 上游渠道协议, 用于校验统一响应终态。
	rawBody                  []byte        // 上游非流式响应或错误的原始正文。
	rawHeaders               http.Header   // 上游原始响应头, 供被动限流头提取。
	usage                    *llm.Usage    // 非流式统一响应中确认的用量。
}

// OnOutboundRawRequest 在转换后的上游请求上应用渠道参数和自定义 Header。
func (m *conversionMiddleware) OnOutboundRawRequest(_ context.Context, request *httpclient.Request) (*httpclient.Request, error) {
	return request, applyChannelConfig(m.channel, request)
}

// OnOutboundRawError 保留上游错误状态码携带的原始正文。
func (m *conversionMiddleware) OnOutboundRawError(_ context.Context, err error) {
	var failure *httpclient.Error
	if errors.As(err, &failure) {
		m.rawBody = slices.Clone(failure.Body)
	}
}

// OnOutboundRawResponse 保留上游成功响应的原始正文, 供后续转换或终态校验失败时诊断。
func (m *conversionMiddleware) OnOutboundRawResponse(_ context.Context, response *httpclient.Response) (*httpclient.Response, error) {
	m.rawBody = slices.Clone(response.Body)
	if response.Headers != nil {
		m.rawHeaders = response.Headers.Clone()
	}
	return response, nil
}

// OnOutboundLlmResponse 取得非流式用量并在回转客户端协议前校验上游终态。
func (m *conversionMiddleware) OnOutboundLlmResponse(_ context.Context, response *llm.Response) (*llm.Response, error) {
	if err := validateResponse(m.format, response); err != nil {
		return nil, err
	}
	m.usage = response.Usage
	return response, nil
}

// sendConverted 经 axonhub pipeline 把客户端请求转换成渠道协议后请求上游, 响应再转换回客户端协议。
func sendConverted(ctx context.Context, format llm.APIFormat, raw *httpclient.Request, channel model.Channel, egress model.ChannelEgress, outbound transformer.Outbound, streaming bool) (*upstreamResponse, error) {
	var inbound transformer.Inbound
	switch format {
	case llm.APIFormatOpenAIResponse:
		inbound = responses.NewInboundTransformer()
	case llm.APIFormatAnthropicMessage:
		inbound = anthropic.NewInboundTransformer()
	case llm.APIFormatOpenAIImageGeneration, llm.APIFormatOpenAIImageVariation:
		inbound = openai.NewImageGenerationInboundTransformer()
	case llm.APIFormatOpenAIImageEdit:
		inbound = openai.NewImageEditInboundTransformer()
	default:
		inbound = openai.NewInboundTransformer()
	}

	httpClient, err := resolveUpstreamClient(channel, egress)
	if err != nil {
		return nil, err
	}
	middleware := &conversionMiddleware{channel: channel, format: outbound.APIFormat()}
	// 星火 WebSocket 上游不走 HTTP 执行器: 出站转换器产出签名 URL 与协议帧后,
	// 由 xfyun 执行器拨 WebSocket 收发帧; 其余协议仍走 HTTP 执行器。
	// WebSocket 复用同一个上游客户端的代理与拨号配置, 与 HTTP 同一条出口线路。
	executor := pipeline.Executor(httpclient.NewHttpClientWithClient(httpClient))
	if _, ok := outbound.(*xfyun.Outbound); ok {
		executor = xfyun.NewExecutor(httpClient)
	}
	processor := pipeline.NewFactory(executor).Pipeline(
		inbound,
		outbound,
		pipeline.WithMiddlewares(middleware),
	)
	result, err := processor.Process(ctx, raw)
	if err != nil {
		if len(middleware.rawBody) > 0 {
			return nil, fmt.Errorf("%w: %s", err, middleware.rawBody)
		}
		return nil, err
	}
	if !streaming {
		return &upstreamResponse{body: slices.Clone(result.Response.Body), upstreamHeaders: middleware.rawHeaders, usage: middleware.usage}, nil
	}

	events := result.EventStream
	for events.Next() {
		event := events.Current()
		if event == nil || len(event.Data) == 0 {
			continue
		}
		last, err := inspectStreamEvent(format, event)
		if err != nil {
			events.Close()
			return nil, fmt.Errorf("%w: %s", err, event.Data)
		}
		return &upstreamResponse{upstreamHeaders: middleware.rawHeaders, events: events, first: event, last: last}, nil
	}

	err = events.Err()
	events.Close()
	if err == nil {
		err = errors.New("upstream stream ended before first event")
	}
	return nil, err
}
