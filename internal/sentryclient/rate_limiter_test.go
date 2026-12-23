package sentryclient

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestRateLimiterRoundTripper_backoff(t *testing.T) {
	cases := []struct {
		name    string
		reset   func() string
		minWait time.Duration
	}{
		{"reset in the past", func() string { return strconv.FormatInt(time.Now().Add(-time.Second).Unix(), 10) }, time.Second},
		{"reset missing", func() string { return "" }, time.Second},
		{"reset about to pass", func() string { return strconv.FormatInt(time.Now().Unix()+1, 10) }, time.Second},
		{"reset in the future", func() string { return strconv.FormatInt(time.Now().Unix()+3, 10) }, 1500 * time.Millisecond},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var requests []time.Time
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests = append(requests, time.Now())
				if len(requests) == 1 {
					w.Header().Set("X-Sentry-Rate-Limit-ConcurrentRemaining", "0")
					w.Header().Set("X-Sentry-Rate-Limit-Reset", tc.reset())
					w.WriteHeader(http.StatusTooManyRequests)
				}
			}))
			defer server.Close()

			client := &http.Client{Transport: NewRateLimiterRoundTripper(nil)}
			resp, err := client.Get(server.URL)
			if err != nil {
				t.Fatalf("unexpected error: %s", err)
			}
			defer func() { _ = resp.Body.Close() }()

			if resp.StatusCode != http.StatusOK || len(requests) != 2 {
				t.Fatalf("expected status 200 after 2 requests, got status %d after %d", resp.StatusCode, len(requests))
			}
			if wait := requests[1].Sub(requests[0]); wait < tc.minWait {
				t.Errorf("expected to wait at least %s before retrying, waited %s", tc.minWait, wait)
			}
		})
	}
}
