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

const addressBookEntryJSON = `{"id":"a1","label":"Treasury","address":"0x00000000000000000000000000000000000000aa","createdAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-02T00:00:00.000Z","createdBy":"u1"}`

const addressBookListJSON = `[
	{"id":"a2","label":"Ops","address":"0x00000000000000000000000000000000000000bb","createdAt":"2026-01-03T00:00:00.000Z","updatedAt":"2026-01-03T00:00:00.000Z","createdByName":null},
	{"id":"a1","label":"Treasury","address":"0x00000000000000000000000000000000000000aa","createdAt":"2026-01-01T00:00:00.000Z","updatedAt":"2026-01-02T00:00:00.000Z","createdByName":"Ada"}
]`

var wantAddressBookEntry = keeperhub.AddressBookEntry{
	ID:        "a1",
	Label:     "Treasury",
	Address:   "0x00000000000000000000000000000000000000aa",
	CreatedAt: "2026-01-01T00:00:00.000Z",
	UpdatedAt: "2026-01-02T00:00:00.000Z",
}

func TestListAddressBookEntries(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, addressBookListJSON)

	got, err := client.ListAddressBookEntries(context.Background())
	require.NoError(t, err)

	assert.Equal(t, "GET /api/address-book", rec.last(t).line())
	require.Len(t, got, 2)
	assert.Equal(t, wantAddressBookEntry, got[1])
}

func TestGetAddressBookEntry_PicksItOutOfTheList(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, addressBookListJSON)

	got, err := client.GetAddressBookEntry(context.Background(), "a1")
	require.NoError(t, err)

	assert.Equal(t, "GET /api/address-book", rec.last(t).line())
	assert.Equal(t, &wantAddressBookEntry, got)
}

func TestGetAddressBookEntry_NotFound(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusOK, addressBookListJSON)

	got, err := client.GetAddressBookEntry(context.Background(), "a3")

	assert.Nil(t, got)
	require.True(t, keeperhub.IsNotFound(err))
	requireAPIError(t, err, http.StatusNotFound, "Address book entry not found")
}

func TestCreateAddressBookEntry(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusCreated, addressBookEntryJSON)

	got, err := client.CreateAddressBookEntry(context.Background(), keeperhub.AddressBookInput{
		Label:   ptr("Treasury"),
		Address: ptr("0x00000000000000000000000000000000000000AA"),
	})
	require.NoError(t, err)

	assert.Equal(t, "POST /api/address-book", rec.last(t).line())
	assert.Equal(t, map[string]any{"label": "Treasury", "address": "0x00000000000000000000000000000000000000AA"}, rec.last(t).json(t))
	assert.Equal(t, &wantAddressBookEntry, got)
}

func TestUpdateAddressBookEntry(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, addressBookEntryJSON)

	got, err := client.UpdateAddressBookEntry(context.Background(), "a1", keeperhub.AddressBookInput{Label: ptr("Treasury")})
	require.NoError(t, err)

	assert.Equal(t, "PATCH /api/address-book/a1", rec.last(t).line())
	assert.Equal(t, map[string]any{"label": "Treasury"}, rec.last(t).json(t), "an unset address is left out")
	assert.Equal(t, &wantAddressBookEntry, got)
}

func TestDeleteAddressBookEntry(t *testing.T) {
	client, rec := fakeAPI(t, http.StatusOK, `{"success":true}`)

	require.NoError(t, client.DeleteAddressBookEntry(context.Background(), "a1"))
	assert.Equal(t, "DELETE /api/address-book/a1", rec.last(t).line())
}

func TestAddressBookEntryNotFound(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusNotFound, `{"error":"Address book entry not found"}`)
	ctx := context.Background()

	_, err := client.UpdateAddressBookEntry(ctx, "a1", keeperhub.AddressBookInput{Label: ptr("Ops")})
	requireAPIError(t, err, http.StatusNotFound, "Address book entry not found")
	assert.True(t, keeperhub.IsNotFound(client.DeleteAddressBookEntry(ctx, "a1")))
}

func TestAddressBookValidationErrors(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusBadRequest, `{"error":"Invalid Ethereum address format"}`)
	ctx := context.Background()

	_, err := client.CreateAddressBookEntry(ctx, keeperhub.AddressBookInput{Label: ptr("x"), Address: ptr("0x1")})
	requireAPIError(t, err, http.StatusBadRequest, "Invalid Ethereum address format")
	_, err = client.UpdateAddressBookEntry(ctx, "a1", keeperhub.AddressBookInput{Address: ptr("0x1")})
	requireAPIError(t, err, http.StatusBadRequest, "Invalid Ethereum address format")
}

func TestCreateAddressBookEntry_DuplicateAddressIsAConflict(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusConflict, `{"error":"This address is already in your address book."}`)

	_, err := client.CreateAddressBookEntry(context.Background(), keeperhub.AddressBookInput{Label: ptr("x"), Address: ptr("0x00000000000000000000000000000000000000aa")})

	assert.True(t, keeperhub.IsConflict(err))
}

func TestGetAddressBookEntry_ListErrorPassesThrough(t *testing.T) {
	client, _ := fakeAPI(t, http.StatusUnauthorized, `{"error":"Unauthorized"}`)

	_, err := client.GetAddressBookEntry(context.Background(), "a1")

	assert.True(t, keeperhub.IsUnauthorized(err))
}

func TestUpdateAddressBookEntry_IsRetriedAfterAServerError(t *testing.T) {
	srv, calls := statusServer(t, http.StatusBadGateway, "", 1)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	_, err := client.UpdateAddressBookEntry(context.Background(), "a1", keeperhub.AddressBookInput{Label: ptr("Ops")})

	require.NoError(t, err)
	assert.Equal(t, int32(2), calls.Load(), "the same update twice leaves the same entry")
}

func TestCreateAddressBookEntry_IsNotRetriedAfterAServerError(t *testing.T) {
	srv, calls := statusServer(t, http.StatusBadGateway, "", 1)
	client := newClient(t, keeperhub.ClientOptions{Host: srv.URL})
	keeperhub.SetRetryWaitForTest(client, time.Millisecond)

	_, err := client.CreateAddressBookEntry(context.Background(), keeperhub.AddressBookInput{Label: ptr("x"), Address: ptr("0x00000000000000000000000000000000000000aa")})

	require.Error(t, err)
	assert.Equal(t, int32(1), calls.Load())
}
