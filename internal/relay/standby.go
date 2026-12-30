package relay

import (
	"slices"
	"strconv"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/tidwall/gjson"
)

type standbyRetry struct {
	lastError error
	failures  int
	exhausted bool
	failed    scoreRetryState
}

// reserveStandby keeps the grant out of normal routing, including canary and
// recovery probes, while retaining its ID for cooldown tracking.
func reserveStandby(group model.Group) (model.Group, model.GroupItem) {
	if group.Mode == model.GroupModeManual || group.RelayConfig.StandbyGrantID == 0 || len(group.Items) < 2 {
		return group, model.GroupItem{}
	}
	standbyModelID := 0
	if grant, err := op.ChannelGrantLookup(group.RelayConfig.StandbyGrantID); err == nil {
		standbyModelID = grant.ChannelModelID
	}
	for i, item := range group.Items {
		if item.ChannelGrantID == group.RelayConfig.StandbyGrantID || (standbyModelID != 0 && item.ChannelModelID == standbyModelID) {
			group.Items = slices.Clone(group.Items)
			group.Items[i].Available = false
			group.StandbyItemID = item.ID
			return group, item
		}
	}
	return group, model.GroupItem{}
}

func (s *standbyRetry) record(item model.GroupItem, class ErrorClass, err error, pooled bool) {
	s.failures++
	s.lastError = err
	s.failed.exclude(item, class == ErrorClassQuota && !pooled)
}

func (s *standbyRetry) eligible(group model.Group, item model.GroupItem, protocol model.Protocol, body []byte, input, output int64, active bool) bool {
	if s.lastError == nil {
		return false
	}
	return s.eligibleCommon(group, item, protocol, body, input, output, active)
}

// eligibleForConcurrencyOverflow checks whether the standby member can safely
// absorb overflow traffic when all primary candidates hit max_concurrency,
// without requiring a prior upstream error.
func (s *standbyRetry) eligibleForConcurrencyOverflow(group model.Group, item model.GroupItem, protocol model.Protocol, body []byte, input, output int64, active bool) bool {
	if isStatefulOrSignedContinuation(body, protocol) {
		return false
	}
	return s.eligibleCommon(group, item, protocol, body, input, output, active)
}

func (s *standbyRetry) eligibleCommon(group model.Group, item model.GroupItem, protocol model.Protocol, body []byte, input, output int64, active bool) bool {
	if item.ID == 0 || !item.Available || s.failed.excludes(item) ||
		upstreamItemLimited(item) || upstreamItemBlockedByPolicy(item) || item.Protocols&protocol == 0 {
		return false
	}
	state := RouteStateOf(group)
	if state.Cooldowns[item.ID] > time.Now().UnixMilli() || state.ProbeItemID == item.ID {
		return false
	}
	task := classifyAuto(body, protocol, input, output)
	if task.name == AutoTaskUnsupported || task.signedHistory {
		return false
	}
	// Encrypted Responses reasoning belongs to the upstream that issued it.
	if protocol == model.ProtocolOpenAIResponse {
		for _, part := range gjson.GetBytes(body, "input").Array() {
			if part.Get("encrypted_content").String() != "" {
				return false
			}
		}
	}
	grant, err := op.ChannelGrantForRouting(item.ChannelGrantID)
	if err != nil || item.Protocols&protocol == 0 || grant.ChannelModel.Kind != model.MediaKindText {
		return false
	}
	if active && autoCircuitOpen(group.ID, task.name) {
		return false
	}
	if active || task.name == AutoTaskTool {
		group.Items = []model.GroupItem{item}
		eligible, _ := autoCandidates(group, task)
		return len(eligible.Items) == 1
	}
	reason := autoTokenExclusion(grant.ChannelModel, task, group.RelayConfig.AutoContextOverrides[strconv.Itoa(item.ChannelGrantID)])
	if reason == "auto_context_unknown" {
		exceeded, _, _ := checkContextLimit(grant.ChannelModel.Name, body)
		return !exceeded
	}
	return reason == ""
}

// isStatefulOrSignedContinuation reports whether a request contains upstream-bound
// state or signed reasoning blocks that cannot safely switch to a different channel.
func isStatefulOrSignedContinuation(body []byte, protocol model.Protocol) bool {
	return !canReplayWithAnotherKey(body, protocol)
}

func isStatefulResponsesRequest(body []byte, protocol model.Protocol) bool {
	if protocol != model.ProtocolOpenAIResponse {
		return false
	}
	return gjson.GetBytes(body, "previous_response_id").Exists() || gjson.GetBytes(body, "conversation").Exists()
}

func canReplayWithAnotherKey(body []byte, protocol model.Protocol) bool {
	switch protocol {
	case model.ProtocolOpenAIResponse:
		if gjson.GetBytes(body, "previous_response_id").Exists() || gjson.GetBytes(body, "conversation").Exists() {
			return false
		}
		for _, part := range gjson.GetBytes(body, "input").Array() {
			if part.Get("encrypted_content").Exists() {
				return false
			}
		}
	case model.ProtocolAnthropicMessage:
		for _, message := range gjson.GetBytes(body, "messages").Array() {
			for _, block := range message.Get("content").Array() {
				if kind := block.Get("type").String(); kind == "thinking" || kind == "redacted_thinking" {
					return false
				}
			}
		}
	}
	return true
}
