package cluster

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestDBLeaderElectionAndTakeover(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "cluster.db")
	if err := db.InitDB("sqlite", dsn, false); err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	ctx := context.Background()

	n1 := NewElector("scheduler-test", "node-a", true, 5, nil)
	n2 := NewElector("scheduler-test", "node-b", true, 5, nil)

	if !n1.TryAcquireOrRenew(ctx) {
		t.Fatalf("expected node-a to win initial lease")
	}
	if n2.TryAcquireOrRenew(ctx) {
		t.Fatalf("expected node-b to lose while node-a holds lease")
	}
	if !n1.TryAcquireOrRenew(ctx) {
		t.Fatalf("expected node-a to renew its own lease")
	}

	// Expire lease in DB and verify takeover by node-b.
	expired := time.Now().Unix() - 10
	if err := db.GetDB().Model(&model.ClusterLease{}).Where("name = ?", "scheduler-test").Update("expires_at", expired).Error; err != nil {
		t.Fatalf("expire lease: %v", err)
	}
	if !n2.TryAcquireOrRenew(ctx) {
		t.Fatalf("expected node-b to take over expired lease")
	}
}
