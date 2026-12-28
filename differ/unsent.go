package differ

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// In OAS 2.0 and 3.0 a required entry holds for nothing that is sent where the property
// it names is readOnly. The entry and the readOnly can stand apart: the schemas of an
// allOf apply to one value, so do what two of them say of one of its properties, and so
// on down. A writeOnly does the same for what is received, at every version. The functions here
// find which required entries either takes out of effect.

// unsentness says whether a property is readOnly, and so whether its required entry
// holds for nothing that is sent. Of a writeOnly one it says the same of what is received.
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

// requiredEntry is a name in the required list of a schema, and what is said of the
// property.
type requiredEntry struct {
	schema *parser.Schema
	name   string
	what   annotation
}

// requiredName is a name in the required list of a schema.
type requiredName struct {
	schema *parser.Schema
	name   string
}

// unsentEntries holds the required entries of a document whose property is, or may be,
// readOnly, or writeOnly: what says which.
type unsentEntries struct {
	what annotation
	// names holds the names of the properties that are, or may be, so in any schema, and
	// unfollowed says that a schema has a reference that is not followed. A document with
	// neither is not read further.
	names      map[string]bool
	unfollowed bool
	uses       *useWalk
	// loose holds what [unsentEntries.namedLoose] found.
	loose map[string]bool
}

// of returns what is known of the property that a required entry of a schema names. One that
// is both readOnly and writeOnly, whichever schemas say so, is neither here.
func (u *unsentEntries) of(schema *parser.Schema, name string, maxPairs int) unsentness {
	if !u.names[name] && !u.unfollowed {
		return isSent
	}
	pairs, written := u.readPairs(maxPairs), u.uses.doc.asWritten(schema)
	switch known := pairs.found[requiredEntry{written, name, u.what}]; {
	case known == isUnsent && pairs.found[requiredEntry{written, name, u.what.other()}] == isUnsent:
		return isSent
	case known == isUnsent:
		return known
	case pairs.stopped && u.uses.doc.saysOfProperty(schema.Properties[name], u.what) == isUnsent:
		return isUnsent
	case pairs.stopped, pairs.beside[written]:
		return mayBeUnsent
	default:
		return known
	}
}

// both reports whether the property that a required entry of a schema names is readOnly and
// writeOnly, whichever schemas applied to the object say so.
func (u *unsentEntries) both(schema *parser.Schema, name string) bool {
	if !u.names[name] {
		return false
	}
	found, schema := u.readPairs(maxAppliedPairs).found, u.uses.doc.asWritten(schema)
	return found[requiredEntry{schema, name, u.what}] == isUnsent && found[requiredEntry{schema, name, u.what.other()}] == isUnsent
}

// holdsEitherWay reports whether a required entry holds though its property may be one that
// takes it out of effect: the other annotation is known, so the property would be both.
func (u *unsentEntries) holdsEitherWay(schema *parser.Schema, name string) bool {
	return u.readPairs(maxAppliedPairs).found[requiredEntry{u.uses.doc.asWritten(schema), name, u.what.other()}] == isUnsent
}

// definedBeside reports whether another schema applied together with the given one defines the
// property that a required entry of it names.
func (u *unsentEntries) definedBeside(schema *parser.Schema, name string) bool {
	return u.readPairs(maxAppliedPairs).defined[requiredName{u.uses.doc.asWritten(schema), name}]
}

// readPairs returns what the schemas applied together say, which is read once a name is
// asked for.
func (u *unsentEntries) readPairs(maxPairs int) *appliedWalk {
	doc := u.uses.doc
	if doc.pairs == nil {
		doc.pairs = readApplied(u.uses, maxPairs)
	}
	return doc.pairs
}

// namedLoose returns the names of the properties that are, or may be, readOnly by one of
// the given schemas, which hold a reference that is not followed, or by one it applies to
// the same value.
func (u *unsentEntries) namedLoose(loose map[*parser.Schema]bool) map[string]bool {
	if u.loose == nil {
		u.loose = make(map[string]bool)
		doc, seen := u.uses.doc, make(map[*parser.Schema]bool)
		for whole := range loose {
			doc.anyWritten(whole, func(schema *parser.Schema) bool {
				for name, property := range schema.Properties {
					if doc.saysOfProperty(property, u.what) != isSent {
						u.loose[name] = true
					}
				}
				return false
			}, seen)
		}
	}
	return u.loose
}

// besideUnfollowed reports whether a schema is, or may be, applied together with a
// reference that is not followed, which may say of any property that it is readOnly.
func (u *unsentEntries) besideUnfollowed(schema *parser.Schema) bool {
	if !u.unfollowed {
		return false
	}
	pairs := u.readPairs(maxAppliedPairs)
	return pairs.stopped || pairs.beside[schema]
}

// entryState is what the schemas applied to one value say of a property that one of them
// requires. both says that it is readOnly and writeOnly, and other that the annotation not asked
// about is known, so that the entry holds even if the property may have the one asked about.
type entryState struct {
	unsent      unsentness
	both, other bool
	// always says that a schema applied to every value says the annotation asked about, and
	// not only an entry of an anyOf or the like that requires the property.
	always bool
}

// inValue returns the state of each required entry of the schemas applied to the value a schema
// is applied to, for the names asked about. An annotation that an entry of an anyOf or the like
// writes holds for some values alone, so there it may be so.
func (u *unsentEntries) inValue(whole *parser.Schema, asked func(name string) bool) map[string]entryState {
	states, says, sure := make(map[string]entryState), make(map[string][annotations]answer), make(map[string]bool)
	doc, unfollowed := u.uses.doc, answer(no)
	followed := doc.eachApplied(whole, func(part *parser.Schema, always bool) bool {
		for _, name := range part.Required {
			if asked(name) {
				states[name] = entryState{}
			}
		}
		for name, property := range part.Properties {
			if !asked(name) {
				continue
			}
			said := says[name]
			for what := range annotations {
				found := doc.annotated(property, what)
				switch {
				case found == yes && always:
					sure[name] = true
				case found == yes && !isPropertyRequired(name, part.Required):
					found = maybe
				}
				said[what] |= found
			}
			says[name] = said
		}
		return true
	})
	if !followed {
		unfollowed = maybe
	}
	for name := range states {
		known, other := says[name][u.what]|unfollowed, says[name][u.what.other()]&yes != 0
		switch {
		case known&yes == 0:
			states[name] = entryState{unsent: known.unsentness(), other: other}
		case other:
			states[name] = entryState{both: true, other: true}
		default:
			states[name] = entryState{unsent: isUnsent, always: sure[name]}
		}
	}
	return states
}

// eachApplied calls visit for each schema applied to the value that the given one is applied to,
// whose keywords count, until visit returns false. always says that it applies to every value,
// and not only to those that an entry of an anyOf or the like is for. It reports whether every
// reference met is followed.
func (r *refDoc) eachApplied(whole *parser.Schema, visit func(part *parser.Schema, always bool) bool) (followed bool) {
	type step struct {
		schema *parser.Schema
		always bool
	}
	followed = true
	seen := make(map[step]bool)
	for todo := []step{{whole, true}}; len(todo) > 0; {
		at := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if at.schema == nil || seen[at] || seen[step{at.schema, true}] {
			continue
		}
		seen[at] = true
		if at.schema.Ref != "" {
			target, ok := r.schemaAt(at.schema.Ref)
			followed = followed && ok
			todo = append(todo, step{target, at.always})
			if !r.besideSchemaRef {
				continue
			}
		}
		followed = followed && (!r.besideSchemaRef || at.schema.DynamicRef == "")
		if !visit(at.schema, at.always) {
			return followed
		}
		for _, entry := range at.schema.AllOf {
			todo = append(todo, step{entry, at.always})
		}
		for _, entries := range [...][]*parser.Schema{at.schema.AnyOf, at.schema.OneOf, {at.schema.If, at.schema.Then, at.schema.Else}} {
			for _, entry := range entries {
				todo = append(todo, step{entry, at.always && len(entries) == 1})
			}
		}
		for _, entry := range at.schema.DependentSchemas {
			todo = append(todo, step{entry, false})
		}
	}
	return followed
}

// conditional returns the if of a schema with its then and else, which say nothing where no if
// stands beside them.
func conditional(schema *parser.Schema) []*parser.Schema {
	if schema.If == nil {
		return nil
	}
	return []*parser.Schema{schema.If, schema.Then, schema.Else}
}

// diffRequiredInValueUnified reports the required entries that hold, or hold no more, for the
// value at d.at, where [unsentEntries.of] cannot tell: it answers alike in both documents when
// the entry holds for nothing somewhere in each, which can be at another use of its schema.
// source and target are the outermost schemas applied to the value. Only what breaks a client is
// reported, and only where no component applied there shows the same change.
func (d *Differ) diffRequiredInValueUnified(source, target *parser.Schema, report func(name, message string, required bool, ways direction)) {
	if namesOnly(source) && namesOnly(target) || !appliesOthers(source) && !appliesOthers(target) {
		return // graded in the component, or in the property
	}
	for what := range annotations {
		entries, ways := (*refDoc).unreceivedRequired, writeOnlyBreaks
		if what == saysReadOnly {
			if !d.sourceRefs.readOnlyUnsent || !d.targetRefs.readOnlyUnsent {
				continue
			}
			entries, ways = (*refDoc).unsentRequired, readOnlyBreaks
		}
		from, to := entries(&d.sourceRefs), entries(&d.targetRefs)
		if len(from.names) == 0 && !from.unfollowed || len(to.names) == 0 && !to.unfollowed {
			continue
		}
		asked := func(name string) bool {
			return (from.names[name] || from.unfollowed) && (to.names[name] || to.unfollowed)
		}
		after := to.inValue(target, asked)
		if len(after) == 0 {
			continue
		}
		for name, was := range from.inValue(source, asked) {
			is, inBoth := after[name]
			if !inBoth || was.unsent == is.unsent && was.always == is.always || was.other && was.unsent == mayBeUnsent || is.other && is.unsent == mayBeUnsent {
				continue
			}
			required := was.unsent > is.unsent || was.unsent == is.unsent && was.always
			if d.at.ignored || !(ways & d.direction()).breaks(requiredEffect(required)) || d.gradedElsewhere(from, to, source, target, name, required) {
				continue
			}
			held, off := inSource, inTarget
			if required {
				held, off = inTarget, inSource
			}
			values, unused := [documents]*parser.Schema{source, target}, [documents]*unsentEntries{from, to}
			if !d.inSomeUse(held, unused[held], values[held], name, true) || !d.inSomeUse(off, unused[off], values[off], name, false) {
				continue
			}
			report(name, entryChange(name, what, was, is), required, ways)
		}
	}
}

// namesOnly reports whether a schema is a $ref with nothing beside it that bears on a required
// entry.
func namesOnly(schema *parser.Schema) bool {
	return schema.Ref != "" && len(schema.Required)+len(schema.Properties)+len(schema.AllOf)+len(schema.AnyOf)+len(schema.OneOf)+len(schema.DependentSchemas) == 0 &&
		schema.If == nil && schema.Then == nil && schema.Else == nil
}

// gradedElsewhere reports whether the change to a required entry in the value that source and
// target are applied to shows at every schema that holds the entry, at the property, or in a
// component applied there.
func (d *Differ) gradedElsewhere(from, to *unsentEntries, source, target *parser.Schema, name string, required bool) bool {
	before, inSourceProperties := source.Properties[name]
	after, inTargetProperties := target.Properties[name]
	requiredByBoth := isPropertyRequired(name, source.Required) && isPropertyRequired(name, target.Required)
	switch {
	case inSourceProperties && inTargetProperties && (d.sourceRefs.annotated(before, from.what) == yes) != (d.targetRefs.annotated(after, to.what) == yes):
		return true
	case requiredByBoth && inSourceProperties && !inTargetProperties && d.sourceRefs.annotated(before, from.what) == yes,
		requiredByBoth && !inSourceProperties && inTargetProperties && d.targetRefs.annotated(after, to.what) == yes:
		return true
	}

	changed := func(was, is unsentness) bool { return required && was > is || !required && was < is }
	var states [documents][]unsentness
	named := make(map[string]bool) // the components applied to the value in the source
	for s := range documents {
		doc, entries := d.refsOf(s), [documents]*unsentEntries{from, to}[s]
		value := doc.asWritten([documents]*parser.Schema{source, target}[s])
		doc.eachApplied(value, func(part *parser.Schema, _ bool) bool {
			if isPropertyRequired(name, part.Required) {
				states[s] = append(states[s], entries.of(part, name, maxAppliedPairs))
			}
			if component, ok := doc.rootName(part); ok && part != value && s == inSource {
				named[component] = true
			}
			return true
		})
	}
	shown := len(states[inSource]) > 0 && len(states[inTarget]) > 0
	for _, was := range states[inSource] {
		shown = shown && !slices.ContainsFunc(states[inTarget], func(is unsentness) bool { return !changed(was, is) })
	}
	if shown {
		return true
	}
	found := false
	value, only := d.targetRefs.asWritten(target), func(asked string) bool { return asked == name }
	d.targetRefs.eachApplied(value, func(part *parser.Schema, _ bool) bool {
		if component, ok := d.targetRefs.rootName(part); ok && part != value && named[component] {
			was, inBefore := from.inValue(d.sourceRefs.schemas[component], only)[name]
			is, inAfter := to.inValue(part, only)[name]
			found = inBefore && inAfter && changed(was.unsent, is.unsent)
		}
		return !found
	})
	return found
}

// inSomeUse reports whether a required entry of what a schema of one document is applied to
// holds, or with holds false does not, for some value: where the schema is a component, at some
// use of it. What other schemas applied at a use say can settle the entry for all of its values.
func (d *Differ) inSomeUse(s side, u *unsentEntries, whole *parser.Schema, name string, holds bool) bool {
	doc, beside := d.refsOf(s), &d.documentUses()[s].beside
	only := func(asked string) bool { return asked == name }
	seen := make(map[*parser.Schema]bool)
	for todo := []*parser.Schema{doc.asWritten(whole)}; len(todo) > 0; {
		at := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[at] {
			continue
		}
		seen[at] = true
		if state := u.inValue(at, only)[name]; holds && state.unsent == isUnsent && state.always || !holds && state.other {
			continue
		}
		component, isComponent := doc.rootName(at)
		key := componentKey{schemaComponent, component}
		if !isComponent || len(beside.places[key]) == 0 || len(beside.heldBy[key]) > 0 {
			return true
		}
		for use := range beside.places[key] {
			todo = append(todo, use.whole)
		}
	}
	return false
}

// entryChange says what became of a required entry in the value it is asked of.
func entryChange(name string, what annotation, was, is entryState) string {
	value, says := "request", "readOnly"
	if what == saysWriteOnly {
		value, says = "response", "writeOnly"
	}
	switch {
	case was.unsent == isUnsent && is.unsent == isUnsent && is.always:
		return fmt.Sprintf("required field %q no longer holds for a %s: the property is %s for every value now", name, value, says)
	case was.unsent == isUnsent && is.unsent == isUnsent:
		return fmt.Sprintf("required field %q may hold for a %s now: the property is no longer %s for every value", name, value, says)
	case was.unsent == isUnsent && is.both:
		return fmt.Sprintf("required field %q holds for a %s now: the property is readOnly and writeOnly now", name, value)
	case was.unsent == isUnsent && is.unsent == isSent:
		return fmt.Sprintf("required field %q holds for a %s now: the property is no longer %s", name, value, says)
	case was.unsent == isUnsent:
		return fmt.Sprintf("required field %q may hold for a %s now: the property is no longer known to be %s", name, value, says)
	case is.unsent == isSent:
		return fmt.Sprintf("required field %q may hold for a %s only now: whether the property was %s is not worked out", name, value, says)
	case is.unsent == mayBeUnsent:
		return fmt.Sprintf("required field %q may no longer hold for a %s: whether the property is %s now is not worked out", name, value, says)
	case was.unsent == mayBeUnsent:
		return fmt.Sprintf("required field %q may no longer hold for a %s: the property is %s now, and whether it was before is not worked out", name, value, says)
	}
	return fmt.Sprintf("required field %q no longer holds for a %s: the property is %s now", name, value, says)
}

// annotation is what a schema can say of who sends a value.
type annotation uint8

const (
	saysReadOnly annotation = iota
	saysWriteOnly
	annotations
)

func (a annotation) other() annotation { return saysWriteOnly - a }

func (a annotation) on(schema *parser.Schema) bool {
	if a == saysReadOnly {
		return schema.ReadOnly
	}
	return schema.WriteOnly
}

// answer is what is known of a question. The answers of several schemas are combined by
// an or, and one that is known is yes whatever else is not.
type answer uint8

const (
	no answer = 0
	// maybe is the answer of a reference that is not followed.
	maybe answer = 1 << iota
	yes
)

// saysOfProperty reports whether the schema of a property says that the property is
// readOnly, or writeOnly, and not the other one too: itself, by its $ref, beside which OAS
// 2.0 and 3.0 ignore every keyword, or by an entry of its allOf, anyOf or oneOf.
func (r *refDoc) saysOfProperty(property *parser.Schema, what annotation) unsentness {
	if r.annotated(property, what.other()) == yes {
		return isSent
	}
	return r.annotated(property, what).unsentness()
}

func (a answer) unsentness() unsentness {
	switch a {
	case yes:
		return isUnsent
	case maybe:
		return mayBeUnsent
	}
	return isSent
}

// annotated reports whether an annotation is written on a schema, on what its $ref names,
// or on an entry of its allOf, anyOf or oneOf, any number of steps down. What is written
// beside a $ref counts from OAS 3.1.
func (r *refDoc) annotated(schema *parser.Schema, what annotation) answer {
	written := func(schema *parser.Schema) answer {
		if (schema.Ref == "" || r.besideSchemaRef) && what.on(schema) {
			return yes
		}
		return no
	}
	switch {
	case schema == nil:
		return no
	case written(schema) == yes:
		return yes
	case schema.Ref == "" && len(schema.AllOf)+len(schema.AnyOf)+len(schema.OneOf) == 0:
		return no
	case r.annotatedBy[what] == nil:
		r.annotatedBy[what] = make(map[*parser.Schema]answer)
	}
	found := gather(r.annotatedBy[what], schema, func(schema *parser.Schema, lead func(*parser.Schema)) answer {
		says := written(schema)
		if schema.Ref != "" {
			target, ok := r.schemaAt(schema.Ref)
			if !ok {
				says |= maybe
			}
			lead(target)
			if !r.besideSchemaRef {
				return says
			}
		}
		for _, entries := range [...][]*parser.Schema{schema.AllOf, schema.AnyOf, schema.OneOf} {
			for _, entry := range entries {
				lead(entry)
			}
		}
		return says
	})
	if found&yes != 0 {
		return yes
	}
	return found
}

// gather returns the or of what read says of a schema and of every schema it leads to,
// any number of steps away. read calls lead for each schema one step away. known keeps the
// answer of each schema read, so that one that many lead to is read once. The answers go
// from each schema to those that lead to it, so that they are complete in a cycle too.
func gather[T ~uint8 | ~uint16](known map[*parser.Schema]T, schema *parser.Schema, read func(schema *parser.Schema, lead func(*parser.Schema)) T) T {
	if found, done := known[schema]; done {
		return found
	}
	var walk struct {
		at    *parser.Schema // the schema being read
		found T              // what the schemas it leads to are known to say from before
		todo  []*parser.Schema
		// leading holds, for each schema met here, those that lead to it.
		leading map[*parser.Schema][]*parser.Schema
	}
	lead := func(part *parser.Schema) {
		if part == nil {
			return
		}
		from, met := walk.leading[part]
		if !met && part != schema {
			if found, done := known[part]; done {
				walk.found |= found
				return
			}
			walk.todo = append(walk.todo, part)
		}
		if walk.leading == nil {
			walk.leading = make(map[*parser.Schema][]*parser.Schema)
		}
		walk.leading[part] = append(from, walk.at)
	}
	walk.at = schema
	var told []*parser.Schema // whose answer is still to be passed on
	for {
		walk.found = 0
		own := read(walk.at, lead)
		known[walk.at] = own | walk.found
		if known[walk.at] != 0 && walk.leading != nil {
			told = append(told, walk.at)
		}
		last := len(walk.todo) - 1
		if last < 0 {
			break
		}
		walk.at, walk.todo = walk.todo[last], walk.todo[:last]
	}
	for len(told) > 0 {
		next := told[len(told)-1]
		told = told[:len(told)-1]
		for _, from := range walk.leading[next] {
			if known[from]|known[next] != known[from] {
				known[from] |= known[next]
				told = append(told, from)
			}
		}
	}
	return known[schema]
}

// refAlone returns a schema without what it writes beside its $ref and the document
// ignores, or the schema itself where that is nothing. What says nothing of the values
// stays. So does what the $ref leads to as well, where other, the schema it is compared
// with, writes that keyword too: it holds at every version then. A nullable stays where other
// writes one, since it does nothing in either. A writeOnly that the $ref leads to stays
// whatever other writes.
func (r *refDoc) refAlone(schema, other *parser.Schema) *parser.Schema {
	if !r.onlyRef(schema) || !constrainsBesideRef(schema) && !schema.ReadOnly && !schema.WriteOnly {
		return schema
	}
	pair := [2]*parser.Schema{schema, other}
	alone, read := r.alone[pair]
	if !read {
		alone = &parser.Schema{Ref: schema.Ref, Title: schema.Title, Description: schema.Description, Deprecated: schema.Deprecated,
			Nullable: schema.Nullable && other.Nullable, Extra: schema.Extra,
			ReadOnly:  schema.ReadOnly && other.ReadOnly && r.annotated(schema, saysReadOnly) == yes,
			WriteOnly: schema.WriteOnly && r.annotated(schema, saysWriteOnly) == yes}
		ignored := r.repeatRef(alone, schema, other, true)
		if !constrainsBesideRef(&ignored) && alone.ReadOnly == schema.ReadOnly && alone.WriteOnly == schema.WriteOnly {
			alone = schema
		}
		r.keepAlone(pair, alone)
	}
	return alone
}

// asWritten returns the schema of the document that [refDoc.refAlone] or
// [refDoc.withoutRepeats] returned one for.
func (r *refDoc) asWritten(schema *parser.Schema) *parser.Schema {
	if written, ok := r.written[schema]; ok {
		return written
	}
	return schema
}

// asked is a keyword a schema writes, with a spelling of its value, or a name in its
// required list.
type asked struct{ keyword, value string }

// repeatable holds the keywords that can be written beside a $ref to repeat what it names.
// One that others beside it give its meaning, or that holds schemas, is not among them, and
// required is read name by name. value returns nil where a schema does not write the keyword.
var repeatable = [...]struct {
	keyword string
	value   func(*parser.Schema) any
	copy    func(to, from *parser.Schema)
}{
	{"type", func(s *parser.Schema) any { return orNone(formatSchemaType(s.Type)) }, func(to, from *parser.Schema) { to.Type = from.Type }},
	{"enum", func(s *parser.Schema) any { return enumMembers(s.Enum) }, func(to, from *parser.Schema) { to.Enum = from.Enum }},
	{"uniqueItems", func(s *parser.Schema) any { return orNone(s.UniqueItems) }, func(to, from *parser.Schema) { to.UniqueItems = from.UniqueItems }},
	{"format", func(s *parser.Schema) any { return orNone(s.Format) }, func(to, from *parser.Schema) { to.Format = from.Format }},
	{"pattern", func(s *parser.Schema) any { return orNone(s.Pattern) }, func(to, from *parser.Schema) { to.Pattern = from.Pattern }},
	{"maximum", func(s *parser.Schema) any { return bound(s.Maximum, s.ExclusiveMaximum) },
		func(to, from *parser.Schema) { to.Maximum, to.ExclusiveMaximum = from.Maximum, from.ExclusiveMaximum }},
	{"minimum", func(s *parser.Schema) any { return bound(s.Minimum, s.ExclusiveMinimum) },
		func(to, from *parser.Schema) { to.Minimum, to.ExclusiveMinimum = from.Minimum, from.ExclusiveMinimum }},
	{"multipleOf", func(s *parser.Schema) any { return pointed(s.MultipleOf) }, func(to, from *parser.Schema) { to.MultipleOf = from.MultipleOf }},
	{"maxLength", func(s *parser.Schema) any { return pointed(s.MaxLength) }, func(to, from *parser.Schema) { to.MaxLength = from.MaxLength }},
	{"minLength", func(s *parser.Schema) any { return pointed(s.MinLength) }, func(to, from *parser.Schema) { to.MinLength = from.MinLength }},
	{"maxItems", func(s *parser.Schema) any { return pointed(s.MaxItems) }, func(to, from *parser.Schema) { to.MaxItems = from.MaxItems }},
	{"minItems", func(s *parser.Schema) any { return pointed(s.MinItems) }, func(to, from *parser.Schema) { to.MinItems = from.MinItems }},
	{"maxProperties", func(s *parser.Schema) any { return pointed(s.MaxProperties) }, func(to, from *parser.Schema) { to.MaxProperties = from.MaxProperties }},
	{"minProperties", func(s *parser.Schema) any { return pointed(s.MinProperties) }, func(to, from *parser.Schema) { to.MinProperties = from.MinProperties }},
}

// enumMembers returns a value that is the same for two enums with the same members, in
// whatever order and however often each is written, or nil for no enum. Where a member has no
// key, as a date in YAML has none, it is the enum itself.
func enumMembers(enum []any) any {
	if enum == nil {
		return nil
	}
	members := make([]string, len(enum))
	for i, member := range enum {
		key, ok := equalutil.AppendJSONKey(nil, member)
		if !ok {
			return enum
		}
		members[i] = string(key)
	}
	slices.Sort(members)
	return slices.Compact(members)
}

// orNone returns a value, or nil for the zero one.
func orNone[T comparable](value T) any {
	var none T
	if value == none {
		return nil
	}
	return value
}

// pointed returns what a pointer points to, or nil.
func pointed[T any](value *T) any {
	if value == nil {
		return nil
	}
	return *value
}

// bound returns a maximum or a minimum with its exclusive keyword, or nil where neither is
// written.
func bound(limit *float64, exclusive any) any {
	if limit == nil && exclusive == nil {
		return nil
	}
	return []any{pointed(limit), exclusive}
}

// repeatRef copies to repeated each keyword a schema writes beside its $ref that the $ref
// leads to alike and that other writes, or where written is false does not write. It returns
// the schema without them.
func (r *refDoc) repeatRef(repeated, schema, other *parser.Schema, written bool) (rest parser.Schema) {
	rest = *schema
	target, _ := r.schemaAt(schema.Ref)
	for _, keyword := range repeatable {
		if value := keyword.value(schema); value != nil && (keyword.value(other) != nil) == written {
			if spelled, ok := equalutil.AppendJSONKey(nil, value); ok && r.asks(target, asked{keyword.keyword, string(spelled)}) {
				keyword.copy(repeated, schema)
				keyword.copy(&rest, &parser.Schema{})
			}
		}
	}
	rest.Required = nil
	var listed map[string]bool // the names other requires
	if len(schema.Required) > 0 {
		listed = make(map[string]bool, len(other.Required))
		for _, name := range other.Required {
			listed[name] = true
		}
	}
	for _, name := range schema.Required {
		if listed[name] == written && r.asks(target, asked{"required", name}) {
			repeated.Required = append(repeated.Required, name)
		} else {
			rest.Required = append(rest.Required, name)
		}
	}
	return rest
}

// withoutRepeats returns a schema of a document that reads the keywords beside a $ref without
// those that repeat what the $ref leads to and that other does not write, or the schema itself
// where there is none. other is what [refDoc.refAlone] left of a $ref in a document that
// ignores them, so what both lead to is asked in both.
func (r *refDoc) withoutRepeats(schema, other *parser.Schema) *parser.Schema {
	if !r.besideSchemaRef || schema.Ref == "" || other.Ref == "" || !constrainsBesideRef(schema) {
		return schema
	}
	pair := [2]*parser.Schema{schema, other}
	without, read := r.alone[pair]
	if !read {
		var repeated parser.Schema
		rest := r.repeatRef(&repeated, schema, other, false)
		without = &rest
		if !constrainsBesideRef(&repeated) {
			without = schema
		}
		r.keepAlone(pair, without)
	}
	return without
}

// leavesOut reports whether [refDoc.refAlone], which returned alone for a schema, can leave
// out the keyword under which a change to the schema at path is reported.
func leavesOut(schema, alone *parser.Schema, change *Change, path string) bool {
	switch strings.TrimPrefix(change.Path, path) {
	case ".$ref", ".title", ".description", ".deprecated", ".nullable":
		return false
	case ".readOnly":
		return schema.ReadOnly != alone.ReadOnly
	case ".writeOnly":
		return schema.WriteOnly != alone.WriteOnly
	}
	return alone != schema && change.Category != CategoryExtension
}

// keepAlone keeps what a schema is compared as with another.
func (r *refDoc) keepAlone(pair [2]*parser.Schema, alone *parser.Schema) {
	if r.alone == nil {
		r.alone, r.written = make(map[[2]*parser.Schema]*parser.Schema), make(map[*parser.Schema]*parser.Schema)
	}
	r.alone[pair], r.written[alone] = alone, pair[0]
}

// askedSet holds up to 64 of the things that some schema of a document asks, one in each bit.
type askedSet uint64

// askedAt is the place of a thing asked: the set it is in, and its bit there.
type askedAt struct {
	set int
	bit askedSet
}

// refTarget is what a schema that a $ref names asks, itself or in an entry of its allOf, any
// number of steps down. It asks as well what every schema of one of the groups asks: the one
// that a $ref there names, or the entries of an anyOf or a oneOf there.
type refTarget struct {
	asks   map[int]askedSet
	groups [][]*parser.Schema
}

// askedByAll is a group of schemas of which one asks some things, once all of the group do.
type askedByAll struct {
	of   *parser.Schema
	what askedSet
	// left holds those of the group still to be asked about. The first is asked first, so
	// that one that asks none of it ends the reading of the group.
	left []*parser.Schema
}

// asks reports whether a schema that a $ref names asks something of every value, itself or by
// the schemas it applies, any number of steps away. In a cycle one does only where that
// follows without the cycle.
func (r *refDoc) asks(target *parser.Schema, what asked) bool {
	if target == nil {
		return false
	}
	for todo := []*parser.Schema{target}; len(todo) > 0; {
		at := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if _, read := r.targets[at]; !read {
			for _, group := range r.readTarget(at).groups {
				todo = append(todo, group...)
			}
		}
	}
	at, written := r.askedAt[what]
	if !written {
		return false
	}
	if _, read := r.asked[at.set][target]; !read {
		r.readAsked(target, at.set)
	}
	return r.asked[at.set][target]&at.bit != 0
}

// readAsked finds which things of a set a schema asks, and those it leads to. They are looked
// for together, so that a long required list does not have the schemas read for each name.
func (r *refDoc) readAsked(target *parser.Schema, set int) {
	known := r.asked[set]
	waiting := make(map[*parser.Schema][]askedByAll)
	var told []*parser.Schema // whose answer is still to be passed on
	tell := func(schema *parser.Schema, what askedSet) {
		if what&^known[schema] != 0 {
			known[schema] |= what
			told = append(told, schema)
		}
	}
	todo := []*parser.Schema{target}
	next := func(group askedByAll) {
		for ; len(group.left) > 0; group.left = group.left[1:] {
			first := group.left[0]
			if missing := group.what &^ known[first]; missing != 0 {
				waiting[first] = append(waiting[first], askedByAll{group.of, missing, group.left})
				todo = append(todo, first)
			}
			if group.what &= known[first]; group.what == 0 {
				return
			}
		}
		tell(group.of, group.what)
	}
	for len(todo)+len(told) > 0 {
		if last := len(told) - 1; last >= 0 {
			groups := waiting[told[last]]
			delete(waiting, told[last])
			told = told[:last]
			for _, group := range groups {
				next(group)
			}
			continue
		}
		at := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if _, read := known[at]; read {
			continue
		}
		known[at] = 0
		found := r.targets[at]
		tell(at, found.asks[set])
		for _, group := range found.groups {
			next(askedByAll{at, ^found.asks[set], group})
		}
	}
}

// readTarget reads a schema that a $ref names, or an entry of its anyOf or oneOf, and notes
// what it asks. What is written beside a further $ref is left out at every version.
func (r *refDoc) readTarget(target *parser.Schema) *refTarget {
	found := &refTarget{asks: make(map[int]askedSet)}
	if r.targets == nil {
		r.targets, r.askedAt = make(map[*parser.Schema]*refTarget), make(map[asked]askedAt)
	}
	r.targets[target] = found
	note := func(what asked) {
		at, known := r.askedAt[what]
		if !known {
			at = askedAt{len(r.askedAt) / 64, 1 << (len(r.askedAt) % 64)}
			r.askedAt[what] = at
			if at.set == len(r.asked) {
				r.asked = append(r.asked, make(map[*parser.Schema]askedSet))
			}
		}
		found.asks[at.set] |= at.bit
	}
	seen := make(map[*parser.Schema]bool)
	for todo := []*parser.Schema{target}; len(todo) > 0; {
		part := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if part == nil || seen[part] {
			continue
		}
		seen[part] = true
		if part.Ref != "" {
			if named, _ := r.schemaAt(part.Ref); named != nil {
				found.groups = append(found.groups, []*parser.Schema{named})
			}
			continue
		}
		for _, keyword := range repeatable {
			// A nullable part accepts a null that the type beside the $ref refuses.
			if keyword.keyword == "type" && (part.Nullable || schemautil.HasNullableExtension(part)) {
				continue
			}
			if value := keyword.value(part); value != nil {
				if spelled, ok := equalutil.AppendJSONKey(nil, value); ok {
					note(asked{keyword.keyword, string(spelled)})
				}
			}
		}
		for _, name := range part.Required {
			note(asked{"required", name})
		}
		todo = append(todo, part.AllOf...)
		if r.schemaPrefix == pathutil.RefPrefixDefinitions {
			continue // OAS 2.0 has neither anyOf nor oneOf
		}
		for _, entries := range [...][]*parser.Schema{part.AnyOf, part.OneOf} {
			if len(entries) > 0 && !slices.Contains(entries, nil) {
				found.groups = append(found.groups, entries)
			}
		}
	}
	return found
}

// unsentRequired returns what a readOnly property takes out of effect for what is sent.
// That is nothing where the version has no such rule.
func (r *refDoc) unsentRequired() *unsentEntries {
	if r.unsent == nil {
		r.unsent = &unsentEntries{what: saysReadOnly}
		if r.readOnlyUnsent {
			r.unsent.readNames(r)
		}
	}
	return r.unsent
}

// unreceivedRequired returns what a writeOnly property takes out of effect for what is
// received, which it does at every version.
func (r *refDoc) unreceivedRequired() *unsentEntries {
	if r.unreceived == nil {
		r.unreceived = &unsentEntries{what: saysWriteOnly}
		r.unreceived.readNames(r)
	}
	return r.unreceived
}

// readNames finds the names of the properties that may be readOnly, or writeOnly.
func (u *unsentEntries) readNames(doc *refDoc) {
	if doc.everything == nil {
		doc.everything = walkEverything(doc)
	}
	u.uses, u.names = doc.everything, make(map[string]bool)
	seen := make(map[*parser.Schema]bool)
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
		u.unfollowed = u.unfollowed || doc.besideSchemaRef && schema.DynamicRef != ""
		for name, property := range schema.Properties {
			if !u.names[name] && doc.annotated(property, u.what) != no {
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
	w := &appliedWalk{doc: uses.doc, maxPairs: maxPairs, direct: directExtensions(uses.beside.heldBy), extensions: make(map[string][]string),
		seen: make(map[appliedPair]bool), found: make(map[requiredEntry]unsentness), defined: make(map[requiredName]bool), beside: make(map[*parser.Schema]bool)}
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
	w.seen, w.pending = nil, nil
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

// directExtensions returns, for each component, those an instance of it can be one of by
// a discriminator, given the components that hold each.
func directExtensions(heldBy map[componentKey]map[string]bool) map[string][]string {
	direct := make(map[string][]string)
	for extension, bases := range heldBy {
		if extension.kind != schemaComponent {
			continue
		}
		for base := range bases {
			direct[base] = append(direct[base], extension.name)
		}
	}
	return direct
}

// extensionsOf returns the components an instance of the named one can be one of by a
// discriminator, through any number of steps. They are found for a component that is
// asked about: those of every component in a chain of subtypes are as many as the pairs
// of its components.
func (w *appliedWalk) extensionsOf(name string) []string {
	extensions, read := w.extensions[name]
	if !read {
		found := map[string]bool{name: true}
		for todo := []string{name}; len(todo) > 0; {
			next := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			for _, extension := range w.direct[next] {
				if !found[extension] {
					found[extension] = true
					todo = append(todo, extension)
				}
			}
		}
		delete(found, name)
		extensions = maputil.SortedKeys(found)
		w.extensions[name] = extensions
	}
	return extensions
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
// once, so a recursive schema ends, and neither which pairs are found nor how many
// depends on the order they are read in.
type appliedWalk struct {
	doc *refDoc
	// direct holds what [directExtensions] found, and extensions what
	// [appliedWalk.extensionsOf] was asked for.
	direct, extensions map[string][]string
	maxPairs           int
	seen               map[appliedPair]bool
	pending            []appliedPair

	found map[requiredEntry]unsentness
	// defined holds the required entries whose property another schema defines, in a document
	// where a readOnly takes them out of effect.
	defined map[requiredName]bool
	// beside holds the schemas applied together with a reference that is not followed,
	// which may say of any property that it is readOnly or writeOnly.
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
		others := 0 // how many parts stand before the first with the same alternative
		for i, part := range parts {
			if w.stopped {
				return
			}
			w.itself(part.applied)
			w.add(appliedPair{a, part.applied, true})
			if part.alternative == 0 || part.alternative != parts[others].alternative {
				others = i
			}
			for _, other := range parts[:others] {
				w.together(other.applied, part.applied)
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
	if pair.inside {
		for _, part := range parts {
			w.add(appliedPair{a, part.applied, true})
		}
		return
	}
	for _, part := range parts {
		w.together(a, part.applied)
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
// itself, says is readOnly or writeOnly. A property written beside a $ref says nothing in
// OAS 2.0 and 3.0. An entry written there can repeat one that holds.
func (w *appliedWalk) says(schema, other *parser.Schema) {
	if w.doc.onlyRef(other) || len(other.Properties) == 0 {
		return
	}
	for _, name := range schema.Required {
		property := other.Properties[name]
		if property == nil {
			continue
		}
		if schema != other && w.doc.readOnlyUnsent {
			w.defined[requiredName{schema, name}] = true
		}
		for what := range annotations {
			if says := w.doc.annotated(property, what).unsentness(); says != isSent {
				entry := requiredEntry{schema, name, what}
				w.found[entry] = max(w.found[entry], says)
			}
		}
	}
}

// onlyRef reports whether a schema is a $ref beside which every keyword is ignored.
func (r *refDoc) onlyRef(schema *parser.Schema) bool { return schema.Ref != "" && !r.besideSchemaRef }

// appliedPart is a schema another one applies to the same value. Those with the same
// alternative, other than 0, are entries of one anyOf or oneOf, and stand together.
type appliedPart struct {
	applied
	alternative int
}

// parts returns the schemas a schema applies to the same value, and false where it has a
// reference that is not followed. Keywords beside a $ref are ignored in OAS 2.0 and 3.0.
func (w *appliedWalk) parts(a applied) (parts []appliedPart, followed bool) {
	const allOf, anyOf, oneOf, named = 0, 1, 2, 3
	followed = !w.doc.besideSchemaRef || a.schema.DynamicRef == ""
	if ref := a.schema.Ref; ref != "" {
		target, ok := w.doc.schemaAt(ref)
		followed = followed && ok
		parts = append(parts, appliedPart{applied{target, a.instance}, named})
		if name, _, isComponent := pathutil.LookupComponent(w.doc.schemas, ref, w.doc.schemaPrefix); isComponent && a.instance {
			for _, extension := range w.extensionsOf(name) {
				parts = append(parts, appliedPart{applied{w.doc.schemas[extension], false}, named})
			}
		}
	}
	if !w.doc.onlyRef(a.schema) {
		for _, entry := range a.schema.AllOf {
			parts = append(parts, appliedPart{applied{entry, a.instance}, allOf})
		}
		for _, entry := range a.schema.AnyOf {
			parts = append(parts, appliedPart{applied{entry, true}, anyOf})
		}
		for _, entry := range a.schema.OneOf {
			parts = append(parts, appliedPart{applied{entry, true}, oneOf})
		}
		for _, entry := range conditional(a.schema) {
			parts = append(parts, appliedPart{applied{entry, true}, allOf})
		}
		for _, entry := range a.schema.DependentSchemas {
			parts = append(parts, appliedPart{applied{entry, true}, allOf})
		}
	}
	return slices.DeleteFunc(parts, func(part appliedPart) bool { return part.schema == nil }), followed
}

// values adds what two schemas applied to one value ask of the same property or element
// of it.
func (w *appliedWalk) values(a, b *parser.Schema) {
	if w.doc.onlyRef(a) || w.doc.onlyRef(b) {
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

func tuplePositions(schema *parser.Schema) int { return max(tupleLengths(schema)) }

// elementAt returns the schema for the element at a position, or nil.
func elementAt(schema *parser.Schema, position int) *parser.Schema {
	if position < len(schema.PrefixItems) {
		return schema.PrefixItems[position]
	}
	if tuple, isTuple := schemautil.SchemaTuple(schema.Items); isTuple && position < len(tuple) {
		return tuple[position]
	}
	rest, _ := ownRest(schema, items).(*parser.Schema)
	return rest
}

// diffReadOnlyByVersionUnified reports a property that both documents call readOnly, and
// that a request could hold before and should not now, because the version is lowered. That
// is what adding the keyword within one version does, so it is graded alike. A readOnly that
// applies in one document alone is reported where it is written. holder is the schema of the
// target that defines the property.
func (d *Differ) diffReadOnlyByVersionUnified(name string, source, target, holder *parser.Schema, path string, result *DiffResult) {
	if d.Mode != ModeBreaking || d.sourceRefs.readOnlyUnsent || !d.targetRefs.readOnlyUnsent || d.direction()&readOnlyBreaks == 0 {
		return
	}
	message := d.unsentByVersion(source, target, holder)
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
	switch is := d.targetRefs.saysOfProperty(target, saysReadOnly); {
	case is != isSent:
		if d.sourceRefs.annotated(source, saysReadOnly) == no {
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

// diffValueSchemaUnified compares the schemas of a whole body, parameter or header. They
// stand outside properties, so raising the version can make the value readOnly.
func (d *Differ) diffValueSchemaUnified(source, target *parser.Schema, path string, result *DiffResult) {
	d.diffReadOnlyRuleByVersionUnified(source, target, path, result)
	d.diffSchemaUnified(source, target, path, result)
}

// diffReadOnlyRuleByVersionUnified reports a schema outside properties, for a whole value
// or for properties or elements that no name is given for, which both documents call
// readOnly, where the version is raised to OAS 3.1 or later. The keyword starts to apply
// there (see [Differ.readOnlyRuleGrade]), so a request that held such a value can be
// refused for it.
func (d *Differ) diffReadOnlyRuleByVersionUnified(source, target *parser.Schema, path string, result *DiffResult) {
	if d.Mode != ModeBreaking || !d.sourceRefs.readOnlyUnsent || d.targetRefs.readOnlyUnsent || d.targetRefs.annotated(target, saysReadOnly) != yes ||
		d.sourceRefs.annotated(source, saysReadOnly) != yes || d.direction()&readOnlyBreaks == 0 {
		return
	}
	severity := SeverityError
	if d.at.ignored {
		severity = SeverityInfo
	}
	d.addChange(result, path, ChangeTypeModified, CategorySchema, severity, source, target,
		"a value here may be refused in a request now: from OAS 3.1 readOnly applies outside properties too")
}

// readOnlyRuleGrade grades a schema of the target for properties or elements that no name
// is given for, where the source let one stand. From OAS 3.1 a request can be refused for
// what such a schema calls readOnly, unless the source called it that already. OAS 2.0 and
// 3.0 give readOnly a meaning in properties alone.
func (d *Differ) readOnlyRuleGrade(severity Severity, source, target any) Severity {
	schema, isSchema := target.(*parser.Schema)
	if !isSchema || d.targetRefs.readOnlyUnsent || accepted(source) == acceptedNone || d.gradeWhere(readOnlyBreaks) != SeverityError {
		return severity
	}
	if d.targetRefs.annotated(schema, saysReadOnly) != yes || d.ruleReadOnly(source) {
		return severity
	}
	return SeverityError
}

// ruleReadOnly reports whether a schema of the source for properties or elements that no
// name is given for calls them readOnly, so that a server could refuse one in a request
// before the target says it by another keyword. That holds from OAS 3.1, and only where the
// target goes by the same rule.
func (d *Differ) ruleReadOnly(rule any) bool {
	schema, isSchema := rule.(*parser.Schema)
	return isSchema && !d.sourceRefs.readOnlyUnsent && !d.targetRefs.readOnlyUnsent && d.sourceRefs.annotated(schema, saysReadOnly) == yes
}

// readOnlyArrives returns the ways in which a client can be refused a value that a rule of
// the target for properties or elements that no name is given for governs from now on, because
// the rule calls it readOnly and what the source asked of it did not.
func (d *Differ) readOnlyArrives(source, rule any) direction {
	schema, isSchema := rule.(*parser.Schema)
	if !isSchema || d.Mode != ModeBreaking || d.targetRefs.readOnlyUnsent || d.targetRefs.annotated(schema, saysReadOnly) != yes || d.ruleReadOnly(source) {
		return 0
	}
	return d.direction() & sent
}

// leftoverReadOnly is [Differ.ruleReadOnly] for what the source asks of leftovers. mayName
// is as in [Differ.takesLeftover].
func (d *Differ) leftoverReadOnly(rest leftover, mayName func(schema *parser.Schema, evaluates bool) bool) bool {
	return d.ruleReadOnly(rest.rule) && d.ruleApplies(rest, inSource, mayName)
}

// ruleReplaced returns what an unevaluated keyword of the source asks of all that a schema
// there starts to govern by a keyword of its own, or nil. Neither applies to what that
// schema names itself.
func (d *Differ) ruleReplaced(kind leftoverKind, schema *parser.Schema) any {
	rest := d.leftover(inSource, kind, schema)
	if !d.ruleApplies(rest, inSource, func(other *parser.Schema, evaluates bool) bool {
		return (other != schema || other.Contains != nil) && mayNameAny(kind)(other, evaluates)
	}) {
		return nil
	}
	return rest.rule
}

// undefinedReadOnly is [Differ.leftoverReadOnly] for a property that a schema of the source
// at d.at does not define: each entry of patternProperties that matches its name applies,
// and what governs leftovers does where none may match.
func (d *Differ) undefinedReadOnly(schema *parser.Schema, name string) bool {
	matched := false
	for pattern, rule := range schema.PatternProperties {
		matches, known := plainPatternMatches(pattern, name)
		if matches && d.ruleReadOnly(rule) {
			return true
		}
		matched = matched || matches || !known
	}
	return !matched && d.leftoverReadOnly(d.leftover(inSource, properties, schema), func(other *parser.Schema, evaluates bool) bool {
		return mayNameProperty(other, name, evaluates)
	})
}

// patternReadOnly is [Differ.leftoverReadOnly] for the properties whose names match a
// pattern that a schema of the source at d.at does not hold: those left over, and those it
// may name.
func (d *Differ) patternReadOnly(schema *parser.Schema, pattern string) bool {
	if !d.leftoverReadOnly(d.leftover(inSource, properties, schema), mayNameAny(properties)) {
		return false
	}
	for name, property := range schema.Properties {
		if matches, known := plainPatternMatches(pattern, name); (matches || !known) && d.sourceRefs.annotated(property, saysReadOnly) != yes {
			return false
		}
	}
	for _, rule := range schema.PatternProperties {
		if d.sourceRefs.annotated(rule, saysReadOnly) != yes {
			return false
		}
	}
	return true
}
