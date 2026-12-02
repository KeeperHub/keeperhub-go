package keeperhub_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	keeperhub "github.com/keeperhub/keeperhub-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rateLimitedServer answers 429 with retryAfter (empty omits the header) for
// the first limited requests and 200 afterwards, counting every request.
func rateLimitedServer(t *testing.T, retryAfter string, limited int32) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	return statusServer(t, http.StatusTooManyRequests, retryAfter, limited)
}

// statusServer answers status with retryAfter (empty omits the header) for the
// first failing requests and 200 afterwards, counting every request.
func statusServer(t *testing.T, status int, retryAfter string, failing int32) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= failing {
			if retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// waitRecorder records what OnRetryWait is told; safe across goroutines.
type waitRecorder struct {
	mu    sync.Mutex
	waits []time.Duration
	ctxs  []context.Context
}

func (w *waitRecorder) hook(ctx context.Context, wait time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.waits = append(w.waits, wait)
	w.ctxs = append(w.ctxs, ctx)
}

func TestRateLimitWithoutRetryAfterIsNotRetried(t *testing.T) {
	srv, calls := rateLimitedServer(t, "", 10)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
	assert.Equal(t, int32(1), calls.Load())
}

func TestRateLimitWithRetryAfterSecondsIsRetried(t *testing.T) {
	srv, calls := rateLimitedServer(t, "1", 1)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

	start := time.Now()
	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	require.NoError(t, err)
	assert.Equal(t, int32(2), calls.Load())
	assert.GreaterOrEqual(t, time.Since(start), time.Second, "the client must wait the Retry-After it was given")
}

func TestRateLimitWithRetryAfterDateIsRetried(t *testing.T) {
	srv, calls := rateLimitedServer(t, time.Now().Add(-time.Second).UTC().Format(http.TimeFormat), 1)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	require.NoError(t, err)
	assert.Equal(t, int32(2), calls.Load())
}

func TestRateLimitRetriesStayWithinBudget(t *testing.T) {
	srv, calls := rateLimitedServer(t, "0", 100)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr, "an exhausted rate limit still reaches the caller as a 429")
	assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
	assert.Equal(t, "rate limited", apiErr.Message)
	assert.Equal(t, int32(4), calls.Load(), "one attempt plus three retries")
}

func TestRateLimitRetriesFollowRetryMax(t *testing.T) {
	srv, calls := rateLimitedServer(t, "0", 100)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL, RetryMax: ptr(1)})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, int32(2), calls.Load(), "one attempt plus one retry")
}

func TestRateLimitWaitHonoursContextCancellation(t *testing.T) {
	srv, calls := rateLimitedServer(t, "30", 100)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := client.DoJSON(ctx, http.MethodGet, "/api/x", nil, nil)

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Equal(t, int32(1), calls.Load())
}

func TestRateLimitRetryWaitIsReported(t *testing.T) {
	srv, _ := rateLimitedServer(t, "1", 1)
	rec := &waitRecorder{}
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL, OnRetryWait: rec.hook})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	require.NoError(t, err)
	assert.Equal(t, []time.Duration{time.Second}, rec.waits)
}

func TestRetryWaitIsReportedForEveryRetryAfter(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	rec := &waitRecorder{}
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL, OnRetryWait: rec.hook})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	require.NoError(t, err)
	assert.Equal(t, int32(3), calls.Load())
	assert.Equal(t, []time.Duration{0, 0}, rec.waits, "a 503 Retry-After is reported like a 429 one")
}

type ctxMarker struct{}

func TestRetryWaitHookReceivesRequestContext(t *testing.T) {
	srv, _ := rateLimitedServer(t, "0", 1)
	rec := &waitRecorder{}
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL, OnRetryWait: rec.hook})

	ctx := context.WithValue(context.Background(), ctxMarker{}, "caller")
	_, err := client.DoJSON(ctx, http.MethodGet, "/api/x", nil, nil)

	require.NoError(t, err)
	require.Len(t, rec.ctxs, 1)
	assert.Equal(t, "caller", rec.ctxs[0].Value(ctxMarker{}))
}

func TestPersistentServerErrorReturnsAPIError(t *testing.T) {
	var calls, conns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		// Retry-After keeps the default backoff from sleeping between attempts.
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"maintenance","request_id":"req_9"}`))
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, "HTTP 503: maintenance (request_id: req_9)", apiErr.Error())
	assert.Equal(t, int32(4), calls.Load(), "one attempt plus three retries")
	assert.Equal(t, int32(1), conns.Load(), "discarded responses are drained so the connection is reused")
}

func TestUnrecoverableTransportErrorNamesTheAttempts(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer srv.Close()
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/x", nil)
	require.NoError(t, err)

	resp, err := client.Do(req)

	assert.Nil(t, resp)
	require.ErrorContains(t, err, "giving up after 1 attempt(s)")
	assert.ErrorContains(t, err, "certificate")
	assert.Equal(t, int32(0), calls.Load())
}

func TestServerErrorIsRetriedForSafeMethods(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			srv, calls := statusServer(t, http.StatusServiceUnavailable, "0", 100)
			client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

			_, err := client.DoJSON(context.Background(), method, "/api/x", nil, nil)

			var apiErr *keeperhub.APIError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, int32(4), calls.Load(), "one attempt plus three retries")
		})
	}
}

func TestServerErrorIsNotReplayedForUnsafeMethods(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			srv, calls := statusServer(t, http.StatusServiceUnavailable, "0", 100)
			client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

			_, err := client.DoJSON(context.Background(), method, "/api/x", map[string]int{"version": 1}, nil)

			var apiErr *keeperhub.APIError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, http.StatusServiceUnavailable, apiErr.StatusCode)
			assert.Equal(t, int32(1), calls.Load(), "%s without an Idempotency-Key is never replayed", method)
		})
	}
}

func TestServerErrorIsRetriedWithIdempotencyKey(t *testing.T) {
	srv, calls := statusServer(t, http.StatusInternalServerError, "0", 1)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	_, err := client.DoJSON(context.Background(), http.MethodPost, "/api/x", map[string]int{"n": 1}, nil,
		keeperhub.WithIdempotencyKey("create-1"))

	require.NoError(t, err)
	assert.Equal(t, int32(2), calls.Load())
}

func TestRateLimitIsRetriedForUnsafeMethods(t *testing.T) {
	srv, calls := rateLimitedServer(t, "0", 1)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

	_, err := client.DoJSON(context.Background(), http.MethodPost, "/api/x", map[string]int{"n": 1}, nil)

	require.NoError(t, err)
	assert.Equal(t, int32(2), calls.Load(), "a rate-limited POST was not processed, so it is sent again")
}

// droppingServer closes every connection without answering.
func droppingServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		_ = conn.Close()
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestTransportErrorIsNotReplayedForPOST(t *testing.T) {
	srv, calls := droppingServer(t)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	_, err := client.DoJSON(context.Background(), http.MethodPost, "/api/x", map[string]int{"n": 1}, nil)

	require.ErrorContains(t, err, "giving up after 1 attempt(s)")
	assert.ErrorContains(t, err, "EOF", "a dropped connection is still named")
	assert.Equal(t, int32(1), calls.Load())
}

func TestTransportErrorIsRetriedForGET(t *testing.T) {
	srv, calls := droppingServer(t)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	require.ErrorContains(t, err, "giving up after 4 attempt(s)")
	assert.Equal(t, int32(4), calls.Load())
}

func TestReplaySafeMarkDoesNotLeakThroughAReusedContext(t *testing.T) {
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"name":"Alerts","changed":true}`))
	}))
	t.Cleanup(srv.Close)
	var reused context.Context
	client := newClient(t, keeperhub.ClientOptions{
		Host:       srv.URL,
		OnResponse: func(resp *http.Response) { reused = resp.Request.Context() },
	})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	_, err := client.PutWorkflowByKey(context.Background(), "acme", keeperhub.WorkflowInput{Name: "Alerts"})
	require.NoError(t, err)
	require.NotNil(t, reused)

	_, err = client.DoJSON(reused, http.MethodPost, "/api/x", map[string]int{"n": 1}, nil)

	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, int32(1), posts.Load(), "a POST is not replayed because its context came from a replay-safe call")
}

func TestUpdateWorkflowIsNotReplayed(t *testing.T) {
	srv, calls := statusServer(t, http.StatusBadGateway, "", 100)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	_, err := client.UpdateWorkflow(context.Background(), "w1", keeperhub.WorkflowPatch{Name: ptr("Alerts")})

	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, int32(1), calls.Load(), "a PATCH is sent once")
}

func TestDoPOSTIsNotReplayed(t *testing.T) {
	srv, calls := statusServer(t, http.StatusBadGateway, "", 100)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/x", strings.NewReader(`{"n":1}`))
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
	assert.Equal(t, int32(1), calls.Load(), "a POST through Do is sent once")
}
