package keeperhub_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	keeperhub "github.com/keeperhub/keeperhub-go"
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

func requireEqual(t *testing.T, want bool, a, b keeperhub.WorkflowDefinition) {
	t.Helper()
	got, err := keeperhub.EqualDefinitions(a, b)
	require.NoError(t, err)
	require.Equal(t, want, got, "nodes %s\nedges %s", b.Nodes, b.Edges)
	got, err = keeperhub.EqualDefinitions(b, a)
	require.NoError(t, err)
	require.Equal(t, want, got, "equality is symmetric")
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
