package keeperhub_test

import (
	"testing"

	keeperhub "github.com/keeperhub/keeperhub-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultHost(t *testing.T) {
	assert.Equal(t, "app.keeperhub.com", keeperhub.DefaultHost)
}

func TestParseBaseURL(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"bare hostname adds https scheme", "localhost:3000", "https://localhost:3000"},
		{"http scheme preserved unchanged", "http://127.0.0.1:54321", "http://127.0.0.1:54321"},
		{"https scheme preserved unchanged", "https://app.keeperhub.com", "https://app.keeperhub.com"},
		{"bare domain adds https scheme", "app.keeperhub.com", "https://app.keeperhub.com"},
		{"bare hostname trailing slash stripped", "localhost:3000/", "https://localhost:3000"},
		{"http scheme with trailing slash stripped", "http://localhost:3000/", "http://localhost:3000"},
		{"scheme case is normalised", "HTTPS://app.keeperhub.com", "https://app.keeperhub.com"},
		{"path prefix kept", "https://proxy.example.com/keeperhub/", "https://proxy.example.com/keeperhub"},
		{"ipv6 literal", "http://[::1]:3000", "http://[::1]:3000"},
		{"bare bracketed ipv6", "[::1]:3000", "https://[::1]:3000"},
		{"empty port is left to the parser", "localhost:", "https://localhost:"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := keeperhub.ParseBaseURL(tt.input)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.String())
		})
	}
}

func TestParseBaseURL_Rejects(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"empty", "", "host is empty"},
		{"other scheme", "ftp://app.keeperhub.com", "scheme must be http or https"},
		{"javascript scheme", "javascript://app.keeperhub.com", "scheme must be http or https"},
		{"user info", "https://user:hunter2@app.keeperhub.com", "user info"},
		{"bare user info", "user@app.keeperhub.com", "user info"},
		{"query", "https://app.keeperhub.com?org=1", "query"},
		{"empty query", "https://app.keeperhub.com/?", "query"},
		{"fragment", "https://app.keeperhub.com#x", "fragment"},
		{"empty fragment", "https://app.keeperhub.com/#", "fragment"},
		{"no host", "https://", "host name is empty"},
		{"path only", "http:///api", "host name is empty"},
		{"bad port", "app.keeperhub.com:99x", "invalid host"},
		{"word after colon", "app.keeperhub.com:port", "invalid host"},
		{"space", "app keeperhub.com", "invalid host"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := keeperhub.ParseBaseURL(tt.input)

			assert.Nil(t, got)
			require.ErrorIs(t, err, keeperhub.ErrInvalidHost)
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestParseBaseURL_MalformedSchemeIsRejected(t *testing.T) {
	for _, input := range []string{"http:/localhost", "https:/app.keeperhub.com", "https:example.com", "http:localhost:3000", "mailto:ops.example.com"} {
		t.Run(input, func(t *testing.T) {
			got, err := keeperhub.ParseBaseURL(input)

			assert.Nil(t, got, "a malformed scheme is not taken as a host")
			require.ErrorIs(t, err, keeperhub.ErrInvalidHost)
			require.ErrorContains(t, err, "the scheme is malformed")
		})
	}
}

func TestParseBaseURL_HostCredentialsAreIdentified(t *testing.T) {
	for _, input := range []string{
		"https://user:hunter2@app.keeperhub.com",
		"user@app.keeperhub.com",
		"user:hunter2@keeperhub.example.com",
		"https://user:hunter2@app.keeperhub.com:port",
		"ftp://user:hunter2@app.keeperhub.com",
		"user:hunter2@app.keeperhub.com/path?x=1",
		"user:hunter2@app.keeperhub.com://x",
	} {
		t.Run(input, func(t *testing.T) {
			_, err := keeperhub.ParseBaseURL(input)

			require.ErrorIs(t, err, keeperhub.ErrHostCredentials)
			require.ErrorIs(t, err, keeperhub.ErrInvalidHost)
			assert.NotContains(t, err.Error(), "hunter2")
			assert.NotContains(t, err.Error(), "keeperhub.com")
		})
	}
	_, err := keeperhub.ParseBaseURL("ftp://app.keeperhub.com")
	require.ErrorIs(t, err, keeperhub.ErrInvalidHost)
	assert.NotErrorIs(t, err, keeperhub.ErrHostCredentials, "only user info is a credentials error")
}

func TestParseBaseURL_ErrorsNeverEchoTheInput(t *testing.T) {
	inputs := []string{
		"https://user:hunter2@app.keeperhub.com",
		"https://user:hunter2@app.keeperhub.com:bad",
		"hunter2.example.com:hunter2",
		"hunter2 example.com",
		"https://app.keeperhub.com/hunter2?hunter2=1",
		"https://app.keeperhub.com/#hunter2",
		"https://[hunter2",
		"https://app.keeperhub.com/%zzhunter2",
	}
	for _, input := range inputs {
		t.Run(input, func(t *testing.T) {
			_, err := keeperhub.ParseBaseURL(input)

			require.Error(t, err)
			assert.NotContains(t, err.Error(), "hunter2")
			assert.NotContains(t, err.Error(), "app.keeperhub.com")
		})
	}
}

func TestParseBaseURL_AtSignInPathIsNotUserInfo(t *testing.T) {
	got, err := keeperhub.ParseBaseURL("https://app.keeperhub.com/path@x")

	require.NoError(t, err, "an @ after the first / belongs to the path")
	assert.Equal(t, "https://app.keeperhub.com/path@x", got.String())
}

func TestParseBaseURL_UnbracketedIPv6HasItsOwnReason(t *testing.T) {
	for _, input := range []string{"fe80::1", "::1", "http://fe80::1", "https://2001:db8::1/path"} {
		t.Run(input, func(t *testing.T) {
			_, err := keeperhub.ParseBaseURL(input)

			require.ErrorIs(t, err, keeperhub.ErrInvalidHost)
			require.ErrorContains(t, err, "IPv6 addresses must be in brackets")
		})
	}
}

func TestParseBaseURL_ExtraPortIsRejected(t *testing.T) {
	for _, input := range []string{"app.example:80:80", "https://app.example:80:80/path", "[::1]:80:80", "http://[::1]:3000:1"} {
		t.Run(input, func(t *testing.T) {
			_, err := keeperhub.ParseBaseURL(input)

			require.ErrorIs(t, err, keeperhub.ErrInvalidHost)
			require.ErrorContains(t, err, "a host can have at most one port")
		})
	}
}
