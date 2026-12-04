package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestProbeAnthropicTextRequiresNativeResponseFromSelectedKey(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		pass   bool
	}{
		{"native", 200, `{"type":"message","content":[{"type":"text","text":"OK"}]}`, true},
		{"thinking and text", 200, `{"type":"message","content":[{"type":"thinking","thinking":"reasoning"},{"type":"text","text":"OK"}]}`, true},
		{"thinking only", 200, `{"type":"message","stop_reason":"max_tokens","content":[{"type":"thinking","thinking":"reasoning"}]}`, false},
		{"empty at token limit", 200, `{"type":"message","stop_reason":"max_tokens","content":[]}`, false},
		{"wrong protocol", 200, `{"choices":[{"message":{"content":"OK"}}]}`, false},
		{"denied", 403, `{"error":"test-secret"}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/anthropic/v1/messages" || r.Header.Get("X-Api-Key") != "test-secret" {
					t.Error("probe did not use the selected key and configured Messages endpoint")
				}
				var payload struct {
					Model     string
					MaxTokens int `json:"max_tokens"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Model != "test-model" || payload.MaxTokens != 128 {
					t.Errorf("invalid bounded probe payload: %+v", payload)
				}
				w.WriteHeader(test.status)
				fmt.Fprint(w, test.body)
			}))
			defer upstream.Close()
			channel := model.Channel{ChannelConfig: model.ChannelConfig{BaseURL: upstream.URL, AnthropicMessagePath: "/anthropic/v1/messages"}}
			key := model.ChannelKey{ChannelKeyConfig: model.ChannelKeyConfig{Key: "test-secret"}}
			err := probeAnthropicText(context.Background(), upstream.Client(), channel, key, "test-model")
			if (err == nil) != test.pass || err != nil && strings.Contains(err.Error(), "test-secret") {
				t.Fatal("unexpected probe outcome")
			}
		})
	}
}
