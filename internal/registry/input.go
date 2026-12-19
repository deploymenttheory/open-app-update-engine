package registry

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	errJSON    = errors.New("invalid or duplicate JSON value")
	errYAML    = errors.New("expected one JSON-compatible YAML mapping")
	errInteger = errors.New("integer exceeds the exact JSON range")
	integer    = regexp.MustCompile("^-?(0|[1-9][0-9]*)$")
	version    = regexp.MustCompile("^[vV]?[0-9]+([.][0-9]+)+([+-].*)?$")
)

func inputJSON(data []byte) ([]byte, error) {
	raw := bytes.TrimSpace(data)
	if len(raw) == 0 {
		return nil, errJSON
	}
	if raw[0] == '{' || raw[0] == '[' {
		if !jsontext.Value(data).IsValid() {
			return nil, errJSON
		}
		return data, nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode YAML: %w", err)
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode ||
		!errors.Is(dec.Decode(new(yaml.Node)), io.EOF) {
		return nil, errYAML
	}
	if err := checkNode(doc.Content[0]); err != nil {
		return nil, err
	}
	var value any
	if err := doc.Decode(&value); err != nil {
		return nil, fmt.Errorf("map YAML: %w", err)
	}
	out, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("convert YAML: %w", err)
	}
	return out, nil
}

func checkNode(n *yaml.Node) error {
	if n.Anchor != "" || n.Style&yaml.TaggedStyle != 0 || n.Kind == yaml.AliasNode {
		return fmt.Errorf("line %d: %w", n.Line, errYAML)
	}
	if n.Kind == yaml.ScalarNode && !allowedScalar(n) {
		return fmt.Errorf("line %d: quote ambiguous values: %w", n.Line, errYAML)
	}
	keys := make(map[string]bool)
	for i, child := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 {
			if child.Tag != "!!str" || keys[child.Value] {
				return fmt.Errorf("line %d: invalid or duplicate key: %w", child.Line, errYAML)
			}
			keys[child.Value] = true
		}
		if err := checkNode(child); err != nil {
			return err
		}
	}
	return nil
}

func allowedScalar(n *yaml.Node) bool {
	switch n.Tag {
	case "!!str":
		if n.Style != 0 {
			return true
		}
		switch strings.ToLower(n.Value) {
		case "yes", "no", "on", "off", "y", "n":
			return false
		}
		return !version.MatchString(n.Value)
	case "!!int":
		return integer.MatchString(n.Value)
	case "!!bool":
		return n.Value == "true" || n.Value == "false"
	case "!!null":
		return n.Value == "null"
	default:
		return false
	}
}

func checkNumbers(v any) error {
	switch value := v.(type) {
	case float64:
		if math.Abs(value) > 9007199254740991 {
			return errInteger
		}
	case []any:
		for _, child := range value {
			if err := checkNumbers(child); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, child := range value {
			if err := checkNumbers(child); err != nil {
				return err
			}
		}
	}
	return nil
}
