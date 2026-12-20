package overlay

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/erraggy/oastools/internal/jsonpath"
	"github.com/erraggy/oastools/internal/maputil"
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
			// A preview writes no typed document as JSON, so it reports
			// only an update that holds itself.
			if _, _, err := (&jsonFormReading{typedAsWritten: true}).value(action.Update); err != nil {
				return nil, &ApplyError{ActionIndex: index, Target: action.Target, Cause: updateFormError(err)}
			}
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
			// Converted once, so every match is given the same thing.
			update, err := updateForm(action.Update)
			if err != nil {
				return nil, &ApplyError{ActionIndex: index, Target: action.Target, Cause: err}
			}
			// A typed document that is the whole update is its JSON form by
			// now, and still replaces a map: only an update written as a map
			// is merged.
			_, merges := action.Update.(map[string]any)

			err = path.Modify(doc, func(elem any) any {
				switch target := elem.(type) {
				case map[string]any:
					if merges {
						record.Operation = "update"
						return mergeDeep(target, update.(map[string]any))
					}
					// If update is not a map, replace the value
					record.Operation = "replace"
					return deepCopyValue(update)
				case []any:
					record.Operation = "append"
					return append(target, deepCopyValue(update))
				default:
					// For scalar values, replace
					record.Operation = "replace"
					return deepCopyValue(update)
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
// other document is copied once jsonForm has read it, and is an error when
// jsonForm reports one.
func deepCopy(doc any) (any, error) {
	var converted any
	var err error
	switch doc.(type) {
	case *parser.OAS3Document, *parser.OAS2Document:
		converted, err = typedDocToMap(doc)
	default:
		if converted, err = jsonForm(doc); err == nil {
			converted = deepCopyValue(converted)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("overlay: cannot apply: the document cannot be written as JSON, the form the actions are applied to: %w", err)
	}
	return converted, nil
}

// updateForm returns an action's update as jsonForm gives it, the value
// deepCopyValue copies for each match, or why the update cannot be placed.
func updateForm(update any) (any, error) {
	form, err := jsonForm(update)
	if err != nil {
		return nil, updateFormError(err)
	}
	return form, nil
}

func updateFormError(err error) error {
	return fmt.Errorf("the update cannot be written as JSON: %w", err)
}

// cycleCheckDepth is how many maps and lists deep a jsonFormReading goes
// before it starts to remember the ones it is inside. A value nested less
// deeply, and holding no typed document, costs no allocation to read.
const cycleCheckDepth = 1000

var errHoldsItself = errors.New("a map or list in it holds itself")

// jsonForm returns v with each typed parser document in it replaced by its
// JSON form, which is what deepCopyValue can copy and JSONPath can navigate.
// A value holding no typed document is returned as it is. A map or list on the
// way to a typed document is replaced by a copy holding the JSON form, so v
// itself is never changed, and the rest of the result is shared with v.
//
// It is an error when a typed document has no JSON form, and when a map or
// list holds itself, which deepCopyValue would follow without end.
func jsonForm(v any) (any, error) {
	form, _, err := (&jsonFormReading{}).value(v)
	if err == nil {
		return form, nil
	}
	// Several values can be at fault, and the first one found names the
	// error, so the value is read again in key order. A value that is at
	// fault on one reading only keeps the error of the first.
	if _, _, sortedErr := (&jsonFormReading{sorted: true}).value(v); sortedErr != nil {
		err = sortedErr
	}
	return nil, err
}

// jsonFormReading is one reading of a value by jsonForm.
type jsonFormReading struct {
	// sorted makes the members of a map be read in key order.
	sorted bool
	// typedAsWritten leaves a typed parser document as it is, so the reading
	// writes nothing as JSON and finds only a map or list that holds itself.
	typedAsWritten bool
	// depth is how many maps and lists the value being read is nested in.
	depth int
	// inside holds those of them that lie deeper than cycleCheckDepth.
	inside map[container]struct{}
}

// container identifies one map or list by where its storage is. A list also
// needs its length, since two lists can begin at one address.
type container struct {
	storage uintptr
	length  int
}

// value returns the JSON form of v and whether it differs from v.
func (r *jsonFormReading) value(v any) (any, bool, error) {
	switch val := v.(type) {
	case map[string]any:
		self, err := r.enter(v, len(val))
		if err != nil {
			return nil, false, err
		}
		var replaced map[string]any
		if r.sorted {
			for _, key := range maputil.SortedKeys(val) {
				if _, _, err := r.value(val[key]); err != nil {
					return nil, false, err
				}
			}
		} else {
			for key, member := range val {
				form, changed, err := r.value(member)
				if err != nil {
					return nil, false, err
				}
				if changed {
					if replaced == nil {
						replaced = maps.Clone(val)
					}
					replaced[key] = form
				}
			}
		}
		r.leave(self)
		if replaced != nil {
			return replaced, true, nil
		}

	case []any:
		if len(val) == 0 {
			return v, false, nil // an empty list has no storage to tell it by, and no members
		}
		self, err := r.enter(v, len(val))
		if err != nil {
			return nil, false, err
		}
		var replaced []any
		for i, member := range val {
			form, changed, err := r.value(member)
			if err != nil {
				return nil, false, err
			}
			if changed {
				if replaced == nil {
					replaced = slices.Clone(val)
				}
				replaced[i] = form
			}
		}
		r.leave(self)
		if replaced != nil {
			return replaced, true, nil
		}

	case *parser.OAS3Document, *parser.OAS2Document:
		if r.typedAsWritten {
			return v, false, nil
		}
		form, err := typedDocToMap(val)
		if err != nil {
			return nil, false, err
		}
		return form, true, nil
	}
	return v, false, nil
}

// enter goes one level down into v, a map or a list of the given length, and
// reports errHoldsItself when v is one of those the reading is already inside.
func (r *jsonFormReading) enter(v any, length int) (container, error) {
	r.depth++
	if r.depth <= cycleCheckDepth {
		return container{}, nil
	}
	self := container{storage: reflect.ValueOf(v).Pointer(), length: length}
	if _, ok := r.inside[self]; ok {
		return container{}, errHoldsItself
	}
	if r.inside == nil {
		r.inside = make(map[container]struct{})
	}
	r.inside[self] = struct{}{}
	return self, nil
}

// leave undoes enter.
func (r *jsonFormReading) leave(self container) {
	if r.depth > cycleCheckDepth {
		delete(r.inside, self)
	}
	r.depth--
}

// deepCopyValue recursively copies each map[string]any and []any in a value. A
// value of any other type is returned as it is. Every value it is given has
// been through jsonForm, so it holds no typed parser document and no map or
// list that holds itself.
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

	default:
		// For unknown types, return as-is (they may be immutable or
		// the caller may not need a deep copy for this type)
		return val
	}
}

// typedDocToMap converts a typed parser document to the map[string]any its
// JSON form decodes to. A document JSON cannot hold is an error: YAML can write
// `.nan` and `.inf`, and a document built in Go can hold any type.
func typedDocToMap(doc any) (map[string]any, error) {
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("its JSON form cannot be read back: %w", err)
	}
	return result, nil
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
