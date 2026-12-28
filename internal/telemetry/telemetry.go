package telemetry

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
)

// TraceEvent captures end-to-end observability data for a single relay request.
type TraceEvent struct {
	RequestID    uint64    `json:"request_id"`
	UserID       uint      `json:"user_id"`
	OrgID        uint      `json:"org_id,omitempty"`
	APIKeyID     int       `json:"api_key_id"`
	Model        string    `json:"model"`
	TargetModel  string    `json:"target_model"`
	Channel      string    `json:"channel"`
	Status       string    `json:"status"`
	CacheHit     bool      `json:"cache_hit"`
	InputTokens  int64     `json:"input_tokens"`
	OutputTokens int64     `json:"output_tokens"`
	UserCost     float64   `json:"user_cost"`
	LatencyMs    int64     `json:"latency_ms"`
	FirstTokenMs int64     `json:"first_token_ms"`
	StartedAt    time.Time `json:"started_at"`
	EndedAt      time.Time `json:"ended_at"`
	ErrorMsg     string    `json:"error_msg,omitempty"`
}

// StatsSnapshot reports exporter delivery counters for the admin dashboard.
type StatsSnapshot struct {
	OTelEnabled     bool   `json:"otel_enabled"`
	OTelSent        uint64 `json:"otel_sent"`
	OTelErrors      uint64 `json:"otel_errors"`
	LangfuseEnabled bool   `json:"langfuse_enabled"`
	LangfuseSent    uint64 `json:"langfuse_sent"`
	LangfuseErrors  uint64 `json:"langfuse_errors"`
	SinkEnabled     bool   `json:"sink_enabled"`
	SinkSent        uint64 `json:"sink_sent"`
	SinkErrors      uint64 `json:"sink_errors"`
	Dropped         uint64 `json:"dropped"`
	QueueDepth      int    `json:"queue_depth"`
}

var (
	httpClient = &http.Client{Timeout: 8 * time.Second}

	queue = make(chan TraceEvent, 2048)

	startOnce sync.Once
	stopMu    sync.Mutex
	stopFn    context.CancelFunc

	otelSent       atomic.Uint64
	otelErrors     atomic.Uint64
	langfuseSent   atomic.Uint64
	langfuseErrors atomic.Uint64
	sinkSent       atomic.Uint64
	sinkErrors     atomic.Uint64
	droppedCount   atomic.Uint64
)

func settingString(key model.SettingKey) string {
	v, err := op.SettingGetString(key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

func settingBool(key model.SettingKey) bool {
	v, err := op.SettingGetBool(key)
	return err == nil && v
}

// Start launches the background telemetry batch flusher.
func Start(parent context.Context) {
	startOnce.Do(func() {
		ctx, cancel := context.WithCancel(parent)
		stopMu.Lock()
		stopFn = cancel
		stopMu.Unlock()
		go flushLoop(ctx)
	})
}

// Stop cancels the telemetry background flusher.
func Stop() {
	stopMu.Lock()
	fn := stopFn
	stopFn = nil
	stopMu.Unlock()
	if fn != nil {
		fn()
	}
}

// Emit enqueues a completed relay trace non-blockingly.
func Emit(ev TraceEvent) {
	if !settingBool(model.SettingKeyOTelEnabled) &&
		!settingBool(model.SettingKeyLangfuseEnabled) &&
		!settingBool(model.SettingKeyLogSinkEnabled) {
		return
	}
	if ev.EndedAt.IsZero() {
		ev.EndedAt = time.Now()
	}
	if ev.StartedAt.IsZero() {
		ev.StartedAt = ev.EndedAt.Add(-time.Duration(ev.LatencyMs) * time.Millisecond)
	}
	select {
	case queue <- ev:
	default:
		droppedCount.Add(1)
	}
}

// Stats returns a live snapshot of observability exporter health and counters.
func Stats() StatsSnapshot {
	return StatsSnapshot{
		OTelEnabled:     settingBool(model.SettingKeyOTelEnabled),
		OTelSent:        otelSent.Load(),
		OTelErrors:      otelErrors.Load(),
		LangfuseEnabled: settingBool(model.SettingKeyLangfuseEnabled),
		LangfuseSent:    langfuseSent.Load(),
		LangfuseErrors:  langfuseErrors.Load(),
		SinkEnabled:     settingBool(model.SettingKeyLogSinkEnabled),
		SinkSent:        sinkSent.Load(),
		SinkErrors:      sinkErrors.Load(),
		Dropped:         droppedCount.Load(),
		QueueDepth:      len(queue),
	}
}

func flushLoop(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	batch := make([]TraceEvent, 0, 50)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		events := make([]TraceEvent, len(batch))
		copy(events, batch)
		batch = batch[:0]
		exportBatch(ctx, events)
	}
	for {
		select {
		case <-ctx.Done():
			flush()
			return
		case ev := <-queue:
			batch = append(batch, ev)
			if len(batch) >= 50 {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

func exportBatch(ctx context.Context, events []TraceEvent) {
	if settingBool(model.SettingKeyOTelEnabled) {
		endpoint := settingString(model.SettingKeyOTelEndpoint)
		serviceName := settingString(model.SettingKeyOTelServiceName)
		if serviceName == "" {
			serviceName = "switchyard"
		}
		headers := settingString(model.SettingKeyOTelHeaders)
		sample := 1.0
		if raw := settingString(model.SettingKeyOTelSampleRatio); raw != "" {
			if f, err := strconv.ParseFloat(raw, 64); err == nil && f >= 0 && f <= 1 {
				sample = f
			}
		}
		filtered := sampleEvents(events, sample)
		if endpoint != "" && len(filtered) > 0 {
			if err := SendOTLP(ctx, endpoint, serviceName, headers, filtered); err != nil {
				otelErrors.Add(uint64(len(filtered)))
			} else {
				otelSent.Add(uint64(len(filtered)))
			}
		}
	}

	if settingBool(model.SettingKeyLangfuseEnabled) {
		host := settingString(model.SettingKeyLangfuseHost)
		if host == "" {
			host = "https://cloud.langfuse.com"
		}
		pub := settingString(model.SettingKeyLangfusePublicKey)
		sec := settingString(model.SettingKeyLangfuseSecretKey)
		if pub != "" && sec != "" {
			if err := SendLangfuse(ctx, host, pub, sec, events); err != nil {
				langfuseErrors.Add(uint64(len(events)))
			} else {
				langfuseSent.Add(uint64(len(events)))
			}
		}
	}

	if settingBool(model.SettingKeyLogSinkEnabled) {
		sinkType := strings.ToLower(settingString(model.SettingKeyLogSinkType))
		if sinkType == "" {
			sinkType = "clickhouse"
		}
		endpoint := settingString(model.SettingKeyLogSinkEndpoint)
		auth := settingString(model.SettingKeyLogSinkAuth)
		bucket := settingString(model.SettingKeyLogSinkBucket)
		if endpoint != "" {
			if err := SendLogSink(ctx, sinkType, endpoint, auth, bucket, events); err != nil {
				sinkErrors.Add(uint64(len(events)))
			} else {
				sinkSent.Add(uint64(len(events)))
			}
		}
	}
}

func sampleEvents(events []TraceEvent, ratio float64) []TraceEvent {
	if ratio >= 1 {
		return events
	}
	if ratio <= 0 {
		return nil
	}
	out := make([]TraceEvent, 0, len(events))
	cutoff := uint64(ratio * 10000)
	for _, ev := range events {
		if (ev.RequestID*2654435761)%10000 < cutoff {
			out = append(out, ev)
		}
	}
	return out
}

func randomHex(n int) string {
	buf := make([]byte, n)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

// SendOTLP exports TraceEvent spans as standard OTLP/HTTP JSON resourceSpans.
func SendOTLP(ctx context.Context, endpoint, serviceName, rawHeaders string, events []TraceEvent) error {
	spans := make([]map[string]any, 0, len(events))
	for _, ev := range events {
		traceID := randomHex(16)
		spanID := randomHex(8)
		statusCode := 1 // OK
		if ev.Status != "success" && ev.Status != "succeeded" {
			statusCode = 2 // ERROR
		}
		attrs := []map[string]any{
			kvStr("gen_ai.request.model", ev.Model),
			kvStr("gen_ai.response.model", ev.TargetModel),
			kvInt("gen_ai.usage.input_tokens", ev.InputTokens),
			kvInt("gen_ai.usage.output_tokens", ev.OutputTokens),
			kvStr("switchyard.channel", ev.Channel),
			kvStr("switchyard.request_id", strconv.FormatUint(ev.RequestID, 10)),
			kvFloat("switchyard.cost", ev.UserCost),
			kvBool("switchyard.cache_hit", ev.CacheHit),
			kvInt("switchyard.user_id", int64(ev.UserID)),
			kvInt("switchyard.org_id", int64(ev.OrgID)),
		}
		spans = append(spans, map[string]any{
			"traceId":           traceID,
			"spanId":            spanID,
			"name":              "switchyard.relay",
			"kind":              3, // CLIENT
			"startTimeUnixNano": strconv.FormatInt(ev.StartedAt.UnixNano(), 10),
			"endTimeUnixNano":   strconv.FormatInt(ev.EndedAt.UnixNano(), 10),
			"attributes":        attrs,
			"status":            map[string]any{"code": statusCode, "message": ev.ErrorMsg},
		})
	}
	payload := map[string]any{
		"resourceSpans": []map[string]any{
			{
				"resource": map[string]any{
					"attributes": []map[string]any{kvStr("service.name", serviceName)},
				},
				"scopeSpans": []map[string]any{
					{
						"scope": map[string]any{"name": "switchyard.gateway"},
						"spans": spans,
					},
				},
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	applyHeaderList(req, rawHeaders)
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("OTLP HTTP %d", resp.StatusCode)
	}
	return nil
}

// SendLangfuse exports events to Langfuse's /api/public/ingestion batch API.
func SendLangfuse(ctx context.Context, host, publicKey, secretKey string, events []TraceEvent) error {
	batch := make([]map[string]any, 0, len(events)*2)
	for _, ev := range events {
		traceID := fmt.Sprintf("sw-%d-%s", ev.RequestID, randomHex(4))
		batch = append(batch, map[string]any{
			"id":        randomHex(8),
			"type":      "trace-create",
			"timestamp": ev.StartedAt.UTC().Format(time.RFC3339Nano),
			"body": map[string]any{
				"id":     traceID,
				"name":   "switchyard.relay",
				"userId": strconv.FormatUint(uint64(ev.UserID), 10),
				"metadata": map[string]any{
					"channel":   ev.Channel,
					"org_id":    ev.OrgID,
					"cache_hit": ev.CacheHit,
					"status":    ev.Status,
				},
			},
		})
		batch = append(batch, map[string]any{
			"id":        randomHex(8),
			"type":      "generation-create",
			"timestamp": ev.EndedAt.UTC().Format(time.RFC3339Nano),
			"body": map[string]any{
				"id":        randomHex(8),
				"traceId":   traceID,
				"name":      ev.Model,
				"model":     ev.TargetModel,
				"startTime": ev.StartedAt.UTC().Format(time.RFC3339Nano),
				"endTime":   ev.EndedAt.UTC().Format(time.RFC3339Nano),
				"usage": map[string]any{
					"input":     ev.InputTokens,
					"output":    ev.OutputTokens,
					"total":     ev.InputTokens + ev.OutputTokens,
					"totalCost": ev.UserCost,
				},
				"level": func() string {
					if ev.ErrorMsg != "" {
						return "ERROR"
					}
					return "DEFAULT"
				}(),
				"statusMessage": ev.ErrorMsg,
			},
		})
	}
	body, err := json.Marshal(map[string]any{"batch": batch})
	if err != nil {
		return err
	}
	url := strings.TrimRight(host, "/") + "/api/public/ingestion"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	creds := base64.StdEncoding.EncodeToString([]byte(publicKey + ":" + secretKey))
	req.Header.Set("Authorization", "Basic "+creds)
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("Langfuse HTTP %d", resp.StatusCode)
	}
	return nil
}

// SendLogSink writes batched NDJSON events to ClickHouse, S3-compatible endpoint, or webhook.
func SendLogSink(ctx context.Context, sinkType, endpoint, auth, bucket string, events []TraceEvent) error {
	var buf bytes.Buffer
	for _, ev := range events {
		line, err := json.Marshal(ev)
		if err != nil {
			continue
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	method := http.MethodPost
	target := endpoint
	if sinkType == "s3" {
		method = http.MethodPut
		key := fmt.Sprintf("switchyard/%s/%d-%s.ndjson", time.Now().UTC().Format("2006/01/02"), time.Now().Unix(), randomHex(4))
		base := strings.TrimRight(endpoint, "/")
		if bucket != "" {
			target = base + "/" + strings.Trim(bucket, "/") + "/" + key
		} else {
			target = base + "/" + key
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(buf.Bytes()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-ndjson")
	if auth != "" {
		if strings.Contains(auth, ":") && !strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(auth)))
		} else {
			req.Header.Set("Authorization", auth)
		}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("log sink (%s) HTTP %d", sinkType, resp.StatusCode)
	}
	return nil
}

// TestConnectivity sends a single synthetic trace event to verify an exporter target.
func TestConnectivity(ctx context.Context, target string) error {
	ev := TraceEvent{
		RequestID:    0,
		UserID:       0,
		Model:        "switchyard-health-probe",
		TargetModel:  "switchyard-health-probe",
		Channel:      "probe",
		Status:       "success",
		InputTokens:  1,
		OutputTokens: 1,
		LatencyMs:    12,
		StartedAt:    time.Now().Add(-12 * time.Millisecond),
		EndedAt:      time.Now(),
	}
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "otel":
		endpoint := settingString(model.SettingKeyOTelEndpoint)
		if endpoint == "" {
			return errors.New("otel_endpoint is empty")
		}
		service := settingString(model.SettingKeyOTelServiceName)
		if service == "" {
			service = "switchyard"
		}
		return SendOTLP(ctx, endpoint, service, settingString(model.SettingKeyOTelHeaders), []TraceEvent{ev})
	case "langfuse":
		host := settingString(model.SettingKeyLangfuseHost)
		if host == "" {
			host = "https://cloud.langfuse.com"
		}
		pub := settingString(model.SettingKeyLangfusePublicKey)
		sec := settingString(model.SettingKeyLangfuseSecretKey)
		if pub == "" || sec == "" {
			return errors.New("langfuse keys are required")
		}
		return SendLangfuse(ctx, host, pub, sec, []TraceEvent{ev})
	case "sink":
		endpoint := settingString(model.SettingKeyLogSinkEndpoint)
		if endpoint == "" {
			return errors.New("log_sink_endpoint is empty")
		}
		sinkType := strings.ToLower(settingString(model.SettingKeyLogSinkType))
		if sinkType == "" {
			sinkType = "clickhouse"
		}
		return SendLogSink(ctx, sinkType, endpoint, settingString(model.SettingKeyLogSinkAuth), settingString(model.SettingKeyLogSinkBucket), []TraceEvent{ev})
	default:
		return fmt.Errorf("unknown observability target: %s", target)
	}
}

func applyHeaderList(req *http.Request, raw string) {
	if raw == "" {
		return
	}
	for _, pair := range strings.Split(raw, ",") {
		parts := strings.SplitN(pair, "=", 2)
		if len(parts) == 2 {
			k := strings.TrimSpace(parts[0])
			v := strings.TrimSpace(parts[1])
			if k != "" {
				req.Header.Set(k, v)
			}
		}
	}
}

func kvStr(k, v string) map[string]any {
	return map[string]any{"key": k, "value": map[string]any{"stringValue": v}}
}

func kvInt(k string, v int64) map[string]any {
	return map[string]any{"key": k, "value": map[string]any{"intValue": strconv.FormatInt(v, 10)}}
}

func kvFloat(k string, v float64) map[string]any {
	return map[string]any{"key": k, "value": map[string]any{"doubleValue": v}}
}

func kvBool(k string, v bool) map[string]any {
	return map[string]any{"key": k, "value": map[string]any{"boolValue": v}}
}
