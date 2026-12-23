// ref_visit.go visits every object of a document that can hold a $ref or be
// named by one.

package converter

import (
	"slices"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/parser"
)

// refKind says what sort of object a node is, which is also what a $ref written
// on it has to name.
type refKind int

const (
	refKindSchema refKind = iota
	refKindParameter
	refKindResponse
	refKindRequestBody
	refKindHeader
	refKindItems
	refKindMediaType
	refKindExample
	refKindLink
	refKindPathItem
	refKindOperation
	refKindSecurityScheme
	refKindCallback
	refKindEncoding
)

// refNode is one object the visitor reached. ref is nil for an object that takes
// no $ref, and extra is nil for one that holds no extensions or that no $ref can
// name, as an Encoding Object is.
type refNode struct {
	kind  refKind
	ref   *string
	extra *map[string]any
	// object is the object itself, a pointer to one of the parser's types, and
	// nil for a value of a discriminator.
	object any
}

const (
	// refVisitCycleDepth is how deep a visit goes before it records what it is
	// inside, to end a cycle. Depth alone ends nothing.
	refVisitCycleDepth = 1000
	// refVisitItemLimit is how many path item visits go uncounted, and how many
	// repeat ones after them mark a document as sharing its items without bound:
	// copying it would expand each route.
	refVisitItemLimit = 1 << 16
)

// refVisitBudget is how many schemas, path items and encodings, the types that
// can nest within themselves, are visited before they are remembered. A decoded
// document is a tree, where remembering is pure cost, so only one that shares
// them gets this far twice over. It is a variable so a test can lower it.
var refVisitBudget = 1 << 18

// refVisitor walks a document. It allocates nothing per node unless it is asked
// to track paths, since it runs on every conversion.
type refVisitor struct {
	track bool
	path  []string
	// index says, for each token of path, whether it is a position in a list.
	index []bool
	// depth is how many tokens deep the visit is, and lowest the least that has
	// been since lowest was last set.
	depth, lowest int
	// visits counts the nodes that count against the budget, and seen holds
	// those visited past it, by pointer.
	visits int
	seen   map[any]bool
	// inside holds the nodes being visited past refVisitCycleDepth or the
	// budget.
	inside map[any]bool
	// itemVisits counts path items. Past the limit, itemsSeen holds those seen and
	// repeats counts the visits to one of them again. endless is set by a cycle,
	// or by repeats past the limit.
	itemVisits int
	itemsSeen  map[*parser.PathItem]bool
	repeats    int
	endless    bool
	// active is the path items being visited, since a document built in Go may
	// hold a callback leading back to one.
	active []*parser.PathItem
	// scratch carries a $ref held in a map value, which has no address.
	scratch string
	visit   func(path []string, n refNode)
}

// visitRefNodes calls visit for every object of an OAS document, or of a schema,
// with the JSON Pointer tokens leading to it. The path is only good for the
// duration of the call.
func visitRefNodes(root any, visit func(path []string, n refNode)) {
	v := &refVisitor{track: true, visit: visit}
	v.root(root)
}

func (v *refVisitor) root(root any) {
	switch doc := root.(type) {
	case *parser.OAS2Document:
		v.oas2(doc)
	case *parser.OAS3Document:
		v.oas3(doc)
	case *parser.Schema:
		v.schema(doc)
	}
}

// spent reports whether node is not to be walked again. Within the budget every
// node is walked; past it, only the first time, which bounds a document that
// shares them.
func (v *refVisitor) spent(node any) bool {
	if v.visits++; v.visits <= refVisitBudget {
		return false
	}
	// A node met again inside itself is a cycle, which skipping it as seen
	// would otherwise hide.
	if v.inside[node] {
		v.endless = true
		return true
	}
	if v.seen[node] {
		return true
	}
	if v.seen == nil {
		v.seen = make(map[any]bool)
	}
	v.seen[node] = true
	return false
}

// enter reports whether node is to be walked, which one already being walked is
// not: only a cycle leads back to it. Every enter that reports true is followed
// by leave.
func (v *refVisitor) enter(node any) bool {
	// Past the budget every node is recorded, since a cycle met there is
	// skipped before it could get any deeper.
	if v.depth <= refVisitCycleDepth && v.visits <= refVisitBudget {
		return true
	}
	if v.inside[node] {
		v.endless = true
		return false
	}
	if v.inside == nil {
		v.inside = make(map[any]bool)
	}
	v.inside[node] = true
	return true
}

func (v *refVisitor) leave(node any) { delete(v.inside, node) }

func (v *refVisitor) push(token string) {
	v.depth++
	if v.track {
		v.path = append(v.path, token)
		v.index = append(v.index, false)
	}
}

// pushIndex is push for a position in a list.
func (v *refVisitor) pushIndex(i int) {
	// An index is only formatted when paths are tracked.
	if !v.track {
		v.depth++
		return
	}
	v.push(strconv.Itoa(i))
	v.index[len(v.index)-1] = true
}

func (v *refVisitor) pop() {
	v.depth--
	v.lowest = min(v.lowest, v.depth)
	if v.track {
		v.path = v.path[:len(v.path)-1]
		v.index = v.index[:len(v.index)-1]
	}
}

// issuePath returns where the visit stands, as issues spell a path: the tokens
// joined by dots, and a position in brackets.
func (v *refVisitor) issuePath() string {
	size := 0
	for _, token := range v.path {
		size += len(token) + len("[]")
	}
	var b strings.Builder
	b.Grow(size)
	for i, token := range v.path {
		switch {
		case v.index[i]:
			b.WriteByte('[')
			b.WriteString(token)
			b.WriteByte(']')
			continue
		case i > 0:
			b.WriteByte('.')
		}
		b.WriteString(token)
	}
	return b.String()
}

func (v *refVisitor) node(kind refKind, ref *string, extra *map[string]any, object any) {
	v.visit(v.path, refNode{kind: kind, ref: ref, extra: extra, object: object})
}

// visitMap visits each value of a map under field, the map's own key.
func visitMap[T any](v *refVisitor, field string, m map[string]T, each func(T)) {
	if len(m) == 0 {
		return
	}
	v.push(field)
	for name, value := range m {
		v.push(name)
		each(value)
		v.pop()
	}
	v.pop()
}

func visitList[T any](v *refVisitor, field string, list []T, each func(T)) {
	if len(list) == 0 {
		return
	}
	v.push(field)
	for i, value := range list {
		v.pushIndex(i)
		each(value)
		v.pop()
	}
	v.pop()
}

func (v *refVisitor) oas2(doc *parser.OAS2Document) {
	if doc == nil {
		return
	}
	visitMap(v, "definitions", doc.Definitions, v.schema)
	visitMap(v, "parameters", doc.Parameters, v.parameter)
	visitMap(v, "responses", doc.Responses, v.response)
	visitMap(v, "securityDefinitions", doc.SecurityDefinitions, v.securityScheme)
	visitMap(v, "paths", doc.Paths, v.pathItem)
}

func (v *refVisitor) oas3(doc *parser.OAS3Document) {
	if doc == nil {
		return
	}
	visitMap(v, "paths", doc.Paths, v.pathItem)
	visitMap(v, "webhooks", doc.Webhooks, v.pathItem)
	c := doc.Components
	if c == nil {
		return
	}
	v.push("components")
	visitMap(v, "schemas", c.Schemas, v.schema)
	visitMap(v, "responses", c.Responses, v.response)
	visitMap(v, "parameters", c.Parameters, v.parameter)
	visitMap(v, "examples", c.Examples, v.example)
	visitMap(v, "requestBodies", c.RequestBodies, v.requestBody)
	visitMap(v, "headers", c.Headers, v.header)
	visitMap(v, "securitySchemes", c.SecuritySchemes, v.securityScheme)
	visitMap(v, "links", c.Links, v.link)
	visitMap(v, "callbacks", c.Callbacks, v.callback)
	visitMap(v, "callbacks", c.CallbackRefs, v.callbackRef)
	visitMap(v, "pathItems", c.PathItems, v.pathItem)
	visitMap(v, "mediaTypes", c.MediaTypes, v.mediaType)
	v.pop()
}

func (v *refVisitor) pathItem(item *parser.PathItem) {
	if item == nil {
		return
	}
	if slices.Contains(v.active, item) {
		v.endless = true
		return
	}
	// Only a repeat counts against the limit: a document of many distinct items
	// is finite.
	if v.itemVisits++; v.itemVisits > refVisitItemLimit {
		if v.itemsSeen == nil {
			v.itemsSeen = make(map[*parser.PathItem]bool)
		}
		if v.itemsSeen[item] {
			v.repeats++
			v.endless = v.endless || v.repeats > refVisitItemLimit
		}
		v.itemsSeen[item] = true
	}
	if v.spent(item) {
		return
	}
	v.active = append(v.active, item)
	defer func() { v.active = v.active[:len(v.active)-1] }()
	v.node(refKindPathItem, &item.Ref, &item.Extra, item)
	visitList(v, "parameters", item.Parameters, v.parameter)
	for _, op := range oas32PathItemOperations {
		if o := op.get(item); o != nil {
			v.push(op.method)
			v.operation(o)
			v.pop()
		}
	}
	visitMap(v, "additionalOperations", item.AdditionalOperations, v.operation)
}

func (v *refVisitor) operation(op *parser.Operation) {
	if op == nil {
		return
	}
	v.node(refKindOperation, nil, &op.Extra, op)
	visitList(v, "parameters", op.Parameters, v.parameter)
	if op.RequestBody != nil {
		v.push("requestBody")
		v.requestBody(op.RequestBody)
		v.pop()
	}
	if r := op.Responses; r != nil {
		v.push("responses")
		if r.Default != nil {
			v.push("default")
			v.response(r.Default)
			v.pop()
		}
		for code, response := range r.Codes {
			v.push(code)
			v.response(response)
			v.pop()
		}
		v.pop()
	}
	visitMap(v, "callbacks", op.Callbacks, v.callback)
	visitMap(v, "callbacks", op.CallbackRefs, v.callbackRef)
}

func (v *refVisitor) callback(callback *parser.Callback) {
	if callback == nil {
		return
	}
	for expression, item := range *callback {
		v.push(expression)
		v.pathItem(item)
		v.pop()
	}
}

func (v *refVisitor) callbackRef(ref *parser.Reference) {
	if ref != nil {
		v.node(refKindCallback, &ref.Ref, &ref.Extra, ref)
	}
}

func (v *refVisitor) parameter(param *parser.Parameter) {
	if param == nil {
		return
	}
	v.node(refKindParameter, &param.Ref, &param.Extra, param)
	v.child("schema", param.Schema)
	v.items(param.Items)
	visitMap(v, "examples", param.Examples, v.example)
	visitMap(v, "content", param.Content, v.mediaType)
}

func (v *refVisitor) header(header *parser.Header) {
	if header == nil {
		return
	}
	v.node(refKindHeader, &header.Ref, &header.Extra, header)
	v.child("schema", header.Schema)
	v.items(header.Items)
	visitMap(v, "examples", header.Examples, v.example)
	visitMap(v, "content", header.Content, v.mediaType)
}

func (v *refVisitor) items(items *parser.Items) {
	if items == nil || !v.enter(items) {
		return
	}
	defer v.leave(items)
	v.push("items")
	v.node(refKindItems, nil, &items.Extra, items)
	v.items(items.Items)
	v.pop()
}

func (v *refVisitor) requestBody(body *parser.RequestBody) {
	if body == nil {
		return
	}
	v.node(refKindRequestBody, &body.Ref, &body.Extra, body)
	visitMap(v, "content", body.Content, v.mediaType)
}

func (v *refVisitor) response(response *parser.Response) {
	if response == nil {
		return
	}
	v.node(refKindResponse, &response.Ref, &response.Extra, response)
	v.child("schema", response.Schema)
	visitMap(v, "headers", response.Headers, v.header)
	visitMap(v, "content", response.Content, v.mediaType)
	visitMap(v, "links", response.Links, v.link)
}

func (v *refVisitor) mediaType(media *parser.MediaType) {
	if media == nil {
		return
	}
	v.node(refKindMediaType, nil, &media.Extra, media)
	v.child("schema", media.Schema)
	v.child("itemSchema", media.ItemSchema)
	visitMap(v, "examples", media.Examples, v.example)
	visitMap(v, "encoding", media.Encoding, v.encoding)
	if media.ItemEncoding != nil {
		v.push("itemEncoding")
		v.encoding(media.ItemEncoding)
		v.pop()
	}
	visitList(v, "prefixEncoding", media.PrefixEncoding, v.encoding)
}

func (v *refVisitor) encoding(enc *parser.Encoding) {
	if enc == nil || v.spent(enc) || !v.enter(enc) {
		return
	}
	defer v.leave(enc)
	v.node(refKindEncoding, nil, nil, enc)
	visitMap(v, "headers", enc.Headers, v.header)
	visitMap(v, "encoding", enc.Encoding, v.encoding)
	if enc.ItemEncoding != nil {
		v.push("itemEncoding")
		v.encoding(enc.ItemEncoding)
		v.pop()
	}
	visitList(v, "prefixEncoding", enc.PrefixEncoding, v.encoding)
}

func (v *refVisitor) example(example *parser.Example) {
	if example != nil {
		v.node(refKindExample, &example.Ref, &example.Extra, example)
	}
}

func (v *refVisitor) link(link *parser.Link) {
	if link != nil {
		v.node(refKindLink, &link.Ref, &link.Extra, link)
	}
}

func (v *refVisitor) securityScheme(scheme *parser.SecurityScheme) {
	if scheme != nil {
		v.node(refKindSecurityScheme, &scheme.Ref, &scheme.Extra, scheme)
	}
}

func (v *refVisitor) child(token string, schema *parser.Schema) {
	if schema == nil {
		return
	}
	v.push(token)
	v.schema(schema)
	v.pop()
}

// childOrBool visits a schema-or-bool field, which holds a schema, a tuple of
// them or a boolean.
func (v *refVisitor) childOrBool(token string, value any) {
	switch s := value.(type) {
	case *parser.Schema:
		v.child(token, s)
	case []*parser.Schema:
		visitList(v, token, s, v.schema)
	}
}

func (v *refVisitor) discriminator(d *parser.Discriminator) {
	v.push("discriminator")
	defer v.pop()
	if len(d.Mapping) > 0 {
		v.push("mapping")
		for value, ref := range d.Mapping {
			v.push(value)
			v.scratch = ref
			v.node(refKindSchema, &v.scratch, nil, nil)
			if v.scratch != ref {
				d.Mapping[value] = v.scratch
			}
			v.pop()
		}
		v.pop()
	}
	if d.DefaultMapping != "" {
		v.push("defaultMapping")
		v.node(refKindSchema, &d.DefaultMapping, nil, nil)
		v.pop()
	}
}

func (v *refVisitor) schema(s *parser.Schema) {
	if s == nil || v.spent(s) || !v.enter(s) {
		return
	}
	defer v.leave(s)
	v.node(refKindSchema, &s.Ref, &s.Extra, s)
	if d := s.Discriminator; d != nil {
		v.discriminator(d)
	}

	visitMap(v, "properties", s.Properties, v.schema)
	visitMap(v, "patternProperties", s.PatternProperties, v.schema)
	visitMap(v, "dependentSchemas", s.DependentSchemas, v.schema)
	visitMap(v, "$defs", s.Defs, v.schema)

	v.childOrBool("items", s.Items)
	v.childOrBool("additionalItems", s.AdditionalItems)
	v.childOrBool("additionalProperties", s.AdditionalProperties)
	v.childOrBool("unevaluatedItems", s.UnevaluatedItems)
	v.childOrBool("unevaluatedProperties", s.UnevaluatedProperties)

	visitList(v, "prefixItems", s.PrefixItems, v.schema)
	visitList(v, "allOf", s.AllOf, v.schema)
	visitList(v, "anyOf", s.AnyOf, v.schema)
	visitList(v, "oneOf", s.OneOf, v.schema)

	v.child("not", s.Not)
	v.child("contains", s.Contains)
	v.child("propertyNames", s.PropertyNames)
	v.child("contentSchema", s.ContentSchema)
	v.child("if", s.If)
	v.child("then", s.Then)
	v.child("else", s.Else)
}
