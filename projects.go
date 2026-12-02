package keeperhub

import (
	"context"
	"net/http"
)

// Project groups workflows within an organization, as create and update return it.
type Project struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Description    *string `json:"description"`
	Color          *string `json:"color"`
	OrganizationID string  `json:"organizationId"`
	UserID         string  `json:"userId"`
	CreatedAt      string  `json:"createdAt"`
	UpdatedAt      string  `json:"updatedAt"`
}

// ProjectDetail is a project as list and get return it, with its workflow count and creator.
type ProjectDetail struct {
	Project
	WorkflowCount int     `json:"workflowCount"`
	CreatedByName *string `json:"createdByName"`
	// CreatedByEmail is personal data; do not persist it.
	CreatedByEmail *string `json:"createdByEmail"`
	CreatedByRole  *string `json:"createdByRole"`
}

// ProjectInput is the body of a project create or update; nil fields are left out.
type ProjectInput struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Color       *string `json:"color,omitempty"`
}

func projectPath(id string) (string, error) {
	escaped, err := escapeID(id)
	if err != nil {
		return "", err
	}
	return "/api/projects/" + escaped, nil
}

// ListProjects returns the organization's projects ordered by name.
func (c *Client) ListProjects(ctx context.Context, opts ...RequestOption) ([]ProjectDetail, error) {
	var out []ProjectDetail
	_, err := c.DoJSON(ctx, http.MethodGet, "/api/projects", nil, &out, opts...)
	return out, err
}

// GetProject returns one project.
func (c *Client) GetProject(ctx context.Context, id string, opts ...RequestOption) (*ProjectDetail, error) {
	path, err := projectPath(id)
	if err != nil {
		return nil, err
	}
	var out ProjectDetail
	if _, err := c.DoJSON(ctx, http.MethodGet, path, nil, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateProject creates a project; Name is required.
func (c *Client) CreateProject(ctx context.Context, in ProjectInput, opts ...RequestOption) (*Project, error) {
	var out Project
	if _, err := c.DoJSON(ctx, http.MethodPost, "/api/projects", in, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateProject changes the fields set in in; an empty Description or Color clears it.
func (c *Client) UpdateProject(ctx context.Context, id string, in ProjectInput, opts ...RequestOption) (*Project, error) {
	path, err := projectPath(id)
	if err != nil {
		return nil, err
	}
	var out Project
	if _, err := c.DoJSON(ctx, http.MethodPatch, path, in, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteProject deletes a project.
func (c *Client) DeleteProject(ctx context.Context, id string, opts ...RequestOption) error {
	path, err := projectPath(id)
	if err != nil {
		return err
	}
	_, err = c.DoJSON(ctx, http.MethodDelete, path, nil, nil, opts...)
	return err
}
