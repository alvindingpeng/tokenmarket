package op

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
)

func setupChannelGroupTestDB(t *testing.T) {
	t.Helper()
	resetProcessCaches()
	path := filepath.Join(t.TempDir(), "test.db")
	if err := db.InitDB("sqlite", path, false); err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := InitCache(); err != nil {
		t.Fatalf("InitCache failed: %v", err)
	}
}

func TestChannelGroupCRUDAndManyToMany(t *testing.T) {
	setupChannelGroupTestDB(t)
	ctx := context.Background()
	admin := model.Scope{ID: 1, Role: model.RoleAdmin}
	other := model.Scope{ID: 2, Role: model.RoleReseller}

	ch1 := model.Channel{UserID: 1, ChannelConfig: model.ChannelConfig{Name: "free-1", BaseURL: "https://a.example", Enabled: true}}
	ch2 := model.Channel{UserID: 1, ChannelConfig: model.ChannelConfig{Name: "free-2", BaseURL: "https://b.example", Enabled: true}}
	if err := db.GetDB().Create(&ch1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.GetDB().Create(&ch2).Error; err != nil {
		t.Fatal(err)
	}
	if err := channelRefreshCache(ctx); err != nil {
		t.Fatal(err)
	}

	gFree, err := ChannelGroupCreate(&model.ChannelGroup{
		Name:   "公益站",
		Color:  "#10b981",
		Policy: model.ChannelGroupPolicy{DefaultFillPrice: model.AutoAddFillPriceMin},
	}, []int{ch1.ID, ch2.ID}, admin, ctx)
	if err != nil {
		t.Fatalf("create free group failed: %v", err)
	}
	gSub, err := ChannelGroupCreate(&model.ChannelGroup{
		Name: "订阅池",
	}, []int{ch1.ID}, admin, ctx)
	if err != nil {
		t.Fatalf("create sub group failed: %v", err)
	}

	// Many-to-many membership check
	ch1Groups := ChannelGroupIDsOfChannel(ch1.ID)
	if !slices.Contains(ch1Groups, gFree.ID) || !slices.Contains(ch1Groups, gSub.ID) {
		t.Fatalf("expected ch1 in both groups, got %v", ch1Groups)
	}
	// Ownership isolation
	if got := ChannelGroupList(other); len(got) != 0 {
		t.Fatalf("other user should see 0 groups, got %d", len(got))
	}
	if _, err := ChannelGroupGet(gFree.ID, other); err == nil {
		t.Fatalf("other user must not access admin group")
	}

	// Deleting a group must never delete channels
	if err := ChannelGroupDelete(gSub.ID, admin, ctx); err != nil {
		t.Fatalf("delete group failed: %v", err)
	}
	if _, err := ChannelGet(ch1.ID); err != nil {
		t.Fatalf("channel should still exist after deleting group: %v", err)
	}
	if got := ChannelGroupIDsOfChannel(ch1.ID); !slices.Equal(got, []int{gFree.ID}) {
		t.Fatalf("expected ch1 only in free group, got %v", got)
	}

	// Backup roundtrip preserves channel_groups and channel_group_members
	dump, err := DBExportAll(ctx)
	if err != nil {
		t.Fatalf("DBExportAll failed: %v", err)
	}
	if len(dump.ChannelGroups) != 1 || len(dump.ChannelGroupMembers) != 2 {
		t.Fatalf("unexpected dump counts: groups=%d members=%d", len(dump.ChannelGroups), len(dump.ChannelGroupMembers))
	}
}

func TestAutoAddFilterChannelGroupsAndModeOn(t *testing.T) {
	f := AutoAddFilter{
		Mode:            model.AutoAddRuleModeOn,
		ChannelGroupIDs: []int{10},
	}
	if ok, _ := f.AllowForChannel("claude-sonnet-4", []int{20}); ok {
		t.Fatalf("expected mode=on with channel group whitelist to still reject non-member channel")
	}
	if ok, _ := f.AllowForChannel("claude-sonnet-4", []int{10, 20}); !ok {
		t.Fatalf("expected mode=on with channel group whitelist to allow member channel")
	}

	fExcl := AutoAddFilter{
		Mode:                   model.AutoAddRuleModeOn,
		ExcludeChannelGroupIDs: []int{99},
	}
	if ok, _ := fExcl.AllowForChannel("gpt-5", []int{99}); ok {
		t.Fatalf("expected excluded channel group to reject even when mode=on")
	}
}

func TestFillSupplyPriceMinDoesNotOverwriteManual(t *testing.T) {
	setupChannelGroupTestDB(t)
	ch := model.Channel{UserID: 1, ChannelConfig: model.ChannelConfig{Name: "c1", BaseURL: "https://x.example", Enabled: true}}
	db.GetDB().Create(&ch)
	mZero := model.ChannelModel{ChannelID: ch.ID, Name: "m-zero"}
	mManual := model.ChannelModel{ChannelID: ch.ID, Name: "m-manual", SupplyPrice: model.LLMPrice{Input: 1.5, Output: 3.0}}
	db.GetDB().Create(&mZero)
	db.GetDB().Create(&mManual)

	if err := fillSupplyPriceMin(db.GetDB(), ch.ID, []string{"m-zero", "m-manual"}); err != nil {
		t.Fatalf("fillSupplyPriceMin failed: %v", err)
	}
	var gotZero, gotManual model.ChannelModel
	db.GetDB().First(&gotZero, mZero.ID)
	db.GetDB().First(&gotManual, mManual.ID)
	if gotZero.SupplyPrice.Input != minAutoFillPrice || gotZero.SupplyPrice.Output != minAutoFillPrice {
		t.Fatalf("expected min price %v, got %+v", minAutoFillPrice, gotZero.SupplyPrice)
	}
	if gotManual.SupplyPrice.Input != 1.5 || gotManual.SupplyPrice.Output != 3.0 {
		t.Fatalf("manual price must not be overwritten, got %+v", gotManual.SupplyPrice)
	}
}

func TestAutoAddScopeQueryChannelGroups(t *testing.T) {
	setupChannelGroupTestDB(t)
	ctx := context.Background()
	admin := model.Scope{ID: 1, Role: model.RoleAdmin}

	ch1 := model.Channel{UserID: 1, ReviewStatus: model.ChannelReviewApproved, TrustLevel: model.ChannelTrustTrusted, ChannelConfig: model.ChannelConfig{Name: "in-group", BaseURL: "https://1.example", Enabled: true, ModelAutoAdd: true}}
	ch2 := model.Channel{UserID: 1, ReviewStatus: model.ChannelReviewApproved, TrustLevel: model.ChannelTrustTrusted, ChannelConfig: model.ChannelConfig{Name: "outside", BaseURL: "https://2.example", Enabled: true, ModelAutoAdd: true}}
	db.GetDB().Create(&ch1)
	db.GetDB().Create(&ch2)
	_ = channelRefreshCache(ctx)

	g, err := ChannelGroupCreate(&model.ChannelGroup{Name: "free"}, []int{ch1.ID}, admin, ctx)
	if err != nil {
		t.Fatal(err)
	}
	settingCache.Set(model.SettingKeyAutoAddChannelGroups, model.FormatPositiveIntCSV([]int{g.ID}))
	t.Cleanup(func() { settingCache.Del(model.SettingKeyAutoAddChannelGroups) })

	var found []model.Channel
	if err := autoAddScopeQuery(ctx).Find(&found).Error; err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].ID != ch1.ID {
		t.Fatalf("expected only ch1 in autoAddScopeQuery, got %+v", found)
	}
}

func TestGroupAutoSyncFromChannelGroup(t *testing.T) {
	setupChannelGroupTestDB(t)
	ctx := context.Background()
	admin := model.Scope{ID: 1, Role: model.RoleAdmin}

	ch := model.Channel{
		UserID:       1,
		ReviewStatus: model.ChannelReviewApproved,
		TrustLevel:   model.ChannelTrustTrusted,
		Shared:       true,
		ShareCode:    "1001",
		ChannelConfig: model.ChannelConfig{
			Name:    "free-site",
			BaseURL: "https://free.example",
			Enabled: true,
		},
	}
	db.GetDB().Create(&ch)
	ck := model.ChannelKey{ChannelID: ch.ID, ChannelKeyConfig: model.ChannelKeyConfig{Name: "k1", Key: "sk-test", Enabled: true}}
	db.GetDB().Create(&ck)
	cm := model.ChannelModel{ChannelID: ch.ID, Name: "claude-sonnet-4", Listed: true, SupplyPrice: model.LLMPrice{Input: 0.000001, Output: 0.000001}}
	db.GetDB().Create(&cm)
	cg := model.ChannelGrant{ChannelModelID: cm.ID, ChannelKeyID: ck.ID, Protocols: model.ProtocolOpenAIChatCompletion}
	db.GetDB().Create(&cg)

	_ = channelRefreshCache(ctx)
	_ = groupRefreshCache(ctx)

	chGroup, err := ChannelGroupCreate(&model.ChannelGroup{Name: "公益站"}, []int{ch.ID}, admin, ctx)
	if err != nil {
		t.Fatal(err)
	}
	mode := model.GroupModeFailover
	mGroup, err := GroupCreate(&model.GroupCreateRequest{
		Name: "claude-sonnet-4",
		Mode: mode,
		RelayConfig: model.GroupRelayConfig{
			AutoSyncChannelGroupIDs: []int{chGroup.ID},
		},
	}, admin, ctx)
	if err != nil {
		t.Fatalf("GroupCreate failed: %v", err)
	}
	if len(mGroup.Items) != 1 || mGroup.Items[0].ChannelGrantID != cg.ID {
		t.Fatalf("expected auto-synced grant %d, got %+v", cg.ID, mGroup.Items)
	}
	// Running sync again must be idempotent (no duplicate)
	added, err := GroupAutoSyncByGroupID(ctx, mGroup.ID, admin)
	if err != nil || added != 0 {
		t.Fatalf("expected 0 duplicate additions, got added=%d err=%v", added, err)
	}
}
