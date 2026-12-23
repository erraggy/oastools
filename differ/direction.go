package differ

import (
	"net/url"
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
type direction uint8

const (
	sent direction = 1 << iota
	received
	sentNegated
	receivedNegated

	// eitherWay is the direction of what is used both ways, or by nothing the
	// document says. It gives every change the stricter of the two grades.
	eitherWay = sent | received
)

// reversed returns the direction of the answer to what travels in x. Only an
// operation has an answer, and none stands under a `not`.
func (x direction) reversed() direction { return x&sent<<1 | x&received>>1 }

// negated returns the direction of x under a `not`.
func (x direction) negated() direction {
	return x&(sent|received)<<2 | x&(sentNegated|receivedNegated)>>2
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
)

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

	// The steps taken from there, which apply in this order.
	reversed bool
	hidden   direction // the ways a readOnly or writeOnly property is not used
	negated  bool
	mixed    bool // under `if`, where the effect of a change can be either
}

// reverse returns the position of the answer to what is at p.
func (p position) reverse() position {
	p.reversed = !p.reversed
	return p
}

// direction returns the direction of the values at d.at.
func (d *Differ) direction() direction {
	at := d.at
	x := at.fixed
	if at.component.kind != noComponent {
		if d.uses == nil {
			d.uses = &[2]map[componentKey]direction{componentUses(&d.sourceRefs), componentUses(&d.targetRefs)}
		}
		x = d.uses[0][at.component] | d.uses[1][at.component]
		if x == 0 {
			x = at.component.kind.unused()
		}
	}
	if x == 0 {
		x = eitherWay
	}
	if at.reversed {
		x = x.reversed()
	}
	x &^= at.hidden
	if at.negated {
		x = x.negated()
	}
	if at.mixed {
		x |= x.negated()
	}
	return x
}

// grade returns the severity of a change with the given effect where the
// comparison stands: breaking if it breaks a client there, and harmless if not.
func (d *Differ) grade(e effect, breaking, harmless Severity) Severity {
	if e == 0 || d.Mode != ModeBreaking || !d.direction().breaks(e) {
		return harmless
	}
	return breaking
}

// grading is what [Differ.grade] takes, for a caller to hand on. Without an
// effect the severity is harmless in every direction.
type grading struct {
	effect             effect
	breaking, harmless Severity
}

func (d *Differ) gradeBy(g grading) Severity { return d.grade(g.effect, g.breaking, g.harmless) }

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
	// pending holds the directions a component was newly reached in.
	pending []componentUse
	// seen holds the directions each schema and path item was read in, by its
	// address. A document built in Go can hold a cycle.
	seen map[any]direction
	// instances holds the directions a component schema's discriminator was
	// followed in, and extensions the components whose allOf names each one.
	instances  map[instanceKey]direction
	extensions map[string][]string
}

// instanceKey names a component schema, and says whether a schema it extends has a
// discriminator.
type instanceKey struct {
	name      string
	inherited bool
}

type componentUse struct {
	key componentKey
	in  direction
}

// componentUses returns the direction of each component the operations of a
// document reach.
func componentUses(doc *refDoc) map[componentKey]direction {
	w := &useWalk{doc: doc, uses: make(map[componentKey]direction), seen: make(map[any]direction)}
	for _, item := range doc.paths {
		w.pathItem(item, sent)
	}
	for _, item := range doc.webhooks {
		w.pathItem(item, received)
	}
	for len(w.pending) > 0 {
		next := w.pending[len(w.pending)-1]
		w.pending = w.pending[:len(w.pending)-1]
		w.component(next)
	}
	return w.uses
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
		}
	}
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
	}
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
		reachRef(w, w.doc.callbacks, ref.Ref, pathutil.RefPrefixCallbacks, callbackComponent, in)
		reachRef(w, w.doc.callbackRefs, ref.Ref, pathutil.RefPrefixCallbacks, callbackComponent, in)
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
	w.schema(param.Schema, in, true)
	w.content(param.Content, in)
}

func (w *useWalk) requestBody(body *parser.RequestBody, in direction) {
	if body == nil {
		return
	}
	reachRef(w, w.doc.requestBodies, body.Ref, pathutil.RefPrefixRequestBodies, requestBodyComponent, in)
	w.content(body.Content, in)
}

func (w *useWalk) response(response *parser.Response, in direction) {
	if response == nil {
		return
	}
	reachRef(w, w.doc.responses, response.Ref, w.doc.responsePrefix, responseComponent, in)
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
// says that a value there is an instance of this schema and not only of one that
// includes it by allOf, so that its discriminator can name another schema.
func (w *useWalk) schema(schema *parser.Schema, in direction, instance bool) {
	if schema == nil {
		return
	}
	if schema.Ref != "" {
		name, ok := componentNamed(w.doc.schemas, schema.Ref, w.doc.schemaPrefix)
		switch {
		case !ok:
			w.reach(componentKey{kind: namedSchemas}, in)
		case instance:
			w.instance(name, in)
		default:
			w.reach(componentKey{schemaComponent, name}, in)
		}
	}
	if schema.DynamicRef != "" {
		w.reach(componentKey{kind: namedSchemas}, in)
	}
	if instance && schema.Discriminator != nil {
		w.mapping(schema.Discriminator, in)
	}

	// What is above depends on instance, and what is below does not.
	if in &^= w.seen[schema]; in == 0 {
		return
	}
	w.seen[schema] |= in
	eachSubschema(schema, func(child *parser.Schema, under keyword) {
		switch under {
		case inProperties:
			w.schema(child, in&^w.doc.unusedWays(child), true)
		case inAllOf:
			w.schema(child, in, false)
		case inNot:
			w.schema(child, in.negated(), true)
		case inIf:
			w.schema(child, in|in.negated(), true)
		default:
			w.schema(child, in, true)
		}
	})
}

// instance records that values of a component schema travel in the given
// directions. Where it has a discriminator, such a value can be one of a schema
// the discriminator names: a mapping entry, or a component that includes this one
// by allOf.
func (w *useWalk) instance(name string, in direction) {
	w.reach(componentKey{schemaComponent, name}, in)
	w.discriminated(name, in, false)
}

func (w *useWalk) discriminated(name string, in direction, inherited bool) {
	schema := w.doc.schemas[name]
	if schema == nil || (!inherited && schema.Discriminator == nil && schema.Ref == "") {
		return
	}
	key := instanceKey{name, inherited}
	if in &^= w.instances[key]; in == 0 {
		return
	}
	if w.instances == nil {
		w.instances = make(map[instanceKey]direction)
	}
	w.instances[key] |= in

	if schema.Ref != "" {
		if target, ok := componentNamed(w.doc.schemas, schema.Ref, w.doc.schemaPrefix); ok {
			w.discriminated(target, in, inherited)
		}
	}
	if schema.Discriminator != nil {
		w.mapping(schema.Discriminator, in)
	} else if !inherited {
		return
	}
	for _, extension := range w.extensionsOf(name) {
		w.reach(componentKey{schemaComponent, extension}, in)
		w.discriminated(extension, in, true)
	}
}

// mapping records the schemas a discriminator names outright, each by its
// component name or by a reference.
func (w *useWalk) mapping(discriminator *parser.Discriminator, in direction) {
	named := func(value string) {
		if _, ok := w.doc.schemas[value]; ok {
			w.instance(value, in)
		} else if name, ok := componentNamed(w.doc.schemas, value, w.doc.schemaPrefix); ok {
			w.instance(name, in)
		}
	}
	for _, value := range discriminator.Mapping {
		named(value)
	}
	named(discriminator.DefaultMapping)
}

// extensionsOf returns the component schemas whose allOf names the given one.
func (w *useWalk) extensionsOf(name string) []string {
	if w.extensions == nil {
		w.extensions = make(map[string][]string)
		for extension, schema := range w.doc.schemas {
			if schema == nil {
				continue
			}
			for _, part := range schema.AllOf {
				if base, ok := componentNamed(w.doc.schemas, refOf(part), w.doc.schemaPrefix); ok {
					w.extensions[base] = append(w.extensions[base], extension)
				}
			}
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
	found := schema.ID != "" || schema.Anchor != "" || schema.DynamicAnchor != ""
	if !found {
		eachSubschema(schema, func(child *parser.Schema, _ keyword) {
			found = found || holdsSchemaName(child, seen)
		})
	}
	return found
}

// keyword says where a subschema stands, as far as its direction depends on it.
type keyword uint8

const (
	inAnother keyword = iota
	inProperties
	inAllOf
	inNot
	inIf
)

// eachSubschema calls visit for every schema written directly inside a schema.
func eachSubschema(schema *parser.Schema, visit func(child *parser.Schema, under keyword)) {
	for _, child := range schema.Properties {
		visit(child, inProperties)
	}
	for _, children := range [...]map[string]*parser.Schema{schema.PatternProperties, schema.DependentSchemas, schema.Defs} {
		for _, child := range children {
			visit(child, inAnother)
		}
	}
	for _, child := range schema.AllOf {
		visit(child, inAllOf)
	}
	for _, children := range [...][]*parser.Schema{schema.AnyOf, schema.OneOf, schema.PrefixItems} {
		for _, child := range children {
			visit(child, inAnother)
		}
	}
	for _, value := range [...]any{schema.Items, schema.AdditionalItems, schema.UnevaluatedItems,
		schema.AdditionalProperties, schema.UnevaluatedProperties} {
		for _, child := range schemautil.SchemaOrBoolSchemas(value) {
			visit(child, inAnother)
		}
	}
	for _, child := range [...]*parser.Schema{schema.Contains, schema.PropertyNames, schema.ContentSchema, schema.Then, schema.Else} {
		visit(child, inAnother)
	}
	visit(schema.Not, inNot)
	visit(schema.If, inIf)
}

// unusedWays returns the directions a property is not used in: a readOnly one is
// only ever received, and a writeOnly one only sent. Either can be written on the
// schema a $ref names, and from OAS 3.1 beside the $ref too.
func (r *refDoc) unusedWays(property *parser.Schema) direction {
	readOnly, writeOnly := false, false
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
	switch {
	case readOnly && !writeOnly:
		return sent | sentNegated
	case writeOnly && !readOnly:
		return received | receivedNegated
	}
	return 0
}
