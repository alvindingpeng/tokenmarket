package db

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/log"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

// SchemaFingerprint records the last successfully AutoMigrated GORM schema hash per table.
// On subsequent restarts, unchanged models with existing tables skip GORM AutoMigrate inspection,
// cutting cold-start time on large SQLite databases from tens of seconds down to milliseconds.
type SchemaFingerprint struct {
	TableName string `gorm:"primaryKey;size:128"`
	Hash      string `gorm:"size:64;not null"`
}

func modelSchemaHash(conn *gorm.DB, dst any) (string, string, error) {
	s, err := schema.Parse(dst, &sync.Map{}, conn.NamingStrategy)
	if err != nil {
		return "", "", err
	}

	fieldLines := make([]string, 0, len(s.Fields))
	for _, f := range s.Fields {
		if f.DBName == "" {
			continue
		}
		fieldLines = append(fieldLines, fmt.Sprintf(
			"col:%s|%s|sz=%d|p=%d|sc=%d|nn=%t|pk=%t|uq=%t|ai=%t|def=%s",
			f.DBName, f.DataType, f.Size, f.Precision, f.Scale,
			f.NotNull, f.PrimaryKey, f.Unique, f.AutoIncrement, f.DefaultValue,
		))
	}
	sort.Strings(fieldLines)

	indexes := s.ParseIndexes()
	idxLines := make([]string, 0, len(indexes))
	for _, idx := range indexes {
		cols := make([]string, 0, len(idx.Fields))
		for _, opt := range idx.Fields {
			cols = append(cols, fmt.Sprintf("%s:%d:%s", opt.DBName, opt.Length, opt.Sort))
		}
		idxLines = append(idxLines, fmt.Sprintf(
			"idx:%s|cls=%s|typ=%s|cols=%s",
			idx.Name, idx.Class, idx.Type, strings.Join(cols, ","),
		))
	}
	sort.Strings(idxLines)

	h := sha256.New()
	h.Write([]byte("table:" + s.Table + "\n"))
	for _, line := range fieldLines {
		h.Write([]byte(line + "\n"))
	}
	for _, line := range idxLines {
		h.Write([]byte(line + "\n"))
	}
	return s.Table, hex.EncodeToString(h.Sum(nil)), nil
}

func smartAutoMigrate(conn *gorm.DB, models ...any) error {
	started := time.Now()
	if err := conn.AutoMigrate(&SchemaFingerprint{}); err != nil {
		return err
	}

	tablesList, err := conn.Migrator().GetTables()
	if err != nil {
		return fmt.Errorf("list tables for schema cache: %w", err)
	}
	existingTables := make(map[string]bool, len(tablesList))
	for _, name := range tablesList {
		existingTables[name] = true
	}

	var rows []SchemaFingerprint
	if err := conn.Find(&rows).Error; err != nil {
		return fmt.Errorf("load schema fingerprints: %w", err)
	}
	stored := make(map[string]string, len(rows))
	for _, r := range rows {
		stored[r.TableName] = r.Hash
	}

	force := os.Getenv("SWITCHYARD_FORCE_MIGRATE") == "1"
	migrated, skipped := 0, 0

	for _, dst := range models {
		tableName, hash, parseErr := modelSchemaHash(conn, dst)
		if parseErr != nil {
			if err := conn.AutoMigrate(dst); err != nil {
				return err
			}
			migrated++
			continue
		}

		if !force && existingTables[tableName] && stored[tableName] == hash {
			skipped++
			continue
		}

		tStart := time.Now()
		if err := conn.AutoMigrate(dst); err != nil {
			return fmt.Errorf("auto migrate %s: %w", tableName, err)
		}
		dur := time.Since(tStart)
		if dur > 500*time.Millisecond {
			log.Infof("db migrate: table=%s dur=%s", tableName, dur.Round(time.Millisecond))
		}

		fp := SchemaFingerprint{TableName: tableName, Hash: hash}
		if err := conn.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "table_name"}},
			DoUpdates: clause.AssignmentColumns([]string{"hash"}),
		}).Create(&fp).Error; err != nil {
			return fmt.Errorf("save schema fingerprint %s: %w", tableName, err)
		}
		stored[tableName] = hash
		existingTables[tableName] = true
		migrated++
	}

	log.Infof("db schema ready: migrated=%d skipped=%d dur=%s", migrated, skipped, time.Since(started).Round(time.Millisecond))
	return nil
}
