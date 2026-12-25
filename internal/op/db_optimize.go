package op

import (
	"context"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/charmbracelet/log"
)

// DatabaseOptimize runs lightweight maintenance on SQLite deployments to keep
// WAL files bounded and query planner statistics fresh.
func DatabaseOptimize(ctx context.Context) error {
	conn := db.GetDB()
	if conn == nil || conn.Dialector == nil {
		return nil
	}
	if conn.Dialector.Name() != "sqlite" {
		return nil
	}
	c := conn.WithContext(ctx)
	if err := c.Exec("PRAGMA wal_checkpoint(PASSIVE)").Error; err != nil {
		return err
	}
	if err := c.Exec("PRAGMA optimize").Error; err != nil {
		return err
	}
	log.Info("sqlite maintenance: wal_checkpoint(PASSIVE) and optimize completed")
	return nil
}
