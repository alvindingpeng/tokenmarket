package guard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMatcherACUnicodeAndPrecedence(t *testing.T) {
	m := NewMatcher([]Rule{
		{Word: "secret", Category: "pii", Action: "redact"},
		{Word: "secret key", Category: "credential", Action: "block"},
		{Word: "违禁词", Category: "compliance", Action: "block"},
		{Word: "敏感", Category: "sensitive", Action: "redact"},
		{Word: "注意", Category: "hint", Action: "audit"},
	})

	if m.Len() != 5 {
		t.Fatalf("len=%d, want 5", m.Len())
	}

	// Clean text
	clean := m.Match("hello world 你好世界")
	if clean.Blocked || len(clean.Matches) != 0 || clean.Redacted != "hello world 你好世界" {
		t.Fatalf("unexpected match on clean text: %+v", clean)
	}

	// Precedence: block beats redact
	blocked := m.Match("my SECRET KEY leaked")
	if !blocked.Blocked || blocked.Action != "block" {
		t.Fatalf("expected block, got %+v", blocked)
	}

	// Chinese block
	cnBlocked := m.Match("这里包含违禁词测试")
	if !cnBlocked.Blocked || !cnBlocked.Categories["compliance"] {
		t.Fatalf("expected chinese block, got %+v", cnBlocked)
	}

	// Redact replaces overlapping matches cleanly
	redacted := m.Match("这是敏感内容，不要泄露Secret信息")
	if redacted.Blocked || redacted.Action != "redact" {
		t.Fatalf("expected redact, got %+v", redacted)
	}
	if redacted.Redacted != "这是***内容，不要泄露***信息" {
		t.Fatalf("unexpected redacted text: %q", redacted.Redacted)
	}

	// Audit only does not block or mutate
	audited := m.Match("请注意这一点")
	if audited.Blocked || audited.Action != "audit" || audited.Redacted != "请注意这一点" {
		t.Fatalf("expected audit without mutation, got %+v", audited)
	}
}

func TestCheckExternalModeration(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/moderations" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected auth header %q", r.Header.Get("Authorization"))
		}
		_ = json.NewEncoder(w).Encode(ExternalResponse{
			Results: []ExternalResult{
				{Flagged: true, Categories: map[string]bool{"violence": true}, CategoryScores: map[string]float64{"violence": 0.99}},
			},
		})
	}))
	defer srv.Close()

	resp, err := CheckExternal(context.Background(), ExternalConfig{
		Provider: "openai",
		BaseURL:  srv.URL,
		APIKey:   "test-key",
		Model:    "omni-moderation-latest",
	}, []string{"bad text"})
	if err != nil {
		t.Fatalf("CheckExternal error: %v", err)
	}
	if len(resp.Results) != 1 || !resp.Results[0].Flagged || !resp.Results[0].Categories["violence"] {
		t.Fatalf("unexpected response: %+v", resp)
	}
}
