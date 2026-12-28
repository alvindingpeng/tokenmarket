package op

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
)

func TestOAuthStateSingleUseAndOIDCFlow(t *testing.T) {
	_, _ = billingTestSetup(t, "oauth-seed", 10)
	ctx := context.Background()

	// Create org with matching SSO domain
	org, err := OrgCreate(ctx, 1, "Acme Corp", "SSO test", []string{"acme.example"})
	if err != nil {
		t.Fatalf("OrgCreate: %v", err)
	}

	// Mock OIDC discovery + token + userinfo server
	mux := http.NewServeMux()
	var srvURL string
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"authorization_endpoint":"` + srvURL + `/auth","token_endpoint":"` + srvURL + `/token","userinfo_endpoint":"` + srvURL + `/userinfo"}`))
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"tok-abc"}`))
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sub":"uid-42","email":"alice@acme.example","name":"Alice"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL = srv.URL

	oldClient := oauthHTTPClient
	oauthHTTPClient = srv.Client()
	defer func() { oauthHTTPClient = oldClient }()

	_ = SettingUpsert(model.SettingOAuthOIDCEnabled, "true")
	_ = SettingUpsert(model.SettingOAuthOIDCIssuer, srv.URL)
	_ = SettingUpsert(model.SettingOAuthOIDCClientID, "cid")
	_ = SettingUpsert(model.SettingOAuthOIDCClientSecret, "csecret")

	providers := OAuthListPublicProviders()
	if len(providers) != 1 || providers[0].ID != model.OAuthProviderOIDC {
		t.Fatalf("expected OIDC provider enabled, got %+v", providers)
	}

	startURL, err := OAuthStartURL(ctx, model.OAuthProviderOIDC, "https://app.example")
	if err != nil {
		t.Fatalf("OAuthStartURL: %v", err)
	}
	parsed, err := url.Parse(startURL)
	if err != nil {
		t.Fatalf("parse startURL: %v", err)
	}
	state := parsed.Query().Get("state")
	if state == "" || !strings.HasPrefix(startURL, srv.URL+"/auth") {
		t.Fatalf("unexpected startURL: %s", startURL)
	}

	user, err := OAuthHandleCallback(ctx, model.OAuthProviderOIDC, "code-1", state, "https://app.example", "127.0.0.1")
	if err != nil {
		t.Fatalf("OAuthHandleCallback: %v", err)
	}
	if user.Email != "alice@acme.example" || user.Status != model.StatusActive {
		t.Fatalf("unexpected created user: %+v", user)
	}

	// Verify state replay is rejected
	if _, err := OAuthHandleCallback(ctx, model.OAuthProviderOIDC, "code-1", state, "https://app.example", "127.0.0.1"); err == nil {
		t.Fatalf("expected replayed state to fail")
	}

	// Verify auto-join to Acme Corp by SSO email domain
	var membership model.OrgMember
	if err := db.GetDB().Where("org_id = ? AND user_id = ?", org.ID, user.ID).First(&membership).Error; err != nil {
		t.Fatalf("expected auto-joined org membership: %v", err)
	}
	if membership.Role != model.OrgRoleDeveloper {
		t.Fatalf("expected developer role, got %s", membership.Role)
	}
}
