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

const currentUserFields = `"id":"u1","name":"Ada","email":"ada@example.com","image":null,"isAnonymous":false,"providerId":"credential","walletAddress":"0x00000000000000000000000000000000000000aa"`

var wantCurrentUser = keeperhub.CurrentUser{
	ID:            "u1",
	Name:          ptr("Ada"),
	Email:         ptr("ada@example.com"),
	ProviderID:    ptr("credential"),
	WalletAddress: ptr("0x00000000000000000000000000000000000000aa"),
}

func TestGetCurrentUser(t *testing.T) {
	withOrg := wantCurrentUser
	withOrg.OrganizationID = ptr("o1")
	tests := []struct {
		name string
		body string
		want keeperhub.CurrentUser
	}{
		{"organization present", `{` + currentUserFields + `,"organizationId":"o1"}`, withOrg},
		{"organization null", `{` + currentUserFields + `,"organizationId":null}`, wantCurrentUser},
		{"organization absent", `{` + currentUserFields + `}`, wantCurrentUser},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, rec := fakeAPI(t, http.StatusOK, tc.body)

			got, err := client.GetCurrentUser(context.Background())
			require.NoError(t, err)

			assert.Equal(t, "GET /api/user", rec.last(t).line())
			assert.Equal(t, &tc.want, got)
		})
	}
}

func TestGetCurrentUser_Unauthorized(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusUnauthorized, `{"error":"Invalid API key"}`)

	got, err := client.GetCurrentUser(context.Background())

	assert.Nil(t, got)
	require.True(t, keeperhub.IsUnauthorized(err))
	requireAPIError(t, err, http.StatusUnauthorized, "Invalid API key")
}

func TestGetCurrentUser_IsRetriedAfterAServerError(t *testing.T) {
	srv, calls := statusServer(t, http.StatusServiceUnavailable, "", 1)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	_, err := client.GetCurrentUser(context.Background())

	require.NoError(t, err)
	assert.Equal(t, int32(2), calls.Load(), "a read is safe to send again")
}
