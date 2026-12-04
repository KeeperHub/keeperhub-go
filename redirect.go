package keeperhub

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// maxRedirects matches net/http's default limit.
const maxRedirects = 10

var (
	errInsecureRedirect = errors.New("keeperhub: refusing redirect from https to http")
	errBodyRedirect     = errors.New("keeperhub: refusing to resend a request body to another origin")
	errTooManyRedirects = errors.New("stopped after 10 redirects")
)

// errRefusedRedirect reports whether err is a redirect the policy refused,
// which no retry can fix.
func errRefusedRedirect(err error) bool {
	return errors.Is(err, errInsecureRedirect) || errors.Is(err, errBodyRedirect)
}

// crossOriginHeaders are always kept on a redirect to another origin.
var crossOriginHeaders = []string{"Accept", "Content-Type", headerUserAgent, headerAPIVersion}

// credentialHeaders never cross origins, even when named as safe.
var credentialHeaders = []string{headerAuthorization, "Proxy-Authorization", "Cookie"}

// RedirectPolicy returns an http.Client CheckRedirect function for plain
// clients that talk to KeeperHub. It follows up to 10 redirects and refuses
// any redirect from https to http.
//
// A redirect that would change the method, such as a 301, 302 or 303 after a
// POST, PUT, PATCH or DELETE, is not followed: the client gets the 3xx
// response itself, so a write never turns into a silent GET.
//
// A 307 or 308 resends the method and body, so for a POST, PUT or PATCH
// without an Idempotency-Key it is not followed either. A Client also follows
// it for PutWorkflowByKey, CanonicalizeWorkflow, UpdateIntegration and
// UpdateAddressBookEntry, which are safe to send again. A 307 or 308 that
// would resend a body to another origin is refused with an error, whatever
// the method.
//
// On a redirect to another origin than the first request, it drops every
// header except Accept, Content-Type, User-Agent, KeeperHub-Version and the
// names in safeHeaders. Authorization, Proxy-Authorization and Cookie are
// always dropped across origins.
func RedirectPolicy(safeHeaders ...string) func(req *http.Request, via []*http.Request) error {
	allowed := make(map[string]bool, len(crossOriginHeaders)+len(safeHeaders))
	for _, name := range append(append([]string{}, crossOriginHeaders...), safeHeaders...) {
		allowed[http.CanonicalHeaderKey(name)] = true
	}
	for _, name := range credentialHeaders {
		delete(allowed, http.CanonicalHeaderKey(name))
	}

	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return errTooManyRedirects
		}
		if via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return errInsecureRedirect
		}
		if req.Method != via[0].Method {
			return http.ErrUseLastResponse
		}
		crossOrigin := !sameOrigin(via[0].URL, req.URL)
		if req.Response != nil && (req.Response.StatusCode == http.StatusTemporaryRedirect || req.Response.StatusCode == http.StatusPermanentRedirect) {
			if !replayableRedirect(req) {
				return http.ErrUseLastResponse
			}
			if crossOrigin && req.Body != nil && req.Body != http.NoBody {
				return errBodyRedirect
			}
		}
		if !crossOrigin {
			return nil
		}
		for key := range req.Header {
			if !allowed[http.CanonicalHeaderKey(key)] {
				delete(req.Header, key)
			}
		}
		return nil
	}
}

// sameOrigin reports whether to is on the same origin as from: the same
// scheme, host name and port, or an upgrade from http on 80 to https on 443.
func sameOrigin(from, to *url.URL) bool {
	if originHost(from) != originHost(to) {
		return false
	}
	if from.Scheme == to.Scheme {
		return originPort(from) == originPort(to)
	}
	return from.Scheme == "http" && to.Scheme == "https" &&
		originPort(from) == "80" && originPort(to) == "443"
}

// exactOrigin reports whether a and b share scheme, host name and port.
func exactOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && originHost(a) == originHost(b) && originPort(a) == originPort(b)
}

func originHost(u *url.URL) string {
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

func originPort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	switch u.Scheme {
	case "http":
		return "80"
	case "https":
		return "443"
	}
	return ""
}
