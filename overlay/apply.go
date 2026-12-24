package overlay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/erraggy/oastools/internal/jsonpath"
	"github.com/erraggy/oastools/parser"
	"go.yaml.in/yaml/v4"
)

// Applier applies overlays to OpenAPI documents.
type Applier struct {
	// StrictTargets causes Apply to return an error if any target matches no nodes.
	StrictTargets bool
}

// NewApplier creates a new Applier with default settings.
func NewApplier() *Applier {
	return &Applier{
		StrictTargets: false,
	}
}

// Apply applies an overlay to an OpenAPI specification file.
//
// The function parses the specification, applies the overlay transformations,
// and returns the result. Actions are applied sequentially in order.
func (a *Applier) Apply(specPath, overlayPath string) (*ApplyResult, error) {
	// Parse the specification
	p := parser.New()
	parseResult, err := p.Parse(specPath)
	if err != nil {
		return nil, fmt.Errorf("overlay: failed to parse specification: %w", err)
	}

	// Parse the overlay
	o, err := ParseOverlayFile(overlayPath)
	if err != nil {
		return nil, err
	}

	return a.ApplyParsed(parseResult, o)
}

// ApplyParsed applies an overlay to an already-parsed specification.
//
// This method is useful when you have already parsed the specification
// or want to apply multiple overlays to the same document.
func (a *Applier) ApplyParsed(spec *parser.ParseResult, o *Overlay) (*ApplyResult, error) {
	// Validate overlay first
	if errs := Validate(o); len(errs) > 0 {
		return nil, errs[0] // Return first validation error
	}
	if err := refuseInvalidTypes(spec); err != nil {
		return nil, err
	}

	// Deep copy the document to avoid modifying the original
	doc, err := deepCopy(spec.Document)
	if err != nil {
		return nil, err
	}

	result := &ApplyResult{
		Document:     doc,
		SourceFormat: spec.SourceFormat,
	}

	// Apply each action sequentially
	for i, action := range o.Actions {
		change, err := a.applyAction(doc, action, i)
		if err != nil {
			if a.StrictTargets {
				return nil, err
			}
			result.AddWarning(&ApplyWarning{
				Category:    WarnActionError,
				ActionIndex: i,
				Target:      action.Target,
				Message:     "action execution failed",
				Cause:       err,
			})
			result.ActionsSkipped++
			continue
		}

		if change.MatchCount == 0 {
			if a.StrictTargets {
				return nil, fmt.Errorf("overlay: action[%d] target %q matched no nodes", i, action.Target)
			}
			result.AddWarning(&ApplyWarning{
				Category:    WarnNoMatch,
				ActionIndex: i,
				Target:      action.Target,
				Message:     "target matched no nodes",
			})
			result.ActionsSkipped++
			continue
		}

		result.Changes = append(result.Changes, *change)
		result.ActionsApplied++
	}

	restoreIntegers(doc)
	return result, nil
}

// DryRun previews overlay application without modifying the document.
//
// This method evaluates the overlay against the specification and returns
// information about what changes would be made, without actually applying them.
// Useful for previewing changes before committing to them.
func (a *Applier) DryRun(spec *parser.ParseResult, o *Overlay) (*DryRunResult, error) {
	// Validate overlay first
	if errs := Validate(o); len(errs) > 0 {
		return nil, errs[0]
	}
	if err := refuseInvalidTypes(spec); err != nil {
		return nil, err
	}

	// Work with a copy to avoid any side effects
	doc, err := deepCopy(spec.Document)
	if err != nil {
		return nil, err
	}

	result := &DryRunResult{}

	for i, action := range o.Actions {
		change, err := a.previewAction(doc, action, i)
		if err != nil {
			result.AddWarning(&ApplyWarning{
				Category:    WarnActionError,
				ActionIndex: i,
				Target:      action.Target,
				Message:     "action preview failed",
				Cause:       err,
			})
			result.WouldSkip++
			continue
		}

		if change.MatchCount == 0 {
			result.AddWarning(&ApplyWarning{
				Category:    WarnNoMatch,
				ActionIndex: i,
				Target:      action.Target,
				Message:     "target would match no nodes",
			})
			result.WouldSkip++
			continue
		}

		result.Changes = append(result.Changes, *change)
		result.WouldApply++
	}

	return result, nil
}

// refuseInvalidTypes refuses a specification holding a value of the wrong type.
// The typed document does not carry it, so the result would be written without it.
func refuseInvalidTypes(spec *parser.ParseResult) error {
	if err := spec.InvalidTypeError(); err != nil {
		return fmt.Errorf("overlay: cannot apply: the output would leave out a value of the wrong type: %w", err)
	}
	return nil
}

// previewAction previews what a single action would do.
func (a *Applier) previewAction(doc any, action Action, index int) (*ProposedChange, error) {
	path, err := jsonpath.Parse(action.Target)
	if err != nil {
		return nil, &ApplyError{
			ActionIndex: index,
			Target:      action.Target,
			Cause:       fmt.Errorf("invalid JSONPath: %w", err),
		}
	}

	change := &ProposedChange{
		ActionIndex: index,
		Target:      action.Target,
		Description: action.Description,
	}

	// Get matches
	matches := path.Get(doc)
	change.MatchCount = len(matches)

	// Determine operation type
	if action.Remove {
		change.Operation = "remove"
	} else if action.Update != nil {
		// Peek at first match to determine operation type
		if len(matches) > 0 {
			switch target := matches[0].(type) {
			case map[string]any:
				if _, ok := action.Update.(map[string]any); ok {
					change.Operation = "update"
				} else {
					change.Operation = "replace"
				}
			case []any:
				change.Operation = "append"
				_ = target // use variable
			default:
				change.Operation = "replace"
			}
		} else {
			change.Operation = "update" // Default for no matches
		}
	}

	return change, nil
}

// DryRunWithOptions previews overlay application using functional options.
//
// Example:
//
//	result, err := overlay.DryRunWithOptions(
//	    overlay.WithSpecFilePath("openapi.yaml"),
//	    overlay.WithOverlayFilePath("changes.yaml"),
//	)
//	for _, change := range result.Changes {
//	    fmt.Printf("Would %s %d nodes at %s\n", change.Operation, change.MatchCount, change.Target)
//	}
func DryRunWithOptions(opts ...Option) (*DryRunResult, error) {
	cfg, err := applyOptions(opts...)
	if err != nil {
		return nil, fmt.Errorf("overlay: invalid options: %w", err)
	}

	spec, o, err := loadInputs(cfg)
	if err != nil {
		return nil, err
	}

	a := &Applier{StrictTargets: cfg.strictTargets}
	return a.DryRun(spec, o)
}

// applyAction applies a single action to the document.
func (a *Applier) applyAction(doc any, action Action, index int) (*ChangeRecord, error) {
	path, err := jsonpath.Parse(action.Target)
	if err != nil {
		return nil, &ApplyError{
			ActionIndex: index,
			Target:      action.Target,
			Cause:       fmt.Errorf("invalid JSONPath: %w", err),
		}
	}

	record := &ChangeRecord{
		ActionIndex: index,
		Target:      action.Target,
	}

	// Remove takes precedence over Update (per spec)
	if action.Remove {
		record.Operation = "remove"
		matches := path.Get(doc)
		record.MatchCount = len(matches)

		if len(matches) > 0 {
			if _, err := path.Remove(doc); err != nil {
				return nil, &ApplyError{
					ActionIndex: index,
					Target:      action.Target,
					Cause:       err,
				}
			}
		}
		return record, nil
	}

	// Update operation
	if action.Update != nil {
		matches := path.Get(doc)
		record.MatchCount = len(matches)

		if len(matches) > 0 {
			err := path.Modify(doc, func(elem any) any {
				switch target := elem.(type) {
				case map[string]any:
					if update, ok := action.Update.(map[string]any); ok {
						record.Operation = "update"
						return mergeDeep(target, update)
					}
					// If update is not a map, replace the value
					record.Operation = "replace"
					return deepCopyValue(action.Update)
				case []any:
					record.Operation = "append"
					return append(target, deepCopyValue(action.Update))
				default:
					// For scalar values, replace
					record.Operation = "replace"
					return deepCopyValue(action.Update)
				}
			})

			if err != nil {
				return nil, &ApplyError{
					ActionIndex: index,
					Target:      action.Target,
					Cause:       err,
				}
			}
		}
		return record, nil
	}

	return record, nil
}

// mergeDeep performs a deep merge of source into target.
//
// Properties from source are recursively merged into target:
//   - Same-name properties are replaced
//   - New properties are added
//   - Nested objects are merged recursively
func mergeDeep(target, source map[string]any) map[string]any {
	for key, srcVal := range source {
		if targetVal, exists := target[key]; exists {
			targetMap, targetIsMap := targetVal.(map[string]any)
			srcMap, srcIsMap := srcVal.(map[string]any)
			if targetIsMap && srcIsMap {
				mergeDeep(targetMap, srcMap)
				continue
			}
		}
		// Copy, so the document never holds the overlay's own value: a later
		// action matching that value would otherwise edit the overlay, and an
		// update applied to its own descendant builds a cycle.
		target[key] = deepCopyValue(srcVal)
	}
	return target
}

// deepCopy returns the copy of a document that the actions are applied to, so
// the original is not modified. A typed parser document becomes its JSON form,
// since JSONPath can only navigate maps and slices, and one that cannot be
// written as JSON is an error, since no action could reach anything in it. Any
// other document is copied as deepCopyValue copies a value.
func deepCopy(doc any) (any, error) {
	switch doc.(type) {
	case *parser.OAS3Document, *parser.OAS2Document:
		converted, err := typedDocToMap(doc)
		if err != nil {
			return nil, fmt.Errorf("overlay: cannot apply: the document cannot be written as JSON, the form the actions are applied to: %w", err)
		}
		return converted, nil
	}
	return deepCopyValue(doc), nil
}

// deepCopyValue recursively copies each map[string]any and []any in a value,
// and turns a typed parser document found in it into its JSON form, or into an
// empty map when it has none. A value of any other type is returned as it is.
func deepCopyValue(v any) any {
	if v == nil {
		return nil
	}

	switch val := v.(type) {
	case map[string]any:
		if val == nil {
			return val // a nil map encodes as null, an empty one as {}
		}
		result := make(map[string]any, len(val))
		for k, v := range val {
			result[k] = deepCopyValue(v)
		}
		return result

	case []any:
		if val == nil {
			return val // a nil slice encodes as null, an empty one as []
		}
		result := make([]any, len(val))
		for i, v := range val {
			result[i] = deepCopyValue(v)
		}
		return result

	case string, bool, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64:
		// Primitives are immutable, return as-is
		return val

	// A typed document inside a value, which only a caller building the
	// value in Go can place there, is converted for JSONPath navigation. This
	// function has no error to return, so one with no JSON form is an empty map.
	case *parser.OAS3Document, *parser.OAS2Document:
		converted, err := typedDocToMap(val)
		if err != nil {
			return make(map[string]any)
		}
		return converted

	default:
		// For unknown types, return as-is (they may be immutable or
		// the caller may not need a deep copy for this type)
		return val
	}
}

// typedDocToMap converts a typed parser document to the map[string]any its
// JSON form decodes to, with each number as numberValue reads it, so the caller
// passes the document through restoreIntegers after the last action. A document JSON cannot hold is an error: YAML can write `.nan` and
// `.inf`, and a document built in Go can hold any type.
func typedDocToMap(doc any) (map[string]any, error) {
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var result map[string]any
	if err := dec.Decode(&result); err != nil {
		return nil, fmt.Errorf("its JSON form cannot be read back: %w", err)
	}
	if !readNumbers(result) {
		// The plain decoder refuses the same numbers, and names the first one in
		// the order they are written, where ranging the maps would name any.
		if err := json.Unmarshal(data, &result); err != nil {
			return nil, fmt.Errorf("its JSON form cannot be read back: %w", err)
		}
	}
	return result, nil
}

// readNumbers replaces each json.Number held in v, at any depth, by the value
// numberValue reads it as. It reports false when one is too large for a float64.
func readNumbers(v any) bool {
	switch v := v.(type) {
	case map[string]any:
		for key, member := range v {
			if number, ok := member.(json.Number); ok {
				value, ok := numberValue(number.String())
				if !ok {
					return false
				}
				v[key] = value
			} else if !readNumbers(member) {
				return false
			}
		}
	case []any:
		for i, element := range v {
			if number, ok := element.(json.Number); ok {
				value, ok := numberValue(number.String())
				if !ok {
					return false
				}
				v[i] = value
			} else if !readNumbers(element) {
				return false
			}
		}
	}
	return true
}

// exactFloatLimit is 2^53. An integer nearer to zero compares with any number as
// its float64 does.
const exactFloatLimit = 1 << 53

// numberValue reads a JSON number as the parser reads a YAML one: an integer is
// an int (an int64 where int is too short for it) or a uint64, and any other
// number, or an integer neither type holds, is a float64. "-0" is a float64 too,
// since no integer keeps its sign. It reports false for a number too large for a
// float64.
//
// An integer from exactFloatLimit up, or from its negative down, is held in a
// jsonpath.RoundedInteger. The digits do not say whether the document held them
// or a float64: a parse of the JSON integer 1234567890123456789 keeps a float64,
// written 1234567890123456800. A filter that compared those digits exactly would
// not find the number the document writes.
func numberValue(digits string) (any, bool) {
	var integer any
	if digits != "-0" {
		if n, err := strconv.ParseInt(digits, 10, 64); err == nil {
			integer = n
			if n == int64(int(n)) {
				integer = int(n)
			}
			if -exactFloatLimit < n && n < exactFloatLimit {
				return integer, true
			}
		} else if n, err := strconv.ParseUint(digits, 10, 64); err == nil {
			integer = n
		}
	}
	f, err := strconv.ParseFloat(digits, 64)
	if integer != nil {
		return jsonpath.RoundedInteger{Integer: integer, Rounded: f}, true
	}
	return f, err == nil
}

// restoreIntegers replaces each jsonpath.RoundedInteger held in v, at any depth,
// by its integer.
func restoreIntegers(v any) {
	switch v := v.(type) {
	case map[string]any:
		for key, member := range v {
			if n, ok := member.(jsonpath.RoundedInteger); ok {
				v[key] = n.Integer
			} else {
				restoreIntegers(member)
			}
		}
	case []any:
		for i, element := range v {
			if n, ok := element.(jsonpath.RoundedInteger); ok {
				v[i] = n.Integer
			} else {
				restoreIntegers(element)
			}
		}
	}
}

// ParseOverlaySingle is a helper that returns an overlay from either an instance or a file path.
//
// This is useful for packages that integrate with overlay support and need to handle
// both pre-parsed overlays and overlay file paths. If the overlay instance is provided,
// it is returned directly. If only the file path is provided, the overlay is parsed from the file.
// Returns nil if neither is provided.
func ParseOverlaySingle(o *Overlay, file *string) (*Overlay, error) {
	if o != nil {
		return o, nil
	}
	if file != nil && *file != "" {
		return ParseOverlayFile(*file)
	}
	return nil, nil
}

// ReparseDocument re-parses an overlaid document to restore typed structures.
//
// After overlay application, the document becomes a map[string]any.
// Packages that need typed documents (*parser.OAS2Document or *parser.OAS3Document)
// can use this function to serialize to YAML and re-parse to restore the typed structure.
// The original ParseResult's metadata (SourcePath, SourceFormat) is preserved.
func ReparseDocument(original *parser.ParseResult, doc any) (*parser.ParseResult, error) {
	// Serialize the document to YAML
	data, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("overlay: failed to marshal document: %w", err)
	}

	// Re-parse with the parser to get typed document
	p := parser.New()
	p.ValidateStructure = true

	result, err := p.ParseBytes(data)
	if err != nil {
		return nil, fmt.Errorf("overlay: failed to reparse document: %w", err)
	}

	// Preserve original metadata
	result.SourcePath = original.SourcePath
	result.SourceFormat = original.SourceFormat

	return result, nil
}
