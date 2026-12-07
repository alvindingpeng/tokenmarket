package relay

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/looplj/axonhub/llm/httpclient"
)

const (
	minRateHintCooldown = 5 * time.Second
	maxRateHintCooldown = 24 * time.Hour
)

// UpstreamRateHint captures parsed rate-limit / quota-reset signals from upstream HTTP headers.
type UpstreamRateHint struct {
	ResetAt    *time.Time
	RetryAfter time.Duration
	Remaining  *int64
	Exhausted  bool
}

func extractErrorHeaders(err error) http.Header {
	var httpErr *httpclient.Error
	if errors.As(err, &httpErr) && httpErr != nil {
		return httpErr.Headers
	}
	return nil
}

func parseUpstreamRateHeaders(h http.Header, now time.Time) UpstreamRateHint {
	var hint UpstreamRateHint
	if len(h) == 0 {
		return hint
	}
	if now.IsZero() {
		now = time.Now()
	}

	// 1. Parse Retry-After first if present.
	if raw := strings.TrimSpace(h.Get("Retry-After")); raw != "" {
		if sec, err := strconv.ParseInt(raw, 10, 64); err == nil && sec > 0 {
			d := clampRateCooldown(time.Duration(sec) * time.Second)
			hint.RetryAfter = d
			t := now.Add(d)
			hint.ResetAt = &t
		} else if t, err := http.ParseTime(raw); err == nil && t.After(now) {
			d := clampRateCooldown(t.Sub(now))
			hint.RetryAfter = d
			clamped := now.Add(d)
			hint.ResetAt = &clamped
		}
	}

	// 2. Parse remaining request/token/quota headers.
	remainingKeys := []string{
		"x-ratelimit-remaining-requests",
		"x-ratelimit-remaining-tokens",
		"anthropic-ratelimit-requests-remaining",
		"anthropic-ratelimit-tokens-remaining",
		"x-quota-remaining",
		"x-ratelimit-remaining",
	}
	for _, k := range remainingKeys {
		raw := strings.TrimSpace(h.Get(k))
		if raw == "" {
			continue
		}
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
			if hint.Remaining == nil || v < *hint.Remaining {
				val := v
				hint.Remaining = &val
			}
			if v <= 0 {
				hint.Exhausted = true
			}
		} else if f, err := strconv.ParseFloat(raw, 64); err == nil {
			v := int64(f)
			if hint.Remaining == nil || v < *hint.Remaining {
				val := v
				hint.Remaining = &val
			}
			if f <= 0 {
				hint.Exhausted = true
			}
		}
	}

	// 3. Parse reset timestamps / durations (take the longest applicable reset window).
	resetKeys := []string{
		"x-ratelimit-reset-requests",
		"x-ratelimit-reset-tokens",
		"anthropic-ratelimit-requests-reset",
		"anthropic-ratelimit-tokens-reset",
		"x-ratelimit-reset",
		"x-quota-reset",
	}
	for _, k := range resetKeys {
		raw := strings.TrimSpace(h.Get(k))
		if raw == "" {
			continue
		}
		if d, until, ok := parseRateResetValue(raw, now); ok && d > 0 {
			if d > hint.RetryAfter {
				hint.RetryAfter = d
				hint.ResetAt = &until
			}
		}
	}

	return hint
}

func clampRateCooldown(d time.Duration) time.Duration {
	if d < minRateHintCooldown {
		return minRateHintCooldown
	}
	if d > maxRateHintCooldown {
		return maxRateHintCooldown
	}
	return d
}

func parseRateResetValue(raw string, now time.Time) (time.Duration, time.Time, bool) {
	if raw == "" {
		return 0, time.Time{}, false
	}
	// Go duration format (OpenAI style: "1s", "1m30s", "6h12m", "20ms")
	if d, err := time.ParseDuration(raw); err == nil && d > 0 {
		clamped := clampRateCooldown(d)
		return clamped, now.Add(clamped), true
	}
	// RFC3339 timestamp (Anthropic / standard ISO8601)
	if t, err := time.Parse(time.RFC3339, raw); err == nil && t.After(now) {
		clamped := clampRateCooldown(t.Sub(now))
		return clamped, now.Add(clamped), true
	}
	// Numeric seconds (either relative delay or Unix epoch)
	if sec, err := strconv.ParseInt(raw, 10, 64); err == nil && sec > 0 {
		if sec > 1_000_000_000 { // Unix timestamp in seconds
			t := time.Unix(sec, 0)
			if t.After(now) {
				clamped := clampRateCooldown(t.Sub(now))
				return clamped, now.Add(clamped), true
			}
			return 0, time.Time{}, false
		}
		clamped := clampRateCooldown(time.Duration(sec) * time.Second)
		return clamped, now.Add(clamped), true
	}
	return 0, time.Time{}, false
}
