package op

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/charmbracelet/log"
	"gorm.io/gorm/clause"
)

const (
	defaultChannelGroupColor = "#3b82f6"
	channelGroupMaxNameLen   = 64
	channelGroupMaxDescLen   = 256
)

var (
	channelGroupMu      sync.RWMutex
	channelGroupWriteMu sync.Mutex
	channelGroupsByID   = make(map[int]model.ChannelGroup)
	channelGroupMembers = make(map[int][]int) // groupID -> sorted []channelID
	channelToGroups     = make(map[int][]int) // channelID -> sorted []groupID
)

// channelGroupRefreshCache rebuilds the in-memory channel group and membership maps from DB.
func channelGroupRefreshCache(ctx context.Context) error {
	var groups []model.ChannelGroup
	if err := db.GetDB().WithContext(ctx).Order("sort_order ASC, id ASC").Find(&groups).Error; err != nil {
		return err
	}
	var members []model.ChannelGroupMember
	if err := db.GetDB().WithContext(ctx).Find(&members).Error; err != nil {
		return err
	}
	nextByID := make(map[int]model.ChannelGroup, len(groups))
	for _, g := range groups {
		nextByID[g.ID] = g
	}
	nextGroupMembers := make(map[int][]int, len(groups))
	nextChannelGroups := make(map[int][]int)
	for _, m := range members {
		if _, exists := nextByID[m.ChannelGroupID]; !exists {
			continue
		}
		nextGroupMembers[m.ChannelGroupID] = append(nextGroupMembers[m.ChannelGroupID], m.ChannelID)
		nextChannelGroups[m.ChannelID] = append(nextChannelGroups[m.ChannelID], m.ChannelGroupID)
	}
	for gid := range nextGroupMembers {
		nextGroupMembers[gid] = model.NormalizePositiveIntIDs(nextGroupMembers[gid])
	}
	for cid := range nextChannelGroups {
		nextChannelGroups[cid] = model.NormalizePositiveIntIDs(nextChannelGroups[cid])
	}

	channelGroupMu.Lock()
	channelGroupsByID = nextByID
	channelGroupMembers = nextGroupMembers
	channelToGroups = nextChannelGroups
	channelGroupMu.Unlock()
	return nil
}

// ChannelGroupIDsOfChannel returns a copy of sorted channel group IDs containing channelID.
func ChannelGroupIDsOfChannel(channelID int) []int {
	channelGroupMu.RLock()
	defer channelGroupMu.RUnlock()
	ids := channelToGroups[channelID]
	if len(ids) == 0 {
		return nil
	}
	out := make([]int, len(ids))
	copy(out, ids)
	return out
}

// ChannelIDsOfGroup returns a copy of sorted channel IDs in groupID.
func ChannelIDsOfGroup(groupID int) []int {
	channelGroupMu.RLock()
	defer channelGroupMu.RUnlock()
	ids := channelGroupMembers[groupID]
	if len(ids) == 0 {
		return nil
	}
	out := make([]int, len(ids))
	copy(out, ids)
	return out
}

// ChannelInAnyGroup reports whether channelID belongs to at least one group in groupIDs.
func ChannelInAnyGroup(channelID int, groupIDs []int) bool {
	if channelID <= 0 || len(groupIDs) == 0 {
		return false
	}
	channelGroupMu.RLock()
	defer channelGroupMu.RUnlock()
	memberOf := channelToGroups[channelID]
	if len(memberOf) == 0 {
		return false
	}
	for _, target := range groupIDs {
		if slices.Contains(memberOf, target) {
			return true
		}
	}
	return false
}

// ChannelGroupPolicyDefaultsForChannel merges policy defaults across all groups a channel belongs to.
// Precedence: groups ordered by SortOrder ASC, ID ASC; DefaultMaxConcurrency takes the strictest (>0 min);
// DefaultFillPrice prioritizes "min", then "on", then "off".
func ChannelGroupPolicyDefaultsForChannel(channelID int) model.ChannelGroupPolicy {
	channelGroupMu.RLock()
	defer channelGroupMu.RUnlock()
	groupIDs := channelToGroups[channelID]
	if len(groupIDs) == 0 {
		return model.ChannelGroupPolicy{}
	}
	groups := make([]model.ChannelGroup, 0, len(groupIDs))
	for _, gid := range groupIDs {
		if g, ok := channelGroupsByID[gid]; ok {
			groups = append(groups, g)
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].SortOrder != groups[j].SortOrder {
			return groups[i].SortOrder < groups[j].SortOrder
		}
		return groups[i].ID < groups[j].ID
	})

	var merged model.ChannelGroupPolicy
	fillRank := func(mode string) int {
		switch mode {
		case model.AutoAddFillPriceMin:
			return 3
		case model.AutoAddRuleModeOn:
			return 2
		case model.AutoAddRuleModeOff:
			return 1
		default:
			return 0
		}
	}
	for _, g := range groups {
		if g.Policy.DefaultMaxConcurrency > 0 {
			if merged.DefaultMaxConcurrency == 0 || g.Policy.DefaultMaxConcurrency < merged.DefaultMaxConcurrency {
				merged.DefaultMaxConcurrency = g.Policy.DefaultMaxConcurrency
			}
		}
		if fillRank(g.Policy.DefaultFillPrice) > fillRank(merged.DefaultFillPrice) {
			merged.DefaultFillPrice = g.Policy.DefaultFillPrice
		}
		if g.Policy.DefaultModelAutoAdd != nil && merged.DefaultModelAutoAdd == nil {
			val := *g.Policy.DefaultModelAutoAdd
			merged.DefaultModelAutoAdd = &val
		}
	}
	return merged
}

func hydrateChannelGroupLocked(g model.ChannelGroup) model.ChannelGroup {
	ids := channelGroupMembers[g.ID]
	if len(ids) > 0 {
		copied := make([]int, len(ids))
		copy(copied, ids)
		g.ChannelIDs = copied
		g.ChannelCount = len(copied)
	} else {
		g.ChannelIDs = []int{}
		g.ChannelCount = 0
	}
	return g
}

// ChannelGroupList returns channel groups visible to scope, sorted by sort_order then id.
func ChannelGroupList(scope model.Scope) []model.ChannelGroup {
	channelGroupMu.RLock()
	defer channelGroupMu.RUnlock()
	out := make([]model.ChannelGroup, 0, len(channelGroupsByID))
	for _, g := range channelGroupsByID {
		if !scope.Owns(g.UserID) {
			continue
		}
		out = append(out, hydrateChannelGroupLocked(g))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// ChannelGroupGet returns one channel group if visible to scope.
func ChannelGroupGet(id int, scope model.Scope) (model.ChannelGroup, error) {
	channelGroupMu.RLock()
	defer channelGroupMu.RUnlock()
	g, ok := channelGroupsByID[id]
	if !ok || !scope.Owns(g.UserID) {
		return model.ChannelGroup{}, fmt.Errorf("channel group not found")
	}
	return hydrateChannelGroupLocked(g), nil
}

func normalizeChannelGroupFields(g *model.ChannelGroup) error {
	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" {
		return fmt.Errorf("channel group name is required")
	}
	if len([]rune(g.Name)) > channelGroupMaxNameLen {
		return fmt.Errorf("channel group name too long (max %d)", channelGroupMaxNameLen)
	}
	g.Color = strings.TrimSpace(g.Color)
	if g.Color == "" {
		g.Color = defaultChannelGroupColor
	}
	g.Description = strings.TrimSpace(g.Description)
	if len([]rune(g.Description)) > channelGroupMaxDescLen {
		return fmt.Errorf("channel group description too long (max %d)", channelGroupMaxDescLen)
	}
	if err := g.Policy.Validate(); err != nil {
		return err
	}
	return nil
}

// ChannelGroupCreate creates a new channel group and optionally attaches owned channels.
func ChannelGroupCreate(input *model.ChannelGroup, channelIDs []int, scope model.Scope, ctx context.Context) (*model.ChannelGroup, error) {
	if input == nil {
		return nil, fmt.Errorf("channel group input is required")
	}
	group := *input
	group.ID = 0
	group.UserID = scope.ID
	if err := normalizeChannelGroupFields(&group); err != nil {
		return nil, err
	}
	normChannels := model.NormalizePositiveIntIDs(channelIDs)
	for _, cid := range normChannels {
		ch, ok := channelCache.Get(cid)
		if !ok || !scope.Owns(ch.UserID) {
			return nil, fmt.Errorf("channel %d not found", cid)
		}
	}

	channelGroupWriteMu.Lock()
	var dup int64
	if err := db.GetDB().WithContext(ctx).Model(&model.ChannelGroup{}).
		Where("user_id = ? AND name = ?", scope.ID, group.Name).
		Count(&dup).Error; err != nil {
		channelGroupWriteMu.Unlock()
		return nil, fmt.Errorf("check channel group name: %w", err)
	}
	if dup > 0 {
		channelGroupWriteMu.Unlock()
		return nil, fmt.Errorf("channel group name %q already exists", group.Name)
	}
	if err := db.GetDB().WithContext(ctx).Create(&group).Error; err != nil {
		channelGroupWriteMu.Unlock()
		return nil, fmt.Errorf("create channel group: %w", err)
	}
	if len(normChannels) > 0 {
		rows := make([]model.ChannelGroupMember, len(normChannels))
		for i, cid := range normChannels {
			rows[i] = model.ChannelGroupMember{ChannelGroupID: group.ID, ChannelID: cid}
		}
		if err := db.GetDB().WithContext(ctx).
			Clauses(clause.OnConflict{DoNothing: true}).
			Create(&rows).Error; err != nil {
			channelGroupWriteMu.Unlock()
			return nil, fmt.Errorf("attach channel group members: %w", err)
		}
	}
	if err := channelGroupRefreshCache(ctx); err != nil {
		channelGroupWriteMu.Unlock()
		return nil, fmt.Errorf("refresh channel group cache: %w", err)
	}
	channelGroupWriteMu.Unlock()

	for _, cid := range normChannels {
		if _, err := GroupAutoSyncForChannel(ctx, cid); err != nil {
			log.Warn("channel-group auto-sync failed", "channel_id", cid, "err", err)
		}
	}
	created, err := ChannelGroupGet(group.ID, scope)
	if err != nil {
		return nil, err
	}
	return &created, nil
}

// ChannelGroupUpdate updates metadata and policy of an existing channel group.
func ChannelGroupUpdate(input *model.ChannelGroup, scope model.Scope, ctx context.Context) (*model.ChannelGroup, error) {
	if input == nil || input.ID <= 0 {
		return nil, fmt.Errorf("channel group id is required")
	}
	existing, err := ChannelGroupGet(input.ID, scope)
	if err != nil {
		return nil, err
	}
	candidate := *input
	candidate.UserID = existing.UserID
	if err := normalizeChannelGroupFields(&candidate); err != nil {
		return nil, err
	}

	channelGroupWriteMu.Lock()
	var dup int64
	if err := db.GetDB().WithContext(ctx).Model(&model.ChannelGroup{}).
		Where("user_id = ? AND name = ? AND id <> ?", existing.UserID, candidate.Name, existing.ID).
		Count(&dup).Error; err != nil {
		channelGroupWriteMu.Unlock()
		return nil, fmt.Errorf("check channel group name: %w", err)
	}
	if dup > 0 {
		channelGroupWriteMu.Unlock()
		return nil, fmt.Errorf("channel group name %q already exists", candidate.Name)
	}
	patch := model.ChannelGroup{
		Name:        candidate.Name,
		Color:       candidate.Color,
		Description: candidate.Description,
		SortOrder:   candidate.SortOrder,
		Policy:      candidate.Policy,
	}
	if err := db.GetDB().WithContext(ctx).Model(&model.ChannelGroup{}).
		Where("id = ?", existing.ID).
		Select("name", "color", "description", "sort_order", "policy").
		Updates(&patch).Error; err != nil {
		channelGroupWriteMu.Unlock()
		return nil, fmt.Errorf("update channel group: %w", err)
	}
	if err := channelGroupRefreshCache(ctx); err != nil {
		channelGroupWriteMu.Unlock()
		return nil, fmt.Errorf("refresh channel group cache: %w", err)
	}
	channelGroupWriteMu.Unlock()

	updated, err := ChannelGroupGet(existing.ID, scope)
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// ChannelGroupDelete deletes a channel group and its membership links (never deletes channels).
func ChannelGroupDelete(id int, scope model.Scope, ctx context.Context) error {
	if _, err := ChannelGroupGet(id, scope); err != nil {
		return err
	}
	channelGroupWriteMu.Lock()
	if err := db.GetDB().WithContext(ctx).
		Where("channel_group_id = ?", id).
		Delete(&model.ChannelGroupMember{}).Error; err != nil {
		channelGroupWriteMu.Unlock()
		return fmt.Errorf("delete channel group members: %w", err)
	}
	if err := db.GetDB().WithContext(ctx).
		Delete(&model.ChannelGroup{}, id).Error; err != nil {
		channelGroupWriteMu.Unlock()
		return fmt.Errorf("delete channel group: %w", err)
	}
	if err := channelGroupRefreshCache(ctx); err != nil {
		channelGroupWriteMu.Unlock()
		return fmt.Errorf("refresh channel group cache: %w", err)
	}
	channelGroupWriteMu.Unlock()
	return nil
}

// ChannelGroupSetMembers replaces the member channel list of groupID.
func ChannelGroupSetMembers(groupID int, channelIDs []int, scope model.Scope, ctx context.Context) (*model.ChannelGroup, error) {
	if _, err := ChannelGroupGet(groupID, scope); err != nil {
		return nil, err
	}
	norm := model.NormalizePositiveIntIDs(channelIDs)
	for _, cid := range norm {
		ch, ok := channelCache.Get(cid)
		if !ok || !scope.Owns(ch.UserID) {
			return nil, fmt.Errorf("channel %d not found", cid)
		}
	}

	channelGroupWriteMu.Lock()
	prev := ChannelIDsOfGroup(groupID)
	prevSet := make(map[int]struct{}, len(prev))
	for _, cid := range prev {
		prevSet[cid] = struct{}{}
	}
	nextSet := make(map[int]struct{}, len(norm))
	var added []int
	for _, cid := range norm {
		nextSet[cid] = struct{}{}
		if _, had := prevSet[cid]; !had {
			added = append(added, cid)
		}
	}
	var removed []int
	for _, cid := range prev {
		if _, keep := nextSet[cid]; !keep {
			removed = append(removed, cid)
		}
	}
	if len(removed) > 0 {
		if err := db.GetDB().WithContext(ctx).
			Where("channel_group_id = ? AND channel_id IN ?", groupID, removed).
			Delete(&model.ChannelGroupMember{}).Error; err != nil {
			channelGroupWriteMu.Unlock()
			return nil, fmt.Errorf("remove channel group members: %w", err)
		}
	}
	if len(added) > 0 {
		rows := make([]model.ChannelGroupMember, len(added))
		for i, cid := range added {
			rows[i] = model.ChannelGroupMember{ChannelGroupID: groupID, ChannelID: cid}
		}
		if err := db.GetDB().WithContext(ctx).
			Clauses(clause.OnConflict{DoNothing: true}).
			Create(&rows).Error; err != nil {
			channelGroupWriteMu.Unlock()
			return nil, fmt.Errorf("add channel group members: %w", err)
		}
	}
	if err := channelGroupRefreshCache(ctx); err != nil {
		channelGroupWriteMu.Unlock()
		return nil, fmt.Errorf("refresh channel group cache: %w", err)
	}
	channelGroupWriteMu.Unlock()

	for _, cid := range added {
		if _, err := GroupAutoSyncForChannel(ctx, cid); err != nil {
			log.Warn("channel-group auto-sync failed", "channel_id", cid, "err", err)
		}
	}
	updated, err := ChannelGroupGet(groupID, scope)
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// ChannelSetGroups replaces the channel group memberships of channelID.
func ChannelSetGroups(channelID int, groupIDs []int, scope model.Scope, ctx context.Context) error {
	ch, ok := channelCache.Get(channelID)
	if !ok || !scope.Owns(ch.UserID) {
		return fmt.Errorf("channel not found")
	}
	norm := model.NormalizePositiveIntIDs(groupIDs)
	for _, gid := range norm {
		if _, err := ChannelGroupGet(gid, scope); err != nil {
			return err
		}
	}

	channelGroupWriteMu.Lock()
	prev := ChannelGroupIDsOfChannel(channelID)
	prevSet := make(map[int]struct{}, len(prev))
	for _, gid := range prev {
		prevSet[gid] = struct{}{}
	}
	nextSet := make(map[int]struct{}, len(norm))
	var added []int
	for _, gid := range norm {
		nextSet[gid] = struct{}{}
		if _, had := prevSet[gid]; !had {
			added = append(added, gid)
		}
	}
	var removed []int
	for _, gid := range prev {
		if _, keep := nextSet[gid]; !keep {
			removed = append(removed, gid)
		}
	}
	if len(removed) > 0 {
		if err := db.GetDB().WithContext(ctx).
			Where("channel_id = ? AND channel_group_id IN ?", channelID, removed).
			Delete(&model.ChannelGroupMember{}).Error; err != nil {
			channelGroupWriteMu.Unlock()
			return fmt.Errorf("remove channel from groups: %w", err)
		}
	}
	if len(added) > 0 {
		rows := make([]model.ChannelGroupMember, len(added))
		for i, gid := range added {
			rows[i] = model.ChannelGroupMember{ChannelGroupID: gid, ChannelID: channelID}
		}
		if err := db.GetDB().WithContext(ctx).
			Clauses(clause.OnConflict{DoNothing: true}).
			Create(&rows).Error; err != nil {
			channelGroupWriteMu.Unlock()
			return fmt.Errorf("add channel to groups: %w", err)
		}
	}
	if err := channelGroupRefreshCache(ctx); err != nil {
		channelGroupWriteMu.Unlock()
		return fmt.Errorf("refresh channel group cache: %w", err)
	}
	channelGroupWriteMu.Unlock()

	if len(added) > 0 {
		if _, err := GroupAutoSyncForChannel(ctx, channelID); err != nil {
			log.Warn("channel-group auto-sync failed", "channel_id", channelID, "err", err)
		}
	}
	return nil
}

// channelGroupDeleteMembersByChannel removes membership links when a channel is deleted.
func channelGroupDeleteMembersByChannel(channelID int, ctx context.Context) error {
	channelGroupWriteMu.Lock()
	defer channelGroupWriteMu.Unlock()
	if err := db.GetDB().WithContext(ctx).
		Where("channel_id = ?", channelID).
		Delete(&model.ChannelGroupMember{}).Error; err != nil {
		return err
	}
	return channelGroupRefreshCache(ctx)
}

func ownedChannelsInGroup(groupID int, scope model.Scope) ([]int, error) {
	if _, err := ChannelGroupGet(groupID, scope); err != nil {
		return nil, err
	}
	rawIDs := ChannelIDsOfGroup(groupID)
	out := make([]int, 0, len(rawIDs))
	for _, cid := range rawIDs {
		ch, ok := channelCache.Get(cid)
		if !ok || !scope.Owns(ch.UserID) {
			continue
		}
		out = append(out, cid)
	}
	return out, nil
}

// ChannelGroupBatchEnable toggles enabled for all owned channels in groupID.
func ChannelGroupBatchEnable(groupID int, enabled bool, scope model.Scope, ctx context.Context) (int, error) {
	ids, err := ownedChannelsInGroup(groupID, scope)
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	if err := db.GetDB().WithContext(ctx).Model(&model.Channel{}).
		Where("id IN ?", ids).
		Update("enabled", enabled).Error; err != nil {
		return 0, fmt.Errorf("batch update channel enabled: %w", err)
	}
	channelStatsNeedUpdateLock.Lock()
	for _, cid := range ids {
		if ch, ok := channelCache.Get(cid); ok {
			ch.Enabled = enabled
			channelCache.Set(cid, ch)
		}
	}
	channelStatsNeedUpdateLock.Unlock()
	_ = groupRefreshCache(ctx)
	return len(ids), nil
}

// ChannelGroupBatchSetMaxConcurrency sets max_concurrency for all owned channels in groupID.
func ChannelGroupBatchSetMaxConcurrency(groupID int, maxConcurrency int64, scope model.Scope, ctx context.Context) (int, error) {
	if maxConcurrency < 0 {
		return 0, fmt.Errorf("max_concurrency must be non-negative")
	}
	ids, err := ownedChannelsInGroup(groupID, scope)
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	if err := db.GetDB().WithContext(ctx).Model(&model.Channel{}).
		Where("id IN ?", ids).
		Update("max_concurrency", maxConcurrency).Error; err != nil {
		return 0, fmt.Errorf("batch update channel max_concurrency: %w", err)
	}
	channelStatsNeedUpdateLock.Lock()
	for _, cid := range ids {
		if ch, ok := channelCache.Get(cid); ok {
			ch.MaxConcurrency = maxConcurrency
			channelCache.Set(cid, ch)
		}
	}
	channelStatsNeedUpdateLock.Unlock()
	return len(ids), nil
}

// ChannelGroupBatchResetBreaker resets channel, key, and model breakers for all owned channels in groupID.
func ChannelGroupBatchResetBreaker(groupID int, scope model.Scope, ctx context.Context) (int, error) {
	ids, err := ownedChannelsInGroup(groupID, scope)
	if err != nil {
		return 0, err
	}
	resetChannels := 0
	now := time.Now()
	for _, cid := range ids {
		ch, ok := channelCache.Get(cid)
		if !ok {
			continue
		}
		changed := false
		if ch.DisabledUntil != nil && ch.DisabledUntil.After(now) {
			resumed, err := ChannelQuotaResume(cid, scope, ctx)
			if err != nil {
				log.Warn("batch breaker reset quota resume failed", "channel_id", cid, "err", err)
			} else if resumed {
				changed = true
			}
		}
		var keyNames []string
		for _, ck := range channelKeyCache.GetAll() {
			if ck.ChannelID == cid && ((ck.DisabledUntil != nil && ck.DisabledUntil.After(now)) || ck.ErrorCount > 0) {
				keyNames = append(keyNames, ck.Name)
			}
		}
		var modelNames []string
		for _, cm := range channelModelCache.GetAll() {
			if cm.ChannelID == cid && ((cm.DisabledUntil != nil && cm.DisabledUntil.After(now)) || cm.ErrorCount > 0) {
				modelNames = append(modelNames, cm.Name)
			}
		}
		if len(keyNames) > 0 || len(modelNames) > 0 {
			n, err := ChannelBreakerReset(cid, keyNames, modelNames, scope, ctx)
			if err != nil {
				log.Warn("batch breaker reset failed", "channel_id", cid, "err", err)
			} else if n > 0 {
				changed = true
			}
		}
		if changed {
			resetChannels++
		}
	}
	return resetChannels, nil
}

// ChannelGroupAnalyticsItem holds aggregated traffic and financial stats for one channel group.
type ChannelGroupAnalyticsItem struct {
	GroupID        int     `json:"group_id"`
	GroupName      string  `json:"group_name"`
	Color          string  `json:"color"`
	ChannelCount   int     `json:"channel_count"`
	RequestCount   int64   `json:"request_count"`
	RequestSuccess int64   `json:"request_success"`
	RequestFailed  int64   `json:"request_failed"`
	SuccessRate    float64 `json:"success_rate"`
	InputTokens    int64   `json:"input_tokens"`
	OutputTokens   int64   `json:"output_tokens"`
	UserCost       float64 `json:"user_cost"`
	SupplyCost     float64 `json:"supply_cost"`
	Profit         float64 `json:"profit"`
}

// ChannelGroupAnalytics aggregates usage and settlement metrics per channel group (plus ungrouped group_id=0).
func ChannelGroupAnalytics(scope model.Scope, startDate, endDate string, ctx context.Context) ([]ChannelGroupAnalyticsItem, error) {
	groups := ChannelGroupList(scope)
	type chMetrics struct {
		reqSuccess int64
		reqFailed  int64
		inTokens   int64
		outTokens  int64
		userCost   float64
		supplyCost float64
		profit     float64
	}
	metricsByChannel := make(map[int]*chMetrics)
	getOrCreate := func(cid int) *chMetrics {
		m := metricsByChannel[cid]
		if m == nil {
			m = &chMetrics{}
			metricsByChannel[cid] = m
		}
		return m
	}

	ownedSet := make(map[int]struct{})
	for _, ch := range channelCache.GetAll() {
		if scope.Owns(ch.UserID) {
			ownedSet[ch.ID] = struct{}{}
		}
	}

	useRange := strings.TrimSpace(startDate) != "" || strings.TrimSpace(endDate) != ""
	if useRange {
		start, end, _, _, err := channelProfitDateRange(startDate, endDate)
		if err != nil {
			return nil, err
		}
		// StatsChannelDaily.Date uses compact YYYYMMDD format.
		startCompact := start.Format("20060102")
		endCompact := end.AddDate(0, 0, -1).Format("20060102")
		var dailyRows []struct {
			ChannelID      int
			RequestSuccess int64
			RequestFailed  int64
			InputToken     int64
			OutputToken    int64
		}
		if err := db.GetDB().WithContext(ctx).
			Model(&model.StatsChannelDaily{}).
			Select("channel_id, COALESCE(SUM(request_success),0) as request_success, COALESCE(SUM(request_failed),0) as request_failed, COALESCE(SUM(input_token),0) as input_token, COALESCE(SUM(output_token),0) as output_token").
			Where("date >= ? AND date <= ?", startCompact, endCompact).
			Group("channel_id").
			Scan(&dailyRows).Error; err != nil {
			return nil, fmt.Errorf("query stats_channel_daily: %w", err)
		}
		for _, r := range dailyRows {
			if _, ok := ownedSet[r.ChannelID]; !ok {
				continue
			}
			m := getOrCreate(r.ChannelID)
			m.reqSuccess += r.RequestSuccess
			m.reqFailed += r.RequestFailed
			m.inTokens += r.InputToken
			m.outTokens += r.OutputToken
		}

		var billRows []struct {
			ChannelID       int
			UserCost        float64
			OwnerRevenue    float64
			PlatformRevenue float64
		}
		if err := db.GetDB().WithContext(ctx).
			Model(&model.BillingRecord{}).
			Select("channel_id, COALESCE(SUM(user_cost),0) as user_cost, COALESCE(SUM(owner_revenue),0) as owner_revenue, COALESCE(SUM(platform_revenue),0) as platform_revenue").
			Where("status = ? AND created_at >= ? AND created_at < ?", model.BillingStatusSettled, start, end).
			Group("channel_id").
			Scan(&billRows).Error; err != nil {
			return nil, fmt.Errorf("query billing_records by channel: %w", err)
		}
		for _, r := range billRows {
			if _, ok := ownedSet[r.ChannelID]; !ok {
				continue
			}
			m := getOrCreate(r.ChannelID)
			m.userCost += r.UserCost
			m.supplyCost += r.OwnerRevenue
			m.profit += r.PlatformRevenue
		}
	} else {
		for _, ch := range channelCache.GetAll() {
			if _, ok := ownedSet[ch.ID]; !ok {
				continue
			}
			m := getOrCreate(ch.ID)
			m.reqSuccess = ch.RequestSuccess
			m.reqFailed = ch.RequestFailed
			m.inTokens = ch.InputToken
			m.outTokens = ch.OutputToken
			m.supplyCost = ch.InputCost + ch.OutputCost
		}
	}

	buildItem := func(gid int, name, color string, cids []int) ChannelGroupAnalyticsItem {
		item := ChannelGroupAnalyticsItem{
			GroupID:      gid,
			GroupName:    name,
			Color:        color,
			ChannelCount: len(cids),
		}
		for _, cid := range cids {
			if m := metricsByChannel[cid]; m != nil {
				item.RequestSuccess += m.reqSuccess
				item.RequestFailed += m.reqFailed
				item.InputTokens += m.inTokens
				item.OutputTokens += m.outTokens
				item.UserCost += m.userCost
				item.SupplyCost += m.supplyCost
				item.Profit += m.profit
			}
		}
		item.RequestCount = item.RequestSuccess + item.RequestFailed
		if item.RequestCount > 0 {
			item.SuccessRate = float64(item.RequestSuccess) / float64(item.RequestCount)
		}
		return item
	}

	results := make([]ChannelGroupAnalyticsItem, 0, len(groups)+1)
	groupedChannels := make(map[int]struct{})
	for _, g := range groups {
		ownedCIDs := make([]int, 0, len(g.ChannelIDs))
		for _, cid := range g.ChannelIDs {
			if _, ok := ownedSet[cid]; ok {
				ownedCIDs = append(ownedCIDs, cid)
				groupedChannels[cid] = struct{}{}
			}
		}
		results = append(results, buildItem(g.ID, g.Name, g.Color, ownedCIDs))
	}

	var ungrouped []int
	for cid := range ownedSet {
		if _, ok := groupedChannels[cid]; !ok {
			ungrouped = append(ungrouped, cid)
		}
	}
	if len(ungrouped) > 0 {
		results = append(results, buildItem(0, "", "#94a3b8", ungrouped))
	}
	return results, nil
}
