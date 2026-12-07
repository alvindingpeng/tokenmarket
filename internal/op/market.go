package op

import (
	"sort"
	"strings"

	"github.com/alvindingpeng/switchyard/internal/model"
)

// MarketCatalog 返回模型广场的挂牌表: 每个「已发布 + 已过审 + 已上架」的渠道模型一行(同一渠道多把 Key 合并为一条池化挂牌),
// 按小写模型名折叠成模型级分组。
//
// 供给侧口径逐条对齐 ChannelGrantCandidates(同一个闸口、同一份价格折算、同一套可用性判定),
// 走到这里的三处差异必须为零 —— 否则用户会在广场看到一条"可用"的挂牌, 加进分组却被告知不可用。
//
// 不含成功率/延迟: 那些来自 relay 的进程内指标, 而本包不 import relay。处理器侧
// 用 relay.ModelScoreViews() 按 ChannelModelID 合并, 与 GET /api/v1/model/scores 同一模式。
func MarketCatalog(scope model.Scope) []model.MarketModel {
	// 自有分组: 按渠道模型主键汇总"已在哪些自有分组里", 供界面标"已加入"与重复提示。
	groupIDsByModel := marketGroupsOf(scope)

	byName := make(map[string]*model.MarketModel, channelModelCache.Len())
	seenModel := make(map[int]bool, channelModelCache.Len())
	// 展示名取出现次数最多的原写法: 上游对同一模型可能大小写不一致(deepseek-v4.1-flash / DeepSeek-V4.1-Flash),
	// 折叠成一屏一行后, 展示名不该取决于缓存遍历顺序。
	nameVotes := make(map[string]map[string]int, channelModelCache.Len())
	for _, grant := range channelGrantCache.GetAll() {
		if seenModel[grant.ChannelModelID] {
			continue
		}
		pool, ok := channelModelPoolOf(grant.ChannelModelID)
		if !ok {
			continue
		}
		// 供给侧隔离: 与对外候选同一道闸门, 含过审位。归属者与管理员也一视同仁 ——
		// 广场是"我能买到什么", 未发布/未过审的自家渠道属于渠道管理页的视野。
		if !pool.Channel.Shared || pool.Channel.ReviewStatus != model.ChannelReviewApproved || !pool.ChannelModel.Listed {
			continue
		}
		seenModel[grant.ChannelModelID] = true
		key := strings.ToLower(pool.ChannelModel.Name)
		channel := marketChannelOfPool(pool)

		if byName[key] == nil {
			byName[key] = &model.MarketModel{
				Name:     pool.ChannelModel.Name,
				Brand:    MarketBrandOf(pool.ChannelModel.Name),
				Channels: make([]model.MarketChannel, 0, 4),
				InGroups: []int{},
			}
			nameVotes[key] = make(map[string]int, 2)
		}
		byName[key].Channels = append(byName[key].Channels, channel)
		nameVotes[key][pool.ChannelModel.Name]++
		// 同一折叠行要把所有成员的归属并起来: 只要任一渠道的模型进了分组, 这个模型就"在分组里"。
		for _, groupID := range groupIDsByModel[pool.ChannelModel.ID] {
			if !containsInt(byName[key].InGroups, groupID) {
				byName[key].InGroups = append(byName[key].InGroups, groupID)
			}
		}
	}

	out := make([]model.MarketModel, 0, len(byName))
	for key, entry := range byName {
		entry.Name = marketDisplayName(nameVotes[key], entry.Name)
		sortMarketChannels(entry.Channels)
		// InGroups 缺失时也要给出空数组: 读取侧承诺集合字段不为 null。
		if entry.InGroups == nil {
			entry.InGroups = []int{}
		}
		out = append(out, *entry)
	}
	// 定序按名称: 服务端已按 sort 参数定序时处理器会重排, 这里的缺省序只是稳定基准。
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// marketChannelOfPool 把一个渠道模型池转成广场挂牌行。
//
// 与 poolCandidateOf 取同一份价格与可用性(内部共用 grantLedgerPrices / poolAvailability),
// 但字段集更小: 渠道真名、凭据名、归属用户一律不出 —— 广场是面向全部登录用户的公开列表,
// 暴露面只能比分组页候选更小, 不能更大。
func marketChannelOfPool(pool channelModelPool) model.MarketChannel {
	parts := grantParts{Channel: pool.Channel, ChannelKey: pool.CanonicalKey, ChannelModel: pool.ChannelModel}
	_, _, currency, userLLM, userMedia, fxOK := grantLedgerPrices(parts)
	return model.MarketChannel{
		ChannelGrantID:    pool.CanonicalGrant.ID,
		ChannelModelID:    pool.ChannelModel.ID,
		ChannelCode:       grantDisplayName(pool.Channel),
		KeyCount:          pool.KeyCount,
		AvailableKeyCount: pool.AvailableKeyCount,
		Available:         poolAvailability(pool, fxOK),
		StatusReason:      marketPoolStatusReason(pool, fxOK),
		UserPrice:         userLLM,
		UserMedia:         userMedia,
		Kind:              pool.ChannelModel.Kind,
		PriceCurrency:     currency,
		FxMissing:         !fxOK,
		Unpriced:          isZeroLLMPrice(userLLM) && isZeroMediaPrice(userMedia),
	}
}

// marketPoolStatusReason 给出不可用/需提示的原因, 多因并存时按优先级取一条(与设计稿 §3.5 徽章表一致):
// 牌价缺失 > 渠道停用 > 凭据停用 > 熔断中 > 未定价。
func marketPoolStatusReason(pool channelModelPool, fxOK bool) string {
	switch {
	case !fxOK:
		return model.MarketStatusFxMissing
	case !pool.Channel.Enabled:
		return model.MarketStatusDisabled
	case isCircuitBroken(pool.Channel.DisabledUntil):
		// 渠道级 DisabledUntil 有两重语义: 手动停用之外, 额度暂停(ChannelQuotaPaused)也折进这一列。
		return model.MarketStatusDisabled
	case !pool.HasEnabledKey:
		return model.MarketStatusKeyDisabled
	case pool.AvailableKeyCount == 0, isCircuitBroken(pool.ChannelModel.DisabledUntil):
		return model.MarketStatusBreaker
	case isZeroLLMPrice(pool.ChannelModel.SupplyPrice) && isZeroMediaPrice(pool.ChannelModel.MediaSupply):
		return model.MarketStatusUnpriced
	}
	return ""
}

// sortMarketChannels 定序挂牌行: 可用优先 → 价格升 → 渠道编码升。
//
// 定序在服务端一次定稿, 前端不再重排: 广场的"最低价/渠道数"角标与排序逻辑若分散在前后端两处,
// 必然出现两套顺序不一致(与分组页候选列表"顺序须由此处定稿"的理由相同)。
func sortMarketChannels(channels []model.MarketChannel) {
	sort.SliceStable(channels, func(i, j int) bool {
		if channels[i].Available != channels[j].Available {
			return channels[i].Available
		}
		if pi, pj := channels[i].SortPrice(), channels[j].SortPrice(); pi != pj {
			return pi < pj
		}
		return channels[i].ChannelCode < channels[j].ChannelCode
	})
}

// marketDisplayName 从同名的多种原写法里挑出现次数最多的; 次数相同则取字典序最小, 保证结果稳定。
func marketDisplayName(votes map[string]int, fallback string) string {
	best, bestCount := fallback, -1
	for name, count := range votes {
		if count > bestCount || (count == bestCount && name < best) {
			best, bestCount = name, count
		}
	}
	return best
}

// marketGroupsOf 返回「授权主键 → 我已把它加进哪些自有分组 id」。
//
// 只含自有分组: 分组严格按用户私有(GroupList 按 scope.ID 过滤), 管理员也看不到别人的分组,
// 因此这里的"已加入"角标对任何角色都只反映他自己的配置。未命中的授权不出现在 map 里(调用方拿 nil 切片)。
// containsInt 报告集合里是否已有该值。折叠汇总分组角标时用它去重。
func containsInt(values []int, target int) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// marketGroupsOf 返回「渠道模型主键 → 我已把它加进哪些自有分组 id」。
func marketGroupsOf(scope model.Scope) map[int][]int {
	groups := GroupList(scope)
	out := make(map[int][]int, 0)
	for _, group := range groups {
		for _, item := range group.Items {
			modelID := item.ChannelModelID
			if modelID == 0 {
				continue
			}
			if !containsInt(out[modelID], group.ID) {
				out[modelID] = append(out[modelID], group.ID)
			}
		}
	}
	for modelID, ids := range out {
		sort.Ints(ids)
		out[modelID] = ids
	}
	return out
}
