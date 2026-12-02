package keeperhub

import "strings"

// MergeHeaders returns a new map holding base and overlay, where an overlay
// entry replaces every base entry whose name matches it case-insensitively.
// Neither argument is modified.
func MergeHeaders(base, overlay map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(overlay))
	for name, value := range base {
		out[name] = value
	}
	for name, value := range overlay {
		for existing := range out {
			if strings.EqualFold(existing, name) {
				delete(out, existing)
			}
		}
		out[name] = value
	}
	return out
}

// lookupHeader returns the value of the first entry in m whose name matches
// name case-insensitively.
func lookupHeader(m map[string]string, name string) string {
	for key, value := range m {
		if strings.EqualFold(key, name) {
			return value
		}
	}
	return ""
}
