package keeperhub

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	// nodeKeys and edgeKeys are the keys structural equality keeps.
	nodeKeys = []string{"id", "type", "data"}
	edgeKeys = []string{"id", "source", "target", "sourceHandle", "targetHandle", "data"}
)

// EqualDefinitions reports whether a and b are the same workflow definition.
// It keeps each node's id, type and data without data.status, and each
// edge's id, source, target, sourceHandle, targetHandle and data; every other
// key, such as a node's position, is UI state and ignored. Key order does not
// matter, array order does and null differs from a missing key.
//
// Numbers compare as the server stores them, as float64 values rounded to
// nearest: 1, 1.0 and 1e0 are equal, -0 equals 0, 9007199254740993 equals
// 9007199254740992 and 1e-400 equals 0. A string holding a lone UTF-16
// surrogate such as "\ud800" is read as U+FFFD, which the server keeps as is.
//
// It fails when nodes or edges are empty or not valid JSON, or hold a number
// too large for a float64, such as 1e400, which the server would store as null.
func EqualDefinitions(a, b WorkflowDefinition) (bool, error) {
	differences, err := definitionDifferences(a, b, 1, false)
	if err != nil {
		return false, err
	}
	return len(differences) == 0, nil
}

// MaxDefinitionDifferences caps how many differences DefinitionDifferences
// returns; a result of exactly this length may have been cut.
const MaxDefinitionDifferences = 100

// maxPathLen caps a rendered path, in bytes, "..." included.
const maxPathLen = 1 << 10

// ellipsis stands for the path steps, or the head of a key, a cut left out.
const ellipsis = "..."

// The kinds of a DefinitionDifference, read as if a were edited into b.
const (
	DifferenceAdded   = "added"
	DifferenceRemoved = "removed"
	DifferenceChanged = "changed"
)

// DefinitionDifference is one place where two definitions differ.
type DefinitionDifference struct {
	// Path locates the value, such as "nodes[3].data.config.x". A key that is
	// not a plain identifier is quoted, as in `nodes[0].data["a.b"]`, where
	// the server's issue paths write it bare.
	//
	// A path is at most 1024 bytes. A longer one drops whole leading steps
	// and starts with "..." instead, as in "...[3].config.x". When the last
	// key alone is too long, only the quoted end of it is kept, marked as
	// `[..."end of the key"]`, which no whole step can look like, as in
	// `...[..."end of the key"]`. A cut never splits a character or an
	// escape sequence.
	Path string
	// Kind is DifferenceAdded when only b has the value, DifferenceRemoved
	// when only a has it, and DifferenceChanged when both have different values.
	Kind string
}

// DefinitionDifferences lists where a, such as a local file, differs from b,
// such as the server's canonical form, under the rule EqualDefinitions uses,
// and fails in the same cases. Values of different types, and scalars that
// differ, are one change at their path; objects and arrays are compared
// inside. The order is fixed: nodes before edges, array items by index and
// object keys sorted. At most MaxDefinitionDifferences are returned.
func DefinitionDifferences(a, b WorkflowDefinition) ([]DefinitionDifference, error) {
	return definitionDifferences(a, b, MaxDefinitionDifferences, true)
}

// definitionDifferences stops once it has found limit differences, and
// renders their paths only when paths is set.
func definitionDifferences(a, b WorkflowDefinition, limit int, paths bool) ([]DefinitionDifference, error) {
	left, err := structuralDefinition(a)
	if err != nil {
		return nil, err
	}
	right, err := structuralDefinition(b)
	if err != nil {
		return nil, err
	}
	d := differ{limit: limit, paths: paths}
	d.compareRoot("nodes", left.nodes, right.nodes)
	d.compareRoot("edges", left.edges, right.edges)
	return d.found, nil
}

// structural is a definition with only what equality compares.
type structural struct{ nodes, edges any }

// structuralDefinition decodes d and keeps only what equality compares.
func structuralDefinition(d WorkflowDefinition) (structural, error) {
	nodes, err := decodeJSONValue(d.Nodes)
	if err != nil {
		return structural{}, fmt.Errorf("keeperhub: decoding nodes: %w", err)
	}
	edges, err := decodeJSONValue(d.Edges)
	if err != nil {
		return structural{}, fmt.Errorf("keeperhub: decoding edges: %w", err)
	}
	return structural{keepKeys(nodes, nodeKeys, true), keepKeys(edges, edgeKeys, false)}, nil
}

// decodeJSONValue decodes one JSON value, with numbers as float64.
func decodeJSONValue(raw json.RawMessage) (any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, errors.New("value is empty")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after the JSON value")
	}
	return toDoubles(v)
}

// toDoubles replaces every json.Number in v with its float64 value, parsed as
// JSON.parse does, and fails for one that overflows. It visits object keys in
// sorted order, so the error always names the same number.
func toDoubles(v any) (any, error) {
	switch x := v.(type) {
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(x)) {
			converted, err := toDoubles(x[key])
			if err != nil {
				return nil, err
			}
			x[key] = converted
		}
	case []any:
		for i, item := range x {
			converted, err := toDoubles(item)
			if err != nil {
				return nil, err
			}
			x[i] = converted
		}
	case json.Number:
		f, err := strconv.ParseFloat(string(x), 64)
		if err != nil {
			return nil, fmt.Errorf("number %.40s is out of range", x)
		}
		return f, nil
	}
	return v, nil
}

// keepKeys returns a copy of an array of objects holding only keep, with
// data.status removed when dropStatus is set. Anything else is returned as is.
func keepKeys(v any, keep []string, dropStatus bool) any {
	items, ok := v.([]any)
	if !ok {
		return v
	}
	out := make([]any, len(items))
	for i, item := range items {
		obj, ok := item.(map[string]any)
		if !ok {
			out[i] = item
			continue
		}
		kept := make(map[string]any, len(keep))
		for _, key := range keep {
			if value, ok := obj[key]; ok {
				kept[key] = value
			}
		}
		if data, ok := kept["data"].(map[string]any); ok && dropStatus {
			trimmed := make(map[string]any, len(data))
			for key, value := range data {
				if key != "status" {
					trimmed[key] = value
				}
			}
			kept["data"] = trimmed
		}
		out[i] = kept
	}
	return out
}

// differ collects differences in a fixed order until it reaches limit. It
// keeps the path as a stack of steps and renders one only for a difference,
// so the walk stays linear in the size of its input.
type differ struct {
	limit int
	paths bool
	steps []pathStep
	found []DefinitionDifference
}

// pathStep is one object key or array index on the way to a value.
type pathStep struct {
	key   string
	index int
	array bool
}

func (d *differ) full() bool { return len(d.found) >= d.limit }

// add records one difference at the current path; callers check full first.
func (d *differ) add(kind string) {
	difference := DefinitionDifference{Kind: kind}
	if d.paths {
		difference.Path = d.path()
	}
	d.found = append(d.found, difference)
}

// path renders the current steps within maxPathLen bytes, dropping whole
// leading steps for an ellipsis when they do not fit.
func (d *differ) path() string {
	last := len(d.steps) - 1
	var parts []string // rendered steps, last step first
	size := 0
	for i := last; i >= 0; i-- {
		part, ok := d.steps[i].render(i == 0)
		if !ok || size+len(part) > maxPathLen {
			break
		}
		parts = append(parts, part)
		size += len(part)
	}
	if len(parts) == len(d.steps) {
		return joinReversed("", parts)
	}
	for len(parts) > 0 && size+len(ellipsis) > maxPathLen {
		size -= len(parts[len(parts)-1])
		parts = parts[:len(parts)-1]
	}
	if len(parts) == 0 {
		return ellipsis + d.steps[last].keyTail(maxPathLen-len(ellipsis))
	}
	return joinReversed(ellipsis, parts)
}

// joinReversed writes prefix and then parts from last to first.
func joinReversed(prefix string, parts []string) string {
	var b strings.Builder
	b.WriteString(prefix)
	for i := len(parts) - 1; i >= 0; i-- {
		b.WriteString(parts[i])
	}
	return b.String()
}

// render spells the step; the root step is the bare name "nodes" or "edges".
// It reports false, without rendering, for a key too long to fit in a path.
func (s pathStep) render(root bool) (string, bool) {
	switch {
	case s.array:
		return "[" + strconv.Itoa(s.index) + "]", true
	case root:
		return s.key, true
	case len(s.key) >= maxPathLen:
		return "", false
	case plainKey.MatchString(s.key):
		return "." + s.key, true
	default:
		return "[" + strconv.Quote(s.key) + "]", true
	}
}

// keyTail spells a key step too long for budget bytes as `[..."tail"]`,
// keeping the most characters of the key's end whose quoted form fits. A
// real quoted step always starts with `["`, so the marker is unambiguous.
func (s pathStep) keyTail(budget int) string {
	const open, closing = `[` + ellipsis + `"`, `"]`
	room := budget - len(open) - len(closing)
	start, size := len(s.key), 0
	var scratch []byte
	for start > 0 {
		_, width := utf8.DecodeLastRuneInString(s.key[:start])
		// Quoting is per character, so the pieces add up to the quoted tail.
		scratch = strconv.AppendQuote(scratch[:0], s.key[start-width:start])
		if size+len(scratch)-2 > room {
			break
		}
		size += len(scratch) - 2
		start -= width
	}
	quoted := strconv.Quote(s.key[start:])
	return open + quoted[1:len(quoted)-1] + closing
}

func (d *differ) compareRoot(name string, a, b any) {
	d.steps = append(d.steps[:0], pathStep{key: name})
	d.compare(a, b)
}

// compare walks two decoded values; float64 equality makes -0 equal 0.
func (d *differ) compare(a, b any) {
	if d.full() {
		return
	}
	switch x := a.(type) {
	case map[string]any:
		if y, ok := b.(map[string]any); ok {
			d.compareObjects(x, y)
			return
		}
	case []any:
		if y, ok := b.([]any); ok {
			d.compareArrays(x, y)
			return
		}
	default:
		// a is a string, float64, bool or nil here, so == never panics.
		if a == b {
			return
		}
	}
	d.add(DifferenceChanged)
}

func (d *differ) compareObjects(a, b map[string]any) {
	keys := make([]string, 0, len(a)+len(b))
	for key := range a {
		keys = append(keys, key)
	}
	for key := range b {
		if _, ok := a[key]; !ok {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	for _, key := range keys {
		d.steps = append(d.steps, pathStep{key: key})
		x, inA := a[key]
		y, inB := b[key]
		switch {
		case !inA:
			d.add(DifferenceAdded)
		case !inB:
			d.add(DifferenceRemoved)
		default:
			d.compare(x, y)
		}
		d.steps = d.steps[:len(d.steps)-1]
		if d.full() {
			return
		}
	}
}

func (d *differ) compareArrays(a, b []any) {
	for i := range max(len(a), len(b)) {
		d.steps = append(d.steps, pathStep{index: i, array: true})
		switch {
		case i >= len(a):
			d.add(DifferenceAdded)
		case i >= len(b):
			d.add(DifferenceRemoved)
		default:
			d.compare(a[i], b[i])
		}
		d.steps = d.steps[:len(d.steps)-1]
		if d.full() {
			return
		}
	}
}

// plainKey matches an object key that can follow a dot in a path.
var plainKey = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)
