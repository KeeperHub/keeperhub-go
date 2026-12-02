package keeperhub

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewClient_DefaultTransportTimeouts(t *testing.T) {
	c, err := NewClient(ClientOptions{})
	require.NoError(t, err)

	transport, ok := c.inner.HTTPClient.Transport.(*http.Transport)
	require.True(t, ok, "the default client uses an *http.Transport")
	assert.Equal(t, 60*time.Second, transport.ResponseHeaderTimeout)
	assert.Equal(t, 10*time.Second, transport.TLSHandshakeTimeout)
	assert.NotNil(t, transport.DialContext, "dialing has its own timeout")
	assert.NotNil(t, transport.Proxy, "proxy settings come from the environment")
	assert.Equal(t, defaultRetryMax, c.inner.RetryMax)
}

func TestNewClient_EmptyHostUsesDefault(t *testing.T) {
	c, err := NewClient(ClientOptions{})
	require.NoError(t, err)

	assert.Equal(t, "https://app.keeperhub.com", c.baseURL)
}

func TestNewClient_NormalisesHost(t *testing.T) {
	c, err := NewClient(ClientOptions{Host: "localhost:3000/"})
	require.NoError(t, err)

	assert.Equal(t, "https://localhost:3000", c.baseURL)
}

func TestNewClient_ResponseHeaderTimeoutSetsTheDefaultTransport(t *testing.T) {
	tests := []struct {
		name   string
		option time.Duration
		want   time.Duration
	}{
		{"zero means the default", 0, 60 * time.Second},
		{"negative means no limit", -1, 0},
		{"positive is used as is", 2 * time.Minute, 2 * time.Minute},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := NewClient(ClientOptions{ResponseHeaderTimeout: tc.option})
			require.NoError(t, err)

			transport, ok := c.inner.HTTPClient.Transport.(*http.Transport)
			require.True(t, ok)
			assert.Equal(t, tc.want, transport.ResponseHeaderTimeout)
		})
	}
}

func TestNewClient_ResponseHeaderTimeoutIgnoredWithInjectedClient(t *testing.T) {
	injected := &http.Transport{}
	c, err := NewClient(ClientOptions{HTTPClient: &http.Client{Transport: injected}, ResponseHeaderTimeout: time.Minute})
	require.NoError(t, err)

	assert.Same(t, injected, c.inner.HTTPClient.Transport)
	assert.Zero(t, injected.ResponseHeaderTimeout)
}
