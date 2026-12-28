package relay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/charmbracelet/log"
	"github.com/gin-gonic/gin"
	"github.com/looplj/axonhub/llm"
)

const batchInternalDiscountHeader = "X-Switchyard-Batch-Discount"

// UploadRelayFile handles POST /v1/files (multipart upload).
func UploadRelayFile() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := uint(c.GetInt("api_key_user_id"))
		orgID := uint(c.GetInt("api_key_org_id"))
		fileHeader, err := c.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "file field is required", "type": "invalid_request_error"}})
			return
		}
		if fileHeader.Size > op.MaxRelayFileBytes {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": gin.H{"message": "file exceeds 50 MB limit", "type": "invalid_request_error"}})
			return
		}
		f, err := fileHeader.Open()
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": err.Error(), "type": "invalid_request_error"}})
			return
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, op.MaxRelayFileBytes+1))
		if err != nil || int64(len(data)) > op.MaxRelayFileBytes {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": gin.H{"message": "file exceeds 50 MB limit", "type": "invalid_request_error"}})
			return
		}
		purpose := strings.TrimSpace(c.PostForm("purpose"))
		if purpose == "" {
			purpose = "batch"
		}
		rec, err := op.RelayFileSave(c.Request.Context(), userID, orgID, fileHeader.Filename, purpose, data)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": err.Error(), "type": "server_error"}})
			return
		}
		c.JSON(http.StatusOK, formatOpenAIFile(rec))
	}
}

// ListRelayFiles handles GET /v1/files.
func ListRelayFiles() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := uint(c.GetInt("api_key_user_id"))
		orgID := uint(c.GetInt("api_key_org_id"))
		files, err := op.RelayFileList(c.Request.Context(), userID, orgID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": err.Error(), "type": "server_error"}})
			return
		}
		data := make([]gin.H, 0, len(files))
		for _, f := range files {
			data = append(data, formatOpenAIFile(f))
		}
		c.JSON(http.StatusOK, gin.H{"object": "list", "data": data})
	}
}

// GetRelayFile handles GET /v1/files/:id.
func GetRelayFile() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := uint(c.GetInt("api_key_user_id"))
		orgID := uint(c.GetInt("api_key_org_id"))
		rec, err := op.RelayFileGet(c.Request.Context(), userID, orgID, c.Param("id"))
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "file not found", "type": "invalid_request_error"}})
			return
		}
		c.JSON(http.StatusOK, formatOpenAIFile(rec))
	}
}

// GetRelayFileContent handles GET /v1/files/:id/content.
func GetRelayFileContent() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := uint(c.GetInt("api_key_user_id"))
		orgID := uint(c.GetInt("api_key_org_id"))
		rec, err := op.RelayFileGet(c.Request.Context(), userID, orgID, c.Param("id"))
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "file not found", "type": "invalid_request_error"}})
			return
		}
		content, err := op.RelayFileReadContent(rec)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "file content unavailable", "type": "invalid_request_error"}})
			return
		}
		c.Data(http.StatusOK, "application/jsonl; charset=utf-8", content)
	}
}

// DeleteRelayFile handles DELETE /v1/files/:id.
func DeleteRelayFile() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := uint(c.GetInt("api_key_user_id"))
		orgID := uint(c.GetInt("api_key_org_id"))
		id := c.Param("id")
		if err := op.RelayFileDelete(c.Request.Context(), userID, orgID, id); err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "file not found", "type": "invalid_request_error"}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"id": id, "object": "file", "deleted": true})
	}
}

func formatOpenAIFile(f model.RelayFile) gin.H {
	return gin.H{
		"id":         f.ID,
		"object":     "file",
		"bytes":      f.Bytes,
		"created_at": f.CreatedAt,
		"filename":   f.Filename,
		"purpose":    f.Purpose,
		"status":     f.Status,
	}
}

// CreateRelayBatch handles POST /v1/batches.
func CreateRelayBatch() gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			InputFileID      string `json:"input_file_id"`
			Endpoint         string `json:"endpoint"`
			CompletionWindow string `json:"completion_window"`
		}
		if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.InputFileID) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "input_file_id is required", "type": "invalid_request_error"}})
			return
		}
		userID := uint(c.GetInt("api_key_user_id"))
		orgID := uint(c.GetInt("api_key_org_id"))
		keyID := c.GetInt("api_key_id")
		b, err := op.RelayBatchCreate(c.Request.Context(), userID, orgID, keyID, req.InputFileID, req.Endpoint, req.CompletionWindow)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": err.Error(), "type": "invalid_request_error"}})
			return
		}
		c.JSON(http.StatusOK, formatOpenAIBatch(b))
	}
}

// ListRelayBatches handles GET /v1/batches.
func ListRelayBatches() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := uint(c.GetInt("api_key_user_id"))
		orgID := uint(c.GetInt("api_key_org_id"))
		batches, err := op.RelayBatchList(c.Request.Context(), userID, orgID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": err.Error(), "type": "server_error"}})
			return
		}
		data := make([]gin.H, 0, len(batches))
		for _, b := range batches {
			data = append(data, formatOpenAIBatch(b))
		}
		c.JSON(http.StatusOK, gin.H{"object": "list", "data": data})
	}
}

// GetRelayBatch handles GET /v1/batches/:id.
func GetRelayBatch() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := uint(c.GetInt("api_key_user_id"))
		orgID := uint(c.GetInt("api_key_org_id"))
		b, err := op.RelayBatchGet(c.Request.Context(), userID, orgID, c.Param("id"))
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "batch not found", "type": "invalid_request_error"}})
			return
		}
		c.JSON(http.StatusOK, formatOpenAIBatch(b))
	}
}

// CancelRelayBatch handles POST /v1/batches/:id/cancel.
func CancelRelayBatch() gin.HandlerFunc {
	return func(c *gin.Context) {
		userID := uint(c.GetInt("api_key_user_id"))
		orgID := uint(c.GetInt("api_key_org_id"))
		b, err := op.RelayBatchCancel(c.Request.Context(), userID, orgID, c.Param("id"))
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "batch not found", "type": "invalid_request_error"}})
			return
		}
		c.JSON(http.StatusOK, formatOpenAIBatch(b))
	}
}

func formatOpenAIBatch(b model.RelayBatch) gin.H {
	return gin.H{
		"id":                b.ID,
		"object":            "batch",
		"endpoint":          b.Endpoint,
		"input_file_id":     b.InputFileID,
		"output_file_id":    b.OutputFileID,
		"error_file_id":     b.ErrorFileID,
		"completion_window": b.CompletionWindow,
		"status":            b.Status,
		"discount_ratio":    b.DiscountRatio,
		"request_counts": gin.H{
			"total":     b.TotalCount,
			"completed": b.CompletedCount,
			"failed":    b.FailedCount,
		},
		"created_at":   b.CreatedAt,
		"completed_at": b.CompletedAt,
		"error":        b.ErrorMessage,
	}
}

var batchWorkerOnce sync.Once

// StartBatchWorker runs the background JSONL batch processor polling every 5 seconds.
func StartBatchWorker(ctx context.Context) {
	batchWorkerOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					processPendingBatches(ctx)
				}
			}
		}()
	})
}

func processPendingBatches(ctx context.Context) {
	var pending []model.RelayBatch
	if err := db.GetDB().WithContext(ctx).
		Where("status = ?", model.BatchStatusValidating).
		Order("created_at ASC").
		Limit(5).
		Find(&pending).Error; err != nil {
		return
	}
	for _, b := range pending {
		processSingleBatch(ctx, b)
	}
}

type batchInputLine struct {
	CustomID string          `json:"custom_id"`
	Method   string          `json:"method"`
	URL      string          `json:"url"`
	Body     json.RawMessage `json:"body"`
}

func processSingleBatch(ctx context.Context, b model.RelayBatch) {
	claim := db.GetDB().WithContext(ctx).Model(&model.RelayBatch{}).
		Where("id = ? AND status = ?", b.ID, model.BatchStatusValidating).
		Update("status", model.BatchStatusInProgress)
	if claim.Error != nil || claim.RowsAffected == 0 {
		return
	}
	inputFile, err := op.RelayFileGet(ctx, b.UserID, b.OrgID, b.InputFileID)
	if err != nil {
		failBatch(ctx, b.ID, "input file missing")
		return
	}
	raw, err := op.RelayFileReadContent(inputFile)
	if err != nil {
		failBatch(ctx, b.ID, "failed to read input file")
		return
	}

	var lines []batchInputLine
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		text := strings.TrimSpace(scanner.Text())
		if text == "" {
			continue
		}
		var item batchInputLine
		if err := json.Unmarshal([]byte(text), &item); err != nil {
			continue
		}
		if item.URL == "" {
			item.URL = b.Endpoint
		}
		lines = append(lines, item)
	}
	if len(lines) == 0 {
		failBatch(ctx, b.ID, "input file contains no valid JSONL requests")
		return
	}

	_ = db.GetDB().WithContext(ctx).Model(&model.RelayBatch{}).
		Where("id = ?", b.ID).
		Update("total_count", len(lines)).Error

	var outBuf, errBuf bytes.Buffer
	completed, failed := 0, 0
	discount := b.DiscountRatio
	if discount <= 0 || discount > 1 {
		discount = 0.5
	}

	for _, item := range lines {
		// Check cancellation between items.
		var cur model.RelayBatch
		if err := db.GetDB().WithContext(ctx).Select("status").First(&cur, "id = ?", b.ID).Error; err == nil && cur.Status == model.BatchStatusCancelled {
			return
		}
		status, respBody := executeBatchItem(ctx, b, item, discount)
		if status >= 200 && status < 300 {
			completed++
			var bodyObj any
			if json.Unmarshal(respBody, &bodyObj) != nil {
				bodyObj = string(respBody)
			}
			lineJSON, _ := json.Marshal(gin.H{
				"id":        "batch_req_" + item.CustomID,
				"custom_id": item.CustomID,
				"response":  gin.H{"status_code": status, "body": bodyObj},
				"error":     nil,
			})
			outBuf.Write(lineJSON)
			outBuf.WriteByte('\n')
		} else {
			failed++
			lineJSON, _ := json.Marshal(gin.H{
				"id":        "batch_req_" + item.CustomID,
				"custom_id": item.CustomID,
				"response":  nil,
				"error":     gin.H{"code": status, "message": string(respBody)},
			})
			errBuf.Write(lineJSON)
			errBuf.WriteByte('\n')
		}
	}

	var outFileID, errFileID string
	if outBuf.Len() > 0 {
		if f, fErr := op.RelayFileSave(ctx, b.UserID, b.OrgID, b.ID+"_output.jsonl", "batch_output", outBuf.Bytes()); fErr == nil {
			outFileID = f.ID
		} else {
			log.Warnf("batch %s output file save failed: %v", b.ID, fErr)
		}
	}
	if errBuf.Len() > 0 {
		if f, fErr := op.RelayFileSave(ctx, b.UserID, b.OrgID, b.ID+"_error.jsonl", "batch_output", errBuf.Bytes()); fErr == nil {
			errFileID = f.ID
		}
	}

	finalStatus := model.BatchStatusCompleted
	if completed == 0 && failed > 0 {
		finalStatus = model.BatchStatusFailed
	}
	_ = db.GetDB().WithContext(ctx).Model(&model.RelayBatch{}).Where("id = ?", b.ID).Updates(map[string]any{
		"status":          finalStatus,
		"completed_count": completed,
		"failed_count":    failed,
		"output_file_id":  outFileID,
		"error_file_id":   errFileID,
		"completed_at":    time.Now().Unix(),
	}).Error
}

func failBatch(ctx context.Context, id, msg string) {
	_ = db.GetDB().WithContext(ctx).Model(&model.RelayBatch{}).Where("id = ?", id).Updates(map[string]any{
		"status":        model.BatchStatusFailed,
		"error_message": msg,
		"completed_at":  time.Now().Unix(),
	}).Error
}

func executeBatchItem(ctx context.Context, b model.RelayBatch, item batchInputLine, discount float64) (int, []byte) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(http.MethodPost, item.URL, bytes.NewReader(item.Body))
	req = req.WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	c.Set("api_key_user_id", int(b.UserID))
	c.Set("api_key_org_id", int(b.OrgID))
	c.Set("api_key_id", b.APIKeyID)
	c.Set("batch_discount_ratio", discount)

	switch item.URL {
	case "/v1/embeddings":
		ForwardEmbedding()(c)
	case "/v1/responses":
		Forward(llm.APIFormatOpenAIResponse)(c)
	default:
		Forward(llm.APIFormatOpenAIChatCompletion)(c)
	}
	return rec.Code, rec.Body.Bytes()
}

// Keep unused constant referenced cleanly if needed in tests.
var _ = fmt.Sprintf
var _ = batchInternalDiscountHeader
