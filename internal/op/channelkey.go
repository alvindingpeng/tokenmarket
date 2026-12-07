package op

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
)

func AvailableChannelKeys(channelID int) []model.ChannelKey {
	now := time.Now()
	keys := ChannelKeysByChannel(channelID)
	keys = slices.DeleteFunc(keys, func(key model.ChannelKey) bool {
		return !key.Enabled || isCircuitBroken(key.DisabledUntil) || IsChannelKeyQuotaExhausted(key, now)
	})
	slices.SortFunc(keys, func(left, right model.ChannelKey) int {
		if order := cmp.Compare(left.Priority, right.Priority); order != 0 {
			return order
		}
		return cmp.Compare(left.ID, right.ID)
	})
	return keys
}

func AvailableRotationKeys(channel model.Channel, modelID int, protocols model.Protocol) []model.ChannelKey {
	keys := AvailableChannelKeys(channel.ID)
	if channel.Dialect.Subscribable() {
		return keys
	}
	granted := make(map[int]bool)
	for _, grant := range channelGrantCache.GetAll() {
		if grant.ChannelModelID == modelID && (protocols == 0 || grant.Protocols&protocols != 0) {
			granted[grant.ChannelKeyID] = true
		}
	}
	return slices.DeleteFunc(keys, func(key model.ChannelKey) bool { return !granted[key.ID] })
}

// AvailableRotationKeysByPreference splits available keys for (channel, modelID) into exact
// protocol matches and compatible fallback keys (when conversion is valid), returning each key's
// effective ChannelGrant for outbound construction.
func AvailableRotationKeysByPreference(channel model.Channel, modelID int, wantProtocol model.Protocol) (exact []model.ChannelKey, fallback []model.ChannelKey, grantByKey map[int]model.ChannelGrant) {
	keys := AvailableChannelKeys(channel.ID)
	grantByKey = make(map[int]model.ChannelGrant, len(keys))
	var grantsForModel []model.ChannelGrant
	for _, grant := range channelGrantCache.GetAll() {
		if grant.ChannelModelID == modelID {
			grantsForModel = append(grantsForModel, grant)
		}
	}
	var canonicalGrant model.ChannelGrant
	for _, grant := range grantsForModel {
		if canonicalGrant.ID == 0 || grant.ID < canonicalGrant.ID {
			canonicalGrant = grant
		}
		grantByKey[grant.ChannelKeyID] = grant
	}
	if channel.Dialect.Subscribable() {
		for _, key := range keys {
			if _, ok := grantByKey[key.ID]; !ok && canonicalGrant.ID != 0 {
				g := canonicalGrant
				g.ChannelKeyID = key.ID
				grantByKey[key.ID] = g
			}
		}
		return keys, nil, grantByKey
	}

	const textConvertibleMask = model.ProtocolAnthropicMessage |
		model.ProtocolOpenAIResponse |
		model.ProtocolOpenAIChatCompletion |
		model.ProtocolGeminiCLI |
		model.ProtocolXunfeiSparkWS

	exact = make([]model.ChannelKey, 0, len(keys))
	fallback = make([]model.ChannelKey, 0, len(keys))
	for _, key := range keys {
		grant, ok := grantByKey[key.ID]
		if !ok {
			continue
		}
		if wantProtocol == 0 || grant.Protocols&wantProtocol != 0 {
			exact = append(exact, key)
			continue
		}
		if wantProtocol == model.ProtocolOpenAIImage || wantProtocol == model.ProtocolOpenAIVideo {
			continue
		}
		if wantProtocol == model.ProtocolOpenAIEmbedding || wantProtocol == model.ProtocolOpenAIAudio {
			if (channel.Dialect == "" || channel.Dialect == model.DialectGeneric) && grant.Protocols&model.ProtocolOpenAIChatCompletion != 0 {
				fallback = append(fallback, key)
			}
			continue
		}
		if grant.Protocols&textConvertibleMask != 0 {
			fallback = append(fallback, key)
		}
	}
	return exact, fallback, grantByKey
}

// AvailableRotationKeysForRequest returns all available keys for (channel, modelID) compatible with wantProtocol,
// with exact-protocol keys ordered before cross-protocol fallbacks.
func AvailableRotationKeysForRequest(channel model.Channel, modelID int, wantProtocol model.Protocol) ([]model.ChannelKey, map[int]model.ChannelGrant) {
	exact, fallback, grantByKey := AvailableRotationKeysByPreference(channel, modelID, wantProtocol)
	if len(fallback) == 0 {
		return exact, grantByKey
	}
	combined := make([]model.ChannelKey, 0, len(exact)+len(fallback))
	combined = append(combined, exact...)
	combined = append(combined, fallback...)
	return combined, grantByKey
}

// ChannelModelGrantedKeyCount returns the number of enabled keys eligible to serve modelID on channel.
func ChannelModelGrantedKeyCount(channel model.Channel, modelID int) int {
	if channel.Dialect.Subscribable() {
		count := 0
		for _, key := range ChannelKeysByChannel(channel.ID) {
			if key.Enabled {
				count++
			}
		}
		return count
	}
	granted := make(map[int]bool)
	for _, grant := range channelGrantCache.GetAll() {
		if grant.ChannelModelID == modelID {
			granted[grant.ChannelKeyID] = true
		}
	}
	count := 0
	for keyID := range granted {
		if key, ok := channelKeyCache.Get(keyID); ok && key.Enabled {
			count++
		}
	}
	return count
}

// ChannelKeysByChannel 返回一个渠道的全部凭据(含已停用), 供按凭据名或凭据 ID 反查凭据的调用方使用,
// 例如生视频任务归属: 创建时记下实际凭据 ID, 查询与取消时按它还原同一把凭据。
// 返回的副本带凭据明文, 只能用于构造上游请求: 严禁写入持久化记录、日志或 API 响应。
func ChannelKeysByChannel(channelID int) []model.ChannelKey {
	keys := make([]model.ChannelKey, 0, 4)
	for _, key := range channelKeyCache.GetAll() {
		if key.ChannelID == channelID {
			keys = append(keys, key)
		}
	}
	return keys
}

// ChannelKeyLookup 按主键取回凭据, 不做可用性过滤。已创建的视频任务即使凭据停用仍须使用原凭据查询。
func ChannelKeyLookup(id int) (model.ChannelKey, error) {
	key, ok := channelKeyCache.Get(id)
	if !ok {
		return model.ChannelKey{}, fmt.Errorf("channel key not found")
	}
	return key, nil
}

// ChannelGrantLookup 按主键取授权并补齐模型与凭据, 不做可用性过滤。
// ChannelGrantGet 面向转发: 凭据停用即拒绝, 保证拿到即可直接转发。任务归属回查(生视频任务的查询与取消)
// 必须能定位创建时的授权, 即使它绑定的凭据后来被停用 —— 任务只在创建它的那把凭据名下可见,
// 换一把"可用"凭据去查只会把「查无此任务」伪装成上游的答复, 停用与否由调用方按场景定夺。
func ChannelGrantLookup(id int) (model.ChannelGrant, error) {
	grant, ok := channelGrantCache.Get(id)
	if !ok {
		return model.ChannelGrant{}, fmt.Errorf("channel grant not found")
	}
	channelModel, ok := channelModelCache.Get(grant.ChannelModelID)
	if !ok {
		return model.ChannelGrant{}, fmt.Errorf("channel model %d not found", grant.ChannelModelID)
	}
	grant.ChannelModel = &channelModel
	if channelKey, ok := channelKeyCache.Get(grant.ChannelKeyID); ok {
		grant.ChannelKey = &channelKey
	}
	return grant, nil
}
