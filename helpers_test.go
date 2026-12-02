package keeperhub_test

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"testing"

	keeperhub "github.com/keeperhub/keeperhub-go"
	"github.com/stretchr/testify/require"
)

// captured is one request as a test server saw it.
type captured struct {
	method string
	uri    string
	header http.Header
	body   []byte
	err    error
}

// line is the request's method and URI, such as "GET /api/projects".
func (c captured) line() string { return c.method + " " + c.uri }

// json decodes the request body; it runs on the test goroutine.
func (c captured) json(t *testing.T) map[string]any {
	t.Helper()
	require.NoError(t, c.err)
	var body map[string]any
	require.NoError(t, json.Unmarshal(c.body, &body))
	return body
}

// capture records requests from server handlers. Handlers never assert; the
// test goroutine reads and asserts afterwards.
type capture struct {
	mu   sync.Mutex
	reqs []captured
}

func (c *capture) record(r *http.Request) {
	body, err := io.ReadAll(r.Body)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reqs = append(c.reqs, captured{r.Method, r.URL.RequestURI(), r.Header.Clone(), body, err})
}

func (c *capture) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.reqs)
}

func (c *capture) last(t *testing.T) captured {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	require.NotEmpty(t, c.reqs, "the server saw no request")
	return c.reqs[len(c.reqs)-1]
}

// newClient builds a client and fails the test when opts are refused.
func newClient(t *testing.T, opts keeperhub.ClientOptions) *keeperhub.Client {
	t.Helper()
	client, err := keeperhub.NewClient(opts)
	require.NoError(t, err)
	return client
}

func ptr[T any](v T) *T { return &v }
