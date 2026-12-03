package keeperhub_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	keeperhub "github.com/keeperhub/keeperhub-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const integrationDetailJSON = `{"id":"i1","name":"Ops Slack","type":"slack","config":{"channel":"#ops","threaded":true},"storedSecretKeys":["apiKey"],"createdAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-02T00:00:00.000Z"}`

var wantIntegrationDetail = keeperhub.IntegrationDetail{
	ID:               "i1",
	Name:             "Ops Slack",
	Type:             "slack",
	Config:           map[string]any{"channel": "#ops", "threaded": true},
	StoredSecretKeys: []string{"apiKey"},
	CreatedAt:        "2026-01-01T00:00:00.000Z",
	UpdatedAt:        "2026-01-02T00:00:00.000Z",
}

func TestGetIntegration(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, integrationDetailJSON)

	got, err := client.GetIntegration(context.Background(), "i 1")
	require.NoError(t, err)

	assert.Equal(t, "GET /api/integrations/i%201", rec.last(t).line())
	assert.Equal(t, &wantIntegrationDetail, got)
}

func TestGetIntegration_Web3WalletAddress(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusOK, `{"id":"i2","name":"0xAbC","type":"web3","config":{},"storedSecretKeys":[],"walletAddress":"0xAbC"}`)

	got, err := client.GetIntegration(context.Background(), "i2")
	require.NoError(t, err)

	assert.Equal(t, keeperhub.IntegrationTypeWeb3, got.Type)
	assert.Equal(t, ptr("0xAbC"), got.WalletAddress)
}

func TestCreateIntegration(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, `{"id":"i1","name":"Ops Slack","type":"slack","createdAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-01T00:00:00.000Z"}`)

	got, err := client.CreateIntegration(context.Background(), keeperhub.IntegrationInput{
		Name:         "Ops Slack",
		Type:         "slack",
		Config:       map[string]any{"channel": "#ops", "threaded": true},
		SecretConfig: map[string]string{"apiKey": "xoxb-secret"},
	})
	require.NoError(t, err)

	assert.Equal(t, "POST /api/integrations", rec.last(t).line())
	assert.Equal(t, map[string]any{
		"name":   "Ops Slack",
		"type":   "slack",
		"config": map[string]any{"channel": "#ops", "threaded": true, "apiKey": "xoxb-secret"},
	}, rec.last(t).json(t), "secrets travel in the same config object")
	assert.Equal(t, &keeperhub.Integration{
		ID:        "i1",
		Name:      "Ops Slack",
		Type:      "slack",
		CreatedAt: "2026-01-01T00:00:00.000Z",
		UpdatedAt: "2026-01-01T00:00:00.000Z",
	}, got)
}

func TestCreateIntegration_EmptyConfigIsAnObject(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, `{"id":"i1"}`)

	_, err := client.CreateIntegration(context.Background(), keeperhub.IntegrationInput{Type: "webhook"})
	require.NoError(t, err)

	assert.Equal(t, map[string]any{"type": "webhook", "config": map[string]any{}}, rec.last(t).json(t),
		"the server refuses a create without a config object")
}

func TestUpdateIntegration(t *testing.T) {
	tests := []struct {
		name  string
		patch keeperhub.IntegrationPatch
		want  map[string]any
	}{
		{"nothing", keeperhub.IntegrationPatch{}, map[string]any{}},
		{"name", keeperhub.IntegrationPatch{Name: ptr("Ops")}, map[string]any{"name": "Ops"}},
		{
			"rotate a secret and clear another",
			keeperhub.IntegrationPatch{
				Config:            map[string]any{"channel": "#ops"},
				SecretConfig:      map[string]string{"apiKey": "new"},
				ClearedConfigKeys: []string{"oauthClientSecret"},
			},
			map[string]any{
				"config":            map[string]any{"channel": "#ops", "apiKey": "new"},
				"clearedConfigKeys": []any{"oauthClientSecret"},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, rec := fakeAPI(t, http.StatusOK, integrationDetailJSON)

			got, err := client.UpdateIntegration(context.Background(), "i1", tc.patch)
			require.NoError(t, err)

			assert.Equal(t, "PUT /api/integrations/i1", rec.last(t).line())
			assert.Equal(t, tc.want, rec.last(t).json(t))
			assert.Equal(t, &wantIntegrationDetail, got)
		})
	}
}

func TestIntegrationConfigKeyInBothMapsIsRefused(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, integrationDetailJSON)
	ctx := context.Background()

	_, err := client.CreateIntegration(ctx, keeperhub.IntegrationInput{
		Type:         "slack",
		Config:       map[string]any{"apiKey": "plain"},
		SecretConfig: map[string]string{"apiKey": "secret"},
	})
	require.ErrorContains(t, err, `"apiKey" is in both Config and SecretConfig`)

	_, err = client.UpdateIntegration(ctx, "i1", keeperhub.IntegrationPatch{
		Config:       map[string]any{"apiKey": "plain"},
		SecretConfig: map[string]string{"apiKey": "secret"},
	})
	require.ErrorContains(t, err, `"apiKey" is in both Config and SecretConfig`)

	assert.Equal(t, 0, rec.count(), "nothing is sent")
}

func TestDeleteIntegration(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, `{"success":true}`)

	require.NoError(t, client.DeleteIntegration(context.Background(), "i1"))
	assert.Equal(t, "DELETE /api/integrations/i1", rec.last(t).line())
}

func TestIntegrationNotFound(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusNotFound, `{"error":"Integration not found"}`)
	ctx := context.Background()

	_, err := client.GetIntegration(ctx, "i1")
	requireAPIError(t, err, http.StatusNotFound, "Integration not found")
	assert.True(t, keeperhub.IsNotFound(err))
	_, err = client.UpdateIntegration(ctx, "i1", keeperhub.IntegrationPatch{Name: ptr("Ops")})
	requireAPIError(t, err, http.StatusNotFound, "Integration not found")
	requireAPIError(t, client.DeleteIntegration(ctx, "i1"), http.StatusNotFound, "Integration not found")
}

func TestCreateIntegration_ValidationError(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusBadRequest, `{"error":"invalid_input","detail":"Request body must include both type and config fields"}`)

	_, err := client.CreateIntegration(context.Background(), keeperhub.IntegrationInput{})

	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	assert.Equal(t, "invalid_input", apiErr.Code)
}

func TestCreateIntegration_SecondWeb3IsAConflict(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusConflict, `{"error":"web3_integration_exists","detail":"This organization already has a web3 integration"}`)

	_, err := client.CreateIntegration(context.Background(), keeperhub.IntegrationInput{Type: keeperhub.IntegrationTypeWeb3})

	require.True(t, keeperhub.IsConflict(err))
	var apiErr *keeperhub.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, "web3_integration_exists", apiErr.Code)
}

func TestUpdateIntegration_IsRetriedAfterAServerError(t *testing.T) {
	srv, calls := statusServer(t, http.StatusServiceUnavailable, "", 1)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	_, err := client.UpdateIntegration(context.Background(), "i1", keeperhub.IntegrationPatch{Name: ptr("Ops")})

	require.NoError(t, err)
	assert.Equal(t, int32(2), calls.Load(), "the same update twice leaves the same integration")
}

func TestCreateIntegration_IsNotRetriedAfterAServerError(t *testing.T) {
	srv, calls := statusServer(t, http.StatusServiceUnavailable, "", 1)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	_, err := client.CreateIntegration(context.Background(), keeperhub.IntegrationInput{Type: "slack"})

	require.Error(t, err)
	assert.Equal(t, int32(1), calls.Load(), "a second create would add a second integration")
}

const testSecret = "xoxb-do-not-print"

func TestIntegrationInputsRedactSecretsWhenPrinted(t *testing.T) {
	input := keeperhub.IntegrationInput{
		Name:         "Ops Slack",
		Type:         "slack",
		Config:       map[string]any{"channel": "#ops"},
		SecretConfig: map[string]string{"apiKey": testSecret},
	}
	patch := keeperhub.IntegrationPatch{
		Name:              ptr("Ops"),
		Config:            map[string]any{"channel": "#ops"},
		SecretConfig:      map[string]string{"apiKey": testSecret},
		ClearedConfigKeys: []string{"oauthClientSecret"},
	}
	values := map[string]any{"IntegrationInput": input, "IntegrationPatch": patch, "*IntegrationInput": &input, "*IntegrationPatch": &patch}
	for name, value := range values {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
			t.Run(name+"/"+verb, func(t *testing.T) {
				got := fmt.Sprintf(verb, value)

				assert.NotContains(t, got, testSecret)
				assert.Contains(t, got, "apiKey")
				assert.Contains(t, got, "[REDACTED]")
				assert.Contains(t, got, "#ops", "non-secret config stays readable")
			})
		}
	}
	assert.True(t, strings.HasPrefix(fmt.Sprintf("%#v", input), "keeperhub.IntegrationInput{"))
	assert.True(t, strings.HasPrefix(fmt.Sprintf("%#v", patch), "keeperhub.IntegrationPatch{"))
	assert.Equal(t, map[string]string{"apiKey": testSecret}, input.SecretConfig, "printing leaves the input as it was")
}

func TestIntegrationInputsRedactSecretsInSlog(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	logger.Info("create", "in", keeperhub.IntegrationInput{Type: "slack", Config: map[string]any{"channel": "#ops"}, SecretConfig: map[string]string{"apiKey": testSecret}})
	logger.Info("update", "patch", keeperhub.IntegrationPatch{Name: ptr("Ops"), SecretConfig: map[string]string{"apiKey": testSecret}, ClearedConfigKeys: []string{"url"}})

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	require.Len(t, lines, 2)
	for _, line := range lines {
		assert.NotContains(t, line, testSecret)
	}
	var create, update map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &create))
	require.NoError(t, json.Unmarshal([]byte(lines[1]), &update))
	assert.Equal(t, map[string]any{
		"name": "", "type": "slack",
		"config":       map[string]any{"channel": "#ops"},
		"secretConfig": map[string]any{"apiKey": "[REDACTED]"},
	}, create["in"])
	assert.Equal(t, map[string]any{
		"name": "Ops", "config": nil,
		"secretConfig":      map[string]any{"apiKey": "[REDACTED]"},
		"clearedConfigKeys": []any{"url"},
	}, update["patch"])
}
