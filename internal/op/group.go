package op

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/utils/cache"
	"gorm.io/gorm"
)

var (
	groupCache     = cache.New[int, model.Group](16) // 按主键保存完整分组配置。
	groupNameIndex = cache.New[string, int](16)      // 归属+客户端模型名对应的分组主键; 分组名按归属唯一, 跨用户可重名。
)

var ErrContextOverrideConflict = errors.New("group member or context override changed")

func GroupSaveContextOverride(ctx context.Context, scope model.Scope, groupID, grantID, expected, limit int) (*model.Group, error) {
	if !scope.IsAdmin() || limit <= 0 || expected < 0 {
		return nil, ErrContextOverrideConflict
	}
	key := strconv.Itoa(grantID)
	var group model.Group
	username := ""
	if user, err := UserGetByID(scope.ID); err == nil {
		username = user.Username
	}
	err := db.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := db.AcquireWriteLock(tx); err != nil {
			return err
		}
		if err := tx.Preload("Items").First(&group, groupID).Error; err != nil {
			return err
		}
		if group.UserID != scope.ID || group.Mode != model.GroupModeScore || group.RelayConfig.AutoRouting == "" ||
			!slices.ContainsFunc(group.Items, func(item model.GroupItem) bool { return item.ChannelGrantID == grantID }) {
			return ErrContextOverrideConflict
		}
		current := group.RelayConfig.AutoContextOverrides[key]
		if current != expected {
			return ErrContextOverrideConflict
		}
		if current == limit {
			return nil
		}
		if group.RelayConfig.AutoContextOverrides == nil {
			group.RelayConfig.AutoContextOverrides = make(map[string]int)
		}
		group.RelayConfig.AutoContextOverrides[key] = limit
		if err := tx.Model(&group).Select("relay_config").Updates(&group).Error; err != nil {
			return err
		}
		return tx.Create(&model.AuditLog{
			UserID: scope.ID, Username: username, Action: "group.context-override",
			Target: fmt.Sprintf("group#%d grant#%d", groupID, grantID),
			Detail: fmt.Sprintf("%d -> %d tokens", current, limit),
		}).Error
	})
	if err != nil {
		return nil, err
	}
	sortGroupItems(group.Items)
	groupCache.Set(group.ID, group)
	snapshot := groupSnapshot(group, scope)
	return &snapshot, nil
}

// groupIndexKey 分组名索引键: 分组名在归属内唯一, 解析必须带归属。
func groupIndexKey(userID uint, name string) string {
	return fmt.Sprintf("%d:%s", userID, name)
}

// GroupList 返回缓存中的全部分组, 成员已补齐界面展示所需的名称与可用性, 按名称定序。
// 不含实时路由状态: 路由状态由 Relay 持有, 而 Relay 依赖本包, 故由处理器在返回前补齐。
// 定序是为 API Key 面板的模型选择器: 那里没有排序开关, 而缓存遍历顺序随机;
// 分组页自带升降序开关, 会按开关重排, 不依赖此顺序。
func GroupList(scope model.Scope) []model.Group {
	groups := make([]model.Group, 0, groupCache.Len())
	for _, group := range groupCache.GetAll() {
		// 归属过滤: 严格按用户隔离, 管理员也只看自有分组(分组不跨用户共享)。
		if group.UserID != scope.ID {
			continue
		}
		groups = append(groups, groupSnapshot(group, scope))
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Name != groups[j].Name {
			return groups[i].Name < groups[j].Name
		}
		return groups[i].ID < groups[j].ID
	})
	return groups
}

// GroupGet 返回指定分组的读取副本, 成员已补齐界面展示所需的名称与可用性。
// 不含实时路由状态: 与 GroupList 同理, 由处理器在返回前补齐。
func GroupGet(id int, scope model.Scope) (model.Group, error) {
	group, ok := groupCache.Get(id)
	if !ok || group.UserID != scope.ID {
		return model.Group{}, fmt.Errorf("group not found")
	}
	return groupSnapshot(group, scope), nil
}

// GroupOwnerID 返回分组归属用户, 供事件流按访问者过滤; 分组不存在时 exists 为假。
func GroupOwnerID(id int) (uint, bool) {
	group, ok := groupCache.Get(id)
	if !ok {
		return 0, false
	}
	return group.UserID, true
}

// GroupListModel 返回缓存中的全部分组模型名, 按名称定序。
// 两个消费方都不提供排序开关: /v1/models 由第三方客户端直接展示, API Key 面板按返回顺序列出可用模型,
// 而缓存遍历顺序随机, 故顺序须由此处定稿。
func GroupListModel(scope model.Scope) []string {
	models := make([]string, 0, groupCache.Len())
	for _, group := range groupCache.GetAll() {
		if group.UserID != scope.ID {
			continue
		}
		models = append(models, group.Name)
	}
	sort.Strings(models)
	return models
}

// GroupGetByName 返回客户端模型名称对应的分组配置, 供转发选路使用。
// 渠道或凭据被禁用及授权两侧缺失的成员不参与选路, 重新可用后会在下一轮读取时自动恢复。
func GroupGetByName(name string, ownerID uint) (model.Group, error) {
	groupID, ok := groupNameIndex.Get(groupIndexKey(ownerID, name))
	if !ok {
		return model.Group{}, fmt.Errorf("group not found")
	}
	group, ok := groupCache.Get(groupID)
	if !ok {
		return model.Group{}, fmt.Errorf("group not found")
	}
	// 转发视图: 只要可用成员与归属, 展示字段按归属者口径补齐。
	group = groupSnapshot(group, model.Scope{ID: ownerID, Role: model.RoleUser})
	group.Items = slices.DeleteFunc(group.Items, func(item model.GroupItem) bool { return !item.Available })
	return group, nil
}

// canonicalGrantOf resolves grantID to the canonical grant ID for its ChannelModelID.
func canonicalGrantOf(grantID int) (canonicalID int, modelID int, ok bool) {
	grant, ok := channelGrantCache.Get(grantID)
	if !ok {
		return 0, 0, false
	}
	if pool, poolOK := channelModelPoolOf(grant.ChannelModelID); poolOK {
		return pool.CanonicalGrant.ID, grant.ChannelModelID, true
	}
	return grant.ID, grant.ChannelModelID, true
}

// GroupCreate 创建分组及其成员并刷新缓存, 返回创建后的分组。
// 成员的提交顺序即优先级顺序, 同一 (渠道, 模型) 只保留一条规范成员。
func GroupCreate(req *model.GroupCreateRequest, scope model.Scope, ctx context.Context) (*model.Group, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, fmt.Errorf("group name is required")
	}
	group := model.Group{
		UserID:      scope.ID,
		Name:        name,
		Mode:        req.Mode,
		RelayConfig: req.RelayConfig,
		Items:       make([]model.GroupItem, 0, len(req.Items)),
	}
	if group.Mode == "" {
		group.Mode = model.GroupModeManual
	}
	model.NormalizeGroupRelayConfigForMode(&group.RelayConfig, group.Mode)
	// 新建分组的成员主键由数据库分配, 客户端不可能预先知道, 因此创建时不可能指定有效的灰度成员;
	// 灰度只能在分组存在后设置, 这里一律清掉, 免得留下一个永远指不到的悬空 ID。
	group.RelayConfig.CanaryItemID = 0
	group.RelayConfig.CanaryItemIDs = nil
	seenModel := make(map[int]bool, len(req.Items))
	priority := 1
	for _, item := range req.Items {
		if err := validateGroupItemAccess(item.ChannelGrantID, scope); err != nil {
			return nil, err
		}
		canonicalID, modelID, _ := canonicalGrantOf(item.ChannelGrantID)
		if modelID != 0 {
			if seenModel[modelID] {
				continue
			}
			seenModel[modelID] = true
		}
		if group.RelayConfig.StandbyGrantID == item.ChannelGrantID && canonicalID != 0 {
			group.RelayConfig.StandbyGrantID = canonicalID
		}
		targetGrantID := item.ChannelGrantID
		if canonicalID != 0 {
			targetGrantID = canonicalID
		}
		group.Items = append(group.Items, model.GroupItem{ChannelGrantID: targetGrantID, Priority: priority})
		priority++
	}
	clearMissingStandby(&group)
	if err := db.GetDB().WithContext(ctx).Create(&group).Error; err != nil {
		return nil, err
	}
	// 手动模式总要指向一个当前成员: 未提交选择时默认首个成员, 否则请求会因找不到成员而一直等待。
	if group.Mode == model.GroupModeManual && len(group.Items) > 0 {
		group.ActiveItemID = group.Items[0].ID
		if err := db.GetDB().WithContext(ctx).Model(&model.Group{}).
			Where("id = ?", group.ID).Update("active_item_id", group.ActiveItemID).Error; err != nil {
			return nil, err
		}
	}
	groupCache.Set(group.ID, group)
	groupNameIndex.Set(groupIndexKey(group.UserID, group.Name), group.ID)
	if len(group.RelayConfig.AutoSyncChannelGroupIDs) > 0 {
		if _, err := GroupAutoSyncByGroupID(ctx, group.ID, scope); err == nil {
			if refreshed, ok := groupCache.Get(group.ID); ok {
				group = refreshed
			}
		}
	}
	snapshot := groupSnapshot(group, scope)
	return &snapshot, nil
}

// validateGroupItemAccess 校验分组成员准入: 一律只接受「已发布 + 已过审 + 已上架」渠道的授权,
// 对所有角色一视同仁(含渠道归属者与管理员)。
//
// 过审位与对外候选(ChannelGrantCandidates)对齐: 候选只列 approved, 若此处放行 draft/stale,
// 就会出现"广场/分组页看不到这条候选, 但直接提交主键能加进去"的绕过路径 —— 审核闸口形同虚设。
// 与快照的差异是有意的: 快照只查 shared+listed, 复审转 stale 的存量成员仍保留(那是不减少暴露),
// 而新增成员是新增暴露, 必须过审。
func validateGroupItemAccess(grantID int, scope model.Scope) error {
	grant, ok := channelGrantCache.Get(grantID)
	if !ok {
		return fmt.Errorf("channel grant not found")
	}
	parts, ok := grantPartsOf(grant)
	if !ok {
		return fmt.Errorf("channel grant not found")
	}
	if parts.Channel.Shared && parts.Channel.ReviewStatus == model.ChannelReviewApproved && parts.ChannelModel.Listed {
		return nil
	}
	return fmt.Errorf("channel grant not found")
}

// clearMissingStandby keeps the configured grant tied to a member of this group.
func clearMissingStandby(group *model.Group) bool {
	id := group.RelayConfig.StandbyGrantID
	if id == 0 {
		return false
	}
	if len(group.Items) >= 2 {
		if slices.ContainsFunc(group.Items, func(item model.GroupItem) bool { return item.ChannelGrantID == id }) {
			return false
		}
		if _, standbyModelID, ok := canonicalGrantOf(id); ok && standbyModelID != 0 {
			for _, item := range group.Items {
				if _, itemModelID, itemOK := canonicalGrantOf(item.ChannelGrantID); itemOK && itemModelID == standbyModelID {
					group.RelayConfig.StandbyGrantID = item.ChannelGrantID
					return true
				}
			}
		}
	}
	group.RelayConfig.StandbyGrantID = 0
	group.RelayConfig.StandbyAfterFailures = 0
	return true
}

// GroupUpdate 更新分组配置, 成员和当前成员，并返回刷新后的分组。
func GroupUpdate(id int, req *model.GroupUpdateRequest, scope model.Scope, ctx context.Context) (*model.Group, error) {
	oldGroup, ok := groupCache.Get(id)
	if !ok || oldGroup.UserID != scope.ID {
		return nil, fmt.Errorf("group not found")
	}
	oldName := oldGroup.Name

	var selectFields []string
	updates := model.Group{ID: id}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return nil, fmt.Errorf("group name is required")
		}
		selectFields = append(selectFields, "name")
		updates.Name = name
	}
	if req.Mode != nil {
		selectFields = append(selectFields, "mode")
		updates.Mode = *req.Mode
	}
	if req.RelayConfig != nil {
		config := *req.RelayConfig
		mode := oldGroup.Mode
		if req.Mode != nil {
			mode = *req.Mode
		}
		model.NormalizeGroupRelayConfigForMode(&config, mode)
		selectFields = append(selectFields, "relay_config")
		updates.RelayConfig = config
	}

	var group model.Group
	err := db.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 先拿写锁: 短事务的"读后写"升级会撞 SQLITE_BUSY_SNAPSHOT(517, busy_timeout 不覆盖),
		// 取锁后并发方在本事务的写锁上按 busy_timeout 排队。见 db.AcquireWriteLock。
		if err := db.AcquireWriteLock(tx); err != nil {
			return err
		}
		if len(selectFields) > 0 {
			if err := tx.Model(&model.Group{}).Where("id = ?", id).Select(selectFields).Updates(&updates).Error; err != nil {
				return fmt.Errorf("failed to update group: %w", err)
			}
		}
		if req.Items != nil {
			for _, item := range *req.Items {
				if err := validateGroupItemAccess(item.ChannelGrantID, scope); err != nil {
					return err
				}
			}
			if err := syncGroupItems(tx, id, *req.Items); err != nil {
				return err
			}
		}
		if err := tx.Preload("Items").First(&group, id).Error; err != nil {
			return fmt.Errorf("failed to load updated group: %w", err)
		}
		// 灰度成员可能刚被移出分组或被设为热备: 留着悬空的 ID 会让界面显示"灰度开着"却不生效。
		configChanged := clearMissingStandby(&group)
		effectiveCanary := group.RelayConfig.EffectiveCanaryItemIDs()
		var keptCanary []int
		for _, canaryID := range effectiveCanary {
			if slices.ContainsFunc(group.Items, func(item model.GroupItem) bool {
				return item.ID == canaryID && item.ChannelGrantID != group.RelayConfig.StandbyGrantID
			}) {
				keptCanary = append(keptCanary, canaryID)
			}
		}
		expectedFirst := 0
		if len(keptCanary) > 0 {
			expectedFirst = keptCanary[0]
		}
		if !slices.Equal(keptCanary, group.RelayConfig.CanaryItemIDs) || group.RelayConfig.CanaryItemID != expectedFirst {
			if len(keptCanary) == 0 {
				group.RelayConfig.CanaryItemIDs = nil
			} else {
				group.RelayConfig.CanaryItemIDs = keptCanary
			}
			group.RelayConfig.CanaryItemID = expectedFirst
			configChanged = true
		}
		if configChanged {
			cleared := model.Group{ID: id, RelayConfig: group.RelayConfig}
			if err := tx.Model(&model.Group{}).Where("id = ?", id).Select("relay_config").Updates(&cleared).Error; err != nil {
				return fmt.Errorf("failed to clear removed routing member: %w", err)
			}
		}
		// 当前成员在成员集合定稿后才写入: syncGroupItems 会清空指向已删除成员的当前成员,
		// 先写会被它覆盖; 归属校验同样只对最终集合成立。
		if req.ActiveItemID != nil {
			if *req.ActiveItemID != 0 && !slices.ContainsFunc(group.Items, func(item model.GroupItem) bool { return item.ID == *req.ActiveItemID }) {
				return fmt.Errorf("group item not found")
			}
			if err := tx.Model(&model.Group{}).Where("id = ?", id).Update("active_item_id", *req.ActiveItemID).Error; err != nil {
				return fmt.Errorf("failed to update active item: %w", err)
			}
			group.ActiveItemID = *req.ActiveItemID
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	sortGroupItems(group.Items)
	groupCache.Set(group.ID, group)
	groupNameIndex.Set(groupIndexKey(group.UserID, group.Name), group.ID)
	if oldName != group.Name {
		groupNameIndex.Del(groupIndexKey(group.UserID, oldName))
	}
	if len(group.RelayConfig.AutoSyncChannelGroupIDs) > 0 {
		if _, err := GroupAutoSyncByGroupID(ctx, group.ID, scope); err == nil {
			if refreshed, ok := groupCache.Get(group.ID); ok {
				group = refreshed
			}
		}
	}
	snapshot := groupSnapshot(group, scope)
	return &snapshot, nil
}

// syncGroupItems 按提交的成员集合新增, 重排与删除分组成员。
// 成员在分组内按渠道模型(channel_model_id)去重并规范化到代表授权 ID, 保留已有成员主键以免打断人工选择与冷却记录。
func syncGroupItems(tx *gorm.DB, groupID int, requested []model.GroupItemInput) error {
	var existing []model.GroupItem
	if err := tx.Where("group_id = ?", groupID).Order("priority ASC, id ASC").Find(&existing).Error; err != nil {
		return fmt.Errorf("failed to load group items: %w", err)
	}
	existingGrantIDs := make([]int, 0, len(existing))
	for _, item := range existing {
		existingGrantIDs = append(existingGrantIDs, item.ChannelGrantID)
	}
	modelByExistingGrant := make(map[int]int, len(existing))
	if len(existingGrantIDs) > 0 {
		var grants []model.ChannelGrant
		if err := tx.Where("id IN ?", existingGrantIDs).Find(&grants).Error; err != nil {
			return fmt.Errorf("failed to load group item grants: %w", err)
		}
		for _, g := range grants {
			modelByExistingGrant[g.ID] = g.ChannelModelID
		}
	}
	existingByModel := make(map[int]model.GroupItem, len(existing))
	existingByGrant := make(map[int]model.GroupItem, len(existing))
	var duplicateIDs []int
	for _, item := range existing {
		modelID := modelByExistingGrant[item.ChannelGrantID]
		if modelID != 0 {
			if keeper, ok := existingByModel[modelID]; ok {
				if err := tx.Model(&model.Group{}).
					Where("id = ? AND active_item_id = ?", groupID, item.ID).
					Update("active_item_id", keeper.ID).Error; err != nil {
					return fmt.Errorf("failed to repoint active item: %w", err)
				}
				duplicateIDs = append(duplicateIDs, item.ID)
				continue
			}
			existingByModel[modelID] = item
		} else {
			existingByGrant[item.ChannelGrantID] = item
		}
	}
	// Delete legacy duplicate rows BEFORE normalizing remaining keepers' channel_grant_id to avoid idx_group_grant conflicts.
	if len(duplicateIDs) > 0 {
		if err := tx.Delete(&model.GroupItem{}, duplicateIDs).Error; err != nil {
			return fmt.Errorf("failed to delete duplicate group items: %w", err)
		}
	}

	seenModel := make(map[int]bool, len(requested))
	seenGrant := make(map[int]bool, len(requested))
	priority := 1
	for _, requestedItem := range requested {
		canonicalID, modelID, ok := canonicalGrantOf(requestedItem.ChannelGrantID)
		targetGrantID := requestedItem.ChannelGrantID
		if ok && canonicalID != 0 {
			targetGrantID = canonicalID
		}
		if modelID != 0 {
			if seenModel[modelID] {
				continue
			}
			seenModel[modelID] = true
			if current, exists := existingByModel[modelID]; exists {
				updates := map[string]any{}
				if current.Priority != priority {
					updates["priority"] = priority
				}
				if current.ChannelGrantID != targetGrantID {
					updates["channel_grant_id"] = targetGrantID
				}
				if len(updates) > 0 {
					if err := tx.Model(&model.GroupItem{}).Where("id = ?", current.ID).
						Updates(updates).Error; err != nil {
						return fmt.Errorf("failed to update group item: %w", err)
					}
				}
				delete(existingByModel, modelID)
				priority++
				continue
			}
		} else {
			if seenGrant[targetGrantID] {
				continue
			}
			seenGrant[targetGrantID] = true
			if current, exists := existingByGrant[targetGrantID]; exists {
				if current.Priority != priority {
					if err := tx.Model(&model.GroupItem{}).Where("id = ?", current.ID).
						Update("priority", priority).Error; err != nil {
						return fmt.Errorf("failed to update group item: %w", err)
					}
				}
				delete(existingByGrant, targetGrantID)
				priority++
				continue
			}
		}

		newItem := model.GroupItem{GroupID: groupID, ChannelGrantID: targetGrantID, Priority: priority}
		if err := tx.Create(&newItem).Error; err != nil {
			return fmt.Errorf("failed to create group item: %w", err)
		}
		priority++
	}

	deletedIDs := make([]int, 0, len(existingByModel)+len(existingByGrant))
	for _, item := range existingByModel {
		deletedIDs = append(deletedIDs, item.ID)
	}
	for _, item := range existingByGrant {
		deletedIDs = append(deletedIDs, item.ID)
	}
	if len(deletedIDs) == 0 {
		return nil
	}
	// 被删掉的成员可能正是当前人工指定的成员, 需一并清空, 否则分组会指向一个已不存在的成员。
	if err := tx.Model(&model.Group{}).
		Where("id = ? AND active_item_id IN ?", groupID, deletedIDs).
		Update("active_item_id", 0).Error; err != nil {
		return fmt.Errorf("failed to clear active item: %w", err)
	}
	if err := tx.Delete(&model.GroupItem{}, deletedIDs).Error; err != nil {
		return fmt.Errorf("failed to delete group items: %w", err)
	}
	return nil
}

// GroupAddItems 把一批渠道模型**追加**到若干分组末尾, 不整体替换成员集合, 并按渠道模型去重。
func GroupAddItems(req *model.GroupAddItemsRequest, scope model.Scope, ctx context.Context) ([]model.GroupAddItemsResult, error) {
	type resolvedGrant struct {
		submittedID int
		canonicalID int
		modelID     int
	}
	resolved := make([]resolvedGrant, 0, len(req.ChannelGrantIDs))
	seenGrant := make(map[int]bool, len(req.ChannelGrantIDs))
	seenModel := make(map[int]bool, len(req.ChannelGrantIDs))
	for _, grantID := range req.ChannelGrantIDs {
		if seenGrant[grantID] {
			continue
		}
		seenGrant[grantID] = true
		if err := validateGroupItemAccess(grantID, scope); err != nil {
			return nil, err
		}
		canonicalID, modelID, _ := canonicalGrantOf(grantID)
		if modelID != 0 {
			if seenModel[modelID] {
				continue
			}
			seenModel[modelID] = true
		}
		targetGrantID := grantID
		if canonicalID != 0 {
			targetGrantID = canonicalID
		}
		resolved = append(resolved, resolvedGrant{
			submittedID: grantID,
			canonicalID: targetGrantID,
			modelID:     modelID,
		})
	}

	// 目标分组同样去重: 重复提交同一分组会在结果里出现两条自相矛盾的行。
	groupIDs := make([]int, 0, len(req.GroupIDs))
	seenGroup := make(map[int]bool, len(req.GroupIDs))
	for _, groupID := range req.GroupIDs {
		if seenGroup[groupID] {
			continue
		}
		seenGroup[groupID] = true
		groupIDs = append(groupIDs, groupID)
	}

	results := make([]model.GroupAddItemsResult, 0, len(groupIDs))
	updated := make([]model.Group, 0, len(groupIDs))
	for _, groupID := range groupIDs {
		oldGroup, ok := groupCache.Get(groupID)
		if !ok || oldGroup.UserID != scope.ID {
			return nil, fmt.Errorf("group not found")
		}

		result := model.GroupAddItemsResult{
			GroupID: groupID,
			Added:   make([]int, 0, len(resolved)),
			Skipped: make([]int, 0, len(resolved)),
		}
		var group model.Group
		err := db.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// 先拿写锁: 短事务的"读后写"升级会撞 SQLITE_BUSY_SNAPSHOT(517, busy_timeout 不覆盖),
			// 取锁后并发方在本事务的写锁上按 busy_timeout 排队。见 db.AcquireWriteLock。
			if err := db.AcquireWriteLock(tx); err != nil {
				return err
			}
			var existing []model.GroupItem
			if err := tx.Where("group_id = ?", groupID).Find(&existing).Error; err != nil {
				return fmt.Errorf("failed to load group items: %w", err)
			}
			hasGrant := make(map[int]bool, len(existing))
			existingGrantIDs := make([]int, 0, len(existing))
			maxPriority := 0
			for _, item := range existing {
				hasGrant[item.ChannelGrantID] = true
				existingGrantIDs = append(existingGrantIDs, item.ChannelGrantID)
				if item.Priority > maxPriority {
					maxPriority = item.Priority
				}
			}
			hasModel := make(map[int]bool, len(existing))
			if len(existingGrantIDs) > 0 {
				var existingGrants []model.ChannelGrant
				if err := tx.Where("id IN ?", existingGrantIDs).Find(&existingGrants).Error; err != nil {
					return fmt.Errorf("failed to load group item grants: %w", err)
				}
				for _, g := range existingGrants {
					hasModel[g.ChannelModelID] = true
				}
			}
			for _, entry := range resolved {
				if hasGrant[entry.submittedID] || hasGrant[entry.canonicalID] || (entry.modelID != 0 && hasModel[entry.modelID]) {
					result.Skipped = append(result.Skipped, entry.submittedID)
					continue
				}
				item := model.GroupItem{GroupID: groupID, ChannelGrantID: entry.canonicalID, Priority: maxPriority + 1}
				if err := tx.Create(&item).Error; err != nil {
					return fmt.Errorf("failed to create group item: %w", err)
				}
				maxPriority++
				hasGrant[entry.canonicalID] = true
				if entry.modelID != 0 {
					hasModel[entry.modelID] = true
				}
				result.Added = append(result.Added, entry.canonicalID)
			}
			return tx.Preload("Items").First(&group, groupID).Error
		})
		if err != nil {
			return results, fmt.Errorf("failed to add group items: %w", err)
		}
		sortGroupItems(group.Items)
		groupCache.Set(group.ID, group)
		result.Group = groupSnapshot(group, scope)
		results = append(results, result)
		updated = append(updated, group)
	}
	return results, nil
}

// GroupDel 删除分组及其成员，成员删除不会影响被其他分组引用的渠道授权。
func GroupDel(id int, scope model.Scope, ctx context.Context) error {
	group, ok := groupCache.Get(id)
	if !ok || group.UserID != scope.ID {
		return fmt.Errorf("group not found")
	}
	if err := db.GetDB().WithContext(ctx).Delete(&model.Group{}, id).Error; err != nil {
		return fmt.Errorf("failed to delete group: %w", err)
	}
	groupCache.Del(id)
	groupNameIndex.Del(groupIndexKey(group.UserID, group.Name))
	return nil
}

// groupRefreshCache 从数据库刷新完整分组缓存和名称索引。
// 缓存只存库内行, 成员的名称与可用性在读取时由 groupSnapshot 现算: 它们随渠道与凭据变化,
// 存进缓存就得在每次渠道改动后跟着刷新一遍。
func groupRefreshCache(ctx context.Context) error {
	groups := []model.Group{}
	if err := db.GetDB().WithContext(ctx).
		Preload("Items").
		Find(&groups).Error; err != nil {
		return err
	}
	groupCache.Clear()
	groupNameIndex.Clear()
	for _, group := range groups {
		model.NormalizeGroupRelayConfigForMode(&group.RelayConfig, group.Mode)
		sortGroupItems(group.Items)
		groupCache.Set(group.ID, group)
		groupNameIndex.Set(groupIndexKey(group.UserID, group.Name), group.ID)
	}
	return nil
}

// sortGroupItems 按优先级和主键生成稳定的成员顺序。
func sortGroupItems(items []model.GroupItem) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Priority != items[j].Priority {
			return items[i].Priority < items[j].Priority
		}
		return items[i].ID < items[j].ID
	})
}

// groupSnapshot 为成员补齐授权两侧的名称, 所属渠道与可用性。
// 供给侧隔离在此一次定稿: 只有「已发布渠道 + 已上架模型」的成员进入展示与选路, 对所有角色一视同仁
// (含渠道归属者与管理员); 未上架模型只在归属者的渠道管理页存在, 不出模型配置、不参与转发。
// 可用性同此一次定稿: 渠道与凭据均启用且模型, 凭据均存在时可转发, 否则仍列出该成员但标记不可用,
// 由此界面无需再按渠道列表回查, 也不会出现前后端各判一套的分歧。
func groupSnapshot(group model.Group, scope model.Scope) model.Group {
	// 成员恒为数组: 读取侧承诺该字段不为 null, 空分组也要给出空数组。
	items := make([]model.GroupItem, 0, len(group.Items))
	for _, item := range group.Items {
		grant, ok := channelGrantCache.Get(item.ChannelGrantID)
		if !ok {
			continue
		}
		item.Protocols = grant.Protocols
		channelModel, modelOK := channelModelCache.Get(grant.ChannelModelID)
		channelKey, keyOK := channelKeyCache.Get(grant.ChannelKeyID)
		if !modelOK || !keyOK {
			continue
		}
		channel, channelOK := channelCache.Get(channelModel.ChannelID)
		if !channelOK {
			continue
		}
		// 供给侧隔离: 未发布渠道或未上架模型的成员直接不出快照, 界面与选路同此口径。
		// (只查 shared+listed 而不查审核位是既有语义: 复审导致 draft/stale 不应让存量成员消失。)
		if !channel.Shared || !channelModel.Listed {
			continue
		}
		item.ChannelID = channelModel.ChannelID
		item.ChannelKeyID = grant.ChannelKeyID
		item.ChannelModelID = grant.ChannelModelID
		item.ModelName = channelModel.Name
		item.KeyName = channelKey.Name
		parts := grantParts{Channel: channel, ChannelKey: channelKey, ChannelModel: channelModel}
		supplyPrice, mediaSupply, priceCurrency, userPrice, userMedia, fxOK := grantLedgerPrices(parts)
		item.PriceCurrency = priceCurrency
		item.FxMissing = !fxOK
		item.SupplyPrice = supplyPrice
		item.UserPrice = userPrice
		item.MediaSupply = mediaSupply
		item.UserMedia = userMedia
		item.Kind = channelModel.Kind
		item.ContextLength = channelModel.ContextLength
		item.MaxOutput = ModelReferenceGet(channelModel.Name).MaxOutput
		item.ChannelName = grantDisplayName(channel)
		if pool, poolOK := channelModelPoolOf(grant.ChannelModelID); poolOK {
			item.Protocols = pool.Protocols
			item.KeyCount = pool.KeyCount
			item.AvailableKeyCount = pool.AvailableKeyCount
			item.Available = poolAvailability(pool, fxOK)
			if pool.KeyCount > 1 || !scope.Owns(channel.UserID) {
				item.KeyName = ""
			}
		} else {
			item.Available = grantAvailability(grant, parts, fxOK)
			if !scope.Owns(channel.UserID) {
				item.KeyName = ""
			}
		}
		items = append(items, item)
	}
	group.Items = items
	return group
}
