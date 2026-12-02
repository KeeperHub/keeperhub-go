package keeperhub

// Cloudflare Access environment variables. CF_ACCESS_CLIENT_ID with
// CF_ACCESS_CLIENT_SECRET is a service token pair; CF_AUTHORIZATION carries
// the cf_authorization JWT from an interactive Cloudflare Access login. Both
// are sent when set; Cloudflare Access accepts either.
const (
	envCFAccessClientID     = "CF_ACCESS_CLIENT_ID"
	envCFAccessClientSecret = "CF_ACCESS_CLIENT_SECRET"
	envCFAuthorization      = "CF_AUTHORIZATION"
)

// MergeCloudflareAccessEnv returns base with Cloudflare Access headers added
// from the environment that getenv reads, usually os.Getenv. Environment
// values replace base entries with the same name, whatever their case, and
// CF_AUTHORIZATION is appended to an existing Cookie header. The service
// token headers are only added when both the ID and the secret are set.
// base is not modified, and is returned as is when no variable is set.
func MergeCloudflareAccessEnv(getenv func(string) string, base map[string]string) map[string]string {
	id := getenv(envCFAccessClientID)
	secret := getenv(envCFAccessClientSecret)
	cookie := getenv(envCFAuthorization)

	if id == "" && secret == "" && cookie == "" {
		return base
	}

	overlay := make(map[string]string, 3)
	if id != "" && secret != "" {
		overlay["CF-Access-Client-Id"] = id
		overlay["CF-Access-Client-Secret"] = secret
	}
	if cookie != "" {
		pair := "CF_Authorization=" + cookie
		if existing := lookupHeader(base, "Cookie"); existing != "" {
			pair = existing + "; " + pair
		}
		overlay["Cookie"] = pair
	}
	return MergeHeaders(base, overlay)
}
