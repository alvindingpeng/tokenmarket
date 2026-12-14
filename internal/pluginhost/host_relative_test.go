package pluginhost

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestHostRelativeBaseDirAndPluginDir pins the production regression where dataDir is
// relative ("data"): the host runs with cmd.Dir = baseDir, so a relative script path or
// plugin dir was resolved twice and Bun exited with "Module not found".
func TestHostRelativeBaseDirAndPluginDir(t *testing.T) {
	if !ResolveRuntime().Available {
		t.Skip("no bun or node runtime available in test environment")
	}
	t.Chdir(t.TempDir())

	pkgDir := filepath.Join("data", "plugins_data", "plugins", "rel-mock")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"name":"rel-mock","version":"1.0.0","type":"module","main":"./opencode.mjs"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	pluginJS := `
export async function RelMock() {
  return {
    config(cfg) {
      cfg.provider["rel-prov"] = { name: "RelMock", npm: "@ai-sdk/openai-compatible", options: { baseURL: "https://example.invalid/v1" } };
    },
    auth: { provider: "rel-prov", methods: [{ type: "api", label: "Key" }] },
  };
}
`
	if err := os.WriteFile(filepath.Join(pkgDir, "opencode.mjs"), []byte(pluginJS), 0o644); err != nil {
		t.Fatal(err)
	}

	h := NewHost(filepath.Join("data", "plugins_data"))
	defer h.Close()
	if !filepath.IsAbs(h.BaseDir()) {
		t.Fatalf("base dir should be absolute, got %q", h.BaseDir())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	loaded, providers, err := h.Reload(ctx, []PluginSpec{{Package: "rel-mock", Dir: pkgDir}})
	if err != nil {
		t.Fatalf("Reload with relative paths: %v", err)
	}
	if len(loaded) != 1 || loaded[0].Error != "" {
		t.Fatalf("unexpected loaded: %+v", loaded)
	}
	found := false
	for _, p := range providers {
		if p.ID == "rel-prov" {
			found = true
		}
	}
	if !found {
		t.Fatalf("rel-prov not discovered: %+v", providers)
	}
}
