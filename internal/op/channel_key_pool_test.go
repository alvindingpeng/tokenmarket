package op

import (
	"context"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
)

// TestChannelModelMultiKeyPoolAndRebind verifies the end-to-end channel-model pooling contract:
// 1. Multiple keys granted to the same (channel, model) emit 1 ChannelGrantCandidate and 1 MarketChannel.
// 2. GroupCreate / GroupUpdate / GroupAddItems deduplicate duplicate grants under the same ChannelModelID.
// 3. Disabling canonical key-1 while key-2 stays enabled keeps the channel-model available.
// 4. Deleting key-1 while key-2 remains granted rebinds group_items.channel_grant_id & StandbyGrantID
//    to key-2's grant instead of cascade-deleting the group member or clearing active_item_id.
func TestChannelModelMultiKeyPoolAndRebind(t *testing.T) {
	cacheIsolationTestDB(t)
	ctx := context.Background()
	admin := model.Scope{ID: 1, Role: model.RoleAdmin}

	if err := db.GetDB().Create(&model.User{Username: "owner", Role: model.RoleAdmin, Status: model.StatusActive}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.GetDB().Create(&model.User{Username: "buyer", Role: model.RoleUser, Status: model.StatusActive}).Error; err != nil {
		t.Fatal(err)
	}
	if err := userRefreshCache(ctx); err != nil {
		t.Fatal(err)
	}
	buyer := model.Scope{ID: 2, Role: model.RoleUser}

	created, err := ChannelCreate(&model.ChannelDetail{
		ChannelConfig: model.ChannelConfig{
			Name:    "pooled-ch",
			Dialect: model.DialectGeneric,
			Enabled: true,
			BaseURL: "https://upstream.example.com",
		},
		Keys: []model.ChannelKeyConfig{
			{Name: "k1", Key: "sk-1", Enabled: true, Priority: 1},
			{Name: "k2", Key: "sk-2", Enabled: true, Priority: 2},
			{Name: "k3", Key: "sk-3", Enabled: true, Priority: 3},
		},
		Models: []string{"gpt-4o"},
		Grants: []model.ChannelGrantConfig{
			{ModelName: "gpt-4o", KeyName: "k1", Protocols: model.ProtocolOpenAIChatCompletion},
			{ModelName: "gpt-4o", KeyName: "k2", Protocols: model.ProtocolOpenAIResponse},
			{ModelName: "gpt-4o", KeyName: "k3", Protocols: model.ProtocolOpenAIChatCompletion},
		},
	}, admin, ctx)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	if err := ChannelModelListingUpdate(created.ID, []ChannelModelListing{
		{Name: "gpt-4o", Listed: true, SupplyPrice: model.LLMPrice{Input: 2, Output: 6}},
	}, admin, ctx); err != nil {
		t.Fatalf("list model: %v", err)
	}
	if _, err := ChannelPublish(created.ID, true, admin, ctx); err != nil {
		t.Fatalf("publish channel: %v", err)
	}

	// Collect all 3 grant IDs for the single channel model.
	var grants []model.ChannelGrant
	if err := db.GetDB().Order("id ASC").Find(&grants).Error; err != nil {
		t.Fatal(err)
	}
	if len(grants) != 3 {
		t.Fatalf("want 3 grants in DB, got %d", len(grants))
	}

	// 1. ChannelGrantCandidates & MarketCatalog must emit 1 pooled entry with 3 keys and union protocols.
	candidates := ChannelGrantCandidates(buyer)
	if len(candidates) != 1 {
		t.Fatalf("want 1 pooled candidate, got %d: %+v", len(candidates), candidates)
	}
	cand := candidates[0]
	if cand.KeyCount != 3 || cand.AvailableKeyCount != 3 || !cand.Available {
		t.Fatalf("unexpected pool counts: %+v", cand)
	}
	if cand.Protocols != (model.ProtocolOpenAIChatCompletion | model.ProtocolOpenAIResponse) {
		t.Fatalf("want union protocols %d, got %d", model.ProtocolOpenAIChatCompletion|model.ProtocolOpenAIResponse, cand.Protocols)
	}
	catalog := MarketCatalog(buyer)
	if len(catalog) != 1 || len(catalog[0].Channels) != 1 {
		t.Fatalf("want 1 market channel, got %+v", catalog)
	}
	if catalog[0].Channels[0].KeyCount != 3 || !catalog[0].Channels[0].Available {
		t.Fatalf("unexpected market channel pool: %+v", catalog[0].Channels[0])
	}

	// 2. GroupCreate with duplicate grants of the same ChannelModelID collapses to 1 item normalized to canonical grant[0].
	grp, err := GroupCreate(&model.GroupCreateRequest{
		Name: "gpt-4o",
		Mode: model.GroupModeManual,
		Items: []model.GroupItemInput{
			{ChannelGrantID: grants[1].ID},
			{ChannelGrantID: grants[2].ID},
		},
	}, buyer, ctx)
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	if len(grp.Items) != 1 || grp.Items[0].ChannelGrantID != grants[0].ID || grp.Items[0].KeyCount != 3 {
		t.Fatalf("expected 1 canonical item normalized to %d, got %+v", grants[0].ID, grp.Items)
	}

	// 2b. GroupAddItems with another key's grant of the same ChannelModelID must skip cleanly.
	addRes, err := GroupAddItems(&model.GroupAddItemsRequest{
		GroupIDs:        []int{grp.ID},
		ChannelGrantIDs: []int{grants[2].ID},
	}, buyer, ctx)
	if err != nil {
		t.Fatalf("group add items: %v", err)
	}
	if len(addRes[0].Added) != 0 || len(addRes[0].Skipped) != 1 {
		t.Fatalf("expected duplicate model grant to be skipped, got %+v", addRes[0])
	}

	// Market InGroups must still recognize membership even though GroupCreate submitted grants[1] normalized to grants[0].
	catalog = MarketCatalog(buyer)
	if len(catalog[0].InGroups) != 1 || catalog[0].InGroups[0] != grp.ID {
		t.Fatalf("expected market InGroups [%d], got %v", grp.ID, catalog[0].InGroups)
	}

	// 3. Disable canonical key k1: pool stays available (2/3 keys), and ChannelGrantForRouting succeeds.
	detail, err := ChannelDetailGet(created.ID, admin)
	if err != nil {
		t.Fatal(err)
	}
	detail.Keys[0].Enabled = false
	if _, err := ChannelUpdate(&detail, admin, ctx); err != nil {
		t.Fatalf("disable k1: %v", err)
	}
	candidates = ChannelGrantCandidates(buyer)
	if !candidates[0].Available || candidates[0].KeyCount != 3 || candidates[0].AvailableKeyCount != 2 {
		t.Fatalf("pool should stay available with 2/3 keys after disabling k1: %+v", candidates[0])
	}
	if _, err := ChannelGrantForRouting(grp.Items[0].ChannelGrantID); err != nil {
		t.Fatalf("ChannelGrantForRouting must succeed while k2/k3 remain enabled: %v", err)
	}

	// 4. Delete k1 completely while k2 & k3 remain: group_item must be rebound to k2's grant (not deleted!)
	// and active_item_id must remain intact.
	oldItemID := grp.Items[0].ID
	detail, err = ChannelDetailGet(created.ID, admin)
	if err != nil {
		t.Fatal(err)
	}
	detail.Keys = detail.Keys[1:] // remove k1
	var keptGrants []model.ChannelGrantConfig
	for _, g := range detail.Grants {
		if g.KeyName != "k1" {
			keptGrants = append(keptGrants, g)
		}
	}
	detail.Grants = keptGrants
	if _, err := ChannelUpdate(&detail, admin, ctx); err != nil {
		t.Fatalf("delete k1: %v", err)
	}

	refreshed, err := GroupGet(grp.ID, buyer)
	if err != nil {
		t.Fatalf("group get after key deletion: %v", err)
	}
	if len(refreshed.Items) != 1 {
		t.Fatalf("expected group item to survive k1 deletion via rebind, got %+v", refreshed.Items)
	}
	if refreshed.Items[0].ID != oldItemID {
		t.Fatalf("expected group item ID %d preserved, got %d", oldItemID, refreshed.Items[0].ID)
	}
	if refreshed.Items[0].ChannelGrantID != grants[1].ID {
		t.Fatalf("expected rebound ChannelGrantID=%d (k2), got %d", grants[1].ID, refreshed.Items[0].ChannelGrantID)
	}
	if refreshed.ActiveItemID != oldItemID {
		t.Fatalf("expected active_item_id=%d preserved after rebind, got %d", oldItemID, refreshed.ActiveItemID)
	}
}
