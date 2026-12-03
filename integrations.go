package keeperhub

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"strings"
)

// IntegrationTypeWeb3 is the type of the organization's wallet integration.
// The server creates and keeps it, one per organization, so tools that manage
// integrations should leave it alone; creating a second one fails with a 409
// whose Code is "web3_integration_exists".
const IntegrationTypeWeb3 = "web3"

// Integration is a stored connection to an external service, as list and
// create return it. Its config is not included; GetIntegration returns the
// non-secret part.
type Integration struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	// IsManaged is set by list only.
	IsManaged bool `json:"isManaged"`
	// Address is the EIP-55 wallet address of a web3 integration; set by list only.
	Address   *string `json:"address"`
	CreatedAt string  `json:"createdAt"`
	UpdatedAt string  `json:"updatedAt"`
}

// IntegrationDetail is one integration as get and update return it. Secret
// config values are never returned.
type IntegrationDetail struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	// Config is the stored config without its secret values. For a type the
	// server does not know, every value counts as secret and Config is empty.
	Config map[string]any `json:"config"`
	// StoredSecretKeys names the secret config keys that hold a value.
	StoredSecretKeys []string `json:"storedSecretKeys"`
	CreatedAt        string   `json:"createdAt"`
	UpdatedAt        string   `json:"updatedAt"`
	// WalletAddress is the EIP-55 address of a web3 integration; set by get only.
	WalletAddress *string `json:"walletAddress"`
}

// IntegrationInput is the integration CreateIntegration adds. Config and
// SecretConfig travel in the same config object, so a key may be in only one
// of them.
type IntegrationInput struct {
	// Name may be empty.
	Name string
	Type string
	// Config holds the non-secret values: strings or booleans.
	Config map[string]any
	// SecretConfig holds credentials such as API keys. They are written but
	// never returned; GetIntegration lists their keys in StoredSecretKeys.
	SecretConfig map[string]string
}

// IntegrationPatch changes the parts of an integration it sets. Config and
// SecretConfig travel in the same config object, so a key may be in only one
// of them.
type IntegrationPatch struct {
	Name *string
	// Config values replace the stored ones; keys left out keep their value.
	Config map[string]any
	// SecretConfig values replace stored secrets; an empty value keeps the
	// stored secret, since it is never returned to send back.
	SecretConfig map[string]string
	// ClearedConfigKeys removes stored keys, secret or not, unless the same
	// patch gives that key a value.
	ClearedConfigKeys []string
}

// redactedValue replaces each SecretConfig value when an input is printed or logged.
const redactedValue = "[REDACTED]"

// redactSecrets keeps the key names of secret and replaces every value.
func redactSecrets(secret map[string]string) map[string]string {
	if secret == nil {
		return nil
	}
	out := make(map[string]string, len(secret))
	for key := range secret {
		out[key] = redactedValue
	}
	return out
}

// Method-free copies, so formatting the redacted value does not recurse.
type (
	integrationInputView IntegrationInput
	integrationPatchView IntegrationPatch
)

func (in IntegrationInput) redacted() integrationInputView {
	view := integrationInputView(in)
	view.SecretConfig = redactSecrets(in.SecretConfig)
	return view
}

// String formats in like %+v with SecretConfig values redacted.
func (in IntegrationInput) String() string {
	return fmt.Sprintf("%+v", in.redacted())
}

// GoString formats in like %#v with SecretConfig values redacted.
func (in IntegrationInput) GoString() string {
	return strings.Replace(fmt.Sprintf("%#v", in.redacted()), "integrationInputView", "IntegrationInput", 1)
}

// LogValue implements slog.LogValuer with SecretConfig values redacted.
func (in IntegrationInput) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("name", in.Name),
		slog.String("type", in.Type),
		slog.Any("config", in.Config),
		slog.Any("secretConfig", redactSecrets(in.SecretConfig)),
	)
}

func (p IntegrationPatch) redacted() integrationPatchView {
	view := integrationPatchView(p)
	view.SecretConfig = redactSecrets(p.SecretConfig)
	return view
}

// String formats p like %+v with SecretConfig values redacted.
func (p IntegrationPatch) String() string {
	return fmt.Sprintf("%+v", p.redacted())
}

// GoString formats p like %#v with SecretConfig values redacted.
func (p IntegrationPatch) GoString() string {
	return strings.Replace(fmt.Sprintf("%#v", p.redacted()), "integrationPatchView", "IntegrationPatch", 1)
}

// LogValue implements slog.LogValuer with SecretConfig values redacted.
func (p IntegrationPatch) LogValue() slog.Value {
	attrs := []slog.Attr{
		slog.Any("config", p.Config),
		slog.Any("secretConfig", redactSecrets(p.SecretConfig)),
		slog.Any("clearedConfigKeys", p.ClearedConfigKeys),
	}
	if p.Name != nil {
		attrs = append([]slog.Attr{slog.String("name", *p.Name)}, attrs...)
	}
	return slog.GroupValue(attrs...)
}

type integrationCreateBody struct {
	Name   string         `json:"name,omitempty"`
	Type   string         `json:"type"`
	Config map[string]any `json:"config"`
}

type integrationPatchBody struct {
	Name              *string        `json:"name,omitempty"`
	Config            map[string]any `json:"config,omitempty"`
	ClearedConfigKeys []string       `json:"clearedConfigKeys,omitempty"`
}

// integrationConfig joins config and secret into the one object the API
// takes, or returns nil when both are nil.
func integrationConfig(config map[string]any, secret map[string]string) (map[string]any, error) {
	if config == nil && secret == nil {
		return nil, nil
	}
	out := make(map[string]any, len(config)+len(secret))
	maps.Copy(out, config)
	for key, value := range secret {
		if _, ok := config[key]; ok {
			return nil, fmt.Errorf("keeperhub: config key %q is in both Config and SecretConfig", key)
		}
		out[key] = value
	}
	return out, nil
}

func integrationPath(id string) (string, error) {
	escaped, err := escapeID(id)
	if err != nil {
		return "", err
	}
	return "/api/integrations/" + escaped, nil
}

// ListIntegrations returns the organization's integrations, oldest first,
// filtered to integrationType when it is non-empty.
func (c *Client) ListIntegrations(ctx context.Context, integrationType string, opts ...RequestOption) ([]Integration, error) {
	path := "/api/integrations"
	if integrationType != "" {
		path += "?" + url.Values{"type": {integrationType}}.Encode()
	}
	var out []Integration
	_, err := c.DoJSON(ctx, http.MethodGet, path, nil, &out, opts...)
	return out, err
}

// GetIntegration returns one integration without its secret values.
func (c *Client) GetIntegration(ctx context.Context, id string, opts ...RequestOption) (*IntegrationDetail, error) {
	path, err := integrationPath(id)
	if err != nil {
		return nil, err
	}
	var out IntegrationDetail
	if _, err := c.DoJSON(ctx, http.MethodGet, path, nil, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateIntegration adds an integration; Type is required. The server does
// not check Config against the type. The POST is not retried after a server
// error.
func (c *Client) CreateIntegration(ctx context.Context, in IntegrationInput, opts ...RequestOption) (*Integration, error) {
	config, err := integrationConfig(in.Config, in.SecretConfig)
	if err != nil {
		return nil, err
	}
	if config == nil {
		config = map[string]any{}
	}
	var out Integration
	body := integrationCreateBody{Name: in.Name, Type: in.Type, Config: config}
	if _, err := c.DoJSON(ctx, http.MethodPost, "/api/integrations", body, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateIntegration changes the parts patch sets and returns the result. The
// last write wins: the API has no version check. A repeat of the same patch
// changes nothing more, so it is retried after a server or transport error
// like a GET.
func (c *Client) UpdateIntegration(ctx context.Context, id string, patch IntegrationPatch, opts ...RequestOption) (*IntegrationDetail, error) {
	path, err := integrationPath(id)
	if err != nil {
		return nil, err
	}
	config, err := integrationConfig(patch.Config, patch.SecretConfig)
	if err != nil {
		return nil, err
	}
	body := integrationPatchBody{Name: patch.Name, Config: config, ClearedConfigKeys: patch.ClearedConfigKeys}
	var out IntegrationDetail
	if _, err := c.DoJSON(ctx, http.MethodPut, path, body, &out, append([]RequestOption{replaySafe()}, opts...)...); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteIntegration deletes an integration. Workflows and failure alert
// channels that name it are not checked and stop working.
func (c *Client) DeleteIntegration(ctx context.Context, id string, opts ...RequestOption) error {
	path, err := integrationPath(id)
	if err != nil {
		return err
	}
	_, err = c.DoJSON(ctx, http.MethodDelete, path, nil, nil, opts...)
	return err
}
