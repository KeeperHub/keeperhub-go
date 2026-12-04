package keeperhub_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	keeperhub "github.com/keeperhub/keeperhub-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newErrorResponse(t *testing.T, status int, body string) *http.Response {
	t.Helper()
	rec := httptest.NewRecorder()
	rec.WriteHeader(status)
	_, err := rec.WriteString(body)
	require.NoError(t, err)
	return rec.Result()
}

func TestNewAPIError_IncludesDetail(t *testing.T) {
	resp := newErrorResponse(t, http.StatusBadRequest, `{"error":"invalid_input","detail":"limit must be <= 200","request_id":"8d848585-2dc0-4f83-9bb6-ab6d12fe1e70"}`)

	apiErr := keeperhub.NewAPIError(resp)

	assert.Equal(t, "invalid_input: limit must be <= 200", apiErr.Message)
	assert.Equal(t, "8d848585-2dc0-4f83-9bb6-ab6d12fe1e70", apiErr.RequestID)
	assert.Contains(t, apiErr.Error(), "invalid_input: limit must be <= 200")
	assert.Contains(t, apiErr.Error(), "8d848585-2dc0-4f83-9bb6-ab6d12fe1e70")
}

func TestNewAPIError_CodeAndDetail(t *testing.T) {
	resp := newErrorResponse(t, http.StatusBadRequest, `{"error":"invalid_input","detail":"limit must be <= 200"}`)

	apiErr := keeperhub.NewAPIError(resp)

	assert.Equal(t, "invalid_input", apiErr.Code)
	assert.Equal(t, "limit must be <= 200", apiErr.Detail)
}

func TestNewAPIError_NoDetailFallsBackToErrorField(t *testing.T) {
	resp := newErrorResponse(t, http.StatusBadRequest, `{"error":"invalid_input"}`)

	apiErr := keeperhub.NewAPIError(resp)

	assert.Equal(t, "invalid_input", apiErr.Message)
	assert.Empty(t, apiErr.RequestID)
	assert.Equal(t, "HTTP 400: invalid_input", apiErr.Error())
}

func TestNewAPIError_IncludesHint(t *testing.T) {
	resp := newErrorResponse(t, http.StatusPreconditionFailed, `{"error":"wallet_not_configured","detail":"No wallet provisioned for chain 8453 in org X","hint":"POST /api/integrations/wallet to provision","request_id":"req_abc"}`)

	apiErr := keeperhub.NewAPIError(resp)

	assert.Equal(t, "POST /api/integrations/wallet to provision", apiErr.Hint)
	assert.Contains(t, apiErr.Error(), "hint: POST /api/integrations/wallet to provision")
}

func TestNewAPIError_DetailOnlyBody(t *testing.T) {
	resp := newErrorResponse(t, http.StatusBadRequest, `{"detail":"something went wrong"}`)

	apiErr := keeperhub.NewAPIError(resp)

	assert.Equal(t, "something went wrong", apiErr.Message)
	assert.Empty(t, apiErr.Code)
}

func TestNewAPIError_NonJSONBody(t *testing.T) {
	resp := newErrorResponse(t, http.StatusInternalServerError, "internal server error")

	apiErr := keeperhub.NewAPIError(resp)

	assert.Equal(t, "internal server error", apiErr.Message)
}

func TestNewAPIError_EmptyBodyUsesStatusText(t *testing.T) {
	resp := newErrorResponse(t, http.StatusInternalServerError, "")

	apiErr := keeperhub.NewAPIError(resp)

	assert.Equal(t, http.StatusText(http.StatusInternalServerError), apiErr.Message)
}

func TestNewAPIError_TextIsStrippedAndTruncated(t *testing.T) {
	long := strings.Repeat("é", 400)
	body := fmt.Sprintf(`{"error":"bad\u001b[31m input","detail":"line one\nline\ttwo \u202Eevil\u200b %s","hint":"\u0007ring"}`, long)
	resp := newErrorResponse(t, http.StatusBadRequest, body)

	apiErr := keeperhub.NewAPIError(resp)

	assert.Empty(t, apiErr.Code, "prose is not a stable code")
	assert.Equal(t, "ring", apiErr.Hint)
	assert.True(t, strings.HasPrefix(apiErr.Message, "bad[31m input: line one line two evil "), apiErr.Message)
	assert.NotContains(t, apiErr.Message, "\u202e", "bidi overrides are dropped")
	assert.NotContains(t, apiErr.Message, "\u200b", "format characters are dropped")
	assert.LessOrEqual(t, len(apiErr.Message), 512)
	assert.Greater(t, len(apiErr.Message), 510, "truncation stops on a character boundary")
	assert.True(t, strings.HasSuffix(apiErr.Message, "é"), "no character is cut in half")
	assert.Equal(t, body, string(apiErr.Body), "the raw body is kept as sent")
}

func TestNewAPIError_CodeOnlyForStableCodes(t *testing.T) {
	tests := []struct {
		body, code, message string
	}{
		{`{"error":"invalid_input"}`, "invalid_input", "invalid_input"},
		{`{"error":"wallet.not-configured_2"}`, "wallet.not-configured_2", "wallet.not-configured_2"},
		{`{"error":"Project not found"}`, "", "Project not found"},
		{`{"error":"UNAUTHORIZED","detail":"Invalid API key"}`, "UNAUTHORIZED", "UNAUTHORIZED: Invalid API key"},
		{`{"error":"SLUG_CONFLICT","message":"slug in use"}`, "SLUG_CONFLICT", "SLUG_CONFLICT: slug in use"},
		{`{"error":"INPUT_SCHEMA_REQUIRED"}`, "INPUT_SCHEMA_REQUIRED", "INPUT_SCHEMA_REQUIRED"},
		{`{"error":"Forbidden"}`, "", "Forbidden"},
		{`{"error":"Not Found"}`, "", "Not Found"},
		{`{"error":"X"}`, "", "X"},
		{`{"error":"KEY CONFLICT"}`, "", "KEY CONFLICT"},
		{`{"error":"Key_Conflict"}`, "", "Key_Conflict"},
		{`{"error":" invalid_input "}`, "invalid_input", "invalid_input"},
		{`{"error":" KEY_CONFLICT\n"}`, "", "KEY_CONFLICT"},
	}
	for _, tc := range tests {
		t.Run(tc.body, func(t *testing.T) {
			apiErr := keeperhub.NewAPIError(newErrorResponse(t, http.StatusBadRequest, tc.body))

			assert.Equal(t, tc.code, apiErr.Code)
			assert.Equal(t, tc.message, apiErr.Message)
		})
	}
}

func TestNewAPIError_NonStringErrorKeepsOtherFields(t *testing.T) {
	resp := newErrorResponse(t, http.StatusBadRequest, `{"error":{"code":"x"},"detail":"bad limit","hint":"use 200","request_id":"req_7"}`)

	apiErr := keeperhub.NewAPIError(resp)

	assert.Empty(t, apiErr.Code)
	assert.Equal(t, "bad limit", apiErr.Message)
	assert.Equal(t, "bad limit", apiErr.Detail)
	assert.Equal(t, "use 200", apiErr.Hint)
	assert.Equal(t, "req_7", apiErr.RequestID)
}

func TestNewAPIError_MessageFieldIsKept(t *testing.T) {
	resp := newErrorResponse(t, http.StatusBadRequest, `{"error":"invalid_input","message":"The body is invalid","detail":"limit must be <= 200"}`)

	apiErr := keeperhub.NewAPIError(resp)

	assert.Equal(t, "invalid_input: The body is invalid: limit must be <= 200", apiErr.Message)
	assert.Equal(t, "invalid_input", apiErr.Code)
}

func TestNewAPIError_RawBodyMessageIsStrippedAndTruncated(t *testing.T) {
	resp := newErrorResponse(t, http.StatusBadGateway, "<html>\r\n"+strings.Repeat("x", 2000))

	apiErr := keeperhub.NewAPIError(resp)

	assert.Len(t, apiErr.Message, 512)
	assert.True(t, strings.HasPrefix(apiErr.Message, "<html> xxx"), "a newline becomes a space")
}

func TestErrorClassifiers(t *testing.T) {
	apiErr := func(status int) error {
		return fmt.Errorf("listing: %w", &keeperhub.APIError{StatusCode: status})
	}
	tests := []struct {
		name                         string
		err                          error
		notFound, conflict, unauthed bool
	}{
		{"404", apiErr(http.StatusNotFound), true, false, false},
		{"409", apiErr(http.StatusConflict), false, true, false},
		{"412", apiErr(http.StatusPreconditionFailed), false, true, false},
		{"401", apiErr(http.StatusUnauthorized), false, false, true},
		{"403", apiErr(http.StatusForbidden), false, false, false},
		{"500", apiErr(http.StatusInternalServerError), false, false, false},
		{"not an API error", errors.New("boom"), false, false, false},
		{"nil", nil, false, false, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.notFound, keeperhub.IsNotFound(tc.err))
			assert.Equal(t, tc.conflict, keeperhub.IsConflict(tc.err))
			assert.Equal(t, tc.unauthed, keeperhub.IsUnauthorized(tc.err))
		})
	}
}

func TestWorkflowErrorClassifiers(t *testing.T) {
	tests := []struct {
		name                                 string
		status                               int
		body                                 string
		precondition, keyConflict, canonical bool
	}{
		{"412", http.StatusPreconditionFailed, `{"error":"PRECONDITION_FAILED"}`, true, false, false},
		{"409 key conflict", http.StatusConflict, `{"error":"KEY_CONFLICT"}`, false, true, false},
		{"409 other conflict", http.StatusConflict, `{"error":"Workflow has run history"}`, false, false, false},
		{"KEY_CONFLICT code on another status", http.StatusBadRequest, `{"error":"KEY_CONFLICT"}`, false, false, false},
		{"422 non canonical", http.StatusUnprocessableEntity, `{"error":"NON_CANONICAL_DEFINITION","issues":[]}`, false, false, true},
		{"422 other gate", http.StatusUnprocessableEntity, `{"error":"INVALID_ACTION_CONFIG"}`, false, false, false},
		{"non-JSON 409", http.StatusConflict, `KEY_CONFLICT`, false, false, false},
		{"padded KEY_CONFLICT", http.StatusConflict, `{"error":" KEY_CONFLICT"}`, false, false, false},
		{"KEY_CONFLICT with a format character", http.StatusConflict, "{\"error\":\"KEY_CONFLICT\u200b\"}", false, false, false},
		{"lower-case key_conflict", http.StatusConflict, `{"error":"key_conflict"}`, false, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := fmt.Errorf("saving: %w", keeperhub.NewAPIError(newErrorResponse(t, tc.status, tc.body)))

			assert.Equal(t, tc.precondition, keeperhub.IsPreconditionFailed(err))
			assert.Equal(t, tc.keyConflict, keeperhub.IsKeyConflict(err))
			assert.Equal(t, tc.canonical, keeperhub.IsNonCanonicalDefinition(err))
		})
	}
	assert.False(t, keeperhub.IsPreconditionFailed(errors.New("boom")))
	assert.False(t, keeperhub.IsKeyConflict(nil))
	assert.False(t, keeperhub.IsNonCanonicalDefinition(nil))
}

func TestAPIError_CurrentETag(t *testing.T) {
	apiErr := keeperhub.NewAPIError(newErrorResponse(t, http.StatusPreconditionFailed, `{"error":"PRECONDITION_FAILED","currentEtag":"\"e1\"\r\nX-Injected: 1"}`))

	assert.Equal(t, `"e1" X-Injected: 1`, apiErr.CurrentETag(), "control characters never reach a later If-Match")
	assert.Empty(t, keeperhub.NewAPIError(newErrorResponse(t, http.StatusPreconditionFailed, `{"error":"PRECONDITION_FAILED"}`)).CurrentETag())
	assert.Empty(t, (&keeperhub.APIError{StatusCode: http.StatusPreconditionFailed}).CurrentETag())
}

func TestAPIError_DefinitionIssues(t *testing.T) {
	apiErr := keeperhub.NewAPIError(newErrorResponse(t, http.StatusUnprocessableEntity,
		`{"error":"NON_CANONICAL_DEFINITION","issues":[{"path":"nodes[0]\u001b[31m","code":"X","message":"line\none","expected":{"a":[1,2]}}]}`))

	assert.Equal(t, []keeperhub.DefinitionIssue{
		{Path: "nodes[0][31m", Code: "X", Message: "line one", Expected: json.RawMessage(`{"a":[1,2]}`)},
	}, apiErr.DefinitionIssues())

	for _, body := range []string{`{"error":"NON_CANONICAL_DEFINITION"}`, `{"issues":"nope"}`, `not json`, `{"issues":["nope",7]}`} {
		assert.Nil(t, keeperhub.NewAPIError(newErrorResponse(t, http.StatusUnprocessableEntity, body)).DefinitionIssues(), body)
	}
}

func TestAPIError_DefinitionIssuesKeepsTheValidItems(t *testing.T) {
	apiErr := keeperhub.NewAPIError(newErrorResponse(t, http.StatusUnprocessableEntity, `{"error":"NON_CANONICAL_DEFINITION","issues":[
		"not an issue",
		{"path":"nodes[0].id","code":"MISSING_ID\u0007","message":"add an id"},
		{"path":5,"code":"X","message":"bad path type"},
		null,
		{"path":"edges[0].target","code":"UNKNOWN_NODE","message":"no such node"}
	]}`))

	assert.Equal(t, []keeperhub.DefinitionIssue{
		{Path: "nodes[0].id", Code: "MISSING_ID", Message: "add an id"},
		{Path: "edges[0].target", Code: "UNKNOWN_NODE", Message: "no such node"},
	}, apiErr.DefinitionIssues())
}

func TestNewAPIError_LongUpperCaseCodeIsDropped(t *testing.T) {
	long := strings.Repeat("A", 600)

	apiErr := keeperhub.NewAPIError(newErrorResponse(t, http.StatusBadRequest, `{"error":"`+long+`"}`))

	assert.Empty(t, apiErr.Code, "a code is never longer than the other text fields")
}

func TestErrorCodeHelpersReadCode(t *testing.T) {
	keyConflict := keeperhub.NewAPIError(newErrorResponse(t, http.StatusConflict, `{"error":"KEY_CONFLICT"}`))
	assert.Equal(t, "KEY_CONFLICT", keyConflict.Code)
	assert.True(t, keeperhub.IsKeyConflict(keyConflict))

	nonCanonical := keeperhub.NewAPIError(newErrorResponse(t, http.StatusUnprocessableEntity, `{"error":"NON_CANONICAL_DEFINITION"}`))
	assert.Equal(t, "NON_CANONICAL_DEFINITION", nonCanonical.Code)
	assert.True(t, keeperhub.IsNonCanonicalDefinition(nonCanonical))
}
