package differ

import (
	"fmt"
	"math"
	"slices"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// In OAS 2.0 and 3.0 a required entry holds for nothing that is sent where the property
// it names is readOnly. The entry and the readOnly can stand apart: the schemas of an
// allOf apply to one value, so do what two of them say of one of its properties, and so
// on down. The functions here find which required entries a readOnly takes out of effect.

// unsentness says whether a property is readOnly, and so whether its required entry
// holds for nothing that is sent.
type unsentness uint8

const (
	isSent unsentness = iota
	// mayBeUnsent is the answer where a reference that is not followed may say so, and
	// past [maxAppliedPairs].
	mayBeUnsent
	isUnsent
)

// maxAppliedPairs bounds the pairs of schemas read as applying to one value. Past it any
// property may be readOnly whose name some schema, or a reference that is not followed,
// may say it of.
const maxAppliedPairs = 500_000

// requiredEntry is a name in the required list of a schema.
type requiredEntry struct {
	schema *parser.Schema
	name   string
}

// unsentEntries holds the required entries of a document whose property is, or may be,
// readOnly.
type unsentEntries struct {
	// names holds the names of the properties that are, or may be, readOnly in any
	// schema, and unfollowed says that a schema has a reference that is not followed. A
	// document with neither is not read further.
	names      map[string]bool
	unfollowed bool
	uses       *useWalk
	// pairs holds what the schemas applied together say, once a name is asked for.
	pairs *appliedWalk
}

// of returns what is known of the property that a required entry of a schema names.
func (u *unsentEntries) of(schema *parser.Schema, name string, maxPairs int) unsentness {
	if !u.names[name] && !u.unfollowed {
		return isSent
	}
	u.readPairs(maxPairs)
	switch known := u.pairs.found[requiredEntry{schema, name}]; {
	case known == isUnsent:
		return known
	case u.pairs.stopped && u.uses.doc.readOnlyProperty(schema.Properties[name]) == isUnsent:
		return isUnsent
	case u.pairs.stopped, u.pairs.beside[schema]:
		return mayBeUnsent
	default:
		return known
	}
}

func (u *unsentEntries) readPairs(maxPairs int) {
	if u.pairs == nil {
		u.pairs = readApplied(u.uses, maxPairs)
	}
}

// besideUnfollowed reports whether a schema is, or may be, applied together with a
// reference that is not followed, which may say of any property that it is readOnly.
func (u *unsentEntries) besideUnfollowed(schema *parser.Schema) bool {
	if !u.unfollowed {
		return false
	}
	u.readPairs(maxAppliedPairs)
	return u.pairs.stopped || u.pairs.beside[schema]
}

// readOnlyProperty reports whether the schema of a property says that the property is
// readOnly: itself, by its $ref, beside which OAS 2.0 and 3.0 ignore every keyword, or by
// an entry of its allOf, anyOf or oneOf.
func (r *refDoc) readOnlyProperty(property *parser.Schema) unsentness {
	said, known := r.annotated(property, func(s *parser.Schema) bool { return s.ReadOnly && !s.WriteOnly }, make(map[*parser.Schema]bool))
	switch {
	case said:
		return isUnsent
	case !known:
		return mayBeUnsent
	}
	return isSent
}

// annotated reports whether test holds for a schema, for what its $ref names, or for an
// entry of its allOf, anyOf or oneOf, any number of steps down. What is written beside a
// $ref counts from OAS 3.1. known is false where a reference that is not followed may say
// otherwise.
func (r *refDoc) annotated(schema *parser.Schema, test func(*parser.Schema) bool, seen map[*parser.Schema]bool) (said, known bool) {
	if schema == nil || seen[schema] {
		return false, true
	}
	seen[schema] = true
	known = true
	if schema.Ref != "" {
		target, ok := r.schemaAt(schema.Ref)
		if ok {
			said, known = r.annotated(target, test, seen)
		} else {
			known = false
		}
		if said || !r.besideSchemaRef {
			return said, known
		}
	}
	if test(schema) {
		return true, true
	}
	for _, entries := range [...][]*parser.Schema{schema.AllOf, schema.AnyOf, schema.OneOf} {
		for _, entry := range entries {
			entrySaid, entryKnown := r.annotated(entry, test, seen)
			if entrySaid {
				return true, true
			}
			known = known && entryKnown
		}
	}
	return false, known
}

// unsentRequired returns what a readOnly property takes out of effect for what is sent.
// That is nothing where the version has no such rule.
func (r *refDoc) unsentRequired() *unsentEntries {
	if r.unsent == nil {
		r.unsent = &unsentEntries{}
		if r.readOnlyUnsent {
			r.unsent.uses = walkEverything(r)
			r.unsent.readNames()
		}
	}
	return r.unsent
}

// readNames finds the names of the properties that may be readOnly.
func (u *unsentEntries) readNames() {
	u.names = make(map[string]bool)
	doc, seen := u.uses.doc, make(map[*parser.Schema]bool)
	var read func(schema *parser.Schema)
	read = func(schema *parser.Schema) {
		if schema == nil || seen[schema] {
			return
		}
		seen[schema] = true
		if schema.Ref != "" && !u.unfollowed {
			_, ok := doc.schemaAt(schema.Ref)
			u.unfollowed = !ok
		}
		for name, property := range schema.Properties {
			if !u.names[name] && doc.readOnlyProperty(property) != isSent {
				u.names[name] = true
			}
		}
		eachSubschema(schema, func(child *parser.Schema, _ keyword) { read(child) })
	}
	for schema := range u.uses.outermost {
		read(schema)
	}
}

// readApplied reads the pairs of schemas that apply to one value in a document. Where
// there are more than maxPairs, nothing found is kept, since what was found first
// depends on the order of the walk.
func readApplied(uses *useWalk, maxPairs int) *appliedWalk {
	w := &appliedWalk{doc: uses.doc, maxPairs: maxPairs, extensions: extensionsByBase(uses.beside.heldBy), seen: make(map[appliedPair]bool),
		readOnly: make(map[*parser.Schema]unsentness), found: make(map[requiredEntry]unsentness), beside: make(map[*parser.Schema]bool)}
	for schema, instance := range uses.outermost {
		w.itself(applied{schema, instance})
	}
	for len(w.pending) > 0 && !w.stopped {
		next := w.pending[len(w.pending)-1]
		w.pending = w.pending[:len(w.pending)-1]
		w.read(next)
	}
	if w.stopped {
		return &appliedWalk{stopped: true}
	}
	w.seen, w.pending, w.readOnly = nil, nil, nil
	return w
}

// walkEverything reads every operation and every component of a document, used or not.
func walkEverything(doc *refDoc) *useWalk {
	w := newUseWalk(doc)
	w.outermost = make(map[*parser.Schema]bool)
	for _, item := range doc.paths {
		w.pathItem(item, eitherWay)
	}
	for _, item := range doc.webhooks {
		w.pathItem(item, eitherWay)
	}
	reachAll(w, schemaComponent, doc.schemas)
	reachAll(w, parameterComponent, doc.parameters)
	reachAll(w, requestBodyComponent, doc.requestBodies)
	reachAll(w, responseComponent, doc.responses)
	reachAll(w, headerComponent, doc.headers)
	reachAll(w, pathItemComponent, doc.pathItems)
	reachAll(w, mediaTypeComponent, doc.mediaTypes)
	reachAll(w, callbackComponent, doc.callbacks)
	w.follow()
	return w
}

func reachAll[T any](w *useWalk, kind componentKind, components map[string]T) {
	for name := range components {
		w.reach(componentKey{kind, name}, eitherWay)
	}
}

// extensionsByBase returns, for each component, those an instance of it can be one of by
// a discriminator, through any number of steps, given the components that hold each.
func extensionsByBase(heldBy map[componentKey]map[string]bool) map[string][]string {
	direct := make(map[string][]string)
	for extension, bases := range heldBy {
		if extension.kind != schemaComponent {
			continue
		}
		for base := range bases {
			direct[base] = append(direct[base], extension.name)
		}
	}
	all := make(map[string][]string, len(direct))
	for base := range direct {
		found := map[string]bool{base: true}
		for todo := []string{base}; len(todo) > 0; {
			next := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			for _, extension := range direct[next] {
				if !found[extension] {
					found[extension] = true
					todo = append(todo, extension)
				}
			}
		}
		delete(found, base)
		all[base] = maputil.SortedKeys(found)
	}
	return all
}

// applied is a schema applied to a value. instance is as in [useWalk.schema].
type applied struct {
	schema   *parser.Schema
	instance bool
}

// appliedPair is two schemas applied to one value. inside says that the second is one
// the first applies there, so that the first is not taken apart again: the entries of
// one anyOf or oneOf are alternatives, and what one of them says of a property holds
// only for a value it accepts, which then needs no other entry.
type appliedPair struct {
	a, b   applied
	inside bool
}

// appliedWalk finds the pairs of schemas that apply to one value. Each pair is read
// once, so a recursive schema ends, and which pairs are found does not depend on the
// order they are read in.
type appliedWalk struct {
	doc        *refDoc
	extensions map[string][]string
	maxPairs   int
	seen       map[appliedPair]bool
	pending    []appliedPair
	// readOnly holds what the schema of each property read says.
	readOnly map[*parser.Schema]unsentness

	found map[requiredEntry]unsentness
	// beside holds the schemas applied together with a reference that is not followed,
	// which may say of any property that it is readOnly.
	beside map[*parser.Schema]bool
	// stopped says that there are more than maxPairs, so that nothing found is used.
	stopped bool
}

func (w *appliedWalk) add(pair appliedPair) {
	if w.stopped || pair.a.schema == nil || pair.b.schema == nil || w.seen[pair] {
		return
	}
	if len(w.seen) == w.maxPairs {
		w.stopped = true
		return
	}
	w.seen[pair] = true
	w.pending = append(w.pending, pair)
}

func (w *appliedWalk) itself(a applied) { w.add(appliedPair{a, a, true}) }

// together adds two schemas neither of which applies the other.
func (w *appliedWalk) together(a, b applied) {
	switch {
	case a.schema == b.schema:
		w.itself(a)
	case !w.seen[appliedPair{b, a, false}]:
		w.add(appliedPair{a, b, false})
	}
}

func (w *appliedWalk) read(pair appliedPair) {
	a, b := pair.a, pair.b
	parts, followed := w.parts(b)
	if a.schema == b.schema {
		w.says(a.schema, a.schema)
		for i, part := range parts {
			w.itself(part.applied)
			w.add(appliedPair{a, part.applied, true})
			for _, other := range parts[:i] {
				if w.stopped {
					return
				}
				if part.alternative == 0 || part.alternative != other.alternative {
					w.together(other.applied, part.applied)
				}
			}
		}
		eachSubschema(a.schema, func(child *parser.Schema, under keyword) {
			if under != inAllOf {
				w.itself(applied{child, true})
			}
		})
		if !followed {
			w.beside[a.schema] = true
		}
		return
	}

	w.says(a.schema, b.schema)
	w.says(b.schema, a.schema)
	w.values(a.schema, b.schema)
	if !followed {
		w.beside[a.schema] = true
	}
	for _, part := range parts {
		w.add(appliedPair{a, part.applied, pair.inside})
	}
	if pair.inside {
		return
	}
	parts, followed = w.parts(a)
	if !followed {
		w.beside[b.schema] = true
	}
	for _, part := range parts {
		w.together(part.applied, b)
	}
}

// says records the required entries of one schema whose property another, or the schema
// itself, says is readOnly. A property written beside a $ref says nothing in OAS 2.0 and
// 3.0. An entry written there comes into effect when the $ref does not hide it any more.
func (w *appliedWalk) says(schema, other *parser.Schema) {
	if schema != other && other.Ref != "" || len(other.Properties) == 0 {
		return
	}
	for _, name := range schema.Required {
		property := other.Properties[name]
		if property == nil {
			continue
		}
		says, known := w.readOnly[property]
		if !known {
			says = w.doc.readOnlyProperty(property)
			w.readOnly[property] = says
		}
		if says != isSent {
			entry := requiredEntry{schema, name}
			w.found[entry] = max(w.found[entry], says)
		}
	}
}

// appliedPart is a schema another one applies to the same value. Those with the same
// alternative, other than 0, are entries of one anyOf or oneOf.
type appliedPart struct {
	applied
	alternative int
}

// parts returns the schemas a schema applies to the same value, and false where it has a
// reference that is not followed. Keywords beside a $ref are ignored in OAS 2.0 and 3.0.
func (w *appliedWalk) parts(a applied) (parts []appliedPart, followed bool) {
	const allOf, anyOf, oneOf = 0, 1, 2
	if ref := a.schema.Ref; ref != "" {
		target, ok := w.doc.schemaAt(ref)
		if !ok {
			return nil, false
		}
		parts = append(parts, appliedPart{applied{target, a.instance}, oneOf})
		if name, _, isComponent := pathutil.LookupComponent(w.doc.schemas, ref, w.doc.schemaPrefix); isComponent && a.instance {
			for _, extension := range w.extensions[name] {
				parts = append(parts, appliedPart{applied{w.doc.schemas[extension], false}, oneOf})
			}
		}
	} else {
		for _, entry := range a.schema.AllOf {
			parts = append(parts, appliedPart{applied{entry, a.instance}, allOf})
		}
		for _, entry := range a.schema.AnyOf {
			parts = append(parts, appliedPart{applied{entry, true}, anyOf})
		}
		for _, entry := range a.schema.OneOf {
			parts = append(parts, appliedPart{applied{entry, true}, oneOf})
		}
		for _, entry := range [...]*parser.Schema{a.schema.If, a.schema.Then, a.schema.Else} {
			parts = append(parts, appliedPart{applied{entry, true}, allOf})
		}
		for _, entry := range a.schema.DependentSchemas {
			parts = append(parts, appliedPart{applied{entry, true}, allOf})
		}
	}
	return slices.DeleteFunc(parts, func(part appliedPart) bool { return part.schema == nil }), true
}

// values adds what two schemas applied to one value ask of the same property or element
// of it.
func (w *appliedWalk) values(a, b *parser.Schema) {
	if a.Ref != "" || b.Ref != "" {
		return
	}
	add := func(one, other *parser.Schema) { w.together(applied{one, true}, applied{other, true}) }
	restOfA, _ := a.AdditionalProperties.(*parser.Schema)
	restOfB, _ := b.AdditionalProperties.(*parser.Schema)
	for name, property := range a.Properties {
		if other, defined := b.Properties[name]; defined {
			add(property, other)
		} else {
			add(property, restOfB)
		}
	}
	for name, property := range b.Properties {
		if _, defined := a.Properties[name]; !defined {
			add(restOfA, property)
		}
	}
	add(restOfA, restOfB)

	for position := range max(tuplePositions(a), tuplePositions(b)) {
		add(elementAt(a, position), elementAt(b, position))
	}
	add(elementAt(a, math.MaxInt), elementAt(b, math.MaxInt))
}

func tuplePositions(schema *parser.Schema) int {
	tuple, _ := schemautil.SchemaTuple(schema.Items)
	return len(tuple)
}

// elementAt returns the schema for the element at a position, or nil.
func elementAt(schema *parser.Schema, position int) *parser.Schema {
	if tuple, isTuple := schemautil.SchemaTuple(schema.Items); isTuple && position < len(tuple) {
		return tuple[position]
	}
	rest, _ := ownRest(schema, items).(*parser.Schema)
	return rest
}

// saysReadOnly reports whether a schema says that a value is readOnly: see
// [refDoc.annotated].
func (r *refDoc) saysReadOnly(schema *parser.Schema) (said, known bool) {
	return r.annotated(schema, func(s *parser.Schema) bool { return s.ReadOnly }, make(map[*parser.Schema]bool))
}

// diffReadOnlyByVersionUnified reports a property that both documents define alike, and
// that a request could hold before and may be refused for now, because the version says
// another thing of its readOnly. That is what adding the keyword within one version does,
// so it is graded alike. A readOnly that one document alone writes is reported where it is
// written. holder is the schema of the target that defines the property.
func (d *Differ) diffReadOnlyByVersionUnified(name string, source, target, holder *parser.Schema, path string, result *DiffResult) {
	if d.Mode != ModeBreaking || d.sourceRefs.readOnlyUnsent == d.targetRefs.readOnlyUnsent || d.direction()&readOnlyBreaks == 0 {
		return
	}
	message := ""
	if d.targetRefs.readOnlyUnsent {
		message = d.unsentByVersion(source, target, holder)
	} else if d.appliesByVersion(source, target) {
		message = "property %q may be refused in a request now: from OAS 3.1 a readOnly beside a $ref applies"
	}
	if message == "" {
		return
	}
	severity := SeverityError
	if d.at.ignored {
		severity = SeverityInfo
	}
	d.addChange(result, path, ChangeTypeModified, CategorySchema, severity, source, target, fmt.Sprintf(message, name))
}

// unsentByVersion returns what to say of a property that is readOnly in both documents,
// where the version goes from OAS 3.1 or later to 3.0 or 2.0, and nothing of another.
func (d *Differ) unsentByVersion(source, target, holder *parser.Schema) string {
	switch is := d.targetRefs.readOnlyProperty(target); {
	case is != isSent:
		if said, known := d.sourceRefs.saysReadOnly(source); !said && known {
			return ""
		}
		if is == isUnsent {
			return "property %q should not be sent in a request now: before OAS 3.1 a readOnly property is no part of one"
		}
	case !d.targetRefs.unsentRequired().besideUnfollowed(holder):
		return ""
	}
	return "property %q may be one that should not be sent in a request now: before OAS 3.1 a readOnly property is no part of one, and whether this one is readOnly is not worked out"
}

// appliesByVersion reports whether a readOnly that the source writes beside a $ref, where
// OAS 2.0 and 3.0 ignore it, applies in the target.
func (d *Differ) appliesByVersion(source, target *parser.Schema) bool {
	if said, _ := d.targetRefs.saysReadOnly(target); !said {
		return false
	}
	if said, _ := d.sourceRefs.saysReadOnly(source); said {
		return false
	}
	asTheTarget := refDoc{schemas: d.sourceRefs.schemas, schemaPrefix: d.sourceRefs.schemaPrefix, besideSchemaRef: true}
	said, _ := asTheTarget.saysReadOnly(source)
	return said
}

// readOnlyRuleGrade grades a schema of the target for properties or elements that no name
// is given for, where the source let one stand. From OAS 3.1 a request can be refused for
// what such a schema calls readOnly. OAS 2.0 and 3.0 give readOnly a meaning in properties
// alone.
func (d *Differ) readOnlyRuleGrade(severity Severity, source, target any) Severity {
	schema, isSchema := target.(*parser.Schema)
	if !isSchema || d.targetRefs.readOnlyUnsent || accepted(source) == acceptedNone || d.gradeWhere(readOnlyBreaks) != SeverityError {
		return severity
	}
	if said, _ := d.targetRefs.saysReadOnly(schema); !said {
		return severity
	}
	return SeverityError
}
