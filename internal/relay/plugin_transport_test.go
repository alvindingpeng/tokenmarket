package relay

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/pluginhost"
	"github.com/looplj/axonhub/llm"
)

func TestRewritePluginURL(t *testing.T) {
	placeholder, _ := url.Parse("https://plugin.switchyard.internal/v1/chat/completions?foo=1")
	got, err := rewritePluginURL(placeholder, "", "https://amr-link.open-design.ai/v1")
	if err != nil {
		t.Fatalf("rewritePluginURL: %v", err)
	}
	if got.String() != "https://amr-link.open-design.ai/v1/chat/completions?foo=1" {
		t.Fatalf("got %q, want deduplicated /v1/chat/completions", got.String())
	}

	explicit, _ := url.Parse("https://custom.proxy.example/v1/chat/completions")
	kept, err := rewritePluginURL(explicit, "https://custom.proxy.example", "https://ignored.example/v1")
	if err != nil || kept.String() != explicit.String() {
		t.Fatalf("expected explicit base_url kept, got (%v, %v)", kept, err)
	}
}

func TestDialectPluginRelayCustomFetchAndSSRF(t *testing.T) {
	if !pluginhost.ResolveRuntime().Available {
		t.Skip("no bun or node runtime available in test environment")
	}

	var mu sync.Mutex
	var hits int
	var seenAuth, seenSigned string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		seenAuth = r.Header.Get("Authorization")
		seenSigned = r.Header.Get("X-Custom-Signed")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","model":"m-plug","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`))
	}))
	defer upstream.Close()

	relayRetryTestDB(t)
	ctx := context.Background()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1e9)
	username := "uplug" + suffix
	user, err := op.UserCreate(username, username+"@test.local", "password123", model.RoleAdmin, model.StatusActive)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := op.UserSetBalance(user.ID, 1000, user.ID, "test", "seed"); err != nil {
		t.Fatalf("set balance: %v", err)
	}
	scope := model.Scope{ID: user.ID, Role: model.RoleAdmin}
	created, err := op.ChannelCreate(&model.ChannelDetail{
		ChannelConfig: model.ChannelConfig{
			Name:                "ch-plug-" + suffix,
			Enabled:             true,
			BaseURL:             "",
			Dialect:             model.DialectPlugin,
			KeyRotationStrategy: "roundrobin",
			SubPlatform:         "relay-mock-prov",
		},
		Keys: []model.ChannelKeyConfig{{
			Name:     "plug-k1",
			Key:      `{"type":"oauth","access":"real-plugin-tok"}`,
			Enabled:  true,
			Priority: 1,
		}},
		Models: []string{"m-plug"},
		Grants: []model.ChannelGrantConfig{{ModelName: "m-plug", KeyName: "plug-k1", Protocols: model.ProtocolOpenAIChatCompletion}},
	}, scope, ctx)
	if err != nil {
		t.Fatalf("create plugin channel: %v", err)
	}
	if _, err := op.ChannelPublish(created.ID, true, scope, ctx); err != nil {
		t.Fatalf("publish plugin channel: %v", err)
	}
	if err := op.ChannelModelListingUpdate(created.ID, []op.ChannelModelListing{{
		Name:        "m-plug",
		Listed:      true,
		SupplyPrice: model.LLMPrice{Input: 1, Output: 1},
		Kind:        model.MediaKindText,
	}}, scope, ctx); err != nil {
		t.Fatalf("list plugin model: %v", err)
	}
	var grantRow model.ChannelGrant
	if err := db.GetDB().Order("id").First(&grantRow).Error; err != nil {
		t.Fatalf("read plugin grant: %v", err)
	}
	groupName := "grp-plug-" + suffix
	if _, err := op.GroupCreate(&model.GroupCreateRequest{
		Name:        groupName,
		Mode:        model.GroupModeFailover,
		RelayConfig: model.DefaultGroupRelayConfigForMode(model.GroupModeFailover),
		Items:       []model.GroupItemInput{{ChannelGrantID: grantRow.ID}},
	}, scope, ctx); err != nil {
		t.Fatalf("create group: %v", err)
	}

	pkgDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"name":"relay-mock","version":"1.0.0","type":"module","main":"./opencode.mjs"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	pluginJS := `
export async function RelayMock() {
  return {
    config(cfg) {
      cfg.provider["relay-mock-prov"] = { name: "RelayMock", npm: "@ai-sdk/openai-compatible", options: { baseURL: "` + upstream.URL + `/v1" } };
    },
    auth: {
      provider: "relay-mock-prov",
      methods: [{ type: "api", label: "Key" }],
      async loader(getAuth) {
        const a = await getAuth();
        return {
          baseURL: "` + upstream.URL + `/v1",
          apiKey: a.access,
          async fetch(url, init) {
            const h = new Headers(init?.headers || {});
            h.set("X-Custom-Signed", "sig-ok");
            return globalThis.fetch(url, { ...init, headers: h });
          }
        };
      }
    }
  };
}
`
	if err := os.WriteFile(filepath.Join(pkgDir, "opencode.mjs"), []byte(pluginJS), 0o644); err != nil {
		t.Fatal(err)
	}

	pluginhost.Default().SetBaseDir(t.TempDir())
	if _, _, err := pluginhost.Default().Reload(context.Background(), []pluginhost.PluginSpec{{Package: "relay-mock", Dir: pkgDir}}); err != nil {
		t.Fatalf("pluginhost Reload: %v", err)
	}
	defer func() {
		_, _, _ = pluginhost.Default().Reload(context.Background(), nil)
		_ = pluginhost.CloseDefault()
	}()

	reqBody := `{"model":"` + groupName + `","messages":[{"role":"user","content":"hi"}]}`

	// 1. Allow private upstream and verify plugin custom fetch signs & forwards cleanly
	if err := op.SettingUpsert(model.SettingKeyAllowPrivateUpstream, "true"); err != nil {
		t.Fatal(err)
	}
	wOK := forwardRequest(llm.APIFormatOpenAIChatCompletion, user.ID, reqBody)
	if wOK.Code != http.StatusOK || !strings.Contains(wOK.Body.String(), `"content":"hi"`) {
		t.Fatalf("Relay plugin status=%d body=%s", wOK.Code, wOK.Body.String())
	}
	mu.Lock()
	if hits != 1 || seenAuth != "Bearer real-plugin-tok" || seenSigned != "sig-ok" {
		mu.Unlock()
		t.Fatalf("upstream hits=%d auth=%q signed=%q", hits, seenAuth, seenSigned)
	}
	mu.Unlock()

	// 2. SSRF check: private httptest URL must be blocked when allow_private_upstream=false
	if err := op.SettingUpsert(model.SettingKeyAllowPrivateUpstream, "false"); err != nil {
		t.Fatal(err)
	}
	wBlocked := forwardRequest(llm.APIFormatOpenAIChatCompletion, user.ID, reqBody)
	if wBlocked.Code == http.StatusOK {
		t.Fatalf("expected SSRF block when allow_private_upstream=false, got 200")
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 1 {
		t.Fatalf("expected SSRF check to prevent upstream hit, got hits=%d", hits)
	}
}
