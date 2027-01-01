// unions.go decides how the types generated for oneOf and anyOf, and the allOf
// types that embed one, are written as JSON and read from it.

package generator

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// unionMembers returns the schemas a union type is generated from: those of
// oneOf, or of anyOf where there are none. It returns none for a schema that
// gets a type of another kind.
func unionMembers(schema *parser.Schema) []*parser.Schema {
	if schema == nil || schema.Ref != "" || getSchemaType(schema) != "" || len(schemautil.Members(schema.AllOf)) > 0 {
		return nil
	}
	if members := schemautil.Members(schema.OneOf); len(members) > 0 {
		return members
	}
	return schemautil.Members(schema.AnyOf)
}

// embeddedRefs returns the $refs whose types the allOf type generated for schema
// embeds, and none for a schema that gets a type of another kind.
func embeddedRefs(schema *parser.Schema) []string {
	if schema == nil || schema.Ref != "" || getSchemaType(schema) != "" {
		return nil
	}
	var refs []string
	for _, member := range schema.AllOf {
		if member != nil && member.Ref != "" {
			refs = append(refs, member.Ref)
		}
	}
	return refs
}

// fieldSchemas returns the schemas whose properties are the fields of the type
// generated for schema: itself, or the inline parts of an allOf type.
func fieldSchemas(schema *parser.Schema) []*parser.Schema {
	if schema == nil || schema.Ref != "" {
		return nil
	}
	if getSchemaType(schema) != "" {
		return []*parser.Schema{schema}
	}
	var parts []*parser.Schema
	for _, member := range schema.AllOf {
		if member != nil && member.Ref == "" {
			parts = append(parts, member)
		}
	}
	return parts
}

// unionTypes says which of the generated types are unions, and which others get
// JSON methods because of one.
//
// A struct that embeds a type has its methods too, so an allOf type embedding a
// union would be written and read as that union alone. It gets methods of its
// own, as does one that embeds such a type.
type unionTypes struct {
	// unions holds the types that are a union or an alias of one.
	unions map[string]bool
	// methods holds the types that have JSON methods, unions included.
	methods map[string]bool
	// families gives two types one number when reading either one reads the other
	// from the same value.
	families map[string]int
	// loops is families with no allOf type reading a union of its own family
	// (see embedsOwnUnion). Two types of one number never stop reading.
	loops map[string]int
	// schemas holds the schema of each type.
	schemas map[string]*parser.Schema
	// property is the discriminating property asked about last, and values remembers
	// discriminatorValues for each type and that property.
	property string
	values   map[string]*valueList
	// enums remembers the texts of each enum, and overlaps the texts each two lists
	// both have, since many variants can have the same two.
	enums    map[*parser.Schema]*valueList
	overlaps map[[2]*valueList]*valueList
	// properties holds the discriminating properties of the unions that each type
	// is, or embeds.
	properties map[string][]string
	// recursions gives two types one number when a value of either can hold one of
	// the other, as a part of it or under a property.
	recursions map[string]int
	// reads holds the types each type reads from the value it is read from.
	reads map[string][]string
}

// stringSize is what an entry of a list of texts takes, without the text.
const stringSize = 16

// valueList is a list of texts that schemas can share, so that two variants that
// have one list are seen to have the same one.
type valueList struct {
	texts []string
	set   map[string]bool // made when asked for
}

func (l *valueList) has(text string) bool {
	if l.set == nil {
		l.set = make(map[string]bool, len(l.texts))
		for _, t := range l.texts {
			l.set[t] = true
		}
	}
	return l.set[text]
}

// newUnionTypes works out the union types among schemas. It returns an empty
// unionTypes when there are none.
func (b *baseCodeGenerator) newUnionTypes(schemas []schemaEntry) *unionTypes {
	u := &unionTypes{}
	if !slices.ContainsFunc(schemas, func(entry schemaEntry) bool { return len(unionMembers(entry.schema)) > 0 }) {
		return u
	}
	u.properties = make(map[string][]string)
	u.unions = make(map[string]bool)
	u.methods = make(map[string]bool)

	reads := make(map[string][]string, len(schemas))
	byType := make(map[string]*parser.Schema, len(schemas))
	u.schemas, u.reads = byType, reads
	u.enums = make(map[*parser.Schema]*valueList)
	u.overlaps = make(map[[2]*valueList]*valueList)
	for _, entry := range schemas {
		typeName := toTypeName(entry.name)
		byType[typeName] = entry.schema
		if entry.schema.Ref != "" {
			reads[typeName] = []string{b.resolveRef(entry.schema.Ref)}
			continue
		}
		for _, ref := range embeddedRefs(entry.schema) {
			reads[typeName] = append(reads[typeName], b.resolveRef(ref))
		}
		for _, member := range unionMembers(entry.schema) {
			if member.Ref != "" {
				reads[typeName] = append(reads[typeName], b.resolveRef(member.Ref))
			}
		}
	}

	visited := make(map[string]bool, len(schemas))
	var visit func(typeName string)
	visit = func(typeName string) {
		schema := byType[typeName]
		if schema == nil || visited[typeName] {
			return
		}
		visited[typeName] = true
		if len(unionMembers(schema)) > 0 {
			u.unions[typeName], u.methods[typeName] = true, true
			if schema.Discriminator != nil && schema.Discriminator.PropertyName != "" {
				u.properties[typeName] = []string{schema.Discriminator.PropertyName}
			}
			return
		}
		for _, target := range reads[typeName] {
			visit(target)
			u.methods[typeName] = u.methods[typeName] || u.methods[target]
			u.unions[typeName] = u.unions[typeName] || schema.Ref != "" && u.unions[target]
		}
		u.properties[typeName] = b.allProperties(u, reads[typeName])
	}
	// In the order of the document: types that embed each other give another answer
	// for each place to start from.
	for _, entry := range schemas {
		visit(toTypeName(entry.name))
	}

	u.families = typeCycles(reads)
	holds := make(map[string][]string, len(reads))
	for typeName, schema := range byType {
		holds[typeName] = slices.Clone(reads[typeName])
		for _, part := range fieldSchemas(schema) {
			for _, property := range part.Properties {
				holds[typeName] = b.appendTypesUnder(holds[typeName], property)
			}
			holds[typeName] = b.appendTypesUnder(holds[typeName], part)
		}
	}
	u.recursions = typeCycles(holds)
	for typeName, schema := range byType {
		if len(embeddedRefs(schema)) > 0 {
			reads[typeName] = slices.DeleteFunc(reads[typeName], func(embedded string) bool {
				return u.embedsOwnUnion(typeName, embedded)
			})
		}
	}
	u.loops = typeCycles(reads)
	return u
}

// allProperties returns the discriminating properties of types, each once.
func (b *baseCodeGenerator) allProperties(u *unionTypes, types []string) []string {
	var all []string
	seen := make(map[string]bool)
	for _, typeName := range types {
		if all == nil {
			all = u.properties[typeName] // shared, as most types embed one union
			for _, property := range all {
				seen[property] = true
			}
			continue
		}
		for _, property := range u.properties[typeName] {
			if !seen[property] {
				b.result.limit.build(len(property) + 1)
				seen[property] = true
				all = append(slices.Clip(all), property)
			}
		}
	}
	return all
}

// appendTypesUnder appends the types that the Go type of a property of schema can
// name: its $ref, or that of its elements or values.
func (b *baseCodeGenerator) appendTypesUnder(types []string, schema *parser.Schema) []string {
	if schema == nil {
		return types
	}
	if schema.Ref != "" {
		return append(types, b.resolveRef(schema.Ref))
	}
	items, _ := schema.Items.(*parser.Schema)
	values, _ := schema.AdditionalProperties.(*parser.Schema)
	return b.appendTypesUnder(b.appendTypesUnder(types, items), values)
}

// addRecursiveProperties adds to names the properties of typeName, its parts and
// its variants included, whose value can hold typeName again. Each is added under
// its foldedName, with the least of its spellings. seen holds the types visited.
// With always it leaves out the variants of unions, which are read only when the
// discriminator names them, and without it those that are never read.
func (b *baseCodeGenerator) addRecursiveProperties(names map[string]string, seen map[string]bool, u *unionTypes, typeName string, always bool) {
	schema := u.schemas[typeName]
	if schema == nil || seen[typeName] || always && u.unions[typeName] {
		return
	}
	seen[typeName] = true
	b.result.limit.build(len(typeName))
	for _, part := range fieldSchemas(schema) {
		for name, property := range part.Properties {
			for _, held := range b.appendTypesUnder(nil, property) {
				if u.recursions[held] != u.recursions[typeName] {
					continue
				}
				if least, known := names[foldedName(name)]; !known || name < least {
					names[foldedName(name)] = name
				}
			}
		}
	}
	isUnion := len(unionMembers(schema)) > 0
	if isUnion && len(u.properties[typeName]) == 0 {
		return // no discriminator, so none of its variants is read
	}
	for _, target := range u.reads[typeName] {
		if u.recursions[target] == u.recursions[typeName] && (!isUnion || !u.neverEnds(typeName, target)) {
			b.addRecursiveProperties(names, seen, u, target, always)
		}
	}
}

// foldedName returns one spelling for all the names that encoding/json takes for
// one when it looks for the field of a key: those equal under strings.EqualFold.
func foldedName(name string) string {
	return strings.Map(func(r rune) rune {
		least := r
		for other := unicode.SimpleFold(r); other != r; other = unicode.SimpleFold(other) {
			least = min(least, other)
		}
		return least
	}, name)
}

// embedsOwnUnion reports whether embedded is a union that leads back to holder,
// the allOf type that embeds it:
//
//	Pet: {oneOf: [{$ref: Cat}, {$ref: Dog}], discriminator: {propertyName: kind}}
//	Cat: {allOf: [{$ref: Pet}, {properties: ...}]}
//
// Reading a Cat as a Pet would read a Cat again, without end, so the holder reads
// and writes the discriminator of such a union and not its variants.
func (u *unionTypes) embedsOwnUnion(holder, embedded string) bool {
	return u.unions[embedded] && u.families[holder] == u.families[embedded]
}

// neverEnds reports whether reading variant as a variant of union comes back to
// union with the same value.
func (u *unionTypes) neverEnds(union, variant string) bool {
	return u.loops[union] == u.loops[variant]
}

// setEmbeddedJSON fills in what the JSON methods of an allOf type need to know
// about the types it embeds, when it needs such methods.
//
// Each part is read from the whole value, so a property that two parts have is
// read twice. When it can hold the type again, that doubles the work at each level
// of the data, and a request of a few hundred bytes takes minutes. Such a property
// is read by one part: a field of the type itself, as encoding/json leaves out a
// field that an outer one hides, else the first type that always has it, else the
// first that has it in a variant.
func (cg *oas3CodeGenerator) setEmbeddedJSON(data *AllOfData, schema *parser.Schema, path string) {
	u := cg.unions
	if !u.methods[data.TypeName] {
		return
	}
	data.Discriminators = u.properties[data.TypeName]
	const own = -1
	readBy := make(map[string]int) // the part that reads each property
	for _, part := range fieldSchemas(schema) {
		for name := range part.Properties {
			readBy[foldedName(name)] = own
		}
	}
	parts := make([]map[string]string, len(data.EmbeddedTypes)) // the properties of each
	for _, always := range []bool{true, false} {
		for i, name := range data.EmbeddedTypes {
			if u.embedsOwnUnion(data.TypeName, name) || u.recursions[name] != u.recursions[data.TypeName] {
				continue
			}
			parts[i] = make(map[string]string)
			cg.addRecursiveProperties(parts[i], make(map[string]bool), u, name, always)
			for folded := range parts[i] {
				if _, isRead := readBy[folded]; !isRead {
					readBy[folded] = i
				}
			}
		}
	}
	for i, name := range data.EmbeddedTypes {
		part := AllOfEmbedded{Name: name, DiscriminatorOnly: u.embedsOwnUnion(data.TypeName, name)}
		for _, folded := range maputil.SortedKeys(parts[i]) {
			property := parts[i][folded]
			if readBy[folded] == i {
				continue
			}
			cg.result.limit.build(len(property))
			part.Without = append(part.Without, property)
			if readBy[folded] != own {
				cg.addIssue(path, fmt.Sprintf("property %q of %s is not read: another schema of this allOf has it too, and it can hold this type again",
					stringutil.Quoted(property), stringutil.Quoted(name)), SeverityWarning)
			}
		}
		data.EmbeddedJSON = append(data.EmbeddedJSON, part)
	}
}

// implicitDiscriminatorValue returns the value that names the schema ref leads to
// when no mapping does: the name of the component, here or in another document. It
// returns "" for a reference to anything else, which only a mapping can give a value.
func implicitDiscriminatorValue(ref string) string {
	_, name, _ := strings.Cut(ref, pathutil.RefPrefixSchemas)
	if strings.Contains(name, "/") {
		return ""
	}
	return name
}

// discriminatorValues returns the values the schema of typeName lists for
// property in an enum or const, its own or those of the schemas it is composed of.
// It returns nil when any text is allowed.
func (cg *oas3CodeGenerator) discriminatorValues(typeName, property string) *valueList {
	u := cg.unions
	if u.values == nil || u.property != property {
		u.property, u.values = property, make(map[string]*valueList)
	}
	values, known := u.values[typeName]
	if !known {
		// Recorded first, so that schemas that lead to each other end here.
		u.values[typeName] = nil
		values = cg.valuesListedBy(typeName, u.schemas[typeName], property)
		u.values[typeName] = values
	}
	return values
}

// valuesListedBy is discriminatorValues for schema, a part of the schema of
// typeName or all of it.
func (cg *oas3CodeGenerator) valuesListedBy(typeName string, schema *parser.Schema, property string) *valueList {
	if schema == nil {
		return nil
	}
	if schema.Ref != "" {
		target := cg.resolveRef(schema.Ref)
		// The other variants of a union that typeName extends are not its own.
		if cg.unions.embedsOwnUnion(typeName, target) {
			return nil
		}
		return cg.discriminatorValues(target, property)
	}
	values := cg.textsOf(schema.Properties[property])
	for _, member := range schema.AllOf {
		values = cg.inBoth(values, cg.valuesListedBy(typeName, member, property))
	}
	values = cg.inBoth(values, cg.valuesOfAny(typeName, schema.OneOf, property))
	return cg.inBoth(values, cg.valuesOfAny(typeName, schema.AnyOf, property))
}

// valuesOfAny returns the values that members list together, or nil when one of
// them allows any text.
func (cg *oas3CodeGenerator) valuesOfAny(typeName string, members []*parser.Schema, property string) *valueList {
	var all *valueList
	for i, member := range schemautil.Members(members) {
		values := cg.valuesListedBy(typeName, member, property)
		if values == nil {
			return nil
		}
		if i == 0 {
			all = values
			continue
		}
		if values == all {
			continue
		}
		joined := &valueList{texts: slices.Clip(all.texts)}
		for _, text := range values.texts {
			if !all.has(text) {
				cg.result.limit.build(len(text) + 1)
				joined.texts = append(joined.texts, text)
			}
		}
		if len(joined.texts) > len(all.texts) {
			all = joined
		}
	}
	return all
}

// inBoth returns the texts that a and b both have. Nil is a list of every text.
func (cg *oas3CodeGenerator) inBoth(a, b *valueList) *valueList {
	switch {
	case a == nil || a == b:
		return b
	case b == nil:
		return a
	case len(a.texts) > len(b.texts):
		a, b = b, a
	}
	if both, known := cg.unions.overlaps[[2]*valueList{a, b}]; known {
		return both
	}
	both := &valueList{}
	for _, text := range a.texts {
		if b.has(text) {
			both.texts = append(both.texts, text)
		}
	}
	if len(both.texts) == len(a.texts) {
		both = a
	} else {
		cg.result.limit.build(stringSize * len(both.texts)) // the texts are those of a
	}
	cg.unions.overlaps[[2]*valueList{a, b}] = both
	return both
}

// textsOf returns the texts that the enum or const of schema lists, or nil when
// it has neither.
func (cg *oas3CodeGenerator) textsOf(schema *parser.Schema) *valueList {
	for range len(cg.unions.schemas) {
		if schema == nil || schema.Ref == "" {
			break
		}
		schema = cg.unions.schemas[cg.resolveRef(schema.Ref)]
	}
	if schema == nil {
		return nil
	}
	if texts, known := cg.unions.enums[schema]; known {
		return texts
	}
	members := schema.Enum
	if schema.Const != nil {
		members = []any{schema.Const}
	}
	list := &valueList{}
	seen := make(map[string]bool, len(members))
	for _, member := range members {
		if text, ok := member.(string); ok && !seen[text] {
			seen[text] = true
			list.texts = append(list.texts, text)
		}
	}
	if len(list.texts) == 0 {
		list = nil
	}
	cg.unions.enums[schema] = list
	return list
}

// setDiscriminatorCases fills in which discriminator values name which variant:
// those of the mapping, then the name of each variant's schema, then those only
// one variant lists in an enum or const. From OAS 3.2 a default variant takes the
// place of that last rule. members holds the schemas of the union and fields the
// name of the field each one has in the type. path is where the document holds the
// union.
//
// The specification gives a value without a mapping to the schema of that name.
// Many documents leave the mapping out although their variants list other values,
// and a value that one variant alone lists says which one is meant.
func (cg *oas3CodeGenerator) setDiscriminatorCases(data *OneOfData, members []*parser.Schema, fields []string, discriminator *parser.Discriminator, path string) {
	readable := make(map[string]bool, len(data.Variants))
	listed := make(map[string]*valueList, len(data.Variants))
	for i, member := range members {
		field := fields[i]
		if member.Ref == "" {
			readable[field] = true
			listed[field] = cg.valuesListedBy(data.TypeName, member, discriminator.PropertyName)
			continue
		}
		readable[field] = !cg.unions.neverEnds(data.TypeName, field)
		listed[field] = cg.discriminatorValues(field, discriminator.PropertyName)
	}

	if discriminator.DefaultMapping != "" && oas3Version(cg.doc.OASVersion) >= parser.OASVersion320 {
		field := cg.resolveRef(discriminator.DefaultMapping)
		canRead, isVariant := readable[field]
		if !isVariant {
			cg.addIssue(path, fmt.Sprintf("discriminator has the defaultMapping %s, which is not one of the variants",
				stringutil.Quoted(field)), SeverityWarning)
		}
		if canRead {
			data.DefaultVariant = field
		}
	}

	// toWrite holds the value to write for a variant that has none: the one its
	// author mapped to it, else the one it lists, else the name of its schema. It
	// is empty where there are several. The default variant is read without a
	// value, so it is not given a name its author did not write.
	toWrite := make(map[string]string, len(data.Variants))
	named := make(map[string]bool, len(data.Variants))
	taken := make(map[string]bool, len(data.Variants))
	add := func(value, field string, inline bool) {
		cg.result.limit.build(len(value) + len(field))
		data.UnmarshalCases = append(data.UnmarshalCases, UnmarshalCase{Value: value, TypeName: field, Inline: inline})
		taken[value], named[field] = true, true
	}
	for _, value := range maputil.SortedKeys(discriminator.Mapping) {
		taken[value] = true
		field := cg.resolveRef(discriminator.Mapping[value])
		canRead, isVariant := readable[field]
		if !isVariant {
			cg.addIssue(path, fmt.Sprintf("discriminator value %q is mapped to %s, which is not one of the variants",
				stringutil.Quoted(value), stringutil.Quoted(field)), SeverityWarning)
		}
		if canRead {
			if _, several := toWrite[field]; several {
				toWrite[field] = ""
			} else {
				toWrite[field] = value
			}
			add(value, field, false)
		}
	}
	for i, member := range members {
		field, name := fields[i], implicitDiscriminatorValue(member.Ref)
		if name != "" && !taken[name] && readable[field] {
			add(name, field, false)
		}
		if _, isMapped := toWrite[field]; isMapped {
			continue
		}
		switch values := listed[field]; {
		case values != nil && len(values.texts) == 1:
			toWrite[field] = values.texts[0]
		case field != data.DefaultVariant && (values == nil || values.has(name)):
			toWrite[field] = name
		default:
			toWrite[field] = ""
		}
	}

	// With a default variant, the specification gives it every other value.
	if data.DefaultVariant == "" {
		cg.setListedValues(data, readable, listed, taken, add)
	}
	for _, shared := range data.SharedValues {
		for _, field := range shared.Variants {
			named[field] = true
		}
	}
	slices.SortFunc(data.UnmarshalCases, func(a, b UnmarshalCase) int { return cmp.Compare(a.Value, b.Value) })

	for i := range data.Variants {
		variant := &data.Variants[i]
		if !readable[variant.Name] {
			cg.addIssue(path, fmt.Sprintf("variant %s is never read: it leads back to this union with the same value",
				stringutil.Quoted(variant.Name)), SeverityWarning)
		}
		// A value that the mapping gives to another schema would say the wrong thing.
		value := toWrite[variant.Name]
		if target, isMapped := discriminator.Mapping[value]; !isMapped || cg.resolveRef(target) == variant.Name {
			variant.Value = value
		}
		variant.Unnamed = !named[variant.Name] || variant.Name == data.DefaultVariant
	}
	for _, s := range data.SharedValues {
		value := fmt.Sprintf("value %q is", stringutil.Quoted(s.Values[0]))
		if more := len(s.Values) - 1; more > 0 {
			value = fmt.Sprintf("value %q and %d more are", stringutil.Quoted(s.Values[0]), more)
		}
		cg.addIssue(path, fmt.Sprintf("discriminator %s listed by %s and by %s, and no mapping says which one is meant: reading is refused",
			value, stringutil.Quoted(s.Variants[0]), stringutil.Quoted(s.Variants[1])), SeverityWarning)
	}
}

// setListedValues gives each value that no other rule names, and that is not in
// taken, to the one variant that lists it, by add, or puts it in data.SharedValues
// with all those that do.
func (cg *oas3CodeGenerator) setListedValues(data *OneOfData, readable map[string]bool, listed map[string]*valueList, taken map[string]bool, add func(value, field string, inline bool)) {
	// Variants often share one long enum, so the work is done once for each list.
	var lists []*valueList
	variants := make(map[*valueList][]int)
	for i, variant := range data.Variants {
		list := listed[variant.Name]
		if list == nil || !readable[variant.Name] {
			continue
		}
		if variants[list] == nil {
			lists = append(lists, list)
		}
		variants[list] = append(variants[list], i)
	}

	// holders holds the lists that have each value, as the last one and the number
	// of those before it. Values that are in the same lists have one number.
	type holder struct {
		before int
		list   *valueList
	}
	holders := []holder{{}} // number 0 is no list
	numbers := make(map[holder]int)
	byValue := make(map[string]int)
	for _, list := range lists {
		for _, value := range list.texts {
			if taken[value] {
				continue
			}
			next := holder{byValue[value], list}
			if numbers[next] == 0 {
				numbers[next] = len(holders)
				holders = append(holders, next)
			}
			byValue[value] = numbers[next]
		}
	}

	shared := make(map[int]int) // where the variants of a number are in data.SharedValues
	for _, value := range maputil.SortedKeys(byValue) {
		number := byValue[value]
		last := holders[number]
		if only := variants[last.list]; last.before == 0 && len(only) == 1 {
			variant := data.Variants[only[0]]
			add(value, variant.Name, variant.Type == "any")
			continue
		}
		at, known := shared[number]
		if !known {
			var all []int
			for n := number; n != 0; n = holders[n].before {
				all = append(all, variants[holders[n].list]...)
			}
			slices.Sort(all)
			names := make([]string, len(all))
			for i, variant := range all {
				names[i] = data.Variants[variant].Name
				cg.result.limit.build(len(names[i]))
			}
			at = len(data.SharedValues)
			shared[number] = at
			data.SharedValues = append(data.SharedValues, SharedValue{Variants: names})
		}
		cg.result.limit.build(len(value))
		data.SharedValues[at].Values = append(data.SharedValues[at].Values, value)
	}
}
