# keeperhub-go

Go client for the [KeeperHub](https://keeperhub.com) REST API. It covers
projects, tags, workflow failure alerts, chains, action schemas and
integrations, and exposes `DoJSON` for any other endpoint.

## Install

```sh
go get github.com/keeperhub/keeperhub-go
```

Go 1.25 or later is required.

## Usage

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	keeperhub "github.com/keeperhub/keeperhub-go"
)

func main() {
	client, err := keeperhub.NewClient(keeperhub.ClientOptions{
		Token:     os.Getenv("KEEPERHUB_API_KEY"),
		UserAgent: "my-tool/1.0.0",
	})
	if err != nil {
		log.Fatal(err)
	}

	ctx := context.Background()
	name := "Operations"
	project, err := client.CreateProject(ctx, keeperhub.ProjectInput{Name: &name})
	if err != nil {
		log.Fatal(err)
	}

	projects, err := client.ListProjects(ctx)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(project.ID, len(projects))
}
```

`Host` defaults to `app.keeperhub.com` and accepts a bare host or an
`http`/`https` base URL. `NewClient` returns an error for an invalid host, a
`RetryMax` outside 0 to 10, two `Headers` names that differ only in case, or
a `Headers` entry that names a header the client owns (`Authorization`,
`User-Agent` and `KeeperHub-Version`, which come from `Token`, `UserAgent`
and `APIVersion`).

Match these with `errors.Is` and `errors.As`, not by message: every host
error wraps `ErrInvalidHost` (and also `ErrHostCredentials` when the host
carries user info), and a refused header is a `*HeaderError` whose `Reason`
is `reserved` or `duplicate`.

Always pass a context with a deadline. The client has no overall timeout,
because some endpoints long-poll, and nothing else bounds how long reading a
response body takes.

Every typed method and `DoJSON` take request options. `WithHeader` sets a
header on one request (an empty value blanks a client-wide one),
`WithIdempotencyKey` sends an `Idempotency-Key`, and `WithResponseMeta` fills
a `ResponseMeta` with the status, `ETag`, `Deprecation`, `Sunset`, `Link`,
`Warning` and request id of the final response, on success and on an API
error alike:

```go
var meta keeperhub.ResponseMeta
tag, err := client.UpdateTag(ctx, id, keeperhub.TagInput{Name: &name},
	keeperhub.WithHeader("If-Match", etag),
	keeperhub.WithResponseMeta(&meta))
```

`Do` sends a plain `*http.Request` with the client's headers, retries and
redirect policy. It refuses, before sending anything, a request whose URL is
not on the client's origin (the scheme, host and port of the base URL), so
the token never reaches another host. `OnResponse` is called with every
final response from `Do` and `DoJSON`, for example to log deprecation
headers; it must not read or close the body.

## Errors

Every call returns one of three kinds of error:

- `*keeperhub.APIError` for a non-2xx response. It carries `StatusCode`,
  `Code`, `Message`, `Detail`, `Hint`, `RequestID` and the raw `Body` (at
  most 64 KiB). `Code` is the response's `error` value only when it is a
  stable code such as `invalid_input`; `Message` joins the `error`, `message`
  and `detail` texts. Text fields are cut to 512 bytes, newlines and tabs
  become spaces, and control, format and bidi characters are dropped.
- `*keeperhub.DecodeError` for a 2xx response whose body cannot be decoded,
  including an empty body when a value was expected and the status is not 204.
- Any other error is a transport failure or a cancelled context, wrapped so
  `errors.Is(err, context.DeadlineExceeded)` works. A URL in its text keeps
  only scheme, host and path, and a server's raw `Location` header is never
  repeated.

`IsNotFound`, `IsConflict` (409 and 412) and `IsUnauthorized` test for the
common cases:

```go
project, err := client.GetProject(ctx, id)
if keeperhub.IsNotFound(err) {
	// The project was deleted.
}
```

Typed methods refuse an empty id, `.` and `..` with `ErrInvalidID` before any
request is sent.

## Retries

The client retries up to 3 times by default; set `RetryMax` to change the
budget (at most 10), or to `0` to turn retries off.

- A 429 with a `Retry-After` header is retried for every method, since the
  server did not process the request. A 429 without one is returned at once.
- A 5xx or a transport error is retried only for `GET`, `HEAD`, `OPTIONS` and
  `DELETE`, or for a request that carries an `Idempotency-Key`. A `POST`,
  `PUT` or `PATCH` without one is never sent twice.
- A `Retry-After` on a 429 or 503 is honoured up to 30 seconds and reported
  to `OnRetryWait`. Other retries back off exponentially between 1 and 30
  seconds. Every wait ends early when the context is cancelled.
- When retries run out on a response, that response is returned as an
  `*APIError`.

The default transport bounds dialing (30s), the TLS handshake (10s) and the
wait for response headers (60s). Set `ResponseHeaderTimeout` to change the
last one, or to a negative value to remove it for long-polling endpoints.
Pass your own `HTTPClient` to use a custom transport; `ResponseHeaderTimeout`
is then ignored.

## Redirects

The client follows up to 10 redirects and refuses any redirect from `https`
to `http`. When a redirect leaves the origin of the first request (scheme,
host and port, with `http` on port 80 to `https` on 443 counting as the same
origin), every header is dropped except `Accept`, `Content-Type`,
`User-Agent`, `KeeperHub-Version` and the names in `RedirectSafeHeaders`.
Credentials such as `Authorization`, `Cookie` and Cloudflare Access headers
never leave the origin, on any later hop either.

A 307 or 308 asks for the same method and body again. For a `POST`, `PUT`
or `PATCH` without an `Idempotency-Key`, the client does not follow it and
returns the 307 or 308 as an `*APIError`. A 307 or 308 that would resend a
request body to another origin is refused with an error for every method.
A 301, 302 or 303 after a `POST` is followed as a `GET` without a body.

If `HTTPClient` has its own `CheckRedirect`, the client's policy runs first
and the caller's function runs after it, only for redirects the policy
allows and on headers it has already stripped. An error it returns reaches
the caller unchanged and is not retried.

`RedirectPolicy` returns the same policy for a plain `http.Client`.

## Cloudflare Access

`MergeCloudflareAccessEnv(os.Getenv, headers)` adds Cloudflare Access headers
from `CF_ACCESS_CLIENT_ID` with `CF_ACCESS_CLIENT_SECRET` (a service token) and
`CF_AUTHORIZATION` (appended to any `Cookie` header). Pass the result as
`ClientOptions.Headers`.

## Versioning

The module follows semantic versioning. It stays on v0 while the KeeperHub API
settles, so a minor release may contain breaking changes; they are called out
in the changelog. Releases are cut by release-please from Conventional Commits.

## License

MIT. See [LICENSE](LICENSE).
