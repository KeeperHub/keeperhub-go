package keeperhub

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		name   string
		header string
		want   time.Duration
		ok     bool
	}{
		{"absent", "", 0, false},
		{"seconds", "7", 7 * time.Second, true},
		{"zero seconds", "0", 0, true},
		{"seconds at cap", "30", 30 * time.Second, true},
		{"seconds over cap", "31", 30 * time.Second, true},
		{"seconds capped", "3600", maxRetryAfter, true},
		{"huge seconds capped", "99999999999999", maxRetryAfter, true},
		{"overflowing seconds capped", "999999999999999999999999", maxRetryAfter, true},
		{"overflowing negative seconds", "-999999999999999999999999", 0, false},
		{"negative seconds", "-1", 0, false},
		{"http date", now.Add(20 * time.Second).Format(http.TimeFormat), 20 * time.Second, true},
		{"http date capped", now.Add(time.Hour).Format(http.TimeFormat), maxRetryAfter, true},
		{"http date in the past", now.Add(-time.Minute).Format(http.TimeFormat), 0, true},
		{"garbage", "soon", 0, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := http.Header{}
			if tc.header != "" {
				h.Set("Retry-After", tc.header)
			}
			got, ok := retryAfter(h, now)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestBackoffUsesCappedRetryAfterFor429And503(t *testing.T) {
	header := func(value string) http.Header {
		h := http.Header{}
		h.Set("Retry-After", value)
		return h
	}
	var told []time.Duration
	c := &Client{onRetryWait: func(_ context.Context, wait time.Duration) { told = append(told, wait) }}

	assert.Equal(t, 5*time.Second, c.backoff(time.Second, 30*time.Second, 0, &http.Response{StatusCode: http.StatusTooManyRequests, Header: header("5")}))
	assert.Equal(t, 30*time.Second, c.backoff(time.Second, 30*time.Second, 0, &http.Response{StatusCode: http.StatusServiceUnavailable, Header: header("3600")}))
	assert.Equal(t, time.Second, c.backoff(time.Second, 30*time.Second, 0, &http.Response{StatusCode: http.StatusInternalServerError, Header: header("5")}))
	assert.Equal(t, time.Second, c.backoff(time.Second, 30*time.Second, 0, &http.Response{StatusCode: http.StatusServiceUnavailable, Header: header("Mon, 02 Jan 2099 15:04:05 PST")}),
		"a Retry-After the client cannot parse falls back to exponential backoff, never an uncapped wait")
	assert.Equal(t, []time.Duration{5 * time.Second, 30 * time.Second}, told, "OnRetryWait hears every Retry-After wait")
}

func TestCheckRetry_RefusedRedirectIsFinal(t *testing.T) {
	ctx := context.WithValue(context.Background(), replayableKey{}, true)

	retry, err := checkRetry(ctx, nil, &url.Error{Op: "Get", URL: "http://example.test", Err: errInsecureRedirect})

	assert.False(t, retry)
	assert.NoError(t, err)
}

func TestRedactURL(t *testing.T) {
	tests := map[string]string{
		"http://user:pw@h/x?token=hunter2#frag":       "http://h/x",
		"http://user:pw@h:bad/x?token=hunter2#frag":   "http://h:bad/x",
		"http://user:pw@h:bad/p@x?token=hunter2#frag": "http://h:bad/p@x",
		"http://h/p%zz?token=hunter2":                 "http://h/p%zz",
	}
	for raw, want := range tests {
		got := redactURL(raw)
		assert.Equal(t, want, got, raw)
		for _, leak := range []string{"pw", "hunter2", "frag"} {
			assert.NotContains(t, got, leak, raw)
		}
	}
}
