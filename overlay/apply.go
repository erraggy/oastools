package overlay

import (
	"fmt"
	"reflect"
	"unicode/utf8"

	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/internal/jsonpath"
	"github.com/erraggy/oastools/internal/maputil"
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
		change, kept, err := a.applyAction(doc, action, i)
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

		for _, w := range kept {
			result.AddWarning(w)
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
	room := maxMatchedPathBytes

	for i, action := range o.Actions {
		change, kept, err := a.previewAction(doc, action, i, room)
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

		for _, w := range kept {
			result.AddWarning(w)
		}
		for _, path := range change.MatchedPaths {
			room -= len(path)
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

// maxMatchedPaths is how many matched locations a ProposedChange lists.
const maxMatchedPaths = 10

// maxMatchedPathBytes is about how much text the locations of all changes of a dry
// run hold together. Each repeats the keys of the document that lead to it, so
// without a limit the overlay's author multiplies what the document's wrote.
const maxMatchedPathBytes = issuecap.DefaultMaxBytes

// previewAction previews what a single action would do to the document as it
// is, and returns a warning for each null in its update that would leave the
// target's value as it is. room is how much text the change may list, which
// it goes past by less than one location.
func (a *Applier) previewAction(doc any, action Action, index, room int) (*ProposedChange, []*ApplyWarning, error) {
	path, err := jsonpath.Parse(action.Target)
	if err != nil {
		return nil, nil, &ApplyError{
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
	change.MatchedPaths = path.Locations(doc, min(len(matches), maxMatchedPaths), room)

	// Determine operation type
	var kept []*ApplyWarning
	if action.Remove {
		change.Operation = "remove"
	} else if action.Update != nil {
		if update, ok := action.Update.(map[string]any); ok && len(matches) > 0 {
			var scan updateScan
			scan.object(update, true)
			if scan.null && (!path.Recursive() || scan.copies(update)) {
				kept = a.previewKeptNulls(doc, path, matches, update, action, index)
			}
		}
		// Peek at first match to determine operation type
		if len(matches) > 0 {
			switch target := matches[0].(type) {
			case map[string]any:
				if _, ok := action.Update.(map[string]any); ok && target != nil {
					change.Operation = "update"
				} else {
					change.Operation = "replace"
				}
			case []any:
				change.Operation = "append"
			default:
				change.Operation = "replace"
			}
		} else {
			change.Operation = "update" // Default for no matches
		}
	}

	return change, kept, nil
}

// previewKeptNulls returns the warnings an apply of the action would add for
// the nulls in its update, without changing doc.
//
// Without a recursive descent in the target no match holds another, so a
// read-only merge into each match finds them. With one, the merge into an
// outer match meets what the merge into an inner one wrote, and a target such
// as $..a[*] reaches a node the action itself added, so the action is applied
// to a copy of the document, which costs what applying it costs: a copy of
// the document, and of the update for each match.
func (a *Applier) previewKeptNulls(doc any, path *jsonpath.Path, matches []any, update map[string]any, action Action, index int) []*ApplyWarning {
	if path.Recursive() {
		_, warnings, err := a.applyAction(deepCopyValue(doc), action, index)
		if err != nil {
			return nil
		}
		return warnings
	}
	m := merger{reports: true, readOnly: true}
	for _, match := range matches {
		if target, ok := match.(map[string]any); ok {
			m.merge(target, update)
		}
	}
	return m.warnings(index, action.Target)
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

// applyAction applies a single action to the document, and returns a warning
// for each null in its update that left the target's value as it is.
func (a *Applier) applyAction(doc any, action Action, index int) (*ChangeRecord, []*ApplyWarning, error) {
	path, err := jsonpath.Parse(action.Target)
	if err != nil {
		return nil, nil, &ApplyError{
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
				return nil, nil, &ApplyError{
					ActionIndex: index,
					Target:      action.Target,
					Cause:       err,
				}
			}
		}
		return record, nil, nil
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
			var m merger
			if update, ok := value.(map[string]any); ok {
				var scan updateScan
				scan.object(update, true)
				m.reports = scan.null
			}
			err := path.Modify(doc, func(elem any) any {
				switch target := elem.(type) {
				case map[string]any:
					// A nil map is a null, which has no members to merge into.
					if update, ok := value.(map[string]any); ok && target != nil {
						record.Operation = "update"
						m.merge(target, update)
						return target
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
				return nil, nil, &ApplyError{
					ActionIndex: index,
					Target:      action.Target,
					Cause:       err,
				}
			}
			return record, m.warnings(index, action.Target), nil
		}
		return record, nil, nil
	}

	return record, nil, nil
}

// merger merges an update into the objects an action's target matches.
type merger struct {
	// reports is set when the update holds a null, the one value that can be
	// reported. Only then are the keys above the value being merged tracked.
	reports bool
	// readOnly makes merge report what it would keep and change nothing.
	readOnly bool
	// keys are the update's keys above the value being merged.
	keys []string
	// kept holds, by the path of each null that left a target's value as it
	// is, the kinds of value it met there.
	kept map[string]targetKind
	// path is the buffer keep spells a path in.
	path []byte
}

// targetKind is a set of the kinds of value a null in an update can leave as
// they are.
type targetKind uint8

const (
	kindObject targetKind = 1 << iota
	kindList
)

// merge performs a deep merge of source into target.
//
// Properties from source are recursively merged into target:
//   - Same-name properties are replaced
//   - New properties are added
//   - Nested objects are merged recursively
//   - A null leaves an object or a list as it is, and is reported (#929)
func (m *merger) merge(target, source map[string]any) {
	for key, srcVal := range source {
		if targetVal, exists := target[key]; exists {
			if kind := containerKind(targetVal); kind != 0 && isNull(srcVal) {
				m.keep(key, kind)
				continue
			}
			// A nil map in the target is a null, which has no members to
			// merge into, so the update's object replaces it.
			targetMap, _ := targetVal.(map[string]any)
			srcMap, srcIsMap := srcVal.(map[string]any)
			if targetMap != nil && srcIsMap {
				if m.reports {
					m.keys = append(m.keys, key)
				}
				m.merge(targetMap, srcMap)
				if m.reports {
					m.keys = m.keys[:len(m.keys)-1]
				}
				continue
			}
		}
		if m.readOnly {
			continue
		}
		// Copy, so the document never holds the overlay's own value: a later
		// action matching that value would otherwise edit the overlay, and an
		// update applied to its own descendant builds a cycle.
		target[key] = deepCopyValue(srcVal)
	}
}

// keep records that the null at key, below the keys being merged, met a target
// value of the given kind. The path is spelled in a buffer the merger reuses,
// so a null kept again in another match allocates nothing.
func (m *merger) keep(key string, kind targetKind) {
	m.path = append(m.path[:0], "update"...)
	for _, k := range m.keys {
		m.path = appendNameSelector(m.path, k)
	}
	m.path = appendNameSelector(m.path, key)
	if met := m.kept[string(m.path)]; met&kind != 0 {
		return
	}
	if m.kept == nil {
		m.kept = make(map[string]targetKind)
	}
	m.kept[string(m.path)] |= kind
}

// warnings returns one warning for each key and kind kept, however many of the
// action's matches it was kept in, ordered by path and, for one path, with a
// list before an object.
func (m *merger) warnings(index int, target string) []*ApplyWarning {
	if len(m.kept) == 0 {
		return nil
	}
	warnings := make([]*ApplyWarning, 0, len(m.kept))
	for _, path := range maputil.SortedKeys(m.kept) {
		for _, kind := range [...]struct {
			bit  targetKind
			name string
		}{{kindList, "a list"}, {kindObject, "an object"}} {
			if m.kept[path]&kind.bit == 0 {
				continue
			}
			warnings = append(warnings, &ApplyWarning{
				Category:    WarnNullKeepsTarget,
				ActionIndex: index,
				Target:      target,
				Message:     path + " is null where the target holds " + kind.name + ", so the target's value is kept",
			})
		}
	}
	return warnings
}

// appendNameSelector appends the name selector of a key as RFC 9535 spells it
// in a normalized path: ['name'], with a quote, a backslash and each control
// character escaped.
func appendNameSelector(b []byte, name string) []byte {
	b = append(b, "['"...)
	for _, r := range name {
		switch {
		case r == '\'' || r == '\\':
			b = append(b, '\\')
			b = utf8.AppendRune(b, r)
		case r == '\b':
			b = append(b, `\b`...)
		case r == '\t':
			b = append(b, `\t`...)
		case r == '\n':
			b = append(b, `\n`...)
		case r == '\f':
			b = append(b, `\f`...)
		case r == '\r':
			b = append(b, `\r`...)
		case r < 0x20:
			b = fmt.Appendf(b, `\u%04x`, r)
		default:
			b = utf8.AppendRune(b, r)
		}
	}
	return append(b, "']"...)
}

// isNull reports whether an update value is a null: the value a key written
// with no value decodes to, or a nil map[string]any or []any, which is written
// as one. A nil value of another Go type is not read as a null.
func isNull(v any) bool {
	switch val := v.(type) {
	case nil:
		return true
	case map[string]any:
		return val == nil
	case []any:
		return val == nil
	}
	return false
}

// containerKind says whether a target value is an object or a list, as
// decoding a document gives them (a map[string]any or a []any), and returns 0
// for anything else, a nil map or list included.
func containerKind(v any) targetKind {
	switch val := v.(type) {
	case map[string]any:
		if val != nil {
			return kindObject
		}
	case []any:
		if val != nil {
			return kindList
		}
	}
	return 0
}

// updateScanBudget is how many objects, lists and members of them a scan of
// an update reads before it starts to remember the objects and lists. An update read from a file is a
// tree, in which nothing is reached twice, so remembering is cost for nothing.
// An update built in Go can hold itself, and a scan of one never ends unless
// it remembers.
const updateScanBudget = 1 << 12

// scanNode names one object or list of an update as the scan reached it.
type scanNode struct {
	pointer uintptr
	length  int // of a list, since two lists can begin at one address; -1 for an object
	merged  bool
}

// updateScan reads an update for what the merge and its preview need to know
// before they start. Its answers are the same whatever order a map is ranged
// in: every member is read, and past the budget each object or list is gone
// into once more at most for each way it is reached (through objects alone, or
// below a list), which leaves out only what an earlier visit read.
type updateScan struct {
	// null is set when the update holds a null where merge can meet a value
	// of the target: as a member, at any depth of its objects. A null in a
	// list, or in an object a list holds, is not one.
	null bool
	// holdsItself is set when an object or a list of the update is reached
	// again from inside itself, so that a copy of the update has no end. An
	// object reached twice from two places outside itself is only shared.
	holdsItself bool
	// typed is set when the update holds a typed parser document, which a
	// copy writes as JSON and the scan does not read.
	typed  bool
	visits int
	// state is nil until the budget is spent. From then on an entry is true
	// while the scan is inside an object or list it went into, and false
	// once it has read all of one.
	state map[scanNode]bool
}

// object scans one object of the update. merged says whether merge can reach
// it, which it cannot below a list.
func (s *updateScan) object(update map[string]any, merged bool) {
	node := scanNode{pointer: reflect.ValueOf(update).Pointer(), length: -1, merged: merged}
	if !s.enter(node, len(update)) {
		return
	}
	for _, v := range update {
		if merged && isNull(v) {
			s.null = true
		}
		s.value(v, merged)
	}
	s.leave(node)
}

// value scans what an object or a list of the update holds.
func (s *updateScan) value(v any, merged bool) {
	switch member := v.(type) {
	case map[string]any:
		s.object(member, merged)
	case []any:
		if len(member) == 0 {
			return
		}
		// The address of the first element, since handing the list itself to
		// reflect would allocate.
		node := scanNode{pointer: reflect.ValueOf(&member[0]).Pointer(), length: len(member)}
		if !s.enter(node, len(member)) {
			return
		}
		for _, element := range member {
			s.value(element, false)
		}
		s.leave(node)
	case *parser.OAS3Document, *parser.OAS2Document:
		s.typed = true
	}
}

// enter reports whether the scan should go into node, which holds the given
// number of members.
func (s *updateScan) enter(node scanNode, members int) bool {
	if s.state == nil && s.visits > updateScanBudget {
		s.state = make(map[scanNode]bool)
	}
	if s.state != nil {
		if inside, seen := s.state[node]; seen {
			if inside {
				s.holdsItself = true
			}
			return false
		}
		s.state[node] = true
	}
	s.visits += 1 + members
	return true
}

// copies reports whether a dry run may copy the scanned update to preview it,
// which it does under a target with a recursive descent. Three updates are
// left to the apply: one that holds itself, whose copy has no end (#865); one
// that holds a typed document, which a copy writes as JSON; and one whose
// copy would hold more than maxPreviewCopy values. Only a caller building an
// update in Go can hand in the first two.
func (s *updateScan) copies(update map[string]any) bool {
	if s.holdsItself || s.typed {
		return false
	}
	// Until the scan remembers, it reads a shared object once for each way
	// to it, so its count is at least the size of a copy.
	if s.state == nil && s.visits <= updateScanBudget {
		return true
	}
	sizes := make(copySizes)
	return sizes.of(update) <= maxPreviewCopy
}

// maxPreviewCopy is how many values a copy of an update may hold for a dry
// run to make one. A copy holds an object or a list the update reaches twice
// as two, so an update of a few objects can have a copy of any size: 40
// levels of one object held twice are 2^40 objects.
const maxPreviewCopy = 1 << 20

// copySizes holds, for each object and list of an update counted so far, the
// number of values a copy of it holds, or maxPreviewCopy+1 for any number
// above maxPreviewCopy. The update must not hold itself.
type copySizes map[scanNode]int

// of returns that number for v.
func (c copySizes) of(v any) int {
	var node scanNode
	switch member := v.(type) {
	case map[string]any:
		if len(member) == 0 {
			return 1
		}
		node = scanNode{pointer: reflect.ValueOf(member).Pointer(), length: -1}
	case []any:
		if len(member) == 0 {
			return 1
		}
		node = scanNode{pointer: reflect.ValueOf(&member[0]).Pointer(), length: len(member)}
	default:
		return 1
	}
	if size, counted := c[node]; counted {
		return size
	}
	size := 1
	switch member := v.(type) {
	case map[string]any:
		for _, value := range member {
			size = min(size+c.of(value), maxPreviewCopy+1)
		}
	case []any:
		for _, element := range member {
			size = min(size+c.of(element), maxPreviewCopy+1)
		}
	}
	c[node] = size
	return size
}

// leave records that the scan has read all of node.
func (s *updateScan) leave(node scanNode) {
	if s.state != nil {
		s.state[node] = false
	}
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
