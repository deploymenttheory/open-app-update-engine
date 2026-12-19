package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"reflect"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/ext"
	"google.golang.org/protobuf/types/known/structpb"
)

// json-v1 is pinned to cel-go v0.29.2 in go.mod. Changing these options
// requires a new profile revision and replay of the recorded inputs.
func environment() (*cel.Env, error) {
	stringsMap := cel.MapType(cel.StringType, cel.StringType)
	env, err := cel.NewEnv(
		cel.Variable("doc", cel.DynType),
		cel.Variable("final_url", cel.StringType),
		cel.Variable("headers", stringsMap),
		cel.Variable("params", stringsMap),
		cel.ParserRecursionLimit(
			64,
		),
		cel.ParserExpressionSizeLimit(8192),
		cel.ParserErrorRecoveryLimit(8),
		ext.Strings(ext.StringsVersion(5), ext.StringsMaxPrecision(100)),
		cel.OptionalTypes(cel.OptionalTypesVersion(2)),
		ext.Regex(ext.RegexVersion(0)),
		ext.Lists(
			ext.ListsVersion(3),
			ext.ListsMaxRangeSize(4096),
		),
		ext.Bindings(ext.BindingsVersion(1)),
	)
	if err != nil {
		return nil, errSelector
	}
	return env, nil
}

func evaluate(
	ctx context.Context,
	s selector,
	address string,
	response page,
	budget *limits,
) ([]candidate, error) {
	env, err := environment()
	if err != nil {
		return nil, err
	}
	ast, issues := env.Compile(s.Select)
	if issues.Err() != nil {
		return nil, errSelector
	}
	prg, err := env.Program(ast, cel.CostLimit(budget.Cost), cel.InterruptCheckFrequency(32))
	if err != nil {
		return nil, errSelector
	}
	var doc any
	if json.Unmarshal(response.Body, &doc) != nil {
		return nil, errRecording
	}
	value, details, err := prg.ContextEval(
		ctx,
		map[string]any{
			"doc":       doc,
			"params":    s.Params,
			"final_url": address,
			"headers":   map[string]string{},
		},
	)
	if err != nil {
		return nil, errSelector
	}
	if details == nil || details.ActualCost() == nil || *details.ActualCost() > budget.Cost {
		return nil, errBudget
	}
	budget.Cost -= *details.ActualCost()
	list, ok := value.(traits.Lister)
	if !ok {
		return nil, errCandidate
	}
	if list.Size().(types.Int) > types.Int(budget.Candidates) {
		return nil, errBudget
	}
	native, err := value.ConvertToNative(reflect.TypeFor[*structpb.ListValue]())
	if err != nil {
		return nil, errCandidate
	}
	raw, err := json.Marshal(native)
	var rows []candidate
	if err != nil || !nonNull(raw) ||
		jsonv2.Unmarshal(raw, &rows, jsonv2.RejectUnknownMembers(true)) != nil {
		return nil, errCandidate
	}
	return rows, nil
}

// CEL may omit optional fields. An explicit null is not a typed value,
// even where the JSON decoder would otherwise convert it to a zero value.
func nonNull(raw []byte) bool {
	dec := jsontext.NewDecoder(bytes.NewReader(raw))
	for {
		token, err := dec.ReadToken()
		if err != nil {
			return errors.Is(err, io.EOF)
		}
		if token.Kind() == 'n' {
			return false
		}
	}
}
