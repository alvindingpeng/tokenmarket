package op

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/alvindingpeng/switchyard/internal/alert"
	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/charmbracelet/log"
)

const spendAnomalyCooldown = 30 * time.Minute

var (
	anomalyCooldownMu sync.Mutex
	anomalyCooldownAt = map[int]time.Time{}
)

// ResetSpendAnomalyStateForTest clears per-key alert cooldowns.
func ResetSpendAnomalyStateForTest() {
	anomalyCooldownMu.Lock()
	anomalyCooldownAt = map[int]time.Time{}
	anomalyCooldownMu.Unlock()
}

func anomalyCooldownOK(apiKeyID int, now time.Time) bool {
	anomalyCooldownMu.Lock()
	defer anomalyCooldownMu.Unlock()
	if last, ok := anomalyCooldownAt[apiKeyID]; ok && now.Sub(last) < spendAnomalyCooldown {
		return false
	}
	anomalyCooldownAt[apiKeyID] = now
	return true
}

// UsageEstimateFallbackEnabled reports whether local token estimation fallback billing is enabled.
func UsageEstimateFallbackEnabled() bool {
	enabled, err := SettingGetBool(model.SettingKeyUsageEstimateFallback)
	if err != nil {
		return true
	}
	return enabled
}

// SpendAnomalyCheckRun scans the last 1h of settled billing_records per API key,
// compares against the 7-day baseline hourly rate, and raises alerts (optionally freezing the key).
func SpendAnomalyCheckRun(ctx context.Context) error {
	enabled, err := SettingGetBool(model.SettingKeyAnomalyDetectEnabled)
	if err == nil && !enabled {
		return nil
	}
	multiplier := SettingGetFloat(model.SettingKeyAnomalySpikeMultiplier)
	if multiplier <= 0 {
		multiplier = 5
	}
	hourlyThreshold := SettingGetFloat(model.SettingKeyAnomalyHourlyThreshold)
	autoFreeze, _ := SettingGetBool(model.SettingKeyAnomalyAutoFreezeKey)

	conn := db.GetDB()
	if conn == nil {
		return nil
	}
	now := time.Now()
	hourStart := now.Add(-time.Hour)
	baselineStart := hourStart.Add(-7 * 24 * time.Hour)

	type keySpendRow struct {
		APIKeyID int
		UserID   uint
		Total    float64
	}
	var recent []keySpendRow
	if err := conn.WithContext(ctx).
		Table("billing_records").
		Select("api_key_id, user_id, COALESCE(SUM(user_cost), 0) AS total").
		Where("status = ? AND api_key_id > 0 AND created_at >= ? AND created_at < ?", model.BillingStatusSettled, hourStart, now).
		Group("api_key_id, user_id").
		Scan(&recent).Error; err != nil {
		return fmt.Errorf("spend anomaly query recent hour: %w", err)
	}

	for _, row := range recent {
		if row.Total <= 0 {
			continue
		}
		var baseTotal float64
		if err := conn.WithContext(ctx).
			Table("billing_records").
			Select("COALESCE(SUM(user_cost), 0)").
			Where("status = ? AND api_key_id = ? AND created_at >= ? AND created_at < ?", model.BillingStatusSettled, row.APIKeyID, baselineStart, hourStart).
			Scan(&baseTotal).Error; err != nil {
			log.Warnf("spend anomaly baseline query failed key=%d: %v", row.APIKeyID, err)
			continue
		}
		baselineHourly := baseTotal / 168.0
		hitThreshold := hourlyThreshold > 0 && row.Total >= hourlyThreshold
		hitSpike := multiplier > 0 && baselineHourly >= 0.05 && row.Total >= baselineHourly*multiplier && row.Total >= 1.0
		if !hitThreshold && !hitSpike {
			continue
		}
		if !anomalyCooldownOK(row.APIKeyID, now) {
			continue
		}

		reason := fmt.Sprintf("API Key #%d past 1h spend $%.2f exceeded threshold", row.APIKeyID, row.Total)
		if hitSpike && !hitThreshold {
			reason = fmt.Sprintf("API Key #%d spend spike: $%.2f/h vs 7d baseline $%.2f/h (%.1fx)", row.APIKeyID, row.Total, baselineHourly, row.Total/baselineHourly)
		}

		frozen := false
		if autoFreeze {
			if err := freezeAPIKeyByAnomaly(ctx, row.APIKeyID); err != nil {
				log.Warnf("spend anomaly auto-freeze failed key=%d: %v", row.APIKeyID, err)
			} else {
				frozen = true
				_ = AuditLogAdd(ctx, row.UserID, "apikey.anomaly_freeze", fmt.Sprintf("key:%d", row.APIKeyID), reason)
			}
		}

		statusNote := "alerted only"
		if frozen {
			statusNote = "API key automatically disabled"
		}
		RaiseAlertFacts(ctx, AlertFacts{
			Kind:    AlertKindSpendAnomaly,
			Subject: fmt.Sprintf("api_key:%d", row.APIKeyID),
			Reason:  reason,
			Fields: []alert.Field{
				{Label: "API Key", Value: fmt.Sprintf("#%d", row.APIKeyID)},
				{Label: "用户", Value: fmt.Sprintf("#%d", row.UserID)},
				{Label: "近 1 小时消费", Value: fmt.Sprintf("$%.4f", row.Total)},
				{Label: "7 日基线时均", Value: fmt.Sprintf("$%.4f", baselineHourly)},
				{Label: "处置", Value: statusNote},
			},
		})
		_, _ = NotificationCreateDedup(
			ctx,
			row.UserID,
			model.NotificationTypeSystem,
			fmt.Sprintf("API Key #%d 异常消费提醒", row.APIKeyID),
			fmt.Sprintf("%s（%s）", reason, statusNote),
			"/setting",
			uint64(row.APIKeyID),
		)
	}
	return nil
}

func freezeAPIKeyByAnomaly(ctx context.Context, apiKeyID int) error {
	if err := db.GetDB().WithContext(ctx).Model(&model.APIKey{}).
		Where("id = ?", apiKeyID).
		Update("enabled", false).Error; err != nil {
		return err
	}
	if existing, ok := apiKeyCache.Get(apiKeyID); ok {
		existing.Enabled = false
		apiKeyCache.Set(apiKeyID, existing)
	}
	return nil
}
