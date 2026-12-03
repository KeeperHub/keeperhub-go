package keeperhub

import (
	"context"
	"net/http"
)

// AddressBookEntry is a named EVM address shared within an organization.
type AddressBookEntry struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Address is stored in lower case, whatever case it was sent in.
	Address   string `json:"address"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// AddressBookInput is the body of an address book create or update; nil
// fields are left out. Labels and addresses are trimmed, and an address must
// be a valid EVM address.
type AddressBookInput struct {
	Label   *string `json:"label,omitempty"`
	Address *string `json:"address,omitempty"`
}

func addressBookPath(id string) (string, error) {
	escaped, err := escapeID(id)
	if err != nil {
		return "", err
	}
	return "/api/address-book/" + escaped, nil
}

// ListAddressBookEntries returns the organization's address book, newest first.
func (c *Client) ListAddressBookEntries(ctx context.Context, opts ...RequestOption) ([]AddressBookEntry, error) {
	var out []AddressBookEntry
	_, err := c.DoJSON(ctx, http.MethodGet, "/api/address-book", nil, &out, opts...)
	return out, err
}

// GetAddressBookEntry returns one entry. The API has no route for a single
// entry, so it lists the address book and picks the entry out; when none has
// id, it returns a 404 *APIError, which IsNotFound reports, built by the
// client with no Body. WithResponseMeta sees the list response.
func (c *Client) GetAddressBookEntry(ctx context.Context, id string, opts ...RequestOption) (*AddressBookEntry, error) {
	if _, err := escapeID(id); err != nil {
		return nil, err
	}
	entries, err := c.ListAddressBookEntries(ctx, opts...)
	if err != nil {
		return nil, err
	}
	for i := range entries {
		if entries[i].ID == id {
			return &entries[i], nil
		}
	}
	return nil, &APIError{StatusCode: http.StatusNotFound, Message: "Address book entry not found"}
}

// CreateAddressBookEntry adds an entry; Label and Address are required. An
// address already in the address book fails with a 409 *APIError, which
// IsConflict reports.
func (c *Client) CreateAddressBookEntry(ctx context.Context, in AddressBookInput, opts ...RequestOption) (*AddressBookEntry, error) {
	var out AddressBookEntry
	if _, err := c.DoJSON(ctx, http.MethodPost, "/api/address-book", in, &out, opts...); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateAddressBookEntry changes the fields set in in. An address another
// entry holds fails with a 409 *APIError. A repeat of the same update changes
// nothing more, so it is retried after a server or transport error like a GET.
func (c *Client) UpdateAddressBookEntry(ctx context.Context, id string, in AddressBookInput, opts ...RequestOption) (*AddressBookEntry, error) {
	path, err := addressBookPath(id)
	if err != nil {
		return nil, err
	}
	var out AddressBookEntry
	if _, err := c.DoJSON(ctx, http.MethodPatch, path, in, &out, append([]RequestOption{replaySafe()}, opts...)...); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteAddressBookEntry deletes an entry.
func (c *Client) DeleteAddressBookEntry(ctx context.Context, id string, opts ...RequestOption) error {
	path, err := addressBookPath(id)
	if err != nil {
		return err
	}
	_, err = c.DoJSON(ctx, http.MethodDelete, path, nil, nil, opts...)
	return err
}
