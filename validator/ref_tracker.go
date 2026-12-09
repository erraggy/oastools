package validator

import (
	"cmp"
	"net/url"
	"slices"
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

// refTracker tracks which operations reference which components.
type refTracker struct {
	// componentToOps maps normalized component paths to the operations that reference them.
	// e.g., "components.schemas.User" → [{Method: "GET", Path: "/users", OperationID: "getUser"}, ...]
	componentToOps map[string][]operationRef

	// exact holds the canonical reference of every component, once the document
	// it was built from is known. Nil means none is known.
	exact map[string]bool
	// aliases holds the percent-decoded spelling of each reference that has one,
	// until the lookup settles which of the two the reference names.
	aliases []aliasRef
}

// aliasRef is a reference whose percent-decoded spelling may name another
// component than the spelling as written.
type aliasRef struct {
	ref     string
	decoded string
	op      operationRef
}

// newRefTracker creates an empty reference tracker.
func newRefTracker() *refTracker {
	return &refTracker{
		componentToOps: make(map[string][]operationRef),
	}
}

// buildRefTrackerOAS3 builds a reference tracker for an OAS 3.x document.
func buildRefTrackerOAS3(doc *parser.OAS3Document) *refTracker {
	rt := newRefTracker()
	if doc == nil {
		return rt
	}

	// Track refs from paths
	for pathPattern, pathItem := range doc.Paths {
		if pathItem == nil {
			continue
		}
		rt.trackPathItemRefs(pathItem, pathPattern, false, doc.Components)
	}

	// Track refs from webhooks (OAS 3.1+)
	for name, pathItem := range doc.Webhooks {
		if pathItem == nil {
			continue
		}
		rt.trackPathItemRefs(pathItem, name, true, doc.Components)
	}

	return rt
}

// buildRefTrackerOAS2 builds a reference tracker for an OAS 2.0 document.
func buildRefTrackerOAS2(doc *parser.OAS2Document) *refTracker {
	rt := newRefTracker()
	if doc == nil {
		return rt
	}

	// Track refs from paths
	for pathPattern, pathItem := range doc.Paths {
		if pathItem == nil {
			continue
		}
		rt.trackPathItemRefsOAS2(pathItem, pathPattern, doc.Definitions)
	}

	return rt
}

// trackPathItemRefs tracks all refs in a path item for OAS3.
func (rt *refTracker) trackPathItemRefs(item *parser.PathItem, pathPattern string, isWebhook bool, components *parser.Components) {
	// A $ref to a path item has no method of its own.
	rt.addRef(item.Ref, operationRef{Path: pathPattern, IsWebhook: isWebhook})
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
			opRef := operationRef{
				Method:      o.method,
				Path:        pathPattern,
				OperationID: o.op.OperationID,
				IsWebhook:   isWebhook,
			}
			rt.trackOperationRefs(o.op, opRef, components)
		}
	}

	// The OAS 3.2 custom methods, named as the document spells them. The order they
	// are visited in does not matter: lowestOperation picks the one a message names.
	for method, op := range item.AdditionalOperations {
		if op != nil {
			opRef := operationRef{
				Method:      method,
				Path:        pathPattern,
				OperationID: op.OperationID,
				IsWebhook:   isWebhook,
				Custom:      true,
			}
			rt.trackOperationRefs(op, opRef, components)
		}
	}

	// Path-level parameters (tracked without method)
	for _, param := range item.Parameters {
		if param != nil {
			opRef := operationRef{Path: pathPattern, IsWebhook: isWebhook}
			rt.trackParameterRefs(param, opRef, components)
		}
	}
}

// trackPathItemRefsOAS2 tracks all refs in a path item for OAS2.
func (rt *refTracker) trackPathItemRefsOAS2(item *parser.PathItem, pathPattern string, definitions map[string]*parser.Schema) {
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
			opRef := operationRef{
				Method:      o.method,
				Path:        pathPattern,
				OperationID: o.op.OperationID,
			}
			rt.trackOperationRefsOAS2(o.op, opRef, definitions)
		}
	}

	// Path-level parameters
	for _, param := range item.Parameters {
		if param != nil {
			opRef := operationRef{Path: pathPattern}
			rt.trackParameterRefsOAS2(param, opRef, definitions)
		}
	}
}

// trackOperationRefs tracks all refs in an operation for OAS3.
func (rt *refTracker) trackOperationRefs(op *parser.Operation, opRef operationRef, components *parser.Components) {
	rt.trackCallbackRefs(op, opRef, components, nil)
	rt.trackMessageRefs(op, opRef, components)
}

// trackMessageRefs tracks the refs in what an operation sends and receives.
func (rt *refTracker) trackMessageRefs(op *parser.Operation, opRef operationRef, components *parser.Components) {
	visited := make(map[string]bool)

	// Track parameter refs
	for _, param := range op.Parameters {
		if param != nil {
			rt.trackParameterRefs(param, opRef, components)
		}
	}

	// Track request body refs
	if op.RequestBody != nil {
		rt.trackRequestBodyRefs(op.RequestBody, opRef, components, visited)
	}

	// Track response refs
	if op.Responses != nil {
		if op.Responses.Default != nil {
			rt.trackResponseRefs(op.Responses.Default, opRef, components, visited)
		}
		for _, resp := range op.Responses.Codes {
			if resp != nil {
				rt.trackResponseRefs(resp, opRef, components, visited)
			}
		}
	}
}

// trackCallbackRefs tracks the refs of an operation's callbacks, attributing
// them to opRef, the operation under paths or webhooks that declares them. seen
// holds the path items already tracked for it.
func (rt *refTracker) trackCallbackRefs(op *parser.Operation, opRef operationRef, components *parser.Components, seen map[*parser.PathItem]bool) {
	for _, ref := range op.CallbackRefs {
		if ref != nil {
			rt.addRef(ref.Ref, opRef)
		}
	}
	for _, callback := range op.Callbacks {
		if callback == nil {
			continue
		}
		for _, item := range *callback {
			if item == nil || seen[item] {
				continue
			}
			if seen == nil {
				seen = make(map[*parser.PathItem]bool)
			}
			seen[item] = true
			rt.trackCallbackPathItemRefs(item, opRef, components, seen)
		}
	}
}

// trackCallbackPathItemRefs tracks the refs of one path item inside a callback.
func (rt *refTracker) trackCallbackPathItemRefs(item *parser.PathItem, opRef operationRef, components *parser.Components, seen map[*parser.PathItem]bool) {
	rt.addRef(item.Ref, opRef)
	for _, param := range item.Parameters {
		if param != nil {
			rt.trackParameterRefs(param, opRef, components)
		}
	}
	track := func(op *parser.Operation) {
		if op == nil {
			return
		}
		rt.trackCallbackRefs(op, opRef, components, seen)
		rt.trackMessageRefs(op, opRef, components)
	}
	for _, entry := range pathItemOperations {
		track(entry.get(item))
	}
	for _, op := range item.AdditionalOperations {
		track(op)
	}
}

// trackOperationRefsOAS2 tracks all refs in an operation for OAS2.
func (rt *refTracker) trackOperationRefsOAS2(op *parser.Operation, opRef operationRef, definitions map[string]*parser.Schema) {
	visited := make(map[string]bool)

	// Track parameter refs
	for _, param := range op.Parameters {
		if param != nil {
			rt.trackParameterRefsOAS2(param, opRef, definitions)
		}
	}

	// Track response refs
	if op.Responses != nil {
		if op.Responses.Default != nil {
			rt.trackResponseRefsOAS2(op.Responses.Default, opRef, definitions, visited)
		}
		for _, resp := range op.Responses.Codes {
			if resp != nil {
				rt.trackResponseRefsOAS2(resp, opRef, definitions, visited)
			}
		}
	}
}

// trackParameterRefs tracks refs in a parameter.
func (rt *refTracker) trackParameterRefs(param *parser.Parameter, opRef operationRef, components *parser.Components) {
	if param.Ref != "" {
		rt.addRef(param.Ref, opRef)
	}
	if param.Schema != nil {
		rt.trackSchemaRefs(param.Schema, opRef, components, make(map[string]bool))
	}
	if len(param.Content) > 0 {
		rt.trackContentRefs(param.Content, opRef, components, make(map[string]bool))
	}
}

// trackParameterRefsOAS2 tracks refs in an OAS2 parameter.
func (rt *refTracker) trackParameterRefsOAS2(param *parser.Parameter, opRef operationRef, definitions map[string]*parser.Schema) {
	if param.Ref != "" {
		rt.addRef(param.Ref, opRef)
	}
	if param.Schema != nil {
		rt.trackSchemaRefsOAS2(param.Schema, opRef, definitions, make(map[string]bool))
	}
}

// trackRequestBodyRefs tracks refs in a request body.
func (rt *refTracker) trackRequestBodyRefs(rb *parser.RequestBody, opRef operationRef, components *parser.Components, visited map[string]bool) {
	if rb.Ref != "" {
		rt.addRef(rb.Ref, opRef)
	}
	rt.trackContentRefs(rb.Content, opRef, components, visited)
}

// trackResponseRefs tracks refs in a response.
func (rt *refTracker) trackResponseRefs(resp *parser.Response, opRef operationRef, components *parser.Components, visited map[string]bool) {
	if resp.Ref != "" {
		rt.addRef(resp.Ref, opRef)
	}
	for _, link := range resp.Links {
		if link != nil {
			rt.addRef(link.Ref, opRef)
		}
	}
	rt.trackContentRefs(resp.Content, opRef, components, visited)
	for _, header := range resp.Headers {
		rt.trackHeaderRefs(header, opRef, components, visited)
	}
}

// trackHeaderRefs tracks the schema refs a header holds.
func (rt *refTracker) trackHeaderRefs(header *parser.Header, opRef operationRef, components *parser.Components, visited map[string]bool) {
	if header == nil {
		return
	}
	rt.addRef(header.Ref, opRef)
	if header.Schema != nil {
		rt.trackSchemaRefs(header.Schema, opRef, components, visited)
	}
	rt.trackContentRefs(header.Content, opRef, components, visited)
}

// trackContentRefs tracks the schema refs in each media type of a content map,
// encoding headers included.
func (rt *refTracker) trackContentRefs(content map[string]*parser.MediaType, opRef operationRef, components *parser.Components, visited map[string]bool) {
	for _, mt := range content {
		if mt == nil {
			continue
		}
		if mt.Schema != nil {
			rt.trackSchemaRefs(mt.Schema, opRef, components, visited)
		}
		if mt.ItemSchema != nil {
			rt.trackSchemaRefs(mt.ItemSchema, opRef, components, visited)
		}
		for _, headers := range schemautil.EncodingHeaders(mt, "", schemautil.DottedMember) {
			for _, header := range headers {
				rt.trackHeaderRefs(header, opRef, components, visited)
			}
		}
	}
}

// trackResponseRefsOAS2 tracks refs in an OAS2 response.
func (rt *refTracker) trackResponseRefsOAS2(resp *parser.Response, opRef operationRef, definitions map[string]*parser.Schema, visited map[string]bool) {
	if resp.Ref != "" {
		rt.addRef(resp.Ref, opRef)
	}
	if resp.Schema != nil {
		rt.trackSchemaRefsOAS2(resp.Schema, opRef, definitions, visited)
	}
}

// trackSchemaRefs tracks refs in a schema, following transitive refs.
func (rt *refTracker) trackSchemaRefs(schema *parser.Schema, opRef operationRef, components *parser.Components, visited map[string]bool) {
	if schema == nil {
		return
	}

	// Handle $ref
	if schema.Ref != "" {
		// Keyed by the reference as written: two spellings can normalize alike
		// and still select different schemas.
		if visited[schema.Ref] {
			return // Avoid infinite loops
		}
		visited[schema.Ref] = true

		rt.addRef(schema.Ref, opRef)

		// Follow the ref to track transitive dependencies
		if components != nil {
			for _, held := range lookupSchemas(components.Schemas, schema.Ref, pathutil.RefPrefixSchemas) {
				rt.addComponentRef(normalizeRef(pathutil.SchemaRef(held.name)), opRef)
				rt.trackSchemaRefs(held.schema, opRef, components, visited)
			}
		}
		return
	}

	// Track nested schemas
	for _, items := range schemautil.SchemaOrBoolSchemas(schema.Items) {
		rt.trackSchemaRefs(items, opRef, components, visited)
	}
	for _, prop := range schema.Properties {
		rt.trackSchemaRefs(prop, opRef, components, visited)
	}
	for _, addProps := range schemautil.SchemaOrBoolSchemas(schema.AdditionalProperties) {
		rt.trackSchemaRefs(addProps, opRef, components, visited)
	}
	for _, s := range schema.AllOf {
		rt.trackSchemaRefs(s, opRef, components, visited)
	}
	for _, s := range schema.AnyOf {
		rt.trackSchemaRefs(s, opRef, components, visited)
	}
	for _, s := range schema.OneOf {
		rt.trackSchemaRefs(s, opRef, components, visited)
	}
	if schema.Not != nil {
		rt.trackSchemaRefs(schema.Not, opRef, components, visited)
	}
}

// heldSchema is an entry of a schemas map a reference leads into.
type heldSchema struct {
	name   string
	schema *parser.Schema
}

// lookupSchemas finds the entries of schemas a reference under prefix leads into,
// the way [pathutil.ResolvePointer] reads it. A reference that spells its prefix
// as written names the entry as written first, and the percent-decoded one
// second. A reference that encodes its prefix is decoded as a whole, so a name
// that holds a literal percent sequence is not preferred over the one it decodes
// to.
//
// A pointer that goes deeper than the entry (a separator, written or produced by
// decoding, ends the entry's name) is a reference into a schema, which counts as a
// reference to the entry that holds it, as it does in the joiner. Whether such a
// pointer resolves through the name as written or the decoded one depends on what
// is below the entry, which the tracker does not walk, so both are returned when
// both exist.
func lookupSchemas(schemas map[string]*parser.Schema, ref, prefix string) []heldSchema {
	token, ok := pathutil.CutRefPrefix(ref, prefix)
	if !ok {
		return nil
	}

	var held []heldSchema
	if strings.HasPrefix(ref, prefix) {
		first, _, deeper := strings.Cut(token, "/")
		name := pathutil.UnescapeRefToken(first)
		if schema, found := schemas[name]; found {
			held = append(held, heldSchema{name, schema})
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
	if schema, found := schemas[name]; found && (len(held) == 0 || held[0].name != name) {
		held = append(held, heldSchema{name, schema})
	}
	return held
}

// trackSchemaRefsOAS2 tracks refs in an OAS2 schema.
func (rt *refTracker) trackSchemaRefsOAS2(schema *parser.Schema, opRef operationRef, definitions map[string]*parser.Schema, visited map[string]bool) {
	if schema == nil {
		return
	}

	if schema.Ref != "" {
		if visited[schema.Ref] {
			return
		}
		visited[schema.Ref] = true

		rt.addRef(schema.Ref, opRef)

		// Follow the ref
		for _, held := range lookupSchemas(definitions, schema.Ref, pathutil.RefPrefixDefinitions) {
			rt.addComponentRef(normalizeRef(pathutil.DefinitionRef(held.name)), opRef)
			rt.trackSchemaRefsOAS2(held.schema, opRef, definitions, visited)
		}
		return
	}

	// Track nested schemas
	for _, items := range schemautil.SchemaOrBoolSchemas(schema.Items) {
		rt.trackSchemaRefsOAS2(items, opRef, definitions, visited)
	}
	for _, prop := range schema.Properties {
		rt.trackSchemaRefsOAS2(prop, opRef, definitions, visited)
	}
	for _, addProps := range schemautil.SchemaOrBoolSchemas(schema.AdditionalProperties) {
		rt.trackSchemaRefsOAS2(addProps, opRef, definitions, visited)
	}
	for _, s := range schema.AllOf {
		rt.trackSchemaRefsOAS2(s, opRef, definitions, visited)
	}
}

// addRef adds a reference mapping from a $ref to an operation.
//
// A reference spelled with percent-encoding names the component as written when
// there is one, and the component it decodes to otherwise, which is the order
// [pathutil.ResolvePointer] reads it in. The decoded spelling is held back until
// a lookup, when the document's components are known.
func (rt *refTracker) addRef(ref string, opRef operationRef) {
	normalized := normalizeRef(ref)
	if normalized == "" {
		return
	}
	decoded := normalizeDecodedRef(ref)
	if !strings.HasPrefix(ref, "#/") {
		// The fragment as written does not open with "/", so it names nothing as
		// written, and only the decoded spelling is read.
		if decoded != "" {
			rt.addComponentRef(decoded, opRef)
		}
		return
	}
	rt.addComponentRef(normalized, opRef)
	if decoded != "" && decoded != normalized {
		rt.aliases = append(rt.aliases, aliasRef{ref: ref, decoded: decoded, op: opRef})
	}
}

// settleAliases records each held decoded spelling whose reference, as written,
// names no component.
func (rt *refTracker) settleAliases() {
	for _, alias := range rt.aliases {
		if !rt.exact[alias.ref] {
			rt.addComponentRef(alias.decoded, alias.op)
		}
	}
	rt.aliases = nil
}

func (rt *refTracker) addComponentRef(normalized string, opRef operationRef) {
	// Check if this operation is already recorded for this component
	existing := rt.componentToOps[normalized]
	for _, op := range existing {
		if op.Method == opRef.Method && op.Path == opRef.Path && op.IsWebhook == opRef.IsWebhook && op.Custom == opRef.Custom {
			return // Already tracked
		}
	}

	rt.componentToOps[normalized] = append(existing, opRef)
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

// getOperationsForComponent returns the operations that reference the component
// an issue path falls under, or nil when nothing references it.
//
// The path is matched against the components already known to reference
// something rather than split positionally, because a component name may itself
// contain dots — "microsoft.graph.user" is legal and accounts for every name in
// some real specs — so the boundary between the name and the nesting after it
// cannot be recovered from the path alone.
//
// Trying successively shorter prefixes yields the longest match first in one map
// lookup per dot. Longest-first matters beyond dotted names: it keeps a
// component named "User" from claiming an issue path under "UserProfile".
//
// No match means no operation references this component, which is exactly what
// componentToOps records, so returning nil here is the right answer rather than
// a failure to resolve.
func (rt *refTracker) getOperationsForComponent(issuePath string) []operationRef {
	if len(rt.aliases) > 0 {
		rt.settleAliases()
	}
	for path := issuePath; path != ""; {
		if ops, ok := rt.componentToOps[path]; ok {
			return ops
		}
		i := strings.LastIndex(path, ".")
		if i < 0 {
			break
		}
		path = path[:i]
	}
	return nil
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
	holds := func(key string) bool {
		_, held := pathItemFor(doc, key, isWebhook)
		return held
	}
	// A reading that lands on an operation wins over one that does not, then the
	// longer key wins: a path "/v2/users.get" must not take the operation GET of
	// "/v2/users" away from an issue under it.
	pathOrName, remainder, hasRemainder, found := cutKey(name, func(key, rest string) bool {
		if !holds(key) {
			return false
		}
		return operationAt(doc, key, isWebhook, rest) != nil
	})
	if !found {
		pathOrName, remainder, hasRemainder, found = cutKey(name, func(key, _ string) bool { return holds(key) })
	}
	if !found {
		// The document holds no such name: read up to the first dot.
		pathOrName, remainder, hasRemainder = strings.Cut(name, ".")
	}
	if !hasRemainder {
		// Just the path/webhook name itself, no method
		return &issues.OperationContext{Path: pathOrName, IsWebhook: isWebhook}
	}

	method, op := methodAt(doc, pathOrName, isWebhook, remainder)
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
	// The issue path may point inside a component — "components.schemas.User"
	// for the component itself, "components.schemas.User.properties.id" for a
	// problem nested within it — so the lookup resolves it to whichever
	// component owns it.
	ops := rt.getOperationsForComponent(issuePath)
	if len(ops) == 0 {
		// Unused component
		return &issues.OperationContext{
			IsReusableComponent: true,
			AdditionalRefs:      -1,
		}
	}

	first := lowestOperation(ops)
	return &issues.OperationContext{
		Method:              first.Method,
		Path:                first.Path,
		OperationID:         first.OperationID,
		IsReusableComponent: true,
		IsWebhook:           first.IsWebhook,
		AdditionalRefs:      len(ops) - 1,
	}
}

// lowestOperation picks the operation that names a shared component in a
// message. The tracker records operations in the order it ranges the document's
// maps, so the first one recorded differs between runs; the lowest by paths
// before webhooks, then path, then method does not. ops must not be empty.
func lowestOperation(ops []operationRef) operationRef {
	return slices.MinFunc(ops, func(a, b operationRef) int {
		if a.IsWebhook != b.IsWebhook {
			if b.IsWebhook {
				return -1
			}
			return 1
		}
		// A standard operation and a custom one can share a path and a method name.
		// MinFunc keeps the first of equals, and trackPathItemRefs records the
		// standard operations first.
		return cmp.Or(strings.Compare(a.Path, b.Path), strings.Compare(a.Method, b.Method))
	})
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

// operationAt returns the operation rest begins with under the path item held at
// pathOrName, or nil when rest begins with no method that has an operation.
func operationAt(doc any, pathOrName string, isWebhook bool, rest string) *parser.Operation {
	_, op := methodAt(doc, pathOrName, isWebhook, rest)
	return op
}

// methodAt returns the method rest begins with and its operation: a standard one
// from the path item, or a custom OAS 3.2 one from additionalOperations. A custom
// method may be spelled like a standard one and may hold no operation, so its
// operation is never looked up as the standard one's. The method is "" when rest
// begins with neither.
func methodAt(doc any, pathOrName string, isWebhook bool, rest string) (method string, op *parser.Operation) {
	if method = parseMethod(strings.SplitN(rest, ".", 2)[0]); method != "" {
		if item, _ := pathItemFor(doc, pathOrName, isWebhook); item != nil {
			op = operationFor(item, method)
		}
		return method, op
	}
	return customMethodAt(doc, pathOrName, isWebhook, rest)
}

// cutKey reads the key a dot-joined path begins with, since a key may hold dots
// and the path alone cannot say where it ends. It tries each leading run of s
// that ends at a dot or at the end of s, longest first, and returns the first one
// accept takes, with what follows its dot (more is false when nothing does). A
// longest-first order keeps a path "/v1" from claiming an issue under "/v1.0".
// ok is false when accept takes none.
func cutKey(s string, accept func(key, rest string) bool) (key, rest string, more, ok bool) {
	for end := len(s); end > 0; {
		if end == len(s) {
			if accept(s, "") {
				return s, "", false, true
			}
		} else if accept(s[:end], s[end+1:]) {
			return s[:end], s[end+1:], true, true
		}
		end = strings.LastIndex(s[:end], ".")
	}
	return "", "", false, false
}

// customMethodAt returns the custom OAS 3.2 method that rest begins with, and its
// operation, when rest is "additionalOperations." followed by a method the path
// item holds. It returns "" and nil when it is not. The method is read against
// the item's own keys, not up to the next dot, since a method name may hold one.
func customMethodAt(doc any, pathOrName string, isWebhook bool, rest string) (string, *parser.Operation) {
	item, _ := pathItemFor(doc, pathOrName, isWebhook)
	after, ok := strings.CutPrefix(rest, "additionalOperations.")
	if item == nil || !ok {
		return "", nil
	}
	method, _, _, found := cutKey(after, func(key, _ string) bool {
		_, held := item.AdditionalOperations[key]
		return held
	})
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
