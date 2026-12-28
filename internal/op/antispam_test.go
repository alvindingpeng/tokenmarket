package op

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
)

func antispamTestDB(t *testing.T) {
	t.Helper()
	resetProcessCaches()
	ResetAntiSpamStateForTest()
	if err := db.InitDB("sqlite", filepath.Join(t.TempDir(), "antispam.db"), false); err != nil {
		t.Fatalf("init db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
}

func TestValidateEmailDomain(t *testing.T) {
	antispamTestDB(t)
	_ = SettingUpsert(model.SettingKeyRegisterEmailBlockDomains, "tempmail.com,mailinator.com")
	_ = SettingUpsert(model.SettingKeyRegisterEmailAllowDomains, "")

	if err := ValidateEmailDomain("alice@gmail.com"); err != nil {
		t.Fatalf("expected gmail allowed, got %v", err)
	}
	if err := ValidateEmailDomain("bob@sub.tempmail.com"); err == nil {
		t.Fatal("expected subdomain of blocked domain rejected")
	}

	// Allowlist takes priority over blocklist.
	_ = SettingUpsert(model.SettingKeyRegisterEmailAllowDomains, "corp.io")
	if err := ValidateEmailDomain("alice@corp.io"); err != nil {
		t.Fatalf("expected allowlisted domain allowed, got %v", err)
	}
	if err := ValidateEmailDomain("alice@gmail.com"); err == nil {
		t.Fatal("expected non-allowlisted domain rejected")
	}
}

func TestRegisterIPRateLimit(t *testing.T) {
	antispamTestDB(t)
	_ = SettingUpsert(model.SettingKeyRegisterIPHourlyLimit, "2")
	_ = SettingUpsert(model.SettingKeyRegisterIPDailyLimit, "3")

	if err := CheckRegisterIPRateLimit("1.2.3.4"); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	RecordRegisterIP("1.2.3.4")
	RecordRegisterIP("1.2.3.4")
	if err := CheckRegisterIPRateLimit("1.2.3.4"); err == nil {
		t.Fatal("expected hourly limit enforced")
	}
	if err := CheckRegisterIPRateLimit("5.6.7.8"); err != nil {
		t.Fatalf("other IP should not be limited: %v", err)
	}
}

func TestVerifyTurnstile(t *testing.T) {
	antispamTestDB(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		ok := r.FormValue("response") == "good-token" && r.FormValue("secret") == "sec"
		_ = json.NewEncoder(w).Encode(map[string]any{"success": ok})
	}))
	defer srv.Close()
	old := turnstileVerifyURL
	turnstileVerifyURL = srv.URL
	defer func() { turnstileVerifyURL = old }()

	_ = SettingUpsert(model.SettingKeyTurnstileEnabled, "true")
	_ = SettingUpsert(model.SettingKeyTurnstileSiteKey, "site")
	_ = SettingUpsert(model.SettingKeyTurnstileSecretKey, "sec")

	if err := VerifyTurnstile(context.Background(), "", "1.2.3.4"); err == nil {
		t.Fatal("expected missing token rejected")
	}
	if err := VerifyTurnstile(context.Background(), "bad-token", "1.2.3.4"); err == nil {
		t.Fatal("expected invalid token rejected")
	}
	if err := VerifyTurnstile(context.Background(), "good-token", "1.2.3.4"); err != nil {
		t.Fatalf("expected good token accepted, got %v", err)
	}
}
