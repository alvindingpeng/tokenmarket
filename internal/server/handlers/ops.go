package handlers

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/alert"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/relay"
	"github.com/alvindingpeng/switchyard/internal/server/auth"
	"github.com/alvindingpeng/switchyard/internal/server/middleware"
	"github.com/alvindingpeng/switchyard/internal/server/resp"
	"github.com/alvindingpeng/switchyard/internal/server/router"
	"github.com/alvindingpeng/switchyard/internal/task"
	"github.com/gin-gonic/gin"
)

func init() {
	router.NewGroupRouter("/api/v1/ops").
		Use(middleware.Auth()).
		AddRoute(
			router.NewRoute("/reconcile/run", http.MethodPost).
				Allow(model.RoleAdmin).
				Handle(runReconcile),
		).
		AddRoute(
			router.NewRoute("/reconcile/note", http.MethodPost).
				Allow(model.RoleAdmin).
				Handle(setReconcileNote),
		).
		AddRoute(
			router.NewRoute("/reconcile/list", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listReconcile),
		).
		AddRoute(
			router.NewRoute("/overview", http.MethodGet).
				Allow(model.RoleAdmin).Handle(opsOverview),
		).
		AddRoute(
			router.NewRoute("/latency", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listLatency),
		).
		AddRoute(
			router.NewRoute("/balance-flow", http.MethodGet).
				Handle(listBalanceFlow),
		).
		AddRoute(
			router.NewRoute("/log-lifecycle/run", http.MethodPost).
				Allow(model.RoleAdmin).
				Use(middleware.RequireStepUp()).
				Handle(runLogLifecycle),
		).
		AddRoute(
			router.NewRoute("/log-lifecycle/list", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listArchives),
		).
		AddRoute(
			router.NewRoute("/audit-lifecycle/run", http.MethodPost).
				Allow(model.RoleAdmin).
				Use(middleware.RequireStepUp()).
				Handle(runAuditLifecycle),
		).
		AddRoute(
			router.NewRoute("/audit-lifecycle/list", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listAuditArchives),
		).
		AddRoute(
			router.NewRoute("/billing-lifecycle/run", http.MethodPost).
				Allow(model.RoleAdmin).
				Use(middleware.RequireStepUp()).
				Handle(runBillingLifecycle),
		).
		AddRoute(
			router.NewRoute("/billing-lifecycle/list", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listBillingLifecycle),
		).
		AddRoute(
			router.NewRoute("/backup/run", http.MethodPost).
				Allow(model.RoleAdmin).
				Use(middleware.RequireStepUp()).
				Handle(runAutoBackup),
		).
		AddRoute(
			router.NewRoute("/backup/list", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listBackups),
		).
		AddRoute(
			router.NewRoute("/health/list", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listChannelHealth),
		).
		AddRoute(
			router.NewRoute("/health/run", http.MethodPost).
				Allow(model.RoleAdmin).
				Handle(runChannelHealth),
		).
		AddRoute(
			router.NewRoute("/alerts/list", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listChannelAlerts),
		).
		AddRoute(
			router.NewRoute("/alerts/rules", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listAlertRules),
		).
		AddRoute(
			router.NewRoute("/alerts/delivery", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(getAlertDelivery),
		).
		AddRoute(
			router.NewRoute("/alerts/undelivered", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listUndeliveredAlerts),
		).
		AddRoute(
			router.NewRoute("/alerts/redeliver", http.MethodPost).
				Allow(model.RoleAdmin).
				Handle(runAlertRedeliver),
		).
		AddRoute(
			router.NewRoute("/alerts/:id/requeue", http.MethodPost).
				Allow(model.RoleAdmin).
				Handle(runAlertRequeue),
		).
		AddRoute(
			router.NewRoute("/tasks", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listTaskStatus),
		).
		AddRoute(
			router.NewRoute("/tasks/:name/run", http.MethodPost).
				Allow(model.RoleAdmin).
				Handle(runTaskNow),
		).
		AddRoute(
			router.NewRoute("/silence/list", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listAlertSilence),
		).
		AddRoute(
			router.NewRoute("/silence/create", http.MethodPost).
				Allow(model.RoleAdmin).
				Use(middleware.RequireStepUp()).
				Handle(createAlertSilence),
		).
		AddRoute(
			router.NewRoute("/silence/:id", http.MethodDelete).
				Allow(model.RoleAdmin).
				Use(middleware.RequireStepUp()).
				Handle(deleteAlertSilence),
		).
		AddRoute(
			router.NewRoute("/metrics/token", http.MethodGet).
				Allow(model.RoleAdmin).
				Use(middleware.RequireStepUp()).
				Handle(getMetricsToken),
		).
		AddRoute(
			router.NewRoute("/metrics/token/rotate", http.MethodPost).
				Allow(model.RoleAdmin).
				Use(middleware.RequireStepUp()).
				Handle(rotateMetricsToken),
		).
		AddRoute(
			router.NewRoute("/metrics/reset", http.MethodPost).
				Allow(model.RoleAdmin).
				Handle(resetRouteMetrics),
		).
		AddRoute(
			router.NewRoute("/metrics/snapshot", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(metricsSnapshot),
		).
		AddRoute(
			router.NewRoute("/alerts/test-webhook", http.MethodPost).
				Allow(model.RoleAdmin).
				Handle(testAlertWebhook),
		).
		AddRoute(
			router.NewRoute("/alerts/test/:channel", http.MethodPost).
				Allow(model.RoleAdmin).
				Handle(testAlertChannel),
		).
		AddRoute(
			router.NewRoute("/auth-secret/rotate", http.MethodPost).
				Allow(model.RoleAdmin).
				Use(middleware.RequireStepUp()).
				Handle(rotateAuthSecret),
		)
}

// runReconcile 立即执行对账(最近若干天)。
func runReconcile(c *gin.Context) {
	days, _ := strconv.Atoi(c.DefaultQuery("days", "1"))
	results, err := op.ReconcileRun(context.Background(), days)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": results})
}

type reconcileNoteReq struct {
	Day  string `json:"day"`
	Note string `json:"note"` // 空串表示撤销处置。
}

// setReconcileNote 为某日对账写下/撤销人工处置说明。
// 只写 note/noted_at/noted_by 与状态, 差异数字一个都不动 —— 这是「查清了但改不了」的唯一出口。
func setReconcileNote(c *gin.Context) {
	var req reconcileNoteReq
	if err := c.ShouldBindJSON(&req); err != nil || req.Day == "" {
		resp.Error(c, http.StatusBadRequest, "day is required")
		return
	}
	actorID, _ := middleware.CurrentUser(c)
	record, err := op.ReconcileNoteSet(c.Request.Context(), req.Day, req.Note, actorID)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	action := "reconcile_note_set"
	if strings.TrimSpace(req.Note) == "" {
		action = "reconcile_note_clear"
	}
	// 审计只记长度与动作, 不抄正文: 正文可能很长, 且审计表要长期留存。
	audit(c, action, req.Day, fmt.Sprintf("note length %d", len(strings.TrimSpace(req.Note))))
	resp.Success(c, record)
}

// listReconcile 返回历史对账结果。
func listReconcile(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "30"))
	rows, err := op.ReconcileList(limit)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": rows})
}

// listBalanceFlow 返回余额流水; 归属者或管理员可查。
func listBalanceFlow(c *gin.Context) {
	userID, role := middleware.CurrentUser(c)
	if role == model.RoleAdmin {
		if target, err := strconv.Atoi(c.Query("user_id")); err == nil && target > 0 {
			userID = uint(target)
		}
	}
	// 非管理员固定查自己。
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	rows, err := op.BalanceFlowList(context.Background(), userID, limit)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": rows})
}

// runLogLifecycle 立即执行归档与清理。
func runLogLifecycle(c *gin.Context) {
	result, err := op.LogLifecycleRun(context.Background())
	if err != nil {
		// 手动触发失败也要进告警: 管理员点了"立即归档"却没成, 只回一个 500 容易被他当成页面卡住。
		op.RaiseAlertFacts(c.Request.Context(), op.AlertFacts{
			Kind:   "archive_failed",
			Reason: "manual log archive failed",
			Fields: []alert.Field{
				{Label: "触发方式", Value: "运维页手动执行"},
				{Label: "操作者", Value: operatorName(c)},
				{Label: "错误", Value: err.Error()},
				{Label: "影响", Value: "日志表继续膨胀, 磁盘写满会拖垮整个网关"},
			},
		})
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	audit(c, "log.lifecycle", "", "archived="+strconv.Itoa(result.Archived))
	resp.Success(c, result)
}

// listArchives 返回归档文件列表。
func listArchives(c *gin.Context) {
	files, err := op.ArchiveList()
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": files, "retention_days": op.LogRetentionDays()})
}

// runAuditLifecycle 立即归档并清理超期审计记录; 与调用日志归档共用"失败必告警"的约定。
func runAuditLifecycle(c *gin.Context) {
	result, err := op.AuditLifecycleRun(context.Background())
	if err != nil {
		op.RaiseAlertFacts(c.Request.Context(), op.AlertFacts{
			Kind:   op.AlertKindAuditArchiveFailed,
			Reason: "manual audit archive failed",
			Fields: []alert.Field{
				{Label: "触发方式", Value: "运维页手动执行"},
				{Label: "操作者", Value: operatorName(c)},
				{Label: "错误", Value: err.Error()},
				{Label: "影响", Value: "审计表继续膨胀, 合规归档未推进"},
			},
		})
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	audit(c, "audit.lifecycle", "", "archived="+strconv.Itoa(result.Archived)+" deleted="+strconv.FormatInt(result.Deleted, 10))
	resp.Success(c, result)
}

// runBillingLifecycle 立即执行一次资金表归档与清理(与定时任务同一实现, 幂等可重入)。
// 走 step-up: 这个动作会**不可逆地删除**资金明细, 必须和备份/审计归档一样要求二次验证。
func runBillingLifecycle(c *gin.Context) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	result, err := op.BillingRetentionRun(ctx)
	if err != nil {
		op.RaiseAlertFacts(c.Request.Context(), op.AlertFacts{
			Kind:   op.AlertKindBillingArchiveFailed,
			Reason: "manual billing archive failed",
			Fields: []alert.Field{
				{Label: "触发方式", Value: "运维页手动执行"},
				{Label: "操作者", Value: operatorName(c)},
				{Label: "错误", Value: err.Error()},
				{Label: "影响", Value: "资金表继续膨胀, 归档未推进"},
			},
		})
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	audit(c, "billing.lifecycle", "", "archived="+strconv.Itoa(result.Archived)+" deleted="+strconv.FormatInt(result.DeletedRecords, 10))
	resp.Success(c, result)
}

// listBillingLifecycle 返回资金账归档文件清单与留存配置(只读)。
func listBillingLifecycle(c *gin.Context) {
	files, err := op.BillingArchiveList()
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	status, err := op.BillingRetentionStatus(c.Request.Context())
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	status["items"] = files
	resp.Success(c, status)
}

// listAuditArchives 返回审计归档文件与当前留存配置。
func listAuditArchives(c *gin.Context) {
	files, err := op.AuditArchiveList()
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{
		"items":          files,
		"retention_days": op.AuditRetentionDays(),
		"enabled":        op.AuditArchiveEnabled(),
	})
}

// runAutoBackup 立即执行一次备份。
func runAutoBackup(c *gin.Context) {
	result, err := op.AutoBackupRun()
	if err != nil {
		op.RaiseAlertFacts(c.Request.Context(), op.AlertFacts{
			Kind:   "backup_failed",
			Reason: "manual backup failed",
			Fields: []alert.Field{
				{Label: "触发方式", Value: "运维页手动执行"},
				{Label: "操作者", Value: operatorName(c)},
				{Label: "错误", Value: err.Error()},
				{Label: "影响", Value: "数据库没有可用的新恢复点"},
			},
		})
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	audit(c, "backup.run", "", "file="+result.File)
	resp.Success(c, result)
}

// listBackups 返回备份文件列表。
func listBackups(c *gin.Context) {
	files, err := op.BackupList()
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": files})
}

// listChannelHealth 返回渠道健康记录。
func listChannelHealth(c *gin.Context) {
	channelID, _ := strconv.Atoi(c.Query("channel_id"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	rows, err := op.ChannelHealthList(context.Background(), channelID, limit)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": rows})
}

// runChannelHealth 立即对所有启用渠道探测一轮, 不必等待定时任务。
func runChannelHealth(c *gin.Context) {
	if err := op.ChannelHealthCheckAll(c.Request.Context()); err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	audit(c, "health.run", "", "")
	resp.Success(c, gin.H{"ok": true})
}

// listAlertRules 返回生效中的告警规则(当前值 + 默认值), 管理员专用。
// 规则本身通过 /api/v1/setting/set 修改, 这里只做只读回显, 避免出现第三套配置入口。
func listAlertRules(c *gin.Context) {
	resp.Success(c, gin.H{"items": op.AlertRules()})
}

// metricsSnapshot 返回 /metrics 抓取口径的累计指标快照, 管理员只读。
//
// 与 /metrics 同源: 这里直接复用 op.CollectMetrics(), 不另起一套统计口径 ——
// 运维页看到的数字必须和 Prometheus 抓到的一致, 否则排查时两边对不上。
// 差别只有通道: /metrics 是 Bearer 鉴权的 Prometheus 文本(给抓取端),
// 这里走会话鉴权的 JSON(给控制台面板)。只读, 无副作用, 因此不需要 step-up。
func metricsSnapshot(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	totals := op.CollectMetrics()
	resp.Success(c, gin.H{
		"generated_at":       time.Now().UTC().Format(time.RFC3339),
		"requests_by_status": totals.RequestsByStatus,
		"input_tokens":       totals.InputTokens,
		"output_tokens":      totals.OutputTokens,
		"cost":               totals.Cost,
		"users":              totals.Users,
		"balance":            totals.Balance,
		"channels":           totals.Channels,
		"channels_enabled":   totals.ChannelsEnabled,
		"alerts_24h":         totals.Alerts24h,
	})
}

// getMetricsToken 回显当前抓取令牌, 管理员专用。
// 令牌是内部键, 不随 /setting/list 外露, 只在管理员显式索取时返回, 便于配到抓取端。
func getMetricsToken(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	token, err := op.MetricsTokenEnsure()
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"mode": op.MetricsAuthMode(), "token": token})
}

// rotateMetricsToken 轮换抓取令牌: 旧令牌立即失效, 用于凭据泄漏后的处置。
func rotateMetricsToken(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	token, err := op.MetricsTokenRotate()
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	audit(c, "ops.metrics-token-rotate", "", "")
	resp.Success(c, gin.H{"mode": op.MetricsAuthMode(), "token": token})
}

// resetRouteMetrics 运维重置评分指标: 清掉某个渠道模型(或单个成员)的历史观测, 内存与持久化一并清理。
// 用途: 观测被陈旧样本污染导致评分异常(如一条孤例失败把整个模型钉死 0 分)时手工纠偏,
// 清零后随新请求重新积累, 不必等自然滚动衰减。只清指标, 不动配置、余额与日志。
// 二选一的作用域: channel_model_id 清该渠道模型下全部成员观测; group_id+item_id 只清单个成员。
func resetRouteMetrics(c *gin.Context) {
	var req struct {
		ChannelModelID int `json:"channel_model_id"`
		GroupID        int `json:"group_id"`
		ItemID         int `json:"item_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	switch {
	case req.ChannelModelID > 0 && req.GroupID == 0 && req.ItemID == 0:
		cleared, err := relay.ResetModelMetric(req.ChannelModelID)
		if err != nil {
			resp.Error(c, http.StatusBadRequest, err.Error())
			return
		}
		audit(c, "ops.metrics-reset", "", "channel_model_id="+strconv.Itoa(req.ChannelModelID)+" cleared="+strconv.Itoa(cleared))
		resp.Success(c, gin.H{"scope": "channel_model", "channel_model_id": req.ChannelModelID, "cleared_members": cleared})
	case req.ChannelModelID == 0 && req.GroupID > 0 && req.ItemID > 0:
		channelModelID, err := relay.ResetMemberMetric(req.GroupID, req.ItemID)
		if err != nil {
			resp.Error(c, http.StatusBadRequest, err.Error())
			return
		}
		audit(c, "ops.metrics-reset", "", "group_id="+strconv.Itoa(req.GroupID)+" item_id="+strconv.Itoa(req.ItemID))
		resp.Success(c, gin.H{"scope": "member", "group_id": req.GroupID, "item_id": req.ItemID, "channel_model_id": channelModelID})
	default:
		resp.Error(c, http.StatusBadRequest, "channel_model_id 或 group_id+item_id 必须给出一个")
	}
}

// rotateAuthSecret 轮换 JWT 签名密钥: 生成新密钥并立即生效, 所有已签发的令牌即刻失效。
func rotateAuthSecret(c *gin.Context) {
	value, err := auth.RotateSecret()
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	audit(c, "ops.auth-secret-rotate", "", "")
	resp.Success(c, gin.H{"message": "auth secret rotated, all sessions need to relogin"})
	_ = value // 新密钥不对外暴露, 日志可查修改操作但不可见密钥本身。
}

// listChannelAlerts 返回告警记录。
func listChannelAlerts(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	rows, err := op.ChannelAlertList(context.Background(), limit)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": rows})
}

// getAlertDelivery 返回告警送达概览: 待补发、已放弃、24 小时成败与最近失败原因。
//
// 管理员需要的是"有没有告警没送出去"这个结论, 而不是自己去翻日志或者对着 notified=false
// 逐行数 —— 2026-11-02 有 260 条告警因 Telegram 解析 400 静默丢失, 界面上完全看不出来。
func getAlertDelivery(c *gin.Context) {
	stats, err := op.AlertDeliveryStatsGet(c.Request.Context())
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, stats)
}

// listUndeliveredAlerts 返回尚未送达的告警(含排期与放弃), 供界面排查。
func listUndeliveredAlerts(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	rows, err := op.AlertUndeliveredList(c.Request.Context(), limit)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": rows})
}

// runAlertRedeliver 手动触发一次补发(也由后台任务周期执行), 返回本轮结果。
// 用有界上下文: 积压多时不能让管理员的一个点击把请求挂住。
func runAlertRedeliver(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	sent, gaveUp, err := op.AlertRedeliverPending(ctx)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	audit(c, "ops.alert_redeliver", "", fmt.Sprintf("sent=%d gave_up=%d", sent, gaveUp))
	resp.Success(c, gin.H{"sent": sent, "gave_up": gaveUp})
}

// testAlertWebhook 主动测试告警 Webhook 连通性: 发送一条 mock 告警并返回是否送达。
// 用于运维/设置页一键验证 Webhook 实际可达, 避免真实告警时才发现配置错误。
func testAlertWebhook(c *gin.Context) {
	webhookURL, err := op.SettingGetString(model.SettingKeyAlertWebhookURL)
	if err != nil || webhookURL == "" {
		resp.Error(c, http.StatusBadRequest, "alert webhook url is not configured")
		return
	}
	mock := alert.Alert{
		Event:     alert.EventTest,
		Kind:      "test",
		Scope:     "系统",
		Message:   "webhook connectivity test from admin panel",
		Timestamp: time.Now(),
	}
	if err := alert.SendWebhookTo(c.Request.Context(), webhookURL, mock); err != nil {
		// 原样回报失败原因: 403 与 connection refused 的处置完全不同, 只说"不可达"等于让管理员猜。
		resp.Error(c, http.StatusBadGateway, "webhook unreachable: "+err.Error())
		return
	}
	audit(c, "alert.test_webhook", "", webhookURL)
	resp.Success(c, gin.H{"ok": true})
}

// testAlertChannel 按指定渠道(telegram/email/feishu/dingtalk/wecom)发送一条测试告警, 验证凭据与连通性。
func testAlertChannel(c *gin.Context) {
	channel := strings.TrimSpace(c.Param("channel"))
	// 白名单与 alert.SendOnce 支持的分支保持同步: 这里放行一个 SendOnce 不认的渠道,
	// 管理员会看到 "unknown alert channel" 却以为是自己配错了。
	switch channel {
	case "telegram", "email", "feishu", "dingtalk", "wecom":
	default:
		resp.Error(c, http.StatusBadRequest, "unsupported alert channel")
		return
	}
	err := alert.SendOnce(c.Request.Context(), channel, alert.Alert{
		Event:     alert.Event("test"),
		Title:     "Switchyard test alert",
		Message:   "test alert from admin panel; this confirms the alert channel is reachable",
		Timestamp: time.Now(),
	})
	if err != nil {
		resp.Error(c, http.StatusBadGateway, err.Error())
		return
	}
	audit(c, "alert.test_"+channel, "", "")
	resp.Success(c, gin.H{"ok": true})
}

// runAlertRequeue 手动把一条未送达告警重新排进补发队列。
//
// 存在理由: 自动补发有 48 小时窗口(可配), 窗口外的历史告警不会被自动重发。
// 管理员若确认某条旧告警仍需要通知(当时群里没人看), 需要一条不用改数据库的放行路径,
// 且这次放行要留审计记录 —— 直接 UPDATE 库既危险又不可追溯。
func runAlertRequeue(c *gin.Context) {
	id, err := strconv.ParseUint(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, "invalid alert id")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	if err := op.AlertRequeue(ctx, id); err != nil {
		// 400 而不是 500: "已送达的告警不能再排"是调用方的问题, 不是服务端故障。
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "ops.alert_requeue", strconv.FormatUint(id, 10), "")
	resp.Success(c, gin.H{"ok": true})
}

// listTaskStatus 后台任务运行状态只读快照。
// 纯内存读取不碰库, 无超时必要; 只读意味着这个接口即使被频繁轮询也无副作用。
func listTaskStatus(c *gin.Context) {
	resp.Success(c, gin.H{"items": task.Snapshot()})
}

func runTaskNow(c *gin.Context) {
	name := strings.TrimSpace(c.Param("name"))
	if err := task.TriggerNow(name); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "ops.task_trigger", name, "")
	resp.Success(c, gin.H{"ok": true, "name": name})
}

// listAlertSilence 静默窗口清单(含已过期的, 供回看与清理)。
func listAlertSilence(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	windows, err := op.AlertSilenceList(ctx)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"items": windows})
}

// createAlertSilence 新建静默窗口。
// 管理操作必须留审计: 静默会让告警不进 Telegram/webhook, 事后要知道"谁在什么时候让告警闭嘴的"。
func createAlertSilence(c *gin.Context) {
	var input model.AlertSilenceWindowInput
	if err := c.ShouldBindJSON(&input); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	uid, _ := middleware.CurrentUser(c)
	window, err := op.AlertSilenceCreate(ctx, input, uid)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "ops.alert_silence_create", fmt.Sprintf("%d", window.ID), input.Note)
	resp.Success(c, gin.H{"item": window})
}

// deleteAlertSilence 取消静默(幂等: 删不存在的窗口也返回成功)。
func deleteAlertSilence(c *gin.Context) {
	id, err := strconv.ParseUint(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id == 0 {
		resp.Error(c, http.StatusBadRequest, "invalid silence id")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if err := op.AlertSilenceDelete(ctx, uint(id)); err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	audit(c, "ops.alert_silence_delete", strconv.FormatUint(id, 10), "")
	resp.Success(c, gin.H{"ok": true})
}

// listLatency 延迟归因: 按渠道与调用方国家给出首字节、DNS、建连、TLS 与上游等待的分位。
// 单列 UpstreamWait 是刻意的 —— 首字节耗时是"我们连得慢"与"上游排队久"的合计,
// 拆开后才知道该换上游还是该加出口。
func listLatency(c *gin.Context) {
	days := 7
	if raw := strings.TrimSpace(c.Query("days")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 90 {
			days = parsed
		}
	}
	rows, err := op.LatencyBreakdown(time.Now().AddDate(0, 0, -days))
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	resp.Success(c, gin.H{"days": days, "rows": rows})
}

// opsOverview 运维概览: 24 小时调用汇总、 进行中请求、 渠道与告警计数, 供运维仪表盘顶部卡片。
func opsOverview(c *gin.Context) {
	stats, err := op.StatsSince(time.Now().Add(-24 * time.Hour))
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, err.Error())
		return
	}
	totals := op.CollectMetrics()
	resp.Success(c, gin.H{
		"requests_24h":      stats.Requests,
		"success_24h":       stats.Success,
		"failed_24h":        stats.Failed,
		"input_tokens_24h":  stats.InputTokens,
		"output_tokens_24h": stats.OutputTokens,
		"cost_24h":          stats.Cost,
		"active_requests":   relay.ActiveCount(),
		"channels_total":    totals.Channels,
		"channels_enabled":  totals.ChannelsEnabled,
		"alerts_24h":        totals.Alerts24h,
	})
}
