package op

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"gorm.io/gorm"
)

// OAuthPublicProvider is the public metadata returned to the login page.
type OAuthPublicProvider struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type oauthStateEntry struct {
	Provider  string
	ExpiresAt time.Time
}

type oidcDiscoveryDoc struct {
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	UserinfoEndpoint      string `json:"userinfo_endpoint"`
	fetchedAt             time.Time
}

type oauthUserProfile struct {
	UID         string
	Email       string
	DisplayName string
	AvatarURL   string
}

var (
	oauthHTTPClient = &http.Client{Timeout: 15 * time.Second}

	oauthStateMu sync.Mutex
	oauthStates  = make(map[string]oauthStateEntry)

	oidcCacheMu  sync.Mutex
	oidcDocCache = make(map[string]oidcDiscoveryDoc)
)

// OAuthListPublicProviders lists all enabled OAuth2 / OIDC login providers.
func OAuthListPublicProviders() []OAuthPublicProvider {
	out := make([]OAuthPublicProvider, 0, 4)
	if oauthProviderConfigured(model.OAuthProviderGitHub) {
		out = append(out, OAuthPublicProvider{ID: model.OAuthProviderGitHub, Name: "GitHub", Enabled: true})
	}
	if oauthProviderConfigured(model.OAuthProviderGoogle) {
		out = append(out, OAuthPublicProvider{ID: model.OAuthProviderGoogle, Name: "Google", Enabled: true})
	}
	if oauthProviderConfigured(model.OAuthProviderLinuxDO) {
		out = append(out, OAuthPublicProvider{ID: model.OAuthProviderLinuxDO, Name: "LinuxDO", Enabled: true})
	}
	if oauthProviderConfigured(model.OAuthProviderOIDC) {
		name := strings.TrimSpace(settingStr(model.SettingOAuthOIDCName))
		if name == "" {
			name = "Enterprise SSO"
		}
		out = append(out, OAuthPublicProvider{ID: model.OAuthProviderOIDC, Name: name, Enabled: true})
	}
	return out
}

func oauthProviderConfigured(provider string) bool {
	switch provider {
	case model.OAuthProviderGitHub:
		en, _ := SettingGetBool(model.SettingOAuthGitHubEnabled)
		return en && strings.TrimSpace(settingStr(model.SettingOAuthGitHubClientID)) != "" && strings.TrimSpace(settingStr(model.SettingOAuthGitHubClientSecret)) != ""
	case model.OAuthProviderGoogle:
		en, _ := SettingGetBool(model.SettingOAuthGoogleEnabled)
		return en && strings.TrimSpace(settingStr(model.SettingOAuthGoogleClientID)) != "" && strings.TrimSpace(settingStr(model.SettingOAuthGoogleClientSecret)) != ""
	case model.OAuthProviderLinuxDO:
		en, _ := SettingGetBool(model.SettingOAuthLinuxDOEnabled)
		return en && strings.TrimSpace(settingStr(model.SettingOAuthLinuxDOClientID)) != "" && strings.TrimSpace(settingStr(model.SettingOAuthLinuxDOClientSecret)) != ""
	case model.OAuthProviderOIDC:
		en, _ := SettingGetBool(model.SettingOAuthOIDCEnabled)
		return en && strings.TrimSpace(settingStr(model.SettingOAuthOIDCIssuer)) != "" &&
			strings.TrimSpace(settingStr(model.SettingOAuthOIDCClientID)) != "" &&
			strings.TrimSpace(settingStr(model.SettingOAuthOIDCClientSecret)) != ""
	default:
		return false
	}
}

func oauthCallbackURL(provider, fallbackBaseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(settingStr(model.SettingOAuthCallbackBaseURL)), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(fallbackBaseURL), "/")
	}
	return fmt.Sprintf("%s/api/v1/oauth/%s/callback", base, provider)
}

func oauthGenerateState(provider string) (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	state := hex.EncodeToString(buf)
	now := time.Now()
	oauthStateMu.Lock()
	defer oauthStateMu.Unlock()
	for k, v := range oauthStates {
		if now.After(v.ExpiresAt) {
			delete(oauthStates, k)
		}
	}
	oauthStates[state] = oauthStateEntry{
		Provider:  provider,
		ExpiresAt: now.Add(10 * time.Minute),
	}
	return state, nil
}

func oauthConsumeState(provider, state string) bool {
	state = strings.TrimSpace(state)
	if state == "" {
		return false
	}
	now := time.Now()
	oauthStateMu.Lock()
	defer oauthStateMu.Unlock()
	entry, ok := oauthStates[state]
	if !ok {
		return false
	}
	delete(oauthStates, state)
	return entry.Provider == provider && now.Before(entry.ExpiresAt)
}

func fetchOIDCDiscovery(ctx context.Context, issuer string) (oidcDiscoveryDoc, error) {
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	if issuer == "" {
		return oidcDiscoveryDoc{}, errors.New("oidc issuer is required")
	}
	oidcCacheMu.Lock()
	if cached, ok := oidcDocCache[issuer]; ok && time.Since(cached.fetchedAt) < 10*time.Minute {
		oidcCacheMu.Unlock()
		return cached, nil
	}
	oidcCacheMu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return oidcDiscoveryDoc{}, err
	}
	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return oidcDiscoveryDoc{}, fmt.Errorf("oidc discovery failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return oidcDiscoveryDoc{}, fmt.Errorf("oidc discovery HTTP %d", resp.StatusCode)
	}
	var doc oidcDiscoveryDoc
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return oidcDiscoveryDoc{}, fmt.Errorf("invalid oidc discovery document: %w", err)
	}
	if doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" || doc.UserinfoEndpoint == "" {
		return oidcDiscoveryDoc{}, errors.New("oidc discovery document missing required endpoints")
	}
	doc.fetchedAt = time.Now()
	oidcCacheMu.Lock()
	oidcDocCache[issuer] = doc
	oidcCacheMu.Unlock()
	return doc, nil
}

// OAuthStartURL builds the authorization redirect URL for a configured provider.
func OAuthStartURL(ctx context.Context, provider, fallbackBaseURL string) (string, error) {
	if !model.ValidOAuthProvider(provider) || !oauthProviderConfigured(provider) {
		return "", fmt.Errorf("oauth provider %q is not enabled", provider)
	}
	state, err := oauthGenerateState(provider)
	if err != nil {
		return "", err
	}
	redirectURI := oauthCallbackURL(provider, fallbackBaseURL)
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)

	var authEndpoint string
	switch provider {
	case model.OAuthProviderGitHub:
		authEndpoint = "https://github.com/login/oauth/authorize"
		q.Set("client_id", strings.TrimSpace(settingStr(model.SettingOAuthGitHubClientID)))
		q.Set("scope", "read:user user:email")
	case model.OAuthProviderGoogle:
		authEndpoint = "https://accounts.google.com/o/oauth2/v2/auth"
		q.Set("client_id", strings.TrimSpace(settingStr(model.SettingOAuthGoogleClientID)))
		q.Set("scope", "openid email profile")
	case model.OAuthProviderLinuxDO:
		authEndpoint = "https://connect.linux.do/oauth2/authorize"
		q.Set("client_id", strings.TrimSpace(settingStr(model.SettingOAuthLinuxDOClientID)))
		q.Set("scope", "user")
	case model.OAuthProviderOIDC:
		doc, err := fetchOIDCDiscovery(ctx, settingStr(model.SettingOAuthOIDCIssuer))
		if err != nil {
			return "", err
		}
		authEndpoint = doc.AuthorizationEndpoint
		q.Set("client_id", strings.TrimSpace(settingStr(model.SettingOAuthOIDCClientID)))
		scopes := strings.TrimSpace(settingStr(model.SettingOAuthOIDCScopes))
		if scopes == "" {
			scopes = "openid email profile"
		}
		q.Set("scope", scopes)
	}
	return authEndpoint + "?" + q.Encode(), nil
}

// OAuthHandleCallback validates the callback state, exchanges code for profile, binds/creates the user, and applies org auto-join.
func OAuthHandleCallback(ctx context.Context, provider, code, state, fallbackBaseURL, clientIP string) (model.User, error) {
	if !model.ValidOAuthProvider(provider) || !oauthProviderConfigured(provider) {
		return model.User{}, fmt.Errorf("oauth provider %q is not enabled", provider)
	}
	if !oauthConsumeState(provider, state) {
		return model.User{}, errors.New("invalid or expired oauth state")
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return model.User{}, errors.New("missing authorization code")
	}
	redirectURI := oauthCallbackURL(provider, fallbackBaseURL)
	profile, err := oauthExchangeAndFetchProfile(ctx, provider, code, redirectURI)
	if err != nil {
		return model.User{}, err
	}
	if strings.TrimSpace(profile.UID) == "" {
		return model.User{}, errors.New("oauth profile missing user identifier")
	}
	user, err := oauthResolveOrCreateUser(ctx, provider, profile, clientIP)
	if err != nil {
		return model.User{}, err
	}
	if user.Status != model.StatusActive {
		return model.User{}, errors.New("account is not active")
	}
	if profile.Email != "" {
		autoJoinOrgsByEmail(ctx, user.ID, profile.Email, provider == model.OAuthProviderOIDC)
	}
	return user, nil
}

func oauthExchangeAndFetchProfile(ctx context.Context, provider, code, redirectURI string) (oauthUserProfile, error) {
	var tokenURL, userInfoURL, clientID, clientSecret string
	switch provider {
	case model.OAuthProviderGitHub:
		tokenURL = "https://github.com/login/oauth/access_token"
		userInfoURL = "https://api.github.com/user"
		clientID = strings.TrimSpace(settingStr(model.SettingOAuthGitHubClientID))
		clientSecret = strings.TrimSpace(settingStr(model.SettingOAuthGitHubClientSecret))
	case model.OAuthProviderGoogle:
		tokenURL = "https://oauth2.googleapis.com/token"
		userInfoURL = "https://openidconnect.googleapis.com/v1/userinfo"
		clientID = strings.TrimSpace(settingStr(model.SettingOAuthGoogleClientID))
		clientSecret = strings.TrimSpace(settingStr(model.SettingOAuthGoogleClientSecret))
	case model.OAuthProviderLinuxDO:
		tokenURL = "https://connect.linux.do/oauth2/token"
		userInfoURL = "https://connect.linux.do/api/user"
		clientID = strings.TrimSpace(settingStr(model.SettingOAuthLinuxDOClientID))
		clientSecret = strings.TrimSpace(settingStr(model.SettingOAuthLinuxDOClientSecret))
	case model.OAuthProviderOIDC:
		doc, err := fetchOIDCDiscovery(ctx, settingStr(model.SettingOAuthOIDCIssuer))
		if err != nil {
			return oauthUserProfile{}, err
		}
		tokenURL = doc.TokenEndpoint
		userInfoURL = doc.UserinfoEndpoint
		clientID = strings.TrimSpace(settingStr(model.SettingOAuthOIDCClientID))
		clientSecret = strings.TrimSpace(settingStr(model.SettingOAuthOIDCClientSecret))
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return oauthUserProfile{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return oauthUserProfile{}, fmt.Errorf("oauth token exchange failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return oauthUserProfile{}, fmt.Errorf("oauth token exchange HTTP %d", resp.StatusCode)
	}
	var tokenResp struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return oauthUserProfile{}, fmt.Errorf("invalid oauth token response: %w", err)
	}
	if tokenResp.AccessToken == "" {
		if tokenResp.Error != "" {
			return oauthUserProfile{}, fmt.Errorf("oauth error: %s", tokenResp.Error)
		}
		return oauthUserProfile{}, errors.New("oauth token response missing access_token")
	}

	return fetchOAuthProfile(ctx, provider, userInfoURL, tokenResp.AccessToken)
}

func fetchOAuthProfile(ctx context.Context, provider, userInfoURL, accessToken string) (oauthUserProfile, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, userInfoURL, nil)
	if err != nil {
		return oauthUserProfile{}, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return oauthUserProfile{}, fmt.Errorf("oauth userinfo failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return oauthUserProfile{}, fmt.Errorf("oauth userinfo HTTP %d", resp.StatusCode)
	}
	var raw map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&raw); err != nil {
		return oauthUserProfile{}, fmt.Errorf("invalid oauth userinfo JSON: %w", err)
	}

	p := oauthUserProfile{}
	switch provider {
	case model.OAuthProviderGitHub:
		p.UID = anyToString(raw["id"])
		p.DisplayName = firstNonEmpty(anyToString(raw["name"]), anyToString(raw["login"]))
		p.Email = strings.ToLower(strings.TrimSpace(anyToString(raw["email"])))
		p.AvatarURL = anyToString(raw["avatar_url"])
		if p.Email == "" {
			if em := fetchGitHubPrimaryEmail(ctx, accessToken); em != "" {
				p.Email = em
			}
		}
	case model.OAuthProviderLinuxDO:
		p.UID = anyToString(raw["id"])
		p.DisplayName = firstNonEmpty(anyToString(raw["name"]), anyToString(raw["username"]))
		p.Email = strings.ToLower(strings.TrimSpace(anyToString(raw["email"])))
		p.AvatarURL = anyToString(raw["avatar_url"])
	default: // Google & generic OIDC
		p.UID = firstNonEmpty(anyToString(raw["sub"]), anyToString(raw["id"]))
		p.DisplayName = firstNonEmpty(anyToString(raw["name"]), anyToString(raw["preferred_username"]), anyToString(raw["email"]))
		p.Email = strings.ToLower(strings.TrimSpace(anyToString(raw["email"])))
		p.AvatarURL = anyToString(raw["picture"])
	}
	return p, nil
}

func fetchGitHubPrimaryEmail(ctx context.Context, accessToken string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/user/emails", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	resp, err := oauthHTTPClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		return ""
	}
	defer resp.Body.Close()
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512<<10)).Decode(&emails); err != nil {
		return ""
	}
	for _, e := range emails {
		if e.Primary && e.Verified && e.Email != "" {
			return strings.ToLower(strings.TrimSpace(e.Email))
		}
	}
	for _, e := range emails {
		if e.Verified && e.Email != "" {
			return strings.ToLower(strings.TrimSpace(e.Email))
		}
	}
	return ""
}

func oauthResolveOrCreateUser(ctx context.Context, provider string, profile oauthUserProfile, clientIP string) (model.User, error) {
	var binding model.UserOAuthBinding
	err := db.GetDB().WithContext(ctx).
		Where("provider = ? AND provider_uid = ?", provider, profile.UID).
		First(&binding).Error
	if err == nil {
		user, uErr := UserGetByID(binding.UserID)
		if uErr == nil {
			_ = db.GetDB().WithContext(ctx).Model(&binding).Updates(map[string]any{
				"email":        profile.Email,
				"display_name": profile.DisplayName,
				"avatar_url":   profile.AvatarURL,
			}).Error
			return user, nil
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return model.User{}, err
	}

	// Match existing user by email if available.
	if profile.Email != "" {
		if existing, eErr := userGetByEmail(profile.Email); eErr == nil {
			newBinding := model.UserOAuthBinding{
				UserID:      existing.ID,
				Provider:    provider,
				ProviderUID: profile.UID,
				Email:       profile.Email,
				DisplayName: profile.DisplayName,
				AvatarURL:   profile.AvatarURL,
			}
			_ = db.GetDB().WithContext(ctx).Create(&newBinding).Error
			return existing, nil
		}
	}

	// Create a new active user with a random password.
	randBuf := make([]byte, 16)
	_, _ = rand.Read(randBuf)
	username := buildUniqueOAuthUsername(provider, profile)
	newUser := model.User{
		Username:   username,
		Email:      profile.Email,
		Password:   hex.EncodeToString(randBuf),
		Role:       model.RoleUser,
		Status:     model.StatusActive,
		RegisterIP: strings.TrimSpace(clientIP),
	}
	if err := newUser.HashPassword(); err != nil {
		return model.User{}, err
	}
	err = db.GetDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := db.AcquireWriteLock(tx); err != nil {
			return err
		}
		if err := tx.Create(&newUser).Error; err != nil {
			return err
		}
		return tx.Create(&model.UserOAuthBinding{
			UserID:      newUser.ID,
			Provider:    provider,
			ProviderUID: profile.UID,
			Email:       profile.Email,
			DisplayName: profile.DisplayName,
			AvatarURL:   profile.AvatarURL,
		}).Error
	})
	if err != nil {
		return model.User{}, err
	}
	userCache.Set(int(newUser.ID), newUser)
	userNameIndex.Set(newUser.Username, int(newUser.ID))
	return newUser, nil
}

func buildUniqueOAuthUsername(provider string, profile oauthUserProfile) string {
	base := strings.TrimSpace(profile.DisplayName)
	if base == "" && profile.Email != "" {
		base = strings.Split(profile.Email, "@")[0]
	}
	base = strings.ToLower(base)
	var cleaned strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			cleaned.WriteRune(r)
		}
	}
	candidate := cleaned.String()
	if len(candidate) < 3 {
		candidate = provider + "_user"
	}
	if len(candidate) > 32 {
		candidate = candidate[:32]
	}
	if _, exists := userNameIndex.Get(candidate); !exists {
		return candidate
	}
	for i := 0; i < 10; i++ {
		buf := make([]byte, 3)
		_, _ = rand.Read(buf)
		next := fmt.Sprintf("%s_%s", candidate, hex.EncodeToString(buf))
		if _, exists := userNameIndex.Get(next); !exists {
			return next
		}
	}
	return fmt.Sprintf("%s_%d", provider, time.Now().UnixNano())
}

func autoJoinOrgsByEmail(ctx context.Context, userID uint, email string, isOIDC bool) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(email)), "@")
	if len(parts) != 2 {
		return
	}
	domain := parts[1]

	var orgs []model.Organization
	if err := db.GetDB().WithContext(ctx).Where("enabled = ?", true).Find(&orgs).Error; err != nil {
		return
	}
	globalAllowed := splitCSVLower(settingStr(model.SettingOAuthOIDCAutoOrgDomains))
	for _, org := range orgs {
		matched := false
		for _, d := range org.SSOEmailDomains {
			if strings.ToLower(strings.TrimSpace(d)) == domain {
				matched = true
				break
			}
		}
		if !matched && isOIDC && len(globalAllowed) > 0 && len(org.SSOEmailDomains) > 0 {
			for _, gd := range globalAllowed {
				if gd == domain {
					matched = true
					break
				}
			}
		}
		if !matched {
			continue
		}
		var count int64
		db.GetDB().WithContext(ctx).Model(&model.OrgMember{}).
			Where("org_id = ? AND user_id = ?", org.ID, userID).Count(&count)
		if count == 0 {
			_ = db.GetDB().WithContext(ctx).Create(&model.OrgMember{
				OrgID:  org.ID,
				UserID: userID,
				Role:   model.OrgRoleDeveloper,
			}).Error
		}
	}
}

// OAuthListUserBindings lists external identity bindings belonging to userID.
func OAuthListUserBindings(ctx context.Context, userID uint) ([]model.UserOAuthBinding, error) {
	bindings := []model.UserOAuthBinding{}
	err := db.GetDB().WithContext(ctx).Where("user_id = ?", userID).Order("id ASC").Find(&bindings).Error
	return bindings, err
}

// OAuthUnbindProvider removes a user's binding for the given provider.
func OAuthUnbindProvider(ctx context.Context, userID uint, provider string) error {
	if !model.ValidOAuthProvider(provider) {
		return errors.New("invalid provider")
	}
	res := db.GetDB().WithContext(ctx).
		Where("user_id = ? AND provider = ?", userID, provider).
		Delete(&model.UserOAuthBinding{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func anyToString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case json.Number:
		return x.String()
	default:
		return ""
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func splitCSVLower(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.ToLower(strings.TrimSpace(p)); t != "" {
			out = append(out, t)
		}
	}
	return out
}
