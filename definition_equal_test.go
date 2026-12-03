package keeperhub_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	keeperhub "github.com/keeperhub/keeperhub-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const fixturesDir = "testdata/workflow-canonical"

// sanitizerRewrites are the fixture cases whose stored definition differs
// structurally from the input, because the server adds condition ids or
// normalizes operators.
var sanitizerRewrites = map[string]bool{
	"condition-no-ids": true,
	"edges-ui-fields":  true,
}

func fixtureCases(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(fixturesDir)
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	require.NotEmpty(t, names)
	return names
}

func readDefinition(t *testing.T, name, file string) keeperhub.WorkflowDefinition {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixturesDir, name, file))
	require.NoError(t, err)
	var def keeperhub.WorkflowDefinition
	require.NoError(t, json.Unmarshal(raw, &def))
	return def
}

// decodeArray decodes a JSON array of objects with numbers kept as json.Number.
func decodeArray(t *testing.T, raw json.RawMessage) []any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var items []any
	require.NoError(t, dec.Decode(&items))
	return items
}

// encodeReversed encodes v with every object's keys in reverse order.
func encodeReversed(t *testing.T, v any) json.RawMessage {
	t.Helper()
	var b bytes.Buffer
	var write func(v any)
	write = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(x))
			for key := range x {
				keys = append(keys, key)
			}
			sort.Sort(sort.Reverse(sort.StringSlice(keys)))
			b.WriteByte('{')
			for i, key := range keys {
				if i > 0 {
					b.WriteByte(',')
				}
				write(key)
				b.WriteByte(':')
				write(x[key])
			}
			b.WriteByte('}')
		case []any:
			b.WriteByte('[')
			for i, item := range x {
				if i > 0 {
					b.WriteByte(',')
				}
				write(item)
			}
			b.WriteByte(']')
		default:
			encoded, err := json.Marshal(x)
			require.NoError(t, err)
			b.Write(encoded)
		}
	}
	write(v)
	return b.Bytes()
}

// rewriteNumbers gives every number without an exponent an "e0" suffix.
func rewriteNumbers(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for key, value := range x {
			x[key] = rewriteNumbers(value)
		}
	case []any:
		for i, item := range x {
			x[i] = rewriteNumbers(item)
		}
	case json.Number:
		if !strings.ContainsAny(string(x), "eE") {
			return json.Number(string(x) + "e0")
		}
	}
	return v
}

// variant decodes def, lets change edit the nodes and edges in place and
// encodes the result with reversed key order.
func variant(t *testing.T, def keeperhub.WorkflowDefinition, change func(nodes, edges []any)) keeperhub.WorkflowDefinition {
	t.Helper()
	nodes, edges := decodeArray(t, def.Nodes), decodeArray(t, def.Edges)
	change(nodes, edges)
	return keeperhub.WorkflowDefinition{Nodes: encodeReversed(t, nodes), Edges: encodeReversed(t, edges)}
}

func objects(items []any) []map[string]any {
	out := make([]map[string]any, len(items))
	for i, item := range items {
		out[i] = item.(map[string]any)
	}
	return out
}

// requireEqual checks EqualDefinitions both ways and that DefinitionDifferences agrees.
func requireEqual(t *testing.T, want bool, a, b keeperhub.WorkflowDefinition) {
	t.Helper()
	got, err := keeperhub.EqualDefinitions(a, b)
	require.NoError(t, err)
	require.Equal(t, want, got, "nodes %s\nedges %s", b.Nodes, b.Edges)
	got, err = keeperhub.EqualDefinitions(b, a)
	require.NoError(t, err)
	require.Equal(t, want, got, "equality is symmetric")
	differences, err := keeperhub.DefinitionDifferences(a, b)
	require.NoError(t, err)
	require.Equal(t, want, len(differences) == 0, "differences %v", differences)
}

func TestEqualDefinitions_Fixtures(t *testing.T) {
	sameDefinition := map[string]func(nodes, edges []any){
		"keys reordered": func(nodes, edges []any) {},
		"positions changed": func(nodes, edges []any) {
			for i, node := range objects(nodes) {
				node["position"] = map[string]any{"x": json.Number("12.5"), "y": json.Number(strings.Repeat("9", i+1))}
			}
		},
		"status changed": func(nodes, edges []any) {
			for i, node := range objects(nodes) {
				node["data"].(map[string]any)["status"] = []string{"running", "error", "success"}[i%3]
			}
		},
		"UI-only keys changed": func(nodes, edges []any) {
			for _, node := range objects(nodes) {
				node["selected"] = true
				node["dragging"] = false
				node["measured"] = map[string]any{"width": json.Number("240"), "height": json.Number("80")}
			}
			for _, edge := range objects(edges) {
				edge["animated"] = true
				edge["selected"] = true
				edge["style"] = map[string]any{"stroke": "#fff"}
				edge["type"] = "smoothstep"
			}
		},
		"numbers rewritten": func(nodes, edges []any) {
			rewriteNumbers(nodes)
			rewriteNumbers(edges)
		},
	}
	differentDefinition := map[string]func(nodes, edges []any){
		"config value changed": func(nodes, edges []any) {
			config := objects(nodes)[len(nodes)-1]["data"].(map[string]any)["config"].(map[string]any)
			config["actionType"] = "changed/action"
		},
		"edge target changed": func(nodes, edges []any) {
			objects(edges)[0]["target"] = "elsewhere"
		},
		"node order changed": func(nodes, edges []any) {
			nodes[0], nodes[1] = nodes[1], nodes[0]
		},
	}

	for _, name := range fixtureCases(t) {
		t.Run(name, func(t *testing.T) {
			canonical := readDefinition(t, name, "canonical.json")
			requireEqual(t, true, canonical, canonical)
			for change, edit := range sameDefinition {
				t.Run(change, func(t *testing.T) {
					requireEqual(t, true, canonical, variant(t, canonical, edit))
				})
			}
			for change, edit := range differentDefinition {
				t.Run(change, func(t *testing.T) {
					requireEqual(t, false, canonical, variant(t, canonical, edit))
				})
			}
			t.Run("input", func(t *testing.T) {
				requireEqual(t, !sanitizerRewrites[name], canonical, readDefinition(t, name, "input.json"))
			})
		})
	}
}

func TestEqualDefinitions(t *testing.T) {
	tests := []struct {
		name   string
		a, b   string
		equals bool
	}{
		{"integer forms", `[{"data":{"n":1}}]`, `[{"data":{"n":1.0e0}}]`, true},
		{"fraction forms", `[{"data":{"n":0.5}}]`, `[{"data":{"n":5E-1}}]`, true},
		{"negative zero", `[{"data":{"n":-0}}]`, `[{"data":{"n":0}}]`, true},
		{"integers past 2^53 round like JSON.parse", `[{"data":{"n":9007199254740993}}]`, `[{"data":{"n":9007199254740992}}]`, true},
		{"large integers round like JSON.parse", `[{"data":{"n":12345678901234567890}}]`, `[{"data":{"n":12345678901234567000}}]`, true},
		{"long fractions round like JSON.parse", `[{"data":{"n":0.1000000000000000055511151231257827}}]`, `[{"data":{"n":0.1}}]`, true},
		{"distinct doubles differ", `[{"data":{"n":9007199254740992}}]`, `[{"data":{"n":9007199254740994}}]`, false},
		{"trailing zeros", `[{"data":{"n":100}}]`, `[{"data":{"n":1.000e+2}}]`, true},
		{"leading zeros in a fraction", `[{"data":{"n":0.0015}}]`, `[{"data":{"n":15e-4}}]`, true},
		{"negative values", `[{"data":{"n":-1.5}}]`, `[{"data":{"n":-15E-1}}]`, true},
		{"sign matters", `[{"data":{"n":-1.5}}]`, `[{"data":{"n":1.5}}]`, false},
		{"underflow is zero like JSON.parse", `[{"data":{"n":1e-400}}]`, `[{"data":{"n":0}}]`, true},
		{"negative underflow is zero", `[{"data":{"n":-1e-99999999999999999999}}]`, `[{"data":{"n":0}}]`, true},
		{"smallest subnormal rounds up", `[{"data":{"n":2.5e-324}}]`, `[{"data":{"n":5e-324}}]`, true},
		{"lone surrogate reads as U+FFFD", `[{"data":{"s":"\ud800"}}]`, `[{"data":{"s":"\ufffd"}}]`, true},
		{"array with an extra item", `[{"data":{"l":[1]}}]`, `[{"data":{"l":[1,2]}}]`, false},
		{"extra node", `[{"id":"a"}]`, `[{"id":"a"},{"id":"b"}]`, false},
		{"number is not a string", `[{"data":{"n":1}}]`, `[{"data":{"n":"1"}}]`, false},
		{"null is not missing", `[{"id":"a","data":null}]`, `[{"id":"a"}]`, false},
		{"missing type differs", `[{"id":"a","type":"action"}]`, `[{"id":"a"}]`, false},
		{"node status dropped only at data level", `[{"data":{"config":{"status":"x"}}}]`, `[{"data":{"config":{"status":"y"}}}]`, false},
		{"array order kept", `[{"data":{"l":[1,2]}}]`, `[{"data":{"l":[2,1]}}]`, false},
		{"object is not array", `[{"data":{"l":{}}}]`, `[{"data":{"l":[]}}]`, false},
		{"extra data key", `[{"data":{"a":1}}]`, `[{"data":{"a":1,"b":2}}]`, false},
		{"non-object items compare as they are", `["a",1,null]`, `["a",1.0,null]`, true},
		{"non-array nodes compare as they are", `{"a":1}`, `{"a":1}`, true},
		{"non-array nodes differ from an array", `{}`, `[]`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			edges := json.RawMessage(`[]`)
			requireEqual(t, tc.equals,
				keeperhub.WorkflowDefinition{Nodes: json.RawMessage(tc.a), Edges: edges},
				keeperhub.WorkflowDefinition{Nodes: json.RawMessage(tc.b), Edges: edges})
		})
	}
}

func TestEqualDefinitions_EdgeKeys(t *testing.T) {
	tests := []struct {
		name   string
		a, b   string
		equals bool
	}{
		{"sourceHandle differs", `[{"id":"e1","sourceHandle":"true"}]`, `[{"id":"e1","sourceHandle":"false"}]`, false},
		{"targetHandle differs", `[{"id":"e1","targetHandle":"in"}]`, `[{"id":"e1","targetHandle":"out"}]`, false},
		{"null handle is not missing", `[{"id":"e1","targetHandle":null}]`, `[{"id":"e1"}]`, false},
		{"source differs", `[{"id":"e1","source":"a"}]`, `[{"id":"e1","source":"b"}]`, false},
		{"id differs", `[{"id":"e1"}]`, `[{"id":"e2"}]`, false},
		{"UI keys ignored", `[{"id":"e1","animated":true,"label":"x"}]`, `[{"id":"e1"}]`, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			nodes := json.RawMessage(`[]`)
			requireEqual(t, tc.equals,
				keeperhub.WorkflowDefinition{Nodes: nodes, Edges: json.RawMessage(tc.a)},
				keeperhub.WorkflowDefinition{Nodes: nodes, Edges: json.RawMessage(tc.b)})
		})
	}
}

func TestEqualDefinitions_EdgeDataIsKeptWhole(t *testing.T) {
	nodes := json.RawMessage(`[]`)
	a := keeperhub.WorkflowDefinition{Nodes: nodes, Edges: json.RawMessage(`[{"id":"e1","data":{"status":"a"},"label":"x"}]`)}
	b := keeperhub.WorkflowDefinition{Nodes: nodes, Edges: json.RawMessage(`[{"id":"e1","data":{"status":"b"},"label":"y"}]`)}

	requireEqual(t, false, a, b)
}

func TestEqualDefinitions_RejectsInvalidJSON(t *testing.T) {
	valid := json.RawMessage(`[]`)
	tests := map[string]keeperhub.WorkflowDefinition{
		"empty nodes":         {Nodes: nil, Edges: valid},
		"blank edges":         {Nodes: valid, Edges: json.RawMessage(" \n")},
		"malformed nodes":     {Nodes: json.RawMessage(`[{]`), Edges: valid},
		"trailing data edges": {Nodes: valid, Edges: json.RawMessage(`[] []`)},
		"overflowing node":    {Nodes: json.RawMessage(`[{"data":{"n":1e400}}]`), Edges: valid},
		"overflowing edge":    {Nodes: valid, Edges: json.RawMessage(`[{"data":{"n":-1e99999999999999999999}}]`)},
	}
	for name, def := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := keeperhub.EqualDefinitions(def, keeperhub.WorkflowDefinition{Nodes: valid, Edges: valid})
			require.Error(t, err)
			_, err = keeperhub.EqualDefinitions(keeperhub.WorkflowDefinition{Nodes: valid, Edges: valid}, def)
			require.Error(t, err)
		})
	}
}

func TestEqualDefinitions_NamesAnOverflowingNumber(t *testing.T) {
	valid := json.RawMessage(`[]`)

	_, err := keeperhub.EqualDefinitions(
		keeperhub.WorkflowDefinition{Nodes: json.RawMessage(`[{"data":{"n":1e400}}]`), Edges: valid},
		keeperhub.WorkflowDefinition{Nodes: valid, Edges: valid})

	require.ErrorContains(t, err, "decoding nodes: number 1e400 is out of range")
}

// nodeDefs builds a definition pair that differs only in nodes.
func nodeDefs(a, b string) (keeperhub.WorkflowDefinition, keeperhub.WorkflowDefinition) {
	edges := json.RawMessage(`[]`)
	return keeperhub.WorkflowDefinition{Nodes: json.RawMessage(a), Edges: edges},
		keeperhub.WorkflowDefinition{Nodes: json.RawMessage(b), Edges: edges}
}

func TestDefinitionDifferences(t *testing.T) {
	added, removed, changed := keeperhub.DifferenceAdded, keeperhub.DifferenceRemoved, keeperhub.DifferenceChanged
	tests := []struct {
		name string
		a, b string
		want []keeperhub.DefinitionDifference
	}{
		{"key added", `[{"data":{}}]`, `[{"data":{"label":"x"}}]`, []keeperhub.DefinitionDifference{{"nodes[0].data.label", added}}},
		{"key removed", `[{"data":{"label":"x"}}]`, `[{"data":{}}]`, []keeperhub.DefinitionDifference{{"nodes[0].data.label", removed}}},
		{"value changed", `[{"data":{"n":1}}]`, `[{"data":{"n":2}}]`, []keeperhub.DefinitionDifference{{"nodes[0].data.n", changed}}},
		{"type changed", `[{"data":{"l":{}}}]`, `[{"data":{"l":[]}}]`, []keeperhub.DefinitionDifference{{"nodes[0].data.l", changed}}},
		{"scalar became object", `[{"data":{"l":1}}]`, `[{"data":{"l":{"a":1}}}]`, []keeperhub.DefinitionDifference{{"nodes[0].data.l", changed}}},
		{"null is not missing", `[{"id":"a","data":null}]`, `[{"id":"a"}]`, []keeperhub.DefinitionDifference{{"nodes[0].data", removed}}},
		{"array item added", `[{"data":{"l":[1]}}]`, `[{"data":{"l":[1,2]}}]`, []keeperhub.DefinitionDifference{{"nodes[0].data.l[1]", added}}},
		{"array item removed", `[{"id":"a"},{"id":"b"}]`, `[{"id":"a"}]`, []keeperhub.DefinitionDifference{{"nodes[1]", removed}}},
		{"node order", `[{"id":"a"},{"id":"b"}]`, `[{"id":"b"},{"id":"a"}]`, []keeperhub.DefinitionDifference{{"nodes[0].id", changed}, {"nodes[1].id", changed}}},
		{"quoted keys", `[{"data":{"a.b":1,"":1,"x-y":1,"$ok_1":1}}]`, `[{"data":{"a.b":2,"":2,"x-y":2,"$ok_1":2}}]`, []keeperhub.DefinitionDifference{
			{`nodes[0].data[""]`, changed}, {"nodes[0].data.$ok_1", changed}, {`nodes[0].data["a.b"]`, changed}, {`nodes[0].data["x-y"]`, changed},
		}},
		{"non-array nodes", `{}`, `[]`, []keeperhub.DefinitionDifference{{"nodes", changed}}},
		{"ignored keys", `[{"id":"a","position":{"x":1},"data":{"status":"ok"}}]`, `[{"id":"a","selected":true,"data":{}}]`, nil},
		{"numbers as float64", `[{"data":{"n":9007199254740993,"z":-0}}]`, `[{"data":{"n":9007199254740992,"z":0}}]`, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, b := nodeDefs(tc.a, tc.b)
			got, err := keeperhub.DefinitionDifferences(a, b)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestDefinitionDifferences_Edges(t *testing.T) {
	nodes := json.RawMessage(`[{"id":"a"}]`)
	a := keeperhub.WorkflowDefinition{Nodes: nodes, Edges: json.RawMessage(`[{"id":"e1","source":"a","target":"b","label":"x"},{"id":"e2"}]`)}
	b := keeperhub.WorkflowDefinition{Nodes: json.RawMessage(`[{"id":"z"}]`), Edges: json.RawMessage(`[{"id":"e1","source":"a","target":"c","sourceHandle":"true"}]`)}

	got, err := keeperhub.DefinitionDifferences(a, b)
	require.NoError(t, err)

	require.Equal(t, []keeperhub.DefinitionDifference{
		{"nodes[0].id", keeperhub.DifferenceChanged},
		{"edges[0].sourceHandle", keeperhub.DifferenceAdded},
		{"edges[0].target", keeperhub.DifferenceChanged},
		{"edges[1]", keeperhub.DifferenceRemoved},
	}, got, "nodes come before edges and keys are sorted")
}

func TestDefinitionDifferences_Fixtures(t *testing.T) {
	for _, name := range fixtureCases(t) {
		t.Run(name, func(t *testing.T) {
			canonical := readDefinition(t, name, "canonical.json")
			got, err := keeperhub.DefinitionDifferences(canonical, variant(t, canonical, func(nodes, edges []any) {
				for _, node := range objects(nodes) {
					node["position"] = map[string]any{"x": json.Number("1")}
				}
			}))
			require.NoError(t, err)
			require.Empty(t, got)
		})
	}

	got, err := keeperhub.DefinitionDifferences(readDefinition(t, "edges-ui-fields", "input.json"), readDefinition(t, "edges-ui-fields", "canonical.json"))
	require.NoError(t, err)
	require.Equal(t, []keeperhub.DefinitionDifference{
		{"nodes[1].data.config.conditionConfig.group.id", keeperhub.DifferenceAdded},
		{"nodes[1].data.config.conditionConfig.group.rules[0].id", keeperhub.DifferenceAdded},
	}, got, "the server adds condition ids")
}

func TestDefinitionDifferences_Cap(t *testing.T) {
	items := make([]string, 0, 150)
	for i := range 150 {
		items = append(items, fmt.Sprintf(`{"id":"n%d"}`, i))
	}
	a, b := nodeDefs("["+strings.Join(items, ",")+"]", `[]`)
	b.Edges = json.RawMessage(`[{"id":"e1"}]`)

	got, err := keeperhub.DefinitionDifferences(a, b)
	require.NoError(t, err)

	require.Len(t, got, keeperhub.MaxDefinitionDifferences, "edges add nothing once nodes reach the cap")
	assert.Equal(t, keeperhub.DefinitionDifference{Path: "nodes[0]", Kind: keeperhub.DifferenceRemoved}, got[0])
	assert.Equal(t, keeperhub.DefinitionDifference{Path: "nodes[99]", Kind: keeperhub.DifferenceRemoved}, got[99], "the first differences in order are kept")
}

func TestDefinitionDifferences_CapInsideAnObject(t *testing.T) {
	keys := make([]string, 0, 150)
	for i := range 150 {
		keys = append(keys, fmt.Sprintf(`"k%03d":%d`, i, i))
	}
	a, b := nodeDefs(`[{"data":{`+strings.Join(keys, ",")+`}},{"id":"extra"}]`, `[{"data":{}}]`)

	got, err := keeperhub.DefinitionDifferences(a, b)
	require.NoError(t, err)

	require.Len(t, got, keeperhub.MaxDefinitionDifferences)
	assert.Equal(t, "nodes[0].data.k099", got[99].Path)
}

func TestDefinitionDifferences_OrderIsStable(t *testing.T) {
	keys := make([]string, 0, 40)
	for i := range 40 {
		keys = append(keys, fmt.Sprintf(`"k%02d":%d`, i, i))
	}
	a, b := nodeDefs(`[{"data":{`+strings.Join(keys, ",")+`}}]`, `[{"data":{}}]`)

	first, err := keeperhub.DefinitionDifferences(a, b)
	require.NoError(t, err)
	require.Len(t, first, 40)
	for i, difference := range first {
		assert.Equal(t, fmt.Sprintf("nodes[0].data.k%02d", i), difference.Path)
	}
	for range 20 {
		again, err := keeperhub.DefinitionDifferences(a, b)
		require.NoError(t, err)
		require.Equal(t, first, again)
	}
}

func TestDefinitionDifferences_KeyQuoting(t *testing.T) {
	tests := []struct{ key, path string }{
		{"1a", `nodes[0].data["1a"]`},
		{"0", `nodes[0].data["0"]`},
		{"_a1", `nodes[0].data._a1`},
		{`x"].y["z`, `nodes[0].data["x\"].y[\"z"]`},
		{"a\nb\u0007", `nodes[0].data["a\nb\a"]`},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			key, err := json.Marshal(tc.key)
			require.NoError(t, err)
			a, b := nodeDefs(`[{"data":{`+string(key)+`:1}}]`, `[{"data":{`+string(key)+`:2}}]`)

			got, err := keeperhub.DefinitionDifferences(a, b)
			require.NoError(t, err)

			require.Equal(t, []keeperhub.DefinitionDifference{{Path: tc.path, Kind: keeperhub.DifferenceChanged}}, got)
		})
	}
}

// deepNodes nests depth objects under one node's data, each under a key of keyLen bytes.
func deepNodes(depth, keyLen int, leaf string) string {
	key := `"` + strings.Repeat("k", keyLen) + `":`
	return `[{"data":` + strings.Repeat("{"+key, depth) + leaf + strings.Repeat("}", depth) + `}]`
}

func TestDefinitionDifferences_LongPathsKeepTheirTail(t *testing.T) {
	a, b := nodeDefs(deepNodes(9000, 40, `{"leaf":1}`), deepNodes(9000, 40, `{"leaf":2}`))

	got, err := keeperhub.DefinitionDifferences(a, b)
	require.NoError(t, err)

	require.Len(t, got, 1)
	path := got[0].Path
	assert.LessOrEqual(t, len(path), 1024)
	assert.Regexp(t, `^\.\.\.(\.k{40})+\.leaf$`, path, "only whole steps follow the ellipsis")

	longKey := strings.Repeat("é", 2000) + "end"
	keyJSON, err := json.Marshal(longKey)
	require.NoError(t, err)
	a, b = nodeDefs(`[{"data":{`+string(keyJSON)+`:1}}]`, `[{"data":{}}]`)
	got, err = keeperhub.DefinitionDifferences(a, b)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.LessOrEqual(t, len(got[0].Path), 1024)
	assert.True(t, strings.HasPrefix(got[0].Path, `...[..."é`), got[0].Path)
	assert.True(t, utf8.ValidString(got[0].Path), "a path is never cut inside a character")
	assert.True(t, strings.HasSuffix(got[0].Path, `end"]`), got[0].Path)
}

// allocated returns the bytes f allocates.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestDefinitionDifferences_AllocationIsLinearInDepth(t *testing.T) {
	measure := func(depth int) uint64 {
		a, b := nodeDefs(deepNodes(depth, 64, "1"), deepNodes(depth, 64, "1"))
		return allocated(func() {
			equal, err := keeperhub.EqualDefinitions(a, b)
			require.NoError(t, err)
			require.True(t, equal)
			differences, err := keeperhub.DefinitionDifferences(a, b)
			require.NoError(t, err)
			require.Empty(t, differences)
		})
	}
	small, large := measure(2000), measure(4000)

	assert.Less(t, float64(large)/float64(small), 3.0, "twice the depth allocates %d bytes against %d", large, small)
}

// onePath returns the single path where data holds key with 1 against 2.
func onePath(t *testing.T, key string) string {
	t.Helper()
	keyJSON, err := json.Marshal(key)
	require.NoError(t, err)
	a, b := nodeDefs(`[{"data":{`+string(keyJSON)+`:1}}]`, `[{"data":{`+string(keyJSON)+`:2}}]`)
	got, err := keeperhub.DefinitionDifferences(a, b)
	require.NoError(t, err)
	require.Len(t, got, 1)
	return got[0].Path
}

func TestDefinitionDifferences_PathCut(t *testing.T) {
	// "nodes[0].data." is 14 bytes, so a plain key of 1010 bytes makes exactly 1024.
	fits := strings.Repeat("a", 1010)
	recipient := `"].config.recipient` + strings.Repeat("a", 996) + "amount"
	tests := []struct {
		name, key, want string
	}{
		{"exactly the limit is kept whole", fits, "nodes[0].data." + fits},
		{"one byte over drops whole leading steps", fits + "b", "...[0].data." + fits + "b"},
		{"steps that fit only without the ellipsis are dropped too", fits + "bcd", "....data." + fits + "bcd"},
		{"a cut path may use the full limit", fits + "bc", "...[0].data." + fits + "bc"},
		{"an over-long key keeps a quoted tail at the maximum", strings.Repeat("a", 5000), `...[..."` + strings.Repeat("a", 1014) + `"]`},
		{"escapes are never split", strings.Repeat("\x01", 2000), `...[..."` + strings.Repeat(`\x01`, 253) + `"]`},
		{"a key that looks like a path stays inside its quotes", recipient, `...[..."` + recipient[7:] + `"]`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := onePath(t, tc.key)

			require.Equal(t, tc.want, got)
			assert.LessOrEqual(t, len(got), 1024)
		})
	}
	assert.Len(t, onePath(t, strings.Repeat("a", 5000)), 1024, "the documented maximum is reached exactly")
	assert.Len(t, onePath(t, fits), 1024)
	assert.Len(t, onePath(t, fits+"bc"), 1024, "a cut path that lands on the limit keeps every step that fits")
}

func TestDefinitionDifferences_LongKeyInsideThePathIsDropped(t *testing.T) {
	keyJSON, err := json.Marshal(strings.Repeat("z", 5000))
	require.NoError(t, err)
	a, b := nodeDefs(`[{"data":{`+string(keyJSON)+`:{"x":1}}}]`, `[{"data":{`+string(keyJSON)+`:{"x":2}}}]`)

	got, err := keeperhub.DefinitionDifferences(a, b)
	require.NoError(t, err)

	require.Equal(t, []keeperhub.DefinitionDifference{{Path: "....x", Kind: keeperhub.DifferenceChanged}}, got)
}

func TestDefinitionDifferences_RenderingStaysSmall(t *testing.T) {
	// leafWith builds an object of 100 keys whose values come from value.
	leafWith := func(keyLen int, value int) string {
		keys := make([]string, 0, keeperhub.MaxDefinitionDifferences)
		for i := range keeperhub.MaxDefinitionDifferences {
			keys = append(keys, fmt.Sprintf(`"%s%03d":%d`, strings.Repeat("x", keyLen), i, value))
		}
		return "{" + strings.Join(keys, ",") + "}"
	}
	tests := map[string]struct{ depth, deepKeyLen, leafKeyLen int }{
		"deep paths": {depth: 9000, deepKeyLen: 40, leafKeyLen: 1},
		"long keys":  {depth: 1, deepKeyLen: 1, leafKeyLen: 50000},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			a, b := nodeDefs(deepNodes(tc.depth, tc.deepKeyLen, leafWith(tc.leafKeyLen, 1)), deepNodes(tc.depth, tc.deepKeyLen, leafWith(tc.leafKeyLen, 2)))
			equalCost := allocated(func() {
				_, err := keeperhub.EqualDefinitions(a, b)
				require.NoError(t, err)
			})
			var got []keeperhub.DefinitionDifference
			differencesCost := allocated(func() {
				var err error
				got, err = keeperhub.DefinitionDifferences(a, b)
				require.NoError(t, err)
			})

			require.Len(t, got, keeperhub.MaxDefinitionDifferences)
			for _, difference := range got {
				assert.LessOrEqual(t, len(difference.Path), 1024)
			}
			assert.Less(t, int64(differencesCost)-int64(equalCost), int64(1<<20),
				"rendering %d paths allocates %d bytes over the walk itself", keeperhub.MaxDefinitionDifferences, int64(differencesCost)-int64(equalCost))
		})
	}
}

func TestEqualDefinitions_IsFalseOnError(t *testing.T) {
	valid := json.RawMessage(`[]`)
	for _, nodes := range []string{`[{"data":{"n":1e400}}]`, `[{]`} {
		bad := keeperhub.WorkflowDefinition{Nodes: json.RawMessage(nodes), Edges: valid}
		same := bad
		equal, err := keeperhub.EqualDefinitions(bad, same)
		require.Error(t, err)
		assert.False(t, equal, nodes)
		equal, err = keeperhub.EqualDefinitions(keeperhub.WorkflowDefinition{Nodes: valid, Edges: valid}, bad)
		require.Error(t, err)
		assert.False(t, equal, nodes)
	}
}

func TestEqualDefinitions_OverflowErrorIsStable(t *testing.T) {
	a, b := nodeDefs(`[{"data":{"z":1e400,"m":3e400,"b":2e400,"q":4e400}}]`, `[]`)
	for range 30 {
		_, err := keeperhub.EqualDefinitions(a, b)
		require.ErrorContains(t, err, "number 2e400 is out of range")
	}
}

func TestDefinitionDifferences_FailsLikeEqualDefinitions(t *testing.T) {
	valid := keeperhub.WorkflowDefinition{Nodes: json.RawMessage(`[]`), Edges: json.RawMessage(`[]`)}
	for _, bad := range []keeperhub.WorkflowDefinition{
		{Nodes: nil, Edges: valid.Edges},
		{Nodes: json.RawMessage(`[{]`), Edges: valid.Edges},
		{Nodes: valid.Nodes, Edges: json.RawMessage(`[{"data":{"n":1e400}}]`)},
	} {
		_, equalErr := keeperhub.EqualDefinitions(bad, valid)
		_, err := keeperhub.DefinitionDifferences(bad, valid)
		require.Error(t, err)
		assert.Equal(t, equalErr.Error(), err.Error())
		_, err = keeperhub.DefinitionDifferences(valid, bad)
		require.Error(t, err)
	}
}
