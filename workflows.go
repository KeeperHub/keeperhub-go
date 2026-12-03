package keeperhub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// Workflow is a workflow as the API represents it. Fields the server sends
// beyond these, such as today's top-level columns, are ignored.
type Workflow struct {
	// Key is the caller's stable name for the workflow, unique among the
	// organization's live workflows; nil when it has none.
	Key         *string `json:"key"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Enabled     bool    `json:"enabled"`
	ProjectID   *string `json:"projectId"`
	TagID       *string `json:"tagId"`
	// Nodes and Edges are returned as saved, apart from key order; compare
	// them with EqualDefinitions, not byte for byte.
	Nodes json.RawMessage `json:"nodes"`
	Edges json.RawMessage `json:"edges"`
	// IsListed is true while the workflow is published as a callable tool at
	// its ListedSlug.
	IsListed   bool    `json:"isListed"`
	ListedSlug *string `json:"listedSlug"`
	// PriceUSDCPerCall is a decimal string such as "0.05", or nil when free.
	PriceUSDCPerCall *string `json:"priceUsdcPerCall"`
	// InputSchema is the JSON schema of a listed workflow's input, or null.
	InputSchema json.RawMessage `json:"inputSchema"`
	Meta        WorkflowMeta    `json:"meta"`
}

// WorkflowMeta is the server-owned, read-only part of a workflow.
type WorkflowMeta struct {
	ID             string `json:"id"`
	OrganizationID string `json:"organizationId"`
	// ETag is sent back in If-Match; it is the ETag header when the body has none.
	ETag string `json:"etag"`
	// ContentHash is the server's hash of the definition; clients never recompute it.
	ContentHash  string `json:"contentHash"`
	WorkflowType string `json:"workflowType"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
	// DeactivatedAt and DeletedAt are ISO 8601 times, or nil.
	DeactivatedAt *string `json:"deactivatedAt"`
	DeletedAt     *string `json:"deletedAt"`
	// DisabledReason is "failure_alert" when failure alerts turned the workflow off.
	DisabledReason *string `json:"disabledReason"`
}

// WorkflowDefinition is a workflow's nodes and edges.
type WorkflowDefinition struct {
	Nodes json.RawMessage `json:"nodes"`
	Edges json.RawMessage `json:"edges"`
}

// WorkflowInput is the full desired state PutWorkflowByKey sends. Every field
// is sent: a nil Description, ProjectID or TagID and a false Enabled reset
// the workflow's value.
type WorkflowInput struct {
	Name        string          `json:"name"`
	Description *string         `json:"description"`
	Enabled     bool            `json:"enabled"`
	ProjectID   *string         `json:"projectId"`
	TagID       *string         `json:"tagId"`
	Nodes       json.RawMessage `json:"nodes"`
	Edges       json.RawMessage `json:"edges"`
}

// PutWorkflowResult is the workflow a PutWorkflowByKey left in place.
type PutWorkflowResult struct {
	Workflow
	// Changed is false when the request matched the stored workflow and
	// nothing was written.
	Changed bool `json:"changed"`
	// Created is true when the key was new and the response was 201.
	Created bool `json:"-"`
	// Warnings holds the body's warnings and, when the response carries a
	// Deprecation or Sunset header, one WarningEndpointDeprecated entry.
	Warnings []DefinitionWarning `json:"warnings"`
}

// WarningEndpointDeprecated is the Code of the warning PutWorkflowByKey adds
// for a Deprecation or Sunset response header.
const WarningEndpointDeprecated = "ENDPOINT_DEPRECATED"

// DefinitionIssue is a change strict mode refused, or a check a definition fails.
type DefinitionIssue struct {
	// Path locates the value, such as "nodes[3].data.config.operator".
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
	// Expected is the JSON value the server would store instead, when it names one.
	Expected json.RawMessage `json:"expected,omitempty"`
}

// DefinitionWarning is advice about a definition that does not stop a save,
// such as a deprecated action.
type DefinitionWarning struct {
	Path       string  `json:"path"`
	Code       string  `json:"code"`
	Message    string  `json:"message"`
	ReplacedBy *string `json:"replacedBy,omitempty"`
	Sunset     *string `json:"sunset,omitempty"`
}

// CanonicalizeInput is a definition to check without saving it.
type CanonicalizeInput struct {
	Nodes   json.RawMessage `json:"nodes"`
	Edges   json.RawMessage `json:"edges"`
	Enabled *bool           `json:"enabled,omitempty"`
	Key     *string         `json:"key,omitempty"`
}

// CanonicalizeResult is what a save of the definition would store and refuse.
type CanonicalizeResult struct {
	// Valid is false when a save would fail with Issues.
	Valid       bool                `json:"valid"`
	Canonical   WorkflowDefinition  `json:"canonical"`
	ContentHash string              `json:"contentHash"`
	Issues      []DefinitionIssue   `json:"issues"`
	Warnings    []DefinitionWarning `json:"warnings"`
}

// WorkflowFilter narrows ListWorkflows; empty fields do not filter.
type WorkflowFilter struct {
	Key       string
	KeyPrefix string
}

// Nullable is a patch field that is left out, sent as null or sent with a
// value. Its zero value leaves the field out; build others with Set and Null.
type Nullable[T any] struct {
	value T
	set   bool
	null  bool
}

// Set returns a Nullable that sends value.
func Set[T any](value T) Nullable[T] {
	return Nullable[T]{value: value, set: true}
}

// Null returns a Nullable that sends null, clearing the field.
func Null[T any]() Nullable[T] {
	return Nullable[T]{set: true, null: true}
}

// IsZero reports whether the field is left out of the request.
func (n Nullable[T]) IsZero() bool {
	return !n.set
}

// MarshalJSON encodes the value, or null for Null and for an unset field
// outside an omitzero struct field, so it never sends a zero value by mistake.
func (n Nullable[T]) MarshalJSON() ([]byte, error) {
	if !n.set || n.null {
		return []byte("null"), nil
	}
	return json.Marshal(n.value)
}

// WorkflowPatch changes the fields it sets and leaves the rest as they are.
type WorkflowPatch struct {
	Name        *string          `json:"name,omitempty"`
	Description Nullable[string] `json:"description,omitzero"`
	Enabled     *bool            `json:"enabled,omitempty"`
	ProjectID   Nullable[string] `json:"projectId,omitzero"`
	TagID       Nullable[string] `json:"tagId,omitzero"`
	Nodes       json.RawMessage  `json:"nodes,omitempty"`
	Edges       json.RawMessage  `json:"edges,omitempty"`
	// Key sets, changes or, with Null, clears the workflow's key.
	Key Nullable[string] `json:"key,omitzero"`
	// IsListed true publishes the workflow at ListedSlug and needs a slug and
	// an InputSchema; false unpublishes it. An API key cannot publish a
	// workflow with a step that sends from the organization's wallet.
	IsListed *bool `json:"isListed,omitempty"`
	// ListedSlug cannot change while the workflow is listed.
	ListedSlug       Nullable[string] `json:"listedSlug,omitzero"`
	PriceUSDCPerCall Nullable[string] `json:"priceUsdcPerCall,omitzero"`
	// InputSchema is a JSON schema object; {"type":"object"} takes no input.
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

func workflowPath(id string) (string, error) {
	escaped, err := escapeID(id)
	if err != nil {
		return "", err
	}
	return "/api/workflows/" + escaped, nil
}

func workflowKeyPath(key string) (string, error) {
	escaped, err := escapeWorkflowKey(key)
	if err != nil {
		return "", err
	}
	return "/api/workflows/by-key/" + escaped, nil
}

// fillETag takes the ETag header when the body's meta has none.
func fillETag(w *Workflow, resp *http.Response) {
	if w.Meta.ETag == "" {
		w.Meta.ETag = resp.Header.Get("ETag")
	}
}

// GetWorkflow returns one workflow by id.
func (c *Client) GetWorkflow(ctx context.Context, id string, opts ...RequestOption) (*Workflow, error) {
	path, err := workflowPath(id)
	if err != nil {
		return nil, err
	}
	var out Workflow
	resp, err := c.DoJSON(ctx, http.MethodGet, path, nil, &out, opts...)
	if err != nil {
		return nil, err
	}
	fillETag(&out, resp)
	return &out, nil
}

// GetWorkflowByKey returns the live workflow that holds key. A missing or
// deleted workflow is a 404 *APIError, which IsNotFound reports.
func (c *Client) GetWorkflowByKey(ctx context.Context, key string, opts ...RequestOption) (*Workflow, error) {
	path, err := workflowKeyPath(key)
	if err != nil {
		return nil, err
	}
	var out Workflow
	resp, err := c.DoJSON(ctx, http.MethodGet, path, nil, &out, opts...)
	if err != nil {
		return nil, err
	}
	fillETag(&out, resp)
	return &out, nil
}

// PutWorkflowByKey creates the workflow that holds key, or replaces it with
// in, in strict mode. A repeat of the same request changes nothing, so it is
// retried after a server or transport error like a GET. Pass WithIfMatch to
// replace only the version you read, or "*" to require that it exists, and
// WithIfNoneMatch("*") to create it only when no live workflow holds key.
//
// A retry whose first attempt was applied returns Changed false. With a
// specific If-Match or with If-None-Match "*", it fails with a 412 instead,
// although the write went through; read the workflow again to tell the two
// apart.
//
// Errors to expect are a 412 (IsPreconditionFailed), a 422
// NON_CANONICAL_DEFINITION (IsNonCanonicalDefinition) and a 409 KEY_CONFLICT
// (IsKeyConflict).
func (c *Client) PutWorkflowByKey(ctx context.Context, key string, in WorkflowInput, opts ...RequestOption) (*PutWorkflowResult, error) {
	path, err := workflowKeyPath(key)
	if err != nil {
		return nil, err
	}
	var out PutWorkflowResult
	resp, err := c.DoJSON(ctx, http.MethodPut, path, in, &out, append([]RequestOption{replaySafe()}, opts...)...)
	if err != nil {
		return nil, err
	}
	fillETag(&out.Workflow, resp)
	out.Created = resp.StatusCode == http.StatusCreated
	if warning, ok := deprecationWarning(resp.Header); ok {
		out.Warnings = append(out.Warnings, warning)
	}
	return &out, nil
}

// deprecationWarning describes the Deprecation, Sunset and Link headers of a
// response, and reports false when it carries neither of the first two.
func deprecationWarning(h http.Header) (DefinitionWarning, bool) {
	deprecation, sunset := h.Get("Deprecation"), h.Get("Sunset")
	if deprecation == "" && sunset == "" {
		return DefinitionWarning{}, false
	}
	warning := DefinitionWarning{
		Code:    WarningEndpointDeprecated,
		Message: "the server marked this endpoint as deprecated",
	}
	if sunset != "" {
		warning.Sunset = &sunset
	}
	if links := h.Values("Link"); len(links) > 0 {
		joined := strings.Join(links, ", ")
		warning.ReplacedBy = &joined
	}
	return warning, true
}

// DeleteWorkflowByKey soft-deletes the workflow that holds key and keeps its
// run history; purgeHistory deletes the history too.
func (c *Client) DeleteWorkflowByKey(ctx context.Context, key string, purgeHistory bool, opts ...RequestOption) error {
	path, err := workflowKeyPath(key)
	if err != nil {
		return err
	}
	if purgeHistory {
		path += "?purgeHistory=true"
	}
	_, err = c.DoJSON(ctx, http.MethodDelete, path, nil, nil, opts...)
	return err
}

// UpdateWorkflow changes the fields patch sets; pass WithIfMatch to change
// only the version you read. A key set in patch is checked with
// ValidateWorkflowKey before anything is sent.
func (c *Client) UpdateWorkflow(ctx context.Context, id string, patch WorkflowPatch, opts ...RequestOption) (*Workflow, error) {
	path, err := workflowPath(id)
	if err != nil {
		return nil, err
	}
	if patch.Key.set && !patch.Key.null {
		if err := ValidateWorkflowKey(patch.Key.value); err != nil {
			return nil, err
		}
	}
	var out Workflow
	resp, err := c.DoJSON(ctx, http.MethodPatch, path, patch, &out, opts...)
	if err != nil {
		return nil, err
	}
	fillETag(&out, resp)
	return &out, nil
}

// ListWorkflows returns the organization's live workflows, oldest first,
// narrowed by filter.
func (c *Client) ListWorkflows(ctx context.Context, filter WorkflowFilter, opts ...RequestOption) ([]Workflow, error) {
	query := url.Values{}
	if filter.Key != "" {
		query.Set("key", filter.Key)
	}
	if filter.KeyPrefix != "" {
		query.Set("keyPrefix", filter.KeyPrefix)
	}
	path := "/api/workflows"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var out []Workflow
	_, err := c.DoJSON(ctx, http.MethodGet, path, nil, &out, opts...)
	return out, err
}

// CanonicalizeWorkflow returns what a strict save of in would store and the
// issues it would refuse, without saving anything. A definition with issues
// is still a success with Valid false. It never writes, so it is retried
// after a server or transport error like a GET.
func (c *Client) CanonicalizeWorkflow(ctx context.Context, in CanonicalizeInput, opts ...RequestOption) (*CanonicalizeResult, error) {
	var out CanonicalizeResult
	if _, err := c.DoJSON(ctx, http.MethodPost, "/api/workflows/canonicalize", in, &out, append([]RequestOption{replaySafe()}, opts...)...); err != nil {
		return nil, err
	}
	return &out, nil
}
