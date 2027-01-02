// This file implements shared pruning logic for removing orphaned content
// from OpenAPI documents. These helpers are version-agnostic and used by
// both OAS 2.0 and OAS 3.x implementations.

package fixer

import (
	"container/heap"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// collectPolymorphicSchemaRefs collects refs from a schema-or-bool field, plus the
// raw map form that [schemautil.SchemaOrBoolSchemas] does not cover.
func collectPolymorphicSchemaRefs(refs *[]string, field any, names *refNames) {
	if field == nil {
		return
	}
	for _, s := range schemautil.SchemaOrBoolSchemas(field) {
		collectSchemaRefsRecursive(refs, s, names)
	}
	if mapField, ok := field.(map[string]any); ok {
		collectRefsFromMap(refs, mapField, names)
	}
}

// buildReferencedSchemaSet builds the transitive closure of referenced schemas.
// Starting from refs collected by RefCollector, it follows schema-to-schema references
// to ensure schemas that are indirectly referenced are not pruned.
//
// Example: If operation refs A, and A refs B, and B refs C, all three are "referenced".
//
// A schema that inherits through allOf from a referenced one with a discriminator is
// referenced too, by its name: see [subtypeIndex].
//
// collector comes from [newPassCollector].
func buildReferencedSchemaSet(collector *RefCollector, schemas map[string]*parser.Schema, accessor parser.DocumentAccessor) map[string]bool {
	referenced := make(map[string]bool)
	queue := make([]string, 0)

	reader := newRefNames(accessor.SchemaRefPrefix())

	reference := func(name string) {
		if _, exists := schemas[name]; exists && !referenced[name] {
			referenced[name] = true
			queue = append(queue, name)
		}
	}

	// 1. Get directly referenced schemas from collector. names is reused across
	// refs so the candidate spellings cost no allocation after the first ref.
	var names []string
	for ref := range collector.RefsByType[RefTypeSchema] {
		// exclude refs whose origins are all local to this schema pool
		// see: Issue #474
		if !collector.outsidePool[ref] {
			continue
		}
		names = reader.append(names[:0], ref)
		for _, name := range names {
			reference(name)
		}
	}

	subtypes := newSubtypeIndex(schemas, reader)

	// 2. Process transitive references (BFS)
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]

		schema := schemas[name]
		if schema == nil {
			continue
		}

		// Find refs in this schema
		schemaRefs := reader.collect(schema)
		for _, refName := range schemaRefs {
			reference(refName)
		}
		if declaresDiscriminator(schema) {
			subtypes.each(name, reference)
		}
	}

	return referenced
}

// subtypeIndex finds the schemas a discriminator can select without naming them: those
// that list the schema declaring it in their allOf, and those that list one of these. The
// value a payload carries is then the name of such a schema, so nothing in the document
// has to refer to it.
// https://spec.openapis.org/oas/v3.1.1.html#discriminator-object
type subtypeIndex struct {
	// children holds, by the name of a schema, those that list it in their allOf.
	children map[string][]string
	// walked holds the schemas whose children were given already.
	walked map[string]bool
}

// newSubtypeIndex indexes schemas, or nothing where none of them has a discriminator.
func newSubtypeIndex(schemas map[string]*parser.Schema, names *refNames) *subtypeIndex {
	index := &subtypeIndex{}
	hasDiscriminator := false
	for _, schema := range schemas {
		if hasDiscriminator = declaresDiscriminator(schema); hasDiscriminator {
			break
		}
	}
	if !hasDiscriminator {
		return index
	}

	index.children = make(map[string][]string)
	index.walked = make(map[string]bool)
	for child, schema := range schemas {
		forEachAllOfPart(schema, func(part *parser.Schema) bool {
			for _, parent := range names.append(nil, part.Ref) {
				index.children[parent] = append(index.children[parent], child)
			}
			return true
		})
	}
	return index
}

// each calls visit for every schema that inherits from the schema name, at any depth,
// that no earlier call gave.
func (x *subtypeIndex) each(name string, visit func(name string)) {
	pending := []string{name}
	for len(pending) > 0 {
		last := len(pending) - 1
		parent := pending[last]
		pending = pending[:last]
		if x.walked[parent] {
			continue
		}
		x.walked[parent] = true
		for _, child := range x.children[parent] {
			visit(child)
			pending = append(pending, child)
		}
	}
}

// declaresDiscriminator reports whether schema has a discriminator, its own or one in a
// schema written out in its allOf.
func declaresDiscriminator(schema *parser.Schema) bool {
	found := schema != nil && schema.Discriminator != nil
	if !found {
		forEachAllOfPart(schema, func(part *parser.Schema) bool {
			found = part.Discriminator != nil
			return !found
		})
	}
	return found
}

// forEachAllOfPart calls visit for each entry of the allOf of schema, and of an allOf
// written out inside one, until visit returns false.
func forEachAllOfPart(schema *parser.Schema, visit func(part *parser.Schema) bool) {
	if schema == nil || len(schema.AllOf) == 0 {
		return
	}
	visited := map[*parser.Schema]bool{schema: true}
	pending := slices.Clone(schema.AllOf)
	for len(pending) > 0 {
		last := len(pending) - 1
		part := pending[last]
		pending = pending[:last]
		if part == nil || visited[part] {
			continue
		}
		visited[part] = true
		if !visit(part) {
			return
		}
		pending = append(pending, part.AllOf...)
	}
}

// appendNameSpellings appends to dst every schema name a reference token could
// denote, most-faithful spelling first.
//
// More than one candidate is needed because generators disagree about how to
// escape a name, and a wrong guess makes pruning delete a schema that is in
// fact referenced. Escaping is reversed so the name matches the key it was
// built from: without it, a schema named "pet/summary" is referenced as
// "#/definitions/pet~1summary" and the recovered name never matches the schemas
// map. But one reversal is not enough either — generators mix the conventions,
// so "#/definitions/Paged%5Bpkg/store.Pet%5D" percent-encodes the brackets and
// leaves the slashes raw, and RFC 6901 unescaping alone recovers a name no key
// matches.
//
// Returning candidates rather than picking one keeps both readings alive: a
// schema genuinely named "Foo%20Bar" is matched by the undecoded spelling, and
// a mixed-encoding ref by the decoded one. Every caller looks each name up in
// the schemas map before acting, so a candidate that names nothing costs a
// lookup and no more.
//
// Appending to dst rather than returning a fresh slice keeps the common case
// allocation-free: this runs for every $ref in the document, and almost all of
// them are unencoded and yield a single name.
func appendNameSpellings(dst []string, name string) []string {
	start := len(dst)
	dst = append(dst, name)

	// Without an escape sequence every spelling of the name is the same string.
	if !strings.ContainsAny(name, "%~") {
		return dst
	}

	for _, candidate := range [2]string{pathutil.UnescapeRefToken(name), pathutil.DecodeRefToken(name)} {
		if !slices.Contains(dst[start:], candidate) {
			dst = append(dst, candidate)
		}
	}
	return dst
}

// refNames reads the schema names references denote, for one pruning pass.
type refNames struct {
	// prefix is "#/definitions/" for OAS 2.0 or "#/components/schemas/" for
	// OAS 3.x.
	prefix string

	// decoded holds the names of each reference whose names had to be made by
	// undoing an escape. One reference can be written at many places for the
	// cost of one, as a YAML alias does, so its names are made once.
	decoded map[string][]string

	// bare holds the spellings of each discriminator mapping value that is a
	// name with an escape in it, for the same reason.
	bare map[string][]string

	// visited holds the schemas the pass has collected from, those written as
	// a map included. What they refer to is known, so none is read again, for
	// another schema that holds it either.
	visited visited
}

func newRefNames(prefix string) *refNames {
	return &refNames{prefix: prefix}
}

// append appends to dst every schema name a reference could denote. It appends
// nothing for a ref that does not name a local schema.
//
// A reference whose pointer goes on past a name is a use of the schema it leads
// into, so the name before each cut [cutWritten] and [cutDecoded] make is
// appended after the whole of what follows the prefix, each in the spellings
// [appendNameSpellings] gives. Every plausible reading of a literal prefix is
// kept: a name too many costs the callers a lookup, and a name too few deletes
// a schema that is in use. An encoded prefix has only one reading.
func (r *refNames) append(dst []string, ref string) []string {
	// Shares [pathutil.CutRefPrefix] with splitSchemaRef so a ref whose pointer
	// separators are percent-encoded is recognized identically by pruning and by
	// rewriting. Recognizing it in only one of the two is what made a rename leave
	// such a ref dangling while its target survived the prune.
	rest, found := pathutil.CutRefPrefix(ref, r.prefix)
	if !found {
		return dst
	}
	// With no escape every name is a part of the reference itself: all of
	// rest, and what stands before its first "/".
	if strings.HasPrefix(ref, r.prefix) && strings.IndexByte(rest, '%') < 0 && strings.IndexByte(rest, '~') < 0 {
		dst = append(dst, rest)
		if written, deeper := cutWritten(rest); deeper != "" {
			dst = append(dst, written)
		}
		return dst
	}
	names, known := r.decoded[ref]
	if !known {
		if strings.HasPrefix(ref, r.prefix) {
			names = appendRefNames(nil, rest)
		} else if name, _, ok := decodedPrefixName(rest); ok {
			// Only the decoded reading can reach this component map.
			names = []string{name}
		}
		if r.decoded == nil {
			r.decoded = make(map[string][]string)
		}
		r.decoded[ref] = names
	}
	return append(dst, names...)
}

// appendRefNames appends the names of every reading of rest, which is what a
// reference holds after its prefix.
func appendRefNames(dst []string, rest string) []string {
	dst = appendNameSpellings(dst, rest)
	written, deeper := cutWritten(rest)
	if deeper == "" {
		// With no "/" the decoded cut is the only one there can be.
		if decoded, deeper := cutDecoded(rest); deeper != "" {
			dst = appendNameSpellings(dst, decoded)
		}
		return dst
	}
	dst = appendNameSpellings(dst, written)
	if decoded, _ := cutDecoded(written); len(decoded) != len(written) {
		dst = appendNameSpellings(dst, decoded)
	}
	return dst
}

// collectSchemaRefs extracts all schema reference names from a schema.
// This is used to find transitive references (schemas referencing other schemas).
// prefix should be "#/definitions/" for OAS 2.0 or "#/components/schemas/" for OAS 3.x
func collectSchemaRefs(schema *parser.Schema, prefix string) []string {
	return newRefNames(prefix).collect(schema)
}

// collect is [collectSchemaRefs] for a reader that is used for a whole pass: it
// leaves out what it has returned for a schema held at two places.
func (r *refNames) collect(schema *parser.Schema) []string {
	refs := make([]string, 0, 32)
	collectSchemaRefsRecursive(&refs, schema, r)
	return refs
}

// appendOptionalSchemaRefs appends refs from an optional schema field if non-nil.
// This helper reduces duplication in collectSchemaRefsRecursive.
func appendOptionalSchemaRefs(refs *[]string, s *parser.Schema, names *refNames) {
	if s != nil {
		collectSchemaRefsRecursive(refs, s, names)
	}
}

// collectSchemaRefsRecursive is the internal implementation with circular reference protection.
// It appends found refs to the pre-allocated slice pointed to by refs.
func collectSchemaRefsRecursive(refs *[]string, schema *parser.Schema, names *refNames) {
	if schema == nil || !names.visited.first(schema) {
		return
	}

	// Direct schema ref
	*refs = names.append(*refs, schema.Ref)

	// Properties
	for _, propSchema := range schema.Properties {
		collectSchemaRefsRecursive(refs, propSchema, names)
	}

	// Schema-or-bool fields
	collectPolymorphicSchemaRefs(refs, schema.AdditionalProperties, names)
	collectPolymorphicSchemaRefs(refs, schema.Items, names)
	collectPolymorphicSchemaRefs(refs, schema.AdditionalItems, names)

	// Schema composition
	for _, s := range schema.AllOf {
		collectSchemaRefsRecursive(refs, s, names)
	}
	for _, s := range schema.AnyOf {
		collectSchemaRefsRecursive(refs, s, names)
	}
	for _, s := range schema.OneOf {
		collectSchemaRefsRecursive(refs, s, names)
	}
	appendOptionalSchemaRefs(refs, schema.Not, names)

	// OAS 3.1+ / JSON Schema Draft 2020-12 fields
	for _, s := range schema.PrefixItems {
		collectSchemaRefsRecursive(refs, s, names)
	}
	appendOptionalSchemaRefs(refs, schema.Contains, names)
	appendOptionalSchemaRefs(refs, schema.PropertyNames, names)
	for _, depSchema := range schema.DependentSchemas {
		collectSchemaRefsRecursive(refs, depSchema, names)
	}

	// JSON Schema 2020-12 unevaluated keywords, also schema-or-bool
	collectPolymorphicSchemaRefs(refs, schema.UnevaluatedProperties, names)
	collectPolymorphicSchemaRefs(refs, schema.UnevaluatedItems, names)

	// JSON Schema 2020-12 content keywords
	appendOptionalSchemaRefs(refs, schema.ContentSchema, names)

	// Conditional schemas (OAS 3.1+)
	appendOptionalSchemaRefs(refs, schema.If, names)
	appendOptionalSchemaRefs(refs, schema.Then, names)
	appendOptionalSchemaRefs(refs, schema.Else, names)

	// $defs (OAS 3.1+)
	for _, defSchema := range schema.Defs {
		collectSchemaRefsRecursive(refs, defSchema, names)
	}

	// Pattern properties
	for _, propSchema := range schema.PatternProperties {
		collectSchemaRefsRecursive(refs, propSchema, names)
	}

	// Discriminator mapping values are references
	if schema.Discriminator != nil {
		for _, mappingRef := range schema.Discriminator.Mapping {
			*refs = appendDiscriminatorTargetNames(*refs, mappingRef, names)
		}
		// defaultMapping (OAS 3.2+) keeps its target alive exactly as a mapping
		// value does; omitting it would let pruning delete the fallback schema.
		*refs = appendDiscriminatorTargetNames(*refs, schema.Discriminator.DefaultMapping, names)
	}
}

// appendDiscriminatorTargetNames appends the schema names a discriminator mapping
// or defaultMapping value could denote.
//
// A discriminator names its target in either of two spellings — a full pointer
// ("#/components/schemas/Dog") or a bare schema name ("Dog") — and the spec calls
// the second one out explicitly: "The behavior of a `mapping` value or
// `defaultMapping` value that is both a valid schema name and a valid relative URI
// reference is implementation-defined, but it is RECOMMENDED that it be treated as
// a schema name."
//
// [refNames.append] alone only recognizes the pointer spelling, because it also
// serves real $ref values where a bare name must not match. Used on its own here
// it made pruning delete a schema referenced only by a bare mapping value, which
// is a legal document losing content. The bare value is appended as a candidate,
// in each spelling [appendNameSpellings] gives, rather than resolved: every
// caller looks each name up in the schemas map before acting, so a value that
// names no schema costs a lookup and no more —
// the same contract [refNames.append] documents for its own candidates.
func appendDiscriminatorTargetNames(dst []string, value string, names *refNames) []string {
	if value == "" {
		return dst
	}
	dst = names.append(dst, value)

	// A pointer spelling was already expanded above, so only a bare name is left
	// to add. "#" is the only reliable marker of a pointer: a bare schema name may
	// legitimately contain "/", and this repo's own generic-name fixer produces
	// exactly that shape, e.g. "Dog[example.com/pkg.Breed]". Excluding "/" here
	// made pruning delete schemas referenced only by such a name.
	if strings.Contains(value, "#") {
		return dst
	}
	// Two searches for one byte each, and not one for either, which reads a long
	// value a byte at a time at every place it is written.
	if strings.IndexByte(value, '%') < 0 && strings.IndexByte(value, '~') < 0 {
		if !slices.Contains(dst, value) {
			dst = append(dst, value)
		}
		return dst
	}
	// A rename follows a bare value to the schema it decodes to where none is
	// called what it spells (see [lookupSchemaRef]), so that schema is kept too.
	spellings, known := names.bare[value]
	if !known {
		spellings = appendNameSpellings(nil, value)
		if names.bare == nil {
			names.bare = make(map[string][]string)
		}
		names.bare[value] = spellings
	}
	return append(dst, spellings...)
}

// isPathItemEmpty returns true if the path item has no operations defined.
// A path with only parameters but no HTTP methods is considered empty.
// A path with a $ref is NOT considered empty.
func isPathItemEmpty(pathItem *parser.PathItem, version parser.OASVersion) bool {
	if pathItem == nil {
		return true
	}

	// A path with a $ref is not empty - it references another path item
	if pathItem.Ref != "" {
		return false
	}

	// Check all HTTP methods available in all versions
	if pathItem.Get != nil ||
		pathItem.Put != nil ||
		pathItem.Post != nil ||
		pathItem.Delete != nil ||
		pathItem.Options != nil ||
		pathItem.Head != nil ||
		pathItem.Patch != nil {
		return false
	}

	// TRACE method is OAS 3.0+
	if version >= parser.OASVersion300 && pathItem.Trace != nil {
		return false
	}

	// QUERY method is OAS 3.2+
	if version >= parser.OASVersion320 && pathItem.Query != nil {
		return false
	}

	// AdditionalOperations (custom HTTP methods) are OAS 3.2+
	if version >= parser.OASVersion320 && len(pathItem.AdditionalOperations) > 0 {
		return false
	}

	return true
}

// pruneEmptyPaths removes path items that have no operations defined.
// This is a shared implementation used by both OAS 2.0 and OAS 3.x. held is the
// document's field, which is given a map of its own before a path is removed
// (see ownMap).
func (f *Fixer) pruneEmptyPaths(held *parser.Paths, result *FixResult, version parser.OASVersion) {
	paths := *held
	if paths == nil {
		return
	}

	// Sorted so that the fixes are recorded in one order.
	own := false
	for _, pathKey := range maputil.SortedKeys(paths) {
		pathItem := paths[pathKey]
		if isPathItemEmpty(pathItem, version) {
			if !own {
				paths, own = ownMap(held), true
			}
			delete(paths, pathKey)
			f.addFix(result, func() Fix {
				return Fix{
					Type:        FixTypePrunedEmptyPath,
					Path:        fmt.Sprintf("paths.%s", pathKey),
					Description: fmt.Sprintf("removed empty path item '%s' with no operations", stringutil.QuotedPath(pathKey)),
					Before:      pathItem,
					After:       nil,
				}
			})
		}
	}
}

// schemaNamer gives schemas their new names, one after another.
type schemaNamer struct {
	schemas map[string]*parser.Schema
	// renames holds the new name of every schema renamed so far.
	renames map[string]string
	// claimed holds the new names given so far. See [isNameAvailable] for why
	// that set is separate from renames.
	claimed map[string]bool
	// nextSuffix holds, for a wanted name that was taken, the first number not
	// tried after it yet.
	nextSuffix map[string]int
	// freed holds, for a wanted name, the numbers below nextSuffix whose name
	// became available after the search had passed it.
	freed map[string]*intHeap
}

func newSchemaNamer(schemas map[string]*parser.Schema, count int) *schemaNamer {
	return &schemaNamer{
		schemas:    schemas,
		renames:    make(map[string]string, count),
		claimed:    make(map[string]bool, count),
		nextSuffix: make(map[string]int),
		freed:      make(map[string]*intHeap),
	}
}

// rename gives the schema oldName the name wanted, or when that is taken the
// name with the lowest number from 2 on that is not.
func (n *schemaNamer) rename(oldName, wanted string) string {
	newName := n.firstAvailable(wanted)
	n.renames[oldName] = newName
	n.claimed[newName] = true
	n.free(oldName)
	return newName
}

// firstAvailable returns the first name that is available of wanted, wanted2,
// wanted3 and so on.
//
// Starting over at 2 for each of n schemas that all reduce to one name would
// cost n*n/2 attempts, so a search goes on from where the last one for the same
// name ended. A name it passed can be available again only because its schema
// has been renamed since, and [schemaNamer.free] noted those. Each noted number
// is tried once: it is then given, or was claimed and stays so.
func (n *schemaNamer) firstAvailable(wanted string) string {
	if isNameAvailable(wanted, n.schemas, n.renames, n.claimed) {
		return wanted
	}
	if freed := n.freed[wanted]; freed != nil {
		for freed.Len() > 0 {
			candidate := wanted + strconv.Itoa(heap.Pop(freed).(int))
			if !n.claimed[candidate] {
				return candidate
			}
		}
	}
	for i := max(2, n.nextSuffix[wanted]); ; i++ {
		candidate := wanted + strconv.Itoa(i)
		if isNameAvailable(candidate, n.schemas, n.renames, n.claimed) {
			n.nextSuffix[wanted] = i + 1
			return candidate
		}
	}
}

// free notes that the name of a schema just renamed is available again, for
// every wanted name whose search has passed it. A name ending in several digits
// can be more than one name with a number: "R12" is "R1" with 2 and "R" with 12.
func (n *schemaNamer) free(name string) {
	digits := lastDigits(name)
	for i := len(digits) - 1; i >= 0; i-- {
		if digits[i] == '0' {
			continue // no search writes a number with a zero in front
		}
		number, err := strconv.Atoi(digits[i:])
		if err != nil {
			return // more than an int holds
		}
		wanted := name[:len(name)-len(digits)+i]
		if number < 2 || number >= n.nextSuffix[wanted] {
			continue
		}
		freed := n.freed[wanted]
		if freed == nil {
			freed = new(intHeap)
			n.freed[wanted] = freed
		}
		heap.Push(freed, number)
	}
}

// maxNumberDigits is more digits than any number a search gets to has.
const maxNumberDigits = 18

// lastDigits returns the digits name ends in, or the last maxNumberDigits of
// them: the author of a document chooses how many there are, and
// [schemaNamer.free] reads them again for each one.
func lastDigits(name string) string {
	start := len(name)
	for start > 0 && len(name)-start < maxNumberDigits && '0' <= name[start-1] && name[start-1] <= '9' {
		start--
	}
	return name[start:]
}

// intHeap is a [heap.Interface] with the lowest number first.
type intHeap []int

func (h intHeap) Len() int           { return len(h) }
func (h intHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h intHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }

// Push is for [heap.Push] alone.
func (h *intHeap) Push(number any) { *h = append(*h, number.(int)) }

// Pop is for [heap.Pop] alone.
func (h *intHeap) Pop() any {
	last := len(*h) - 1
	number := (*h)[last]
	*h = (*h)[:last]
	return number
}

// isNameAvailable checks if a name is available for use.
// A name is available if:
//  1. No earlier rename has already claimed it, AND
//  2. It doesn't exist in schemas, OR it exists but is being renamed away
//     (in pendingRenames as a key)
//
// The claimed check is what stops two schemas from being renamed to the same
// thing. Distinct names can transform to one result — "Resp[a/b.Pet]" and
// "Resp[a.b.Pet]" both reduce to "RespOfa.b.Pet" — and the second rename would
// otherwise be handed a name the first already took, so applying them in turn
// overwrites one schema with the other and silently drops it.
//
// claimed is a set rather than a scan of pendingRenames' values because this
// runs once per candidate name: deriving it here would make assigning n names
// quadratic, which is measurable on the code-first specs that produce hundreds
// of generic schemas at once.
func isNameAvailable(
	name string,
	schemas map[string]*parser.Schema,
	pendingRenames map[string]string,
	claimed map[string]bool,
) bool {
	if claimed[name] {
		return false
	}

	// If the name doesn't exist in schemas, it's available
	if _, exists := schemas[name]; !exists {
		return true
	}

	// If the name exists but is being renamed to something else, it's available
	if pendingRenames != nil {
		if _, beingRenamed := pendingRenames[name]; beingRenamed {
			return true
		}
	}

	return false
}

// isComponentsEmpty returns true if all component fields are nil or empty.
// This is used to determine if the entire components object should be removed.
// Specification extensions (x-* fields in Extra) are also checked to preserve
// any custom extensions that users may have added to the components object.
func isComponentsEmpty(comp *parser.Components) bool {
	if comp == nil {
		return true
	}
	return len(comp.Schemas) == 0 &&
		len(comp.Responses) == 0 &&
		len(comp.Parameters) == 0 &&
		len(comp.Examples) == 0 &&
		len(comp.RequestBodies) == 0 &&
		len(comp.Headers) == 0 &&
		len(comp.SecuritySchemes) == 0 &&
		len(comp.Links) == 0 &&
		len(comp.Callbacks) == 0 &&
		len(comp.CallbackRefs) == 0 &&
		len(comp.PathItems) == 0 &&
		len(comp.MediaTypes) == 0 &&
		len(comp.Extra) == 0
}

// collectRefsFromMap extracts schema references from a raw map[string]any, which a
// schema-or-bool field may hold in a document built in Go. It reads the keywords
// [RefCollector] reads, and defaultMapping. A map is read once, since one may hold itself.
func collectRefsFromMap(refs *[]string, m map[string]any, names *refNames) {
	if !names.visited.first(mapAsObject(m)) {
		return
	}

	if refStr, ok := m["$ref"].(string); ok {
		*refs = names.append(*refs, refStr)
	}
	collect := func(value any) {
		if schema, ok := value.(map[string]any); ok {
			collectRefsFromMap(refs, schema, names)
		}
	}
	for _, key := range []string{
		"items", "additionalProperties", "additionalItems", "unevaluatedProperties", "unevaluatedItems",
		"contentSchema", "not", "if", "then", "else", "contains", "propertyNames",
	} {
		collect(m[key])
	}
	for _, key := range []string{"allOf", "anyOf", "oneOf", "prefixItems"} {
		if list, ok := m[key].([]any); ok {
			for _, item := range list {
				collect(item)
			}
		}
	}
	for _, key := range []string{"properties", "patternProperties", "dependentSchemas", "$defs"} {
		if schemas, ok := m[key].(map[string]any); ok {
			for _, schema := range schemas {
				collect(schema)
			}
		}
	}
	if disc, ok := m["discriminator"].(map[string]any); ok {
		if mapping, ok := disc["mapping"].(map[string]any); ok {
			for _, target := range mapping {
				if name, ok := target.(string); ok {
					*refs = appendDiscriminatorTargetNames(*refs, name, names)
				}
			}
		}
		if name, ok := disc["defaultMapping"].(string); ok {
			*refs = appendDiscriminatorTargetNames(*refs, name, names)
		}
	}
}
