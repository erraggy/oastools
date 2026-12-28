// types_oas30.go spells `type`, and what admits null, for OAS 3.0, whose `type`
// is one name and never "null" (#793).

package converter

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// holdsTypeForOAS30 reports whether s, as the source wrote it, is a schema that
// spellTypesForOAS30 changes or reports: one whose type is not a single name
// other than "null", in a source that is not OAS 3.0 one with a nullable, which
// says nothing there, or in an OAS 3.1 or later source one with an anyOf or oneOf
// member that admits only null.
func holdsTypeForOAS30(s *parser.Schema, source parser.OASVersion) bool {
	if name, single := s.Type.(string); single && name == "null" || !single && s.Type != nil {
		return true
	}
	if source < parser.OASVersion310 {
		return source < parser.OASVersion300 && s.Nullable
	}
	onlyNull := func(m *parser.Schema) bool { return m != nil && isNullOnlyAt(m, source) }
	return s.Nullable || slices.ContainsFunc(s.AnyOf, onlyNull) || slices.ContainsFunc(s.OneOf, onlyNull)
}

// typesForOAS30 returns the schemas in schema, and everything nested in it, that
// spellTypesForOAS30 is to change, each with the path the source wrote it at. It
// is called before the passes that move a schema.
//
// Where the source is not OAS 3.0, which alone has nullable, it drops one from
// each of them, since the output would give it a meaning. That is a warning, but
// for a schema whose own keywords, as [schemautil.ReadNull] reads them, admit null
// without it, and do so in the output too. In
// an OAS 2.0 source it leaves one beside a boolean x-nullable to nullFromExtension,
// which reads the two together, unless the type is null alone, which is written
// with no nullable.
func (c *Converter) typesForOAS30(schema *parser.Schema, held schemaSurvey, result *ConversionResult, path docpath.Route) []placedSchema {
	if !held.typeForOAS30 {
		return nil
	}
	found := schemasHolding(schema, path, func(s *parser.Schema) bool {
		return holdsTypeForOAS30(s, result.SourceOASVersion)
	})
	if c.isOAS30(result.SourceOASVersion) {
		return found
	}
	fromOAS2 := result.SourceOASVersion < parser.OASVersion300
	for _, p := range found {
		if _, read := p.schema.Extra[schemautil.ExtensionNullable].(bool); read && fromOAS2 && !typeIsNullAlone(p.schema.Type) {
			continue
		}
		if p.schema.Nullable {
			p.schema.Nullable = false
			message, context := nullableWithoutEffect(result)
			if schemautil.ReadNull(p.schema, result.SourceOASVersion) == schemautil.NullAdmitted {
				c.addInfoWithContext(result, p.at, "'nullable: true' dropped, since the schema admits null without it", context)
				continue
			}
			c.addIssueWithContext(result, p.at, message, context)
		}
	}
	return found
}

// spellTypesForOAS30 writes the type of each schema of found, deepest last, as
// OAS 3.0 can, so that it accepts what it accepted in the source, but for an
// array that an unevaluatedItems of holders refused, to a reader that applies the
// const it keeps.
func (c *Converter) spellTypesForOAS30(found []placedSchema, held schemaSurvey, holders unevaluatedHolders, result *ConversionResult) {
	fromOAS31 := c.isOAS31OrLater(result.SourceOASVersion)
	// The members admitting only null, which the schema holding them spells.
	nullMembers := make(map[*parser.Schema]bool)
	if fromOAS31 {
		for _, p := range found {
			for _, members := range [][]*parser.Schema{p.schema.AnyOf, p.schema.OneOf} {
				for _, m := range members {
					if schemautil.IsNullOnly(m) {
						nullMembers[m] = true
					}
				}
			}
		}
	}
	c.eachBackward(found, result, func(p placedSchema) {
		if nullMembers[p.schema] {
			return
		}
		constRefuses := c.constRefusesNull(p.schema, held, result)
		at := p.at
		if fromOAS31 {
			c.nullMemberForOAS30(p.schema, "anyOf", constRefuses, holders, result, at)
			c.nullMemberForOAS30(p.schema, "oneOf", constRefuses, holders, result, at)
		}
		c.typeForOAS30(p.schema, constRefuses, holders, result, at)
	})
}

// constRefusesNull reports whether s has a const that refuses null in the
// source. In a dialect that is not known it may not, so there it reports false.
func (c *Converter) constRefusesNull(s *parser.Schema, held schemaSurvey, result *ConversionResult) bool {
	dialect := c.dialectOf(s, held)
	return draftOf(dialect) != draftUnknown &&
		schemautil.ConstRefusesNull(withoutUnreadKeywords(s, dialect), result.SourceOASVersion)
}

// sinceConstRefusesNull ends the message about a null that is removed with
// nothing in its place, since OAS 3.0 has no const to refuse it with.
const sinceConstRefusesNull = "since 'const' is not null and refuses null"

// nullMemberForOAS30 removes from the anyOf or oneOf of s, whichever keyword
// names, a member that admits only null, and has another member admit null in its
// place. The schemas below s are already spelled for OAS 3.0.
//
// OAS 3.0 applies nullable only beside a type in the same Schema Object, so on s
// itself, which may have none, it would say nothing. It goes on the first member
// that has a type and nothing else to refuse null, and where that is the only
// member left s becomes that member, unless their keywords would then mean
// something else. Where no member can take it, as beside a $ref, the null member
// stays, spelled by [schemautil.NullOnly] as the builder spells it. Members that
// all admit only null stay, each spelled the same way.
//
// Where constRefuses says that a const of s refuses null, the null member is
// removed from beside the others and nothing admits null in its place. Under a
// oneOf that is only where refusesNullForOAS30 says that every other member
// refuses null: beside one that admits it the null member makes the oneOf refuse
// null, and without it a reader that passes over the const would accept null.
func (c *Converter) nullMemberForOAS30(s *parser.Schema, keyword string, constRefuses bool, holders unevaluatedHolders, result *ConversionResult, at docpath.Route) {
	list := &s.AnyOf
	if keyword == "oneOf" {
		list = &s.OneOf
	}
	members := *list
	kept := slices.DeleteFunc(slices.Clone(members), schemautil.IsNullOnly)
	nulls := len(members) - len(kept)
	if nulls == 0 {
		return
	}
	admitsNull := func(m *parser.Schema) bool { return !c.refusesNullForOAS30(m, result) }
	if constRefuses && len(kept) > 0 && (keyword == "anyOf" || !slices.ContainsFunc(kept, admitsNull)) {
		*list = kept
		c.addInfoWithContext(result, at,
			fmt.Sprintf("Null member of '%s' removed, %s", keyword, sinceConstRefusesNull),
			fmt.Sprintf("OAS %s has no type of null, and no 'const'", result.TargetVersion))
		return
	}

	source := result.SourceOASVersion
	// An anyOf of which a member already admits null needs nothing more. Under a
	// oneOf two members that admit null refuse it together, so there the null
	// member is replaced only by one that refuses null, and only if it is alone.
	carrier := -1
	if keyword == "anyOf" {
		carrier = slices.IndexFunc(members, func(m *parser.Schema) bool {
			return typeSettlesNull(m, source) && m.Nullable && !schemautil.EnumRefusesNull(m)
		})
	}
	admits := carrier >= 0
	if !admits && (keyword == "anyOf" || nulls == 1) {
		carrier = slices.IndexFunc(members, func(m *parser.Schema) bool {
			return typeSettlesNull(m, source) && (!m.Nullable || schemautil.EnumRefusesNull(m))
		})
	}
	if carrier < 0 {
		for i, m := range members {
			if schemautil.IsNullOnly(m) {
				c.typeForOAS30(m, false, holders, result, at.At(keyword, i))
			}
		}
		return
	}

	member := members[carrier]
	if !admits {
		member.Nullable = true
		if schemautil.EnumRefusesNull(member) {
			member.Enum = append(member.Enum, nil)
		}
		if member.Type == schemaTypeArray {
			c.giveItems(member, holders, result)
		}
	}
	*list = kept
	context := fmt.Sprintf("OAS %s has no type of null, and applies 'nullable' only beside a 'type' in the same Schema Object", result.TargetVersion)
	switch {
	case len(kept) == 1 && becomeMember(s, list, member):
		holders.follow(member, s)
		c.addInfoWithContext(result, at,
			fmt.Sprintf("'%s' of a schema and null replaced by that schema with 'nullable: true'", keyword), context)
	case admits:
		c.addInfoWithContext(result, at,
			fmt.Sprintf("Null member of '%s' removed, since %s[%d] admits null", keyword, keyword, carrier), context)
	default:
		c.addInfoWithContext(result, at,
			fmt.Sprintf("Null member of '%s' replaced by 'nullable: true' on %s[%d]", keyword, keyword, carrier), context)
	}
}

// refusesNullForOAS30 reports whether member, already spelled for OAS 3.0, is
// known to refuse null there by its type or enum, by those of each member of its
// anyOf, which is what a list of types becomes, or by those of the component a
// $ref in it leads to. OAS 3.0 has no const, so none is read.
func (c *Converter) refusesNullForOAS30(member *parser.Schema, result *ConversionResult) bool {
	if member == nil {
		return false
	}
	refuses := func(s *parser.Schema, version parser.OASVersion) bool {
		admits := func(m *parser.Schema) bool { return !refusesNullWithoutConst(m, version) }
		return !admits(s) || len(s.AnyOf) > 0 && !slices.ContainsFunc(s.AnyOf, admits)
	}
	if member.Ref == "" {
		return refuses(member, result.TargetOASVersion)
	}
	return c.componentRefusesNull(member.Ref, pathutil.RefPrefixSchemas, func(component *parser.Schema) bool {
		// The component is read as the source has it, where a null in its type may
		// be one that typeForOAS30 removes for a const.
		version, dialect := result.SourceOASVersion, cmp.Or(component.Schema, c.documentDialect)
		return draftOf(dialect) != draftUnknown && len(schemautil.GetSchemaTypes(component)) > 0 && !typeIsNullAlone(component.Type) &&
			schemautil.ConstRefusesNull(withoutUnreadKeywords(component, dialect), version) || refuses(component, version)
	})
}

// typeSettlesNull reports whether the type, nullable and enum of m, already
// spelled for OAS 3.0, are all that says whether it admits null, so that they can
// be changed to admit it. A member that a $ref points to is not changed, since
// what the $ref names would then admit null too.
func typeSettlesNull(m *parser.Schema, source parser.OASVersion) bool {
	if m == nil {
		return false
	}
	name, single := m.Type.(string)
	return single && name != "" && name != "null" && !schemautil.LeavesNullUnsettled(m, source) &&
		!schemautil.ConstRefusesNull(m, source) && !hasRefMark(m.Extra)
}

// becomeMember moves the keywords of member, the one schema in list, which is the
// anyOf or oneOf of s, onto s in place of list. It reports false, changing
// nothing, where that could change what either says: s has another keyword that
// refuses a value, which may read those beside it as additionalProperties does,
// both write one keyword, one is readOnly and the other writeOnly, which OAS 3.0
// forbids on one schema, or something elsewhere may name member. An xml or a
// discriminator is read by where it stands, on a property or a component, so a
// member holding one stays too.
func becomeMember(s *parser.Schema, list *[]*parser.Schema, member *parser.Schema) bool {
	if member.Schema != "" || member.ID != "" || member.Anchor != "" || member.DynamicAnchor != "" ||
		s.Discriminator != nil || member.Discriminator != nil || member.XML != nil ||
		s.ReadOnly && member.WriteOnly || s.WriteOnly && member.ReadOnly {
		return false
	}
	held := *list
	*list = nil
	merged := *s
	*list = held

	refusing := merged
	refusing.ReadOnly, refusing.WriteOnly, refusing.Deprecated = false, false, false
	if hasAppliedRefSibling(&refusing) {
		return false
	}
	for key := range member.Extra {
		if _, both := merged.Extra[key]; both {
			return false
		}
	}
	to, from := reflect.ValueOf(&merged).Elem(), reflect.ValueOf(member).Elem()
	for i := range from.NumField() {
		switch {
		case from.Field(i).IsZero() || from.Type().Field(i).Name == "Extra":
		case !to.Field(i).IsZero():
			return false
		default:
			to.Field(i).Set(from.Field(i))
		}
	}
	if len(member.Extra) > 0 {
		extra := maps.Clone(member.Extra)
		maps.Copy(extra, merged.Extra)
		merged.Extra = extra
	}
	*s = merged
	return true
}

// typeForOAS30 writes the type of s alone as OAS 3.0 can. A nullable already on s
// is one that applies: typesForOAS30 has dropped any that said nothing. A null
// listed beside other types that a const refuses, as constRefuses says, is removed
// with no nullable written. A type of null alone is written as an enum of null
// whatever a const says: without it the schema would accept more.
//
// A list of several types becomes an anyOf of one schema for each. The other
// keywords stay on s, where each still constrains the values it is defined for
// and no others, but for those that describe an array: OAS 3.0 requires items
// beside `type: array`, so they go with it. An array has one written where there is
// none, whether in a list or alone in it.
func (c *Converter) typeForOAS30(s *parser.Schema, constRefuses bool, holders unevaluatedHolders, result *ConversionResult, at docpath.Route) {
	if name, single := s.Type.(string); s.Type == nil || single && name != "null" {
		return
	}
	names, ok := schemautil.TypeNames(s.Type)
	if !ok || len(names) == 0 {
		c.addIssueWithContext(result, at,
			fmt.Sprintf("'type' is %s, %s; left as written", stringutil.RenderValue(s.Type), whyNoTypes(s.Type)),
			fmt.Sprintf("OAS %s takes the name of one type there, a string, and admits null with 'nullable: true' beside it", result.TargetVersion))
		return
	}
	var types []string
	seen := make(map[string]bool)
	for _, name := range names {
		if name != "null" && !seen[name] {
			seen[name] = true
			types = append(types, name)
		}
	}
	listsNull := slices.Contains(names, "null")
	nullable := s.Nullable || listsNull && !constRefuses
	takes := "OAS %s takes the name of one type in 'type'"
	if listsNull {
		takes = "OAS %s takes the name of one type in 'type', and has no type of null"
	}
	context := fmt.Sprintf(takes, result.TargetVersion)

	switch len(types) {
	case 0:
		s.Type, s.Nullable = nil, false
		null := schemautil.NullOnly(result.TargetOASVersion)
		if schemautil.EnumRefusesNull(s) {
			s.AllOf = append(s.AllOf, null)
			c.addInfoWithContext(result, at,
				"'type' of null replaced by an 'allOf' member of 'enum: [null]', beside an 'enum' that refuses null", context)
			return
		}
		s.Enum = null.Enum
		c.addInfoWithContext(result, at, "'type' of null replaced by 'enum: [null]'", context)
	case 1:
		s.Type, s.Nullable = types[0], nullable
		if types[0] == schemaTypeArray {
			c.giveItems(s, holders, result)
		}
		message := fmt.Sprintf("'type' list naming %s alone replaced by that name", stringutil.CutText(types[0]))
		switch {
		case listsNull && constRefuses:
			message = "'null' in 'type' removed, with no 'nullable: true' written, " + sinceConstRefusesNull
		case listsNull:
			message = "'null' in 'type' replaced by 'nullable: true'"
		}
		c.addInfoWithContext(result, at, message, context)
	default:
		branches := make([]*parser.Schema, len(types))
		for i, name := range types {
			branches[i] = &parser.Schema{Type: name}
			if name == schemaTypeArray {
				c.moved.followBooleanItems(s, branches[i])
				moveArrayKeywords(s, branches[i])
				holders.follow(s, branches[i])
				c.giveItems(branches[i], holders, result)
			}
		}
		message := fmt.Sprintf("'type' list of %s replaced by an 'anyOf' of one schema for each", stringutil.JoinCut(types))
		switch {
		case nullable:
			branches[0].Nullable = true
			message += ", with 'nullable: true' on the first"
		case listsNull:
			message += ", with no 'nullable: true' written, " + sinceConstRefusesNull
		}
		s.Type, s.Nullable = nil, false
		if len(s.AnyOf) == 0 {
			s.AnyOf = branches
		} else {
			s.AllOf = append(s.AllOf, &parser.Schema{AnyOf: branches})
			message += ", in an 'allOf' beside the 'anyOf' already there"
		}
		c.addInfoWithContext(result, at, message, context)
	}
}

// typeIsNullAlone reports whether typ, a value of `type`, names null and nothing
// else, once or in a list.
func typeIsNullAlone(typ any) bool {
	names, ok := schemautil.TypeNames(typ)
	return ok && len(names) > 0 && !slices.ContainsFunc(names, func(name string) bool { return name != "null" })
}

// whyNoTypes says what is wrong with typ, a value of `type` that is not one or
// more names.
func whyNoTypes(typ any) string {
	if others := schemautil.NotTypeNames(typ); len(others) > 0 {
		return fmt.Sprintf("a list in which %s is not the name of a type", stringutil.RenderValue(others[0]))
	}
	if names, ok := schemautil.TypeNames(typ); ok && len(names) == 0 {
		return "a list that names no type"
	}
	return "not the name of a type"
}

// moveArrayKeywords moves the keywords that describe an array's elements and
// length from one schema to another.
func moveArrayKeywords(from, to *parser.Schema) {
	to.Items, from.Items = from.Items, nil
	to.PrefixItems, from.PrefixItems = from.PrefixItems, nil
	to.AdditionalItems, from.AdditionalItems = from.AdditionalItems, nil
	to.MaxItems, from.MaxItems = from.MaxItems, nil
	to.MinItems, from.MinItems = from.MinItems, nil
	to.UniqueItems, from.UniqueItems = from.UniqueItems, false
}
