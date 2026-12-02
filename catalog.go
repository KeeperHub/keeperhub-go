package keeperhub

import (
	"context"
	"net/http"
	"net/url"
)

// Chain is a blockchain network KeeperHub supports.
type Chain struct {
	ID        string `json:"id"`
	ChainID   int64  `json:"chainId"`
	Name      string `json:"name"`
	Symbol    string `json:"symbol"`
	ChainType string `json:"chainType"`
	IsTestnet bool   `json:"isTestnet"`
	IsEnabled bool   `json:"isEnabled"`
}

// ListChains returns the enabled chains.
func (c *Client) ListChains(ctx context.Context, opts ...RequestOption) ([]Chain, error) {
	var out []Chain
	_, err := c.DoJSON(ctx, http.MethodGet, "/api/chains", nil, &out, opts...)
	return out, err
}

// ActionSchema describes a workflow action and its fields; field maps hold "type - description".
type ActionSchema struct {
	ActionType          string            `json:"actionType"`
	Label               string            `json:"label"`
	Description         string            `json:"description"`
	Category            string            `json:"category"`
	Integration         string            `json:"integration"`
	RequiresCredentials bool              `json:"requiresCredentials"`
	RequiredFields      map[string]string `json:"requiredFields"`
	OptionalFields      map[string]string `json:"optionalFields"`
	OutputFields        map[string]string `json:"outputFields"`
}

// ListActionSchemas returns every action schema keyed by action type.
func (c *Client) ListActionSchemas(ctx context.Context, opts ...RequestOption) (map[string]ActionSchema, error) {
	var out struct {
		Actions map[string]ActionSchema `json:"actions"`
	}
	if _, err := c.DoJSON(ctx, http.MethodGet, "/api/action-schemas?includeChains=false", nil, &out, opts...); err != nil {
		return nil, err
	}
	return out.Actions, nil
}

// GetActionSchema returns the schema of one plugin action, such as "web3.read-contract".
func (c *Client) GetActionSchema(ctx context.Context, actionType string, opts ...RequestOption) (*ActionSchema, error) {
	escaped, err := escapeID(actionType)
	if err != nil {
		return nil, err
	}
	var out ActionSchema
	if _, err := c.DoJSON(ctx, http.MethodGet, "/api/action-schemas/"+escaped, nil, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

// Integration is a stored connection to an external service; its config is never returned.
type Integration struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	IsManaged bool   `json:"isManaged"`
	// Address is the EIP-55 wallet address of a web3 integration.
	Address   *string `json:"address"`
	CreatedAt string  `json:"createdAt"`
	UpdatedAt string  `json:"updatedAt"`
}

// ListIntegrations returns the organization's integrations, filtered to
// integrationType when it is non-empty.
func (c *Client) ListIntegrations(ctx context.Context, integrationType string, opts ...RequestOption) ([]Integration, error) {
	path := "/api/integrations"
	if integrationType != "" {
		path += "?" + url.Values{"type": {integrationType}}.Encode()
	}
	var out []Integration
	_, err := c.DoJSON(ctx, http.MethodGet, path, nil, &out, opts...)
	return out, err
}
