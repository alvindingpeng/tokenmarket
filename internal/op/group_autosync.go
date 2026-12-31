package op

import (
	"context"
	"fmt"
	"strings"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/charmbracelet/log"
	"github.com/dlclark/regexp2"
)

// groupAutoSyncMatches reports whether a channel model name matches a model group's auto-sync rule.
func groupAutoSyncMatches(group model.Group, modelName string) bool {
	pattern := strings.TrimSpace(group.RelayConfig.AutoSyncModelPattern)
	if pattern == "" {
		return strings.EqualFold(strings.TrimSpace(modelName), strings.TrimSpace(group.Name))
	}
	re, err := regexp2.Compile(pattern, regexp2.ECMAScript|regexp2.IgnoreCase)
	if err != nil {
		log.Warn("group auto-sync: invalid model pattern", "group_id", group.ID, "pattern", pattern, "err", err)
		return false
	}
	matched, err := re.MatchString(modelName)
	return err == nil && matched
}

// groupAutoSyncCollectGrantIDs finds canonical grant IDs eligible to join group from its bound channel groups.
func groupAutoSyncCollectGrantIDs(group model.Group, onlyChannelID int) []int {
	boundGroups := model.NormalizePositiveIntIDs(group.RelayConfig.AutoSyncChannelGroupIDs)
	if len(boundGroups) == 0 {
		return nil
	}
	existingModelIDs := make(map[int]struct{}, len(group.Items))
	existingGrantIDs := make(map[int]struct{}, len(group.Items))
	for _, item := range group.Items {
		existingGrantIDs[item.ChannelGrantID] = struct{}{}
		if _, mid, ok := canonicalGrantOf(item.ChannelGrantID); ok && mid != 0 {
			existingModelIDs[mid] = struct{}{}
		}
	}
	seenModels := make(map[int]struct{})
	var toAdd []int
	for _, cm := range channelModelCache.GetAll() {
		if onlyChannelID > 0 && cm.ChannelID != onlyChannelID {
			continue
		}
		if !ChannelInAnyGroup(cm.ChannelID, boundGroups) {
			continue
		}
		if !groupAutoSyncMatches(group, cm.Name) {
			continue
		}
		pool, ok := channelModelPoolOf(cm.ID)
		if !ok {
			continue
		}
		// Match validateGroupItemAccess: must be shared, approved, and listed.
		if !pool.Channel.Shared || pool.Channel.ReviewStatus != model.ChannelReviewApproved || !pool.ChannelModel.Listed {
			continue
		}
		if _, dup := existingModelIDs[cm.ID]; dup {
			continue
		}
		if _, dup := existingGrantIDs[pool.CanonicalGrant.ID]; dup {
			continue
		}
		if _, dup := seenModels[cm.ID]; dup {
			continue
		}
		seenModels[cm.ID] = struct{}{}
		toAdd = append(toAdd, pool.CanonicalGrant.ID)
	}
	return toAdd
}

// GroupAutoSyncByGroupID adds any matching models from the group's AutoSyncChannelGroupIDs into the group.
func GroupAutoSyncByGroupID(ctx context.Context, groupID int, scope model.Scope) (int, error) {
	group, ok := groupCache.Get(groupID)
	if !ok || group.UserID != scope.ID {
		return 0, fmt.Errorf("group not found")
	}
	toAdd := groupAutoSyncCollectGrantIDs(group, 0)
	if len(toAdd) == 0 {
		return 0, nil
	}
	results, err := GroupAddItems(&model.GroupAddItemsRequest{
		GroupIDs:        []int{groupID},
		ChannelGrantIDs: toAdd,
	}, scope, ctx)
	if err != nil {
		return 0, err
	}
	added := 0
	for _, r := range results {
		added += len(r.Added)
	}
	if added > 0 {
		_ = AuditLogAdd(ctx, scope.ID, "group.auto-sync", fmt.Sprintf("group#%d", groupID), fmt.Sprintf("added=%d from channel groups", added))
	}
	return added, nil
}

// GroupAutoSyncForChannel checks all model groups subscribed to any of channelID's channel groups
// and appends newly available matching models.
func GroupAutoSyncForChannel(ctx context.Context, channelID int) (int, error) {
	chGroups := ChannelGroupIDsOfChannel(channelID)
	if len(chGroups) == 0 {
		return 0, nil
	}
	totalAdded := 0
	for _, g := range groupCache.GetAll() {
		if len(g.RelayConfig.AutoSyncChannelGroupIDs) == 0 {
			continue
		}
		if !intSlicesIntersect(g.RelayConfig.AutoSyncChannelGroupIDs, chGroups) {
			continue
		}
		toAdd := groupAutoSyncCollectGrantIDs(g, channelID)
		if len(toAdd) == 0 {
			continue
		}
		scope := model.Scope{ID: g.UserID, Role: model.RoleUser}
		results, err := GroupAddItems(&model.GroupAddItemsRequest{
			GroupIDs:        []int{g.ID},
			ChannelGrantIDs: toAdd,
		}, scope, ctx)
		if err != nil {
			log.Warn("group auto-sync for channel failed", "group_id", g.ID, "channel_id", channelID, "err", err)
			continue
		}
		added := 0
		for _, r := range results {
			added += len(r.Added)
		}
		if added > 0 {
			totalAdded += added
			_ = AuditLogAdd(ctx, 0, "group.auto-sync", fmt.Sprintf("group#%d", g.ID), fmt.Sprintf("added=%d from channel#%d", added, channelID))
		}
	}
	return totalAdded, nil
}
