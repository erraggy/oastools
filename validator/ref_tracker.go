package validator

import (
	"cmp"
	"iter"
	"net/url"
	"strings"

	"github.com/erraggy/oastools/internal/issues"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// operationRef holds information about an operation that references a component.
type operationRef struct {
	Method      string
	Path        string
	OperationID string
	IsWebhook   bool
	// Custom marks an operation held under additionalOperations. Its method can
	// be spelled like a standard one's, so the method alone does not identify it.
	Custom bool
}

// refTracker answers which operations use a reusable component.
//
// It reads the document on the first lookup under a reusable component, and not
// before, so a run with no such issue pays nothing for it. The read records
// direct references only: each operation's references, and for each $ref string
// an operation reaches, the $ref strings inside the components it leads into, so
// a component is read once however many operations share it. A lookup then
// searches those references backwards from the component to the operations, so
// the cost is one pass over the document plus one search per component asked
// about. Following every chain from every operation would cost operations times
// components.
//
// An answer is kept per component, not per group of schemas that reference each
// other, so issues on many schemas of one cycle each search that cycle.
type refTracker struct {
	oas3 *parser.OAS3Document
	oas2 *parser.OAS2Document
	// built is set once the document has been read.
	built bool

	// exact holds the canonical reference of every component. It must be
	// assigned before the first lookup, since the read consults it. Nil admits
	// every percent-decoded spelling.
	exact map[string]bool

	// ops holds one entry per operation under paths and webhooks, and one with
	// no method for a path item that has a $ref or parameters, indexed by its id.
	// An operation inside a callback has no entry: its references belong to the
	// operation that declares the callback.
	ops []operationRef
	// uses maps a normalized component path ("components.schemas.User") to what
	// uses it.
	uses map[string]*componentUses
	// used indexes the keys of uses. See [refTracker.usedPaths].
	used nameIndex
	// refs holds one entry per distinct $ref string an operation reaches, indexed
	// by its id, and refIDs finds the id of a $ref string.
	refs   []heldRef
	refIDs map[refKey]int

	// pathNames and webhookNames index the names a document holds path items under,
	// and methodNames the keys of a path item's additionalOperations. Each is made
	// for the first issue that needs it.
	pathNames, webhookNames map[any]nameIndex
	methodNames             map[*parser.PathItem]nameIndex

	// Scratch for lookups. An entry equal to gen was reached by the current one.
	gen     uint32
	opSeen  []uint32
	refSeen []uint32
	stack   []int
}

// componentUses is what uses one component, or one value inside a component that
// a $ref names directly.
type componentUses struct {
	// path is the normalized path of it.
	path string
	// refs are the $ref strings that name it, and inside those that name a value
	// inside it.
	refs, inside []int

	// counted is set once count and lowest hold the answer for this component.
	counted bool
	count   int
	lowest  int
}

// refKind is what a $ref string is written in place of, which decides the
// components it leads into.
type refKind uint8

const (
	toSchema refKind = iota
	toParameter
	toResponse
	toRequestBody
	toHeader
	toLink
	toCallback
	toPathItem
)

// refKey identifies a $ref string.
type refKey struct {
	kind refKind
	ref  string
}

// heldRef is a $ref string. ops are the operations that hold it outside any
// component, and from are the $ref strings whose components hold it directly.
type heldRef struct {
	refKey
	ops  []int
	from []int
}

// referrer is what holds a $ref: an operation, or the components a $ref string
// leads into. Exactly one of the two is not negative.
type referrer struct {
	op, ref int
}

func operationReferrer(op int) referrer { return referrer{op: op, ref: -1} }

// newRefTrackerOAS3 creates a reference tracker for an OAS 3.x document.
func newRefTrackerOAS3(doc *parser.OAS3Document) *refTracker {
	return &refTracker{oas3: doc}
}

// newRefTrackerOAS2 creates a reference tracker for an OAS 2.0 document.
func newRefTrackerOAS2(doc *parser.OAS2Document) *refTracker {
	return &refTracker{oas2: doc}
}

// build reads the document the first time it is called.
func (rt *refTracker) build() {
	if rt.built {
		return
	}
	rt.built = true

	switch {
	case rt.oas3 != nil:
		doc := rt.oas3
		for pathPattern, pathItem := range doc.Paths {
			if pathItem != nil {
				rt.trackPathItemRefs(pathItem, pathPattern, false)
			}
		}
		// Webhooks (OAS 3.1+)
		for name, pathItem := range doc.Webhooks {
			if pathItem != nil {
				rt.trackPathItemRefs(pathItem, name, true)
			}
		}
	case rt.oas2 != nil:
		for pathPattern, pathItem := range rt.oas2.Paths {
			if pathItem != nil {
				rt.trackPathItemRefsOAS2(pathItem, pathPattern)
			}
		}
	}

	// Expanding a $ref string can add more, so the length is read on
	// every iteration.
	for id := 0; id < len(rt.refs); id++ {
		rt.expandRef(id)
	}
}

// addOperation gives an operation its id.
func (rt *refTracker) addOperation(op operationRef) int {
	rt.ops = append(rt.ops, op)
	return len(rt.ops) - 1
}

// trackPathItemRefs tracks all refs in a path item for OAS3.
func (rt *refTracker) trackPathItemRefs(item *parser.PathItem, pathPattern string, isWebhook bool) {
	// A $ref to a path item, and the path item's own parameters, have no method.
	pathLevel := -1
	if item.Ref != "" || len(item.Parameters) > 0 {
		pathLevel = rt.addOperation(operationRef{Path: pathPattern, IsWebhook: isWebhook})
	}
	if item.Ref != "" {
		rt.refer(toPathItem, item.Ref, operationReferrer(pathLevel))
	}

	operations := []struct {
		method string
		op     *parser.Operation
	}{
		{"GET", item.Get},
		{"PUT", item.Put},
		{"POST", item.Post},
		{"DELETE", item.Delete},
		{"OPTIONS", item.Options},
		{"HEAD", item.Head},
		{"PATCH", item.Patch},
		{"TRACE", item.Trace},
		{"QUERY", item.Query},
	}

	for _, o := range operations {
		if o.op != nil {
			id := rt.addOperation(operationRef{
				Method:      o.method,
				Path:        pathPattern,
				OperationID: o.op.OperationID,
				IsWebhook:   isWebhook,
			})
			rt.trackOperationRefs(o.op, operationReferrer(id))
		}
	}

	// The OAS 3.2 custom methods, named as the document spells them.
	for method, op := range item.AdditionalOperations {
		if op != nil {
			id := rt.addOperation(operationRef{
				Method:      method,
				Path:        pathPattern,
				OperationID: op.OperationID,
				IsWebhook:   isWebhook,
				Custom:      true,
			})
			rt.trackOperationRefs(op, operationReferrer(id))
		}
	}

	for _, param := range item.Parameters {
		if param != nil {
			rt.trackParameterRefs(param, operationReferrer(pathLevel))
		}
	}
}

// trackPathItemRefsOAS2 tracks all refs in a path item for OAS2.
func (rt *refTracker) trackPathItemRefsOAS2(item *parser.PathItem, pathPattern string) {
	operations := []struct {
		method string
		op     *parser.Operation
	}{
		{"GET", item.Get},
		{"PUT", item.Put},
		{"POST", item.Post},
		{"DELETE", item.Delete},
		{"OPTIONS", item.Options},
		{"HEAD", item.Head},
		{"PATCH", item.Patch},
	}

	for _, o := range operations {
		if o.op != nil {
			id := rt.addOperation(operationRef{
				Method:      o.method,
				Path:        pathPattern,
				OperationID: o.op.OperationID,
			})
			rt.trackOperationRefsOAS2(o.op, operationReferrer(id))
		}
	}

	// Path-level parameters have no method.
	if len(item.Parameters) > 0 {
		pathLevel := rt.addOperation(operationRef{Path: pathPattern})
		for _, param := range item.Parameters {
			if param != nil {
				rt.trackParameterRefs(param, operationReferrer(pathLevel))
			}
		}
	}
}

// trackOperationRefs tracks all refs in an operation for OAS3.
func (rt *refTracker) trackOperationRefs(op *parser.Operation, from referrer) {
	rt.trackCallbackRefs(op, from, nil)
	rt.trackMessageRefs(op, from)
}

// trackMessageRefs tracks the refs in what an operation sends and receives.
func (rt *refTracker) trackMessageRefs(op *parser.Operation, from referrer) {
	for _, param := range op.Parameters {
		if param != nil {
			rt.trackParameterRefs(param, from)
		}
	}

	if op.RequestBody != nil {
		rt.trackRequestBodyRefs(op.RequestBody, from)
	}

	if op.Responses != nil {
		if op.Responses.Default != nil {
			rt.trackResponseRefs(op.Responses.Default, from)
		}
		for _, resp := range op.Responses.Codes {
			if resp != nil {
				rt.trackResponseRefs(resp, from)
			}
		}
	}
}

// trackRequestBodyRefs tracks the refs in a request body. Here and in a response,
// a parameter and a header, what is written beside a $ref is ignored by the
// validator, so it uses nothing.
func (rt *refTracker) trackRequestBodyRefs(body *parser.RequestBody, from referrer) {
	if body.Ref != "" {
		rt.refer(toRequestBody, body.Ref, from)
		return
	}
	rt.trackContentRefs(body.Content, from)
}

// trackCallbackRefs tracks the refs of an operation's callbacks, attributing
// them to from, which holds the operation that declares them. seen
// holds the path items already tracked for it.
func (rt *refTracker) trackCallbackRefs(op *parser.Operation, from referrer, seen map[*parser.PathItem]bool) {
	for _, ref := range op.CallbackRefs {
		if ref != nil {
			rt.refer(toCallback, ref.Ref, from)
		}
	}
	for _, callback := range op.Callbacks {
		if callback == nil {
			continue
		}
		seen = rt.trackCallback(callback, from, seen)
	}
}

// trackCallback tracks the refs of the path items one callback holds. It returns
// seen with those path items added.
func (rt *refTracker) trackCallback(callback *parser.Callback, from referrer, seen map[*parser.PathItem]bool) map[*parser.PathItem]bool {
	for _, item := range *callback {
		if item == nil || seen[item] {
			continue
		}
		if seen == nil {
			seen = make(map[*parser.PathItem]bool)
		}
		seen[item] = true
		rt.trackCallbackPathItemRefs(item, from, seen)
	}
	return seen
}

// trackCallbackPathItemRefs tracks the refs of one path item that has no operation
// entries of its own: one inside a callback, or one under components.pathItems.
func (rt *refTracker) trackCallbackPathItemRefs(item *parser.PathItem, from referrer, seen map[*parser.PathItem]bool) {
	rt.refer(toPathItem, item.Ref, from)
	for _, param := range item.Parameters {
		if param != nil {
			rt.trackParameterRefs(param, from)
		}
	}
	track := func(op *parser.Operation) {
		if op == nil {
			return
		}
		rt.trackCallbackRefs(op, from, seen)
		rt.trackMessageRefs(op, from)
	}
	for _, entry := range pathItemOperations {
		track(entry.get(item))
	}
	for _, op := range item.AdditionalOperations {
		track(op)
	}
}

// trackOperationRefsOAS2 tracks all refs in an operation for OAS2.
func (rt *refTracker) trackOperationRefsOAS2(op *parser.Operation, from referrer) {
	for _, param := range op.Parameters {
		if param != nil {
			rt.trackParameterRefs(param, from)
		}
	}

	if op.Responses != nil {
		if op.Responses.Default != nil {
			rt.trackResponseRefsOAS2(op.Responses.Default, from)
		}
		for _, resp := range op.Responses.Codes {
			if resp != nil {
				rt.trackResponseRefsOAS2(resp, from)
			}
		}
	}
}

// trackResponseRefsOAS2 tracks refs in an OAS 2.0 response, which holds its schema
// directly.
func (rt *refTracker) trackResponseRefsOAS2(resp *parser.Response, from referrer) {
	if resp.Ref != "" {
		rt.refer(toResponse, resp.Ref, from)
		return
	}
	rt.trackSchemaRefs(resp.Schema, from)
}

// trackParameterRefs tracks refs in a parameter. An OAS 2.0 parameter has no
// content.
func (rt *refTracker) trackParameterRefs(param *parser.Parameter, from referrer) {
	if param.Ref != "" {
		rt.refer(toParameter, param.Ref, from)
		return
	}
	rt.trackSchemaRefs(param.Schema, from)
	if rt.oas2 == nil {
		rt.trackContentRefs(param.Content, from)
	}
}

// trackResponseRefs tracks refs in an OAS 3.x response.
func (rt *refTracker) trackResponseRefs(resp *parser.Response, from referrer) {
	if resp.Ref != "" {
		rt.refer(toResponse, resp.Ref, from)
		return
	}
	for _, link := range resp.Links {
		if link != nil {
			rt.refer(toLink, link.Ref, from)
		}
	}
	rt.trackContentRefs(resp.Content, from)
	for _, header := range resp.Headers {
		rt.trackHeaderRefs(header, from)
	}
}

// trackHeaderRefs tracks the refs a header holds.
func (rt *refTracker) trackHeaderRefs(header *parser.Header, from referrer) {
	if header == nil {
		return
	}
	if header.Ref != "" {
		rt.refer(toHeader, header.Ref, from)
		return
	}
	rt.trackSchemaRefs(header.Schema, from)
	rt.trackContentRefs(header.Content, from)
}

// trackContentRefs tracks the schema refs in each media type of a content map,
// encoding headers included.
func (rt *refTracker) trackContentRefs(content map[string]*parser.MediaType, from referrer) {
	for _, mt := range content {
		if mt == nil {
			continue
		}
		rt.trackSchemaRefs(mt.Schema, from)
		rt.trackSchemaRefs(mt.ItemSchema, from)
		for headers := range schemautil.EncodingHeaderMaps(mt) {
			for _, header := range headers {
				rt.trackHeaderRefs(header, from)
			}
		}
	}
}

// trackSchemaRefs records against from each $ref inside schema that is reached
// without passing through another $ref: its own, or one under items,
// properties, additionalProperties, allOf, anyOf, oneOf or not. No other keyword
// is read, and neither are the keywords beside a $ref. OAS 2.0 has no anyOf,
// oneOf or not.
func (rt *refTracker) trackSchemaRefs(schema *parser.Schema, from referrer) {
	if schema == nil {
		return
	}
	if schema.Ref != "" {
		rt.refer(toSchema, schema.Ref, from)
		return
	}

	for _, items := range schemautil.SchemaOrBoolSchemas(schema.Items) {
		rt.trackSchemaRefs(items, from)
	}
	for _, prop := range schema.Properties {
		rt.trackSchemaRefs(prop, from)
	}
	for _, addProps := range schemautil.SchemaOrBoolSchemas(schema.AdditionalProperties) {
		rt.trackSchemaRefs(addProps, from)
	}
	for _, s := range schema.AllOf {
		rt.trackSchemaRefs(s, from)
	}
	if rt.oas2 != nil {
		return
	}
	for _, s := range schema.AnyOf {
		rt.trackSchemaRefs(s, from)
	}
	for _, s := range schema.OneOf {
		rt.trackSchemaRefs(s, from)
	}
	rt.trackSchemaRefs(schema.Not, from)
}

// refer records that from holds ref, a $ref string written where a component of
// this kind goes, adding ref when it is new. Keyed by the reference as written:
// two spellings can normalize alike and still select different components.
func (rt *refTracker) refer(kind refKind, ref string, from referrer) {
	if ref == "" {
		return
	}
	key := refKey{kind, ref}
	id, ok := rt.refIDs[key]
	if !ok {
		if rt.refIDs == nil {
			rt.refIDs = make(map[refKey]int)
		}
		id = len(rt.refs)
		rt.refs = append(rt.refs, heldRef{refKey: key})
		rt.refIDs[key] = id
	}
	target := &rt.refs[id]
	if from.ref >= 0 {
		target.from = appendID(target.from, from.ref)
	} else {
		target.ops = appendID(target.ops, from.op)
	}
}

// expandRef records the components the $ref string with this id names, and the
// $ref strings inside the components it leads into.
func (rt *refTracker) expandRef(id int) {
	kind, ref := rt.refs[id].kind, rt.refs[id].ref
	from := referrer{op: -1, ref: id}
	rt.recordRef(ref, id)

	if rt.oas2 != nil {
		rt.expandRefOAS2(kind, ref, from)
		return
	}
	components := rt.oas3.Components
	if components == nil {
		return
	}
	switch kind {
	case toSchema:
		for _, held := range lookupUsed(rt, components.Schemas, ref, pathutil.RefPrefixSchemas, from) {
			rt.trackSchemaRefs(held.value, from)
		}
	case toParameter:
		for _, held := range lookupUsed(rt, components.Parameters, ref, pathutil.RefPrefixParameters3, from) {
			if held.value != nil {
				rt.trackParameterRefs(held.value, from)
			}
		}
	case toResponse:
		for _, held := range lookupUsed(rt, components.Responses, ref, pathutil.RefPrefixResponses3, from) {
			if held.value != nil {
				rt.trackResponseRefs(held.value, from)
			}
		}
	case toRequestBody:
		for _, held := range lookupUsed(rt, components.RequestBodies, ref, pathutil.RefPrefixRequestBodies, from) {
			if held.value != nil {
				rt.trackRequestBodyRefs(held.value, from)
			}
		}
	case toHeader:
		for _, held := range lookupUsed(rt, components.Headers, ref, pathutil.RefPrefixHeaders, from) {
			rt.trackHeaderRefs(held.value, from)
		}
	case toLink:
		for _, held := range lookupUsed(rt, components.Links, ref, pathutil.RefPrefixLinks, from) {
			if held.value != nil {
				rt.refer(toLink, held.value.Ref, from)
			}
		}
	case toCallback:
		for _, held := range lookupUsed(rt, components.Callbacks, ref, pathutil.RefPrefixCallbacks, from) {
			if held.value != nil {
				rt.trackCallback(held.value, from, nil)
			}
		}
		for _, held := range lookupUsed(rt, components.CallbackRefs, ref, pathutil.RefPrefixCallbacks, from) {
			if held.value != nil {
				rt.refer(toCallback, held.value.Ref, from)
			}
		}
	case toPathItem:
		for _, held := range lookupUsed(rt, components.PathItems, ref, pathutil.RefPrefixPathItems, from) {
			if held.value != nil {
				rt.trackCallbackPathItemRefs(held.value, from, map[*parser.PathItem]bool{held.value: true})
			}
		}
	}
}

// expandRefOAS2 is the part of [refTracker.expandRef] that follows a $ref string
// into the components of an OAS 2.0 document.
func (rt *refTracker) expandRefOAS2(kind refKind, ref string, from referrer) {
	switch kind {
	case toSchema:
		for _, held := range lookupUsed(rt, rt.oas2.Definitions, ref, pathutil.RefPrefixDefinitions, from) {
			rt.trackSchemaRefs(held.value, from)
		}
	case toParameter:
		for _, held := range lookupUsed(rt, rt.oas2.Parameters, ref, pathutil.RefPrefixParameters, from) {
			if held.value != nil {
				rt.trackParameterRefs(held.value, from)
			}
		}
	case toResponse:
		for _, held := range lookupUsed(rt, rt.oas2.Responses, ref, pathutil.RefPrefixResponses, from) {
			if held.value != nil {
				rt.trackResponseRefsOAS2(held.value, from)
			}
		}
	}
}

// lookupUsed returns the entries of a components map that ref leads into, and
// records each of them as used by from: whole, or a value inside it.
func lookupUsed[T any](rt *refTracker, components map[string]T, ref, prefix string, from referrer) []heldComponent[T] {
	held := lookupComponents(components, ref, prefix)
	for _, component := range held {
		entry := normalizeRef(prefix + pathutil.EscapeRefToken(component.name))
		uses := rt.usesOf(entry)
		if entry == normalizeRef(ref) || entry == normalizeDecodedRef(ref) {
			uses.refs = appendID(uses.refs, from.ref)
		} else {
			uses.inside = appendID(uses.inside, from.ref)
		}
	}
	return held
}

// appendID appends id unless it is already the last element. One holder's
// references are mostly recorded together, so this drops most repeats without a
// search. It does not drop all of them: trackPathItemRefs records a path item's
// $ref before its operations and its parameters after them. A repeat costs only
// its slot, since visitOperations visits each id once.
func appendID(ids []int, id int) []int {
	if n := len(ids); n > 0 && ids[n-1] == id {
		return ids
	}
	return append(ids, id)
}

// recordRef records the components a $ref names as used by the $ref string with
// the id by.
//
// A reference spelled with percent-encoding names the component as written when
// there is one, and the component it decodes to otherwise, which is the order
// [pathutil.ResolvePointer] reads it in, so the decoded spelling is recorded
// only when exact does not hold the reference as written.
func (rt *refTracker) recordRef(ref string, by int) {
	normalized := normalizeRef(ref)
	if normalized == "" {
		return
	}
	decoded := normalizeDecodedRef(ref)
	if strings.HasPrefix(ref, "#/") {
		rt.addUse(normalized, by)
		if decoded == "" || decoded == normalized || rt.exact[ref] {
			return
		}
	}
	// A fragment as written that does not open with "/" names nothing as written,
	// and only the decoded spelling is read.
	if decoded != "" {
		rt.addUse(decoded, by)
	}
}

// addUse records the $ref string with the id by as using what is at the normalized
// path.
func (rt *refTracker) addUse(normalized string, by int) {
	uses := rt.usesOf(normalized)
	uses.refs = appendID(uses.refs, by)
}

// usesOf returns the entry for a normalized path, adding one when there is none.
func (rt *refTracker) usesOf(normalized string) *componentUses {
	uses := rt.uses[normalized]
	if uses == nil {
		if rt.uses == nil {
			rt.uses = make(map[string]*componentUses)
		}
		uses = &componentUses{path: normalized}
		rt.uses[normalized] = uses
	}
	return uses
}

// visitAround calls visit for what uses the component the value uses describes is
// inside of, and for what uses each value in between.
//
// Where each of them ends is read from the $ref strings that name the value, since
// a dot in the joined path may be part of a name. Two strings can divide one path
// differently, and every division counts, so the answer does not depend on which
// was read first.
func (rt *refTracker) visitAround(uses *componentUses, visit func(around *componentUses)) {
	if !isReusableComponentPath(uses.path) {
		return
	}
	// Only a path something is recorded at matters, so those are found first, and
	// most values have none.
	var around map[int]string // by length
	for path := range rt.usedPaths().leading(uses.path) {
		if path == uses.path {
			continue
		}
		if around == nil {
			around = make(map[int]string)
		}
		around[len(path)] = path
	}
	if around == nil {
		return
	}
	for _, id := range uses.refs {
		for _, body := range pointerBodies(rt.refs[id].ref) {
			if unescapeRefBody(body) != uses.path {
				continue // the other reading of the reference names this value
			}
			for end := range endsAround(body) {
				if path, ok := around[end]; ok {
					delete(around, end)
					visit(rt.uses[path])
				}
			}
		}
	}
}

// usedPaths returns the index of the keys of uses. Entries are only ever added, so
// the index is out of date when it holds fewer.
func (rt *refTracker) usedPaths() nameIndex {
	if len(rt.used.names) != len(rt.uses) {
		rt.used = indexNames(rt.uses)
	}
	return rt.used
}

// pointerBodies returns what follows "#/" in the readings [refTracker.recordRef]
// gives a $ref: as written, and percent-decoded.
func pointerBodies(ref string) []string {
	var bodies []string
	if body, ok := strings.CutPrefix(ref, "#/"); ok {
		bodies = append(bodies, body)
	}
	if strings.Contains(ref, "%") && pathutil.IsLocalPointerRef(ref) {
		if decoded, err := url.PathUnescape(ref[1:]); err == nil {
			bodies = append(bodies, strings.TrimPrefix(decoded, "/"))
		}
	}
	return bodies
}

// endsAround yields where the component a pointer body leads into ends in the
// body's normalized path, and where each value between it and the one the pointer
// names does.
func endsAround(body string) iter.Seq[int] {
	return func(yield func(int) bool) {
		names := 1 // tokens before the component's own
		if strings.HasPrefix(body, "components/") {
			names = 2
		}
		escapes := 0 // each is one byte shorter in the normalized path
		for i := range len(body) {
			switch body[i] {
			case '~':
				if i+1 < len(body) && (body[i+1] == '0' || body[i+1] == '1') {
					escapes++
				}
			case '/':
				if names--; names < 0 && !yield(i-escapes) {
					return
				}
			}
		}
	}
}

// heldComponent is an entry of a components map a reference leads into.
type heldComponent[T any] struct {
	name  string
	value T
}

// lookupComponents finds the entries of components a reference under prefix leads into,
// the way [pathutil.ResolvePointer] reads it. A reference that spells its prefix
// as written names the entry as written first, and the percent-decoded one
// second. A reference that encodes its prefix is decoded as a whole, so a name
// that holds a literal percent sequence is not preferred over the one it decodes
// to.
//
// A pointer that goes deeper than the entry (a separator, written or produced by
// decoding, ends the entry's name) is a reference into a component, which counts as a
// reference to the entry that holds it, as it does in the joiner. Whether such a
// pointer resolves through the name as written or the decoded one depends on what
// is below the entry, which the tracker does not walk, so both are returned when
// both exist.
func lookupComponents[T any](components map[string]T, ref, prefix string) []heldComponent[T] {
	token, ok := pathutil.CutRefPrefix(ref, prefix)
	if !ok {
		return nil
	}

	var held []heldComponent[T]
	if strings.HasPrefix(ref, prefix) {
		first, _, deeper := strings.Cut(token, "/")
		name := pathutil.UnescapeRefToken(first)
		if value, found := components[name]; found {
			held = append(held, heldComponent[T]{name, value})
			if !deeper {
				return held
			}
		}
	}

	decoded, err := url.PathUnescape(token)
	if err != nil {
		// The decoded reading does not exist, as in the shared reader, so only
		// what the name as written selected stands.
		return held
	}
	first, _, _ := strings.Cut(decoded, "/")
	name := pathutil.UnescapeRefToken(first)
	if value, found := components[name]; found && (len(held) == 0 || held[0].name != name) {
		held = append(held, heldComponent[T]{name, value})
	}
	return held
}

// normalizeRef converts a $ref like "#/components/schemas/User" to
// "components.schemas.User", the form issue paths use.
//
// Each pointer token is unescaped per RFC 6901 so the result matches the issue
// path the validator reports, which carries the component's real name. A
// definition named "pet/summary" is referenced as "#/definitions/pet~1summary"
// but reported at "definitions.pet/summary"; without unescaping, the two never
// match and getComponentOperationContext calls a referenced component unused.
//
// [unescapeRefBody] does that work. This function only decides whether it can be
// skipped.
func normalizeRef(ref string) string {
	body, ok := pathutil.CutRefPrefix(ref, "#/")
	if !ok {
		return "" // External ref, not tracked
	}
	// A ref with no "~" anywhere has no token that can carry an escape sequence,
	// so unescapeRefBody would return every token unchanged and its whole round
	// trip reduces to this single replacement. That is the overwhelming majority
	// of refs, and the general path allocates a token slice and a joined string
	// for each one.
	if !strings.Contains(body, "~") {
		return strings.ReplaceAll(body, "/", ".")
	}
	return unescapeRefBody(body)
}

// normalizeDecodedRef is [normalizeRef] for the reading RFC 6901 section 6 gives a
// fragment: percent-decoded as a whole before it is split into tokens, so an
// encoded name ("P%65t") and encoded separators ("#%2Fcomponents%2F...") reach
// the component they denote. It returns "" when the reference has nothing to
// decode, or is not a local pointer.
func normalizeDecodedRef(ref string) string {
	if !strings.Contains(ref, "%") || !pathutil.IsLocalPointerRef(ref) {
		return ""
	}
	decoded, err := url.PathUnescape(ref[1:])
	if err != nil {
		return ""
	}
	// IsLocalPointerRef guarantees the decoded fragment opens with "/".
	return unescapeRefBody(strings.TrimPrefix(decoded, "/"))
}

// unescapeRefBody converts the body of a local $ref — everything after "#/" — to
// the dotted form, unescaping each pointer token per RFC 6901.
//
// This is the general form, correct for any body including one with no escapes
// at all. [normalizeRef] shortcuts past it when it can prove the result would be
// identical, and the tests assert that equivalence by calling this directly, so
// changing what normalization means here changes it for both paths at once.
//
// Unescaping must happen per token, after splitting on "/" and before joining on
// ".". Unescaping the whole body first would turn a "~1" into a "/" that the
// join then rewrites to ".", silently renaming the component.
func unescapeRefBody(body string) string {
	tokens := strings.Split(body, "/")
	for i, token := range tokens {
		tokens[i] = pathutil.UnescapeRefToken(token)
	}
	return strings.Join(tokens, ".")
}

// componentUsesFor returns what uses the component an issue path falls under, or
// nil when nothing uses it.
//
// The path is matched against the components already known to be used rather
// than split positionally, because a component name may itself contain dots
// ("microsoft.graph.user" is legal and accounts for every name in some real
// specs), so the boundary between the name and the nesting after it cannot be
// recovered from the path alone.
//
// The longest match wins, and a match ends at a dot: that keeps a component named
// "User" from claiming an issue path under "User.Profile" or "UserProfile".
//
// Every key recorded is reached from at least one operation, so no match means
// the walk found no operation using this component, rather than a failure to
// resolve.
func (rt *refTracker) componentUsesFor(issuePath string) *componentUses {
	rt.build()
	path, _, _, ok := rt.usedPaths().cut(issuePath, nil)
	if !ok {
		return nil
	}
	return rt.uses[path]
}

// visitOperations calls visit once for each operation that uses the component
// uses describes: those that hold a $ref string that names it, or that reaches one
// that does through the components in between. An operation that uses all of what
// the value is inside of uses it too.
func (rt *refTracker) visitOperations(uses *componentUses, visit func(op int)) {
	rt.gen++
	// gen wrapped around, so a mark left by an earlier search could equal it.
	if rt.gen == 0 {
		clear(rt.opSeen)
		clear(rt.refSeen)
		rt.gen = 1
	}
	gen := rt.gen
	if len(rt.opSeen) < len(rt.ops) {
		rt.opSeen = append(rt.opSeen, make([]uint32, len(rt.ops)-len(rt.opSeen))...)
	}
	if len(rt.refSeen) < len(rt.refs) {
		rt.refSeen = append(rt.refSeen, make([]uint32, len(rt.refs)-len(rt.refSeen))...)
	}

	reach := func(ops []int) {
		for _, op := range ops {
			if rt.opSeen[op] != gen {
				rt.opSeen[op] = gen
				visit(op)
			}
		}
	}
	stack := rt.stack[:0]
	push := func(refs []int) {
		for _, ref := range refs {
			if rt.refSeen[ref] != gen {
				rt.refSeen[ref] = gen
				stack = append(stack, ref)
			}
		}
	}

	push(uses.refs)
	push(uses.inside)
	rt.visitAround(uses, func(around *componentUses) { push(around.refs) })
	for len(stack) > 0 {
		ref := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		reach(rt.refs[ref].ops)
		push(rt.refs[ref].from)
	}
	rt.stack = stack[:0]
}

// operationsUsing returns how many operations use the component an issue path
// falls under, and the one a message names, which is the lowest by
// [compareOperations]. count is 0 when nothing uses it.
func (rt *refTracker) operationsUsing(issuePath string) (count int, lowest operationRef) {
	uses := rt.componentUsesFor(issuePath)
	if uses == nil {
		return 0, operationRef{}
	}
	if !uses.counted {
		n, low := 0, -1
		rt.visitOperations(uses, func(op int) {
			n++
			if low < 0 || compareOperations(rt.ops[op], rt.ops[low]) < 0 {
				low = op
			}
		})
		uses.counted, uses.count, uses.lowest = true, n, low
	}
	return uses.count, rt.ops[uses.lowest]
}

// getOperationContext builds an OperationContext for a given issue path.
// Returns nil if no operation context applies.
func (rt *refTracker) getOperationContext(issuePath string, doc any) *issues.OperationContext {
	// Check if this is under paths.*
	if strings.HasPrefix(issuePath, "paths.") {
		return rt.getPathOrWebhookOperationContext(issuePath, "paths.", false, doc)
	}

	// Check if this is under webhooks.* (OAS 3.1+)
	if strings.HasPrefix(issuePath, "webhooks.") {
		return rt.getPathOrWebhookOperationContext(issuePath, "webhooks.", true, doc)
	}

	// Check if this is a reusable component
	if isReusableComponentPath(issuePath) {
		return rt.getComponentOperationContext(issuePath)
	}

	return nil
}

// getPathOrWebhookOperationContext extracts operation context from a paths.* or webhooks.* issue path.
// The prefix parameter specifies which prefix to strip ("paths." or "webhooks.").
// The isWebhook parameter indicates whether this is a webhook (affects operationId lookup and context).
func (rt *refTracker) getPathOrWebhookOperationContext(issuePath, prefix string, isWebhook bool, doc any) *issues.OperationContext {
	// Parse: paths./users/{id}.get.parameters[0] -> path=/users/{id}, method=get
	// Parse: webhooks.orderCreated.post.requestBody -> path=orderCreated, method=post
	// The path or webhook name is read against the document's own keys, since a
	// name may hold dots ("/v1.0/users", "order.created").
	name := strings.TrimPrefix(issuePath, prefix)
	names := rt.itemNames(doc, isWebhook)
	// A reading that lands on an operation wins over one that does not, then the
	// longer key wins: a path "/v2/users.get" must not take the operation GET of
	// "/v2/users" away from an issue under it.
	pathOrName, remainder, hasRemainder, found := names.cut(name, func(key, rest string) bool {
		_, op := rt.methodAt(doc, key, isWebhook, rest)
		return op != nil
	})
	if !found {
		pathOrName, remainder, hasRemainder, found = names.cut(name, nil)
	}
	if !found {
		// The document holds no such name: read up to the first dot.
		pathOrName, remainder, hasRemainder = strings.Cut(name, ".")
	}
	if !hasRemainder {
		// Just the path/webhook name itself, no method
		return &issues.OperationContext{Path: pathOrName, IsWebhook: isWebhook}
	}

	method, op := rt.methodAt(doc, pathOrName, isWebhook, remainder)
	if method == "" {
		// Path-level (e.g., paths./users.parameters, webhooks.orderCreated.parameters)
		return &issues.OperationContext{Path: pathOrName, IsWebhook: isWebhook}
	}

	var operationID string
	if op != nil {
		operationID = op.OperationID
	}

	return &issues.OperationContext{
		Method:      method,
		Path:        pathOrName,
		OperationID: operationID,
		IsWebhook:   isWebhook,
	}
}

// getComponentOperationContext builds context for a reusable component.
func (rt *refTracker) getComponentOperationContext(issuePath string) *issues.OperationContext {
	// The issue path may point inside a component: "components.schemas.User"
	// for the component itself, "components.schemas.User.properties.id" for a
	// problem nested within it. The lookup resolves it to whichever component
	// owns it.
	count, first := rt.operationsUsing(issuePath)
	if count == 0 {
		// Unused component
		return &issues.OperationContext{
			IsReusableComponent: true,
			AdditionalRefs:      -1,
		}
	}

	return &issues.OperationContext{
		Method:              first.Method,
		Path:                first.Path,
		OperationID:         first.OperationID,
		IsReusableComponent: true,
		IsWebhook:           first.IsWebhook,
		AdditionalRefs:      count - 1,
	}
}

// compareOperations orders operations so that the lowest is the one a message
// about a shared component names: paths before webhooks, then path, then method,
// then a standard operation before a custom one spelled the same. A path item's
// entry with no method counts as standard, so it comes before a custom method
// keyed by the empty string.
func compareOperations(a, b operationRef) int {
	if a.IsWebhook != b.IsWebhook {
		if b.IsWebhook {
			return -1
		}
		return 1
	}
	if c := cmp.Or(strings.Compare(a.Path, b.Path), strings.Compare(a.Method, b.Method)); c != 0 {
		return c
	}
	if a.Custom != b.Custom {
		if b.Custom {
			return -1
		}
		return 1
	}
	return 0
}

// isReusableComponentPath returns true if the path is under a reusable component section.
//
// components.mediaTypes is left out: the parser reads no $ref on a Media Type
// Object, so which operations use one cannot be known.
func isReusableComponentPath(path string) bool {
	prefixes := []string{
		"components.schemas.",
		"components.responses.",
		"components.parameters.",
		"components.requestBodies.",
		"components.headers.",
		"components.securitySchemes.",
		"components.links.",
		"components.callbacks.",
		"components.pathItems.",
		"definitions.",
		"parameters.",
		"responses.",
	}
	for _, prefix := range prefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// parseMethod converts a lowercase method string to uppercase, or returns "" if not a valid method.
func parseMethod(s string) string {
	methods := map[string]string{
		"get":     "GET",
		"put":     "PUT",
		"post":    "POST",
		"delete":  "DELETE",
		"options": "OPTIONS",
		"head":    "HEAD",
		"patch":   "PATCH",
		"trace":   "TRACE",
		"query":   "QUERY",
	}
	return methods[s]
}

// pathItemFor returns the path item the document holds under key: a webhook
// when isWebhook, a path otherwise. held reports whether the document has the
// key at all, since an entry may be nil. Webhooks exist only in OAS 3.1+.
func pathItemFor(doc any, key string, isWebhook bool) (item *parser.PathItem, held bool) {
	switch d := doc.(type) {
	case *parser.OAS3Document:
		if isWebhook {
			item, held = d.Webhooks[key]
		} else {
			item, held = d.Paths[key]
		}
	case *parser.OAS2Document:
		if !isWebhook {
			item, held = d.Paths[key]
		}
	}
	return item, held
}

// methodAt returns the method rest begins with and its operation: a standard one
// from the path item, or a custom OAS 3.2 one from additionalOperations. A custom
// method may be spelled like a standard one and may hold no operation, so its
// operation is never looked up as the standard one's. The method is "" when rest
// begins with neither.
func (rt *refTracker) methodAt(doc any, pathOrName string, isWebhook bool, rest string) (method string, op *parser.Operation) {
	if method = parseMethod(strings.SplitN(rest, ".", 2)[0]); method != "" {
		if item, _ := pathItemFor(doc, pathOrName, isWebhook); item != nil {
			op = operationFor(item, method)
		}
		return method, op
	}
	return rt.customMethodAt(doc, pathOrName, isWebhook, rest)
}

// itemNames returns the index of the names doc holds path items under: its webhooks
// when isWebhook, its paths otherwise.
func (rt *refTracker) itemNames(doc any, isWebhook bool) nameIndex {
	var items map[string]*parser.PathItem
	switch d := doc.(type) {
	case *parser.OAS3Document:
		items = d.Paths
		if isWebhook {
			items = d.Webhooks
		}
	case *parser.OAS2Document:
		if !isWebhook {
			items = d.Paths
		}
	}
	if len(items) == 0 {
		return nameIndex{}
	}
	byDoc := &rt.pathNames
	if isWebhook {
		byDoc = &rt.webhookNames
	}
	names, ok := (*byDoc)[doc]
	if !ok {
		names = indexNames(items)
		if *byDoc == nil {
			*byDoc = make(map[any]nameIndex)
		}
		(*byDoc)[doc] = names
	}
	return names
}

// customMethodAt returns the custom OAS 3.2 method that rest begins with, and its
// operation, when rest is "additionalOperations." followed by a method the path
// item holds. It returns "" and nil when it is not. The method is read against
// the item's own keys, not up to the next dot, since a method name may hold one.
func (rt *refTracker) customMethodAt(doc any, pathOrName string, isWebhook bool, rest string) (string, *parser.Operation) {
	item, _ := pathItemFor(doc, pathOrName, isWebhook)
	after, ok := strings.CutPrefix(rest, "additionalOperations.")
	if item == nil || !ok {
		return "", nil
	}
	names, ok := rt.methodNames[item]
	if !ok {
		names = indexNames(item.AdditionalOperations)
		if rt.methodNames == nil {
			rt.methodNames = make(map[*parser.PathItem]nameIndex)
		}
		rt.methodNames[item] = names
	}
	method, _, _, found := names.cut(after, nil)
	if !found {
		return "", nil
	}
	return method, item.AdditionalOperations[method]
}

// operationFor returns the item's operation for an upper case standard method,
// or nil.
func operationFor(item *parser.PathItem, method string) *parser.Operation {
	switch method {
	case "GET":
		return item.Get
	case "PUT":
		return item.Put
	case "POST":
		return item.Post
	case "DELETE":
		return item.Delete
	case "OPTIONS":
		return item.Options
	case "HEAD":
		return item.Head
	case "PATCH":
		return item.Patch
	case "TRACE":
		return item.Trace
	case "QUERY":
		return item.Query
	}
	return nil
}
