// Package schemarefs walks the references a schema makes to component schemas,
// and answers which component names a document keeps distinct.
//
// It exists so joiner and builder read the same answer from the same walk. A
// second walk of its own would be a second list of subschema keywords to keep
// current, and one that missed a keyword would report a reference that is
// there as absent.
package schemarefs

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/walker"
)

// SchemaName returns the component schema a $ref names, or "" when the
// reference points elsewhere.
func SchemaName(ref string) string {
	if ref == "" {
		return ""
	}

	// OAS 3.x: #/components/schemas/Name
	if name, found := strings.CutPrefix(ref, "#/components/schemas/"); found {
		return firstToken(name)
	}

	// OAS 2.0: #/definitions/Name
	if name, found := strings.CutPrefix(ref, "#/definitions/"); found {
		return firstToken(name)
	}

	return ""
}

// firstToken returns the component token of a reference suffix, dropping any
// pointer into the component that follows it.
//
// A reference can name a place inside a schema, as
// `#/definitions/Origin/properties/postcode` does, and it is the component it
// enters that a caller cares about. RFC 6901 escapes a literal "/" in a name
// as "~1", so an unescaped "/" here is always a separator and never part of
// the name.
func firstToken(suffix string) string {
	token, _, _ := strings.Cut(suffix, "/")
	return token
}

// EachRef calls visit for every reference to a component schema within schema,
// with the name it refers to. It does not say where in schema the reference
// sits, which no caller asks: written out for each subschema, a long property
// name above many of them costs its length every time.
func EachRef(schema *parser.Schema, visit func(name string)) {
	eachSchema(schema, func(s *parser.Schema) {
		if name := SchemaName(s.Ref); name != "" {
			visit(name)
		}
	})
}

// eachSchema calls visit for schema and every subschema within it, under each
// keyword that can hold one.
func eachSchema(schema *parser.Schema, visit func(*parser.Schema)) {
	if schema == nil {
		return
	}

	visit(schema)

	// Check properties
	for _, propSchema := range schema.Properties {
		if propSchema != nil {
			eachSchema(propSchema, visit)
		}
	}

	// Check items
	for _, itemsSchema := range schemautil.SchemaOrBoolSchemas(schema.Items) {
		eachSchema(itemsSchema, visit)
	}

	// Check additionalProperties
	for _, addProps := range schemautil.SchemaOrBoolSchemas(schema.AdditionalProperties) {
		eachSchema(addProps, visit)
	}

	// Check composition keywords
	for _, s := range schema.AllOf {
		if s != nil {
			eachSchema(s, visit)
		}
	}
	for _, s := range schema.AnyOf {
		if s != nil {
			eachSchema(s, visit)
		}
	}
	for _, s := range schema.OneOf {
		if s != nil {
			eachSchema(s, visit)
		}
	}
	if schema.Not != nil {
		eachSchema(schema.Not, visit)
	}

	// Check patternProperties
	for _, patternSchema := range schema.PatternProperties {
		if patternSchema != nil {
			eachSchema(patternSchema, visit)
		}
	}

	// Check prefixItems (JSON Schema 2020-12)
	for _, s := range schema.PrefixItems {
		if s != nil {
			eachSchema(s, visit)
		}
	}

	// Check additionalItems
	for _, addItems := range schemautil.SchemaOrBoolSchemas(schema.AdditionalItems) {
		eachSchema(addItems, visit)
	}

	// Check contains
	if schema.Contains != nil {
		eachSchema(schema.Contains, visit)
	}

	// Check propertyNames
	if schema.PropertyNames != nil {
		eachSchema(schema.PropertyNames, visit)
	}

	// Check dependentSchemas
	for _, depSchema := range schema.DependentSchemas {
		if depSchema != nil {
			eachSchema(depSchema, visit)
		}
	}

	// Check conditional schemas (if/then/else)
	if schema.If != nil {
		eachSchema(schema.If, visit)
	}
	if schema.Then != nil {
		eachSchema(schema.Then, visit)
	}
	if schema.Else != nil {
		eachSchema(schema.Else, visit)
	}

	// Check contentSchema
	if schema.ContentSchema != nil {
		eachSchema(schema.ContentSchema, visit)
	}

	// Check $defs
	for _, defSchema := range schema.Defs {
		if defSchema != nil {
			eachSchema(defSchema, visit)
		}
	}

	// Check unevaluatedProperties
	for _, unevProps := range schemautil.SchemaOrBoolSchemas(schema.UnevaluatedProperties) {
		eachSchema(unevProps, visit)
	}

	// Check unevaluatedItems
	for _, unevItems := range schemautil.SchemaOrBoolSchemas(schema.UnevaluatedItems) {
		eachSchema(unevItems, visit)
	}
}

// Distinct records which schema trees reference each component
// schema name.
//
// Deduplication merges schemas that compare equal, and a name is not part of
// that comparison. So when two names describe the same shape, their names are
// the only thing left separating them, and a schema that references both is
// relying on exactly that:
//
//	Shipment:
//	  shippedFrom: {$ref: OriginAddress}
//	  shippedTo:   {$ref: DestinationAddress}
//
// Both addresses are a street and a city, so they compare equal and a merge
// rewrites one reference to the other's name. The result resolves and
// validates, and says a shipment's origin is its destination (#501).
//
// The unit is the whole tree, not one schema's own properties. Two references
// are held apart however deeply either is nested, and alternatives under
// oneOf are held apart as well, though only one of them is ever present. A
// tree naming two shapes is treating them as two things wherever they sit, and
// where the two readings differ, leaving the names alone keeps the document
// saying what its author wrote.
//
// A discriminator relies on names the same way without a $ref to show for it.
// The schemas its mapping names are counted as references of the tree holding
// it, and the schemas that extend its holder with allOf, whose names are the
// values it takes, are held apart from one another (#897).
//
// joiner's Example_deduplicationDistinctNames shows both sides of this from a
// caller's point of view: the pair held apart, and a pair still consolidated.
type Distinct struct {
	// trees maps a component schema name to the trees that reference it, and
	// to the family of discriminators that choose it through allOf. Trees are
	// numbered by the order they were walked in; the number is an identity and
	// means nothing else. A family is named by familyPrefix and one of its holders.
	trees map[string]map[string]struct{}
}

// Split partitions a group of equivalent schema names so no part holds two
// names that one schema tree references. Each part is then free to collapse to
// a single name.
//
// OriginAddress, DestinationAddress and BillingAddress all describe the same
// address shape, so they compare equal and arrive as one group. Shipment
// references the first two, and nothing references BillingAddress:
//
//	{BillingAddress, DestinationAddress}  nothing holds these two apart
//	{OriginAddress}                       Shipment references it alongside
//	                                      DestinationAddress
//
// Names are taken in sorted order, which is why DestinationAddress is the one
// keeping BillingAddress company rather than OriginAddress: the parts must not
// depend on the order the deduplicator happened to hash the names in.
//
// A part remembers every tree its members are referenced by, not just its
// first member's, because a name can be free to join one member and still
// clash with another.
func (d *Distinct) Split(group []string) [][]string {
	var parts [][]string
	var partTrees []map[string]struct{}

	for _, name := range slices.Sorted(slices.Values(group)) {
		trees := d.trees[name]
		placed := false
		for i, held := range partTrees {
			if intersects(trees, held) {
				continue
			}
			parts[i] = append(parts[i], name)
			maps.Copy(held, trees)
			placed = true
			break
		}
		if !placed {
			parts = append(parts, []string{name})
			held := make(map[string]struct{}, len(trees))
			maps.Copy(held, trees)
			partTrees = append(partTrees, held)
		}
	}
	return parts
}

// intersects reports whether two tree sets share a member, scanning the smaller
// of the two.
func intersects(left, right map[string]struct{}) bool {
	if len(left) > len(right) {
		left, right = right, left
	}
	for tree := range left {
		if _, ok := right[tree]; ok {
			return true
		}
	}
	return false
}

// ComponentSchemaNames returns the keys of a document's component schema map,
// which is the set a reference token has to be resolved against.
func ComponentSchemaNames(doc any) map[string]struct{} {
	schemas := componentSchemas(doc)
	keys := make(map[string]struct{}, len(schemas))
	for name := range schemas {
		keys[name] = struct{}{}
	}
	return keys
}

// componentSchemas returns a document's component schema map.
func componentSchemas(doc any) map[string]*parser.Schema {
	// A typed nil reaches here ahead of the walk that reports it, so the nil
	// checks are this function's own to make.
	switch typed := doc.(type) {
	case *parser.OAS2Document:
		if typed != nil {
			return typed.Definitions
		}
	case *parser.OAS3Document:
		if typed != nil && typed.Components != nil {
			return typed.Components.Schemas
		}
	}
	return nil
}

// ResolveName maps a reference token to the component key it denotes.
//
// A name legal in OAS 2.0 can need escaping to be written in a reference:
// `addr/Origin` is a legal definition name, and a reference to it reads
// `#/definitions/addr~1Origin`. Counted under the token, it would never meet
// the key deduplication compares, and the two schemas a parent distinguishes
// would merge.
//
// Exact first, decoded second, because decoding is lossy: a component
// genuinely named `Foo%20Bar` decodes to `Foo Bar` and stops matching itself.
// A token matching no key is returned as it is, and simply names no group.
func ResolveName(token string, keys map[string]struct{}) string {
	if _, ok := keys[token]; ok {
		return token
	}
	if decoded := pathutil.DecodeRefToken(token); decoded != token {
		if _, ok := keys[decoded]; ok {
			return decoded
		}
	}
	return token
}

// Collect records the component schema names that each
// schema tree in doc references.
//
// A tree is a schema with no schema above it, so the names it references are
// the union of all its subschemas'. That makes checking trees the same as
// checking every schema object, and it treats a tree an operation declares
// inline like a named component: deduplication consolidates references wherever
// they sit, whether by rewriting them or by aliasing the folded name, so an
// unnamed parent loses the distinction just as a named one does.
//
// The per-tree walk reads every keyword a subschema can hide under, as EachRef
// does. A schema a discriminator's mapping names is one the tree references,
// though the mapping holds a string and not a $ref.
func Collect(doc any) (*Distinct, error) {
	return CollectAliased(doc, nil)
}

// CollectAliased is Collect for a document whose references can still name
// schemas an earlier deduplication folded away. aliases maps each such name to
// the name it was folded into, and a reference to it counts as a reference to
// that name. An alias doc's components declare is a schema of its own and is
// not followed.
func CollectAliased(doc any, aliases map[string]string) (*Distinct, error) {
	// Deduplication is handed the component map's own keys, so a reference has
	// to be resolved to one of those before it can be counted against them. An
	// alias is a key too, so an escaped reference to one resolves to it.
	keys := ComponentSchemaNames(doc)
	var follow map[string]string
	for alias, target := range aliases {
		if _, declared := keys[alias]; declared {
			continue
		}
		if follow == nil {
			follow = make(map[string]string, len(aliases))
		}
		follow[alias] = target
		keys[alias] = struct{}{}
	}

	d := &Distinct{trees: make(map[string]map[string]struct{})}
	resolve := func(token string) string {
		name := ResolveName(token, keys)
		if target, ok := follow[name]; ok {
			return target
		}
		return name
	}

	trees := 0
	err := walker.Walk(&parser.ParseResult{Document: doc},
		walker.WithLazyPaths(),
		walker.WithSchemaHandler(func(_ *walker.WalkContext, schema *parser.Schema) walker.Action {
			// Every schema reaching this handler is a tree root, because
			// SkipChildren stops the walk from descending into subschemas.
			tree := strconv.Itoa(trees)
			eachSchema(schema, func(s *parser.Schema) {
				if name := SchemaName(s.Ref); name != "" {
					d.hold(resolve(name), tree)
				}
				eachMapped(s.Discriminator, keys, func(token string) {
					d.hold(resolve(token), tree)
				})
			})
			trees++
			return walker.SkipChildren
		}))
	if err != nil {
		return nil, err
	}

	d.holdFamilies(componentSchemas(doc), resolve)
	return d, nil
}

// hold records that holder keeps name apart from the other names it holds.
func (d *Distinct) hold(name, holder string) {
	holders := d.trees[name]
	if holders == nil {
		holders = make(map[string]struct{}, 1)
		d.trees[name] = holders
	}
	holders[holder] = struct{}{}
}

// eachMapped calls visit for every component schema a discriminator names in
// its mapping or as its default. An entry is a reference or a bare name, and a
// bare one counts only when keys has it, since a string that is neither can be
// a URI of another document.
func eachMapped(discriminator *parser.Discriminator, keys map[string]struct{}, visit func(token string)) {
	if discriminator == nil {
		return
	}
	entry := func(value string) {
		if name := SchemaName(value); name != "" {
			visit(name)
		} else if _, ok := keys[value]; ok {
			visit(value)
		}
	}
	for _, value := range discriminator.Mapping {
		entry(value)
	}
	entry(discriminator.DefaultMapping)
}

// familyPrefix starts the identity of a family of discriminators in Distinct.trees, which
// keeps it from meeting the number of a tree.
const familyPrefix = "discriminator of "

// holdFamilies holds apart the component schemas one discriminator chooses
// between through allOf. A discriminator takes the name of any schema that
// extends its holder, directly or through another schema, so those names are
// values of the payload and two of them never mean the same:
//
//	Pet: {discriminator: {propertyName: kind}}
//	Cat: {allOf: [{$ref: Pet}, ...]}   kind: Cat
//	Dog: {allOf: [{$ref: Pet}, ...]}   kind: Dog
//
// A schema that extends more than one holder joins their families into one, so
// each schema is recorded once however many holders it extends. Joining also
// holds apart two schemas whose holders only a third one links, which leaves
// their names as written.
func (d *Distinct) holdFamilies(schemas map[string]*parser.Schema, resolve func(string) string) {
	joined := make(families)
	known := make(map[string]string, len(schemas))
	// familyOf returns a holder of the family name belongs to through what it
	// extends, or "" for none. A lower holder is in the family of those above it.
	var familyOf func(name string) string
	familyOf = func(name string) string {
		if found, ok := known[name]; ok {
			return found
		}
		// Recorded before the bases are read, so schemas that extend each other
		// in a circle end here.
		known[name] = ""
		found := ""
		eachBase(schemas[name], func(token string) {
			base := resolve(token)
			family := familyOf(base)
			if family == "" && holdsDiscriminator(schemas[base]) {
				family = base
			}
			switch {
			case family == "":
			case found == "":
				found = family
			default:
				joined.join(found, family)
			}
		})
		known[name] = found
		return found
	}

	names := slices.Sorted(maps.Keys(schemas))
	for _, name := range names {
		familyOf(name)
	}
	// Named only now, since any schema read above can have joined two families.
	for _, name := range names {
		if family := known[name]; family != "" {
			d.hold(name, familyPrefix+joined.find(family))
		}
	}
}

// families is a union-find over the names of discriminator holders. A name it
// has no entry for stands for its own family.
type families map[string]string

// find returns the holder that stands for the family of name, and shortens the
// way to it for the next call.
func (f families) find(name string) string {
	for {
		next, ok := f[name]
		if !ok {
			return name
		}
		if further, ok := f[next]; ok {
			f[name] = further
		}
		name = next
	}
}

// join makes one family of those of left and right. The name that sorts first
// stands for it, so the result does not depend on the order of the calls.
func (f families) join(left, right string) {
	left, right = f.find(left), f.find(right)
	if left != right {
		f[max(left, right)] = min(left, right)
	}
}

// eachBase calls visit for every component schema that schema extends: one its
// allOf references, or the one it is a reference to. An allOf inside an allOf
// extends as much as the outer one.
func eachBase(schema *parser.Schema, visit func(token string)) {
	if schema == nil {
		return
	}
	if name := SchemaName(schema.Ref); name != "" {
		visit(name)
	}
	for _, part := range schema.AllOf {
		eachBase(part, visit)
	}
}

// holdsDiscriminator reports whether schema has a discriminator of its own, at
// its top or in a part of its allOf.
func holdsDiscriminator(schema *parser.Schema) bool {
	return schema != nil &&
		(schema.Discriminator != nil || slices.ContainsFunc(schema.AllOf, holdsDiscriminator))
}
