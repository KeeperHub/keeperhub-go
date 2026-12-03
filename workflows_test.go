package keeperhub_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	keeperhub "github.com/keeperhub/keeperhub-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeWorkflowAPI answers every request with status, header and body and
// records the request.
func fakeWorkflowAPI(t *testing.T, status int, header http.Header, body string) (*keeperhub.Client, *capture) {
	t.Helper()
	rec := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		for name, values := range header {
			w.Header()[name] = values
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return newClient(t, keeperhub.ClientOptions{Host: srv.URL}), rec
}

// workflowJSON is a representation with today's extra top-level fields.
const workflowJSON = `{
	"id":"w1","userId":"u1","visibility":"private","isListed":false,
	"key":"acme/prod.alerts","name":"Alerts","description":null,"enabled":true,
	"projectId":"p1","tagId":null,
	"nodes":[{"id":"t1","type":"trigger","data":{"label":"Manual","type":"trigger","config":{"triggerType":"Manual"}}}],
	"edges":[],
	"meta":{"id":"w1","organizationId":"o1","etag":"\"abc123-1767225600000\"","contentHash":"abc123",
		"workflowType":"read","createdAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-02T00:00:00.000Z",
		"deactivatedAt":null,"deletedAt":null,"disabledReason":"failure_alert"}
}`

var wantWorkflow = keeperhub.Workflow{
	Key:       ptr("acme/prod.alerts"),
	Name:      "Alerts",
	Enabled:   true,
	ProjectID: ptr("p1"),
	Nodes:     json.RawMessage(`[{"id":"t1","type":"trigger","data":{"label":"Manual","type":"trigger","config":{"triggerType":"Manual"}}}]`),
	Edges:     json.RawMessage(`[]`),
	Meta: keeperhub.WorkflowMeta{
		ID:             "w1",
		OrganizationID: "o1",
		ETag:           `"abc123-1767225600000"`,
		ContentHash:    "abc123",
		WorkflowType:   "read",
		CreatedAt:      "2026-01-01T00:00:00.000Z",
		UpdatedAt:      "2026-01-02T00:00:00.000Z",
		DisabledReason: ptr("failure_alert"),
	},
}

// compactWorkflow strips the whitespace json.RawMessage keeps, so a decoded
// workflow compares with wantWorkflow.
func compactWorkflow(t *testing.T, w keeperhub.Workflow) keeperhub.Workflow {
	t.Helper()
	w.Nodes = compactJSON(t, w.Nodes)
	w.Edges = compactJSON(t, w.Edges)
	return w
}

func compactJSON(t *testing.T, raw json.RawMessage) json.RawMessage {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, json.Compact(&b, raw))
	return b.Bytes()
}

func TestGetWorkflow(t *testing.T) {
	client, rec := fakeWorkflowAPI(t, http.StatusOK, nil, workflowJSON)

	got, err := client.GetWorkflow(context.Background(), "w 1")
	require.NoError(t, err)

	assert.Equal(t, "GET /api/workflows/w%201", rec.last(t).line())
	assert.Equal(t, wantWorkflow, compactWorkflow(t, *got))
}

func TestGetWorkflow_ListingFields(t *testing.T) {
	client, _ := fakeWorkflowAPI(t, http.StatusOK, nil,
		`{"name":"Balance","isListed":true,"listedSlug":"acme-balance","priceUsdcPerCall":"0.050000","inputSchema":{"type":"object"},"meta":{"id":"w1"}}`)

	got, err := client.GetWorkflow(context.Background(), "w1")
	require.NoError(t, err)

	assert.True(t, got.IsListed)
	assert.Equal(t, ptr("acme-balance"), got.ListedSlug)
	assert.Equal(t, ptr("0.050000"), got.PriceUSDCPerCall)
	assert.JSONEq(t, `{"type":"object"}`, string(got.InputSchema))
}

func TestUpdateWorkflow_ListingRefusals(t *testing.T) {
	client, _ := fakeWorkflowAPI(t, http.StatusUnprocessableEntity, nil,
		`{"error":"INPUT_SCHEMA_REQUIRED","message":"Listed workflows must declare an inputSchema."}`)

	_, err := client.UpdateWorkflow(context.Background(), "w1", keeperhub.WorkflowPatch{IsListed: ptr(true), ListedSlug: keeperhub.Set("acme-balance")})

	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusUnprocessableEntity, apiErr.StatusCode)
	assert.Equal(t, "INPUT_SCHEMA_REQUIRED: Listed workflows must declare an inputSchema.", apiErr.Message)
}

func TestGetWorkflowByKey(t *testing.T) {
	header := http.Header{"Etag": {`"stale-header"`}}
	client, rec := fakeWorkflowAPI(t, http.StatusOK, header, workflowJSON)

	got, err := client.GetWorkflowByKey(context.Background(), "acme/prod.alerts")
	require.NoError(t, err)

	assert.Equal(t, "GET /api/workflows/by-key/acme/prod.alerts", rec.last(t).line(), "each segment is sent as its own path segment")
	assert.Equal(t, wantWorkflow, compactWorkflow(t, *got), "the body's etag wins over the header")
}

func TestGetWorkflowByKey_NotFound(t *testing.T) {
	client, _ := fakeWorkflowAPI(t, http.StatusNotFound, nil, `{"error":"NOT_FOUND","message":"Workflow not found"}`)

	_, err := client.GetWorkflowByKey(context.Background(), "acme/gone")

	assert.True(t, keeperhub.IsNotFound(err))
}

func TestValidateWorkflowKey(t *testing.T) {
	for _, key := range []string{"a", "0", "acme/prod.alerts_1-2", "a.b/c..d/e-f", strings.Repeat("a", 128)} {
		assert.NoError(t, keeperhub.ValidateWorkflowKey(key), key)
	}
	invalid := []string{
		"", "Acme", "-acme", ".acme", "/acme", "acme/", "a//b", "a/./b", "a/../b", "a/..", "a/.",
		"a b", "a?b", "a#b", "a%2fb", "a\\b", "ünï", strings.Repeat("a", 129),
	}
	for _, key := range invalid {
		assert.ErrorIs(t, keeperhub.ValidateWorkflowKey(key), keeperhub.ErrInvalidWorkflowKey, key)
	}
}

func TestWorkflowKeyMethodsSendNothingForAnInvalidKey(t *testing.T) {
	client, rec := fakeWorkflowAPI(t, http.StatusOK, nil, workflowJSON)
	ctx := context.Background()

	for _, key := range []string{"", "Acme", "a/../b", "a//b", "a b"} {
		_, err := client.GetWorkflowByKey(ctx, key)
		assert.ErrorIs(t, err, keeperhub.ErrInvalidWorkflowKey, key)
		_, err = client.PutWorkflowByKey(ctx, key, keeperhub.WorkflowInput{Name: "x"})
		assert.ErrorIs(t, err, keeperhub.ErrInvalidWorkflowKey, key)
		assert.ErrorIs(t, client.DeleteWorkflowByKey(ctx, key, false), keeperhub.ErrInvalidWorkflowKey, key)
		_, err = client.UpdateWorkflow(ctx, "w1", keeperhub.WorkflowPatch{Key: keeperhub.Set(key)})
		assert.ErrorIs(t, err, keeperhub.ErrInvalidWorkflowKey, key)
	}
	assert.Zero(t, rec.count(), "no request is sent for an invalid key")
}

func TestWorkflowIDMethodsSendNothingForAnInvalidID(t *testing.T) {
	client, rec := fakeWorkflowAPI(t, http.StatusOK, nil, workflowJSON)
	ctx := context.Background()

	_, err := client.GetWorkflow(ctx, "..")
	assert.ErrorIs(t, err, keeperhub.ErrInvalidID)
	_, err = client.UpdateWorkflow(ctx, "", keeperhub.WorkflowPatch{})
	assert.ErrorIs(t, err, keeperhub.ErrInvalidID)
	assert.Zero(t, rec.count())
}

const putWorkflowJSON = `{"key":"acme/prod.alerts","name":"Alerts","enabled":false,"nodes":[],"edges":[],
	"meta":{"id":"w1","etag":"\"e2\""},"changed":true}`

func TestPutWorkflowByKey(t *testing.T) {
	client, rec := fakeWorkflowAPI(t, http.StatusCreated, nil, putWorkflowJSON)

	got, err := client.PutWorkflowByKey(context.Background(), "acme/prod.alerts", keeperhub.WorkflowInput{
		Name:  "Alerts",
		Nodes: json.RawMessage(`[{"id":"t1","data":{"n":12345678901234567890}}]`),
		Edges: json.RawMessage(`[]`),
	}, keeperhub.WithIfMatch(`"e1"`))
	require.NoError(t, err)

	req := rec.last(t)
	assert.Equal(t, "PUT /api/workflows/by-key/acme/prod.alerts", req.line())
	assert.Equal(t, `"e1"`, req.header.Get("If-Match"))
	assert.JSONEq(t, `{"name":"Alerts","description":null,"enabled":false,"projectId":null,"tagId":null,
		"nodes":[{"id":"t1","data":{"n":12345678901234567890}}],"edges":[]}`, string(req.body),
		"every field is sent, and nodes go out byte for byte")
	assert.True(t, got.Created)
	assert.True(t, got.Changed)
	assert.Equal(t, "w1", got.Meta.ID)
	assert.Equal(t, `"e2"`, got.Meta.ETag)
	assert.Empty(t, got.Warnings)
}

func TestPutWorkflowByKey_NoOp(t *testing.T) {
	client, rec := fakeWorkflowAPI(t, http.StatusOK, nil, strings.Replace(putWorkflowJSON, `"changed":true`, `"changed":false`, 1))

	got, err := client.PutWorkflowByKey(context.Background(), "acme/prod.alerts", keeperhub.WorkflowInput{
		Name:        "Alerts",
		Description: ptr("Pages the on-call"),
		Enabled:     true,
		ProjectID:   ptr("p1"),
		TagID:       ptr("t1"),
		Nodes:       json.RawMessage(`[]`),
		Edges:       json.RawMessage(`[]`),
	})
	require.NoError(t, err)

	req := rec.last(t)
	assert.Empty(t, req.header.Values("If-Match"), "no If-Match unless asked")
	assert.Equal(t, map[string]any{
		"name": "Alerts", "description": "Pages the on-call", "enabled": true,
		"projectId": "p1", "tagId": "t1", "nodes": []any{}, "edges": []any{},
	}, req.json(t))
	assert.False(t, got.Created)
	assert.False(t, got.Changed)
}

func TestPutWorkflowByKey_SurfacesWarnings(t *testing.T) {
	header := http.Header{
		"Deprecation": {"@1798761600"},
		"Sunset":      {"Fri, 01 Jan 2027 00:00:00 GMT"},
		"Link":        {`</api/v2/workflows/by-key/acme>; rel="successor-version"`},
	}
	body := strings.Replace(putWorkflowJSON, `"changed":true`,
		`"changed":true,"warnings":[{"path":"nodes[0].data.config.actionType","code":"DEPRECATED_ACTION","message":"use v2","replacedBy":"web3/check-balance-v2"}]`, 1)
	client, _ := fakeWorkflowAPI(t, http.StatusOK, header, body)

	got, err := client.PutWorkflowByKey(context.Background(), "acme", keeperhub.WorkflowInput{Name: "Alerts"})
	require.NoError(t, err)

	assert.Equal(t, []keeperhub.DefinitionWarning{
		{Path: "nodes[0].data.config.actionType", Code: "DEPRECATED_ACTION", Message: "use v2", ReplacedBy: ptr("web3/check-balance-v2")},
		{
			Code:       keeperhub.WarningEndpointDeprecated,
			Message:    "the server marked this endpoint as deprecated",
			Sunset:     ptr("Fri, 01 Jan 2027 00:00:00 GMT"),
			ReplacedBy: ptr(`</api/v2/workflows/by-key/acme>; rel="successor-version"`),
		},
	}, got.Warnings)
}

func TestPutWorkflowByKey_PreconditionFailed(t *testing.T) {
	client, _ := fakeWorkflowAPI(t, http.StatusPreconditionFailed, nil,
		`{"error":"PRECONDITION_FAILED","message":"The workflow changed","currentEtag":"\"e9-1767225600000\""}`)

	_, err := client.PutWorkflowByKey(context.Background(), "acme", keeperhub.WorkflowInput{Name: "Alerts"}, keeperhub.WithIfMatch(`"e1"`))

	require.True(t, keeperhub.IsPreconditionFailed(err))
	assert.True(t, keeperhub.IsConflict(err))
	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, `"e9-1767225600000"`, apiErr.CurrentETag())
}

func TestPutWorkflowByKey_IfNoneMatch(t *testing.T) {
	client, rec := fakeWorkflowAPI(t, http.StatusCreated, nil, putWorkflowJSON)

	got, err := client.PutWorkflowByKey(context.Background(), "acme/prod", keeperhub.WorkflowInput{Name: "Alerts"}, keeperhub.WithIfNoneMatch("*"))
	require.NoError(t, err)

	req := rec.last(t)
	assert.Equal(t, "*", req.header.Get("If-None-Match"))
	assert.Empty(t, req.header.Values("If-Match"))
	assert.True(t, got.Created)
}

func TestPutWorkflowByKey_IfNoneMatchOnAnExistingKey(t *testing.T) {
	client, _ := fakeWorkflowAPI(t, http.StatusPreconditionFailed, nil,
		`{"error":"PRECONDITION_FAILED","message":"A workflow already holds this key","currentEtag":"\"e4-1767225600000\""}`)

	_, err := client.PutWorkflowByKey(context.Background(), "acme/prod", keeperhub.WorkflowInput{Name: "Alerts"}, keeperhub.WithIfNoneMatch("*"))

	require.True(t, keeperhub.IsPreconditionFailed(err))
	assert.False(t, keeperhub.IsKeyConflict(err))
	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, `"e4-1767225600000"`, apiErr.CurrentETag())
}

func TestPutWorkflowByKey_NonCanonicalDefinition(t *testing.T) {
	client, _ := fakeWorkflowAPI(t, http.StatusUnprocessableEntity, nil, `{"error":"NON_CANONICAL_DEFINITION","message":"The definition is not canonical",
		"issues":[{"path":"nodes[1].data.config.conditionConfig.group.rules[0].operator","code":"NON_CANONICAL_VALUE","message":"use ===","expected":"==="},
		{"path":"nodes[1].data.config.conditionConfig.group.id","code":"MISSING_ID","message":"add an id"}]}`)

	_, err := client.PutWorkflowByKey(context.Background(), "acme", keeperhub.WorkflowInput{Name: "Alerts"})

	require.True(t, keeperhub.IsNonCanonicalDefinition(err))
	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, []keeperhub.DefinitionIssue{
		{Path: "nodes[1].data.config.conditionConfig.group.rules[0].operator", Code: "NON_CANONICAL_VALUE", Message: "use ===", Expected: json.RawMessage(`"==="`)},
		{Path: "nodes[1].data.config.conditionConfig.group.id", Code: "MISSING_ID", Message: "add an id"},
	}, apiErr.DefinitionIssues())
}

func TestPutWorkflowByKey_KeyConflict(t *testing.T) {
	client, _ := fakeWorkflowAPI(t, http.StatusConflict, nil, `{"error":"KEY_CONFLICT","message":"Another workflow holds this key"}`)

	_, err := client.PutWorkflowByKey(context.Background(), "acme", keeperhub.WorkflowInput{Name: "Alerts"})

	assert.True(t, keeperhub.IsKeyConflict(err))
	assert.False(t, keeperhub.IsNonCanonicalDefinition(err))
}

func TestPutWorkflowByKey_IsRetriedAfterAServerError(t *testing.T) {
	srv, calls := statusServer(t, http.StatusBadGateway, "", 1)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	_, err := client.PutWorkflowByKey(context.Background(), "acme", keeperhub.WorkflowInput{Name: "Alerts"})

	require.NoError(t, err)
	assert.Equal(t, int32(2), calls.Load(), "a PUT by key is safe to send again")
}

func TestPutWorkflowByKey_FollowsATemporaryRedirect(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			http.Redirect(w, r, "/api/workflows/by-key/moved", http.StatusTemporaryRedirect)
			return
		}
		_, _ = w.Write([]byte(putWorkflowJSON))
	}))
	t.Cleanup(srv.Close)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})

	got, err := client.PutWorkflowByKey(context.Background(), "acme", keeperhub.WorkflowInput{Name: "Alerts"})

	require.NoError(t, err)
	assert.True(t, got.Changed)
	assert.Equal(t, int32(2), calls.Load())
}

func TestDeleteWorkflowByKey(t *testing.T) {
	client, rec := fakeWorkflowAPI(t, http.StatusNoContent, nil, "")
	ctx := context.Background()

	require.NoError(t, client.DeleteWorkflowByKey(ctx, "acme/prod", false))
	assert.Equal(t, "DELETE /api/workflows/by-key/acme/prod", rec.last(t).line())

	require.NoError(t, client.DeleteWorkflowByKey(ctx, "acme/prod", true))
	assert.Equal(t, "DELETE /api/workflows/by-key/acme/prod?purgeHistory=true", rec.last(t).line())
}

func TestDeleteWorkflowByKey_NotFound(t *testing.T) {
	client, _ := fakeWorkflowAPI(t, http.StatusNotFound, nil, `{"error":"NOT_FOUND"}`)

	assert.True(t, keeperhub.IsNotFound(client.DeleteWorkflowByKey(context.Background(), "acme", false)))
}

func TestUpdateWorkflow(t *testing.T) {
	tests := []struct {
		name  string
		patch keeperhub.WorkflowPatch
		want  map[string]any
	}{
		{"nothing", keeperhub.WorkflowPatch{}, map[string]any{}},
		{"set key", keeperhub.WorkflowPatch{Key: keeperhub.Set("acme/prod")}, map[string]any{"key": "acme/prod"}},
		{"clear key", keeperhub.WorkflowPatch{Key: keeperhub.Null[string]()}, map[string]any{"key": nil}},
		{
			"fields",
			keeperhub.WorkflowPatch{
				Name:        ptr("Alerts"),
				Description: keeperhub.Null[string](),
				Enabled:     ptr(false),
				ProjectID:   keeperhub.Set("p2"),
				TagID:       keeperhub.Null[string](),
				Nodes:       json.RawMessage(`[]`),
				Edges:       json.RawMessage(`[]`),
			},
			map[string]any{
				"name": "Alerts", "description": nil, "enabled": false, "projectId": "p2", "tagId": nil,
				"nodes": []any{}, "edges": []any{},
			},
		},
		{
			"list",
			keeperhub.WorkflowPatch{
				IsListed:         ptr(true),
				ListedSlug:       keeperhub.Set("acme-balance"),
				PriceUSDCPerCall: keeperhub.Set("0.05"),
				InputSchema:      json.RawMessage(`{"type":"object"}`),
			},
			map[string]any{
				"isListed": true, "listedSlug": "acme-balance", "priceUsdcPerCall": "0.05",
				"inputSchema": map[string]any{"type": "object"},
			},
		},
		{
			"unlist and clear the price",
			keeperhub.WorkflowPatch{IsListed: ptr(false), PriceUSDCPerCall: keeperhub.Null[string]()},
			map[string]any{"isListed": false, "priceUsdcPerCall": nil},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, rec := fakeWorkflowAPI(t, http.StatusOK, nil, workflowJSON)

			got, err := client.UpdateWorkflow(context.Background(), "w1", tc.patch, keeperhub.WithIfMatch(`"e1"`))
			require.NoError(t, err)

			req := rec.last(t)
			assert.Equal(t, "PATCH /api/workflows/w1", req.line())
			assert.Equal(t, `"e1"`, req.header.Get("If-Match"))
			assert.Equal(t, tc.want, req.json(t))
			assert.Equal(t, wantWorkflow, compactWorkflow(t, *got))
		})
	}
}

func TestUpdateWorkflow_PreconditionFailed(t *testing.T) {
	client, _ := fakeWorkflowAPI(t, http.StatusPreconditionFailed, nil, `{"error":"PRECONDITION_FAILED","currentEtag":"\"e3\""}`)

	_, err := client.UpdateWorkflow(context.Background(), "w1", keeperhub.WorkflowPatch{Key: keeperhub.Set("acme")}, keeperhub.WithIfMatch(`"e1"`))

	require.True(t, keeperhub.IsPreconditionFailed(err))
	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, `"e3"`, apiErr.CurrentETag())
}

func TestUpdateWorkflow_KeyConflict(t *testing.T) {
	client, _ := fakeWorkflowAPI(t, http.StatusConflict, nil, `{"error":"KEY_CONFLICT"}`)

	_, err := client.UpdateWorkflow(context.Background(), "w1", keeperhub.WorkflowPatch{Key: keeperhub.Set("acme")})

	assert.True(t, keeperhub.IsKeyConflict(err))
}

func TestUpdateWorkflow_NonCanonicalDefinition(t *testing.T) {
	client, _ := fakeWorkflowAPI(t, http.StatusUnprocessableEntity, nil,
		`{"error":"NON_CANONICAL_DEFINITION","issues":[{"path":"nodes[0].data.status","code":"UI_STATE","message":"drop it"}]}`)

	_, err := client.UpdateWorkflow(context.Background(), "w1", keeperhub.WorkflowPatch{Nodes: json.RawMessage(`[]`)})

	require.True(t, keeperhub.IsNonCanonicalDefinition(err))
	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Len(t, apiErr.DefinitionIssues(), 1)
}

func TestListWorkflows(t *testing.T) {
	tests := []struct {
		filter keeperhub.WorkflowFilter
		line   string
	}{
		{keeperhub.WorkflowFilter{}, "GET /api/workflows"},
		{keeperhub.WorkflowFilter{Key: "acme/prod"}, "GET /api/workflows?key=acme%2Fprod"},
		{keeperhub.WorkflowFilter{KeyPrefix: "acme/"}, "GET /api/workflows?keyPrefix=acme%2F"},
		{keeperhub.WorkflowFilter{Key: "a&b", KeyPrefix: "a b"}, "GET /api/workflows?key=a%26b&keyPrefix=a+b"},
	}
	for _, tc := range tests {
		t.Run(tc.line, func(t *testing.T) {
			client, rec := fakeWorkflowAPI(t, http.StatusOK, nil, "["+workflowJSON+"]")

			got, err := client.ListWorkflows(context.Background(), tc.filter)
			require.NoError(t, err)

			assert.Equal(t, tc.line, rec.last(t).line())
			require.Len(t, got, 1)
			assert.Equal(t, wantWorkflow, compactWorkflow(t, got[0]))
		})
	}
}

func TestListWorkflows_Error(t *testing.T) {
	client, _ := fakeWorkflowAPI(t, http.StatusUnauthorized, nil, `{"error":"Unauthorized"}`)

	_, err := client.ListWorkflows(context.Background(), keeperhub.WorkflowFilter{})

	assert.True(t, keeperhub.IsUnauthorized(err))
}

func TestCanonicalizeWorkflow(t *testing.T) {
	client, rec := fakeWorkflowAPI(t, http.StatusOK, nil, `{"valid":false,
		"canonical":{"nodes":[{"id":"t1"}],"edges":[]},"contentHash":"abc",
		"issues":[{"path":"nodes[0].type","code":"MISSING_FIELD","message":"type is required"}],
		"warnings":[{"path":"nodes[0]","code":"DEPRECATED_ACTION","message":"old","sunset":"2027-01-01"}]}`)

	got, err := client.CanonicalizeWorkflow(context.Background(), keeperhub.CanonicalizeInput{
		Nodes: json.RawMessage(`[{"id":"t1","position":{"x":1}}]`),
		Edges: json.RawMessage(`[]`),
		Key:   ptr("acme"),
	})
	require.NoError(t, err)

	req := rec.last(t)
	assert.Equal(t, "POST /api/workflows/canonicalize", req.line())
	assert.Equal(t, map[string]any{
		"nodes": []any{map[string]any{"id": "t1", "position": map[string]any{"x": float64(1)}}},
		"edges": []any{}, "key": "acme",
	}, req.json(t), "an unset enabled is left out")
	assert.False(t, got.Valid)
	assert.Equal(t, "abc", got.ContentHash)
	assert.JSONEq(t, `[{"id":"t1"}]`, string(got.Canonical.Nodes))
	assert.Equal(t, []keeperhub.DefinitionIssue{{Path: "nodes[0].type", Code: "MISSING_FIELD", Message: "type is required"}}, got.Issues)
	assert.Equal(t, []keeperhub.DefinitionWarning{{Path: "nodes[0]", Code: "DEPRECATED_ACTION", Message: "old", Sunset: ptr("2027-01-01")}}, got.Warnings)
}

func TestCanonicalizeWorkflow_IsRetriedAfterAServerError(t *testing.T) {
	srv, calls := statusServer(t, http.StatusServiceUnavailable, "", 1)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	_, err := client.CanonicalizeWorkflow(context.Background(), keeperhub.CanonicalizeInput{Nodes: json.RawMessage(`[]`), Edges: json.RawMessage(`[]`)})

	require.NoError(t, err)
	assert.Equal(t, int32(2), calls.Load(), "canonicalize never writes, so it is sent again")
}

func TestCanonicalizeWorkflow_Error(t *testing.T) {
	client, _ := fakeWorkflowAPI(t, http.StatusBadRequest, nil, `{"error":"invalid_input","detail":"nodes must be an array"}`)

	_, err := client.CanonicalizeWorkflow(context.Background(), keeperhub.CanonicalizeInput{})

	requireAPIError(t, err, http.StatusBadRequest, "invalid_input: nodes must be an array")
}

func TestNullable_MarshalJSON(t *testing.T) {
	tests := []struct {
		name  string
		value keeperhub.Nullable[string]
		want  string
	}{
		{"unset", keeperhub.Nullable[string]{}, `null`},
		{"null", keeperhub.Null[string](), `null`},
		{"empty string", keeperhub.Set(""), `""`},
		{"value", keeperhub.Set("acme"), `"acme"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.Marshal(tc.value)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(got))
		})
	}

	withoutOmitzero, err := json.Marshal(struct{ Key keeperhub.Nullable[string] }{})
	require.NoError(t, err)
	assert.JSONEq(t, `{"Key":null}`, string(withoutOmitzero), "an unset field outside omitzero never sends a zero value")

	patch, err := json.Marshal(keeperhub.WorkflowPatch{})
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(patch), "unset fields are left out of a patch")
}

func TestWorkflowMethods_ETagHeaderFillsAMissingMetaETag(t *testing.T) {
	const body = `{"name":"Alerts","nodes":[],"edges":[],"meta":{"id":"w1"},"changed":true}`
	calls := map[string]func(*keeperhub.Client) (*keeperhub.Workflow, error){
		"GetWorkflow": func(c *keeperhub.Client) (*keeperhub.Workflow, error) {
			return c.GetWorkflow(context.Background(), "w1")
		},
		"GetWorkflowByKey": func(c *keeperhub.Client) (*keeperhub.Workflow, error) {
			return c.GetWorkflowByKey(context.Background(), "acme")
		},
		"UpdateWorkflow": func(c *keeperhub.Client) (*keeperhub.Workflow, error) {
			return c.UpdateWorkflow(context.Background(), "w1", keeperhub.WorkflowPatch{Name: ptr("Alerts")})
		},
		"PutWorkflowByKey": func(c *keeperhub.Client) (*keeperhub.Workflow, error) {
			got, err := c.PutWorkflowByKey(context.Background(), "acme", keeperhub.WorkflowInput{Name: "Alerts"})
			if err != nil {
				return nil, err
			}
			return &got.Workflow, nil
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			client, _ := fakeWorkflowAPI(t, http.StatusOK, http.Header{"Etag": {`"from-header"`}}, body)

			got, err := call(client)
			require.NoError(t, err)

			assert.Equal(t, `"from-header"`, got.Meta.ETag)
		})
	}
}
