// oas2_extensions.go turns the extensions OAS 2.0 documents use for keywords
// OAS 2.0 lacks into the OAS 3.x keywords, and back (#806):
//
//	x-nullable    nullable (3.0), "null" in type (3.1 and later)
//	x-write-only  writeOnly (schema)
//	x-deprecated  deprecated (schema, parameter, header)
//	x-example     example (parameter, header, form field)
//
// A form field is a property of a body schema in OAS 3.x, and comes back as one,
// where OAS 2.0 has an example of its own, so its x-example is not written back.
//
// The names are the builder's, from internal/schemautil, so a document the
// builder writes at OAS 2.0 survives a conversion to OAS 3.x and back.

package converter

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// placedSchema is a schema a pass changes, with where it is reported.
type placedSchema struct {
	schema *parser.Schema
	at     docpath.Route
}

// schemasHolding returns the schemas in schema, and everything nested in it,
// for which holds reports true, deepest last. A pass that changes them in
// reverse order changes a schema only after everything below it, so a schema it
// moves has already been reported where the document wrote it.
func schemasHolding(schema *parser.Schema, path docpath.Route, holds func(*parser.Schema) bool) []placedSchema {
	var found []placedSchema
	var trail docpath.Path
	walkSchemasTrail(schema, &trail, func(s *parser.Schema) {
		if holds(s) {
			found = append(found, placedSchema{s, trail.RouteUnder(path)})
		}
	})
	return found
}

// keywordsFromOAS2Extensions replaces, in schema and everything nested in it,
// each of x-nullable, x-write-only and x-deprecated with the keyword the target
// version has for it. Beside a $ref they are left as written unless
// ApplyExtensionsBesideRef is set and one of them is true: false and a value
// that is not a boolean say nothing for the option to apply.
func (c *Converter) keywordsFromOAS2Extensions(schema *parser.Schema, held schemaSurvey, result *ConversionResult, path docpath.Route) {
	if !held.oas2Extension {
		return
	}
	found := schemasHolding(schema, path, holdsOAS2KeywordExtension)
	c.eachBackward(found, result, func(p placedSchema) {
		at := p.at
		if p.schema.Ref != "" && (!c.ApplyExtensionsBesideRef || !holdsTrueOAS2Extension(p.schema)) {
			c.reportExtensionsBesideRef(p.schema, result, at)
			return
		}
		c.writeOnlyFromExtension(p.schema, result, at)
		c.flagFromExtension(&p.schema.Extra, schemautil.ExtensionDeprecated, "deprecated", &p.schema.Deprecated, result, at)
		c.nullFromExtension(p.schema, result, at)
		c.wrapRefBesideFlags(p.schema, held, result, at)
	})
}

// wrapRefBesideFlags moves the $ref of s into an allOf where the output, which
// does not apply a keyword beside a $ref at OAS 3.0 or in some dialects, would
// otherwise ignore the writeOnly or deprecated an extension beside it was
// converted to.
//
// Its caller passes only a schema with a true extension, from which
// dropIgnoredRefSiblings has dropped every keyword the source wrote beside the
// $ref, so a writeOnly or deprecated here is one an extension set.
func (c *Converter) wrapRefBesideFlags(s *parser.Schema, held schemaSurvey, result *ConversionResult, at docpath.Route) {
	if s.Ref == "" || !s.WriteOnly && !s.Deprecated {
		return
	}
	reading := c.refSiblingsIn(result.TargetOASVersion, s, held)
	if reading == refSiblingsApply {
		return
	}
	context := c.refSiblingIgnorer(result.TargetOASVersion, "3.0", s, held) + " ignores a keyword beside a $ref"
	if reading == refSiblingsUnknown {
		context = fmt.Sprintf("The converter does not know the dialect '%s', which may ignore a keyword beside a $ref", quotedRef(c.dialectOf(s, held)))
	}
	ref := moveRefIntoAllOf(s)
	c.addInfoWithContext(result, at,
		fmt.Sprintf("$ref %s moved into 'allOf', so the keywords beside it apply", quotedRef(ref)), context)
}

// reportExtensionsBesideRef reports the x-nullable, x-write-only and
// x-deprecated that s holds beside its $ref, which OAS 2.0 ignores, so they are
// left as written. One that is false says nothing in either reading and is not
// reported. Only a true one is something ApplyExtensionsBesideRef would
// convert, so only for that is the option named: a value that is not a boolean
// is left as written by either reading.
func (c *Converter) reportExtensionsBesideRef(s *parser.Schema, result *ConversionResult, at docpath.Route) {
	var flags, others []string
	for _, key := range []string{schemautil.ExtensionNullable, schemautil.ExtensionWriteOnly, schemautil.ExtensionDeprecated} {
		switch v, present := s.Extra[key]; {
		case !present || v == false:
		case v == true:
			flags = append(flags, fmt.Sprintf("'%s: true'", key))
		default:
			others = append(others, fmt.Sprintf("'%s: %s'", key, stringutil.RenderValue(v)))
		}
	}
	if len(flags) > 0 {
		c.addIssueWithContext(result, at,
			fmt.Sprintf("%s beside a $ref left as written: OAS 2.0 ignores every keyword beside a $ref", strings.Join(flags, " and ")),
			"Convert with ApplyExtensionsBesideRef (CLI: --apply-extensions-beside-ref) to read it as applying, as go-swagger does, or move the $ref into an 'allOf' in the source")
	}
	if len(others) > 0 {
		c.addIssueWithContext(result, at,
			fmt.Sprintf("%s beside a $ref left as written: OAS 2.0 ignores every keyword beside a $ref, and it is not true or false", strings.Join(others, " and ")),
			"Only a boolean says what an OAS 3.x keyword can")
	}
}

// holdsOAS2KeywordExtension reports whether s holds x-nullable, x-write-only
// or x-deprecated.
func holdsOAS2KeywordExtension(s *parser.Schema) bool {
	if len(s.Extra) == 0 {
		return false
	}
	_, nullable := s.Extra[schemautil.ExtensionNullable]
	_, writeOnly := s.Extra[schemautil.ExtensionWriteOnly]
	_, deprecated := s.Extra[schemautil.ExtensionDeprecated]
	return nullable || writeOnly || deprecated
}

// holdsTrueOAS2Extension reports whether s holds x-nullable, x-write-only or
// x-deprecated with the value true.
func holdsTrueOAS2Extension(s *parser.Schema) bool {
	return s.Extra[schemautil.ExtensionNullable] == true ||
		s.Extra[schemautil.ExtensionWriteOnly] == true ||
		s.Extra[schemautil.ExtensionDeprecated] == true
}

// extensionFlag reads the boolean extension key from extra. It reports a value
// that is not a boolean, which is left where it is.
func (c *Converter) extensionFlag(extra map[string]any, key string, result *ConversionResult, at docpath.Route) (value, ok bool) {
	v, present := extra[key]
	if !present {
		return false, false
	}
	value, ok = v.(bool)
	if !ok {
		c.addIssueWithContext(result, at,
			fmt.Sprintf("'%s' is %s, not true or false; left as an extension", key, stringutil.RenderValue(v)),
			fmt.Sprintf("Only a boolean '%s' says what an OAS %s keyword can, so none is written", key, result.TargetVersion))
	}
	return value, ok
}

// reportDisagreement reports a keyword and its extension that say opposite
// things, both of which are left as written.
func (c *Converter) reportDisagreement(keyword, key string, result *ConversionResult, at docpath.Route) {
	context := fmt.Sprintf("The output says what '%s' says", keyword)
	if keyword == "nullable" && c.isOAS31OrLater(result.TargetOASVersion) {
		context = fmt.Sprintf("OAS %s has no 'nullable' keyword, so 'nullable: true' says nothing in the output", result.TargetVersion)
	}
	c.addIssueWithContext(result, at,
		fmt.Sprintf("'%s: true' and '%s: false' disagree; both left as written", keyword, key),
		context+". Remove the one that is wrong")
}

// deleteExtension removes key from extra, leaving nil for an emptied map.
func deleteExtension(extra *map[string]any, key string) {
	delete(*extra, key)
	if len(*extra) == 0 {
		*extra = nil
	}
}

// flagFromExtension replaces the boolean extension key with keyword, held in
// field. false is what the missing keyword says, so it is removed with no
// report; true is reported as the replacement it is.
func (c *Converter) flagFromExtension(extra *map[string]any, key, keyword string, field *bool, result *ConversionResult, at docpath.Route) {
	value, ok := c.extensionFlag(*extra, key, result, at)
	if !ok {
		return
	}
	if *field && !value {
		c.reportDisagreement(keyword, key, result, at)
		return
	}
	deleteExtension(extra, key)
	if value && !*field {
		*field = true
		c.addInfoWithContext(result, at,
			fmt.Sprintf("'%s: true' replaced by '%s: true'", key, keyword),
			fmt.Sprintf("OAS %s has the keyword", result.TargetVersion))
	}
}

// writeOnlyFromExtension replaces x-write-only on s with writeOnly. OAS 3.0
// forbids both readOnly and writeOnly being true, so beside a readOnly of true
// an x-write-only of true is left as written there. OAS 3.1 and later take both
// keywords from JSON Schema, which allows the pair. Beside a writeOnly already
// written the extension adds nothing, and reportReadOnlyAndWriteOnly reports the
// two keywords.
func (c *Converter) writeOnlyFromExtension(s *parser.Schema, result *ConversionResult, at docpath.Route) {
	if s.ReadOnly && !s.WriteOnly && s.Extra[schemautil.ExtensionWriteOnly] == true && c.isOAS30(result.TargetOASVersion) {
		c.addIssueWithContext(result, at,
			"'readOnly: true' and 'x-write-only: true' contradict each other in OAS "+result.TargetVersion+"; both left as written",
			"The output says what 'readOnly' says: OAS 3.0 forbids both 'readOnly' and 'writeOnly' being true. Remove the one that is wrong")
		return
	}
	c.flagFromExtension(&s.Extra, schemautil.ExtensionWriteOnly, "writeOnly", &s.WriteOnly, result, at)
}

// readAndWriteOnlySchemas returns the schemas in schema, and everything nested in
// it, that reportReadOnlyAndWriteOnly is to read, each with the path the source
// wrote it at. It is called before the passes that move a schema.
func readAndWriteOnlySchemas(schema *parser.Schema, held schemaSurvey, path docpath.Route) []placedSchema {
	if !held.readAndWriteOnly {
		return nil
	}
	return schemasHolding(schema, path, holdsReadAndWriteOnly)
}

// holdsReadAndWriteOnly reports whether s holds both readOnly and writeOnly as
// true. An x-write-only beside a readOnly does not become the second of them:
// writeOnlyFromExtension leaves it.
func holdsReadAndWriteOnly(s *parser.Schema) bool { return s.ReadOnly && s.WriteOnly }

// reportReadOnlyAndWriteOnly reports each schema of found, which hold both
// readOnly and writeOnly as true, in a conversion to OAS 3.0, which forbids it. Both are
// left as written, since neither says which is meant. A pair beside a $ref is not
// reported: OAS 3.0 ignores it.
func (c *Converter) reportReadOnlyAndWriteOnly(found []placedSchema, result *ConversionResult) {
	if len(found) == 0 {
		return
	}
	reason := "Neither says which is meant"
	if c.isOAS31OrLater(result.SourceOASVersion) {
		reason = fmt.Sprintf("OAS %s allows the pair", quoted(result.SourceVersion))
	}
	for _, p := range found {
		if p.schema.Ref != "" {
			continue
		}
		c.addIssueWithContext(result, p.at,
			"'readOnly: true' and 'writeOnly: true' both left as written, which OAS "+result.TargetVersion+" forbids together",
			fmt.Sprintf("%s, so neither is dropped. Remove one of them for a valid OAS %s document", reason, result.TargetVersion))
	}
}

// nullFromExtension replaces x-nullable on s with what admits null at the
// target version, by [schemautil.AdmitNull], the builder's rule.
func (c *Converter) nullFromExtension(s *parser.Schema, result *ConversionResult, at docpath.Route) {
	value, ok := c.extensionFlag(s.Extra, schemautil.ExtensionNullable, result, at)
	if !ok {
		return
	}
	if s.Nullable && !value {
		c.reportDisagreement("nullable", schemautil.ExtensionNullable, result, at)
		return
	}
	deleteExtension(&s.Extra, schemautil.ExtensionNullable)
	if !value {
		return
	}
	// typeForOAS30 writes a type of null alone as an enum, with no nullable.
	becomesEnum := c.isOAS30(result.TargetOASVersion) && typeIsNullAlone(s.Type)
	// The keyword OAS 2.0 lacks, if the source wrote it anyway: AdmitNull
	// writes the spelling the target uses.
	s.Nullable = false

	widened, wrapped := schemautil.AdmitNull(s, result.TargetOASVersion)
	context := "OAS " + result.TargetVersion + " has no 'x-nullable'"
	switch {
	case wrapped:
		c.addInfoWithContext(result, at,
			"'x-nullable: true' replaced by an 'anyOf' of the schema and null",
			context+". A $ref or composition has no type to widen, and may refuse null")
	case widened && becomesEnum:
		c.addInfoWithContext(result, at,
			"'x-nullable: true' dropped: 'type' is null alone, so it already admits null", context)
	case widened && c.isOAS31OrLater(result.TargetOASVersion):
		c.addInfoWithContext(result, at, "'x-nullable: true' replaced by 'null' in 'type'", context)
	case widened:
		c.addInfoWithContext(result, at, "'x-nullable: true' replaced by 'nullable: true'", context)
	case schemautil.EnumRefusesNull(s):
		c.addInfoWithContext(result, at,
			"'x-nullable: true' dropped: the schema has no type, $ref or composition to widen, and 'enum' has no null member, so null is not accepted in either version",
			context+". Add null to 'enum' if it is meant to be accepted")
		return
	default:
		c.addInfoWithContext(result, at,
			"'x-nullable: true' dropped: the schema has no type, $ref or composition, so it already admits null",
			context)
		return
	}
	if schemautil.EnumRefusesNull(s) {
		c.addInfoWithContext(result, at,
			"'enum' has no null member, so null is still not accepted",
			"This matches OAS 2.0, where the enum still applies to null. Add null to 'enum' if it is meant to be accepted")
	}
}

// exampleFromExtension replaces x-example in extra with example, held in field.
// An example of null cannot be told from no example, so it is left as written.
func (c *Converter) exampleFromExtension(extra *map[string]any, field *any, result *ConversionResult, at docpath.Route) {
	v, present := (*extra)[schemautil.ExtensionExample]
	if !present {
		return
	}
	if v == nil {
		c.addIssueWithContext(result, at,
			"'x-example: null' left as an extension",
			"An example of null cannot be written as 'example'")
		return
	}
	*field = v
	deleteExtension(extra, schemautil.ExtensionExample)
	c.addInfoWithContext(result, at, "'x-example' replaced by 'example'",
		fmt.Sprintf("OAS %s has the keyword", result.TargetVersion))
}

// extensionsFromOAS3Keywords writes, in schema and everything nested in it,
// nullable, "null" in type, an anyOf or oneOf of a schema and null, writeOnly
// and deprecated as the extensions OAS 2.0 documents use for them.
func (c *Converter) extensionsFromOAS3Keywords(schema *parser.Schema, held schemaSurvey, result *ConversionResult, path docpath.Route) {
	if !held.oas3Keyword {
		return
	}
	c.writeAsExtensions(schemasHolding(schema, path, func(s *parser.Schema) bool {
		return holdsOAS3KeywordToWrite(s, result.SourceOASVersion)
	}), held, result)
}

// holdsOAS3KeywordToWrite reports whether s, as the source wrote it, is a schema
// that writeAsExtensions changes or reports. An anyOf or oneOf is read by the
// functions writeAsExtensions reads it with, which find the same null member before and
// after the schemas below it are changed.
func holdsOAS3KeywordToWrite(s *parser.Schema, source parser.OASVersion) bool {
	if s.Nullable || s.WriteOnly || s.Deprecated || holdsOAS2KeywordExtension(s) {
		return true
	}
	return s.Ref == "" &&
		(typeListHoldsNull(s.Type) || s.Type == "null" && !schemautil.IsNullOnly(s) || nullAnyOfMember(s.AnyOf, source) != nil ||
			nullAnyOfMember(s.OneOf, source) != nil || refNamesNullMember(s.AnyOf, source) || refNamesNullMember(s.OneOf, source))
}

// writeAsExtensions writes the keywords of each schema of found, deepest last,
// as the extensions that stand for them.
func (c *Converter) writeAsExtensions(found []placedSchema, held schemaSurvey, result *ConversionResult) {
	// A $ref still here has nothing beside it to convert: OAS 3.0 and the older
	// dialects ignore what stands there, and wrapRefsBesideKeywords has moved the
	// $ref of each 3.1 schema whose keywords keep applying. What OAS 2.0 would
	// spell as an extension is dropped, and the extensions are only reported.
	// Beside a $ref whose dialect is not known nothing is dropped, and only a
	// nullable alone there is still to be reported: wrapRefsBesideKeywords has
	// reported every other keyword.
	c.eachBackward(found, result, func(p placedSchema) {
		at := p.at
		if p.schema.Ref != "" {
			switch unknown := c.refSiblingsIn(result.SourceOASVersion, p.schema, held) == refSiblingsUnknown; {
			case !unknown:
				c.dropFlagsBesideRef(p.schema, held, result, at)
			case p.schema.Nullable && !hasAppliedRefSibling(p.schema):
				c.reportUnknownNull(c.dialectOf(p.schema, held), result, at)
			}
			c.reportExtensionsGainedBesideRef(p.schema, result, at)
			return
		}
		c.flagToExtension(&p.schema.Extra, schemautil.ExtensionWriteOnly, "writeOnly", &p.schema.WriteOnly, result, at)
		c.flagToExtension(&p.schema.Extra, schemautil.ExtensionDeprecated, "deprecated", &p.schema.Deprecated, result, at)
		c.nullToExtension(p.schema, c.dialectOf(p.schema, held), result, at)
	})
}

// flagToExtension writes keyword, held in field, as the boolean extension key.
// An extension already there that says otherwise is reported, and both are left
// as written.
func (c *Converter) flagToExtension(extra *map[string]any, key, keyword string, field *bool, result *ConversionResult, at docpath.Route) {
	if !*field {
		if (*extra)[key] == true {
			c.reportGainedMeaning(fmt.Sprintf("'%s: true'", key), fmt.Sprintf("'%s: true'", keyword), result, at)
		}
		return
	}
	if v, present := (*extra)[key]; present && v != true {
		c.addIssueWithContext(result, at,
			fmt.Sprintf("'%s: true' cannot be written as '%s', which already holds %s; left as written", keyword, key, stringutil.RenderValue(v)),
			fmt.Sprintf("OAS 2.0 has no '%s' keyword. Remove the one that is wrong", keyword))
		return
	}
	*field = false
	if *extra == nil {
		*extra = make(map[string]any, 1)
	}
	(*extra)[key] = true
	c.addInfoWithContext(result, at,
		fmt.Sprintf("'%s: true' written as '%s: true'", keyword, key),
		fmt.Sprintf("OAS 2.0 has no '%s' keyword", keyword))
}

// nullAnyOfMember returns the member of an anyOf or oneOf of two that is not the
// schema admitting only null, or nil when it is not of that shape.
//
// The members are read as they are, marks included, so a null member that a
// $ref names is not one: the keyword is then left as written, and the $ref keeps
// its target.
func nullAnyOfMember(anyOf []*parser.Schema, source parser.OASVersion) *parser.Schema {
	if len(anyOf) != 2 || anyOf[0] == nil || anyOf[1] == nil {
		return nil
	}
	first, second := isNullOnlyAt(anyOf[0], source), isNullOnlyAt(anyOf[1], source)
	switch {
	case second && !first:
		return anyOf[0]
	case first && !second:
		return anyOf[1]
	}
	return nil
}

// memberRefusesNull reports whether member, of a oneOf going to OAS 2.0, is known
// to refuse null by its type or enum, or by those of the component a $ref in it
// leads to. Beside a member that admits null, the null member of a oneOf makes
// it refuse null, where that of an anyOf changes nothing.
//
// member may be converted already, where an x-nullable of true stands for the
// null its type admits. OAS 2.0 reads one the source wrote as admitting null too,
// but neither does so beside an enum that refuses null.
func (c *Converter) memberRefusesNull(member *parser.Schema, source parser.OASVersion) bool {
	refuses := func(s *parser.Schema) bool {
		if schemautil.HasNullableExtension(s) && !schemautil.EnumRefusesNull(s) {
			return false
		}
		return refusesNullWithoutConst(s, source)
	}
	if member.Ref != "" {
		// The $ref in member is rewritten already.
		return c.componentRefusesNull(member.Ref, pathutil.RefPrefixDefinitions, refuses)
	}
	return refuses(member)
}

// refusesNullWithoutConst reports whether s is known to refuse null at version by
// its type or enum. It reads no const: OAS 2.0 and 3.0 have none, and whether one
// applies in the source depends on the dialect.
func refusesNullWithoutConst(s *parser.Schema, version parser.OASVersion) bool {
	if s == nil {
		return false
	}
	read := *s
	read.Const = nil
	return schemautil.ReadNull(&read, version) == schemautil.NullRefused
}

// componentRefusesNull reports what refuses says of the component that ref leads
// to, as componentAt finds it, and false where it leads to none. refuses is asked
// once for each component, since its answer can take reading a long type, enum or
// anyOf, so a conversion has to pass the same one every time.
func (c *Converter) componentRefusesNull(ref, prefix string, refuses func(*parser.Schema) bool) bool {
	component := c.componentAt(ref, prefix)
	if component == nil {
		return false
	}
	answer, known := c.refusesNull[component]
	if !known {
		answer = refuses(component)
		c.refusesNull[component] = answer
	}
	return answer
}

// componentAt returns the component schema of the source, one that is no $ref,
// that ref leads to, or nil where it names no component or leads to none. prefix
// is what a $ref to a component begins with in the version ref is written for.
func (c *Converter) componentAt(ref, prefix string) *parser.Schema {
	named := func(prefix string) func(string) (*parser.Schema, bool) {
		return func(ref string) (*parser.Schema, bool) {
			_, target, _ := pathutil.LookupComponent(c.sourceSchemas, ref, prefix)
			return target, target != nil
		}
	}
	target, ok := named(prefix)(ref)
	if !ok {
		return nil
	}
	link := func(s *parser.Schema) (ref, description string) { return s.Ref, "" }
	return c.schemaEnds.follow(target, link, named(pathutil.RefPrefixSchemas)).target
}

// isNullOnlyAt is [schemautil.IsNullOnly] taking no account of a nullable that
// has no effect at source, which this conversion drops.
func isNullOnlyAt(s *parser.Schema, source parser.OASVersion) bool {
	if s.Nullable && !schemautil.NullableApplies(s, source) {
		without := *s
		without.Nullable = false
		s = &without
	}
	return schemautil.IsNullOnly(s)
}

// refNamesNullMember reports whether an anyOf or oneOf is of a schema and null,
// as nullAnyOfMember reads one, but for the mark a $ref of this conversion left on
// the null member.
func refNamesNullMember(anyOf []*parser.Schema, source parser.OASVersion) bool {
	if len(anyOf) != 2 || anyOf[0] == nil || anyOf[1] == nil || !hasRefMark(anyOf[0].Extra) && !hasRefMark(anyOf[1].Extra) {
		return false
	}
	first, second := isNullOnlyAt(withoutRefMarks(anyOf[0]), source), isNullOnlyAt(withoutRefMarks(anyOf[1]), source)
	return first != second
}

// withoutRefMarks returns s, or a shallow copy of it without the marks a $ref
// of this conversion left, for reading what s says.
func withoutRefMarks(s *parser.Schema) *parser.Schema {
	if !hasRefMark(s.Extra) {
		return s
	}
	unmarked := *s
	unmarked.Extra = maps.Clone(s.Extra)
	maps.DeleteFunc(unmarked.Extra, func(key string, _ any) bool { return isRefMark(key) })
	if len(unmarked.Extra) == 0 {
		unmarked.Extra = nil
	}
	return &unmarked
}

// isRefMark reports whether an Extra key is a mark a $ref of this conversion
// left.
func isRefMark(key string) bool {
	return strings.HasPrefix(key, refMarkPrefix)
}

// hasRefMark reports whether extra holds a mark a $ref of this conversion left.
func hasRefMark(extra map[string]any) bool {
	for key := range extra {
		if isRefMark(key) {
			return true
		}
	}
	return false
}

// nullToExtension writes what admits null in s as x-nullable, the reverse of
// [schemautil.AdmitNull]. x-nullable admits null whatever else the schema says
// short of an enum, so it is written only where null is admitted that widely: a
// type that admits it, or an anyOf of a schema and null, with nothing else that
// [schemautil.LeavesNullUnsettled] names. Elsewhere the keywords are left as written,
// and reported, but for an anyOf of a schema and null beside a type, enum or
// const that refuses null, whose null member admits nothing. A oneOf is read as
// an anyOf where memberRefusesNull says its schema refuses null, since the two
// then say the same, and is otherwise left as written and reported in the same
// cases.
//
// OAS 3.0 applies nullable only beside a type in the same Schema Object, so
// without one it had no effect, and it is dropped as in the 3.0 to 3.1
// conversion.
//
// A null that a const refuses is removed with no x-nullable written, since OAS
// 2.0 has no const to refuse it with. A type of null alone stays: without it the
// schema would accept more.
//
// A keyword that dialect, the one s is read by, does not have refuses nothing in
// the source. What an OAS 3.1 or later source says about null in a dialect that
// is not known is not known either, so there every keyword for it, a nullable
// included, is left as written with one report.
func (c *Converter) nullToExtension(s *parser.Schema, dialect string, result *ConversionResult, at docpath.Route) {
	member, keyword, phrase := nullAnyOfMember(s.AnyOf, result.SourceOASVersion), "anyOf", "An 'anyOf' of a schema and null"
	unsureOneOf := false
	if alternative := nullAnyOfMember(s.OneOf, result.SourceOASVersion); alternative != nil && member == nil {
		if c.memberRefusesNull(alternative, result.SourceOASVersion) {
			member, keyword, phrase = alternative, "oneOf", "A 'oneOf' of a schema and null"
		} else {
			unsureOneOf = true
		}
	}
	types := schemautil.GetSchemaTypes(s)
	// A type of null alone, which may name it twice, says nothing x-nullable could
	// stand in for.
	nullOnly := len(types) > 0 && !slices.ContainsFunc(types, func(t string) bool { return t != "null" })
	typeNull := !nullOnly && slices.Contains(types, "null")
	unknown := c.isOAS31OrLater(result.SourceOASVersion) && draftOf(dialect) == draftUnknown
	anyOfNamed, oneOfNamed := refNamesNullMember(s.AnyOf, result.SourceOASVersion), refNamesNullMember(s.OneOf, result.SourceOASVersion)
	if unknown && (s.Nullable || typeNull || member != nil || unsureOneOf || anyOfNamed || oneOfNamed ||
		nullOnly && !schemautil.IsNullOnly(withoutRefMarks(s))) {
		c.reportUnknownNull(dialect, result, at)
		return
	}
	if s.Nullable && !schemautil.NullableApplies(s, result.SourceOASVersion) {
		s.Nullable = false
		message, context := nullableWithoutEffect(result)
		c.addInfoWithContext(result, at, message, context)
	}
	source := withoutUnreadKeywords(s, dialect)
	if keyword == "oneOf" {
		// Read as an anyOf of a schema and null, which leaves nothing unsettled.
		read := *source
		read.OneOf = nil
		source = &read
	}
	if unsureOneOf {
		c.reportUnsureOneOf(source, result, at)
	}

	c.reportGainedNull(s, source, unknown, result, at)

	if !s.Nullable && !typeNull && (member == nil || nullOnly) {
		// What refuses null does so whatever the null member says.
		if schemautil.ReadNull(source, result.SourceOASVersion) != schemautil.NullRefused {
			c.reportNamedNullMembers(anyOfNamed, oneOfNamed, result, at)
		}
		return
	}
	refused := schemautil.ConstRefusesNull(source, result.SourceOASVersion)

	// The keywords beside it that x-nullable would override. An anyOf with a
	// member is one of a schema and null, which is not among them.
	composed := schemautil.LeavesNullUnsettled(source, result.SourceOASVersion)
	if composed && typeNull {
		// Only the null in type can go. The anyOf or oneOf stays as written.
		member = nil
	}
	// A null that is only removed leaves what stands beside it as it was, but an
	// anyOf becomes an allOf, which may be there already.
	removable := refused && member == nil
	if composed && !removable || !schemautil.TypeAdmitsNull(s, result.SourceOASVersion) {
		switch {
		case s.Nullable || typeNull:
			c.addIssueWithContext(result, at,
				"Schema admits null only where its other keywords do; left as written",
				"'x-nullable' would admit null whatever the schema's $ref, $dynamicRef, allOf, anyOf, oneOf, not or if say, so it cannot stand in here")
		case schemautil.ReadNull(source, result.SourceOASVersion) == schemautil.NullUnsettled:
			c.reportNullLeftOpen(phrase, keyword, result, at)
		}
		return
	}

	// Null is admitted here unless the const or the enum refuses it.
	if v, present := s.Extra[schemautil.ExtensionNullable]; present && v != true && !refused {
		if schemautil.EnumRefusesNull(s) {
			c.addIssueWithContext(result, at,
				fmt.Sprintf("Null, which 'enum' refuses, cannot be written as 'x-nullable', which already holds %s; left as written", stringutil.RenderValue(v)),
				"The enum refuses null whatever 'x-nullable' says. Remove 'x-nullable' to let the keywords for null be converted")
			return
		}
		c.addIssueWithContext(result, at,
			fmt.Sprintf("Schema admits null, which cannot be written as 'x-nullable', which already holds %s; left as written", stringutil.RenderValue(v)),
			"OAS 2.0 has no keyword for null. Remove the one that is wrong")
		return
	}

	written, dropped := "'nullable: true' written as 'x-nullable: true'", ""
	if typeNull {
		kept := slices.DeleteFunc(slices.Clone(types), func(t string) bool { return t == "null" })
		if len(kept) == 1 {
			s.Type = kept[0]
		} else {
			s.Type = stringsToAny(kept)
		}
		written, dropped = "'null' in 'type' written as 'x-nullable: true'", "'null' in 'type' removed"
	}
	if member != nil {
		if keyword == "oneOf" {
			s.OneOf = nil
		} else {
			s.AnyOf = nil
		}
		if len(member.AllOf) > 0 && onlyAllOf(*member) {
			s.AllOf = member.AllOf
		} else {
			s.AllOf = []*parser.Schema{member}
		}
		written = phrase + " written as 'allOf' with 'x-nullable: true'"
		dropped = phrase + " written as 'allOf'"
	}
	if refused {
		c.addInfoWithContext(result, at,
			dropped+", with no 'x-nullable: true' written, since 'const' is not null and refuses null",
			fmt.Sprintf("OAS %s applies 'const' whatever the other keywords admit", quoted(result.SourceVersion)))
		return
	}
	s.Nullable = false
	if s.Extra == nil {
		s.Extra = make(map[string]any, 1)
	}
	s.Extra[schemautil.ExtensionNullable] = true
	c.addInfoWithContext(result, at, written, "OAS 2.0 has no keyword for null")
}

// reportGainedNull reports an x-nullable of true that s wrote itself, where the
// output admits null by it and source, which is s as its dialect reads it, may not.
// unknown says that the dialect is not known.
func (c *Converter) reportGainedNull(s, source *parser.Schema, unknown bool, result *ConversionResult, at docpath.Route) {
	// Nothing is gained where the output refuses null whatever x-nullable says.
	if !schemautil.HasNullableExtension(s) || schemautil.ReadNull(s, result.TargetOASVersion) == schemautil.NullRefused {
		return
	}
	reading := schemautil.ReadNull(source, result.SourceOASVersion)
	if unknown && reading == schemautil.NullRefused {
		// The keyword that refuses null may be one the dialect does not have.
		reading = schemautil.NullUnsettled
	}
	switch reading {
	case schemautil.NullRefused:
		c.reportGainedMeaning("'x-nullable: true'", "admitting null", result, at)
	case schemautil.NullUnsettled:
		c.addIssueWithContext(result, at,
			"'x-nullable: true' left as written, which OAS 2.0 reads as admitting null whatever the schema's other keywords refuse",
			noExtensionMeaning)
	}
}

// reportUnsureOneOf reports the oneOf of s, of a schema and null, whose schema
// memberRefusesNull does not find to refuse null, so that it is left as written.
// The keywords beside it are read first, as beside an anyOf: where they refuse
// null the oneOf says nothing about it.
func (c *Converter) reportUnsureOneOf(s *parser.Schema, result *ConversionResult, at docpath.Route) {
	beside := *s
	beside.OneOf = nil
	switch schemautil.ReadNull(&beside, result.SourceOASVersion) {
	case schemautil.NullAdmitted:
		c.addIssueWithContext(result, at,
			"A 'oneOf' of a schema and null left as written, since that schema may admit null, which the 'oneOf' would then refuse",
			"OAS 2.0 defines no 'oneOf'. An 'anyOf' in the source admits null either way, and is written as 'x-nullable: true'")
	case schemautil.NullUnsettled:
		c.reportNullLeftOpen("A 'oneOf' of a schema and null", "oneOf", result, at)
	}
}

// reportNullLeftOpen reports an anyOf or oneOf of a schema and null, whichever
// keyword names, that is left as written for what stands beside it.
func (c *Converter) reportNullLeftOpen(phrase, keyword string, result *ConversionResult, at docpath.Route) {
	c.addIssueWithContext(result, at,
		phrase+" left as written, since the keywords beside it leave open whether null is admitted",
		"OAS 2.0 defines no '"+keyword+"', and 'x-nullable' would admit null whatever the $dynamicRef, allOf, oneOf, not or if beside it say, so it cannot stand in here")
}

// reportNamedNullMembers reports the anyOf and the oneOf of a schema and null that
// are left as written so that a $ref keeps its target.
func (c *Converter) reportNamedNullMembers(anyOf, oneOf bool, result *ConversionResult, at docpath.Route) {
	report := func(phrase, keyword string) {
		c.addIssueWithContext(result, at,
			phrase+" of a schema and null left as written, since a $ref points to its null member, which 'x-nullable: true' would leave nothing to point to",
			fmt.Sprintf("OAS 2.0 defines no '%s'. Point the $ref at a schema of its own to let the '%s' become 'x-nullable'", keyword, keyword))
	}
	if anyOf {
		report("An 'anyOf'", "anyOf")
	}
	if oneOf {
		report("A 'oneOf'", "oneOf")
	}
}

// reportUnknownNull reports the keywords for null of a schema whose dialect is
// not known, which are left as written.
func (c *Converter) reportUnknownNull(dialect string, result *ConversionResult, at docpath.Route) {
	c.addIssueWithContext(result, at,
		fmt.Sprintf("Keywords for null left as written: the converter does not know the dialect '%s', so it cannot tell whether null is admitted", quotedRef(dialect)),
		"OAS 2.0 documents admit null with 'x-nullable: true'. Write it in the output if null is meant to be accepted, or name a dialect the converter knows")
}

// nullableWithoutEffect returns the report of a nullable that had no effect in
// the source and is dropped, where the output would admit null by it: only OAS
// 3.0 has the keyword, and applies it only beside a type.
func nullableWithoutEffect(result *ConversionResult) (message, context string) {
	if result.SourceOASVersion >= parser.OASVersion310 {
		return "'nullable: true' dropped, where it had no effect",
			fmt.Sprintf("OAS %s has no 'nullable' keyword, and admits null with \"null\" in 'type'", quoted(result.SourceVersion))
	}
	if result.SourceOASVersion < parser.OASVersion300 {
		return "'nullable: true' dropped, where it had no effect",
			"OAS 2.0 has no 'nullable' keyword, and its documents admit null with 'x-nullable: true'"
	}
	return "'nullable: true' without 'type' dropped, where it had no effect",
		"OAS 3.0 applies 'nullable' only beside 'type' in the same Schema Object"
}

// dropFlagsBesideRef drops the nullable, writeOnly and deprecated beside the
// $ref of s, which had no effect in the source: OAS 3.0 ignores a keyword
// beside a $ref, as does an OAS 3.1 dialect up to draft-07, OAS 3.1 has no
// nullable, and a 3.1 writeOnly or deprecated that applied there has moved the
// $ref into an allOf. OAS 2.0 has none of the three, and
// the extensions that spell them are read beside a $ref by tools such as
// go-swagger, so writing one would give the schema a meaning it did not have.
func (c *Converter) dropFlagsBesideRef(s *parser.Schema, held schemaSurvey, result *ConversionResult, at docpath.Route) {
	if s.Nullable && c.isOAS31OrLater(result.SourceOASVersion) {
		s.Nullable = false
		message, context := nullableWithoutEffect(result)
		c.addInfoWithContext(result, at, message, context)
	}
	for _, f := range []struct {
		keyword string
		field   *bool
	}{{"nullable", &s.Nullable}, {"writeOnly", &s.WriteOnly}, {"deprecated", &s.Deprecated}} {
		if !*f.field {
			continue
		}
		*f.field = false
		c.addInfoWithContext(result, at,
			fmt.Sprintf("'%s: true' beside a $ref dropped, where it had no effect", f.keyword),
			fmt.Sprintf("%s ignores a keyword beside a $ref, and OAS 2.0 has no '%s'",
				c.refSiblingIgnorer(result.SourceOASVersion, quoted(result.SourceVersion), s, held), f.keyword))
	}
}

// reportExtensionsGainedBesideRef reports the x-nullable, x-write-only and
// x-deprecated an OAS 3.x source writes beside a $ref, where OAS 3.x gives them
// no meaning. OAS 2.0 ignores them there too, but go-swagger reads them there,
// so they are left as written and what such a tool would take them to say is
// reported.
func (c *Converter) reportExtensionsGainedBesideRef(s *parser.Schema, result *ConversionResult, at docpath.Route) {
	for _, e := range []struct{ key, meaning string }{
		{schemautil.ExtensionNullable, "admitting null"},
		{schemautil.ExtensionWriteOnly, "'writeOnly: true'"},
		{schemautil.ExtensionDeprecated, "'deprecated: true'"},
	} {
		if s.Extra[e.key] != true {
			continue
		}
		c.addIssueWithContext(result, at,
			fmt.Sprintf("'%s: true' beside a $ref left as written: OAS 2.0 ignores it there, and tools that read it beside a $ref, such as go-swagger, take it as %s", e.key, e.meaning),
			noExtensionMeaning)
	}
}

// reportGainedMeaning reports an extension an OAS 3.x source writes where it
// says nothing, but where OAS 2.0 reads it as a keyword. It is left as written,
// as this package leaves what it cannot convert, and the report says what the
// output now means that the source did not.
func (c *Converter) reportGainedMeaning(extension, meaning string, result *ConversionResult, at docpath.Route) {
	c.addIssueWithContext(result, at,
		fmt.Sprintf("%s left as written, which OAS 2.0 reads as %s though the source does not say so", extension, meaning),
		noExtensionMeaning)
}

// noExtensionMeaning is the context of a report on an extension an OAS 3.x
// source writes.
const noExtensionMeaning = "OAS 3.x gives the extension no meaning. Remove it if that is not meant"

// onlyAllOf reports whether s holds an allOf and nothing else.
func onlyAllOf(s parser.Schema) bool {
	s.AllOf = nil
	return reflect.ValueOf(s).IsZero()
}

// stringsToAny returns types as the []any a decoded type list is.
func stringsToAny(types []string) []any {
	out := make([]any, len(types))
	for i, t := range types {
		out[i] = t
	}
	return out
}

// exampleToExtension writes example, held in field, as x-example. An x-example
// already there that says otherwise is reported, and both are left as written.
//
// examples is the map beside it, which says the example too where one of its
// values is the one x-example holds.
func (c *Converter) exampleToExtension(extra *map[string]any, field *any, examples map[string]*parser.Example, result *ConversionResult, at docpath.Route) {
	if *field == nil {
		if v := (*extra)[schemautil.ExtensionExample]; v != nil && !namesExample(examples, v) {
			c.reportGainedMeaning("'x-example'", "the example", result, at)
		}
		return
	}
	if v, present := (*extra)[schemautil.ExtensionExample]; present && !equalutil.JSONEqual(v, *field) {
		c.addIssueWithContext(result, at,
			"'example' cannot be written as 'x-example', which already holds another value; left as written",
			"OAS 2.0 has no 'example' here. Remove the one that is wrong")
		return
	}
	if *extra == nil {
		*extra = make(map[string]any, 1)
	}
	(*extra)[schemautil.ExtensionExample] = *field
	*field = nil
	c.addInfoWithContext(result, at, "'example' written as 'x-example'", "OAS 2.0 has no 'example' here")
}

// namesExample reports whether one of examples holds value.
func namesExample(examples map[string]*parser.Example, value any) bool {
	for _, example := range examples {
		if v, ok := exampleValue(example); ok && equalutil.JSONEqual(v, value) {
			return true
		}
	}
	return false
}

// examplesToExtension writes the examples map of a parameter or header, which
// OAS 2.0 has no field for. One named example holding a value is written as
// x-example, which chooses nothing for the author. Any other map is reported as
// dropped, since x-example holds one value and keeping one of several would
// choose, and x-example has no place for the form of an example given by $ref or
// with an external or serialized value.
func (c *Converter) examplesToExtension(examples map[string]*parser.Example, extra *map[string]any, subject string, result *ConversionResult, path docpath.Route) {
	if len(examples) == 0 {
		return
	}
	_, held := (*extra)[schemautil.ExtensionExample]
	if len(examples) == 1 && !held {
		for name, example := range examples {
			value, ok := exampleValue(example)
			if !ok {
				break
			}
			if *extra == nil {
				*extra = make(map[string]any, 1)
			}
			(*extra)[schemautil.ExtensionExample] = parser.DeepCopyExtensionValue(value)
			message := fmt.Sprintf("The one named example '%s' written as 'x-example'", quotedName(name))
			if example.Summary != "" || example.Description != "" {
				message += ", without its summary and description"
			}
			c.addInfoWithContext(result, path, message, "OAS 2.0 has no 'examples' here, and 'x-example' holds one value")
			return
		}
	}
	context := "Give it an 'example' to keep one value, which is written as 'x-example'"
	if held {
		context = "'x-example' holds one value, and one is already there"
	}
	c.addIssueWithContext(result, path,
		fmt.Sprintf("'examples' dropped, with %d named example(s): an OAS 2.0 %s has no field for them", len(examples), subject),
		context)
}

// exampleValue returns the value an Example Object holds in the document,
// dataValue taking the place of value from OAS 3.2. It reports false for one
// given by $ref, and for one with an external or a serialized value, though a
// dataValue stands beside it.
func exampleValue(example *parser.Example) (any, bool) {
	if example == nil || example.Ref != "" || example.ExternalValue != "" || example.SerializedValue != "" {
		return nil, false
	}
	if example.DataValue != nil {
		return example.DataValue, true
	}
	return example.Value, example.Value != nil
}

// typeListHoldsNull reports whether typ, a schema's `type`, is a list naming
// null. It allocates nothing, since it runs on every schema of a conversion.
func typeListHoldsNull(typ any) bool {
	switch t := typ.(type) {
	case []any:
		return slices.Contains(t, any("null"))
	case []string:
		return slices.Contains(t, "null")
	}
	return false
}
