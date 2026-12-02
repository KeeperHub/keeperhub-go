package keeperhub

import (
	"context"
	"net/http"
)

// Tag labels workflows within an organization, as create and update return it.
type Tag struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Color          string `json:"color"`
	OrganizationID string `json:"organizationId"`
	UserID         string `json:"userId"`
	CreatedAt      string `json:"createdAt"`
	UpdatedAt      string `json:"updatedAt"`
}

// TagDetail is a tag as list and get return it, with its workflow count and creator.
type TagDetail struct {
	Tag
	WorkflowCount int     `json:"workflowCount"`
	CreatedByName *string `json:"createdByName"`
	// CreatedByEmail is personal data; do not persist it.
	CreatedByEmail *string `json:"createdByEmail"`
	CreatedByRole  *string `json:"createdByRole"`
}

// TagInput is the body of a tag create or update; nil fields are left out.
type TagInput struct {
	Name  *string `json:"name,omitempty"`
	Color *string `json:"color,omitempty"`
}

func tagPath(id string) (string, error) {
	escaped, err := escapeID(id)
	if err != nil {
		return "", err
	}
	return "/api/tags/" + escaped, nil
}

// ListTags returns the organization's tags ordered by name.
func (c *Client) ListTags(ctx context.Context, opts ...RequestOption) ([]TagDetail, error) {
	var out []TagDetail
	_, err := c.DoJSON(ctx, http.MethodGet, "/api/tags", nil, &out, opts...)
	return out, err
}

// GetTag returns one tag.
func (c *Client) GetTag(ctx context.Context, id string, opts ...RequestOption) (*TagDetail, error) {
	path, err := tagPath(id)
	if err != nil {
		return nil, err
	}
	var out TagDetail
	if _, err := c.DoJSON(ctx, http.MethodGet, path, nil, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateTag creates a tag; Name is required and Color defaults to a palette colour.
func (c *Client) CreateTag(ctx context.Context, in TagInput, opts ...RequestOption) (*Tag, error) {
	var out Tag
	if _, err := c.DoJSON(ctx, http.MethodPost, "/api/tags", in, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateTag changes the fields set in in.
func (c *Client) UpdateTag(ctx context.Context, id string, in TagInput, opts ...RequestOption) (*Tag, error) {
	path, err := tagPath(id)
	if err != nil {
		return nil, err
	}
	var out Tag
	if _, err := c.DoJSON(ctx, http.MethodPatch, path, in, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteTag deletes a tag.
func (c *Client) DeleteTag(ctx context.Context, id string, opts ...RequestOption) error {
	path, err := tagPath(id)
	if err != nil {
		return err
	}
	_, err = c.DoJSON(ctx, http.MethodDelete, path, nil, nil, opts...)
	return err
}
