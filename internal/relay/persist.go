package relay

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/charmbracelet/log"
	"github.com/looplj/axonhub/llm"
)

// 请求 ID 以启动时刻的 Unix 秒为基数: 跨进程重启唯一, 且不超出前端 number 安全整数范围。
var bootIDBase = uint64(time.Now().Unix()) * 1_000_000

// nextRequestID 生成全局唯一请求 ID。
func nextRequestID() uint64 { return bootIDBase + idSeq.Add(1) }

// rowLocked 生成请求的持久化行快照; 调用方必须持有锁。
func (r *RequestState) rowLocked() model.RelayRequest {
	events, _ := json.Marshal(r.RouteEvents)
	cached, writeCached := int64(0), int64(0)
	if r.Usage.PromptTokensDetails != nil {
		cached = r.Usage.PromptTokensDetails.CachedTokens
		writeCached = r.Usage.PromptTokensDetails.WriteCachedTokens
	}
	return model.RelayRequest{
		ID:                   r.ID,
		ClientIP:             r.ClientIP,
		ClientCountry:        r.ClientCountry,
		UpstreamTiming:       r.roundTiming, // 含 EgressID, 由 setRoundEgress 写入
		UserID:               r.UserID,
		APIKeyID:             r.apiKeyID,
		APIKeyName:           r.APIKeyName,
		GroupID:              r.GroupID,
		AutoTask:             r.AutoTask,
		AutoMode:             r.AutoMode,
		UsageSource:          r.UsageSource,
		Model:                r.Model,
		ReasoningEffort:      r.ReasoningEffort,
		Protocol:             int(r.Protocol),
		Status:               string(r.Status),
		StartedAt:            r.StartedAt,
		FinishedAt:           finishedAtOf(r),
		DurationNs:           int64(r.Duration),
		FirstTokenDurationNs: int64(r.FirstTokenDuration),
		StreamDurationNs:     int64(r.StreamDuration),
		ResponseDurationNs:   int64(r.ResponseDuration),
		Round:                r.Round,
		PromptTokens:         r.Usage.PromptTokens,
		CompletionTokens:     r.Usage.CompletionTokens,
		CachedTokens:         cached,
		CacheWriteTokens:     writeCached,
		Cost:                 r.Cost,
		SupplyCost:           r.SupplyCost,
		UserCharge:           r.UserCharge,
		Profit:               r.Profit,
		OutputChars:          r.OutputChars,
		TargetChannelKey:     r.TargetChannelKey,
		TargetChannelCode:    r.TargetChannelCode,
		TargetModel:          r.TargetModel,
		TargetProtocol:       int(r.TargetProtocol),
		Error:                r.Error,
		RequestBody:          maskedBody(r.requestBody),
		ResponseBody:         maskedBody(r.responseBody),
		RouteEvents:          string(events),
	}
}

// finishedAtOf 终态请求给出结束时间, 运行中零值。
func finishedAtOf(r *RequestState) time.Time {
	if r.Status == StatusRunning || r.Status == StatusCommitted {
		return time.Time{}
	}
	return r.StartedAt.Add(r.Duration)
}

// maskedBody 对保存的正文按系统配置脱敏, 关闭正文保存时置空。
func maskedBody(body string) string {
	if !op.ShouldStoreBody() {
		return ""
	}
	return op.MaskJSONBody(body)
}

// persistRequestLocked 落库请求快照; 写失败只告警, 不影响转发主流程。
// 终态定稿与初始登记为同步写, 保证服务被杀时日志不缺终态; 调用方必须持有锁。
func persistRequestLocked(r *RequestState) {
	if err := op.RelayRequestSave(r.rowLocked()); err != nil {
		log.Warnf("relay request persist failed: %v", err)
	}
}

// attemptRow 生成本轮上游尝试的持久化行。
func attemptRow(r *RequestState, itemID, channelID int, channelCode, targetModel string, protocol model.Protocol, startedAt time.Time, status, errText string) model.RelayRequestAttempt {
	explanation := r.routeDecision
	explanation.Phase = status
	// 主动请求的实际落地成员就是本轮尝试目标。把它写回结构化证据，后续汇总才能
	// 对照影子预测与真实结果，而不是只看到两边各自的模型名。
	if r.AutoMode == "active" && itemID != 0 {
		// attemptRow 的调用方已持有 RequestState 写锁；这里不能再次获取同一把
		// 非可重入锁，否则首轮转发会永久阻塞。
		explanation.Details = attachAutoActual(explanation.Details, r.autoPredictionDetails, itemID, targetModel, r.autoRouteAction)
	}
	// Keep the actual selection reason; the separate phase records attempt outcome.
	decision, _ := json.Marshal(explanation)
	return model.RelayRequestAttempt{
		RequestID:      r.ID,
		Round:          r.Round,
		GroupItemID:    itemID,
		ChannelID:      channelID,
		ChannelCode:    channelCode,
		TargetModel:    targetModel,
		TargetProtocol: int(protocol),
		StartedAt:      startedAt,
		DurationMs:     time.Since(startedAt).Milliseconds(),
		UpstreamTiming: r.roundTiming,
		Status:         status,
		Error:          errText,
		Decision:       string(decision),
	}
}

func attachAutoActual(decisionDetails, predictionDetails string, actualItemID int, actualModel, routeAction string) string {
	if decisionDetails == "" && predictionDetails == "" {
		return ""
	}
	var details map[string]any
	_ = json.Unmarshal([]byte(decisionDetails), &details)
	if details == nil {
		details = map[string]any{}
	}
	if predictionDetails != "" {
		var prediction any
		if json.Unmarshal([]byte(predictionDetails), &prediction) == nil {
			details["prediction"] = prediction
		}
	}
	if routeAction != "" {
		details["route_action"] = routeAction
	}
	details["actual_item_id"] = actualItemID
	details["actual_model"] = actualModel
	raw, _ := json.Marshal(details)
	return string(raw)
}

// routeDecisionReason 提供稳定的机器可读路由事件原因。
func routeDecisionReason(status string) string {
	switch status {
	case "limited":
		return "upstream_limit"
	case "success":
		return "upstream_success"
	case "timeout":
		return "upstream_timeout"
	case "failed":
		return "upstream_failure"
	case "canceled":
		return "request_canceled"
	default:
		return "route_selected"
	}
}

// persistAttempt 落库一次上游尝试; 写失败只告警。
func persistAttempt(row model.RelayRequestAttempt) {
	if err := op.RelayAttemptSave(row); err != nil {
		log.Warnf("relay attempt persist failed: %v", err)
	}
}

// rowToState 把持久化行还原为状态流同形状的请求状态, 供日志分页接口使用。
func rowToState(row model.RelayRequest) RequestState {
	var events []RouteEvent
	_ = json.Unmarshal([]byte(row.RouteEvents), &events)
	usage := llm.Usage{
		PromptTokens:     row.PromptTokens,
		CompletionTokens: row.CompletionTokens,
		TotalTokens:      row.PromptTokens + row.CompletionTokens,
	}
	if row.CachedTokens > 0 || row.CacheWriteTokens > 0 {
		usage.PromptTokensDetails = &llm.PromptTokensDetails{
			CachedTokens:      row.CachedTokens,
			WriteCachedTokens: row.CacheWriteTokens,
		}
	}
	return RequestState{
		RouteEvents:        events,
		ID:                 row.ID,
		ClientIP:           row.ClientIP,
		ClientCountry:      row.ClientCountry,
		Status:             Status(row.Status),
		StartedAt:          row.StartedAt,
		Duration:           time.Duration(row.DurationNs),
		FirstTokenDuration: time.Duration(row.FirstTokenDurationNs),
		StreamDuration:     time.Duration(row.StreamDurationNs),
		ResponseDuration:   time.Duration(row.ResponseDurationNs),
		UserID:             row.UserID,
		Model:              row.Model,
		ReasoningEffort:    row.ReasoningEffort,
		Protocol:           model.Protocol(row.Protocol),
		GroupID:            row.GroupID,
		AutoTask:           row.AutoTask,
		AutoMode:           row.AutoMode,
		APIKeyName:         row.APIKeyName,
		Usage:              usage,
		Cost:               row.Cost,
		OutputChars:        row.OutputChars,
		Round:              row.Round,
		TargetChannelKey:   row.TargetChannelKey,
		TargetChannelCode:  row.TargetChannelCode,
		TargetModel:        row.TargetModel,
		TargetProtocol:     model.Protocol(row.TargetProtocol),
		Error:              row.Error,
	}
}

// 路由状态与指标的脏集, 由后台定时批量落库, 避免选路热路径同步写库。
var (
	persistDirtyMu sync.Mutex
	routeDirty     = make(map[int]bool)
	metricDirty    = make(map[memberMetricKey]bool)
	egressDirty    bool
	persistOnce    sync.Once
)

// markRouteDirty 标记分组路由状态待落库, 并确保后台刷盘协程已启动。
func markRouteDirty(groupID int) {
	persistDirtyMu.Lock()
	routeDirty[groupID] = true
	persistDirtyMu.Unlock()
	startPersistFlusher()
}

// markMetricDirty 标记成员指标待落库。
func markMetricDirty(groupID, itemID int) {
	persistDirtyMu.Lock()
	metricDirty[memberMetricKey{groupID: groupID, itemID: itemID}] = true
	persistDirtyMu.Unlock()
	startPersistFlusher()
}

// markEgressDirty 标记出口成绩待落库。
// 出口成绩没有分组维度, 整表一起覆盖写; 一次落库的成本与"哪些出口脏了"无关, 因此不做逐条标记。
func markEgressDirty() {
	persistDirtyMu.Lock()
	egressDirty = true
	persistDirtyMu.Unlock()
	startPersistFlusher()
}

func startPersistFlusher() {
	persistOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				FlushRoutePersist()
			}
		}()
	})
}

// FlushRoutePersist 将脏的路由状态、冷却与成员指标快照落库; 退出或测试时可显式调用。
func FlushRoutePersist() {
	persistDirtyMu.Lock()
	groups := make([]int, 0, len(routeDirty))
	for id := range routeDirty {
		groups = append(groups, id)
	}
	for key := range metricDirty {
		if !routeDirty[key.groupID] {
			groups = append(groups, key.groupID)
			routeDirty[key.groupID] = true
		}
	}
	routeDirty = make(map[int]bool)
	metricDirty = make(map[memberMetricKey]bool)
	flushEgress := egressDirty
	egressDirty = false
	persistDirtyMu.Unlock()

	if flushEgress {
		if err := op.EgressMetricsSave(egressMetricRecords()); err != nil {
			log.Warnf("egress metric persist failed: %v", err)
			// 写失败要重排: 否则这批成绩永远不会重试, 重启后又回到零样本。
			markEgressDirty()
			routePersistSettle(egressFailKey, err)
		} else {
			routePersistSettle(egressFailKey, nil)
		}
	}

	for _, groupID := range groups {
		routeMu.Lock()
		route := routes[groupID]
		var state model.RouteStateRecord
		var cooldowns []model.RouteCooldownRecord
		if route != nil {
			state = model.RouteStateRecord{
				GroupID:       groupID,
				CurrentItemID: route.CurrentItemID,
				ProbeItemID:   route.ProbeItemID,
				AffinityUntil: route.AffinityUntil,
				AffinityArmed: route.affinityArmed,
			}
			for itemID, until := range route.Cooldowns {
				cooldowns = append(cooldowns, model.RouteCooldownRecord{GroupID: groupID, ItemID: itemID, CooldownUntil: until})
			}
		}
		routeMu.Unlock()

		metricMu.Lock()
		var metrics []model.RouteMetricRecord
		for key, metric := range memberMetrics {
			if key.groupID != groupID {
				continue
			}
			metrics = append(metrics, model.RouteMetricRecord{
				GroupID:    groupID,
				ItemID:     key.itemID,
				EmaWaitMs:  metric.emaWaitMs,
				EmaSuccess: metric.emaSuccess,
				Samples:    metric.samples,
			})
		}
		metricMu.Unlock()

		if err := op.RouteSnapshotSave(state, cooldowns, metrics); err != nil {
			log.Warnf("route snapshot persist failed for group %d: %v", groupID, err)
			routePersistSettle(groupFailKey(groupID), err)
		} else {
			routePersistSettle(groupFailKey(groupID), nil)
		}
	}
}

// RestorePersist 启动时恢复路由状态与成员指标, 并把上次进程遗留的未完成请求标记为中断。
// 探测占用不恢复: 探测对应的是已随进程结束的在途请求, 重启后清零由新请求重新探测。
func RestorePersist() error {
	if err := op.RelayInterruptStale(); err != nil {
		log.Warnf("interrupt stale relay requests failed: %v", err)
	}
	states, cooldowns, metrics, err := op.RouteSnapshotLoadAll()
	if err != nil {
		return err
	}
	routeMu.Lock()
	for _, state := range states {
		cooldownMap := make(map[int]int64)
		for _, cooldown := range cooldowns {
			if cooldown.GroupID == state.GroupID && cooldown.CooldownUntil > time.Now().UnixMilli() {
				cooldownMap[cooldown.ItemID] = cooldown.CooldownUntil
			}
		}
		routes[state.GroupID] = &RouteState{
			GroupID:       state.GroupID,
			CurrentItemID: state.CurrentItemID,
			AffinityUntil: state.AffinityUntil,
			Cooldowns:     cooldownMap,
			affinityArmed: state.AffinityArmed,
		}
	}
	routeMu.Unlock()
	// 解析成员 → 渠道模型映射, 恢复后按「样本数最大的观测」播种每个渠道模型的全局指标:
	// 否则首个被访问的成员观测会单方面定下共享成绩, 一条陈旧小样本足以把整个模型钉死在 0 分。
	itemModels, err := op.RouteMetricItemChannelModels()
	if err != nil {
		log.Warnf("load item channel models failed: %v", err)
		itemModels = map[int]int{}
	}
	restoreMemberMetrics(metrics, itemModels)
	// 出口成绩与冷却: 没有它, 重启后每个出口都是"零样本", 选路退化成按权重定序 ——
	// 权重最高的线路哪怕早已不通, 也会在第一批请求里被优先选中。
	egressMetrics, err := op.EgressMetricsLoadAll()
	if err != nil {
		log.Warnf("load egress metrics failed: %v", err)
		egressMetrics = nil
	}
	restoreEgressMetrics(egressMetrics)
	// 已经删掉的出口留下的成绩行: 留着会让"有没有数据"的判断出现幽灵出口, 顺手清掉。
	if ids, err := op.EgressIDs(); err != nil {
		log.Warnf("load egress ids failed: %v", err)
	} else if err := op.EgressMetricsDeleteMissing(ids); err != nil {
		log.Warnf("prune stale egress metrics failed: %v", err)
	}
	log.Infof("route state restored: %d groups, %d metrics, %d egresses", len(states), len(metrics), len(egressMetrics))
	return nil
}
