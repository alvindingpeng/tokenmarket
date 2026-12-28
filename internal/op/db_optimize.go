package op

import (
	"context"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/charmbracelet/log"
)

const (
	settledArtifactKeepDays    = 30
	settledArtifactBatchSize   = 2000
	settledArtifactMaxPerRun   = 20000
)

// DatabaseOptimize runs lightweight maintenance on SQLite deployments to keep
// WAL files bounded, settled billing artifacts pruned, and query planner statistics fresh.
func DatabaseOptimize(ctx context.Context) error {
	conn := db.GetDB()
	if conn == nil || conn.Dialector == nil {
		return nil
	}
	prunedTasks, prunedReserves, err := pruneCompletedSettlementArtifacts(ctx, settledArtifactKeepDays)
	if err != nil {
		log.Warnf("db optimize: prune settled artifacts failed: %v", err)
	} else if prunedTasks > 0 || prunedReserves > 0 {
		log.Infof("db optimize: pruned completed tasks=%d settled reservations=%d (keep=%dd)",
			prunedTasks, prunedReserves, settledArtifactKeepDays)
	}
	if conn.Dialector.Name() != "sqlite" {
		return nil
	}
	c := conn.WithContext(ctx)
	if err := c.Exec("PRAGMA wal_checkpoint(PASSIVE)").Error; err != nil {
		return err
	}
	if err := c.Exec("PRAGMA incremental_vacuum(2000)").Error; err != nil {
		log.Warnf("db optimize: incremental_vacuum failed: %v", err)
	}
	if err := c.Exec("PRAGMA optimize").Error; err != nil {
		return err
	}
	log.Info("sqlite maintenance: wal_checkpoint(PASSIVE), incremental_vacuum(2000) and optimize completed")
	return nil
}

// pruneCompletedSettlementArtifacts removes completed billing settlement tasks and
// settled balance reservations older than keepDays, strictly respecting invariants so
// BillingReleaseStale can never mistake an active reservation for a leak.
func pruneCompletedSettlementArtifacts(ctx context.Context, keepDays int) (deletedTasks int64, deletedReserves int64, err error) {
	conn := db.GetDB()
	if conn == nil || keepDays < 1 {
		return 0, 0, nil
	}
	cutoff := time.Now().AddDate(0, 0, -keepDays)

	var lastTaskID uint64
	for deletedTasks < settledArtifactMaxPerRun {
		if err := ctx.Err(); err != nil {
			return deletedTasks, deletedReserves, err
		}
		limit := settledArtifactBatchSize
		if rem := int(settledArtifactMaxPerRun - deletedTasks); rem < limit {
			limit = rem
		}
		var ids []uint64
		if err := conn.WithContext(ctx).Model(&model.BillingSettlementTask{}).
			Where("status = ? AND updated_at < ? AND id > ?", model.BillingSettlementStatusCompleted, cutoff, lastTaskID).
			Where("NOT EXISTS (SELECT 1 FROM balance_reservations WHERE balance_reservations.id = billing_settlement_tasks.reservation_id AND balance_reservations.settled = ?)", false).
			Order("id ASC").Limit(limit).Pluck("id", &ids).Error; err != nil {
			return deletedTasks, deletedReserves, err
		}
		if len(ids) == 0 {
			break
		}
		del := conn.WithContext(ctx).
			Where("id IN ? AND status = ?", ids, model.BillingSettlementStatusCompleted).
			Delete(&model.BillingSettlementTask{})
		if del.Error != nil {
			return deletedTasks, deletedReserves, del.Error
		}
		deletedTasks += del.RowsAffected
		lastTaskID = ids[len(ids)-1]
	}

	var lastReserveID uint64
	for deletedReserves < settledArtifactMaxPerRun {
		if err := ctx.Err(); err != nil {
			return deletedTasks, deletedReserves, err
		}
		limit := settledArtifactBatchSize
		if rem := int(settledArtifactMaxPerRun - deletedReserves); rem < limit {
			limit = rem
		}
		var ids []uint64
		if err := conn.WithContext(ctx).Model(&model.BalanceReservation{}).
			Where("settled = ? AND created_at < ? AND id > ?", true, cutoff, lastReserveID).
			Where("NOT EXISTS (SELECT 1 FROM billing_settlement_tasks WHERE billing_settlement_tasks.reservation_id = balance_reservations.id)").
			Order("id ASC").Limit(limit).Pluck("id", &ids).Error; err != nil {
			return deletedTasks, deletedReserves, err
		}
		if len(ids) == 0 {
			break
		}
		del := conn.WithContext(ctx).
			Where("id IN ? AND settled = ?", ids, true).
			Delete(&model.BalanceReservation{})
		if del.Error != nil {
			return deletedTasks, deletedReserves, del.Error
		}
		deletedReserves += del.RowsAffected
		lastReserveID = ids[len(ids)-1]
	}

	return deletedTasks, deletedReserves, nil
}
