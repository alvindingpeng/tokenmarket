package op

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
)

// turnstileVerifyURL is overridable in tests.
var turnstileVerifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

var turnstileHTTPClient = &http.Client{Timeout: 5 * time.Second}

// TurnstilePublicConfig returns whether Turnstile is active and its public site key.
func TurnstilePublicConfig() (enabled bool, siteKey string) {
	on, _ := SettingGetBool(model.SettingKeyTurnstileEnabled)
	if !on {
		return false, ""
	}
	sk := settingStr(model.SettingKeyTurnstileSiteKey)
	sec := settingStr(model.SettingKeyTurnstileSecretKey)
	if sk == "" || sec == "" {
		return false, ""
	}
	return true, sk
}

// VerifyTurnstile verifies a Cloudflare Turnstile token when Turnstile is enabled.
func VerifyTurnstile(ctx context.Context, token, remoteIP string) error {
	enabled, _ := TurnstilePublicConfig()
	if !enabled {
		return nil
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return errors.New("captcha verification required")
	}
	secret := settingStr(model.SettingKeyTurnstileSecretKey)
	form := url.Values{}
	form.Set("secret", secret)
	form.Set("response", token)
	if ip := strings.TrimSpace(remoteIP); ip != "" {
		form.Set("remoteip", ip)
	}
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, turnstileVerifyURL, strings.NewReader(form.Encode()))
	if err != nil {
		return errors.New("captcha verification failed")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := turnstileHTTPClient.Do(req)
	if err != nil {
		return errors.New("captcha verification unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("captcha verification failed")
	}
	var out struct {
		Success bool `json:"success"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || !out.Success {
		return errors.New("captcha verification failed")
	}
	return nil
}

func parseDomainList(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r' || r == ' ' || r == '\t'
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		d := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(p), "@"))
		if d != "" {
			out = append(out, d)
		}
	}
	return out
}

func domainMatches(domain, pattern string) bool {
	return domain == pattern || strings.HasSuffix(domain, "."+pattern)
}

// ValidateEmailDomain enforces optional email domain allowlist (priority) or blocklist.
func ValidateEmailDomain(email string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	at := strings.LastIndex(email, "@")
	if at <= 0 || at == len(email)-1 {
		return errors.New("invalid email")
	}
	domain := email[at+1:]

	allowList := parseDomainList(settingStr(model.SettingKeyRegisterEmailAllowDomains))
	if len(allowList) > 0 {
		for _, d := range allowList {
			if domainMatches(domain, d) {
				return nil
			}
		}
		return errors.New("email domain is not allowed")
	}

	blockList := parseDomainList(settingStr(model.SettingKeyRegisterEmailBlockDomains))
	for _, d := range blockList {
		if domainMatches(domain, d) {
			return errors.New("email domain is not allowed")
		}
	}
	return nil
}

var (
	registerIPMu   sync.Mutex
	registerIPHits = map[string][]time.Time{}
)

// ResetAntiSpamStateForTest clears in-memory registration IP tracking.
func ResetAntiSpamStateForTest() {
	registerIPMu.Lock()
	registerIPHits = map[string][]time.Time{}
	registerIPMu.Unlock()
}

func pruneRegisterHitsLocked(ip string, now time.Time) []time.Time {
	cutoff := now.Add(-24 * time.Hour)
	hits := registerIPHits[ip]
	kept := hits[:0]
	for _, ts := range hits {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) == 0 {
		delete(registerIPHits, ip)
		return nil
	}
	registerIPHits[ip] = kept
	return kept
}

// CheckRegisterIPRateLimit checks hourly and daily registration limits for clientIP.
func CheckRegisterIPRateLimit(clientIP string) error {
	ip := strings.TrimSpace(clientIP)
	if ip == "" {
		return nil
	}
	hourlyLimit, _ := SettingGetInt(model.SettingKeyRegisterIPHourlyLimit)
	dailyLimit, _ := SettingGetInt(model.SettingKeyRegisterIPDailyLimit)
	if hourlyLimit <= 0 && dailyLimit <= 0 {
		return nil
	}

	now := time.Now()
	hourAgo := now.Add(-time.Hour)
	registerIPMu.Lock()
	defer registerIPMu.Unlock()

	hits := pruneRegisterHitsLocked(ip, now)
	if dailyLimit > 0 && len(hits) >= dailyLimit {
		return errors.New("too many registrations from this IP today")
	}
	if hourlyLimit > 0 {
		hourly := 0
		for _, ts := range hits {
			if ts.After(hourAgo) {
				hourly++
			}
		}
		if hourly >= hourlyLimit {
			return errors.New("too many registrations from this IP, try again later")
		}
	}
	return nil
}

// RecordRegisterIP records a successful registration timestamp for clientIP.
func RecordRegisterIP(clientIP string) {
	ip := strings.TrimSpace(clientIP)
	if ip == "" {
		return
	}
	now := time.Now()
	registerIPMu.Lock()
	defer registerIPMu.Unlock()
	hits := pruneRegisterHitsLocked(ip, now)
	registerIPHits[ip] = append(hits, now)
}
