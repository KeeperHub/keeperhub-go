package keeperhub_test

import (
	"context"
	"io"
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

// doCapture sends one GET through a client built from opts, with header set on
// the request, and returns the headers the server received.
func doCapture(t *testing.T, opts keeperhub.ClientOptions, header http.Header) http.Header {
	t.Helper()
	rec := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	opts.Host = srv.URL
	client := newClient(t, opts)

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/test", nil)
	require.NoError(t, err)
	for k, v := range header {
		req.Header[k] = v
	}

	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	return rec.last(t).header
}

func TestClientSetsCustomHeaders(t *testing.T) {
	got := doCapture(t, keeperhub.ClientOptions{
		Headers:    map[string]string{"CF-Access-Client-Id": "my-client-id"},
		APIVersion: "1",
	}, nil)

	assert.Equal(t, "my-client-id", got.Get("CF-Access-Client-Id"))
	assert.Equal(t, "1", got.Get("KeeperHub-Version"))
}

func TestClientSetsUserAgent(t *testing.T) {
	got := doCapture(t, keeperhub.ClientOptions{UserAgent: "terraform-provider-keeperhub/1.0.0"}, nil)

	assert.Equal(t, "terraform-provider-keeperhub/1.0.0", got.Get("User-Agent"))
}

func TestClientDefaultUserAgent(t *testing.T) {
	got := doCapture(t, keeperhub.ClientOptions{}, nil)

	assert.Equal(t, "keeperhub-go", got.Get("User-Agent"))
	assert.Empty(t, got.Get("KeeperHub-Version"), "no API version header unless one is configured")
}

func TestNewClient_RejectsReservedHeaders(t *testing.T) {
	for _, name := range []string{"Authorization", "user-agent", "KEEPERHUB-VERSION"} {
		t.Run(name, func(t *testing.T) {
			client, err := keeperhub.NewClient(keeperhub.ClientOptions{
				Host:    "http://127.0.0.1:1",
				Headers: map[string]string{name: "from-headers"},
			})

			assert.Nil(t, client)
			require.ErrorContains(t, err, "header "+name+" is set by the client")
		})
	}
}

func TestClient_OwnedHeadersReplaceRequestHeaders(t *testing.T) {
	got := doCapture(t, keeperhub.ClientOptions{Token: "kh_secret", UserAgent: "sdk/1", APIVersion: "2"}, http.Header{
		"Authorization":     {"Bearer other"},
		"User-Agent":        {"other/1"},
		"Keeperhub-Version": {"9"},
	})

	assert.Equal(t, "Bearer kh_secret", got.Get("Authorization"))
	assert.Equal(t, "sdk/1", got.Get("User-Agent"))
	assert.Equal(t, "2", got.Get("KeeperHub-Version"))
}

func TestClient_RequestHeadersWinOverClientHeaders(t *testing.T) {
	got := doCapture(t, keeperhub.ClientOptions{
		Headers: map[string]string{"X-Custom": "client-wide", "X-Other": "client-wide"},
	}, http.Header{"X-Custom": {"per-request"}})

	assert.Equal(t, "per-request", got.Get("X-Custom"))
	assert.Equal(t, "client-wide", got.Get("X-Other"))
}

func TestClientSetsAuthorizationHeader(t *testing.T) {
	got := doCapture(t, keeperhub.ClientOptions{Token: "my-secret-token"}, nil)

	assert.Equal(t, "Bearer my-secret-token", got.Get("Authorization"))
}

func TestClientNoAuthorizationHeaderWhenTokenEmpty(t *testing.T) {
	got := doCapture(t, keeperhub.ClientOptions{}, nil)

	assert.Empty(t, got.Get("Authorization"))
}

func TestClientSetsOrgOverrideHeader(t *testing.T) {
	got := doCapture(t, keeperhub.ClientOptions{OrgOverride: "org_abc123"}, nil)

	assert.Equal(t, "org_abc123", got.Get("X-Organization-Id"))
}

func TestClientNoOrgHeaderWhenOrgOverrideEmpty(t *testing.T) {
	got := doCapture(t, keeperhub.ClientOptions{}, nil)

	assert.Empty(t, got.Get("X-Organization-Id"))
}

func TestClientOrgOverride_DoesNotOverwriteExistingHeader(t *testing.T) {
	got := doCapture(t, keeperhub.ClientOptions{OrgOverride: "flag-org"}, http.Header{
		"X-Organization-Id": {"tool-arg-org"},
	})

	assert.Equal(t, "tool-arg-org", got.Get("X-Organization-Id"), "per-request X-Organization-Id must not be overwritten by OrgOverride")
}

func TestClientOrgOverride_ReplacesHeadersEntryWhateverTheCase(t *testing.T) {
	for range 20 {
		got := doCapture(t, keeperhub.ClientOptions{
			OrgOverride: "flag-org",
			Headers:     map[string]string{"x-organization-id": "headers-org"},
		}, nil)

		assert.Equal(t, []string{"flag-org"}, got.Values("X-Organization-Id"))
	}
}

func TestClientCallsOnResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Deprecation", "true")
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	var seen []string
	client := newClient(t, keeperhub.ClientOptions{
		Host:       srv.URL,
		OnResponse: func(resp *http.Response) { seen = append(seen, resp.Header.Get("Deprecation")) },
	})

	req, err := http.NewRequest(http.MethodGet, srv.URL+"/test", nil)
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, []string{"true"}, seen)
}

func TestAPIErrorFormatsMessage(t *testing.T) {
	body := io.NopCloser(strings.NewReader(`{"error":"not found"}`))
	resp := &http.Response{
		StatusCode: http.StatusNotFound,
		Body:       body,
	}

	apiErr := keeperhub.NewAPIError(resp)
	assert.Equal(t, http.StatusNotFound, apiErr.StatusCode)
	assert.Contains(t, apiErr.Error(), "404")
	assert.Contains(t, apiErr.Error(), "not found")
}

func TestAPIErrorNonJSONBody(t *testing.T) {
	body := io.NopCloser(strings.NewReader("plain text error"))
	resp := &http.Response{
		StatusCode: http.StatusInternalServerError,
		Body:       body,
	}

	apiErr := keeperhub.NewAPIError(resp)
	assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
	assert.Contains(t, apiErr.Error(), "500")
}

func TestNewClient_RejectsBadHost(t *testing.T) {
	for _, host := range []string{"ftp://app.keeperhub.com", "https://user:hunter2@app.keeperhub.com", "https://app.keeperhub.com?x=1", "https://", "http:/localhost"} {
		t.Run(host, func(t *testing.T) {
			client, err := keeperhub.NewClient(keeperhub.ClientOptions{Host: host})

			assert.Nil(t, client)
			require.ErrorIs(t, err, keeperhub.ErrInvalidHost)
			assert.NotContains(t, err.Error(), "hunter2")
		})
	}
}

func TestNewClient_RejectsRetryMaxOutOfRange(t *testing.T) {
	for _, n := range []int{-1, 11} {
		client, err := keeperhub.NewClient(keeperhub.ClientOptions{RetryMax: ptr(n)})

		assert.Nil(t, client)
		require.ErrorContains(t, err, "RetryMax must be between 0 and 10")
	}
	_, err := keeperhub.NewClient(keeperhub.ClientOptions{RetryMax: ptr(10)})
	require.NoError(t, err)
}

// countingTransport counts round trips before handing them to http.DefaultTransport.
type countingTransport struct{ trips atomic.Int32 }

func (c *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.trips.Add(1)
	return http.DefaultTransport.RoundTrip(req)
}

func TestNewClient_UsesInjectedHTTPClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	transport := &countingTransport{}
	injected := &http.Client{Transport: transport}
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL, HTTPClient: injected})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)
	require.NoError(t, err)

	assert.Equal(t, int32(1), transport.trips.Load())
	assert.Nil(t, injected.CheckRedirect, "the caller's client is copied, not modified")
}

func TestNewClient_InjectedHTTPClientGetsRedirectPolicy(t *testing.T) {
	target, rec := redirectTarget(t)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(target.URL, "127.0.0.1", "localhost", 1)+"/next", http.StatusFound)
	}))
	defer origin.Close()

	client := newClient(t, keeperhub.ClientOptions{
		Host:       origin.URL,
		HTTPClient: &http.Client{},
		Headers:    map[string]string{"CF-Access-Client-Secret": "secret"},
	})
	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)
	require.NoError(t, err)

	assert.Empty(t, rec.last(t).header.Get("CF-Access-Client-Secret"))
}

func TestNewClient_RetryMaxZeroDisablesRetries(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL, RetryMax: ptr(0)})
	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusServiceUnavailable, apiErr.StatusCode)
	assert.Equal(t, int32(1), calls.Load())
}

func TestNewClient_InjectedTimeoutsApply(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	client := newClient(t, keeperhub.ClientOptions{
		Host:       srv.URL,
		HTTPClient: &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 50 * time.Millisecond}},
		RetryMax:   ptr(0),
	})

	start := time.Now()
	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	require.ErrorContains(t, err, "timeout awaiting response headers")
	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Equal(t, int32(1), calls.Load())
}

func TestDo_RefusesAnotherOrigin(t *testing.T) {
	srv, rec := redirectTarget(t)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL, Token: "kh_secret"})

	for _, target := range []string{
		foreign(srv.URL) + "/api/x",
		strings.Replace(srv.URL, "http://", "https://", 1) + "/api/x",
		"http://127.0.0.1:1/api/x",
		"ftp://127.0.0.1/api/x",
	} {
		req, err := http.NewRequest(http.MethodGet, target, nil)
		require.NoError(t, err)

		resp, err := client.Do(req)

		assert.Nil(t, resp)
		require.ErrorContains(t, err, "not on the client's origin", target)
	}
	assert.Equal(t, 0, rec.count(), "a refused request is never sent")
}

func TestDo_BuffersBodyForRetries(t *testing.T) {
	rec := &capture{}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/x", strings.NewReader(`{"n":1}`))
	require.NoError(t, err)
	req.Header.Set("Idempotency-Key", "k1")
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Equal(t, 2, rec.count())
	assert.Equal(t, `{"n":1}`, string(rec.last(t).body), "the retry resends the same body")
}

func TestNewClient_RejectsCaseVariantHeaders(t *testing.T) {
	client, err := keeperhub.NewClient(keeperhub.ClientOptions{
		Headers: map[string]string{"x-b": "4", "X-B": "3", "x-a": "1", "X-A": "2", "X-C": "5"},
	})

	assert.Nil(t, client)
	var headerErr *keeperhub.HeaderError
	require.ErrorAs(t, err, &headerErr)
	assert.Equal(t, keeperhub.HeaderError{Name: "X-A and x-a", Reason: "duplicate"}, *headerErr, "the first clash in sorted order, both spellings sorted")
	assert.EqualError(t, err, "keeperhub: Headers names the same header more than once: X-A and x-a")
}

func TestNewClient_ReservedHeaderIsAHeaderError(t *testing.T) {
	_, err := keeperhub.NewClient(keeperhub.ClientOptions{Headers: map[string]string{"user-agent": "x", "Authorization": "y"}})

	var headerErr *keeperhub.HeaderError
	require.ErrorAs(t, err, &headerErr)
	assert.Equal(t, keeperhub.HeaderError{Name: "Authorization", Reason: "reserved"}, *headerErr)
}

func TestWithHeader_EmptyValueBlanksClientHeader(t *testing.T) {
	srv, rec := redirectTarget(t)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL, Headers: map[string]string{"X-Foo": "client-wide"}})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil, keeperhub.WithHeader("X-Foo", ""))

	require.NoError(t, err)
	assert.Equal(t, []string{""}, rec.last(t).header.Values("X-Foo"))
}

func TestNewClient_CallerCheckRedirectRunsAfterPolicy(t *testing.T) {
	target, rec := redirectTarget(t)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, foreign(target.URL)+"/next", http.StatusFound)
	}))
	defer origin.Close()

	var mu sync.Mutex
	var callerSaw []string
	client := newClient(t, keeperhub.ClientOptions{
		Host:    origin.URL,
		Token:   "kh_secret",
		Headers: map[string]string{"CF-Access-Client-Secret": "secret"},
		HTTPClient: &http.Client{CheckRedirect: func(req *http.Request, _ []*http.Request) error {
			mu.Lock()
			defer mu.Unlock()
			callerSaw = append(callerSaw, req.Header.Get("CF-Access-Client-Secret")+req.Header.Get("Authorization"))
			return nil
		}},
	})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)
	require.NoError(t, err)

	got := rec.last(t).header
	assert.Empty(t, got.Get("CF-Access-Client-Secret"), "a caller CheckRedirect does not turn stripping off")
	assert.Empty(t, got.Get("Authorization"))
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{""}, callerSaw, "the caller's check runs once, after the policy stripped credentials")
}

func TestNewClient_CallerCheckRedirectCanStopRedirect(t *testing.T) {
	target, rec := redirectTarget(t)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/next", http.StatusFound)
	}))
	defer origin.Close()

	client := newClient(t, keeperhub.ClientOptions{
		Host:       origin.URL,
		HTTPClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	})
	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusFound, apiErr.StatusCode)
	assert.Equal(t, 0, rec.count())
}

func TestNewClient_ResponseHeaderTimeoutOption(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL, ResponseHeaderTimeout: 50 * time.Millisecond, RetryMax: ptr(0)})
	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	require.ErrorContains(t, err, "timeout awaiting response headers")
}

func TestNewClient_DisabledResponseHeaderTimeoutWaitsForSlowHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL, ResponseHeaderTimeout: -1, RetryMax: ptr(0)})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := client.DoJSON(ctx, http.MethodGet, "/api/x", nil, nil)

	require.NoError(t, err)
}

func TestDo_LeavesCallersRequestUntouched(t *testing.T) {
	srv, rec := redirectTarget(t)
	client := newClient(t, keeperhub.ClientOptions{
		Host:        srv.URL,
		Token:       "kh_secret",
		APIVersion:  "1",
		OrgOverride: "org_1",
		Headers:     map[string]string{"CF-Access-Client-Secret": "secret"},
	})
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/x", nil)
	require.NoError(t, err)
	req.Header.Set("X-Custom", "mine")
	before := req.Header.Clone()

	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, before, req.Header, "the token and client headers stay off the caller's request")
	sent := rec.last(t).header
	assert.Equal(t, "Bearer kh_secret", sent.Get("Authorization"))
	assert.Equal(t, "mine", sent.Get("X-Custom"))
}
