package keeperhub_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	keeperhub "github.com/keeperhub/keeperhub-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeAPI answers every request with status and body and records the request.
// The handler never asserts; tests read the recorder afterwards.
func fakeAPI(t *testing.T, status int, body string) (*keeperhub.Client, *capture) {
	t.Helper()
	rec := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return newClient(t, keeperhub.ClientOptions{Host: srv.URL}), rec
}

// requireAPIError asserts err is an *APIError with status and message.
func requireAPIError(t *testing.T, err error, status int, message string) {
	t.Helper()
	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, status, apiErr.StatusCode)
	assert.Equal(t, message, apiErr.Message)
}

const projectRowJSON = `{"id":"p1","name":"Ops","description":null,"color":"#123456","organizationId":"o1","userId":"u1","createdAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-02T00:00:00.000Z"}`

const projectItemJSON = `{"id":"p1","name":"Ops","description":null,"color":"#123456","organizationId":"o1","userId":"u1","createdAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-02T00:00:00.000Z","workflowCount":3,"createdByName":"Ada","createdByEmail":null,"createdByRole":"owner"}`

var wantProject = keeperhub.Project{
	ID:             "p1",
	Name:           "Ops",
	Color:          ptr("#123456"),
	OrganizationID: "o1",
	UserID:         "u1",
	CreatedAt:      "2026-01-01T00:00:00.000Z",
	UpdatedAt:      "2026-01-02T00:00:00.000Z",
}

var wantProjectItem = keeperhub.ProjectDetail{
	Project:       wantProject,
	WorkflowCount: 3,
	CreatedByName: ptr("Ada"),
	CreatedByRole: ptr("owner"),
}

func TestListProjects(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, "["+projectItemJSON+"]")

	got, err := client.ListProjects(context.Background())
	require.NoError(t, err)

	assert.Equal(t, "GET /api/projects", rec.last(t).line())
	assert.Equal(t, []keeperhub.ProjectDetail{wantProjectItem}, got)
}

func TestGetProject(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, projectItemJSON)

	got, err := client.GetProject(context.Background(), "p 1")
	require.NoError(t, err)

	assert.Equal(t, "GET /api/projects/p%201", rec.last(t).line())
	assert.Equal(t, &wantProjectItem, got)
}

func TestCreateProject(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusCreated, projectRowJSON)

	got, err := client.CreateProject(context.Background(), keeperhub.ProjectInput{Name: ptr("Ops"), Description: ptr("")})
	require.NoError(t, err)

	assert.Equal(t, "POST /api/projects", rec.last(t).line())
	assert.Equal(t, map[string]any{"name": "Ops", "description": ""}, rec.last(t).json(t))
	assert.Equal(t, &wantProject, got)
}

func TestUpdateProject(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, projectRowJSON)

	got, err := client.UpdateProject(context.Background(), "p1", keeperhub.ProjectInput{Color: ptr("#123456")})
	require.NoError(t, err)

	assert.Equal(t, "PATCH /api/projects/p1", rec.last(t).line())
	assert.Equal(t, map[string]any{"color": "#123456"}, rec.last(t).json(t))
	assert.Equal(t, &wantProject, got)
}

func TestDeleteProject(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, `{"success":true}`)

	require.NoError(t, client.DeleteProject(context.Background(), "p1"))
	assert.Equal(t, "DELETE /api/projects/p1", rec.last(t).line())
}

func TestProjectErrors(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusNotFound, `{"error":"Project not found"}`)
	ctx := context.Background()

	_, err := client.ListProjects(ctx)
	requireAPIError(t, err, http.StatusNotFound, "Project not found")
	_, err = client.GetProject(ctx, "p1")
	requireAPIError(t, err, http.StatusNotFound, "Project not found")
	_, err = client.CreateProject(ctx, keeperhub.ProjectInput{})
	requireAPIError(t, err, http.StatusNotFound, "Project not found")
	_, err = client.UpdateProject(ctx, "p1", keeperhub.ProjectInput{})
	requireAPIError(t, err, http.StatusNotFound, "Project not found")
	requireAPIError(t, client.DeleteProject(ctx, "p1"), http.StatusNotFound, "Project not found")
}

const tagRowJSON = `{"id":"t1","name":"prod","color":"#ff0000","organizationId":"o1","userId":"u1","createdAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-02T00:00:00.000Z"}`

const tagItemJSON = `{"id":"t1","name":"prod","color":"#ff0000","organizationId":"o1","userId":"u1","createdAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-02T00:00:00.000Z","workflowCount":2,"createdByName":null,"createdByEmail":"ada@example.com","createdByRole":"admin"}`

var wantTag = keeperhub.Tag{
	ID:             "t1",
	Name:           "prod",
	Color:          "#ff0000",
	OrganizationID: "o1",
	UserID:         "u1",
	CreatedAt:      "2026-01-01T00:00:00.000Z",
	UpdatedAt:      "2026-01-02T00:00:00.000Z",
}

var wantTagItem = keeperhub.TagDetail{
	Tag:            wantTag,
	WorkflowCount:  2,
	CreatedByEmail: ptr("ada@example.com"),
	CreatedByRole:  ptr("admin"),
}

func TestListTags(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, "["+tagItemJSON+"]")

	got, err := client.ListTags(context.Background())
	require.NoError(t, err)

	assert.Equal(t, "GET /api/tags", rec.last(t).line())
	assert.Equal(t, []keeperhub.TagDetail{wantTagItem}, got)
}

func TestGetTag(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, tagItemJSON)

	got, err := client.GetTag(context.Background(), "t1")
	require.NoError(t, err)

	assert.Equal(t, "GET /api/tags/t1", rec.last(t).line())
	assert.Equal(t, &wantTagItem, got)
}

func TestCreateTag(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusCreated, tagRowJSON)

	got, err := client.CreateTag(context.Background(), keeperhub.TagInput{Name: ptr("prod")})
	require.NoError(t, err)

	assert.Equal(t, "POST /api/tags", rec.last(t).line())
	assert.Equal(t, map[string]any{"name": "prod"}, rec.last(t).json(t))
	assert.Equal(t, &wantTag, got)
}

func TestUpdateTag(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, tagRowJSON)

	got, err := client.UpdateTag(context.Background(), "t1", keeperhub.TagInput{Name: ptr("prod"), Color: ptr("#ff0000")})
	require.NoError(t, err)

	assert.Equal(t, "PATCH /api/tags/t1", rec.last(t).line())
	assert.Equal(t, map[string]any{"name": "prod", "color": "#ff0000"}, rec.last(t).json(t))
	assert.Equal(t, &wantTag, got)
}

func TestDeleteTag(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, `{"success":true}`)

	require.NoError(t, client.DeleteTag(context.Background(), "t1"))
	assert.Equal(t, "DELETE /api/tags/t1", rec.last(t).line())
}

func TestTagErrors(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusBadRequest, `{"error":"Color cannot be empty"}`)
	ctx := context.Background()

	_, err := client.ListTags(ctx)
	requireAPIError(t, err, http.StatusBadRequest, "Color cannot be empty")
	_, err = client.GetTag(ctx, "t1")
	requireAPIError(t, err, http.StatusBadRequest, "Color cannot be empty")
	_, err = client.CreateTag(ctx, keeperhub.TagInput{})
	requireAPIError(t, err, http.StatusBadRequest, "Color cannot be empty")
	_, err = client.UpdateTag(ctx, "t1", keeperhub.TagInput{Color: ptr("")})
	requireAPIError(t, err, http.StatusBadRequest, "Color cannot be empty")
	requireAPIError(t, client.DeleteTag(ctx, "t1"), http.StatusBadRequest, "Color cannot be empty")
}

const failureAlertsJSON = `{
	"workflowId": "w1", "organizationId": "o1", "applies": true, "triggerType": "schedule",
	"enabled": true, "canManage": true, "version": 4,
	"org": {"threshold": 3},
	"override": {
		"threshold": 5, "timeLimitMinutes": null, "recipientUserIds": ["u1"],
		"customChannels": true,
		"channels": [{"id": "c1", "kind": "slack", "integrationId": "i1", "destination": "#alerts", "role": "always", "connectionName": "Slack", "stoppedAt": null}],
		"pausedUntil": null, "pauseUntilSuccess": false, "pauseReason": null,
		"pausedBy": null, "pausedByAccount": null, "disableWorkflow": true
	},
	"effective": {"threshold": 5}
}`

var wantFailureAlerts = keeperhub.FailureAlerts{
	WorkflowID: "w1",
	Applies:    true,
	CanManage:  true,
	Version:    4,
	Override: keeperhub.FailureAlertOverride{
		Threshold:        ptr(5),
		RecipientUserIDs: []string{"u1"},
		CustomChannels:   true,
		Channels: []keeperhub.FailureAlertChannel{
			{ID: "c1", Kind: "slack", IntegrationID: "i1", Destination: "#alerts", Role: "always"},
		},
		DisableWorkflow: true,
	},
}

func TestGetFailureAlerts(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, failureAlertsJSON)

	got, err := client.GetFailureAlerts(context.Background(), "w1")
	require.NoError(t, err)

	assert.Equal(t, "GET /api/workflows/w1/failure-alerts", rec.last(t).line())
	assert.Equal(t, &wantFailureAlerts, got)
}

func TestUpdateFailureAlerts(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, failureAlertsJSON)

	got, err := client.UpdateFailureAlerts(context.Background(), "w1", keeperhub.FailureAlertsInput{
		Version:          3,
		Threshold:        ptr(5),
		TimeLimitMinutes: ptr(0),
		RecipientUserIDs: []string{"u1"},
		CustomChannels:   true,
		Channels:         []keeperhub.FailureAlertChannel{{IntegrationID: "i1", Destination: "#alerts", Role: "always"}},
		DisableWorkflow:  true,
	})
	require.NoError(t, err)

	assert.Equal(t, "PUT /api/workflows/w1/failure-alerts", rec.last(t).line())
	assert.Equal(t, map[string]any{
		"version":           float64(3),
		"threshold":         float64(5),
		"timeLimitMinutes":  float64(0),
		"recipientUserIds":  []any{"u1"},
		"customChannels":    true,
		"channels":          []any{map[string]any{"integrationId": "i1", "destination": "#alerts", "role": "always"}},
		"pauseUntilSuccess": false,
		"disableWorkflow":   true,
	}, rec.last(t).json(t))
	assert.Equal(t, &wantFailureAlerts, got)
}

func TestUpdateFailureAlerts_EmptyOverrideFollowsOrganization(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, failureAlertsJSON)

	_, err := client.UpdateFailureAlerts(context.Background(), "w1", keeperhub.FailureAlertsInput{Version: 4})
	require.NoError(t, err)

	assert.Equal(t, map[string]any{
		"version":           float64(4),
		"threshold":         nil,
		"timeLimitMinutes":  nil,
		"recipientUserIds":  nil,
		"customChannels":    false,
		"pauseUntilSuccess": false,
		"disableWorkflow":   false,
	}, rec.last(t).json(t), "nil channels are left out of the request")
}

func TestFailureAlerts_FollowingOrganizationRecipientsRoundTripAsNull(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, `{"workflowId":"w1","version":2,"override":{"recipientUserIds":null,"channels":[]}}`)

	got, err := client.GetFailureAlerts(context.Background(), "w1")
	require.NoError(t, err)
	require.Nil(t, got.Override.RecipientUserIDs)

	_, err = client.UpdateFailureAlerts(context.Background(), "w1", keeperhub.FailureAlertsInput{
		Version:          got.Version,
		RecipientUserIDs: got.Override.RecipientUserIDs,
	})
	require.NoError(t, err)

	body := rec.last(t).json(t)
	assert.Contains(t, body, "recipientUserIds")
	assert.Nil(t, body["recipientUserIds"], "a workflow that follows the organization must keep following it")
}

func TestFailureAlertErrors(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusConflict, `{"error":"Someone else saved these settings. Reload to see them."}`)
	ctx := context.Background()

	_, err := client.GetFailureAlerts(ctx, "w1")
	requireAPIError(t, err, http.StatusConflict, "Someone else saved these settings. Reload to see them.")
	_, err = client.UpdateFailureAlerts(ctx, "w1", keeperhub.FailureAlertsInput{Version: 1})
	requireAPIError(t, err, http.StatusConflict, "Someone else saved these settings. Reload to see them.")
}

func TestListChains(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, `[{"id":"c1","chainId":8453,"name":"Base","symbol":"ETH","chainType":"evm","explorerUrl":null,"isTestnet":false,"isEnabled":true,"usePrivateMempoolRpc":false}]`)

	got, err := client.ListChains(context.Background())
	require.NoError(t, err)

	assert.Equal(t, "GET /api/chains", rec.last(t).line())
	assert.Equal(t, []keeperhub.Chain{{ID: "c1", ChainID: 8453, Name: "Base", Symbol: "ETH", ChainType: "evm", IsEnabled: true}}, got)
}

const actionSchemaJSON = `{"actionType":"web3.read-contract","label":"Read Contract","description":"Read a view function","category":"web3","integration":"web3","requiresCredentials":false,"requiredFields":{"contractAddress":"string - Address"},"optionalFields":{},"outputFields":{"result":"unknown - Return value"},"requiredPlan":null,"featureEnabled":true,"protocolDirectExecution":false}`

var wantActionSchema = keeperhub.ActionSchema{
	ActionType:     "web3.read-contract",
	Label:          "Read Contract",
	Description:    "Read a view function",
	Category:       "web3",
	Integration:    "web3",
	RequiredFields: map[string]string{"contractAddress": "string - Address"},
	OptionalFields: map[string]string{},
	OutputFields:   map[string]string{"result": "unknown - Return value"},
}

func TestListActionSchemas(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, `{"version":"1.0.0","actions":{"web3.read-contract":`+actionSchemaJSON+`},"triggers":{},"chains":[],"platform":{}}`)

	got, err := client.ListActionSchemas(context.Background())
	require.NoError(t, err)

	assert.Equal(t, "GET /api/action-schemas?includeChains=false", rec.last(t).line())
	assert.Equal(t, map[string]keeperhub.ActionSchema{"web3.read-contract": wantActionSchema}, got)
}

func TestGetActionSchema(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, actionSchemaJSON)

	got, err := client.GetActionSchema(context.Background(), "web3.read-contract")
	require.NoError(t, err)

	assert.Equal(t, "GET /api/action-schemas/web3.read-contract", rec.last(t).line())
	assert.Equal(t, &wantActionSchema, got)
}

func TestListIntegrations(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, `[{"id":"i1","name":"Main wallet","type":"web3","isManaged":true,"address":"0xAbC","createdAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-01T00:00:00.000Z"}]`)

	got, err := client.ListIntegrations(context.Background(), "web3")
	require.NoError(t, err)

	assert.Equal(t, "GET /api/integrations?type=web3", rec.last(t).line())
	assert.Equal(t, []keeperhub.Integration{{
		ID:        "i1",
		Name:      "Main wallet",
		Type:      "web3",
		IsManaged: true,
		Address:   ptr("0xAbC"),
		CreatedAt: "2026-01-01T00:00:00.000Z",
		UpdatedAt: "2026-01-01T00:00:00.000Z",
	}}, got)
}

func TestListIntegrations_NoFilter(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, `[]`)

	got, err := client.ListIntegrations(context.Background(), "")
	require.NoError(t, err)

	assert.Equal(t, "GET /api/integrations", rec.last(t).line())
	assert.Empty(t, got)
}

func TestCatalogueErrors(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusUnauthorized, `{"error":"UNAUTHORIZED","detail":"Invalid API key","hint":"Provide a valid key"}`)
	ctx := context.Background()
	const message = "UNAUTHORIZED: Invalid API key"

	_, err := client.ListChains(ctx)
	requireAPIError(t, err, http.StatusUnauthorized, message)
	_, err = client.ListActionSchemas(ctx)
	requireAPIError(t, err, http.StatusUnauthorized, message)
	_, err = client.GetActionSchema(ctx, "web3.read-contract")
	requireAPIError(t, err, http.StatusUnauthorized, message)
	_, err = client.ListIntegrations(ctx, "web3")
	requireAPIError(t, err, http.StatusUnauthorized, message)
}

func TestTypedMethodsRejectUnsafeIDs(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, `{}`)
	ctx := context.Background()
	calls := map[string]func(id string) error{
		"GetProject": func(id string) error { _, err := client.GetProject(ctx, id); return err },
		"UpdateProject": func(id string) error {
			_, err := client.UpdateProject(ctx, id, keeperhub.ProjectInput{})
			return err
		},
		"DeleteProject":    func(id string) error { return client.DeleteProject(ctx, id) },
		"GetTag":           func(id string) error { _, err := client.GetTag(ctx, id); return err },
		"UpdateTag":        func(id string) error { _, err := client.UpdateTag(ctx, id, keeperhub.TagInput{}); return err },
		"DeleteTag":        func(id string) error { return client.DeleteTag(ctx, id) },
		"GetFailureAlerts": func(id string) error { _, err := client.GetFailureAlerts(ctx, id); return err },
		"UpdateFailureAlerts": func(id string) error {
			_, err := client.UpdateFailureAlerts(ctx, id, keeperhub.FailureAlertsInput{})
			return err
		},
		"GetActionSchema": func(id string) error { _, err := client.GetActionSchema(ctx, id); return err },
		"GetIntegration":  func(id string) error { _, err := client.GetIntegration(ctx, id); return err },
		"UpdateIntegration": func(id string) error {
			_, err := client.UpdateIntegration(ctx, id, keeperhub.IntegrationPatch{})
			return err
		},
		"DeleteIntegration":   func(id string) error { return client.DeleteIntegration(ctx, id) },
		"GetOrgFailureAlerts": func(id string) error { _, err := client.GetOrgFailureAlerts(ctx, id); return err },
		"UpdateOrgFailureAlerts": func(id string) error {
			_, err := client.UpdateOrgFailureAlerts(ctx, id, keeperhub.OrgFailureAlertsInput{})
			return err
		},
		"GetAddressBookEntry": func(id string) error { _, err := client.GetAddressBookEntry(ctx, id); return err },
		"UpdateAddressBookEntry": func(id string) error {
			_, err := client.UpdateAddressBookEntry(ctx, id, keeperhub.AddressBookInput{})
			return err
		},
		"DeleteAddressBookEntry": func(id string) error { return client.DeleteAddressBookEntry(ctx, id) },
	}

	for name, call := range calls {
		for _, id := range []string{"", ".", ".."} {
			t.Run(name+"/"+id, func(t *testing.T) {
				require.ErrorIs(t, call(id), keeperhub.ErrInvalidID)
			})
		}
	}
	assert.Equal(t, 0, rec.count(), "no request is built from an unsafe id")
}

func TestTypedMethodsEscapeIDs(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, projectItemJSON)

	_, err := client.GetProject(context.Background(), "../workflows")
	require.NoError(t, err)

	assert.Equal(t, "GET /api/projects/..%2Fworkflows", rec.last(t).line())
}

func TestGetProject_EmptyBodyIsAnError(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusOK, "")

	got, err := client.GetProject(context.Background(), "p1")

	assert.Nil(t, got, "an empty 200 must not become a project with no id")
	var decodeErr *keeperhub.DecodeError
	require.ErrorAs(t, err, &decodeErr)
}

func TestDeleteProject_EmptyBodyIsFine(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusOK, "")

	require.NoError(t, client.DeleteProject(context.Background(), "p1"))
}

func TestUpdateFailureAlerts_ChannelsNilKeepsAndEmptyClears(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, failureAlertsJSON)
	ctx := context.Background()

	_, err := client.UpdateFailureAlerts(ctx, "w1", keeperhub.FailureAlertsInput{Version: 4, CustomChannels: true})
	require.NoError(t, err)
	assert.NotContains(t, rec.last(t).json(t), "channels", "nil channels leave the workflow's own channels as they are")

	_, err = client.UpdateFailureAlerts(ctx, "w1", keeperhub.FailureAlertsInput{Version: 4, CustomChannels: true, Channels: []keeperhub.FailureAlertChannel{}})
	require.NoError(t, err)
	assert.Equal(t, []any{}, rec.last(t).json(t)["channels"], "an empty list clears them")
}

// metaServer answers with status, body and the metadata headers a response can carry.
func metaServer(t *testing.T, status int, body string, requestIDHeader string) *keeperhub.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("ETag", `"v3"`)
		h.Set("Deprecation", "@1767225600")
		h.Set("Sunset", "Wed, 01 Jul 2026 00:00:00 GMT")
		h.Add("Link", `</api/v2/projects>; rel="successor-version"`)
		h.Add("Link", `</docs/projects>; rel="deprecation"`)
		h.Add("Warning", `299 - "deprecated"`)
		if requestIDHeader != "" {
			h.Set("X-Request-Id", requestIDHeader)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return newClient(t, keeperhub.ClientOptions{Host: srv.URL})
}

func TestWithResponseMeta_OnSuccess(t *testing.T) {
	client := metaServer(t, http.StatusOK, projectItemJSON, "req_ok")
	var meta keeperhub.ResponseMeta

	_, err := client.GetProject(context.Background(), "p1", keeperhub.WithResponseMeta(&meta))
	require.NoError(t, err)

	assert.Equal(t, keeperhub.ResponseMeta{
		StatusCode:  http.StatusOK,
		ETag:        `"v3"`,
		Deprecation: "@1767225600",
		Sunset:      "Wed, 01 Jul 2026 00:00:00 GMT",
		Links:       []string{`</api/v2/projects>; rel="successor-version"`, `</docs/projects>; rel="deprecation"`},
		Warnings:    []string{`299 - "deprecated"`},
		RequestID:   "req_ok",
	}, meta)
}

func TestWithResponseMeta_OnAPIError(t *testing.T) {
	client := metaServer(t, http.StatusNotFound, `{"error":"Project not found","request_id":"req_body"}`, "")
	var meta keeperhub.ResponseMeta

	err := client.DeleteProject(context.Background(), "p1", keeperhub.WithResponseMeta(&meta))

	require.True(t, keeperhub.IsNotFound(err))
	assert.Equal(t, http.StatusNotFound, meta.StatusCode)
	assert.Equal(t, `"v3"`, meta.ETag)
	assert.Equal(t, "req_body", meta.RequestID, "the error body's request_id fills in when the header is absent")
}

func TestTypedMethodsPassRequestOptions(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, tagRowJSON)
	ctx := context.Background()

	_, err := client.UpdateTag(ctx, "t1", keeperhub.TagInput{Name: ptr("prod")}, keeperhub.WithHeader("If-Match", `"v1"`))
	require.NoError(t, err)
	assert.Equal(t, `"v1"`, rec.last(t).header.Get("If-Match"))

	_, err = client.ListChains(ctx, keeperhub.WithHeader("X-Trace", "t"))
	require.Error(t, err, "a tag body is not a chain list")
	assert.Equal(t, "t", rec.last(t).header.Get("X-Trace"))
}
