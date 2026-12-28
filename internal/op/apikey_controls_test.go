package op

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestAPIKeyControlsIPMappingRateLimitsAndRotation(t *testing.T) {
	resetProcessCaches()
	if err := db.InitDB("sqlite", filepath.Join(t.TempDir(), "apikey_controls.db"), false); err != nil {
		t.Fatalf("init db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	// 1. IP whitelist validation & matching
	ips, err := model.ValidateAllowedIPs([]string{" 192.168.1.1 ", "10.0.0.0/8", "2001:db8::1"})
	if err != nil {
		t.Fatalf("ValidateAllowedIPs: %v", err)
	}
	if !model.IPMatchesAllowed("192.168.1.1", ips) || !model.IPMatchesAllowed("10.2.3.4", ips) || !model.IPMatchesAllowed("2001:db8::1", ips) {
		t.Fatalf("expected allowed IPs to match")
	}
	if model.IPMatchesAllowed("8.8.8.8", ips) {
		t.Fatalf("expected 8.8.8.8 rejected")
	}
	if _, err := model.ValidateAllowedIPs([]string{"not-an-ip"}); err == nil {
		t.Fatal("expected invalid IP rejected")
	}

	// 2. Create key with controls
	key := model.APIKey{
		UserID:       42,
		Name:         "enterprise-key",
		Enabled:      true,
		AllowedIPs:   ips,
		ModelMapping: map[string]string{" claude-3-5-sonnet ": " claude-sonnet-4 "},
		RPM:          60,
		TPM:          100000,
		Concurrent:   5,
	}
	ctx := context.Background()
	if err := APIKeyCreate(&key, ctx); err != nil {
		t.Fatalf("APIKeyCreate: %v", err)
	}
	firstPlain := key.APIKey
	if key.ModelMapping["claude-3-5-sonnet"] != "claude-sonnet-4" {
		t.Fatalf("unexpected normalized model mapping: %+v", key.ModelMapping)
	}

	// 3. Key-level rate limit resolution
	rpm, tpm, conc := RateLimitsFor(model.RateScopeAPIKey, key.ID, "claude-sonnet-4")
	if rpm != 60 || tpm != 100000 || conc != 5 {
		t.Fatalf("unexpected key rate limits: rpm=%d tpm=%d conc=%d", rpm, tpm, conc)
	}
	models := RateScopeModels(model.RateScopeAPIKey, key.ID, "claude-sonnet-4")
	foundShared := false
	for _, m := range models {
		if m == "" {
			foundShared = true
		}
	}
	if !foundShared {
		t.Fatalf("expected shared scope '' for key with rate limits, got %+v", models)
	}

	// 4. Rotation with grace period
	scope := model.Scope{ID: 42, Role: model.RoleUser}
	rotated, err := APIKeyRotate(key.ID, 60, scope, ctx)
	if err != nil {
		t.Fatalf("APIKeyRotate grace=60: %v", err)
	}
	secondPlain := rotated.APIKey
	if secondPlain == "" || secondPlain == firstPlain {
		t.Fatalf("expected distinct new key secret")
	}
	if _, err := APIKeyGetByAPIKey(firstPlain, ctx); err != nil {
		t.Fatalf("expected previous key valid during grace period: %v", err)
	}
	if _, err := APIKeyGetByAPIKey(secondPlain, ctx); err != nil {
		t.Fatalf("expected new key valid: %v", err)
	}

	// Immediate revoke rotation (grace=0)
	revoked, err := APIKeyRotate(key.ID, 0, scope, ctx)
	if err != nil {
		t.Fatalf("APIKeyRotate grace=0: %v", err)
	}
	if _, err := APIKeyGetByAPIKey(secondPlain, ctx); err == nil {
		t.Fatal("expected previous key immediately revoked when grace=0")
	}
	if _, err := APIKeyGetByAPIKey(revoked.APIKey, ctx); err != nil {
		t.Fatalf("expected newest key valid: %v", err)
	}

	// 5. Weekly budget window (Monday 00:00 -> next Monday 00:00)
	wed := time.Date(2026, 12, 30, 15, 30, 0, 0, time.Local) // Wednesday
	start, end := budgetPeriodWindow(wed, model.BudgetPeriodWeek)
	if start.Weekday() != time.Monday || end.Sub(start) != 7*24*time.Hour {
		t.Fatalf("unexpected weekly budget window: start=%v end=%v", start, end)
	}
}
