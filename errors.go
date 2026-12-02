package keeperhub

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxErrorBody bounds how much of an error response body is kept.
const maxErrorBody = 64 << 10

// maxErrorText bounds each text field of an APIError, in bytes.
const maxErrorText = 512

// APIError is a non-2xx response. Its text fields come from the JSON error
// envelope, are at most 512 bytes and hold no control characters.
type APIError struct {
	StatusCode int
	// Code is the envelope's "error" value when it is a stable code such as
	// "invalid_input"; it is empty when that value is prose.
	Code string
	// Message is a readable summary built from the code, message and detail.
	Message string
	// Detail is the envelope's human-readable explanation.
	Detail    string
	Hint      string
	RequestID string
	// Body is the raw response body, at most 64 KiB.
	Body []byte
}

// Error implements the error interface.
func (e *APIError) Error() string {
	msg := fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Message)
	if e.Hint != "" {
		msg += fmt.Sprintf(" (hint: %s)", e.Hint)
	}
	if e.RequestID != "" {
		msg += fmt.Sprintf(" (request_id: %s)", e.RequestID)
	}
	return msg
}

// DecodeError is a 2xx response whose body could not be decoded.
type DecodeError struct {
	StatusCode int
	Err        error
}

// Error implements the error interface.
func (e *DecodeError) Error() string {
	return fmt.Sprintf("keeperhub: decoding response (HTTP %d): %v", e.StatusCode, e.Err)
}

// Unwrap returns the underlying decoding error.
func (e *DecodeError) Unwrap() error { return e.Err }

// IsNotFound reports whether err is an *APIError with status 404.
func IsNotFound(err error) bool {
	return hasStatus(err, http.StatusNotFound)
}

// IsConflict reports whether err is an *APIError with status 409 or 412,
// such as a stale version or ETag.
func IsConflict(err error) bool {
	return hasStatus(err, http.StatusConflict, http.StatusPreconditionFailed)
}

// IsUnauthorized reports whether err is an *APIError with status 401.
func IsUnauthorized(err error) bool {
	return hasStatus(err, http.StatusUnauthorized)
}

func hasStatus(err error, statuses ...int) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	for _, status := range statuses {
		if apiErr.StatusCode == status {
			return true
		}
	}
	return false
}

// stableCode matches an error code meant for programs, such as "invalid_input".
var stableCode = regexp.MustCompile(`^[a-z0-9_.-]+$`)

// NewAPIError reads at most 64 KiB of the response body, closes it and builds
// an APIError from the JSON "error", "message", "detail", "hint" and
// "request_id" fields. Code is the "error" value only when it is a stable code
// such as "invalid_input"; Message joins the "error", "message" and "detail"
// texts with ": ", falling back to the raw body or the status text. A field
// of an unexpected JSON type is ignored without losing the others.
func NewAPIError(resp *http.Response) *APIError {
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	if err != nil {
		return &APIError{StatusCode: resp.StatusCode, Message: http.StatusText(resp.StatusCode)}
	}
	// A little more is drained so the connection can be reused.
	_, _ = io.CopyN(io.Discard, resp.Body, maxDrain)

	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		fields = nil
	}
	errorText := cleanText(jsonString(fields["error"]))
	detail := cleanText(jsonString(fields["detail"]))

	var parts []string
	for _, part := range []string{errorText, cleanText(jsonString(fields["message"])), detail} {
		if part != "" && !slices.Contains(parts, part) {
			parts = append(parts, part)
		}
	}
	message := cleanText(strings.Join(parts, ": "))
	if message == "" {
		message = cleanText(string(body))
	}
	if message == "" {
		message = http.StatusText(resp.StatusCode)
	}

	var code string
	if stableCode.MatchString(errorText) {
		code = errorText
	}

	return &APIError{
		StatusCode: resp.StatusCode,
		Code:       code,
		Message:    message,
		Detail:     detail,
		Hint:       cleanText(jsonString(fields["hint"])),
		RequestID:  cleanText(jsonString(fields["request_id"])),
		Body:       body,
	}
}

// jsonString returns raw as a string when it is a JSON string, and "" otherwise.
func jsonString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// cleanText turns newlines and tabs into spaces, drops other control
// characters, format and bidi characters and invalid UTF-8, and cuts the
// result to at most maxErrorText bytes on a character boundary.
func cleanText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			r = ' '
		case r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			continue
		}
		if b.Len()+utf8.RuneLen(r) > maxErrorText {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}
