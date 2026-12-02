package keeperhub

import (
	"errors"
	"fmt"
	"net/url"
)

// ErrInvalidID is returned, wrapped, for an id that cannot be a path segment.
var ErrInvalidID = errors.New("keeperhub: invalid id")

// escapeID path-escapes id after rejecting an empty id, "." and "..".
func escapeID(id string) (string, error) {
	if id == "" || id == "." || id == ".." {
		return "", fmt.Errorf("%w %q", ErrInvalidID, id)
	}
	return url.PathEscape(id), nil
}
