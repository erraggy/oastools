package overlay

import (
	"fmt"

	"github.com/erraggy/oastools/internal/jsonpath"
	"github.com/erraggy/oastools/internal/yamlutil"
	"github.com/erraggy/oastools/parser"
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
			// Each typed document in the value is turned into its JSON form once
			// for the action, so that every match is given a copy of one form.
			value := action.Update
			if holdsTypedDocument(value) {
				value = writeTypedDocuments(value)
			}
			err := path.Modify(doc, func(elem any) any {
				switch target := elem.(type) {
				case map[string]any:
					if update, ok := value.(map[string]any); ok {
						record.Operation = "update"
						return mergeDeep(target, update)
					}
					// If update is not a map, replace the value
					record.Operation = "replace"
					return deepCopyValue(value)
				case []any:
					record.Operation = "append"
					return append(target, deepCopyValue(value))
				default:
					// For scalar values, replace
					record.Operation = "replace"
					return deepCopyValue(value)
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

// writtenDocument is the JSON form of a typed parser document in an update
// value. It stands where the document stood, so that the value is merged or
// replaces its target as it would with the document in it, and deepCopyValue
// copies the form for each place the value is put.
type writtenDocument struct{ form any }

// writeTypedDocuments returns v with each typed parser document that
// holdsTypedDocument finds in it replaced by its writtenDocument. It copies the
// maps and slices of v and changes none.
func writeTypedDocuments(v any) any {
	switch val := v.(type) {
	case *parser.OAS3Document, *parser.OAS2Document:
		return writtenDocument{form: deepCopyValue(val)}
	case map[string]any:
		if val == nil {
			return val
		}
		result := make(map[string]any, len(val))
		for key, member := range val {
			result[key] = writeTypedDocuments(member)
		}
		return result
	case []any:
		if val == nil {
			return val
		}
		result := make([]any, len(val))
		for i, element := range val {
			result[i] = writeTypedDocuments(element)
		}
		return result
	}
	return v
}

// holdsTypedDocument reports whether v holds, at any depth of its maps and
// slices, a typed parser document, which deepCopyValue writes as JSON.
func holdsTypedDocument(v any) bool {
	switch val := v.(type) {
	case *parser.OAS3Document, *parser.OAS2Document:
		return true
	case map[string]any:
		for _, member := range val {
			if holdsTypedDocument(member) {
				return true
			}
		}
	case []any:
		for _, element := range val {
			if holdsTypedDocument(element) {
				return true
			}
		}
	}
	return false
}

// deepCopyValue recursively copies each map[string]any and []any in a value,
// and turns a typed parser document found in it into its JSON form, or into an
// empty map when it has none. A writtenDocument becomes a copy of its form. A
// value of any other type is returned as it is.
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

	case writtenDocument:
		return deepCopyValue(val.form)

	default:
		// For unknown types, return as-is (they may be immutable or
		// the caller may not need a deep copy for this type)
		return val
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
	data, err := yamlutil.Marshal(doc)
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
