package task

import "github.com/alvindingpeng/switchyard/internal/model"

// 后台任务名: 调度登记、失败告警与运维展示共用同一份常量, 避免各处手写字符串漂移。
// 周期类任务的名字尽量与设置键解耦; 只有 TaskPriceUpdate 与设置键同名(便于按设置热更新)。
const (
	TaskPriceUpdate             = string(model.SettingKeyModelInfoUpdateInterval) // 任务名与设置键同名, 便于按设置热更新。
	TaskStatsSave               = "stats_save"
	TaskCleanLLM                = "clean_llm"
	TaskBillingRollback         = "billing_rollback"           // 回滚超时未结算的余额预扣。
	TaskBillingReconcile        = "billing_reconcile"          // 每日核对计费明细与预扣。
	TaskBillingRecovery         = "billing_recovery"           // 重试持久入队但尚未完成的计费结算(启动即跑 + 周期跑)。
	TaskLogArchive              = "log_archive"                // 归档并清理超期日志。
	TaskAuditArchive            = "audit_archive"              // 归档并清理超期审计记录(留存期独立于调用日志)。
	TaskAutoBackup              = "auto_backup"                // 定时一致性备份。
	TaskChannelHealth           = "channel_health"             // 低频渠道健康探测。
	TaskAlertRedeliver          = "alert_redeliver"            // 告警补发: 外发失败的告警按退避重试, 直到送达或达上限。
	TaskChannelTrustEval        = "channel_trust_eval"         // 渠道观察期评估: 达标转正, 不达标降级。
	TaskChannelQuality          = "channel_quality_snapshot"   // 渠道质量日快照: 昨日流量与探测可用率固化成一行。
	TaskChannelAutoAdd          = "channel_model_autoadd"      // 渠道模型后台自动添加: 周期复查上游模型清单并并入。
	TaskSettlementDaily         = "settlement_daily"           // 每小时补近七个已结束日的未成功结算, 持久 checkpoint; 已定稿不动。
	TaskUpdateCheck             = "update_check"               // 检查本分支 Release 是否有新版本。
	TaskVideoJobCleanup         = "video_job_cleanup"          // 清理过期的生视频任务归属。
	TaskBreakerProbe            = "breaker_probe"              // 熔断恢复探测: 验证到期的熔断成员健康后才完全解除。
	TaskTicketAutoClose         = "ticket_auto_close"          // 工单自动关闭: resolved 停留满 3 天(按 resolved_at 计时)自动关闭。
	TaskWebhookDispatch         = "webhook_dispatch"           // Webhook 投递 worker: 每数秒批量有界处理到期投递, 原子 lease 抢占。
	TaskWebhookCleanup          = "webhook_cleanup"            // Webhook 队列/日志容量控制: 保留期清理 + 每订阅容量收敛。
	TaskRateLimitUsageRetention = "rate_limit_usage_retention" // 清理超期的限流小时用量汇总。
	TaskArchiveRetention        = "archive_retention"          // 清理超期的日志/审计归档 NDJSON 文件。
	TaskBillingRetention        = "billing_retention"          // 归档并清理超期的四张资金表(明细/流水/预扣/结算任务)。
	TaskWatchdogAlert           = "watchdog_alert"             // 外部看门狗日志巡检。
	TaskFxRateUpdate            = "fx_rate_update"             // 采集牌价并落 fx_rates 快照(结算折算依据)。
	TaskAccountTokenRefresh     = "account_token_refresh"      // 刷新导入的上游账号令牌(仅 oauth 类; cookie 类无续期能力)。
	TaskWithdrawApproveTimeout  = "withdraw_approve_timeout"   // 撤销审批通过后超时仍未打款的提现单(解冻回可提)。
	TaskRechargeExpire          = "recharge_expire"            // 关闭超时未支付的充值单, 不再只靠下单/列表时懒执行。
	TaskChannelBalanceProbe     = "channel_balance_probe"      // 定时主动探测兼容渠道的上游 Key 余额。
	TaskPluginDailyCheckin      = "plugin_daily_checkin"       // 插件供应商渠道定时每日签到（由插件 auth.checkin 提供）。
	TaskPluginHostWatchdog      = "plugin_host_watchdog"       // 插件宿主子进程健康巡检与异常自动拉起。
	TaskDBOptimize              = "db_optimize"                // SQLite 低峰期 WAL 检查点与 PRAGMA optimize。
	TaskSpendAnomaly            = "spend_anomaly"              // 每 5 分钟巡检 API Key 异常消费突增并告警/自动冻结。
	TaskQuotaPackAutoRenew      = "quota_pack_auto_renew"      // 每 10 分钟执行到期额度包清理与自动续订。
)
