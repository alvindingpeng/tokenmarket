package op

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/conf"
	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
)

// MaxRelayFileBytes limits uploaded JSONL/file size to 50 MB.
const MaxRelayFileBytes int64 = 50 << 20

// relayFilesRootOverride allows tests to redirect batch/file storage to t.TempDir().
var relayFilesRootOverride string

func relayFilesRoot() string {
	if relayFilesRootOverride != "" {
		return relayFilesRootOverride
	}
	dbPath := strings.TrimSpace(conf.AppConfig.Database.Path)
	if dbPath == "" || dbPath == ":memory:" || strings.HasPrefix(dbPath, "file:") {
		return filepath.Join("data", "relay_files")
	}
	return filepath.Join(filepath.Dir(dbPath), "relay_files")
}

func randomPrefixedID(prefix string) string {
	buf := make([]byte, 12)
	_, _ = rand.Read(buf)
	return prefix + hex.EncodeToString(buf)
}

func sanitizeRelayFilename(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == "/" {
		return "file.jsonl"
	}
	return base
}

// RelayFileSave writes data to disk and inserts a RelayFile metadata row.
func RelayFileSave(ctx context.Context, userID, orgID uint, filename, purpose string, data []byte) (model.RelayFile, error) {
	if int64(len(data)) > MaxRelayFileBytes {
		return model.RelayFile{}, fmt.Errorf("file too large (max %d MB)", MaxRelayFileBytes>>20)
	}
	if strings.TrimSpace(purpose) == "" {
		purpose = "batch"
	}
	fileID := randomPrefixedID("file-")
	userDir := filepath.Join(relayFilesRoot(), fmt.Sprintf("%d", userID))
	if err := os.MkdirAll(userDir, 0o750); err != nil {
		return model.RelayFile{}, err
	}
	fullPath := filepath.Join(userDir, fileID)
	if err := os.WriteFile(fullPath, data, 0o640); err != nil {
		return model.RelayFile{}, err
	}
	rec := model.RelayFile{
		ID:          fileID,
		UserID:      userID,
		OrgID:       orgID,
		Filename:    sanitizeRelayFilename(filename),
		Purpose:     strings.TrimSpace(purpose),
		Bytes:       int64(len(data)),
		StoragePath: fullPath,
		Status:      "processed",
		CreatedAt:   time.Now().Unix(),
	}
	if err := db.GetDB().WithContext(ctx).Create(&rec).Error; err != nil {
		_ = os.Remove(fullPath)
		return model.RelayFile{}, err
	}
	return rec, nil
}

// RelayFileList lists files owned by userID/orgID.
func RelayFileList(ctx context.Context, userID, orgID uint) ([]model.RelayFile, error) {
	files := []model.RelayFile{}
	q := db.GetDB().WithContext(ctx).Where("user_id = ?", userID)
	if orgID > 0 {
		q = db.GetDB().WithContext(ctx).Where("org_id = ?", orgID)
	}
	err := q.Order("created_at DESC").Limit(200).Find(&files).Error
	return files, err
}

// RelayFileGet retrieves a single file scoped to userID/orgID.
func RelayFileGet(ctx context.Context, userID, orgID uint, id string) (model.RelayFile, error) {
	var rec model.RelayFile
	q := db.GetDB().WithContext(ctx).Where("id = ?", id)
	if orgID > 0 {
		q = q.Where("org_id = ?", orgID)
	} else {
		q = q.Where("user_id = ?", userID)
	}
	if err := q.First(&rec).Error; err != nil {
		return model.RelayFile{}, err
	}
	return rec, nil
}

// RelayFileReadContent returns the raw file bytes.
func RelayFileReadContent(rec model.RelayFile) ([]byte, error) {
	return os.ReadFile(rec.StoragePath)
}

// RelayFileDelete removes metadata and disk contents for a file.
func RelayFileDelete(ctx context.Context, userID, orgID uint, id string) error {
	rec, err := RelayFileGet(ctx, userID, orgID, id)
	if err != nil {
		return err
	}
	if err := db.GetDB().WithContext(ctx).Delete(&rec).Error; err != nil {
		return err
	}
	_ = os.Remove(rec.StoragePath)
	return nil
}

// RelayBatchCreate validates the input file and queues a new batch job billed at 50% discount.
func RelayBatchCreate(ctx context.Context, userID, orgID uint, apiKeyID int, inputFileID, endpoint, completionWindow string) (model.RelayBatch, error) {
	if _, err := RelayFileGet(ctx, userID, orgID, inputFileID); err != nil {
		return model.RelayBatch{}, errors.New("input file not found")
	}
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		endpoint = "/v1/chat/completions"
	}
	if endpoint != "/v1/chat/completions" && endpoint != "/v1/embeddings" && endpoint != "/v1/responses" {
		return model.RelayBatch{}, errors.New("unsupported batch endpoint")
	}
	if strings.TrimSpace(completionWindow) == "" {
		completionWindow = "24h"
	}
	batch := model.RelayBatch{
		ID:               randomPrefixedID("batch_"),
		UserID:           userID,
		OrgID:            orgID,
		APIKeyID:         apiKeyID,
		InputFileID:      inputFileID,
		Endpoint:         endpoint,
		CompletionWindow: completionWindow,
		Status:           model.BatchStatusValidating,
		DiscountRatio:    0.5,
		CreatedAt:        time.Now().Unix(),
	}
	if err := db.GetDB().WithContext(ctx).Create(&batch).Error; err != nil {
		return model.RelayBatch{}, err
	}
	return batch, nil
}

// RelayBatchList lists batches scoped to userID/orgID.
func RelayBatchList(ctx context.Context, userID, orgID uint) ([]model.RelayBatch, error) {
	batches := []model.RelayBatch{}
	q := db.GetDB().WithContext(ctx).Where("user_id = ?", userID)
	if orgID > 0 {
		q = db.GetDB().WithContext(ctx).Where("org_id = ?", orgID)
	}
	err := q.Order("created_at DESC").Limit(200).Find(&batches).Error
	return batches, err
}

// RelayBatchGet retrieves a single batch scoped to userID/orgID.
func RelayBatchGet(ctx context.Context, userID, orgID uint, id string) (model.RelayBatch, error) {
	var b model.RelayBatch
	q := db.GetDB().WithContext(ctx).Where("id = ?", id)
	if orgID > 0 {
		q = q.Where("org_id = ?", orgID)
	} else {
		q = q.Where("user_id = ?", userID)
	}
	if err := q.First(&b).Error; err != nil {
		return model.RelayBatch{}, err
	}
	return b, nil
}

// RelayBatchCancel requests cancellation of a pending/running batch.
func RelayBatchCancel(ctx context.Context, userID, orgID uint, id string) (model.RelayBatch, error) {
	b, err := RelayBatchGet(ctx, userID, orgID, id)
	if err != nil {
		return model.RelayBatch{}, err
	}
	if b.Status == model.BatchStatusCompleted || b.Status == model.BatchStatusFailed || b.Status == model.BatchStatusCancelled {
		return b, nil
	}
	b.Status = model.BatchStatusCancelled
	b.CompletedAt = time.Now().Unix()
	if err := db.GetDB().WithContext(ctx).Model(&b).Updates(map[string]any{
		"status":       b.Status,
		"completed_at": b.CompletedAt,
	}).Error; err != nil {
		return model.RelayBatch{}, err
	}
	return b, nil
}
