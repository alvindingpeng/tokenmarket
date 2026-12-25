package op

import (
	"context"
	"fmt"
	"time"

	"github.com/alvindingpeng/switchyard/internal/alert"
	"github.com/alvindingpeng/switchyard/internal/model"
)

// 熔断类告警。
//
// 凭据与渠道模型被熔断过去只写进库里的 disabled_until 字段, 管理员只能自己发现"某家渠道怎么不接量了"。
// 熔断本身就是一次自动降级决策, 必须让管理员知道: 哪家渠道、哪个凭据/模型、什么错误、停到几点。

// raiseKeyBreakerAlert 在凭据被熔断时告警。
//
// reason 里带凭据名与错误类型而不带时间: 去重按 (渠道, kind, reason) 精确匹配,
// 掺入熔断时刻会让每一轮失败都变成一条新告警, 十秒内推爆管理员的手机。
func raiseKeyBreakerAlert(key model.ChannelKey, errorType string, until time.Time, threshold int, trips int) {
	subject := channelName(key.ChannelID)
	minutes := int(time.Until(until).Round(time.Minute) / time.Minute)
	if minutes < 1 {
		minutes = 1
	}
	RaiseAlertFacts(context.Background(), AlertFacts{
		ChannelID: key.ChannelID,
		Subject:   subject,
		Kind:      "key_disabled",
		Reason:    fmt.Sprintf("channel key %s disabled by circuit breaker: %s", key.Name, errorType),
		Fields: []alert.Field{
			{Label: "渠道", Value: subject},
			{Label: "凭据", Value: fmt.Sprintf("%s (#%d)", key.Name, key.ID)},
			{Label: "错误类型", Value: errorClassLabel(errorType)},
			{Label: "熔断时长", Value: fmt.Sprintf("%d 分钟", minutes)},
			{Label: "自动恢复", Value: until.Format("2006-01-02 15:04:05")},
			{Label: "触发计数", Value: formatBreakerTrigger(threshold)},
			{Label: "累计熔断", Value: fmt.Sprintf("第 %d 次(成功后清零)", trips)},
		},
	})
}

// raiseModelBreakerAlert 在渠道模型被熔断时告警。
func raiseModelBreakerAlert(channelModel model.ChannelModel, errorType string, until time.Time, threshold int, trips int) {
	subject := channelName(channelModel.ChannelID)
	minutes := int(time.Until(until).Round(time.Minute) / time.Minute)
	if minutes < 1 {
		minutes = 1
	}
	RaiseAlertFacts(context.Background(), AlertFacts{
		ChannelID: channelModel.ChannelID,
		Subject:   subject,
		Kind:      "model_disabled",
		Reason:    fmt.Sprintf("channel model %s disabled by circuit breaker: %s", channelModel.Name, errorType),
		Fields: []alert.Field{
			{Label: "渠道", Value: subject},
			{Label: "渠道模型", Value: fmt.Sprintf("%s (#%d)", channelModel.Name, channelModel.ID)},
			{Label: "错误类型", Value: errorClassLabel(errorType)},
			{Label: "熔断时长", Value: fmt.Sprintf("%d 分钟", minutes)},
			{Label: "自动恢复", Value: until.Format("2006-01-02 15:04:05")},
			{Label: "触发计数", Value: formatBreakerTrigger(threshold)},
		},
	})
}

// formatBreakerTrigger 说明这次熔断是被哪条规则放大的: 计数阈值, 还是鉴权/额度的立即熔断。
func formatBreakerTrigger(threshold int) string {
	if threshold <= 0 {
		return "凭据失效/额度耗尽立即熔断(无计数阈值)"
	}
	return fmt.Sprintf("连续错误达到阈值 %d 次", threshold)
}

// channelName 返回渠道的真实名称; 渠道已被删除或缓存未命中时退化成 ID, 不让告警反过来丢信息。
func channelName(channelID int) string {
	if channelID <= 0 {
		return ""
	}
	if channel, err := ChannelGet(channelID); err == nil && channel.Name != "" {
		return channel.Name
	}
	return fmt.Sprintf("渠道 #%d", channelID)
}

// raiseKeyDegradeAlert 在凭据多次熔断达到降级阈值时告警。
//
// 与 raiseKeyBreakerAlert 区分: 熔断告警是"本次停多久", 降级告警是"累计停太多次了"。
func raiseKeyDegradeAlert(key model.ChannelKey, trips int, threshold int) {
	subject := channelName(key.ChannelID)
	RaiseAlertFacts(context.Background(), AlertFacts{
		ChannelID: key.ChannelID,
		Subject:   subject,
		Kind:      "key_degraded",
		Reason:    fmt.Sprintf("channel key %s reached degradation threshold (breaker trips: %d)", key.Name, trips),
		Fields: []alert.Field{
			{Label: "渠道", Value: subject},
			{Label: "凭据", Value: fmt.Sprintf("%s (#%d)", key.Name, key.ID)},
			{Label: "累计熔断", Value: fmt.Sprintf("%d 次", trips)},
			{Label: "降级阈值", Value: fmt.Sprintf("%d 次", threshold)},
			{Label: "建议", Value: "考虑手动降低该凭据优先级或暂时禁用该渠道"},
		},
	})
}

// raiseModelDegradeAlert 在渠道模型多次熔断达到降级阈值时告警。
func raiseModelDegradeAlert(channelModel model.ChannelModel, trips int, threshold int) {
	subject := channelName(channelModel.ChannelID)
	RaiseAlertFacts(context.Background(), AlertFacts{
		ChannelID: channelModel.ChannelID,
		Subject:   subject,
		Kind:      "model_degraded",
		Reason:    fmt.Sprintf("channel model %s reached degradation threshold (breaker trips: %d)", channelModel.Name, trips),
		Fields: []alert.Field{
			{Label: "渠道", Value: subject},
			{Label: "渠道模型", Value: fmt.Sprintf("%s (#%d)", channelModel.Name, channelModel.ID)},
			{Label: "累计熔断", Value: fmt.Sprintf("%d 次", trips)},
			{Label: "降级阈值", Value: fmt.Sprintf("%d 次", threshold)},
			{Label: "建议", Value: "考虑手动降低该模型优先级或暂时禁用该渠道"},
		},
	})
}

// raiseChannelOutageAlert 在多模型普遍故障触发渠道级短暂停时告警。
func raiseChannelOutageAlert(channelID, brokenCount, activeCount int, until time.Time) {
	subject := channelName(channelID)
	minutes := int(time.Until(until).Round(time.Minute) / time.Minute)
	if minutes < 1 {
		minutes = 1
	}
	RaiseAlertFacts(context.Background(), AlertFacts{
		ChannelID: channelID,
		Subject:   subject,
		Kind:      "channel_outage",
		Reason:    fmt.Sprintf("channel %s paused due to widespread model outage (%d/%d models broken)", subject, brokenCount, activeCount),
		Fields: []alert.Field{
			{Label: "渠道", Value: subject},
			{Label: "故障模型比例", Value: fmt.Sprintf("%d / %d", brokenCount, activeCount)},
			{Label: "暂停时长", Value: fmt.Sprintf("%d 分钟", minutes)},
			{Label: "自动恢复", Value: until.Format("2006-01-02 15:04:05")},
		},
	})
}

// raisePluginAccountAlert 在插件账号鉴权失效或额度耗尽/过低时发出告警。
func raisePluginAccountAlert(channelID int, keyName, provider, kind, reason string) {
	subject := channelName(channelID)
	RaiseAlertFacts(context.Background(), AlertFacts{
		ChannelID: channelID,
		Subject:   subject,
		Kind:      kind,
		Reason:    fmt.Sprintf("plugin %s key %s: %s", provider, keyName, reason),
		Fields: []alert.Field{
			{Label: "渠道", Value: subject},
			{Label: "插件供应商", Value: provider},
			{Label: "账号凭据", Value: keyName},
			{Label: "详情", Value: reason},
		},
	})
}
