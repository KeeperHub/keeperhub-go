package keeperhub

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// ErrInvalidID is returned, wrapped, for an id that cannot be a path segment.
var ErrInvalidID = errors.New("keeperhub: invalid id")

// ErrInvalidWorkflowKey is returned, wrapped, for a workflow key the API
// would refuse or that cannot be sent as a path.
var ErrInvalidWorkflowKey = errors.New("keeperhub: invalid workflow key")

// workflowKey is the key format the API accepts.
var workflowKey = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,127}$`)

// escapeID path-escapes id after rejecting an empty id, "." and "..".
func escapeID(id string) (string, error) {
	if id == "" || id == "." || id == ".." {
		return "", fmt.Errorf("%w %q", ErrInvalidID, id)
	}
	return url.PathEscape(id), nil
}

// ValidateWorkflowKey reports, as an error wrapping ErrInvalidWorkflowKey,
// whether key breaks the format ^[a-z0-9][a-z0-9._/-]{0,127}$ or has an
// empty, "." or ".." segment between slashes, which a proxy could fold into
// another path.
func ValidateWorkflowKey(key string) error {
	if !workflowKey.MatchString(key) {
		return fmt.Errorf("%w %q: use 1 to 128 of a-z, 0-9, '.', '_', '/' and '-', starting with a letter or digit", ErrInvalidWorkflowKey, key)
	}
	for _, segment := range strings.Split(key, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return fmt.Errorf("%w %q: no segment between slashes may be empty, \".\" or \"..\"", ErrInvalidWorkflowKey, key)
		}
	}
	return nil
}

// escapeWorkflowKey validates key and path-escapes each "/"-separated segment.
func escapeWorkflowKey(key string) (string, error) {
	if err := ValidateWorkflowKey(key); err != nil {
		return "", err
	}
	segments := strings.Split(key, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/"), nil
}
