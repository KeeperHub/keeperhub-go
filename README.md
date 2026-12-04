# keeperhub-go

Go client for the [KeeperHub](https://keeperhub.com) REST API. It covers
workflows (by id and by key), projects, tags, integrations, workflow and
organization failure alerts, the address book, the current user, chains and
action schemas, and exposes `DoJSON` for any other endpoint.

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
`WithIdempotencyKey` sends an `Idempotency-Key`, `WithIfMatch` and
`WithIfNoneMatch` send `If-Match` and `If-None-Match`, and `WithResponseMeta` fills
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
  stable code, lower case such as `invalid_input` or upper case such as
  `KEY_CONFLICT`, and is empty for prose such as `Forbidden`; `Message`
  joins the `error`, `message` and `detail` texts. Text fields are cut to 512 bytes, newlines and tabs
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

The workflow API adds `IsPreconditionFailed` (412, a stale `If-Match`),
`IsKeyConflict` (409 `KEY_CONFLICT`) and `IsNonCanonicalDefinition` (422
`NON_CANONICAL_DEFINITION`). On the `*APIError`, `CurrentETag` returns the
ETag of the version the server holds and `DefinitionIssues` lists what
strict mode refused:

```go
var apiErr *keeperhub.APIError
if keeperhub.IsPreconditionFailed(err) && errors.As(err, &apiErr) {
	// Re-read the workflow; the server holds apiErr.CurrentETag().
}
```

Typed methods refuse an empty id, `.` and `..` with `ErrInvalidID` before any
request is sent, and a workflow key that `ValidateWorkflowKey` refuses with
`ErrInvalidWorkflowKey`.

## Workflows

A workflow can carry a key, a stable name such as `acme/balance-alerts` that
is unique among the organization's live workflows. A key matches
`^[a-z0-9][a-z0-9._/-]{0,127}$` and has no empty, `.` or `..` segment
between slashes; `ValidateWorkflowKey` checks it without a request.

- `GetWorkflow` and `GetWorkflowByKey` read one workflow. Its server-owned
  fields, such as the id and `ETag`, are under `Meta`.
- `PutWorkflowByKey` creates or fully replaces the workflow that holds a key,
  in strict mode: a definition the server would rewrite is refused with a 422
  instead. Omitted fields reset to their defaults. A request that matches the
  stored workflow writes nothing and returns `Changed` false. Pass
  `WithIfMatch(workflow.Meta.ETag)` to replace only the version you read, or
  `WithIfMatch("*")` to require that the workflow exists, and
  `WithIfNoneMatch("*")` to create it only when no live workflow holds the
  key. The PUT is retried after a server or transport error; when the first
  attempt was applied, a retry with a specific `If-Match` or with
  `If-None-Match: *` fails with a 412, so read the workflow again before
  treating that 412 as a lost race. Body warnings and `Deprecation`,
  `Sunset` and `Link` headers come back in `Warnings`.
- `UpdateWorkflow` patches a workflow by id. `Set(value)` and `Null[T]()`
  send a nullable field such as `Key` or `ProjectID`; the zero value leaves it
  out of a `WorkflowPatch`, and encodes as `null` anywhere else. `IsListed`,
  `ListedSlug`, `PriceUSDCPerCall` and `InputSchema` publish a workflow as a
  callable tool; listing needs a slug and an input schema, and the slug is
  fixed while the workflow is listed.
- `DeleteWorkflowByKey` soft-deletes a workflow and keeps its run history,
  unless `purgeHistory` is true.
- `ListWorkflows` filters by an exact `Key` or a `KeyPrefix`.
- `CanonicalizeWorkflow` returns what a save would store and the issues it
  would refuse, without saving.

`EqualDefinitions` compares two sets of nodes and edges the way the server
does. It ignores key order, node positions, `data.status` and other UI-only
keys, keeps array order, and compares numbers as the float64 values the
server stores (`9007199254740993` equals `9007199254740992`, `1e-400` equals
`0`), so a local file and the stored workflow are equal when a save would
change nothing. A number too large for a float64, such as `1e400`, is an
error, since the server would store it as `null`:

```go
equal, err := keeperhub.EqualDefinitions(
	keeperhub.WorkflowDefinition{Nodes: local.Nodes, Edges: local.Edges},
	keeperhub.WorkflowDefinition{Nodes: stored.Nodes, Edges: stored.Edges},
)
```

`DefinitionDifferences` applies the same rule and says where two definitions
differ, read as if the first were edited into the second: each entry is a
path such as `nodes[0].data.label` or `edges[1].target` with the kind
`added` (only in the second), `removed` (only in the first) or `changed`.
Paths match the server's issue paths when every key is a plain identifier
(letters, digits, `_` and `$`, not starting with a digit). Any other key is
quoted, as in `nodes[0].data["a.b"]`, where the server writes it bare. A
path is at most 1024 bytes: a longer one drops whole leading steps for a
leading `...`, and a key too long on its own keeps only its quoted end,
marked as in `...[..."end of the key"]`, which no whole key step can look
like (those start with `["`), so what follows `...` is always well formed.
The order is fixed (nodes before edges, array items by index, object keys
sorted), and the list stops at `MaxDefinitionDifferences` (100) entries, so
a result of exactly that length may have been cut:

```go
differences, err := keeperhub.DefinitionDifferences(local, canonical)
for _, difference := range differences {
	fmt.Printf("%s (%s)\n", difference.Path, difference.Kind)
}
```

## Integrations, alerts, the address book and the current user

- `ListIntegrations`, `GetIntegration`, `CreateIntegration`,
  `UpdateIntegration` and `DeleteIntegration` manage stored connections.
  Credentials go in `SecretConfig` and other values in `Config`; both are
  sent as one config object, so a key may be in only one. Secrets are never
  returned: `GetIntegration` gives `Config` without them and names the stored
  ones in `StoredSecretKeys`. On update, `Config` keys left out keep their
  value, an empty secret keeps the stored one, and `ClearedConfigKeys`
  removes keys. The `web3` integration (`IntegrationTypeWeb3`) is the
  organization's wallet; the server keeps it, one per organization.
- `GetCurrentUser` returns the user the credential acts as (for an API key,
  its creator) and, as `OrganizationID`, the organization it acts in. That
  field is nil when there is none or when the server does not send it yet.
- `GetOrgFailureAlerts` and `UpdateOrgFailureAlerts` read and replace an
  organization's failure alert settings. Send back the `Version` you read; a
  stale one fails with a 409 that `IsConflict` reports. A 409 can also mean
  that a concurrent save added the same channel, and neither carries a stable
  code, so do not re-read and retry on every 409: report it, or compare the
  fresh settings with what you meant to save before trying again. Nil
  `Channels` keep the stored ones, and an empty slice removes them.
- `ListAddressBookEntries`, `GetAddressBookEntry`, `CreateAddressBookEntry`,
  `UpdateAddressBookEntry` and `DeleteAddressBookEntry` manage named EVM
  addresses, stored in lower case. The API has no single-entry route, so
  `GetAddressBookEntry` lists them and returns a 404 `*APIError` when none
  matches.

## Retries

The client retries up to 3 times by default; set `RetryMax` to change the
budget (at most 10), or to `0` to turn retries off.

- A 429 with a `Retry-After` header is retried for every method, since the
  server did not process the request. A 429 without one is returned at once.
- A 5xx or a transport error is retried only for `GET`, `HEAD`, `OPTIONS` and
  `DELETE`, for a request that carries an `Idempotency-Key`, and for
  `PutWorkflowByKey`, `CanonicalizeWorkflow`, `UpdateIntegration` and
  `UpdateAddressBookEntry`, whose repeat cannot change the outcome. Any
  other `POST`, `PUT` or `PATCH` is never sent twice.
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
returns the 307 or 308 as an `*APIError`; `PutWorkflowByKey`,
`CanonicalizeWorkflow`, `UpdateIntegration` and `UpdateAddressBookEntry`
follow it, since they are safe to send again. A 307 or 308 that would resend
a request body to another origin is refused with an error for every method.

A redirect that would change the method, such as a 301, 302 or 303 after a
`POST`, `PUT`, `PATCH` or `DELETE`, is not followed either: the client
returns the 3xx as an `*APIError`, so a write never becomes a silent `GET`.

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
