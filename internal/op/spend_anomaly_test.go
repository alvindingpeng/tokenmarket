package op

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestSpendAnomalyCheckRunAndAutoFreeze(t *testing.T) {
	resetProcessCaches()
	ResetSpendAnomalyStateForTest()
	if err := db.InitDB("sqlite", filepath.Join(t.TempDir(), "anomaly.db"), false); err != nil {
		t.Fatalf("init db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	_ = SettingUpsert(model.SettingKeyAnomalyDetectEnabled, "true")
	_ = SettingUpsert(model.SettingKeyAnomalyHourlyThreshold, "10")
	_ = SettingUpsert(model.SettingKeyAnomalySpikeMultiplier, "5")
	_ = SettingUpsert(model.SettingKeyAnomalyAutoFreezeKey, "true")

	u := model.User{Username: "anom-user", Password: "secret", Role: model.RoleUser, Status: model.StatusActive}
	if err := db.GetDB().Create(&u).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	key := model.APIKey{UserID: u.ID, Name: "hot-key", Enabled: true}
	if err := APIKeyCreate(&key, context.Background()); err != nil {
		t.Fatalf("create key: %v", err)
	}

	// Seed recent 1h spend above threshold.
	rec := model.BillingRecord{
		UserID: u.ID, APIKeyID: key.ID, ModelName: "gpt-4o",
		UserCost: 15.0, Status: model.BillingStatusSettled, CreatedAt: time.Now().Add(-10 * time.Minute),
	}
	if err := db.GetDB().Create(&rec).Error; err != nil {
		t.Fatalf("seed billing record: %v", err)
	}

	if err := SpendAnomalyCheckRun(context.Background()); err != nil {
		t.Fatalf("SpendAnomalyCheckRun error: %v", err)
	}

	var refreshed model.APIKey
	if err := db.GetDB().First(&refreshed, key.ID).Error; err != nil {
		t.Fatalf("reload key: %v", err)
	}
	if refreshed.Enabled {
		t.Fatal("expected key disabled by anomaly auto-freeze")
	}
	var alerts int64
	if err := db.GetDB().Model(&model.ChannelAlert{}).Where("kind = ?", AlertKindSpendAnomaly).Count(&alerts).Error; err != nil {
		t.Fatalf("count alerts: %v", err)
	}
	if alerts != 1 {
		t.Fatalf("expected 1 spend_anomaly alert, got %d", alerts)
	}
}
