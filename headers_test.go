package keeperhub_test

import (
	"testing"

	keeperhub "github.com/keeperhub/keeperhub-go"
	"github.com/stretchr/testify/assert"
)

func TestMergeHeaders_OverlayReplacesWhateverTheCase(t *testing.T) {
	base := map[string]string{"x-custom": "base", "cookie": "a=1", "Cookie": "b=2", "Keep": "kept"}
	overlay := map[string]string{"X-Custom": "overlay", "COOKIE": "c=3"}

	out := keeperhub.MergeHeaders(base, overlay)

	assert.Equal(t, map[string]string{"X-Custom": "overlay", "COOKIE": "c=3", "Keep": "kept"}, out)
}

func TestMergeHeaders_DoesNotModifyInputs(t *testing.T) {
	base := map[string]string{"a": "1"}
	overlay := map[string]string{"A": "2"}

	out := keeperhub.MergeHeaders(base, overlay)
	out["B"] = "3"

	assert.Equal(t, map[string]string{"a": "1"}, base)
	assert.Equal(t, map[string]string{"A": "2"}, overlay)
}

func TestMergeHeaders_NilInputs(t *testing.T) {
	assert.Empty(t, keeperhub.MergeHeaders(nil, nil))
	assert.Equal(t, map[string]string{"A": "1"}, keeperhub.MergeHeaders(nil, map[string]string{"A": "1"}))
	assert.Equal(t, map[string]string{"A": "1"}, keeperhub.MergeHeaders(map[string]string{"A": "1"}, nil))
}
