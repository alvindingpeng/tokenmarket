package handlers

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func TestManagementKeyLifecycleAndIsolation(t *testing.T) {
	handlerTestResetCaches(t)
	if err := db.InitDB("sqlite", filepath.Join(t.TempDir(), "manage.db"), false); err != nil {
		t.Fatalf("init db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	user, err := op.UserCreate("entuser", "ent@example.com", "password123", model.RoleUser, model.StatusActive)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := db.GetDB().Model(&model.User{}).Where("id = ?", user.ID).Update("balance", 100).Error; err != nil {
		t.Fatalf("set balance: %v", err)
	}
	op.UserTouchBalance(user.ID)

	adminKey := &model.APIKey{UserID: user.ID, Name: "Enterprise Admin", Enabled: true, IsManagement: true}
	if err := op.APIKeyCreate(adminKey, context.Background()); err != nil {
		t.Fatalf("create mgmt key: %v", err)
	}
	if !strings.HasPrefix(adminKey.APIKey, "sk-admin-") {
		t.Fatalf("expected sk-admin- prefix, got %q", adminKey.APIKey)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/v1/chat/completions", middleware.APIKeyAuth(), func(c *gin.Context) { c.JSON(200, gin.H{"ok": true}) })
	mg := r.Group("/api/v1/manage", ManagementKeyAuth())
	mg.GET("/account", manageGetAccount)
	mg.POST("/apikeys", manageCreateAPIKey)
	mg.GET("/apikeys", manageListAPIKeys)

	// Management key must be rejected on inference data plane.
	w1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewBufferString(`{}`))
	req1.Header.Set("Authorization", "Bearer "+adminKey.APIKey)
	r.ServeHTTP(w1, req1)
	if w1.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on data plane for mgmt key, got %d (%s)", w1.Code, w1.Body.String())
	}

	// Management key can mint a standard sub-key (never another management key).
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/manage/apikeys", bytes.NewBufferString(`{"name":"Sub Key","is_management":true}`))
	req2.Header.Set("Authorization", "Bearer "+adminKey.APIKey)
	req2.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("create sub-key failed: %d %s", w2.Code, w2.Body.String())
	}
	subPlain := gjson.GetBytes(w2.Body.Bytes(), "data.api_key").String()
	if !strings.HasPrefix(subPlain, "sk-") || strings.HasPrefix(subPlain, "sk-admin-") {
		t.Fatalf("expected standard sk- sub-key, got %q", subPlain)
	}

	// Standard sub-key must be rejected on /api/v1/manage/*.
	w3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodGet, "/api/v1/manage/account", nil)
	req3.Header.Set("Authorization", "Bearer "+subPlain)
	r.ServeHTTP(w3, req3)
	if w3.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for standard key on manage API, got %d", w3.Code)
	}

	// Management key can inspect account info.
	w4 := httptest.NewRecorder()
	req4 := httptest.NewRequest(http.MethodGet, "/api/v1/manage/account", nil)
	req4.Header.Set("Authorization", "Bearer "+adminKey.APIKey)
	r.ServeHTTP(w4, req4)
	if w4.Code != http.StatusOK || gjson.GetBytes(w4.Body.Bytes(), "data.balance").Float() != 100 {
		t.Fatalf("account check failed: %d %s", w4.Code, w4.Body.String())
	}
}
