package keeperhub

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/go-retryablehttp"
)

const (
	headerAuthorization  = "Authorization"
	headerUserAgent      = "User-Agent"
	headerAPIVersion     = "KeeperHub-Version"
	headerOrganization   = "X-Organization-Id"
	headerIdempotencyKey = "Idempotency-Key"
	headerIfMatch        = "If-Match"
	headerIfNoneMatch    = "If-None-Match"
)

// reservedHeaders are set by the client from ClientOptions and cannot be overridden.
var reservedHeaders = []string{headerAuthorization, headerUserAgent, headerAPIVersion}

const (
	defaultUserAgent             = "keeperhub-go"
	defaultRetryMax              = 3
	maxRetryMax                  = 10
	retryWaitMin                 = 1 * time.Second
	retryWaitMax                 = 30 * time.Second
	dialTimeout                  = 30 * time.Second
	tlsHandshakeTimeout          = 10 * time.Second
	defaultResponseHeaderTimeout = 60 * time.Second
)

// ClientOptions configures a new Client.
type ClientOptions struct {
	// Host is a bare host or an http(s) base URL; empty means DefaultHost.
	Host string

	// Token is sent as a Bearer token in the Authorization header when non-empty.
	Token string

	// UserAgent is sent as the User-Agent header; empty sends "keeperhub-go".
	UserAgent string

	// APIVersion, when non-empty, is sent as the KeeperHub-Version header.
	APIVersion string

	// Headers are sent on every request that does not set the same header itself.
	// Authorization, User-Agent and KeeperHub-Version are refused here, and so
	// are two names that differ only in case.
	Headers map[string]string

	// OrgOverride is sent as X-Organization-Id on every request that does not set one.
	OrgOverride string

	// RedirectSafeHeaders names extra non-secret headers kept on a redirect to another origin.
	RedirectSafeHeaders []string

	// HTTPClient, when set, sends requests instead of the default client. A
	// copy is used. The SDK redirect policy always runs first; a CheckRedirect
	// on HTTPClient runs after it, only for redirects the policy allows.
	HTTPClient *http.Client

	// ResponseHeaderTimeout bounds the wait for response headers on the
	// default transport: zero means 60s and a negative value means no limit,
	// for long-polling endpoints. It is ignored when HTTPClient is set.
	ResponseHeaderTimeout time.Duration

	// RetryMax is the retry budget: nil means 3, 0 disables retries, and the
	// most allowed is 10.
	RetryMax *int

	// OnResponse, when set, is called with every final response before it is
	// returned to the caller. It must not read or close the body.
	OnResponse func(*http.Response)

	// OnRetryWait, when set, is called before each wait a Retry-After header asks for.
	OnRetryWait func(ctx context.Context, wait time.Duration)
}

// Client is a retrying HTTP client that injects auth and configured headers
// on every outgoing request.
type Client struct {
	inner       *retryablehttp.Client
	base        *url.URL
	baseURL     string
	owned       map[string]string
	headers     map[string]string
	onResponse  func(*http.Response)
	onRetryWait func(context.Context, time.Duration)
}

// NewClient validates opts and returns a Client. It retries 3 times by default
// with exponential backoff between 1s and 30s. A 429 is retried for any method
// when it carries a Retry-After; a 5xx or transport error is retried only for
// GET, HEAD, OPTIONS and DELETE, a request with an Idempotency-Key header, and
// PutWorkflowByKey, CanonicalizeWorkflow, UpdateIntegration and
// UpdateAddressBookEntry, whose repeat cannot change the outcome.
// Retry-After waits are capped at 30s. When retries run out on a response,
// that response is returned rather than an error.
func NewClient(opts ClientOptions) (*Client, error) {
	host := opts.Host
	if host == "" {
		host = DefaultHost
	}
	base, err := ParseBaseURL(host)
	if err != nil {
		return nil, err
	}

	if err := checkHeaderNames(opts.Headers); err != nil {
		return nil, err
	}

	retryMax := defaultRetryMax
	if opts.RetryMax != nil {
		retryMax = *opts.RetryMax
		if retryMax < 0 || retryMax > maxRetryMax {
			return nil, fmt.Errorf("keeperhub: RetryMax must be between 0 and %d", maxRetryMax)
		}
	}

	httpClient := &http.Client{Transport: defaultTransport(opts.ResponseHeaderTimeout)}
	if opts.HTTPClient != nil {
		injected := *opts.HTTPClient
		httpClient = &injected
	}
	httpClient.CheckRedirect = composeRedirect(RedirectPolicy(opts.RedirectSafeHeaders...), httpClient.CheckRedirect)

	owned := map[string]string{headerUserAgent: defaultUserAgent}
	if opts.UserAgent != "" {
		owned[headerUserAgent] = opts.UserAgent
	}
	if opts.Token != "" {
		owned[headerAuthorization] = "Bearer " + opts.Token
	}
	if opts.APIVersion != "" {
		owned[headerAPIVersion] = opts.APIVersion
	}

	var org map[string]string
	if opts.OrgOverride != "" {
		org = map[string]string{headerOrganization: opts.OrgOverride}
	}

	c := &Client{
		base:        base,
		baseURL:     base.String(),
		owned:       owned,
		headers:     MergeHeaders(opts.Headers, org),
		onResponse:  opts.OnResponse,
		onRetryWait: opts.OnRetryWait,
	}
	c.inner = &retryablehttp.Client{
		HTTPClient:   httpClient,
		RetryWaitMin: retryWaitMin,
		RetryWaitMax: retryWaitMax,
		RetryMax:     retryMax,
		CheckRetry:   checkRetry,
		Backoff:      c.backoff,
		ErrorHandler: errorHandler,
	}
	return c, nil
}

// HeaderError is returned by NewClient for a Headers entry it refuses.
type HeaderError struct {
	// Name is the refused header; for a duplicate it lists the clashing
	// spellings, sorted and joined with " and ".
	Name string
	// Reason is "reserved" for a header the client sets itself, or
	// "duplicate" for names that differ only in case.
	Reason string
}

// Error implements the error interface.
func (e *HeaderError) Error() string {
	if e.Reason == headerReserved {
		return fmt.Sprintf("keeperhub: header %s is set by the client and cannot be passed in Headers", e.Name)
	}
	return fmt.Sprintf("keeperhub: Headers names the same header more than once: %s", e.Name)
}

const (
	headerReserved  = "reserved"
	headerDuplicate = "duplicate"
)

// checkHeaderNames refuses reserved names and names that differ only in
// case, reporting the first problem in sorted order.
func checkHeaderNames(headers map[string]string) error {
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)

	byFold := make(map[string][]string, len(names))
	for _, name := range names {
		if isReserved(name) {
			return &HeaderError{Name: name, Reason: headerReserved}
		}
		key := strings.ToLower(name)
		byFold[key] = append(byFold[key], name)
	}
	var clashes []string
	for _, group := range byFold {
		if len(group) > 1 {
			clashes = append(clashes, strings.Join(group, " and "))
		}
	}
	if len(clashes) > 0 {
		sort.Strings(clashes)
		return &HeaderError{Name: clashes[0], Reason: headerDuplicate}
	}
	return nil
}

// composeRedirect runs policy first and then, when set, the caller's own check.
func composeRedirect(policy, caller func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	if caller == nil {
		return policy
	}
	return func(req *http.Request, via []*http.Request) error {
		if err := policy(req, via); err != nil {
			return err
		}
		err := caller(req, via)
		if err == nil || errors.Is(err, http.ErrUseLastResponse) {
			// net/http compares ErrUseLastResponse by identity, so it passes through.
			return err
		}
		return &callerRedirectError{err: err}
	}
}

// callerRedirectError marks an error from the caller's own CheckRedirect, so
// it reaches the caller unchanged.
type callerRedirectError struct{ err error }

func (e *callerRedirectError) Error() string { return e.err.Error() }
func (e *callerRedirectError) Unwrap() error { return e.err }

// defaultTransport bounds dialing, the TLS handshake and the wait for response headers.
func defaultTransport(responseHeaderTimeout time.Duration) *http.Transport {
	switch {
	case responseHeaderTimeout == 0:
		responseHeaderTimeout = defaultResponseHeaderTimeout
	case responseHeaderTimeout < 0:
		responseHeaderTimeout = 0
	}
	dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   tlsHandshakeTimeout,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: responseHeaderTimeout,
	}
}

func isReserved(name string) bool {
	for _, reserved := range reservedHeaders {
		if strings.EqualFold(name, reserved) {
			return true
		}
	}
	return false
}

// hasHeader reports whether h holds name, whatever the key's case or value.
func hasHeader(h http.Header, name string) bool {
	for key := range h {
		if strings.EqualFold(key, name) {
			return true
		}
	}
	return false
}

// Do sends req with the client's headers and retry policy and passes the
// final response to OnResponse. req must be on the client's origin (scheme,
// host and port of the base URL); any other URL is refused before anything
// is sent, so credentials never reach another host. Headers already on req
// win over ClientOptions.Headers; Authorization, User-Agent and
// KeeperHub-Version always come from ClientOptions when configured. req itself
// is not modified, but its body is read and buffered so a retry can send it
// again. The caller closes the response body.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, errors.New("keeperhub: request has no URL")
	}
	if !exactOrigin(c.base, req.URL) {
		return nil, fmt.Errorf("keeperhub: request URL is not on the client's origin %s", c.baseURL)
	}
	// A clone keeps the caller's request free of the token and other headers.
	rreq, err := retryablehttp.FromRequest(req.Clone(req.Context()))
	if err != nil {
		return nil, fmt.Errorf("building request: %w", err)
	}
	return c.do(rreq, nil, false)
}

// do sends req with per-request headers applied first, so they win over
// Headers. replaySafe lets a non-idempotent method be retried like a GET.
func (c *Client) do(req *retryablehttp.Request, header http.Header, replaySafe bool) (*http.Response, error) {
	for name, values := range header {
		req.Header[name] = values
	}
	for name, value := range c.headers {
		if !hasHeader(req.Header, name) {
			req.Header.Set(name, value)
		}
	}
	for name, value := range c.owned {
		req.Header.Set(name, value)
	}

	req = req.WithContext(context.WithValue(req.Context(), replayableKey{}, replaySafe || replayable(req.Request)))

	resp, err := c.inner.Do(req)
	if err != nil {
		return nil, err
	}

	if c.onResponse != nil {
		c.onResponse(resp)
	}
	return resp, nil
}
