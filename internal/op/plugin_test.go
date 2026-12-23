package op

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/pluginhost"
)

func TestPluginChannelSignInModelsUsageAndRotation(t *testing.T) {
	if !pluginhost.ResolveRuntime().Available {
		t.Skip("no bun or node runtime available in test environment")
	}

	ctx, _, admin := reviewTestEnv(t)
	dataDir := t.TempDir()
	pluginDir := filepath.Join(dataDir, "mock-op-plugin")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "package.json"), []byte(`{
		"name": "mock-op-provider",
		"version": "1.0.0",
		"type": "module",
		"main": "./opencode.mjs",
		"magpie": { "name": "Mock OP Provider" }
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	pluginJS := `
export async function Plugin() {
  return {
    config(cfg) {
      cfg.provider["mock-op"] = {
        name: "Mock OP Provider",
        npm: "@ai-sdk/openai-compatible",
        options: { baseURL: "https://api.example.com/v1" },
        models: { "m-chat": { id: "m-chat", name: "M Chat", api: { npm: "@ai-sdk/openai-compatible" } } }
      };
    },
    provider: {
      async models() {
        return {
          "m-chat": { id: "m-chat", name: "M Chat", api: { npm: "@ai-sdk/openai-compatible" }, limit: { context: 64000 } }
        };
      }
    },
    auth: {
      provider: "mock-op",
      methods: [{ type: "api", label: "API Token" }],
      async loader(getAuth) {
        const a = await getAuth();
        return { baseURL: "https://api.example.com/v1", apiKey: a.key };
      },
      async usage(getAuth) {
        const a = await getAuth();
        const isRich = a.key === "rich-secret";
        return {
          plan: isRich ? "max" : "starter",
          windows: [
            { name: "5h", amount: isRich ? 100 : 800, limit: 1000, unit: "credits", resetsAt: new Date(Date.now() + 1800_000).toISOString() }
          ]
        };
      },
      async checkin(getAuth) {
        const a = await getAuth();
        return { status: "ok", message: "checked in for " + a.key };
      }
    }
  };
}
`
	if err := os.WriteFile(filepath.Join(pluginDir, "opencode.mjs"), []byte(pluginJS), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := InitPluginHost(ctx, dataDir, nil); err != nil {
		t.Fatalf("InitPluginHost: %v", err)
	}
	defer func() {
		pluginAllowLocalFS = false
		_ = pluginhost.CloseDefault()
	}()
	pluginAllowLocalFS = true

	installed, err := PluginInstall(ctx, pluginDir)
	if err != nil {
		t.Fatalf("PluginInstall: %v", err)
	}
	if len(installed.Providers) != 1 || installed.Providers[0] != "mock-op" {
		t.Fatalf("installed providers = %+v", installed)
	}

	detail := reviewTestDetail("plugin-ch")
	detail.Dialect = model.DialectPlugin
	detail.SubPlatform = "mock-op"
	detail.BaseURL = ""
	detail.KeyRotationStrategy = model.KeyRotationQuotaBalance
	detail.Keys = nil
	detail.Models = nil
	detail.Grants = nil

	ch, err := ChannelCreate(detail, admin, ctx)
	if err != nil {
		t.Fatalf("ChannelCreate plugin dialect: %v", err)
	}
	if ch.BaseURL != "https://api.example.com/v1" {
		t.Fatalf("expected BaseURL auto-filled from plugin provider, got %q", ch.BaseURL)
	}

	// Sign in two keys via API method
	if _, saved1, err := PluginSignInBegin(ctx, admin, ch.ID, "acct-low", 0, map[string]any{"key": "low-secret"}, true, 0); err != nil || saved1 == nil {
		t.Fatalf("PluginSignInBegin(low): err=%v saved=%+v", err, saved1)
	}
	if _, saved2, err := PluginSignInBegin(ctx, admin, ch.ID, "acct-rich", 0, map[string]any{"key": "rich-secret"}, true, 0); err != nil || saved2 == nil {
		t.Fatalf("PluginSignInBegin(rich): err=%v saved=%+v", err, saved2)
	}

	// Probe models via plugin provider.models()
	keys := ChannelKeysByChannel(ch.ID)
	fetched, err := ProbeChannelKey(nil, ch.ChannelConfig, keys[0], ctx)
	if err != nil || len(fetched) != 1 || fetched[0].Name != "m-chat" {
		t.Fatalf("ProbeChannelKey = (%+v, %v)", fetched, err)
	}

	// Health check on DialectPlugin with empty BaseURL must probe via plugin host (HTTP 200), not GET "/v1/models"
	healthCh := model.Channel{ID: ch.ID, ChannelConfig: ch.ChannelConfig}
	healthCh.BaseURL = ""
	if status, hErr := probeChannelModels(ctx, healthCh); hErr != nil || status != 200 {
		t.Fatalf("probeChannelModels(plugin empty base_url) = (%d, %v), want (200, nil)", status, hErr)
	}

	// Probe balances via plugin auth.usage()
	statuses, err := ProbeChannelBalance(ctx, nil, ch.ID, "", admin)
	if err != nil || len(statuses) != 2 {
		t.Fatalf("ProbeChannelBalance = (%+v, %v)", statuses, err)
	}
	avail := AvailableChannelKeys(ch.ID)
	if len(avail) != 2 {
		t.Fatalf("AvailableChannelKeys len=%d, want 2", len(avail))
	}
	picked := PickChannelKeyForModel(ch.ID, 1, model.KeyRotationQuotaBalance, avail)
	if picked == nil || picked.Name != "acct-rich" {
		t.Fatalf("PickChannelKeyForModel = %+v, want acct-rich", picked)
	}

	// Checkin test
	chkRes, err := PluginCheckinKey(ctx, admin, ch.ID, "acct-rich")
	if err != nil || len(chkRes) != 1 || !chkRes[0].OK || !strings.Contains(chkRes[0].Message, "rich-secret") {
		t.Fatalf("PluginCheckinKey = (%+v, %v)", chkRes, err)
	}

	// Auth rotation write-back verification
	persistPluginAuthUpdate("mock-op", pluginAccountKey(*picked), map[string]any{"type": "api", "key": "rich-rotated"})
	var storedKey model.ChannelKey
	if err := db.GetDB().First(&storedKey, picked.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(storedKey.Key, "rich-rotated") {
		t.Fatalf("expected rotated token persisted, got %q", storedKey.Key)
	}
	// Ensure scheduled check-in runs cleanly without error
	if err := PluginDailyCheckinScheduledRun(ctx); err != nil {
		t.Fatalf("PluginDailyCheckinScheduledRun: %v", err)
	}

	// EnsureChannel: returns existing channel idempotently when already created
	ensured, err := PluginEnsureChannel(ctx, admin, "mock-op")
	if err != nil || ensured.Created || ensured.ChannelID != ch.ID || len(ensured.Channels) != 1 || ensured.Channels[0].KeyCount != 2 {
		t.Fatalf("PluginEnsureChannel(existing) = (%+v, %v)", ensured, err)
	}
	// Delete the channel row and verify PluginEnsureChannel auto-creates a fresh quota_balance channel
	if err := db.GetDB().Where("id = ?", ch.ID).Delete(&model.Channel{}).Error; err != nil {
		t.Fatalf("delete channel: %v", err)
	}
	autoCreated, err := PluginEnsureChannel(ctx, admin, "mock-op")
	if err != nil || !autoCreated.Created || autoCreated.ChannelID <= 0 {
		t.Fatalf("PluginEnsureChannel(auto-create) = (%+v, %v)", autoCreated, err)
	}
	newCh, err := ChannelGet(autoCreated.ChannelID)
	if err != nil || newCh.Dialect != model.DialectPlugin || newCh.SubPlatform != "mock-op" || newCh.KeyRotationStrategy != model.KeyRotationQuotaBalance {
		t.Fatalf("auto-created channel mismatch: (%+v, %v)", newCh, err)
	}
	_ = time.Now()
}
