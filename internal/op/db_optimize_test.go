package op

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestPruneCompletedSettlementArtifacts(t *testing.T) {
	resetProcessCaches()
	if err := db.InitDB("sqlite", filepath.Join(t.TempDir(), "optimize.db"), false); err != nil {
		t.Fatalf("init db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	conn := db.GetDB()
	oldTime := time.Now().AddDate(0, 0, -45)
	recentTime := time.Now().AddDate(0, 0, -5)

	// 1. Old settled reservation + old completed task -> both should be pruned.
	oldSettledRes := model.BalanceReservation{UserID: 1, RequestID: 1001, Amount: 1, Settled: true, CreatedAt: oldTime}
	if err := conn.Create(&oldSettledRes).Error; err != nil {
		t.Fatalf("create oldSettledRes: %v", err)
	}
	oldCompletedTask := model.BillingSettlementTask{
		ReservationID: oldSettledRes.ID, RequestID: 1001, UserID: 1,
		Status: model.BillingSettlementStatusCompleted, CreatedAt: oldTime, UpdatedAt: oldTime,
	}
	if err := conn.Create(&oldCompletedTask).Error; err != nil {
		t.Fatalf("create oldCompletedTask: %v", err)
	}

	// 2. Recent settled reservation + recent completed task -> both should be kept.
	recentSettledRes := model.BalanceReservation{UserID: 1, RequestID: 1002, Amount: 1, Settled: true, CreatedAt: recentTime}
	if err := conn.Create(&recentSettledRes).Error; err != nil {
		t.Fatalf("create recentSettledRes: %v", err)
	}
	recentCompletedTask := model.BillingSettlementTask{
		ReservationID: recentSettledRes.ID, RequestID: 1002, UserID: 1,
		Status: model.BillingSettlementStatusCompleted, CreatedAt: recentTime, UpdatedAt: recentTime,
	}
	if err := conn.Create(&recentCompletedTask).Error; err != nil {
		t.Fatalf("create recentCompletedTask: %v", err)
	}

	// 3. Old unsettled reservation + old non-completed tasks -> all kept.
	for i, status := range []string{
		model.BillingSettlementStatusPending,
		model.BillingSettlementStatusRetry,
		model.BillingSettlementStatusManual,
	} {
		reqID := uint64(2000 + i)
		res := model.BalanceReservation{UserID: 2, RequestID: reqID, Amount: 1, Settled: false, CreatedAt: oldTime}
		if err := conn.Create(&res).Error; err != nil {
			t.Fatalf("create unsettled res %s: %v", status, err)
		}
		task := model.BillingSettlementTask{
			ReservationID: res.ID, RequestID: reqID, UserID: 2,
			Status: status, CreatedAt: oldTime, UpdatedAt: oldTime,
		}
		if err := conn.Create(&task).Error; err != nil {
			t.Fatalf("create task %s: %v", status, err)
		}
	}

	// 4. Old unsettled reservation with old completed task (anomalous row) -> both kept.
	anomRes := model.BalanceReservation{UserID: 3, RequestID: 3001, Amount: 1, Settled: false, CreatedAt: oldTime}
	if err := conn.Create(&anomRes).Error; err != nil {
		t.Fatalf("create anomRes: %v", err)
	}
	anomTask := model.BillingSettlementTask{
		ReservationID: anomRes.ID, RequestID: 3001, UserID: 3,
		Status: model.BillingSettlementStatusCompleted, CreatedAt: oldTime, UpdatedAt: oldTime,
	}
	if err := conn.Create(&anomTask).Error; err != nil {
		t.Fatalf("create anomTask: %v", err)
	}

	delTasks, delReserves, err := pruneCompletedSettlementArtifacts(context.Background(), 30)
	if err != nil {
		t.Fatalf("pruneCompletedSettlementArtifacts: %v", err)
	}
	if delTasks != 1 || delReserves != 1 {
		t.Fatalf("got deleted tasks=%d reserves=%d, want 1/1", delTasks, delReserves)
	}

	var keptTasks, keptReserves int64
	if err := conn.Model(&model.BillingSettlementTask{}).Count(&keptTasks).Error; err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	if err := conn.Model(&model.BalanceReservation{}).Count(&keptReserves).Error; err != nil {
		t.Fatalf("count reserves: %v", err)
	}
	if keptTasks != 5 || keptReserves != 5 {
		t.Fatalf("got remaining tasks=%d reserves=%d, want 5/5", keptTasks, keptReserves)
	}
}
