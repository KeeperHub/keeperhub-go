package keeperhub

import (
	"context"
	"net/http"
)

// CurrentUser is the user the client's credential acts as. For an API key
// that is the person who created the key.
type CurrentUser struct {
	ID string `json:"id"`
	// Name, Email and Image are personal data; do not persist them.
	Name        *string `json:"name"`
	Email       *string `json:"email"`
	Image       *string `json:"image"`
	IsAnonymous bool    `json:"isAnonymous"`
	// ProviderID names how the user signs in, such as "credential" or "github".
	ProviderID *string `json:"providerId"`
	// WalletAddress is the organization's wallet address, or nil when it has none.
	WalletAddress *string `json:"walletAddress"`
	// OrganizationID is the organization the credential acts in. It is nil
	// when there is none, and from a server that does not send it yet.
	OrganizationID *string `json:"organizationId"`
}

// GetCurrentUser returns the user and organization the client's credential
// acts as. An API key whose creator is unknown fails with a 400.
func (c *Client) GetCurrentUser(ctx context.Context, opts ...RequestOption) (*CurrentUser, error) {
	var out CurrentUser
	if _, err := c.DoJSON(ctx, http.MethodGet, "/api/user", nil, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}
