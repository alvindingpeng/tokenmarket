package pluginhost

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestValidatePackageSpecAndCloudClassify(t *testing.T) {
	if _, _, _, err := ValidatePackageSpec("@magpie-community/opencode-opendesign-auth", false); err != nil {
		t.Fatalf("scoped npm spec should pass: %v", err)
	}
	if _, _, _, err := ValidatePackageSpec("github:yang0/magpie-gptfree", false); err != nil {
		t.Fatalf("github spec should pass: %v", err)
	}
	for _, bad := range []string{"", "--flag", "pkg;rm -rf /", "../secret", "@bad/../evil"} {
		if _, _, _, err := ValidatePackageSpec(bad, false); err == nil {
			t.Fatalf("expected invalid spec error for %q", bad)
		}
	}
	if got := ClassifyCloudSupport("@magpie-community/opencode-opendesign-auth", []string{"opendesign"}, nil); got != CloudSupportNative {
		t.Fatalf("opendesign support = %q, want native", got)
	}
	if got := ClassifyCloudSupport("@magpie-community/opencode-cursor-auth", []string{"cursor"}, nil); got != CloudSupportPasteCallback {
		t.Fatalf("cursor support = %q, want paste_callback", got)
	}
	if got := ClassifyCloudSupport("@magpie-community/opencode-doubao-work-auth", []string{"doubao-work"}, nil); got != CloudSupportDesktopOnly {
		t.Fatalf("doubao-work support = %q, want desktop_only", got)
	}
	if !IsDesktopOnlyPackage("@magpie-community/opencode-doubao-work-auth@0.1.0") {
		t.Fatalf("expected IsDesktopOnlyPackage to block versioned desktop-only package")
	}
	for _, item := range BuiltinMarket() {
		if item.CloudSupport == CloudSupportDesktopOnly {
			t.Fatalf("BuiltinMarket must not expose desktop_only plugin %q", item.Package)
		}
	}
}

func TestHostLifecycleDeviceLoopbackUsageCheckinAndFetch(t *testing.T) {
	if !ResolveRuntime().Available {
		t.Skip("no bun or node runtime available in test environment")
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer upstream.Close()

	baseDir := t.TempDir()
	pkgDir := filepath.Join(baseDir, "mock-plugin")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Ensure opencode.mjs (v1) wins over exports["."] = opencode2.mjs (v2) so usage/checkin survive.
	pkgJSON := `{
		"name": "mock-magpie-opendesign",
		"version": "1.2.3",
		"type": "module",
		"main": "./opencode.mjs",
		"exports": { ".": "./opencode2.mjs" },
		"magpie": { "name": "Mock OpenDesign" }
	}`
	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(pkgJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "opencode2.mjs"), []byte(`export default { id: "mock-od", setup() {} };`), 0o644); err != nil {
		t.Fatal(err)
	}

	pluginMJS := `
import http from "node:http";

const UPSTREAM = ` + "`" + upstream.URL + "`" + `;

export async function MockPlugin(input) {
  return {
    config(cfg) {
      cfg.provider["mock-od"] = {
        name: "Mock OpenDesign",
        npm: "@ai-sdk/openai-compatible",
        options: { baseURL: UPSTREAM + "/v1" },
        models: {
          "gpt-test": { id: "gpt-test", name: "GPT Test", api: { npm: "@ai-sdk/openai-compatible" }, limit: { context: 128000 } }
        }
      };
    },
    provider: {
      async models() {
        return {
          "gpt-test": { id: "gpt-test", name: "GPT Test", api: { npm: "@ai-sdk/openai-compatible" }, also: ["@ai-sdk/anthropic"], limit: { context: 128000 } },
          "claude-resp": { id: "claude-resp", name: "Claude Resp", api: { npm: "@ai-sdk/openai" } }
        };
      }
    },
    async "chat.headers"(_in, out) {
      out.headers["X-Plugin-Chat-Header"] = "yes";
    },
    auth: {
      provider: "mock-od",
      methods: [
        {
          type: "oauth",
          label: "Device Code",
          async authorize() {
            return {
              method: "auto",
              url: "https://auth.example.com/device?code=ABCD",
              instructions: "Enter ABCD",
              async callback() {
                return { type: "success", access: "acc-dev", refresh: "ref-dev", controlKey: "ctrl-dev" };
              }
            };
          }
        },
        {
          type: "oauth",
          label: "Loopback Paste",
          async authorize() {
            let receivedCode = "";
            const srv = http.createServer((req, res) => {
              const u = new URL(req.url, "http://127.0.0.1");
              receivedCode = u.searchParams.get("code") || "";
              res.writeHead(200);
              res.end("ok");
            });
            await new Promise((r) => srv.listen(0, "127.0.0.1", r));
            const port = srv.address().port;
            return {
              method: "code",
              url: "http://127.0.0.1:" + port + "/cb?code=cb-expected",
              instructions: "Open and paste",
              async callback() {
                srv.close();
                return { type: "success", access: "acc-" + receivedCode, refresh: "ref-loop" };
              }
            };
          }
        }
      ],
      async loader(getAuth) {
        const a = await getAuth();
        return {
          baseURL: UPSTREAM + "/v1",
          apiKey: a.access,
          async fetch(url, init) {
            await input.client.auth.set({ path: { id: "mock-od" }, body: { ...a, access: a.access + "-rotated" } });
            return globalThis.fetch(url, init);
          }
        };
      },
      async usage() {
        return {
          plan: "pro",
          balance: 15.5,
          windows: [
            { name: "5h", amount: 200, limit: 1000, unit: "credits", resetsAt: new Date(Date.now() + 3600_000).toISOString() },
            { name: "7d", amount: 500, limit: 5000, unit: "credits", resetsAt: new Date(Date.now() + 86400_000).toISOString() }
          ]
        };
      },
      async checkin() {
        return { status: "ok", message: "+50 credits claimed" };
      }
    }
  };
}
`
	if err := os.WriteFile(filepath.Join(pkgDir, "opencode.mjs"), []byte(pluginMJS), 0o644); err != nil {
		t.Fatal(err)
	}

	host := NewHost(baseDir)
	defer host.Close()

	authUpdatedCh := make(chan string, 1)
	host.OnAuthUpdated = func(provider, accountKey string, auth map[string]any) {
		if provider == "mock-od" && accountKey == "ck:42" {
			if acc, _ := auth["access"].(string); acc != "" {
				select {
				case authUpdatedCh <- acc:
				default:
				}
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	loaded, providers, err := host.Reload(ctx, []PluginSpec{{Package: "mock-magpie-opendesign", Dir: pkgDir}})
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if len(loaded) != 1 || loaded[0].Error != "" {
		t.Fatalf("loaded status = %+v", loaded)
	}
	if len(providers) != 1 || providers[0].ID != "mock-od" || !providers[0].HasUsage || !providers[0].HasCheckin {
		t.Fatalf("unexpected providers descriptor: %+v", providers)
	}

	// 1. Device Code sign-in
	s1, err := host.AuthorizeStart(ctx, "mock-od", 0, nil, "", "")
	if err != nil || s1.Done || s1.WaitMode != "auto" {
		t.Fatalf("AuthorizeStart(0) = (%+v, %v)", s1, err)
	}
	c1, err := host.AuthorizeComplete(ctx, s1.Session, "")
	if err != nil || !c1.Done || c1.Auth["access"] != "acc-dev" || c1.Auth["controlKey"] != "ctrl-dev" {
		t.Fatalf("AuthorizeComplete(0) = (%+v, %v)", c1, err)
	}

	// 2. Loopback URL paste delivery
	s2, err := host.AuthorizeStart(ctx, "mock-od", 1, nil, "", "")
	if err != nil || s2.Done || !strings.Contains(s2.URL, "127.0.0.1:") {
		t.Fatalf("AuthorizeStart(1) = (%+v, %v)", s2, err)
	}
	c2, err := host.AuthorizeComplete(ctx, s2.Session, s2.URL)
	if err != nil || !c2.Done || c2.Auth["access"] != "acc-cb-expected" {
		t.Fatalf("AuthorizeComplete(1) loopback = (%+v, %v)", c2, err)
	}

	// 3. Dynamic Models
	models, err := host.Models(ctx, "mock-od", "ck:42", c1.Auth, "")
	if err != nil || len(models) != 2 {
		t.Fatalf("Models = (%+v, %v)", models, err)
	}
	if models[1].ID == "gpt-test" && (models[1].Protocols&model.ProtocolOpenAIChatCompletion == 0 || models[1].Protocols&model.ProtocolAnthropicMessage == 0) {
		t.Fatalf("expected chat+anthropic bits for gpt-test, got %+v", models[1])
	}

	// 4. Usage & Checkin
	usage, err := host.Usage(ctx, "mock-od", "ck:42", c1.Auth, "")
	if err != nil || usage.Remaining != 800 || usage.Limit == nil || *usage.Limit != 1000 || !strings.Contains(usage.Detail, "Plan:pro") {
		t.Fatalf("Usage = (%+v, %v)", usage, err)
	}
	ck, err := host.Checkin(ctx, "mock-od", "ck:42", c1.Auth, "")
	if err != nil || !ck.OK || !strings.Contains(ck.Message, "+50") {
		t.Fatalf("Checkin = (%+v, %v)", ck, err)
	}

	// 5. PrepareRequest & Streaming FetchRoundTrip + auth_updated rotation callback
	prep, err := host.PrepareRequest(ctx, "mock-od", "ck:42", c1.Auth, "", "gpt-test", "", nil)
	if err != nil || !prep.CustomFetch || prep.APIKey != "acc-dev" || prep.Headers["X-Plugin-Chat-Header"] != "yes" {
		t.Fatalf("PrepareRequest = (%+v, %v)", prep, err)
	}
	resp, err := host.FetchRoundTrip(ctx, FetchParams{
		Provider:   "mock-od",
		AccountKey: "ck:42",
		Auth:       c1.Auth,
		Method:     http.MethodPost,
		URL:        upstream.URL + "/v1/chat/completions",
		Headers:    map[string]string{"Content-Type": "application/json"},
		Body:       []byte(`{"model":"gpt-test"}`),
	})
	if err != nil {
		t.Fatalf("FetchRoundTrip: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(bodyBytes), `"content":"ok"`) {
		t.Fatalf("FetchRoundTrip body = status=%d %s", resp.StatusCode, bodyBytes)
	}

	select {
	case rotated := <-authUpdatedCh:
		if rotated != "acc-dev-rotated" {
			t.Fatalf("auth_updated access = %q, want acc-dev-rotated", rotated)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for auth_updated event")
	}
}
