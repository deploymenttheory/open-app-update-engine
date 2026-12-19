// Package registry validates v0 data before decoding application models.
package registry

import (
	_ "embed"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

//go:embed testdata/v0/registry.schema.json
var schemaJSON []byte

type schemas struct {
	document  *jsonschema.Schema
	freshness *jsonschema.Schema
}

var compile = sync.OnceValues(func() (schemas, error) {
	var root map[string]any
	if err := json.Unmarshal(schemaJSON, &root); err != nil {
		return schemas{}, fmt.Errorf("decode embedded schema: %w", err)
	}
	id, _ := root["$id"].(string)
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	if err := c.AddResource(id, root); err != nil {
		return schemas{}, fmt.Errorf("load schema: %w", err)
	}
	document, err := c.Compile(id)
	if err != nil {
		return schemas{}, fmt.Errorf("compile document schema: %w", err)
	}
	freshness, err := c.Compile(id + "#/$defs/FreshnessMap")
	if err != nil {
		return schemas{}, fmt.Errorf("compile freshness schema: %w", err)
	}
	return schemas{document, freshness}, nil
})

// Validate checks a complete v0 JSON or YAML document and returns its JCS bytes.
func Validate(data []byte) ([]byte, error) {
	schema, err := compile()
	if err != nil {
		return nil, err
	}
	return validate(data, schema.document)
}

// ValidateFreshness checks the auxiliary file separately from the seven kinds.
func ValidateFreshness(data []byte) ([]byte, error) {
	schema, err := compile()
	if err != nil {
		return nil, err
	}
	return validate(data, schema.freshness)
}

func validate(data []byte, schema *jsonschema.Schema) ([]byte, error) {
	raw, err := inputJSON(data)
	if err != nil {
		return nil, err
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("decode JSON: %w", err)
	}
	if err := checkNumbers(doc); err != nil {
		return nil, err
	}
	if err := schema.Validate(doc); err != nil {
		return nil, fmt.Errorf("invalid document: %w", err)
	}
	// Canonicalize the complete value, including unknown extension subtrees.
	value := jsontext.Value(raw).Clone()
	if err := value.Canonicalize(); err != nil {
		return nil, fmt.Errorf("canonicalize JSON: %w", err)
	}
	return value, nil
}
