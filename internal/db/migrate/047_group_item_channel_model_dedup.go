package migrate

import (
	"fmt"
	"strconv"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/charmbracelet/log"
	"gorm.io/gorm"
)

func init() {
	RegisterAfterAutoMigration(Migration{Version: 47, Up: Migration047_GroupItemChannelModelDedup})
}

// Migration047_GroupItemChannelModelDedup collapses duplicate (group_id, channel_model_id) entries
// in group_items to one canonical representative grant per channel-model, remapping active_item_id,
// canary_item_id, standby_grant_id, and auto_context_overrides so routing and selection stay intact.
func Migration047_GroupItemChannelModelDedup(conn *gorm.DB) error {
	if conn == nil {
		return fmt.Errorf("db is nil")
	}
	if !conn.Migrator().HasTable("group_items") ||
		!conn.Migrator().HasTable("groups") ||
		!conn.Migrator().HasTable("channel_grants") {
		return nil
	}

	return conn.Transaction(func(tx *gorm.DB) error {
		var grants []model.ChannelGrant
		if err := tx.Select("id, channel_model_id").Order("id ASC").Find(&grants).Error; err != nil {
			return fmt.Errorf("load channel grants: %w", err)
		}
		if len(grants) == 0 {
			return nil
		}
		canonicalByModel := make(map[int]int, len(grants))
		modelByGrant := make(map[int]int, len(grants))
		for _, g := range grants {
			modelByGrant[g.ID] = g.ChannelModelID
			if _, ok := canonicalByModel[g.ChannelModelID]; !ok {
				canonicalByModel[g.ChannelModelID] = g.ID
			}
		}

		var items []model.GroupItem
		if err := tx.Order("group_id ASC, priority ASC, id ASC").Find(&items).Error; err != nil {
			return fmt.Errorf("load group items: %w", err)
		}
		if len(items) == 0 {
			return nil
		}

		type groupModelKey struct {
			groupID int
			modelID int
		}
		type pendingNorm struct {
			itemID  int
			grantID int
		}
		keeperByGroupModel := make(map[groupModelKey]model.GroupItem, len(items))
		itemRemap := make(map[int]int)
		grantRemapByGroup := make(map[int]map[int]int)
		var duplicateIDs []int
		var pendingNorms []pendingNorm

		for _, item := range items {
			modelID := modelByGrant[item.ChannelGrantID]
			if modelID == 0 {
				continue
			}
			canonicalGrantID := canonicalByModel[modelID]
			key := groupModelKey{groupID: item.GroupID, modelID: modelID}
			if keeper, exists := keeperByGroupModel[key]; exists {
				duplicateIDs = append(duplicateIDs, item.ID)
				itemRemap[item.ID] = keeper.ID
				if item.ChannelGrantID != keeper.ChannelGrantID {
					if grantRemapByGroup[item.GroupID] == nil {
						grantRemapByGroup[item.GroupID] = make(map[int]int)
					}
					grantRemapByGroup[item.GroupID][item.ChannelGrantID] = keeper.ChannelGrantID
				}
				continue
			}
			if canonicalGrantID != 0 && item.ChannelGrantID != canonicalGrantID {
				oldGrantID := item.ChannelGrantID
				item.ChannelGrantID = canonicalGrantID
				pendingNorms = append(pendingNorms, pendingNorm{itemID: item.ID, grantID: canonicalGrantID})
				if grantRemapByGroup[item.GroupID] == nil {
					grantRemapByGroup[item.GroupID] = make(map[int]int)
				}
				grantRemapByGroup[item.GroupID][oldGrantID] = canonicalGrantID
			}
			keeperByGroupModel[key] = item
		}

		if len(itemRemap) > 0 || len(grantRemapByGroup) > 0 {
			var groups []model.Group
			if err := tx.Find(&groups).Error; err != nil {
				return fmt.Errorf("load groups: %w", err)
			}
			for _, group := range groups {
				if newActive, ok := itemRemap[group.ActiveItemID]; ok && newActive != group.ActiveItemID {
					if err := tx.Model(&model.Group{}).Where("id = ?", group.ID).
						Update("active_item_id", newActive).Error; err != nil {
						return fmt.Errorf("repoint group %d active_item_id: %w", group.ID, err)
					}
				}
				cfg := group.RelayConfig
				cfgChanged := false
				if newCanary, ok := itemRemap[cfg.CanaryItemID]; ok && newCanary != cfg.CanaryItemID {
					cfg.CanaryItemID = newCanary
					cfgChanged = true
				}
				if gRemap := grantRemapByGroup[group.ID]; len(gRemap) > 0 {
					if newStandby, ok := gRemap[cfg.StandbyGrantID]; ok && newStandby != cfg.StandbyGrantID {
						cfg.StandbyGrantID = newStandby
						cfgChanged = true
					}
					for oldGrantID, newGrantID := range gRemap {
						oldKey := strconv.Itoa(oldGrantID)
						if limit, ok := cfg.AutoContextOverrides[oldKey]; ok {
							delete(cfg.AutoContextOverrides, oldKey)
							newKey := strconv.Itoa(newGrantID)
							if _, hasNew := cfg.AutoContextOverrides[newKey]; !hasNew {
								cfg.AutoContextOverrides[newKey] = limit
							}
							cfgChanged = true
						}
					}
				}
				if cfgChanged {
					if err := tx.Model(&model.Group{}).Where("id = ?", group.ID).
						Select("relay_config").Updates(&model.Group{ID: group.ID, RelayConfig: cfg}).Error; err != nil {
						return fmt.Errorf("update group %d relay_config: %w", group.ID, err)
					}
				}
			}
		}

		// Delete duplicate rows BEFORE normalizing keeper channel_grant_id to avoid idx_group_grant conflicts.
		if len(duplicateIDs) > 0 {
			if err := tx.Delete(&model.GroupItem{}, duplicateIDs).Error; err != nil {
				return fmt.Errorf("delete duplicate group items: %w", err)
			}
		}
		for _, norm := range pendingNorms {
			if err := tx.Model(&model.GroupItem{}).Where("id = ?", norm.itemID).
				Update("channel_grant_id", norm.grantID).Error; err != nil {
				return fmt.Errorf("normalize group item %d grant: %w", norm.itemID, err)
			}
		}

		if len(duplicateIDs) > 0 || len(pendingNorms) > 0 {
			log.Infof("migrate 47: deduplicated %d group items and normalized %d canonical grants", len(duplicateIDs), len(pendingNorms))
		}
		return nil
	})
}
