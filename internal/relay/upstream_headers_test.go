package relay

import (
	"net/http"
	"testing"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/looplj/axonhub/llm/httpclient"
)

func TestParseUpstreamRateHeaders(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	h1 := http.Header{}
	h1.Set("Retry-After", "45")
	h1.Set("x-ratelimit-remaining-requests", "0")
	hint1 := parseUpstreamRateHeaders(h1, now)
	if !hint1.Exhausted || hint1.RetryAfter != 45*time.Second || hint1.ResetAt == nil || !hint1.ResetAt.Equal(now.Add(45*time.Second)) {
		t.Fatalf("unexpected hint1: %+v", hint1)
	}

	h2 := http.Header{}
	h2.Set("Retry-After", now.Add(2*time.Minute).UTC().Format(http.TimeFormat))
	h2.Set("anthropic-ratelimit-tokens-reset", now.Add(5*time.Minute).UTC().Format(time.RFC3339))
	h2.Set("anthropic-ratelimit-tokens-remaining", "0")
	hint2 := parseUpstreamRateHeaders(h2, now)
	if !hint2.Exhausted || hint2.RetryAfter != 5*time.Minute {
		t.Fatalf("unexpected hint2: %+v", hint2)
	}

	h3 := http.Header{}
	h3.Set("x-ratelimit-reset-requests", "2m30s")
	h3.Set("x-ratelimit-remaining-requests", "12")
	hint3 := parseUpstreamRateHeaders(h3, now)
	if hint3.Exhausted || hint3.RetryAfter != 150*time.Second {
		t.Fatalf("unexpected hint3: %+v", hint3)
	}
}

func TestClassifyGenericChannelSubscriptionQuotaMessages(t *testing.T) {
	cases := []struct {
		name string
		msg  string
		want ErrorClass
	}{
		{"5-hour quota hit", "You have reached your 5-hour coding plan usage limit. Resets in 2 hours.", ErrorClassQuota},
		{"7-day quota hit", "Weekly quota exceeded (7-day usage limit reached).", ErrorClassQuota},
		{"Chinese subscription quota", "您的套餐额度已用完，请等待下个周期重置。", ErrorClassQuota},
		{"Transient busy RPM 429 stays rate", "The service is temporarily busy. Please retry later.", ErrorClassRate},
		{"Resource exhausted stays rate", "Resource has been exhausted (e.g. check quota).", ErrorClassRate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := &httpclient.Error{StatusCode: http.StatusTooManyRequests, Body: []byte(`{"error":{"message":"` + tc.msg + `"}}`)}
			class, _ := classifyUpstreamErrorForChannel(err, model.DialectGeneric)
			if class != tc.want {
				t.Fatalf("classify(%q) = %s, want %s", tc.msg, class, tc.want)
			}
		})
	}
}
