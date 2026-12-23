package pluginhost

import (
	"strings"
	"testing"
)

func TestParseTaggedBytesAndMerge(t *testing.T) {
	hugeIcon := "data:image/png;base64," + strings.Repeat("A", maxInlineIconBytes+100)
	taggedJSON := `{
		"version": 1,
		"plugins": [
			{
				"spec": "github:alice/magpie-demo-provider",
				"package": "magpie-demo-provider",
				"name": "Demo Provider",
				"repo": "alice/magpie-demo-provider",
				"url": "https://github.com/alice/magpie-demo-provider",
				"ownerAvatar": "https://avatars.githubusercontent.com/u/1?v=4",
				"description": "Cloud provider demo",
				"stars": 120,
				"icon": "` + hugeIcon + `",
				"kind": ""
			},
			{
				"spec": "github:bob/magpie-agent-only",
				"name": "Agent Only",
				"kind": "agent",
				"stars": 999
			},
			{
				"spec": "github:carol/magpie-doubao-work-auth",
				"name": "Doubao Desktop",
				"description": "操作豆包桌面客户端",
				"kind": "",
				"stars": 500
			},
			{
				"spec": "magpie-top-star",
				"name": "Top Star",
				"repo": "dave/magpie-top-star",
				"stars": 300,
				"kind": ""
			}
		]
	}`

	discover, err := parseTaggedBytes([]byte(taggedJSON))
	if err != nil {
		t.Fatalf("parseTaggedBytes: %v", err)
	}
	if len(discover) != 2 {
		t.Fatalf("got %d discover providers, want 2 (agent and desktop_only must be excluded)", len(discover))
	}
	if discover[0].Icon != "https://avatars.githubusercontent.com/u/1?v=4" {
		t.Fatalf("oversized inline icon should fall back to ownerAvatar, got %q", discover[0].Icon)
	}

	official := []MarketListing{
		{Package: "magpie-top-star", Name: "Official Top Star", CatalogTier: "official", CloudSupport: CloudSupportNative},
	}
	merged := mergeMarketListings(official, discover)
	if len(merged) != 2 {
		t.Fatalf("merged count = %d, want 2 (duplicate package must be deduplicated)", len(merged))
	}
	if merged[0].CatalogTier != "official" || merged[0].Package != "magpie-top-star" {
		t.Fatalf("official curated plugin should stay first, got %+v", merged[0])
	}
	if merged[1].CatalogTier != "discover" || merged[1].Stars != 120 {
		t.Fatalf("discover plugin should follow with stars preserved, got %+v", merged[1])
	}
}
