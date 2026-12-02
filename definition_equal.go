package keeperhub

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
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
	left, err := structuralDefinition(a)
	if err != nil {
		return false, err
	}
	right, err := structuralDefinition(b)
	if err != nil {
		return false, err
	}
	return equalJSON(left, right), nil
}

// structuralDefinition decodes d and keeps only what equality compares.
func structuralDefinition(d WorkflowDefinition) ([]any, error) {
	nodes, err := decodeJSONValue(d.Nodes)
	if err != nil {
		return nil, fmt.Errorf("keeperhub: decoding nodes: %w", err)
	}
	edges, err := decodeJSONValue(d.Edges)
	if err != nil {
		return nil, fmt.Errorf("keeperhub: decoding edges: %w", err)
	}
	return []any{keepKeys(nodes, nodeKeys, true), keepKeys(edges, edgeKeys, false)}, nil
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
// JSON.parse does, and fails for one that overflows.
func toDoubles(v any) (any, error) {
	switch x := v.(type) {
	case map[string]any:
		for key, value := range x {
			converted, err := toDoubles(value)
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

// equalJSON compares two decoded values; float64 equality makes -0 equal 0.
func equalJSON(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for key, value := range x {
			other, ok := y[key]
			if !ok || !equalJSON(value, other) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equalJSON(x[i], y[i]) {
				return false
			}
		}
		return true
	default:
		return a == b
	}
}
