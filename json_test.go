package keeperhub_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	keeperhub "github.com/keeperhub/keeperhub-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoJSON_SendsBodyAndDecodesResponse(t *testing.T) {
	rec := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		w.Header().Set("ETag", `"v2"`)
		w.Header().Set("Deprecation", "true")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"abc","name":"renamed"}`))
	}))
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL + "/"})
	var out struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	resp, err := client.DoJSON(context.Background(), http.MethodPatch, "/api/things/abc?x=1",
		map[string]string{"name": "renamed"}, &out, keeperhub.WithHeader("If-Match", `"v1"`))
	require.NoError(t, err)

	got := rec.last(t)
	assert.Equal(t, "PATCH /api/things/abc?x=1", got.line())
	assert.Equal(t, "application/json", got.header.Get("Content-Type"))
	assert.Equal(t, "application/json", got.header.Get("Accept"))
	assert.Equal(t, `"v1"`, got.header.Get("If-Match"))
	assert.Equal(t, map[string]any{"name": "renamed"}, got.json(t))
	assert.Equal(t, "abc", out.ID)
	assert.Equal(t, "renamed", out.Name)
	assert.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, `"v2"`, resp.Header.Get("ETag"))
	assert.Equal(t, "true", resp.Header.Get("Deprecation"))
}

func TestDoJSON_NoBodyAndNoOutput(t *testing.T) {
	rec := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	resp, err := client.DoJSON(context.Background(), http.MethodDelete, "/api/things/abc", nil, nil)
	require.NoError(t, err)

	got := rec.last(t)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Empty(t, got.header.Get("Content-Type"))
	assert.Empty(t, got.body)
}

func TestDoJSON_ErrorStatusReturnsAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Warning", `299 - "deprecated"`)
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"stale","detail":"reload and try again","request_id":"req_1"}`))
	}))
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	var out map[string]any
	resp, err := client.DoJSON(context.Background(), http.MethodPut, "/api/x", map[string]int{"version": 1}, &out)

	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusConflict, apiErr.StatusCode)
	assert.Equal(t, "stale: reload and try again", apiErr.Message)
	assert.Equal(t, "req_1", apiErr.RequestID)
	require.NotNil(t, resp)
	assert.Equal(t, `299 - "deprecated"`, resp.Header.Get("Warning"))
	assert.Nil(t, out)
}

func TestDoJSON_InvalidResponseBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not json`))
	}))
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	var out map[string]any
	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, &out)

	require.ErrorContains(t, err, "decoding response")
	var decodeErr *keeperhub.DecodeError
	require.ErrorAs(t, err, &decodeErr, "a 2xx body that is not JSON is a *DecodeError")
	assert.Equal(t, http.StatusOK, decodeErr.StatusCode)
	var apiErr *keeperhub.APIError
	assert.NotErrorAs(t, err, &apiErr)
}

func TestDoJSON_TransportErrorIsNeitherAPIErrorNorDecodeError(t *testing.T) {
	client := newClient(t, keeperhub.ClientOptions{Host: "http://127.0.0.1:1", RetryMax: ptr(0)})
	var out map[string]any

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, &out)

	require.ErrorContains(t, err, "giving up after 1 attempt(s)")
	assert.ErrorContains(t, err, "connection refused", "network detail is kept")
	var apiErr *keeperhub.APIError
	var decodeErr *keeperhub.DecodeError
	assert.NotErrorAs(t, err, &apiErr)
	assert.NotErrorAs(t, err, &decodeErr)
}

func TestDoJSON_UnencodableBody(t *testing.T) {
	client := newClient(t, keeperhub.ClientOptions{Host: "http://127.0.0.1:1"})

	_, err := client.DoJSON(context.Background(), http.MethodPost, "/api/x", map[string]any{"bad": make(chan int)}, nil)

	require.ErrorContains(t, err, "encoding request body")
}

func TestDoJSON_PathMustStartWithSlash(t *testing.T) {
	client := newClient(t, keeperhub.ClientOptions{Host: "http://127.0.0.1:1"})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "evil.test/api/x", nil, nil)

	require.ErrorContains(t, err, "must start with /")
}

func TestDoJSON_HonoursContextDeadline(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := client.DoJSON(ctx, http.MethodGet, "/api/x", nil, nil)

	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 5*time.Second)
}

func TestDoJSON_NoContentWithOutputLeavesOutUntouched(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	var out map[string]any
	resp, err := client.DoJSON(context.Background(), http.MethodDelete, "/api/x", nil, &out)

	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Nil(t, out)
}

func TestDoJSON_EmptyBodyWithOutputIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	var out struct {
		ID string `json:"id"`
	}
	resp, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, &out)

	var decodeErr *keeperhub.DecodeError
	require.ErrorAs(t, err, &decodeErr, "an empty 200 must not pass as a zero value")
	assert.ErrorContains(t, err, "response body is empty")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestDoJSON_EmptyBodyWithoutOutputIsFine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	_, err := client.DoJSON(context.Background(), http.MethodDelete, "/api/x", nil, nil)

	require.NoError(t, err)
}

// endlessBody streams JSON-looking bytes until the client goes away.
func endlessBody(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"pad":"`))
	chunk := bytes.Repeat([]byte("a"), 64<<10)
	for r.Context().Err() == nil {
		if _, err := w.Write(chunk); err != nil {
			return
		}
	}
}

func TestDoJSON_OversizedBodyIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(endlessBody))
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	var out map[string]any
	done := make(chan error, 1)
	go func() {
		_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, &out)
		done <- err
	}()

	select {
	case err := <-done:
		require.ErrorContains(t, err, "response body exceeds 10 MiB")
		var decodeErr *keeperhub.DecodeError
		assert.ErrorAs(t, err, &decodeErr)
	case <-time.After(10 * time.Second):
		t.Fatal("DoJSON kept reading an endless body")
	}
}

func TestDoJSON_UnreadBodyIsNotDrainedForever(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(endlessBody))
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	done := make(chan error, 1)
	go func() {
		_, err := client.DoJSON(context.Background(), http.MethodPost, "/api/x", nil, nil)
		done <- err
	}()

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("DoJSON kept draining an endless body")
	}
}

func TestDoJSON_RequestOptionWinsOverClientHeaders(t *testing.T) {
	rec := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{
		Host:    srv.URL,
		Headers: map[string]string{"If-Match": `"client-wide"`, "CF-Access-Client-Id": "id"},
	})
	_, err := client.DoJSON(context.Background(), http.MethodPut, "/api/x", nil, nil, keeperhub.WithHeader("If-Match", `"per-call"`))

	require.NoError(t, err)
	got := rec.last(t).header
	assert.Equal(t, []string{`"per-call"`}, got.Values("If-Match"))
	assert.Equal(t, "id", got.Get("CF-Access-Client-Id"))
}

func TestDoJSON_RefusesReservedRequestHeaders(t *testing.T) {
	srv, rec := redirectTarget(t)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL, Token: "kh_secret"})

	for _, name := range []string{"Authorization", "user-agent", "KeeperHub-Version"} {
		_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil, keeperhub.WithHeader(name, "per-call"))

		require.ErrorContains(t, err, "is set by the client", name)
	}
	assert.Equal(t, 0, rec.count(), "a refused request is never sent")
}

func TestWithIdempotencyKey_SetsHeader(t *testing.T) {
	srv, rec := redirectTarget(t)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

	_, err := client.DoJSON(context.Background(), http.MethodPost, "/api/x", map[string]int{"n": 1}, nil, keeperhub.WithIdempotencyKey("create-1"))

	require.NoError(t, err)
	assert.Equal(t, "create-1", rec.last(t).header.Get("Idempotency-Key"))
}

func TestDoJSON_EndlessErrorBodyIsBounded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		chunk := bytes.Repeat([]byte("e"), 64<<10)
		for r.Context().Err() == nil {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	done := make(chan error, 1)
	go func() {
		_, err := client.DoJSON(context.Background(), http.MethodGet, "/api/x", nil, nil)
		done <- err
	}()

	select {
	case err := <-done:
		var apiErr *keeperhub.APIError
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
		assert.Len(t, apiErr.Body, 64<<10, "the raw error body is kept but capped")
		assert.Len(t, apiErr.Message, 512)
	case <-time.After(10 * time.Second):
		t.Fatal("NewAPIError kept reading an endless body")
	}
}

func TestDoJSON_BuildErrorIsRedacted(t *testing.T) {
	client := newClient(t, keeperhub.ClientOptions{Host: "http://127.0.0.1:1"})

	_, err := client.DoJSON(context.Background(), http.MethodGet, "/p%zz?token=hunter2", nil, nil)

	require.ErrorContains(t, err, "building request")
	assert.NotContains(t, err.Error(), "hunter2")
}
