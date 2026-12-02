package keeperhub_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	keeperhub "github.com/keeperhub/keeperhub-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// credentialHeaders are the configured headers that must never leave the origin.
var credentialHeaders = []string{"Authorization", "CF-Access-Client-Id", "CF-Access-Client-Secret", "Cookie", "X-Custom"}

// redirectTarget records the requests that reach it.
func redirectTarget(t *testing.T) (*httptest.Server, *capture) {
	t.Helper()
	rec := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

// foreign rewrites a test server URL onto another host name for the same listener.
func foreign(serverURL string) string {
	return strings.Replace(serverURL, "127.0.0.1", "localhost", 1)
}

// redirectingClient returns a client whose host answers every request with a
// 302 to location.
func redirectingClient(t *testing.T, location string) *keeperhub.Client {
	t.Helper()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, location, http.StatusFound)
	}))
	t.Cleanup(origin.Close)
	return newClient(t, keeperhub.ClientOptions{
		Host:                origin.URL,
		Token:               "kh_secret",
		UserAgent:           "test-agent/1",
		APIVersion:          "1",
		RedirectSafeHeaders: []string{"KH-CLI-Version"},
		Headers: map[string]string{
			"CF-Access-Client-Id":     "id",
			"CF-Access-Client-Secret": "secret",
			"Cookie":                  "CF_Authorization=jwt",
			"X-Custom":                "custom",
			"KH-CLI-Version":          "1.2.3",
		},
	})
}

func TestRedirect_SameOriginKeepsHeaders(t *testing.T) {
	rec := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/next" {
			http.Redirect(w, r, "/next", http.StatusFound)
			return
		}
		rec.record(r)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	client := newClient(t, keeperhub.ClientOptions{
		Host:    srv.URL,
		Token:   "kh_secret",
		Headers: map[string]string{"CF-Access-Client-Id": "id", "X-Custom": "custom"},
	})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)
	require.NoError(t, err)

	got := rec.last(t).header
	assert.Equal(t, "Bearer kh_secret", got.Get("Authorization"))
	assert.Equal(t, "id", got.Get("CF-Access-Client-Id"))
	assert.Equal(t, "custom", got.Get("X-Custom"))
}

func TestRedirect_PortChangeStripsHeaders(t *testing.T) {
	target, rec := redirectTarget(t)
	client := redirectingClient(t, target.URL+"/next")

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)
	require.NoError(t, err)

	got := rec.last(t).header
	assert.Empty(t, got.Get("Authorization"))
	assert.Empty(t, got.Get("CF-Access-Client-Id"))
	assert.Equal(t, "1.2.3", got.Get("KH-CLI-Version"))
}

func TestRedirect_CrossHostStripsCredentialsAndProxyHeaders(t *testing.T) {
	target, rec := redirectTarget(t)
	client := redirectingClient(t, foreign(target.URL)+"/next")

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)
	require.NoError(t, err, "a cross-host redirect is still followed")

	got := rec.last(t).header
	for _, name := range credentialHeaders {
		assert.Empty(t, got.Get(name), "%s must not reach another host", name)
	}
	assert.Equal(t, "application/json", got.Get("Accept"))
	assert.Equal(t, "test-agent/1", got.Get("User-Agent"))
	assert.Equal(t, "1", got.Get("KeeperHub-Version"))
	assert.Equal(t, "1.2.3", got.Get("KH-CLI-Version"))
}

func TestRedirect_TwoHopsKeepCredentialsOff(t *testing.T) {
	rec := &capture{}
	var target *httptest.Server
	target = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/first" {
			http.Redirect(w, r, foreign(target.URL)+"/second", http.StatusFound)
			return
		}
		rec.record(r)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer target.Close()
	client := redirectingClient(t, foreign(target.URL)+"/first")

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)
	require.NoError(t, err)

	last := rec.last(t)
	assert.Equal(t, "/second", last.uri)
	for _, name := range credentialHeaders {
		assert.Empty(t, last.header.Get(name), "%s must not come back on a second hop within the foreign host", name)
	}
	assert.Equal(t, "1.2.3", last.header.Get("KH-CLI-Version"))
}

func TestRedirect_StopsAfterTenHops(t *testing.T) {
	var hops atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hops.Add(1)
		http.Redirect(w, r, srv.URL+"/again", http.StatusFound)
	}))
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	require.ErrorContains(t, err, "stopped after 10 redirects")
	assert.Equal(t, int32(10), hops.Load())
}

func TestRedirect_HTTPSDowngradeIsRefused(t *testing.T) {
	target, rec := redirectTarget(t)
	var originHits atomic.Int32
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originHits.Add(1)
		http.Redirect(w, r, target.URL+"/next", http.StatusFound)
	}))
	defer origin.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: origin.URL, Token: "kh_secret", HTTPClient: origin.Client()})
	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	require.ErrorContains(t, err, "refusing redirect from https to http")
	assert.Equal(t, 0, rec.count(), "the http target is never contacted")
	assert.Equal(t, int32(1), originHits.Load(), "a refused redirect is not retried")
}

// policyHeaders runs RedirectPolicy for a redirect from one URL to another and
// returns the headers left on the redirected request.
func policyHeaders(t *testing.T, from, to string) http.Header {
	t.Helper()
	next, err := runPolicy(t, keeperhub.RedirectPolicy("KH-CLI-Version"), from, to)
	require.NoError(t, err)
	return next.Header
}

func runPolicy(t *testing.T, policy func(*http.Request, []*http.Request) error, from, to string) (*http.Request, error) {
	t.Helper()
	orig, err := http.NewRequest(http.MethodGet, from, nil)
	require.NoError(t, err)
	next, err := http.NewRequest(http.MethodGet, to, nil)
	require.NoError(t, err)
	next.Header = http.Header{
		"Authorization":       {"Bearer kh_secret"},
		"Cf-Access-Client-Id": {"id"},
		"x-secret":            {"set directly on the map"},
		"Accept":              {"application/json"},
		"Kh-Cli-Version":      {"1.2.3"},
	}
	return next, policy(next, []*http.Request{orig})
}

func TestRedirectPolicy_Origins(t *testing.T) {
	tests := []struct {
		name string
		from string
		to   string
		kept bool
	}{
		{"same origin", "https://app.example.com/a", "https://app.example.com/b", true},
		{"host case and trailing dot", "https://app.example.com/a", "https://APP.example.com./b", true},
		{"explicit default port", "https://app.example.com/a", "https://app.example.com:443/b", true},
		{"upgrade from 80 to 443", "http://app.example.com/a", "https://app.example.com/b", true},
		{"upgrade from a custom port", "http://app.example.com:8080/a", "https://app.example.com/b", false},
		{"port change", "https://app.example.com/a", "https://app.example.com:8443/b", false},
		{"subdomain", "https://example.com/a", "https://app.example.com/b", false},
		{"parent domain", "https://app.example.com/a", "https://example.com/b", false},
		{"other host", "https://app.example.com/a", "https://elsewhere.test/b", false},
		{"other host over http", "http://app.example.com/a", "http://elsewhere.test/b", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := policyHeaders(t, tc.from, tc.to)

			assert.Equal(t, "application/json", h.Get("Accept"))
			assert.Equal(t, "1.2.3", h.Get("KH-CLI-Version"))
			if tc.kept {
				assert.Len(t, h, 5)
				return
			}
			assert.Len(t, h, 2, "only allowlisted headers cross origins, whatever their key case")
			assert.NotContains(t, h, "x-secret")
			assert.Empty(t, h.Get("Authorization"))
			assert.Empty(t, h.Get("CF-Access-Client-Id"))
		})
	}
}

func TestRedirectPolicy_RefusesHTTPSDowngrade(t *testing.T) {
	for _, to := range []string{"http://app.example.com/b", "http://elsewhere.test/b"} {
		t.Run(to, func(t *testing.T) {
			_, err := runPolicy(t, keeperhub.RedirectPolicy(), "https://app.example.com/a", to)

			require.ErrorContains(t, err, "refusing redirect from https to http")
		})
	}
}

func TestRedirectPolicy_SafeHeadersAreCallerSupplied(t *testing.T) {
	next, err := runPolicy(t, keeperhub.RedirectPolicy(), "https://app.example.com/a", "https://elsewhere.test/b")
	require.NoError(t, err)

	assert.Empty(t, next.Header.Get("KH-CLI-Version"), "only names the caller passes join the allowlist")
	assert.Equal(t, "application/json", next.Header.Get("Accept"))
}

func TestRedirectPolicy_CredentialsAreNeverSafe(t *testing.T) {
	policy := keeperhub.RedirectPolicy("authorization", "Cookie", "Proxy-Authorization")
	next, err := http.NewRequest(http.MethodGet, "https://elsewhere.test/b", nil)
	require.NoError(t, err)
	orig, err := http.NewRequest(http.MethodGet, "https://app.example.com/a", nil)
	require.NoError(t, err)
	next.Header = http.Header{
		"Authorization":       {"Bearer kh_secret"},
		"Cookie":              {"session=1"},
		"Proxy-Authorization": {"Basic x"},
	}

	require.NoError(t, policy(next, []*http.Request{orig}))
	assert.Empty(t, next.Header)
}

// redirectOnce answers the first request to "/api/x" with status to location
// and records every request it sees.
func redirectOnce(t *testing.T, status int, location func(self string) string) (*httptest.Server, *capture) {
	t.Helper()
	rec := &capture{}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		if r.URL.Path == "/api/x" {
			w.Header().Set("Location", location(srv.URL))
			w.WriteHeader(status)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

func TestRedirect_307And308OnPOSTWithoutKeyAreNotFollowed(t *testing.T) {
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		for _, crossOrigin := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d cross-origin %v", status, crossOrigin), func(t *testing.T) {
				target, targetRec := redirectTarget(t)
				srv, rec := redirectOnce(t, status, func(self string) string {
					if crossOrigin {
						return foreign(target.URL) + "/next"
					}
					return self + "/next"
				})
				client := newClient(t, keeperhub.ClientOptions{Host: srv.URL, Token: "kh_secret"})

				_, err := client.DoJSON(context.Background(), http.MethodPost, "/api/x", map[string]int{"n": 1}, nil)

				var apiErr *keeperhub.APIError
				require.ErrorAs(t, err, &apiErr, "the caller gets the redirect response itself")
				assert.Equal(t, status, apiErr.StatusCode)
				assert.Equal(t, 1, rec.count()+targetRec.count(), "the POST is sent once")
			})
		}
	}
}

func TestRedirect_307OnPOSTWithKeySameOriginIsFollowed(t *testing.T) {
	srv, rec := redirectOnce(t, http.StatusTemporaryRedirect, func(self string) string { return self + "/next" })
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL, Token: "kh_secret"})

	_, err := client.DoJSON(context.Background(), http.MethodPost, "/api/x", map[string]int{"n": 1}, nil, keeperhub.WithIdempotencyKey("k1"))
	require.NoError(t, err)

	last := rec.last(t)
	assert.Equal(t, "POST /next", last.line())
	assert.Equal(t, map[string]any{"n": float64(1)}, last.json(t))
	assert.Equal(t, "k1", last.header.Get("Idempotency-Key"))
	assert.Equal(t, "Bearer kh_secret", last.header.Get("Authorization"))
}

func TestRedirect_307WithBodyToAnotherOriginIsRefused(t *testing.T) {
	target, targetRec := redirectTarget(t)
	srv, rec := redirectOnce(t, http.StatusTemporaryRedirect, func(string) string { return foreign(target.URL) + "/next" })
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

	_, err := client.DoJSON(context.Background(), http.MethodPost, "/api/x", map[string]int{"n": 1}, nil, keeperhub.WithIdempotencyKey("k1"))

	require.ErrorContains(t, err, "refusing to resend a request body to another origin")
	assert.Equal(t, 0, targetRec.count())
	assert.Equal(t, 1, rec.count(), "a refused redirect is not retried")
}

func TestRedirect_307OnGETCrossOriginIsFollowedWithoutCredentials(t *testing.T) {
	target, targetRec := redirectTarget(t)
	srv, _ := redirectOnce(t, http.StatusTemporaryRedirect, func(string) string { return foreign(target.URL) + "/next" })
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL, Token: "kh_secret", Headers: map[string]string{"CF-Access-Client-Secret": "secret"}})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)
	require.NoError(t, err)

	last := targetRec.last(t)
	assert.Equal(t, "GET /next", last.line())
	assert.Empty(t, last.header.Get("Authorization"))
	assert.Empty(t, last.header.Get("CF-Access-Client-Secret"))
}

func TestRedirect_MethodChangingRedirectIsNotFollowed(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther} {
			t.Run(fmt.Sprintf("%s %d", method, status), func(t *testing.T) {
				srv, rec := redirectOnce(t, status, func(self string) string { return self + "/next" })
				client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

				_, err := client.DoJSON(context.Background(), method, "/api/x", map[string]int{"n": 1}, nil)

				var apiErr *keeperhub.APIError
				require.ErrorAs(t, err, &apiErr, "the caller gets the redirect response itself")
				assert.Equal(t, status, apiErr.StatusCode)
				assert.Equal(t, 1, rec.count(), "the write never becomes a GET")
			})
		}
	}
}

func TestRedirect_302OnGETIsFollowed(t *testing.T) {
	srv, rec := redirectOnce(t, http.StatusFound, func(self string) string { return self + "/next" })
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)
	require.NoError(t, err)

	assert.Equal(t, "GET /next", rec.last(t).line())
	assert.Equal(t, 2, rec.count())
}

func TestRedirect_302OnPutWorkflowByKeyIsAnError(t *testing.T) {
	rec := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		if r.Method != http.MethodPut {
			_, _ = w.Write([]byte(`{"name":"Alerts","changed":false}`))
			return
		}
		http.Redirect(w, r, "/next", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

	got, err := client.PutWorkflowByKey(context.Background(), "acme", keeperhub.WorkflowInput{Name: "Alerts"})

	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusFound, apiErr.StatusCode)
	assert.Nil(t, got)
	assert.Equal(t, 1, rec.count())
}

func TestRedirectPolicy_PlainClientGets302ForPOST(t *testing.T) {
	srv, rec := redirectOnce(t, http.StatusFound, func(self string) string { return self + "/next" })
	plain := &http.Client{CheckRedirect: keeperhub.RedirectPolicy()}

	resp, err := plain.Post(srv.URL+"/api/x", "application/json", strings.NewReader(`{"n":1}`))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusFound, resp.StatusCode)
	assert.Equal(t, 1, rec.count())
}

func TestRedirectPolicy_PlainClientGets307ForPOST(t *testing.T) {
	srv, rec := redirectOnce(t, http.StatusTemporaryRedirect, func(self string) string { return self + "/next" })
	plain := &http.Client{CheckRedirect: keeperhub.RedirectPolicy()}

	resp, err := plain.Post(srv.URL+"/api/x", "application/json", strings.NewReader(`{"n":1}`))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusTemporaryRedirect, resp.StatusCode)
	assert.Equal(t, 1, rec.count())
}

// requireRedacted asserts err names the redirect path but none of its query or fragment.
func requireRedacted(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "hunter2")
	assert.NotContains(t, err.Error(), "frag")
	assert.Contains(t, err.Error(), "/next")
}

func TestRedirectErrorsRedactTheTarget(t *testing.T) {
	const leak = "/next?token=hunter2#frag"

	t.Run("https downgrade", func(t *testing.T) {
		target, _ := redirectTarget(t)
		origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+leak, http.StatusFound)
		}))
		defer origin.Close()
		client := newClient(t, keeperhub.ClientOptions{Host: origin.URL, HTTPClient: origin.Client()})

		_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

		require.ErrorContains(t, err, "refusing redirect from https to http")
		requireRedacted(t, err)
	})

	t.Run("body to another origin", func(t *testing.T) {
		target, _ := redirectTarget(t)
		srv, _ := redirectOnce(t, http.StatusTemporaryRedirect, func(string) string { return foreign(target.URL) + leak })
		client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

		_, err := client.DoJSON(context.Background(), http.MethodPost, "/api/x", map[string]int{"n": 1}, nil, keeperhub.WithIdempotencyKey("k1"))

		require.ErrorContains(t, err, "refusing to resend a request body")
		requireRedacted(t, err)
	})

	t.Run("too many redirects", func(t *testing.T) {
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, srv.URL+leak, http.StatusFound)
		}))
		defer srv.Close()
		client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

		_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

		require.ErrorContains(t, err, "stopped after 10 redirects")
		requireRedacted(t, err)
	})

	t.Run("transport error", func(t *testing.T) {
		client := newClient(t, keeperhub.ClientOptions{Host: "http://127.0.0.1:1", RetryMax: ptr(0)})

		_, err := client.DoJSON(context.Background(), http.MethodGet, leak, nil, nil)

		require.ErrorContains(t, err, "giving up after 1 attempt(s)")
		requireRedacted(t, err)
	})
}

// rawRedirectServer answers every request with a 302 whose Location header is
// written byte for byte, so it can hold what net/http would never send.
func rawRedirectServer(t *testing.T, location string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				if _, err := http.ReadRequest(bufio.NewReader(conn)); err != nil {
					return
				}
				_, _ = fmt.Fprintf(conn, "HTTP/1.1 302 Found\r\nLocation: %s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", location)
			}()
		}
	}()
	return "http://" + ln.Addr().String()
}

func TestRedirectErrorsRedactMalformedLocations(t *testing.T) {
	locations := map[string]string{
		"bad port with user info": "http://user:pw@host:bad/x?token=hunter2#frag",
		"bad scheme":              "ht!tp://h/x?token=hunter2",
		"bad escape":              "%zz?token=hunter2",
		"control character":       "http://h/x\x7f?token=hunter2#frag",
	}
	for name, location := range locations {
		t.Run(name, func(t *testing.T) {
			client := newClient(t, keeperhub.ClientOptions{Host: rawRedirectServer(t, location), RetryMax: ptr(0)})

			_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

			require.Error(t, err)
			for _, leak := range []string{"hunter2", "pw", "frag"} {
				assert.NotContains(t, err.Error(), leak)
			}
		})
	}
}

func TestNewClient_CallerCheckRedirectErrorIsKept(t *testing.T) {
	target, _ := redirectTarget(t)
	var hits atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, target.URL+"/next", http.StatusFound)
	}))
	defer origin.Close()
	callerErr := errors.New("caller says no")

	client := newClient(t, keeperhub.ClientOptions{
		Host:       origin.URL,
		HTTPClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return callerErr }},
	})
	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	require.ErrorIs(t, err, callerErr)
	assert.ErrorContains(t, err, "caller says no")
	assert.Equal(t, int32(1), hits.Load(), "a caller's refusal is not retried")
}

// failingTransport answers every round trip with err.
type failingTransport struct{ err error }

func (f failingTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

func TestNestedURLErrorsAreRedacted(t *testing.T) {
	inner := func() *url.Error {
		return &url.Error{Op: "Get", URL: "http://user:pw@h/x?token=hunter2#frag", Err: errors.New("boom")}
	}
	cases := map[string]error{
		"nested once":        inner(),
		"nested twice":       &url.Error{Op: "Get", URL: "http://user:pw@h/y?token=hunter2#frag", Err: inner()},
		"under a wrapper":    fmt.Errorf("proxy: %w", inner()),
		"wrapper in url err": &url.Error{Op: "Get", URL: "http://h/z", Err: fmt.Errorf("proxy: %w", inner())},
	}
	for name, transportErr := range cases {
		t.Run(name, func(t *testing.T) {
			client := newClient(t, keeperhub.ClientOptions{
				Host:       "http://127.0.0.1:1",
				HTTPClient: &http.Client{Transport: failingTransport{err: transportErr}},
				RetryMax:   ptr(0),
			})

			_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

			require.Error(t, err)
			for _, leak := range []string{"pw", "hunter2", "frag"} {
				assert.NotContains(t, err.Error(), leak)
			}
			if strings.HasPrefix(name, "nested") {
				assert.Contains(t, err.Error(), `Get "http://h/x": request failed`, "a directly nested *url.Error is redacted, not dropped")
			}
		})
	}
}

func TestUnsupportedSchemeMessageIsKept(t *testing.T) {
	srv, _ := redirectOnce(t, http.StatusFound, func(string) string { return "ftp://files.example.test/x?token=hunter2#frag" })
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)

	require.ErrorContains(t, err, `unsupported protocol scheme "ftp"`)
	assert.NotContains(t, err.Error(), "hunter2")
	assert.NotContains(t, err.Error(), "frag")
}
