package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/server/auth"
	"github.com/alvindingpeng/switchyard/internal/server/middleware"
	"github.com/gin-gonic/gin"
)

func playgroundTestEnv(t *testing.T) (userA model.User, tokenA string, keyA *model.APIKey, userB model.User, tokenB string) {
	t.Helper()
	handlerTestResetCaches(t)
	if err := db.InitDB("sqlite", filepath.Join(t.TempDir(), "playground-api.db"), false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := op.SettingUpsert(model.SettingKeyAdminDefaultPwdChanged, "true"); err != nil {
		t.Fatal(err)
	}
	if err := auth.InitSecret(); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)

	var err error
	userA, err = op.UserCreate("pg-user-a", "", "password123", model.RoleUser, model.StatusActive)
	if err != nil {
		t.Fatal(err)
	}
	userB, err = op.UserCreate("pg-user-b", "", "password123", model.RoleUser, model.StatusActive)
	if err != nil {
		t.Fatal(err)
	}
	tokenA, _, err = auth.GenerateJWTToken(userA, 3600)
	if err != nil {
		t.Fatal(err)
	}
	tokenB, _, err = auth.GenerateJWTToken(userB, 3600)
	if err != nil {
		t.Fatal(err)
	}
	keyA = &model.APIKey{UserID: userA.ID, Name: "key-a", Enabled: true}
	if err := op.APIKeyCreate(keyA, context.Background()); err != nil {
		t.Fatal(err)
	}
	return userA, tokenA, keyA, userB, tokenB
}

func TestPlaygroundValidationAndKeyIsolation(t *testing.T) {
	_, tokenA, keyA, _, tokenB := playgroundTestEnv(t)

	engine := gin.New()
	engine.POST("/api/v1/playground/chat", middleware.Auth(), middleware.RequireJSON(), playgroundChat)

	// Missing required fields -> 400.
	reqBad := httptest.NewRequest(http.MethodPost, "/api/v1/playground/chat", strings.NewReader(`{"api_key_id":0,"model":""}`))
	reqBad.Header.Set("Content-Type", "application/json")
	reqBad.AddCookie(&http.Cookie{Name: "auth", Value: tokenA})
	wBad := httptest.NewRecorder()
	engine.ServeHTTP(wBad, reqBad)
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("missing fields status = %d, want 400 (%s)", wBad.Code, wBad.Body.String())
	}

	// Cross-user API Key access -> 403 Forbidden.
	body := `{"api_key_id":` + strconv.Itoa(keyA.ID) + `,"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`
	reqCross := httptest.NewRequest(http.MethodPost, "/api/v1/playground/chat", strings.NewReader(body))
	reqCross.Header.Set("Content-Type", "application/json")
	reqCross.AddCookie(&http.Cookie{Name: "auth", Value: tokenB})
	wCross := httptest.NewRecorder()
	engine.ServeHTTP(wCross, reqCross)
	if wCross.Code != http.StatusForbidden {
		t.Fatalf("cross-user status = %d, want 403 (%s)", wCross.Code, wCross.Body.String())
	}

	// Disabled key -> 400 Bad Request.
	if err := db.GetDB().Model(&model.APIKey{}).Where("id = ?", keyA.ID).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	_ = op.InitCache()
	reqDisabled := httptest.NewRequest(http.MethodPost, "/api/v1/playground/chat", strings.NewReader(body))
	reqDisabled.Header.Set("Content-Type", "application/json")
	reqDisabled.AddCookie(&http.Cookie{Name: "auth", Value: tokenA})
	wDisabled := httptest.NewRecorder()
	engine.ServeHTTP(wDisabled, reqDisabled)
	if wDisabled.Code != http.StatusBadRequest {
		t.Fatalf("disabled key status = %d, want 400 (%s)", wDisabled.Code, wDisabled.Body.String())
	}
}
