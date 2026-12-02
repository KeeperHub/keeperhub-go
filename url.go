package keeperhub

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// DefaultHost is the KeeperHub host a Client uses when none is given.
const DefaultHost = "app.keeperhub.com"

var (
	// ErrInvalidHost is wrapped by every error ParseBaseURL and NewClient
	// return for a host they cannot use.
	ErrInvalidHost = errors.New("keeperhub: invalid host")
	// ErrHostCredentials is wrapped, alongside ErrInvalidHost, when the host
	// carries user info such as a password.
	ErrHostCredentials = errors.New("keeperhub: host carries user info")
)

// hostError explains why a host was refused and wraps the sentinels it matches.
type hostError struct {
	reason string
	kinds  []error
}

func (e *hostError) Error() string   { return "keeperhub: invalid host: " + e.reason }
func (e *hostError) Unwrap() []error { return e.kinds }

func invalidHost(reason string, also ...error) error {
	return &hostError{reason: reason, kinds: append([]error{ErrInvalidHost}, also...)}
}

// schemeLike matches input that starts like a URL scheme rather than a host
// and port: a name and a colon not followed by a digit.
var schemeLike = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:[^0-9]`)

// ParseBaseURL turns a bare host such as "app.keeperhub.com" or an http(s)
// URL into a base URL without a trailing slash. A bare host gets https. It
// rejects other schemes, a malformed scheme such as "http:/host", user info,
// a query, a fragment and an empty host. Every error wraps ErrInvalidHost,
// and never repeats the input, which may hold credentials.
func ParseBaseURL(host string) (*url.URL, error) {
	if host == "" {
		return nil, invalidHost("host is empty")
	}
	if hasUserInfo(host) {
		return nil, invalidHost("user info is not allowed", ErrHostCredentials)
	}
	if isUnbracketedIPv6(authority(host)) {
		return nil, invalidHost("IPv6 addresses must be in brackets, such as [::1]:3000")
	}
	raw := host
	if !strings.Contains(host, "://") {
		if schemeLike.MatchString(host) {
			return nil, invalidHost("the scheme is malformed; use http:// or https://")
		}
		raw = "https://" + host
	}
	if hasExtraPort(authority(host)) {
		return nil, invalidHost("a host can have at most one port")
	}

	u, err := url.Parse(raw)
	if err != nil {
		return nil, invalidHost("not a valid host or URL")
	}

	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return nil, invalidHost("the scheme must be http or https")
	case u.User != nil:
		return nil, invalidHost("user info is not allowed", ErrHostCredentials)
	case u.RawQuery != "" || u.ForceQuery:
		return nil, invalidHost("a query is not allowed")
	case strings.Contains(raw, "#"):
		return nil, invalidHost("a fragment is not allowed")
	case u.Hostname() == "":
		return nil, invalidHost("host name is empty")
	}

	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = strings.TrimRight(u.RawPath, "/")
	return u, nil
}

// hasUserInfo reports whether raw holds an "@" before its first "/", "?" or
// "#", or in its authority after an optional scheme. It runs before any
// parsing so credentials are caught even in input that does not parse.
func hasUserInfo(raw string) bool {
	return strings.Contains(beforePath(raw), "@") || strings.Contains(authority(raw), "@")
}

// authority returns raw after an optional "scheme://" and before the first
// "/", "?" or "#".
func authority(raw string) string {
	if _, rest, ok := strings.Cut(raw, "://"); ok {
		raw = rest
	}
	return beforePath(raw)
}

func beforePath(raw string) string {
	if end := strings.IndexAny(raw, "/?#"); end >= 0 {
		return raw[:end]
	}
	return raw
}

// isUnbracketedIPv6 reports whether host is a bare IPv6 address, which a URL
// can only hold in brackets.
func isUnbracketedIPv6(host string) bool {
	return strings.Count(host, ":") >= 2 && net.ParseIP(host) != nil
}

// hasExtraPort reports whether host, outside any IPv6 brackets, holds more
// than one port separator.
func hasExtraPort(host string) bool {
	if strings.HasPrefix(host, "[") {
		if end := strings.Index(host, "]"); end >= 0 {
			host = host[end+1:]
		}
	}
	return strings.Count(host, ":") > 1
}
