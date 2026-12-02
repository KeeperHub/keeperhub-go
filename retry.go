package keeperhub

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/go-retryablehttp"
)

// maxRetryAfter caps how long a single Retry-After is honoured.
const maxRetryAfter = 30 * time.Second

// replayableKey marks in a request context whether a retry may send it again.
type replayableKey struct{}

// replayable reports whether req is safe to send twice: an idempotent method
// or a request that carries an Idempotency-Key.
func replayable(req *http.Request) bool {
	switch req.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodDelete:
		return true
	}
	return req.Header.Get(headerIdempotencyKey) != ""
}

// replayableRedirect reports whether a redirected req may be sent again: it
// is replayable, or the client marked the request it came from as replay-safe.
func replayableRedirect(req *http.Request) bool {
	marked, _ := req.Context().Value(replayableKey{}).(bool)
	return marked || replayable(req)
}

// checkRetry retries a 429 that names a Retry-After for any method, since the
// server did not process it. Other failures follow the retryablehttp default
// policy, but only for requests that are safe to replay.
func checkRetry(ctx context.Context, resp *http.Response, err error) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	var callerErr *callerRedirectError
	if errRefusedRedirect(err) || errors.As(err, &callerErr) {
		return false, nil
	}
	if err == nil && resp.StatusCode == http.StatusTooManyRequests {
		_, ok := retryAfter(resp.Header, time.Now())
		return ok, nil
	}

	retry, policyErr := retryablehttp.DefaultRetryPolicy(ctx, resp, err)
	if !retry {
		return false, policyErr
	}
	ok, _ := ctx.Value(replayableKey{}).(bool)
	return ok, nil
}

// backoff waits for the capped Retry-After of a 429 or 503, telling
// OnRetryWait first, and uses exponential backoff otherwise.
func (c *Client) backoff(minWait, maxWait time.Duration, attempt int, resp *http.Response) time.Duration {
	if resp != nil && (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) {
		if wait, ok := retryAfter(resp.Header, time.Now()); ok {
			if c.onRetryWait != nil {
				c.onRetryWait(responseContext(resp), wait)
			}
			return wait
		}
	}
	return retryablehttp.DefaultBackoff(minWait, maxWait, attempt, nil)
}

func responseContext(resp *http.Response) context.Context {
	if resp.Request != nil {
		return resp.Request.Context()
	}
	return context.Background()
}

// retryAfter parses a Retry-After header given in seconds or as an HTTP date,
// capped at maxRetryAfter. It reports false when the header is absent or invalid.
func retryAfter(h http.Header, now time.Time) (time.Duration, bool) {
	value := h.Get("Retry-After")
	if value == "" {
		return 0, false
	}

	var wait time.Duration
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		if seconds < 0 {
			return 0, false
		}
		if seconds > int64(maxRetryAfter/time.Second) {
			return maxRetryAfter, true
		}
		wait = time.Duration(seconds) * time.Second
	} else if errors.Is(err, strconv.ErrRange) && value[0] != '-' {
		// Too many seconds for an int64 is still a wait, held to the cap.
		return maxRetryAfter, true
	} else if at, err := http.ParseTime(value); err == nil {
		wait = max(at.Sub(now), 0)
	} else {
		return 0, false
	}

	return min(wait, maxRetryAfter), true
}

// errorHandler hands the last response to the caller when retries run out on
// one, so it surfaces as a normal *APIError. A transport or policy error is
// returned with the attempt count, and any response that came with it is closed.
func errorHandler(resp *http.Response, err error, attempts int) (*http.Response, error) {
	if err == nil {
		return resp, nil
	}
	if resp != nil {
		_ = resp.Body.Close()
	}
	redactURLError(err)
	return nil, fmt.Errorf("giving up after %d attempt(s): %w", attempts, err)
}

// redactURLError makes the first *url.Error in err safe to show; see redactURLErr.
func redactURLError(err error) {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		redactURLErr(urlErr)
	}
}

// redactURLErr cuts u's URL to scheme, host and path. A *url.Error directly
// inside it is redacted the same way, at any depth; any other inner error of
// a kind that may repeat raw input, such as a server's Location header, is
// replaced by a fixed message.
func redactURLErr(u *url.Error) {
	u.URL = redactURL(u.URL)
	// Only a direct child can be rewritten; a wrapper's text is already fixed.
	if inner, ok := u.Err.(*url.Error); ok { //nolint:errorlint // errors.As would reach through wrappers whose text still holds the URL
		redactURLErr(inner)
		return
	}
	if !safeInnerError(u.Err) {
		u.Err = describeInnerError(u.Err)
	}
}

// redactURL keeps only the scheme, host and path of raw.
func redactURL(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}).String()
	}
	cut, _, _ := strings.Cut(raw, "?")
	cut, _, _ = strings.Cut(cut, "#")
	prefix, rest := "", cut
	if scheme, after, ok := strings.Cut(cut, "://"); ok {
		prefix, rest = scheme+"://", after
	}
	if at := strings.LastIndex(beforePath(rest), "@"); at >= 0 {
		rest = rest[at+1:]
	}
	return prefix + rest
}

// safeInnerError reports whether err is a kind whose text never repeats raw
// input: network and TLS failures, context and EOF errors, an unsupported
// scheme, and the SDK's own redirect errors and those of a caller's
// CheckRedirect. Nothing holding a *url.Error is safe.
func safeInnerError(err error) bool {
	// A *url.Error, which is also a net.Error, carries a URL; one buried
	// inside another error is already part of that error's text.
	var nested *url.Error
	if errors.As(err, &nested) {
		return false
	}
	// Go names only the scheme here, never the URL.
	if strings.HasPrefix(err.Error(), "unsupported protocol scheme ") {
		return true
	}
	var (
		netErr      net.Error
		certErr     *tls.CertificateVerificationError
		unknownAuth x509.UnknownAuthorityError
		hostErr     x509.HostnameError
		invalidCert x509.CertificateInvalidError
		callerErr   *callerRedirectError
	)
	return errors.As(err, &netErr) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errRefusedRedirect(err) || errors.Is(err, errTooManyRedirects) ||
		errors.As(err, &certErr) || errors.As(err, &unknownAuth) ||
		errors.As(err, &hostErr) || errors.As(err, &invalidCert) ||
		errors.As(err, &callerErr)
}

// describeInnerError names the class of err with a fixed message.
func describeInnerError(err error) error {
	var escapeErr url.EscapeError
	var invalidHostErr url.InvalidHostError
	msg := err.Error()
	switch {
	case strings.Contains(msg, "Location header"):
		return errors.New("invalid redirect Location header")
	case strings.Contains(msg, "malformed MIME header"):
		return errors.New("malformed response header")
	case errors.As(err, &escapeErr), errors.As(err, &invalidHostErr):
		return errors.New("invalid URL")
	default:
		return fmt.Errorf("request failed (%T)", err)
	}
}
