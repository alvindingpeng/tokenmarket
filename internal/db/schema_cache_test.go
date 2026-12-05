package db

import (
	"path/filepath"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestSmartAutoMigrateSkipsUnchangedModels(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "schema_cache.db")
	if err := InitDB("sqlite", dbPath, false); err != nil {
		t.Fatalf("first InitDB failed: %v", err)
	}
	var count int64
	if err := GetDB().Model(&SchemaFingerprint{}).Count(&count).Error; err != nil {
		t.Fatalf("count schema fingerprints: %v", err)
	}
	if count == 0 {
		t.Fatal("expected schema fingerprints to be populated after first InitDB")
	}

	tableName, origHash, err := modelSchemaHash(GetDB(), &model.User{})
	if err != nil {
		t.Fatalf("modelSchemaHash: %v", err)
	}

	// Second run on the same DB should skip unchanged models.
	_ = Close()
	if err := InitDB("sqlite", dbPath, false); err != nil {
		t.Fatalf("second InitDB failed: %v", err)
	}
	var fp SchemaFingerprint
	if err := GetDB().Where("table_name = ?", tableName).First(&fp).Error; err != nil {
		t.Fatalf("load fingerprint: %v", err)
	}
	if fp.Hash != origHash {
		t.Fatalf("fingerprint drifted: got %q want %q", fp.Hash, origHash)
	}

	// Tampering with stored hash forces re-migration and restores hash.
	if err := GetDB().Model(&SchemaFingerprint{}).Where("table_name = ?", tableName).Update("hash", "stale").Error; err != nil {
		t.Fatalf("tamper fingerprint: %v", err)
	}
	if err := smartAutoMigrate(GetDB(), &model.User{}); err != nil {
		t.Fatalf("smartAutoMigrate after tamper failed: %v", err)
	}
	if err := GetDB().Where("table_name = ?", tableName).First(&fp).Error; err != nil {
		t.Fatalf("reload fingerprint: %v", err)
	}
	if fp.Hash != origHash {
		t.Fatalf("expected hash to be restored to %q, got %q", origHash, fp.Hash)
	}

	// SWITCHYARD_FORCE_MIGRATE=1 also forces migration cleanly.
	t.Setenv("SWITCHYARD_FORCE_MIGRATE", "1")
	if err := smartAutoMigrate(GetDB(), &model.User{}); err != nil {
		t.Fatalf("forced smartAutoMigrate failed: %v", err)
	}
	_ = Close()
}
