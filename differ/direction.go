package differ

import (
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// A schema change breaks a client in one of two ways, depending on which way the
// values travel. Where the client sends them, a change breaks it by refusing a
// value it was free to send (the schema narrowed). Where the client receives
// them, a change breaks it by letting through a value it was told it would never
// get (the schema widened).
//
// "Client" is whoever uses the API the document describes. It sends parameters
// and request bodies and receives responses with their headers. In a callback or
// a webhook the API makes the request, so all of that is the other way round.

// direction is a set of the ways values travel. A schema under an odd number of
// `not` accepts what its parent refuses, so what narrows it widens the parent,
// and its values are kept apart.
//
// Beside the ways its values travel, a component is used in the ways in which an
// unevaluatedProperties or unevaluatedItems around it governs what it leaves over:
// see [direction.closed]. It also holds, for each kind of leftover, whether a schema
// applied to the same value as a use of the component writes a keyword for it: see
// [leftoverKind.stated].
type direction uint16

const (
	sent direction = 1 << iota
	received
	sentNegated
	receivedNegated

	// eitherWay is the direction of what is used both ways, or by nothing the
	// document says. It gives every change the stricter of the two grades.
	eitherWay = sent | received

	everyWay = eitherWay | sentNegated | receivedNegated

	// readOnlyBreaks and writeOnlyBreaks are the ways in which readOnly, or writeOnly,
	// coming or going can break a client. See [Differ.readOnlyGrade].
	readOnlyBreaks, writeOnlyBreaks = sent | sentNegated, received | receivedNegated

	// upright is every direction outside a `not`, for the values and for each
	// kind of leftover.
	upright = eitherWay * (1 | 1<<4 | 1<<8)
)

// leftoverKind is what a schema can leave to an unevaluated keyword around it.
type leftoverKind uint8

const (
	properties leftoverKind = iota
	items
	leftoverKinds
)

func (k leftoverKind) shift() int { return 4 * (int(k) + 1) }

// stated returns the mark that a schema applied to the same value writes a keyword
// for leftovers of this kind: additionalProperties or unevaluatedProperties, items
// or additionalItems or unevaluatedItems, whatever it holds.
func (k leftoverKind) stated() direction { return 1 << (12 + k) }

// maybeStated returns the mark that such a schema may write one: it holds a
// reference that is not followed.
func (k leftoverKind) maybeStated() direction { return 1 << (14 + k) }

// maybeStatedMarks is the mark of every kind.
const maybeStatedMarks = direction(1<<14 | 1<<15)

// said returns the ways the values travel with the marks of both sorts, for each
// kind: what a place tells the schemas a discriminator there can name. An unevaluated
// keyword around the place does not see what such a schema names.
func (x direction) said() direction { return x & (everyWay | 0xF<<12) }

// values returns the ways the values travel.
func (x direction) values() direction { return x & everyWay }

// closed returns the ways in which an unevaluated keyword further out refuses
// some of what the schemas here leave over.
func (x direction) closed(kind leftoverKind) direction { return x >> kind.shift() & everyWay }

// inPlace returns the direction of what a schema used in x applies to the same
// value: the entries of its allOf, and the like.
func (x direction) inPlace(schema *parser.Schema) direction {
	for kind := range leftoverKinds {
		settled, refuses := settlesLeftover(schema, kind)
		if settled {
			x &^= everyWay << kind.shift()
		}
		x |= x.values() & refuses << kind.shift()
	}
	return x
}

// settlesLeftover reports whether a schema says itself what becomes of the
// properties or elements the schemas it applies in place leave over, so that no
// keyword further out does, and the ways in which its unevaluated keyword can have some
// refused: every way, or only where they are sent for one that accepts anything and calls it
// readOnly. additionalProperties, or items, leaves none over.
func settlesLeftover(schema *parser.Schema, kind leftoverKind) (settled bool, refuses direction) {
	if ownRest(schema, kind) != nil {
		return true, 0
	}
	rule := unevaluated(schema, kind)
	if accepted(rule) != acceptedAll {
		return true, everyWay
	}
	if says, isSchema := rule.(*parser.Schema); isSchema && says != nil && says.ReadOnly {
		return true, sent
	}
	return rule != nil, 0
}

func unevaluated(schema *parser.Schema, kind leftoverKind) any {
	if kind == items {
		return schema.UnevaluatedItems
	}
	return schema.UnevaluatedProperties
}

// reversed returns the direction of the answer to what travels in x. Only an
// operation has an answer, and none stands under a `not`.
func (x direction) reversed() direction { return x&sent<<1 | x&received>>1 }

// negated returns the direction of x under a `not`.
func (x direction) negated() direction {
	return x&upright<<2 | x>>2&upright
}

// breaks reports whether a change of the given effect breaks a client here.
func (x direction) breaks(e effect) bool {
	return e&narrowed != 0 && x&(sent|receivedNegated) != 0 ||
		e&widened != 0 && x&(received|sentNegated) != 0
}

// effect is what a change does to the values a schema accepts. The zero value is
// neither, and a change that refuses some values and admits others is both.
type effect uint8

const (
	narrowed effect = 1 << iota
	widened

	// unknown is the effect of a change that is not worked out: it may be either.
	unknown = narrowed | widened
)

// opposite returns the effect of undoing a change.
func (e effect) opposite() effect { return e&narrowed<<1 | e&widened>>1 }

// componentKind names a map of reusable definitions.
type componentKind uint8

const (
	noComponent componentKind = iota
	schemaComponent
	parameterComponent
	requestBodyComponent
	responseComponent
	headerComponent
	pathItemComponent
	mediaTypeComponent
	linkComponent
	callbackComponent
	// namedSchemas stands for every component schema holding an $id or an anchor.
	// A reference that names no component may lead to any of them.
	namedSchemas
	// insideSchema stands for the schemas inside a component schema, any of which a
	// reference may lead to. Its uses are those of such a schema by itself.
	insideSchema
)

// componentKey names one reusable definition.
type componentKey struct {
	kind componentKind
	name string
}

// unused is the direction of a component no operation reaches. A parameter, a
// request body, a response and a path item are taken to be used as one outside a
// callback or webhook would be. The others can be used either way.
func (k componentKind) unused() direction {
	switch k {
	case parameterComponent, requestBodyComponent, pathItemComponent:
		return sent
	case responseComponent:
		return received
	}
	return eitherWay
}

// position is where the comparison stands, as far as a direction depends on it.
// Working out how a component is used takes a walk of both documents, so a
// position inside one says what to ask and [Differ.direction] asks it. The zero
// value is a place nothing is known about.
type position struct {
	// component is the definition the position is in, or else fixed is the
	// direction of the place in the document.
	component componentKey
	fixed     direction
	// rooted says that the value compared is the one the component schema applies
	// to, and not one inside it, so that each use of the component applies to it.
	rooted bool

	// The steps taken from there, which apply in this order.
	reversed bool
	hidden   direction // the ways a readOnly or writeOnly property is not used
	negated  bool
	underNot bool // where any `not` was passed, an even number of them too
	mixed    bool // where the effect of a change can be either, as under `if`
	// ignored says that the place is in a header OAS 3 says is ignored, so that no
	// change there breaks a client.
	ignored bool

	scopes [documents][leftoverKinds]scope
	// whole is the outermost schema of each document that applies to the value the
	// comparison stands at: the one entered first, with nothing in place around it.
	whole [documents]*parser.Schema
}

// side tells the two documents apart.
type side uint8

const (
	inSource side = iota
	inTarget
	documents
)

func (s side) other() side { return inTarget - s }

// scope says what governs the properties or the elements that no schema applied
// to a value names.
type scope struct {
	kind scopeKind
	// by is the schema whose unevaluated keyword does, where that is known, and refuses
	// the ways in which that can have something refused (see [settlesLeftover]).
	by      *parser.Schema
	refuses direction
}

type scopeKind uint8

const (
	// fromComponent is the root of a component: whatever stands around its uses.
	fromComponent scopeKind = iota
	// ownScope is that of a value of its own, such as a property's. Only a
	// reference to that very place puts anything around it.
	ownScope
	openScope
	closedScope
)

var ownPlace = [documents][leftoverKinds]scope{{{kind: ownScope}, {kind: ownScope}}, {{kind: ownScope}, {kind: ownScope}}}

// within enters a schema of one document.
func (p *position) within(schema *parser.Schema, s side) {
	if p.whole[s] == nil {
		p.whole[s] = schema
	}
	for kind := range leftoverKinds {
		settled, refuses := settlesLeftover(schema, kind)
		switch {
		case refuses != 0:
			p.scopes[s][kind] = scope{closedScope, schema, refuses}
		case settled:
			p.scopes[s][kind] = scope{kind: openScope}
		}
	}
}

// reverse returns the position of the answer to what is at p.
func (p position) reverse() position {
	p.reversed = !p.reversed
	return p
}

// direction returns the direction of the values at d.at.
func (d *Differ) direction() direction {
	x := d.at.fixed
	if d.at.component.kind != noComponent {
		x = d.componentDirection()
		if x == 0 {
			// Another such component can use this one under a `not`.
			uses := d.documentUses()
			x = d.at.component.kind.unused() | (uses[inSource].idle[d.at.component] | uses[inTarget].idle[d.at.component]).values()
		}
	}
	if x == 0 {
		x = eitherWay
	}
	return d.at.steps(x) | d.at.referred((d.referredWays(inSource) | d.referredWays(inTarget)).values())
}

// referredWays returns the ways one document uses a place that may be the one d.at
// is in, by a reference that leads there and not to the component around it.
func (d *Differ) referredWays(s side) direction {
	uses := &d.documentUses()[s]
	inside := componentKey{insideSchema, d.at.component.name}
	switch {
	case d.at.component.kind != schemaComponent:
		return uses.anywhere
	case d.componentDirection() == 0:
		return uses.anywhere | uses.idle[inside]
	}
	return uses.anywhere | uses.reached[inside]
}

func (d *Differ) documentUses() *[documents]documentUses {
	if d.uses == nil {
		d.uses = &[documents]documentUses{usesOf(&d.sourceRefs), usesOf(&d.targetRefs)}
	}
	return d.uses
}

// componentDirection returns the ways the operations of either document use the
// component d.at is in.
func (d *Differ) componentDirection() direction {
	uses := d.documentUses()
	return (uses[inSource].reached[d.at.component] | uses[inTarget].reached[d.at.component]).values()
}

// closedWays returns the ways in which a keyword of one document that is known
// only to refuse something governs the leftovers at d.at.
func (d *Differ) closedWays(s side, kind leftoverKind) direction {
	at := d.at.scopes[s][kind].kind
	switch {
	case d.Mode != ModeBreaking || at == openScope:
		return 0
	case at == closedScope:
		return d.direction() & d.at.scopes[s][kind].refuses
	}
	uses := &d.documentUses()[s]
	var x direction
	if at == fromComponent {
		if d.componentDirection() != 0 {
			x = uses.reached[d.at.component]
		} else {
			x = uses.idle[d.at.component]
		}
	}
	return d.at.steps(x.closed(kind)) | d.at.referred(d.referredWays(s).closed(kind))
}

// stated reports whether one document writes a keyword for the leftovers at d.at in
// a schema applied to the same value: the one there, one around or beside it, or one
// around or beside a use of the component it is in.
func (d *Differ) stated(s side, kind leftoverKind) bool {
	if d.Mode != ModeBreaking {
		return false
	}
	marks := kind.stated() | kind.maybeStated()
	if d.refsOf(s).leftoverMarks(d.at.whole[s])&marks != 0 {
		return true
	}
	uses := &d.documentUses()[s]
	x := d.referredWays(s)
	if d.at.scopes[s][kind].kind == fromComponent {
		if d.componentDirection() != 0 {
			x |= uses.reached[d.at.component]
		} else {
			x |= uses.idle[d.at.component]
		}
	}
	return x&marks != 0
}

// leftoverMarks returns, for each kind of leftover, the mark that a schema or one it
// applies to the same value writes a keyword for it ([leftoverKind.stated]), and
// the mark that one may where a reference among them cannot be followed.
func (r *refDoc) leftoverMarks(schema *parser.Schema) direction {
	switch {
	case schema == nil:
		return 0
	case !appliesOthers(schema):
		return ownLeftoverMarks(schema)
	}
	if r.marks == nil {
		r.marks = make(map[*parser.Schema]direction)
	}
	return gather(r.marks, schema, func(schema *parser.Schema, lead func(*parser.Schema)) direction {
		marks := ownLeftoverMarks(schema)
		if schema.DynamicRef != "" {
			marks |= maybeStatedMarks
		}
		if schema.Ref != "" {
			target, ok := r.schemaAt(schema.Ref)
			if !ok {
				marks |= maybeStatedMarks
			}
			lead(target)
		}
		eachSubschema(schema, func(child *parser.Schema, under keyword) {
			switch under {
			case inAllOf, inAlternative, inOneOf, inIf:
				lead(child)
			}
		})
		return marks
	})
}

// ownLeftoverMarks returns the marks for the keywords of one schema.
func ownLeftoverMarks(schema *parser.Schema) direction {
	var marks direction
	for kind := range leftoverKinds {
		if ownRest(schema, kind) != nil || unevaluated(schema, kind) != nil {
			marks |= kind.stated()
		}
	}
	return marks
}

// appliesOthers reports whether a schema holds a keyword that applies another
// schema to the same value.
func appliesOthers(schema *parser.Schema) bool {
	return schema.Ref != "" || schema.DynamicRef != "" || schema.If != nil || schema.Then != nil || schema.Else != nil ||
		len(schema.AllOf)+len(schema.AnyOf)+len(schema.OneOf)+len(schema.DependentSchemas)+len(schema.Defs) > 0
}

// steps applies to x the steps taken from the start of p.
func (at position) steps(x direction) direction {
	if at.reversed {
		x = x.reversed()
	}
	return at.turned(x &^ at.hidden)
}

// turned applies the steps that say what a change does to the whole.
func (at position) turned(x direction) direction {
	if at.negated {
		x = x.negated()
	}
	if at.mixed {
		x |= x.negated()
	}
	return x
}

// turnedWays returns the ways the values at d.at travel in which accepting less there
// makes the whole schema accept more: under a `not`, and where either can happen,
// as under an `if`, in a oneOf entry that may share a value with another, or in a
// contains that maxContains counts. These can stand around d.at or around a use of the
// component it is in.
func (d *Differ) turnedWays() direction {
	if d.Mode != ModeBreaking {
		return 0
	}
	return d.direction() & (sentNegated | receivedNegated)
}

// referred returns the direction here of the values that travel in x where a
// reference leads to this very place or to one around it. Which of the `not`s
// passed stand inside that place is not known.
func (at position) referred(x direction) direction {
	if at.underNot || at.mixed {
		x |= x.negated()
	}
	return x
}

// grade returns the severity of a change with the given effect where the
// comparison stands: breaking if it breaks a client there, and harmless if not.
func (d *Differ) grade(e effect, breaking, harmless Severity) Severity {
	if e == 0 || d.Mode != ModeBreaking || d.at.ignored || !d.direction().breaks(e) {
		return harmless
	}
	return breaking
}

// gradeWhere returns the severity of a change that breaks a client wherever the
// values travel in one of the given ways.
func (d *Differ) gradeWhere(breaking direction) Severity {
	if d.Mode == ModeBreaking && !d.at.ignored && d.direction()&breaking != 0 {
		return SeverityError
	}
	return SeverityWarning
}

// impact is the effect of a change, and what more it does in the ways an
// unevaluated keyword that is not at hand governs what is left over.
type impact struct {
	effect   effect
	closed   direction
	inClosed effect
}

// opposite returns the impact of undoing a change.
func (i impact) opposite() impact {
	return impact{effect: i.effect.opposite(), closed: i.closed, inClosed: i.inClosed.opposite()}
}

// with returns the impact of two changes to what the same leftovers are asked.
func (i impact) with(other impact) impact {
	return impact{effect: i.effect | other.effect, closed: i.closed | other.closed, inClosed: i.inClosed | other.inClosed}
}

// gradeImpact is [Differ.grade] for an impact.
func (d *Differ) gradeImpact(change impact, harmless Severity) Severity {
	if !d.at.ignored && change.closed.breaks(change.inClosed) {
		return SeverityError
	}
	return d.grade(change.effect, SeverityError, harmless)
}

// graver returns the more severe of two severities.
func graver(a, b Severity) Severity {
	if severityRank(a) >= severityRank(b) {
		return a
	}
	return b
}

// useWalk works out which ways a document uses each of its components. It starts
// from the operations and goes on through each reference, taking up a component
// again only for a direction it was not yet reached in, so the cost is that of
// reading the document a few times at most, however its components refer to each
// other. Directions are only ever added, so the order of the walk does not show.
type useWalk struct {
	doc  *refDoc
	uses map[componentKey]direction
	// anywhere holds the directions of the references that are not followed: to a
	// place that is not a component, or to another document, which can refer back to
	// any place of this one. It holds for every place.
	anywhere direction
	// schemaNames holds each $id written inside a component schema, and each anchor
	// after a "#".
	schemaNames map[string]bool
	// shared holds the oneOf entries that may accept a value another entry does,
	// for each schema with a oneOf.
	shared map[*parser.Schema]map[*parser.Schema]bool
	// pending holds the directions a component was newly reached in.
	pending []componentUse
	// seen and read hold the directions each path item, encoding and schema was read
	// in, by its address. A document built in Go can hold a cycle.
	seen map[any]direction
	read map[schemaRead]direction
	// instances holds the directions a component schema's discriminator was
	// followed in, and extensions the components whose allOf names each one.
	// inherits holds the components that extend one with a discriminator.
	instances  map[string]direction
	extensions map[string][]string
	inherits   map[string]bool
	// additions holds what [useWalk.addsProperty] worked out for each component schema,
	// and definers what [useWalk.definersOf] found.
	additions map[*parser.Schema]addition
	definers  map[string][]string
	// whole is the outermost schema applied to the value being read, and beside
	// holds what was found applied to one value with each component schema.
	whole  *parser.Schema
	beside besideUses
	// outermost collects, where it is not nil, the schemas that stand in no other, and
	// whether a value there is an instance of the schema (see [useWalk.schema]).
	outermost map[*parser.Schema]bool
}

// besideUses holds, for a document, which schemas apply to the same value as each of
// its component schemas, so that what they say of a property can be read where the
// component is compared.
type besideUses struct {
	// places holds, for a component schema or for the schemas inside one, the uses
	// found: the outermost schema applied to a value that the component, or a place
	// inside it, is applied to as well.
	places map[componentKey]map[place]bool
	// heldBy holds, for a schema, the components whose values can be one of it by a
	// discriminator: where one of those is used as an instance, this one may be.
	heldBy map[componentKey]map[string]bool
	// loose holds the outermost schemas that apply a reference which is not followed,
	// and so may lead to any schema.
	loose map[*parser.Schema]bool
	// read holds what was collected for the uses of a component the comparison
	// asked about.
	read map[usesRead]*usesSchemas
}

// usesRead names one reading of the uses of a component schema: of the places
// inside it alone or of the component as well, and with or without the component's
// own schemas.
type usesRead struct {
	component  string
	rooted     bool
	withoutOwn bool
}

// usesSchemas holds the schemas applied with the uses of a component. any is set
// where one of them has a reference that cannot be followed, which may say anything.
// named and anyName index them for [usesSchemas.naming], once one is asked for.
type usesSchemas struct {
	schemas []*parser.Schema
	any     bool
	named   map[string][]*parser.Schema
	anyName []*parser.Schema
}

// place is one use of a component schema: whole is the outermost schema applied to
// the value, and instance says that the value is an instance of the component there
// (see [useWalk.schema]).
type place struct {
	whole    *parser.Schema
	instance bool
}

// placed records a use of a component schema, or of a place inside one, by the
// schema being read.
func (w *useWalk) placed(key componentKey, instance bool) {
	if w.whole == nil {
		return
	}
	if w.beside.places == nil {
		w.beside.places = make(map[componentKey]map[place]bool)
	}
	if w.beside.places[key] == nil {
		w.beside.places[key] = make(map[place]bool)
	}
	w.beside.places[key][place{w.whole, instance}] = true
}

// holds records that a value of the named component can be one of the schema at key.
func (w *useWalk) holds(name string, key componentKey) {
	if w.beside.heldBy == nil {
		w.beside.heldBy = make(map[componentKey]map[string]bool)
	}
	if w.beside.heldBy[key] == nil {
		w.beside.heldBy[key] = make(map[string]bool)
	}
	w.beside.heldBy[key][name] = true
}

// add takes over what another walk of the same document found.
func (b *besideUses) add(other besideUses) {
	for key, places := range other.places {
		if b.places == nil {
			b.places = make(map[componentKey]map[place]bool)
		}
		if b.places[key] == nil {
			b.places[key] = places
			continue
		}
		maps.Copy(b.places[key], places)
	}
	for key, names := range other.heldBy {
		if b.heldBy == nil {
			b.heldBy = make(map[componentKey]map[string]bool)
		}
		if b.heldBy[key] == nil {
			b.heldBy[key] = names
			continue
		}
		maps.Copy(b.heldBy[key], names)
	}
	if b.loose == nil {
		b.loose = other.loose
		return
	}
	maps.Copy(b.loose, other.loose)
}

// schemaRead is one of the two ways [useWalk.schema] reads a schema.
type schemaRead struct {
	schema   *parser.Schema
	instance bool
}

type componentUse struct {
	key componentKey
	in  direction
}

// documentUses holds the ways a document uses its components: those its
// operations reach, and for the schemas none of them does the ways other such
// schemas use them. anywhere is that of [useWalk].
type documentUses struct {
	reached, idle map[componentKey]direction
	anywhere      direction
	beside        besideUses
}

func newUseWalk(doc *refDoc) *useWalk {
	return &useWalk{doc: doc, uses: make(map[componentKey]direction), seen: make(map[any]direction), read: make(map[schemaRead]direction),
		instances: make(map[string]direction)}
}

func usesOf(doc *refDoc) documentUses {
	operations := walkOperations(doc)
	uses := documentUses{reached: operations.uses, anywhere: operations.anywhere}
	// A walk of its own, so that what it reaches is not taken for what operations do.
	w := newUseWalk(doc)
	for name := range doc.schemas {
		if key := (componentKey{schemaComponent, name}); uses.reached[key] == 0 {
			w.reach(key, eitherWay)
		}
	}
	w.follow()
	uses.idle = w.uses
	uses.beside = operations.beside
	uses.beside.add(w.beside)
	return uses
}

// walkOperations finds the direction of each component the operations of a document
// reach.
func walkOperations(doc *refDoc) *useWalk {
	w := newUseWalk(doc)
	for _, item := range doc.paths {
		w.pathItem(item, sent)
	}
	for _, item := range doc.webhooks {
		w.pathItem(item, received)
	}
	w.follow()
	return w
}

// follow reads the components reached, and those they lead to.
func (w *useWalk) follow() {
	for len(w.pending) > 0 {
		next := w.pending[len(w.pending)-1]
		w.pending = w.pending[:len(w.pending)-1]
		w.component(next)
	}
}

func (w *useWalk) component(use componentUse) {
	name := use.key.name
	switch use.key.kind {
	case schemaComponent:
		w.schema(w.doc.schemas[name], use.in, false)
	case parameterComponent:
		w.parameter(w.doc.parameters[name], use.in)
	case requestBodyComponent:
		w.requestBody(w.doc.requestBodies[name], use.in)
	case responseComponent:
		w.response(w.doc.responses[name], use.in)
	case headerComponent:
		w.header(w.doc.headers[name], use.in)
	case pathItemComponent:
		w.pathItem(w.doc.pathItems[name], use.in)
	case mediaTypeComponent:
		w.mediaType(w.doc.mediaTypes[name], use.in)
	case callbackComponent:
		w.callback(w.doc.callbacks[name], w.doc.callbackRefs[name], use.in)
	case namedSchemas:
		for name, schema := range w.doc.schemas {
			if holdsSchemaName(schema, make(map[*parser.Schema]bool)) {
				w.instance(name, use.in)
			}
			if holdsSchemaNameInside(schema, make(map[*parser.Schema]bool)) {
				w.reach(componentKey{insideSchema, name}, use.in)
			}
		}
	case insideSchema:
		w.inside(w.doc.schemas[name], use.in, make(map[*parser.Schema]bool))
	}
}

// inside reads each schema written inside another as one used by itself.
func (w *useWalk) inside(schema *parser.Schema, in direction, seen map[*parser.Schema]bool) {
	if schema == nil || seen[schema] {
		return
	}
	seen[schema] = true
	eachSubschema(schema, func(child *parser.Schema, _ keyword) {
		w.schema(child, in, true)
		w.inside(child, in, seen)
	})
}

// reach records that a component is used in the given directions.
func (w *useWalk) reach(key componentKey, in direction) {
	if in &^= w.uses[key]; in != 0 {
		w.uses[key] |= in
		w.pending = append(w.pending, componentUse{key, in})
	}
}

// reachRef records the component a $ref names. A schema has more to follow.
func reachRef[T any](w *useWalk, components map[string]T, ref, prefix string, kind componentKind, in direction) {
	if ref == "" {
		return
	}
	if name, ok := componentNamed(components, ref, prefix); ok {
		w.reach(componentKey{kind, name}, in)
		return
	}
	if in &^= placedDirection(ref); in == 0 {
		return
	}
	if kind == pathItemComponent || kind == callbackComponent {
		in |= in.reversed() // the responses in it
	}
	w.reachPlace(ref, prefix, in)
}

// reachPlace records a use of a place that a reference leads to and that is no
// component of the kind the prefix is for. One that names a component the document
// does not have leads nowhere.
func (w *useWalk) reachPlace(ref, prefix string, in direction) {
	if _, missing := pathutil.CutRefPrefix(ref, prefix); !missing {
		w.anywhere |= in
	}
}

// placedDirection returns the direction a pointer into paths or webhooks leads to,
// which what stands there is graded by. It is 0 for any other reference, and for a
// place inside a schema that can have a direction of its own.
func placedDirection(ref string) direction {
	rest, ok := pathutil.CutRefPrefix(ref, "#/")
	if !ok {
		return 0
	}
	if !strings.Contains(rest, "/") {
		// A pointer can be written with its slashes percent-encoded.
		if decoded, err := url.PathUnescape(rest); err == nil {
			rest = decoded
		}
	}
	tokens := strings.Split(rest, "/")
	in := sent
	switch tokens[0] {
	case "paths":
	case "webhooks":
		in = received
	default:
		return 0
	}
	for i := 2; i < len(tokens); i++ {
		switch tokens[i] {
		case "callbacks":
			in = in.reversed()
			i += 2 // its name and its expression
		case "responses":
			in = in.reversed()
		case "headers", "encoding", "additionalOperations":
			i++ // the name of a header, a property or a method, which the document chooses
		case "schema", "itemSchema":
			if slices.ContainsFunc(tokens[i+1:], func(token string) bool {
				return token == "properties" || token == "not" || token == "if"
			}) {
				return 0
			}
			return in
		}
	}
	return in
}

// reachNamed records a use of a schema by a reference that names no component. It
// may be the name of a schema's own, an anchor or an $id, in any component schema
// that holds one. A name that none has is of some other place.
func (w *useWalk) reachNamed(ref string, in direction) {
	w.reach(componentKey{kind: namedSchemas}, in)
	if !w.namesSchema(ref) {
		w.reachPlace(ref, w.doc.schemaPrefix, in&^placedDirection(ref))
	}
}

func (w *useWalk) namesSchema(ref string) bool {
	if w.schemaNames == nil {
		w.schemaNames = make(map[string]bool)
		seen := make(map[*parser.Schema]bool)
		for _, schema := range w.doc.schemas {
			collectSchemaNames(schema, w.schemaNames, seen)
		}
	}
	name := strings.TrimSuffix(ref, "#")
	return name != "" && w.schemaNames[name]
}

func collectSchemaNames(schema *parser.Schema, names map[string]bool, seen map[*parser.Schema]bool) {
	if schema == nil || seen[schema] {
		return
	}
	seen[schema] = true
	names[schema.ID], names["#"+schema.Anchor], names["#"+schema.DynamicAnchor] = true, true, true
	eachSubschema(schema, func(child *parser.Schema, _ keyword) { collectSchemaNames(child, names, seen) })
}

// componentNamed returns the component a $ref names, or the one holding the place
// it names.
func componentNamed[T any](components map[string]T, ref, prefix string) (string, bool) {
	if name, _, ok := pathutil.LookupComponent(components, ref, prefix); ok {
		return name, true
	}
	rest, ok := pathutil.CutRefPrefix(ref, prefix)
	if !ok {
		return "", false
	}
	token, _, deeper := strings.Cut(rest, "/")
	if !deeper {
		// A pointer can be written with its slashes percent-encoded.
		if decoded, err := url.PathUnescape(rest); err == nil {
			token, _, deeper = strings.Cut(decoded, "/")
		}
	}
	if !deeper {
		return "", false
	}
	name, _, ok := pathutil.LookupComponent(components, prefix+token, prefix)
	return name, ok
}

// pathItem reads a path item whose requests travel in the given directions.
func (w *useWalk) pathItem(item *parser.PathItem, in direction) {
	if item == nil {
		return
	}
	if in &^= w.seen[item]; in == 0 {
		return
	}
	w.seen[item] |= in

	reachRef(w, w.doc.pathItems, item.Ref, pathutil.RefPrefixPathItems, pathItemComponent, in)
	// A parameter that every operation replaces is read too: a reference into the path item
	// may still lead to it, and such a reference records no use of its own.
	for _, param := range item.Parameters {
		w.parameter(param, in)
	}
	for _, op := range operationsOf(item, parser.Unknown) {
		if op == nil {
			continue
		}
		for _, param := range op.Parameters {
			w.parameter(param, in)
		}
		w.requestBody(op.RequestBody, in)
		if op.Responses != nil {
			w.response(op.Responses.Default, in.reversed())
			for _, response := range op.Responses.Codes {
				w.response(response, in.reversed())
			}
		}
		// Whoever answers an operation makes the requests of its callbacks.
		for _, callback := range op.Callbacks {
			w.callback(callback, nil, in.reversed())
		}
		for _, ref := range op.CallbackRefs {
			w.callback(nil, ref, in.reversed())
		}
	}
}

func (w *useWalk) callback(callback *parser.Callback, ref *parser.Reference, in direction) {
	if ref != nil {
		if _, ok := componentNamed(w.doc.callbackRefs, ref.Ref, pathutil.RefPrefixCallbacks); ok {
			reachRef(w, w.doc.callbackRefs, ref.Ref, pathutil.RefPrefixCallbacks, callbackComponent, in)
		} else {
			reachRef(w, w.doc.callbacks, ref.Ref, pathutil.RefPrefixCallbacks, callbackComponent, in)
		}
	}
	if callback != nil {
		for _, item := range *callback {
			w.pathItem(item, in)
		}
	}
}

func (w *useWalk) parameter(param *parser.Parameter, in direction) {
	if param == nil {
		return
	}
	reachRef(w, w.doc.parameters, param.Ref, w.doc.parameterPrefix, parameterComponent, in)
	if param.Ref != "" {
		return // a Reference Object: what stands beside the $ref is ignored
	}
	w.schema(param.Schema, in, true)
	w.content(param.Content, in)
}

func (w *useWalk) requestBody(body *parser.RequestBody, in direction) {
	if body == nil {
		return
	}
	reachRef(w, w.doc.requestBodies, body.Ref, pathutil.RefPrefixRequestBodies, requestBodyComponent, in)
	if body.Ref != "" {
		return // a Reference Object: what stands beside the $ref is ignored
	}
	w.content(body.Content, in)
}

func (w *useWalk) response(response *parser.Response, in direction) {
	if response == nil {
		return
	}
	reachRef(w, w.doc.responses, response.Ref, w.doc.responsePrefix, responseComponent, in)
	if response.Ref != "" {
		return // a Reference Object: what stands beside the $ref is ignored
	}
	for _, header := range response.Headers {
		w.header(header, in)
	}
	w.schema(response.Schema, in, true)
	w.content(response.Content, in)
}

func (w *useWalk) header(header *parser.Header, in direction) {
	if header == nil {
		return
	}
	reachRef(w, w.doc.headers, header.Ref, pathutil.RefPrefixHeaders, headerComponent, in)
	if header.Ref != "" {
		return // a Reference Object: what stands beside the $ref is ignored
	}
	w.schema(header.Schema, in, true)
	w.content(header.Content, in)
}

func (w *useWalk) content(content map[string]*parser.MediaType, in direction) {
	for _, mediaType := range content {
		w.mediaType(mediaType, in)
	}
}

func (w *useWalk) mediaType(mediaType *parser.MediaType, in direction) {
	if mediaType == nil {
		return
	}
	reachRef(w, w.doc.mediaTypes, mediaTypeRef(mediaType), pathutil.RefPrefixMediaTypes, mediaTypeComponent, in)
	w.schema(mediaType.Schema, in, true)
	w.schema(mediaType.ItemSchema, in, true)
	w.encodings(mediaType.Encoding, mediaType.PrefixEncoding, mediaType.ItemEncoding, in)
}

func (w *useWalk) encodings(named map[string]*parser.Encoding, prefix []*parser.Encoding, item *parser.Encoding, in direction) {
	for _, encoding := range named {
		w.encoding(encoding, in)
	}
	for _, encoding := range prefix {
		w.encoding(encoding, in)
	}
	w.encoding(item, in)
}

func (w *useWalk) encoding(encoding *parser.Encoding, in direction) {
	if encoding == nil {
		return
	}
	if in &^= w.seen[encoding]; in == 0 {
		return
	}
	w.seen[encoding] |= in
	for _, header := range encoding.Headers {
		w.header(header, in)
	}
	w.encodings(encoding.Encoding, encoding.PrefixEncoding, encoding.ItemEncoding, in)
}

// schema reads a schema whose values travel in the given directions. instance
// says that a value there is an instance of this schema and not only of a component
// that includes it by allOf, so that its discriminator can name another schema.
// Only a component has a name for a discriminator to give, so an allOf anywhere
// else holds instances of its entries.
func (w *useWalk) schema(schema *parser.Schema, in direction, instance bool) {
	around := w.whole
	if around == nil && schema != nil && w.outermost != nil {
		w.outermost[schema] = w.outermost[schema] || instance
	}
	w.whole = schema
	w.applied(schema, in, instance)
	w.whole = around
}

// applied is [useWalk.schema] for a schema applied to the value w.whole is the
// outermost schema of.
func (w *useWalk) applied(schema *parser.Schema, in direction, instance bool) {
	if schema == nil {
		return
	}
	in = w.stating(schema, in)
	inPlace := in.inPlace(schema)
	for _, ref := range [...]string{schema.Ref, schema.DynamicRef} {
		if ref == "" {
			continue
		}
		if key, ok := w.reachSchema(ref, inPlace, instance); ok {
			w.placed(key, instance)
			continue
		}
		if w.beside.loose == nil {
			w.beside.loose = make(map[*parser.Schema]bool)
		}
		w.beside.loose[w.whole] = true
		// This reference may be the one that made the mark.
		w.reachNamed(ref, inPlace&^maybeStatedMarks)
	}
	if instance && schema.Discriminator != nil {
		w.mapping(schema.Discriminator, in.said(), "")
	}

	read := schemaRead{schema, instance}
	if in &^= w.read[read]; in == 0 {
		return
	}
	w.read[read] |= in
	if w.doc.onlyRef(schema) {
		return // what stands beside the reference is ignored
	}
	inPlace = in.inPlace(schema)
	eachSubschema(schema, func(child *parser.Schema, under keyword) {
		switch under {
		case inProperties:
			w.schema(child, in.values()&^w.doc.unusedWays(child), true)
		case inAllOf:
			w.applied(child, inPlace, instance)
		case inAlternative:
			w.applied(child, inPlace, true)
		case inOneOf:
			// Where two entries match, accepting more refuses more.
			if w.sharesValues(schema)[child] {
				w.applied(child, inPlace|inPlace.negated(), true)
			} else {
				w.applied(child, inPlace, true)
			}
		case inNot:
			w.schema(child, in.values().negated(), true)
		case inIf:
			w.applied(child, inPlace|inPlace.negated(), true)
		case inContains:
			if schema.MaxContains != nil {
				w.schema(child, in.values()|in.values().negated(), true)
			} else {
				w.schema(child, in.values(), true)
			}
		default:
			w.schema(child, in.values(), true)
		}
	})
}

// stating returns in with the marks of the keywords for leftovers that the schema
// or one it applies to the same value writes: see [refDoc.leftoverMarks]. They go on
// to every schema applied there, so a component is told of a keyword beside a use
// of it.
func (w *useWalk) stating(schema *parser.Schema, in direction) direction {
	if in.values() == 0 {
		return in
	}
	return in | w.doc.leftoverMarks(schema)
}

// reachSchema records a use of the component schema a reference names, or of the one
// holding the place it names. It returns the key of what the reference names, a
// component or the schemas inside one, and reports false for a reference to neither.
func (w *useWalk) reachSchema(ref string, in direction, instance bool) (componentKey, bool) {
	name, ok := componentNamed(w.doc.schemas, ref, w.doc.schemaPrefix)
	if !ok {
		return componentKey{}, false
	}
	if instance {
		w.instance(name, in)
	} else {
		w.reach(componentKey{schemaComponent, name}, in)
	}
	if _, _, whole := pathutil.LookupComponent(w.doc.schemas, ref, w.doc.schemaPrefix); !whole {
		w.reach(componentKey{insideSchema, name}, in)
		return componentKey{insideSchema, name}, true
	}
	return componentKey{schemaComponent, name}, true
}

// sharesValues returns the entries of a schema's oneOf that may accept a value
// another entry does.
func (w *useWalk) sharesValues(schema *parser.Schema) map[*parser.Schema]bool {
	shared, ok := w.shared[schema]
	if !ok {
		shared = make(map[*parser.Schema]bool)
		for i, entry := range schema.OneOf {
			if !shared[entry] {
				shared[entry] = w.doc.overlaps(schema.OneOf, i)
			}
		}
		if w.shared == nil {
			w.shared = make(map[*parser.Schema]map[*parser.Schema]bool)
		}
		w.shared[schema] = shared
	}
	return shared
}

// instance records that values of a component schema travel in the given
// directions. Where it has a discriminator, such a value can be one of a schema
// the discriminator names: a mapping entry, or a component that includes this one
// by allOf. A component that includes others and defines no property of its own
// (see [useWalk.addsProperty]) is another name for those, so its values can be
// whatever theirs can. A keyword for leftovers written around or beside the place
// is written for such a value too, so its marks go along.
func (w *useWalk) instance(name string, in direction) {
	w.reach(componentKey{schemaComponent, name}, in)
	w.discriminated(name, in.said())
}

func (w *useWalk) discriminated(name string, in direction) {
	if in &^= w.instances[name]; in == 0 {
		return
	}
	w.instances[name] |= in

	schema := w.doc.schemas[name]
	if !w.addsProperty(name) {
		eachPart(schema, func(part *parser.Schema) {
			if target, ok := componentNamed(w.doc.schemas, part.Ref, w.doc.schemaPrefix); ok {
				w.holds(name, componentKey{schemaComponent, target})
				w.discriminated(target, in)
			}
		})
	}
	discriminators := discriminatorsOf(schema)
	for _, discriminator := range discriminators {
		w.mapping(discriminator, in, name)
	}
	if len(discriminators) == 0 && !w.inheritsDiscriminator(name) {
		return
	}
	for _, extension := range w.extensionsOf(name) {
		w.holds(name, componentKey{schemaComponent, extension})
		w.reach(componentKey{schemaComponent, extension}, in)
		w.discriminated(extension, in)
	}
}

// discriminatorsOf returns those of a schema and of the entries written in its allOf.
func discriminatorsOf(schema *parser.Schema) []*parser.Discriminator {
	var found []*parser.Discriminator
	eachPart(schema, func(part *parser.Schema) {
		if part.Discriminator != nil {
			found = append(found, part.Discriminator)
		}
	})
	return found
}

// inheritsDiscriminator reports whether a component extends one with a
// discriminator, however many others lie between.
func (w *useWalk) inheritsDiscriminator(name string) bool {
	if w.inherits == nil {
		w.inherits = make(map[string]bool)
		var bases []string
		for base, schema := range w.doc.schemas {
			if len(discriminatorsOf(schema)) > 0 {
				bases = append(bases, base)
			}
		}
		for len(bases) > 0 {
			base := bases[len(bases)-1]
			bases = bases[:len(bases)-1]
			for _, extension := range w.extensionsOf(base) {
				if !w.inherits[extension] {
					w.inherits[extension] = true
					bases = append(bases, extension)
				}
			}
		}
	}
	return w.inherits[name]
}

// eachPart calls visit for a schema and for the entries written in its allOf.
func eachPart(schema *parser.Schema, visit func(part *parser.Schema)) {
	if schema == nil {
		return
	}
	if len(schema.AllOf) == 0 {
		visit(schema)
		return
	}
	seen := make(map[*parser.Schema]bool)
	var read func(part *parser.Schema)
	read = func(part *parser.Schema) {
		if part == nil || seen[part] {
			return
		}
		seen[part] = true
		visit(part)
		for _, entry := range part.AllOf {
			read(entry)
		}
	}
	read(schema)
}

// addsProperty reports whether a component schema defines a property that the
// schemas it includes do not. One that does is a subtype of a schema with a
// discriminator, and one that does not is another name for that schema, whatever
// else it asks (a required entry, minProperties, a limit on a property that
// schema has).
//
// Its own keywords are those written in the component or in an entry of its allOf,
// at any depth, and those of a component one of them names as a whole by a $ref,
// unless that component has a discriminator or extends a schema with one: that is
// the schema extended. Keywords beside a $ref count where they apply, from OAS 3.1.
// It defines a property where its own keywords hold patternProperties, a schema for
// additionalProperties that refuses something, or under properties a name that no
// schema it extends defines, nor any schema that one includes.
func (w *useWalk) addsProperty(name string) bool {
	root := w.doc.schemas[name]
	if root == nil {
		return false
	}
	if w.additions == nil {
		w.additions = make(map[*parser.Schema]addition)
	}
	has := gather(w.additions, root, func(schema *parser.Schema, lead func(*parser.Schema)) (has addition) {
		w.eachOwnPart(schema, func(part *parser.Schema) {
			rest, isSchema := part.AdditionalProperties.(*parser.Schema)
			if len(part.PatternProperties) > 0 || isSchema && accepted(rest) != acceptedAll {
				has |= addsUnnamed
			}
			if len(part.Properties) > 0 {
				has |= addsNamed
			}
		}, func(_ string, included *parser.Schema) { lead(included) }, func(string) { has |= extendsAnother })
		return has
	})
	if has&addsUnnamed != 0 || has&(addsNamed|extendsAnother) != addsNamed|extendsAnother {
		return has&(addsUnnamed|addsNamed) != 0
	}

	own, extends := make(map[string]bool), make(map[string]bool)
	w.ownProperties(name, own, extends, make(map[string]bool))
	for property := range own {
		if definers := w.definersOf(property); len(definers) == 1 && definers[0] == name {
			return true
		}
	}
	extended, seen := make(map[string]bool), make(map[string]bool)
	for base := range extends {
		w.definedProperties(base, extended, seen)
	}
	for property := range own {
		if !extended[property] {
			return true
		}
	}
	return false
}

// addition is what the own keywords of a component schema hold: see
// [useWalk.addsProperty].
type addition uint8

const (
	addsUnnamed    addition = 1 << iota // a property without a name
	addsNamed                           // one under properties
	extendsAnother                      // a component that has a discriminator or extends one that does
)

// definersOf returns the component schemas that define a property of the given name in
// keywords of their own. A property that one component alone defines is in no other schema
// that component extends, which spares reading them all for each subtype in a long chain.
func (w *useWalk) definersOf(property string) []string {
	if w.definers == nil {
		w.definers = make(map[string][]string)
		for name, schema := range w.doc.schemas {
			eachPart(schema, func(part *parser.Schema) {
				if part.Ref != "" && !w.doc.besideSchemaRef {
					return
				}
				for property := range part.Properties {
					if held := w.definers[property]; len(held) == 0 || held[len(held)-1] != name {
						w.definers[property] = append(held, name)
					}
				}
			})
		}
	}
	return w.definers[property]
}

// eachOwnPart calls own for each part of a component schema that holds keywords of its
// own, and include or extend for each component a part names: include for one whose
// keywords count as its own, and extend for one it extends.
func (w *useWalk) eachOwnPart(schema *parser.Schema, own func(part *parser.Schema), include func(name string, schema *parser.Schema), extend func(name string)) {
	eachPart(schema, func(part *parser.Schema) {
		if part.Ref == "" || w.doc.besideSchemaRef {
			own(part)
		}
		if part.Ref == "" {
			return
		}
		other, target, ok := pathutil.LookupComponent(w.doc.schemas, part.Ref, w.doc.schemaPrefix)
		switch {
		case !ok:
		case len(discriminatorsOf(target)) == 0 && !w.inheritsDiscriminator(other):
			include(other, target)
		default:
			extend(other)
		}
	})
}

// ownProperties collects the names a component's own keywords define under
// properties, and the components it extends.
func (w *useWalk) ownProperties(name string, own, extends, seen map[string]bool) {
	if seen[name] {
		return
	}
	seen[name] = true
	w.eachOwnPart(w.doc.schemas[name], func(part *parser.Schema) {
		for property := range part.Properties {
			own[property] = true
		}
	}, func(other string, _ *parser.Schema) { w.ownProperties(other, own, extends, seen) }, func(other string) { extends[other] = true })
}

// definedProperties collects the names a component schema defines under properties,
// with those of every component it includes.
func (w *useWalk) definedProperties(name string, into, seen map[string]bool) {
	if seen[name] {
		return
	}
	seen[name] = true
	eachPart(w.doc.schemas[name], func(part *parser.Schema) {
		if part.Ref == "" || w.doc.besideSchemaRef {
			for property := range part.Properties {
				into[property] = true
			}
		}
		if part.Ref == "" {
			return
		}
		if other, _, ok := pathutil.LookupComponent(w.doc.schemas, part.Ref, w.doc.schemaPrefix); ok {
			w.definedProperties(other, into, seen)
		}
	})
}

// mapping records the schemas a discriminator names outright, each by its
// component name or by a reference. A value with none of the marks of a reference is
// the name of a component the document does not have. holder is the component whose
// discriminator it is, or empty for one of the schema being read.
func (w *useWalk) mapping(discriminator *parser.Discriminator, in direction, holder string) {
	named := func(value string) {
		key := componentKey{schemaComponent, value}
		if _, ok := w.doc.schemas[value]; ok {
			w.instance(value, in)
		} else if key, ok = w.reachSchema(value, in, true); !ok {
			if strings.ContainsAny(value, "#/.:") {
				w.reachNamed(value, in)
			}
			return
		}
		if holder == "" {
			w.placed(key, true)
		} else {
			w.holds(holder, key)
		}
	}
	for _, value := range discriminator.Mapping {
		named(value)
	}
	named(discriminator.DefaultMapping)
}

// extensionsOf returns the component schemas that name the given one in their allOf
// or by a $ref, which can have more beside it from OAS 3.1.
func (w *useWalk) extensionsOf(name string) []string {
	if w.extensions == nil {
		w.extensions = make(map[string][]string)
		for extension, schema := range w.doc.schemas {
			eachPart(schema, func(part *parser.Schema) {
				if base, ok := componentNamed(w.doc.schemas, part.Ref, w.doc.schemaPrefix); ok {
					w.extensions[base] = append(w.extensions[base], extension)
				}
			})
		}
	}
	return w.extensions[name]
}

// holdsSchemaName reports whether a schema, or one inside it, has a name of its
// own that a reference can use.
func holdsSchemaName(schema *parser.Schema, seen map[*parser.Schema]bool) bool {
	if schema == nil || seen[schema] {
		return false
	}
	seen[schema] = true
	return schema.ID != "" || schema.Anchor != "" || schema.DynamicAnchor != "" || holdsSchemaNameInside(schema, seen)
}

// holdsSchemaNameInside is holdsSchemaName for the schemas inside one.
func holdsSchemaNameInside(schema *parser.Schema, seen map[*parser.Schema]bool) bool {
	if schema == nil {
		return false
	}
	found := false
	eachSubschema(schema, func(child *parser.Schema, _ keyword) {
		found = found || holdsSchemaName(child, seen)
	})
	return found
}

// keyword says where a subschema stands, as far as its direction depends on it.
type keyword uint8

const (
	inAnother keyword = iota
	inProperties
	inAllOf
	inAlternative // another keyword whose schemas apply to the value itself
	inOneOf
	inContains
	inNot
	inIf
)

// eachSubschema calls visit for every schema written directly inside a schema.
func eachSubschema(schema *parser.Schema, visit func(child *parser.Schema, under keyword)) {
	for _, child := range schema.Properties {
		visit(child, inProperties)
	}
	for _, child := range schema.PatternProperties {
		visit(child, inAnother)
	}
	// A $defs entry applies where a $ref beside it names it.
	for _, children := range [...]map[string]*parser.Schema{schema.DependentSchemas, schema.Defs} {
		for _, child := range children {
			visit(child, inAlternative)
		}
	}
	for _, child := range schema.AllOf {
		visit(child, inAllOf)
	}
	for _, children := range [...][]*parser.Schema{schema.AnyOf, {schema.Then, schema.Else}} {
		for _, child := range children {
			visit(child, inAlternative)
		}
	}
	for _, child := range schema.OneOf {
		visit(child, inOneOf)
	}
	for _, child := range schema.PrefixItems {
		visit(child, inAnother)
	}
	for _, value := range [...]any{schema.Items, schema.AdditionalItems, schema.UnevaluatedItems,
		schema.AdditionalProperties, schema.UnevaluatedProperties} {
		for _, child := range schemautil.SchemaOrBoolSchemas(value) {
			visit(child, inAnother)
		}
	}
	for _, child := range [...]*parser.Schema{schema.PropertyNames, schema.ContentSchema} {
		visit(child, inAnother)
	}
	visit(schema.Contains, inContains)
	visit(schema.Not, inNot)
	visit(schema.If, inIf)
}

// unusedWays returns the directions a property is not used in: a writeOnly one is
// only ever sent, and in OAS 2.0 and 3.0 a readOnly one only received. From OAS 3.1
// readOnly is an annotation: a request may hold the property and a required entry
// asks for it there, so it is used both ways. So is a property that is both, by whichever
// schemas.
func (r *refDoc) unusedWays(property *parser.Schema) direction {
	switch readOnly, writeOnly := r.readOrWriteOnly(property); {
	case readOnly && !writeOnly:
		if !r.readOnlyUnsent || r.annotated(property, saysWriteOnly) == yes {
			return 0
		}
		return sent | sentNegated
	case writeOnly && !readOnly && r.annotated(property, saysReadOnly) != yes:
		return received | receivedNegated
	}
	return 0
}

// unusedInPart returns the ways a property is not used in for some of its values at
// least: those of [refDoc.unusedWays], and received where an entry of its allOf, anyOf or
// oneOf says writeOnly. What an entry that says readOnly takes out of effect is graded
// with the required entry: see [Differ.requiredInEffectUnified].
func (r *refDoc) unusedInPart(property *parser.Schema) direction {
	if ways := r.unusedWays(property); ways != 0 {
		return ways
	}
	if r.saysOfProperty(property, saysWriteOnly) == isUnsent {
		return received | receivedNegated
	}
	return 0
}

// bothWays says which of readOnly and writeOnly the schema of a property says.
type bothWays uint8

const (
	isReadOnly bothWays = 1 << iota
	isWriteOnly
)

// requiredUnused returns the ways the required entry of a property holds for nothing: those
// of [refDoc.unusedWays], where an entry of the property's allOf, or a schema inside a
// component that a $ref names, says readOnly or writeOnly too. One that says both is asked
// for either way.
func (r *refDoc) requiredUnused(property *parser.Schema) direction {
	if property == nil || property.Ref == "" && len(property.AllOf) == 0 {
		return r.unusedWays(property)
	}
	says := r.saidForEvery(property)
	return r.unusedWays(&parser.Schema{ReadOnly: says&isReadOnly != 0, WriteOnly: says&isWriteOnly != 0})
}

// saidForEvery returns which of readOnly and writeOnly a schema says of every value: itself,
// by an entry of its allOf, or by what a $ref names, beside which OAS 2.0 and 3.0 ignore
// every keyword.
func (r *refDoc) saidForEvery(property *parser.Schema) bothWays {
	if r.requiredBy == nil {
		r.requiredBy = make(map[*parser.Schema]bothWays)
	}
	return gather(r.requiredBy, property, func(schema *parser.Schema, lead func(*parser.Schema)) (says bothWays) {
		if schema.Ref != "" {
			target, _ := r.schemaAt(schema.Ref)
			lead(target)
			if !r.besideSchemaRef {
				return 0
			}
		}
		if schema.ReadOnly {
			says |= isReadOnly
		}
		if schema.WriteOnly {
			says |= isWriteOnly
		}
		for _, entry := range schema.AllOf {
			lead(entry)
		}
		return says
	})
}

// entryUnused is [refDoc.requiredUnused] for a required entry of a schema, where another
// schema applied to the object can say of the property what its own does not.
func (r *refDoc) entryUnused(schema *parser.Schema, name string) direction {
	ways := r.requiredUnused(schema.Properties[name])
	if ways != 0 && r.unreceivedRequired().both(schema, name) {
		return 0
	}
	return ways
}

// readOrWriteOnly reports whether a schema is readOnly and whether it is writeOnly.
// Either keyword can be written on the schema a $ref names, and from OAS 3.1 beside the
// $ref too.
func (r *refDoc) readOrWriteOnly(property *parser.Schema) (readOnly, writeOnly bool) {
	for hops := 0; property != nil && hops <= maxRefDepth; hops++ {
		if property.Ref == "" || r.besideSchemaRef {
			readOnly = readOnly || property.ReadOnly
			writeOnly = writeOnly || property.WriteOnly
		}
		if property.Ref == "" {
			break
		}
		_, property, _ = pathutil.LookupComponent(r.schemas, property.Ref, r.schemaPrefix)
	}
	return readOnly, writeOnly
}
