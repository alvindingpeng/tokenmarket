package telemetry

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestExportersOTLPLangfuseAndSink(t *testing.T) {
	ev := TraceEvent{
		RequestID:    42,
		UserID:       7,
		Model:        "gpt-4o",
		TargetModel:  "gpt-4o",
		Channel:      "openai-main",
		Status:       "success",
		CacheHit:     true,
		InputTokens:  120,
		OutputTokens: 80,
		UserCost:     0.01,
		StartedAt:    time.Now().Add(-200 * time.Millisecond),
		EndedAt:      time.Now(),
	}

	var otlpBody, langfuseAuth, langfuseBody, sinkBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/v1/traces":
			otlpBody = string(raw)
		case "/api/public/ingestion":
			langfuseAuth = r.Header.Get("Authorization")
			langfuseBody = string(raw)
		case "/sink":
			sinkBody = string(raw)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctx := context.Background()
	if err := SendOTLP(ctx, srv.URL+"/v1/traces", "switchyard-test", "X-Custom=ok", []TraceEvent{ev}); err != nil {
		t.Fatalf("SendOTLP: %v", err)
	}
	if !strings.Contains(otlpBody, "gen_ai.request.model") || !strings.Contains(otlpBody, "switchyard-test") {
		t.Fatalf("unexpected OTLP body: %s", otlpBody)
	}

	if err := SendLangfuse(ctx, srv.URL, "pk-test", "sk-test", []TraceEvent{ev}); err != nil {
		t.Fatalf("SendLangfuse: %v", err)
	}
	if !strings.HasPrefix(langfuseAuth, "Basic ") || !strings.Contains(langfuseBody, "generation-create") {
		t.Fatalf("unexpected Langfuse request: auth=%q body=%s", langfuseAuth, langfuseBody)
	}

	if err := SendLogSink(ctx, "clickhouse", srv.URL+"/sink", "user:pass", "", []TraceEvent{ev}); err != nil {
		t.Fatalf("SendLogSink: %v", err)
	}
	if !strings.Contains(sinkBody, `"model":"gpt-4o"`) {
		t.Fatalf("unexpected sink NDJSON: %s", sinkBody)
	}
}
