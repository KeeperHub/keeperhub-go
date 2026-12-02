package keeperhub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/hashicorp/go-retryablehttp"
)

// maxResponseBody bounds how much of a response body is read.
const maxResponseBody = 10 << 20

// maxDrain bounds how much of an unread body is drained before closing.
const maxDrain = 4 << 10

// requestConfig collects the RequestOptions of one DoJSON call.
type requestConfig struct {
	header     http.Header
	meta       *ResponseMeta
	replaySafe bool
}

// ResponseMeta is what a response says about itself beyond its body.
type ResponseMeta struct {
	StatusCode int
	ETag       string
	// Deprecation and Sunset are set when the endpoint is being retired.
	Deprecation string
	Sunset      string
	// Links holds every Link header value, such as a successor endpoint.
	Links []string
	// Warnings holds every Warning header value.
	Warnings []string
	// RequestID is the x-request-id header, or the error body's request_id.
	RequestID string
}

// RequestOption adjusts a single DoJSON request.
type RequestOption func(*requestConfig)

// WithHeader sets a request header, such as If-Match, on one request. It
// wins over ClientOptions.Headers, and an empty value blanks a client-wide
// header. Authorization, User-Agent and KeeperHub-Version are refused.
func WithHeader(key, value string) RequestOption {
	return func(c *requestConfig) {
		c.header.Set(key, value)
	}
}

// WithIdempotencyKey sends key as the Idempotency-Key header, which also lets
// a POST, PUT or PATCH be retried after a server or transport error.
func WithIdempotencyKey(key string) RequestOption {
	return WithHeader(headerIdempotencyKey, key)
}

// WithIfMatch sends etag as the If-Match header, so a PUT or PATCH fails with
// a 412 instead of overwriting a newer version. On PutWorkflowByKey, "*"
// means the workflow must already exist.
func WithIfMatch(etag string) RequestOption {
	return WithHeader(headerIfMatch, etag)
}

// WithIfNoneMatch sends etag as the If-None-Match header. On
// PutWorkflowByKey, "*" means the workflow must not exist yet: a live
// workflow that holds the key fails the request with a 412.
func WithIfNoneMatch(etag string) RequestOption {
	return WithHeader(headerIfNoneMatch, etag)
}

// replaySafe marks a request whose repeat cannot change the outcome, so it is
// retried after a server or transport error like a GET.
func replaySafe() RequestOption {
	return func(c *requestConfig) {
		c.replaySafe = true
	}
}

// WithResponseMeta fills meta from the final response, on success and on an
// *APIError alike. meta is left untouched when no response arrived.
func WithResponseMeta(meta *ResponseMeta) RequestOption {
	return func(c *requestConfig) {
		c.meta = meta
	}
}

// DoJSON sends in as a JSON body (when non-nil) to path on the client's base
// URL and decodes a 2xx JSON response into out (when non-nil). path must
// start with "/". The response is returned whenever one arrived, so callers
// can read headers such as ETag; its body is already closed.
//
// Errors fall into three classes:
//   - *APIError for a non-2xx response.
//   - *DecodeError for a 2xx response whose body cannot be decoded into out,
//     including an empty body unless the status is 204.
//   - Any other error is a request that could not be built or sent, or a
//     body that could not be read; it wraps the cause, such as a context error.
//
// Pass a context with a deadline: the client has no overall timeout, since
// some endpoints long-poll, and nothing else bounds reading a response body.
func (c *Client) DoJSON(ctx context.Context, method, path string, in, out any, opts ...RequestOption) (*http.Response, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("keeperhub: path %q must start with /", path)
	}

	cfg := requestConfig{header: http.Header{}}
	for _, opt := range opts {
		opt(&cfg)
	}
	for name := range cfg.header {
		if isReserved(name) {
			return nil, fmt.Errorf("keeperhub: header %s is set by the client and cannot be passed per request", name)
		}
	}

	var body io.Reader
	if in != nil {
		encoded, err := json.Marshal(in)
		if err != nil {
			return nil, fmt.Errorf("encoding request body: %w", err)
		}
		body = bytes.NewReader(encoded)
	}

	req, err := retryablehttp.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		redactURLError(err)
		return nil, fmt.Errorf("building request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.do(req, cfg.header, cfg.replaySafe)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		apiErr := NewAPIError(resp)
		fillMeta(cfg.meta, resp, apiErr.RequestID)
		return resp, apiErr
	}
	fillMeta(cfg.meta, resp, "")
	defer func() { _ = resp.Body.Close() }()

	if out == nil || resp.StatusCode == http.StatusNoContent {
		// A little is drained so the connection can be reused; the rest is dropped.
		_, _ = io.CopyN(io.Discard, resp.Body, maxDrain)
		return resp, nil
	}

	raw, err := readBody(resp)
	if err != nil {
		return resp, err
	}
	if len(raw) == 0 {
		return resp, &DecodeError{StatusCode: resp.StatusCode, Err: errors.New("response body is empty")}
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return resp, &DecodeError{StatusCode: resp.StatusCode, Err: err}
	}
	return resp, nil
}

// readBody reads at most maxResponseBody bytes and fails when the body is larger.
func readBody(resp *http.Response) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody+1))
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}
	if len(raw) > maxResponseBody {
		return nil, &DecodeError{
			StatusCode: resp.StatusCode,
			Err:        fmt.Errorf("response body exceeds %d MiB", maxResponseBody>>20),
		}
	}
	return raw, nil
}

// fillMeta copies the response metadata into meta when the caller asked for it.
func fillMeta(meta *ResponseMeta, resp *http.Response, bodyRequestID string) {
	if meta == nil {
		return
	}
	requestID := resp.Header.Get("X-Request-Id")
	if requestID == "" {
		requestID = bodyRequestID
	}
	*meta = ResponseMeta{
		StatusCode:  resp.StatusCode,
		ETag:        resp.Header.Get("ETag"),
		Deprecation: resp.Header.Get("Deprecation"),
		Sunset:      resp.Header.Get("Sunset"),
		Links:       resp.Header.Values("Link"),
		Warnings:    resp.Header.Values("Warning"),
		RequestID:   requestID,
	}
}
