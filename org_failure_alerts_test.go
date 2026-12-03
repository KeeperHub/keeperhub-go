package keeperhub_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	keeperhub "github.com/keeperhub/keeperhub-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const orgFailureAlertsJSON = `{
	"enabled": true, "isDefault": false, "threshold": 3, "timeLimitMinutes": 360,
	"remindDaily": true, "notifyRecovery": false,
	"recipientUserIds": ["u1"], "recipientsAreDefault": true,
	"members": [{"userId": "u1", "role": "owner", "email": "ada@example.com", "name": "Ada", "reachable": true}],
	"channels": [{"id": "c1", "kind": "slack", "integrationId": "i1", "connectionName": "Ops Slack", "destination": "#alerts", "role": "always", "stoppedAt": null, "connectionMissing": false}],
	"connections": [{"id": "i1", "name": "Ops Slack", "kind": "slack"}],
	"unsharedConnections": [], "emailUsage": null, "customWorkflows": [], "failingNow": [],
	"lastAlertDeliveredAt": null, "version": 7, "pause": null, "alertsPausedWorkflows": [],
	"unreachable": false, "canManage": true, "viewerUserId": "u1"
}`

var wantOrgFailureAlerts = keeperhub.OrgFailureAlerts{
	Threshold:            3,
	TimeLimitMinutes:     ptr(360),
	RemindDaily:          true,
	RecipientUserIDs:     []string{"u1"},
	RecipientsAreDefault: true,
	Channels: []keeperhub.FailureAlertChannel{
		{ID: "c1", Kind: "slack", IntegrationID: "i1", Destination: "#alerts", Role: "always"},
	},
	Members:     []keeperhub.FailureAlertMember{{UserID: "u1", Role: "owner", Email: ptr("ada@example.com"), Name: ptr("Ada"), Reachable: true}},
	Connections: []keeperhub.FailureAlertConnection{{ID: "i1", Name: "Ops Slack", Kind: "slack"}},
	CanManage:   true,
	Version:     7,
}

func TestGetOrgFailureAlerts(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, orgFailureAlertsJSON)

	got, err := client.GetOrgFailureAlerts(context.Background(), "o1")
	require.NoError(t, err)

	assert.Equal(t, "GET /api/organizations/o1/failure-alerts", rec.last(t).line())
	assert.Equal(t, &wantOrgFailureAlerts, got)
}

func TestUpdateOrgFailureAlerts(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, orgFailureAlertsJSON)

	got, err := client.UpdateOrgFailureAlerts(context.Background(), "o1", keeperhub.OrgFailureAlertsInput{
		Version:          6,
		Threshold:        3,
		TimeLimitMinutes: ptr(360),
		RemindDaily:      ptr(true),
		NotifyRecovery:   ptr(false),
		RecipientUserIDs: []string{"u1"},
		Channels:         []keeperhub.FailureAlertChannel{{IntegrationID: "i1", Destination: "#alerts", Role: "always"}},
	})
	require.NoError(t, err)

	assert.Equal(t, "PUT /api/organizations/o1/failure-alerts", rec.last(t).line())
	assert.Equal(t, map[string]any{
		"version":          float64(6),
		"threshold":        float64(3),
		"timeLimitMinutes": float64(360),
		"remindDaily":      true,
		"notifyRecovery":   false,
		"recipientUserIds": []any{"u1"},
		"channels":         []any{map[string]any{"integrationId": "i1", "destination": "#alerts", "role": "always"}},
	}, rec.last(t).json(t))
	assert.Equal(t, &wantOrgFailureAlerts, got)
}

func TestUpdateOrgFailureAlerts_UnsetFieldsKeepTheStoredValues(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, orgFailureAlertsJSON)
	ctx := context.Background()

	_, err := client.UpdateOrgFailureAlerts(ctx, "o1", keeperhub.OrgFailureAlertsInput{Version: 7, Threshold: 3, RecipientUserIDs: []string{"u1"}})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"version":          float64(7),
		"threshold":        float64(3),
		"timeLimitMinutes": nil,
		"recipientUserIds": []any{"u1"},
	}, rec.last(t).json(t), "nil channels and toggles are left out, and a nil time limit turns it off")

	_, err = client.UpdateOrgFailureAlerts(ctx, "o1", keeperhub.OrgFailureAlertsInput{Version: 7, Threshold: 3, RecipientUserIDs: []string{"u1"}, Channels: []keeperhub.FailureAlertChannel{}})
	require.NoError(t, err)
	assert.Equal(t, []any{}, rec.last(t).json(t)["channels"], "an empty list removes every channel")
}

func TestUpdateOrgFailureAlerts_StaleVersionIsAConflict(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusConflict, `{"error":"These settings were changed by someone else. Reload to see the latest, then save again."}`)

	_, err := client.UpdateOrgFailureAlerts(context.Background(), "o1", keeperhub.OrgFailureAlertsInput{Version: 6, Threshold: 3, RecipientUserIDs: []string{"u1"}})

	require.True(t, keeperhub.IsConflict(err))
	assert.False(t, keeperhub.IsPreconditionFailed(err))
}

func TestOrgFailureAlertErrors(t *testing.T) {
	ctx := context.Background()
	in := keeperhub.OrgFailureAlertsInput{Threshold: 3, RecipientUserIDs: []string{"u1"}}

	notFound, _ := fakeAPI(t, http.StatusNotFound, `{"error":"Not found"}`)
	_, err := notFound.GetOrgFailureAlerts(ctx, "o1")
	require.True(t, keeperhub.IsNotFound(err))
	_, err = notFound.UpdateOrgFailureAlerts(ctx, "o1", in)
	require.True(t, keeperhub.IsNotFound(err))

	invalid, _ := fakeAPI(t, http.StatusBadRequest, `{"error":"Choose at least one person to email."}`)
	_, err = invalid.UpdateOrgFailureAlerts(ctx, "o1", in)
	requireAPIError(t, err, http.StatusBadRequest, "Choose at least one person to email.")

	forbidden, _ := fakeAPI(t, http.StatusForbidden, `{"error":"Only owners and admins can change failure notifications."}`)
	_, err = forbidden.UpdateOrgFailureAlerts(ctx, "o1", in)
	requireAPIError(t, err, http.StatusForbidden, "Only owners and admins can change failure notifications.")
}

func TestUpdateOrgFailureAlerts_IsNotRetriedAfterAServerError(t *testing.T) {
	srv, calls := statusServer(t, http.StatusServiceUnavailable, "", 1)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	_, err := client.UpdateOrgFailureAlerts(context.Background(), "o1", keeperhub.OrgFailureAlertsInput{Version: 1, Threshold: 3})

	require.Error(t, err)
	assert.Equal(t, int32(1), calls.Load(), "a repeat after a save would fail on the version it bumped")
}
