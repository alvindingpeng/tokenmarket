package migrate

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestMigration047GroupItemChannelModelDedup(t *testing.T) {
	conn, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "migrate047.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := conn.AutoMigrate(&model.Channel{}, &model.ChannelKey{}, &model.ChannelModel{}, &model.ChannelGrant{}, &model.Group{}, &model.GroupItem{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}

	ch := model.Channel{ChannelConfig: model.ChannelConfig{Name: "c1", Enabled: true}}
	if err := conn.Create(&ch).Error; err != nil {
		t.Fatal(err)
	}
	k1 := model.ChannelKey{ChannelID: ch.ID, ChannelKeyConfig: model.ChannelKeyConfig{Name: "k1", Key: "s1", Enabled: true}}
	k2 := model.ChannelKey{ChannelID: ch.ID, ChannelKeyConfig: model.ChannelKeyConfig{Name: "k2", Key: "s2", Enabled: true}}
	if err := conn.Create(&k1).Error; err != nil {
		t.Fatal(err)
	}
	if err := conn.Create(&k2).Error; err != nil {
		t.Fatal(err)
	}
	cm1 := model.ChannelModel{ChannelID: ch.ID, Name: "gpt-4o", Listed: true}
	cm2 := model.ChannelModel{ChannelID: ch.ID, Name: "claude-sonnet", Listed: true}
	if err := conn.Create(&cm1).Error; err != nil {
		t.Fatal(err)
	}
	if err := conn.Create(&cm2).Error; err != nil {
		t.Fatal(err)
	}
	g1 := model.ChannelGrant{ChannelModelID: cm1.ID, ChannelKeyID: k1.ID, Protocols: model.ProtocolOpenAIChatCompletion}
	g2 := model.ChannelGrant{ChannelModelID: cm1.ID, ChannelKeyID: k2.ID, Protocols: model.ProtocolOpenAIChatCompletion}
	g3 := model.ChannelGrant{ChannelModelID: cm2.ID, ChannelKeyID: k1.ID, Protocols: model.ProtocolAnthropicMessage}
	g4 := model.ChannelGrant{ChannelModelID: cm2.ID, ChannelKeyID: k2.ID, Protocols: model.ProtocolAnthropicMessage}
	for _, g := range []*model.ChannelGrant{&g1, &g2, &g3, &g4} {
		if err := conn.Create(g).Error; err != nil {
			t.Fatal(err)
		}
	}

	grp := model.Group{UserID: 1, Name: "dup-group", Mode: model.GroupModeManual}
	if err := conn.Create(&grp).Error; err != nil {
		t.Fatal(err)
	}
	// Item 1 (non-canonical grant g2, prio 1), Item 2 (canonical grant g1, prio 2), Item 3 (non-canonical g4, prio 3)
	it1 := model.GroupItem{GroupID: grp.ID, ChannelGrantID: g2.ID, Priority: 1}
	it2 := model.GroupItem{GroupID: grp.ID, ChannelGrantID: g1.ID, Priority: 2}
	it3 := model.GroupItem{GroupID: grp.ID, ChannelGrantID: g4.ID, Priority: 3}
	for _, it := range []*model.GroupItem{&it1, &it2, &it3} {
		if err := conn.Create(it).Error; err != nil {
			t.Fatal(err)
		}
	}
	cfg := model.DefaultGroupRelayConfigForMode(model.GroupModeManual)
	cfg.CanaryItemID = it2.ID
	cfg.StandbyGrantID = g4.ID
	cfg.AutoContextOverrides = map[string]int{fmt.Sprint(g4.ID): 64000}
	if err := conn.Model(&model.Group{}).Where("id = ?", grp.ID).
		Select("active_item_id", "relay_config").
		Updates(&model.Group{ActiveItemID: it2.ID, RelayConfig: cfg}).Error; err != nil {
		t.Fatal(err)
	}

	if err := Migration047_GroupItemChannelModelDedup(conn); err != nil {
		t.Fatalf("migrate 047: %v", err)
	}

	var remaining []model.GroupItem
	if err := conn.Where("group_id = ?", grp.ID).Order("priority ASC, id ASC").Find(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 2 {
		t.Fatalf("want 2 deduplicated items, got %d: %+v", len(remaining), remaining)
	}
	if remaining[0].ID != it1.ID || remaining[0].ChannelGrantID != g1.ID {
		t.Fatalf("first item should keep it1 and normalize to g1 (%d), got %+v", g1.ID, remaining[0])
	}
	if remaining[1].ID != it3.ID || remaining[1].ChannelGrantID != g3.ID {
		t.Fatalf("second item should keep it3 and normalize to g3 (%d), got %+v", g3.ID, remaining[1])
	}

	var refreshed model.Group
	if err := conn.First(&refreshed, grp.ID).Error; err != nil {
		t.Fatal(err)
	}
	if refreshed.ActiveItemID != it1.ID {
		t.Fatalf("active_item_id want %d, got %d", it1.ID, refreshed.ActiveItemID)
	}
	if refreshed.RelayConfig.CanaryItemID != it1.ID {
		t.Fatalf("canary_item_id want %d, got %d", it1.ID, refreshed.RelayConfig.CanaryItemID)
	}
	if refreshed.RelayConfig.StandbyGrantID != g3.ID {
		t.Fatalf("standby_grant_id want %d, got %d", g3.ID, refreshed.RelayConfig.StandbyGrantID)
	}
	if refreshed.RelayConfig.AutoContextOverrides[fmt.Sprint(g3.ID)] != 64000 {
		t.Fatalf("auto_context_overrides not remapped to canonical grant g3 (%d): %+v", g3.ID, refreshed.RelayConfig.AutoContextOverrides)
	}

	// Idempotent rerun
	if err := Migration047_GroupItemChannelModelDedup(conn); err != nil {
		t.Fatalf("rerun migrate 047: %v", err)
	}
	var count int64
	if err := conn.Model(&model.GroupItem{}).Where("group_id = ?", grp.ID).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("idempotent rerun changed count to %d", count)
	}
}
