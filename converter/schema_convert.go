// This file implements schema conversion between OAS 2.0 and OAS 3.x formats.

package converter

import (
	"fmt"
	"maps"
	"slices"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// The schema-or-bool field names, spelled once. parser models each of these as
// *Schema, []*Schema or bool, and the conversions name them in diagnostics, so
// the string appears in several places and has to agree in all of them.
const (
	fieldItems                 = "items"
	fieldPrefixItems           = "prefixItems"
	fieldAdditionalItems       = "additionalItems"
	fieldAdditionalProperties  = "additionalProperties"
	fieldUnevaluatedItems      = "unevaluatedItems"
	fieldUnevaluatedProperties = "unevaluatedProperties"
	fieldExclusiveMaximum      = "exclusiveMaximum"
	fieldExclusiveMinimum      = "exclusiveMinimum"
)

// fileToBinaryString rewrites an OAS 2.0 file, a type no OAS 3.x version defines,
// as type: string with format: binary. That is how OAS 3.0 describes a binary file,
// and it is written at every 3.x target. A format this replaces is reported at path.
// Any other schema is left alone.
func (c *Converter) fileToBinaryString(schema *parser.Schema, result *ConversionResult, path docpath.Route) {
	if schema.Type != typeFile {
		return
	}
	if schema.Format != "" && schema.Format != formatBinary {
		c.addInfoWithContext(result, path,
			fmt.Sprintf("'format: %s' replaced by 'format: %s'", quoted(schema.Format), formatBinary),
			fmt.Sprintf("OAS %s has no type 'file': it is written as 'type: string' with 'format: %s'", result.TargetVersion, formatBinary))
	}
	schema.Type = "string"
	schema.Format = formatBinary
}

// oas2ResponseSchema returns the schema of an OAS 2.0 response with a file rewritten
// by fileToBinaryString. OAS 2.0 allows that type at the root of a response schema
// and in no other Schema Object. A file is rewritten on a shallow copy, so the
// source document keeps what it holds, and a type beside a $ref, which OAS 2.0
// ignores, is left for dropIgnoredRefSiblings.
func (c *Converter) oas2ResponseSchema(schema *parser.Schema, result *ConversionResult, path docpath.Route) *parser.Schema {
	if schema.Type != typeFile || schema.Ref != "" {
		return schema
	}
	file := *schema
	c.fileToBinaryString(&file, result, path)
	return &file
}

// convertOAS2SchemaToOAS3 converts an OAS 2.0 schema to OAS 3.x format
func (c *Converter) convertOAS2SchemaToOAS3(schema *parser.Schema, targetVersion parser.OASVersion, result *ConversionResult, path docpath.Route) *parser.Schema {
	if schema == nil {
		return nil
	}

	// Deep copy to avoid mutations
	converted := schema.DeepCopy()

	// Rewrite all $ref paths from OAS 2.0 to OAS 3.x format, and promote the
	// OAS 2.0 bare-string discriminator to the OAS 3.x object form
	rewrite := c.oas2RefRewriter()
	held := surveySchemas(converted, result, func(s *parser.Schema) {
		rewriteOwnRefs(s, rewrite)
		discriminatorToObjectForm(s)
	})

	// Before the tuple rewrite, so paths name what was written, and the keywords
	// beside a $ref first, since an x-nullable rewrite can move the $ref.
	c.dropIgnoredRefSiblings(converted, held, result, path, c.whyOAS2RefSiblingsApply(held, result))
	c.reportOptionalDiscriminators(converted, held, result, path)
	// Found before the extensions, since an x-nullable moves schemas, and written
	// after them, since one becomes part of the type or the pair.
	types := c.typesForOAS30(converted, held, result, path)
	pairs := readAndWriteOnlySchemas(converted, held, path)
	c.keywordsFromOAS2Extensions(converted, held, result, path)
	c.reportReadOnlyAndWriteOnly(pairs, result)
	c.spellTypesForOAS30(types, held, nil, result)

	dropArrayValuedSchemaOrBool(c, converted, result, path)

	// For OAS 3.1+, convert boolean exclusiveMaximum/exclusiveMinimum to numeric form
	if c.isOAS31OrLater(targetVersion) {
		fixSchemaExclusiveMinMaxForOAS31(c, converted, result, path)
		tupleToPrefixItems(c, converted, result, path)
	} else {
		tupleForOAS30(c, converted, nil, result, path, draft4Tuple)
	}

	return converted
}

// dropArrayValuedSchemaOrBool clears the schema-or-bool fields that no dialect
// lets hold an array, reporting each one.
//
// Two of the five are handled elsewhere and are not touched here. `items` takes
// an array in OAS 2.0, where it spells a tuple, and 3.1 moves those positions to
// prefixItems: see tupleToPrefixItems and tupleForOAS30. `additionalItems` is
// cleared by those same functions, which know whether a tuple beside it makes it
// live. The three that remain take a schema or a boolean in draft 4 and in
// 2020-12 alike, so an array says nothing in the source and would say nothing in
// the output. The parser
// still decodes one, because these fields are `any` and it is permissive, which
// is how such values reach a conversion at all.
func dropArrayValuedSchemaOrBool(c *Converter, schema *parser.Schema, result *ConversionResult, path docpath.Route) {
	walkSchemas(schema, func(s *parser.Schema) { dropOwnArrayValues(c, s, result, path) })
}

// dropOwnArrayValues is dropArrayValuedSchemaOrBool for s alone, and nothing
// nested in it.
func dropOwnArrayValues(c *Converter, s *parser.Schema, result *ConversionResult, path docpath.Route) {
	drop := func(field string, value any) (any, bool) {
		arr, ok := value.([]*parser.Schema)
		if !ok {
			return value, false
		}
		c.addIssueWithContext(result, path,
			fmt.Sprintf("Schema holds a %d element array in '%s', which no OAS version accepts there; dropped", len(arr), field),
			fmt.Sprintf("'%s' takes a schema or a boolean in every JSON Schema dialect the OAS versions use. Describe the constraint with a single schema", field))
		return nil, true
	}

	if v, dropped := drop(fieldAdditionalProperties, s.AdditionalProperties); dropped {
		s.AdditionalProperties = v
	}
	if v, dropped := drop(fieldUnevaluatedItems, s.UnevaluatedItems); dropped {
		s.UnevaluatedItems = v
	}
	if v, dropped := drop(fieldUnevaluatedProperties, s.UnevaluatedProperties); dropped {
		s.UnevaluatedProperties = v
	}
}

// tupleToPrefixItems rewrites the OAS 2.0 tuple spelling of `items` into the one
// OAS 3.1 and later use. Both versions can express a tuple, so nothing is lost
// and nothing is reported: 2.0 takes `items` from JSON Schema draft 4, where an
// array of schemas constrains each position, and 3.1 inherits 2020-12, where
// `prefixItems` holds those positions and `items` constrains whatever follows
// them.
//
// draft 4 gives that trailing role to `additionalItems`, so it moves to `items`.
// Absent stays absent, which in both dialects means anything may follow.
func tupleToPrefixItems(c *Converter, schema *parser.Schema, result *ConversionResult, path docpath.Route) {
	walkSchemas(schema, func(s *parser.Schema) {
		tuple, ok := s.Items.([]*parser.Schema)
		if !ok {
			// draft 4 ignores additionalItems unless items is an array, so
			// dropping it here says exactly what the source said, and no OAS 3.x
			// version has the keyword to carry it anyway.
			//
			// Silent even when it holds an array, which is reported below in the
			// tuple case. The difference is not the value but whether the field
			// was doing anything: beside a single-schema items it constrains
			// nothing, so there is no loss to announce.
			s.AdditionalItems = nil
			return
		}
		s.PrefixItems = tuple

		// additionalItems takes a schema or a bool in draft 4, never an array,
		// so a source holding one is malformed. It cannot move to `items`, which
		// 2020-12 also requires to be a schema, and carrying it across would put
		// an array back in the field this conversion exists to clear.
		if rest, isTuple := s.AdditionalItems.([]*parser.Schema); isTuple {
			c.addIssueWithContext(result, path,
				fmt.Sprintf("Schema holds a %d element array in 'additionalItems', which no OAS version accepts there; dropped", len(rest)),
				"JSON Schema draft 4 takes a schema or a boolean in 'additionalItems', and 2020-12 requires 'items' to be a schema, so there is nothing to convert this into. Describe what follows the tuple with a single schema")
			s.Items = nil
		} else {
			s.Items = s.AdditionalItems
		}
		s.AdditionalItems = nil
	})
}

// tupleForOAS30 removes tuple-form `items`, which OAS 3.0 forbids: "Value MUST
// be an object and not an array". 3.0 has no positional array validation at all,
// so unless the tuple collapses (see uniformTupleElement) the positions cannot
// come across and the loss is reported.
//
// What is left behind is weaker than the source rather than different from it:
// an array whose elements are unconstrained accepts everything the tuple
// accepted. minItems and maxItems are untouched, so the length constraints
// survive even when the positions do not.
// tupleSource names the keywords the source document used for a tuple and for
// the constraint on the elements past it, so a diagnostic quotes what the author
// wrote rather than the draft 4 spelling prefixItemsToTuple may have produced.
type tupleSource struct {
	tuple           string
	trailing        string
	tupleAdvice     string
	trailingAdvice  string
	malformedAdvice string
}

var (
	draft4Tuple = tupleSource{
		tuple:           fieldItems,
		trailing:        fieldAdditionalItems,
		tupleAdvice:     "OAS 3.0 requires 'items' to be a single schema, so it cannot say what belongs at each position. Convert to OAS 3.1 or later to keep the tuple as 'prefixItems', or describe the array with one schema that admits every position",
		trailingAdvice:  "draft 4 uses 'additionalItems' to constrain the elements past a tuple. OAS 3.0 has no tuple to qualify and no such keyword, so the constraint cannot come across. Convert to OAS 3.1 or later, where it becomes 'items' beside 'prefixItems'",
		malformedAdvice: "JSON Schema draft 4 takes a schema or a boolean in 'additionalItems', and OAS 3.0 has no such keyword at all. Describe what follows the tuple with a single schema, at OAS 3.1 or later where it becomes 'items' beside 'prefixItems'",
	}
	prefixItemsTuple = tupleSource{
		tuple:           fieldPrefixItems,
		trailing:        fieldItems,
		tupleAdvice:     "OAS 3.0 requires 'items' to be a single schema and has no 'prefixItems', so it cannot say what belongs at each position. Describe the array with one schema that admits every position, or keep the document at OAS 3.1 or later",
		trailingAdvice:  "JSON Schema 2020-12 constrains the elements past 'prefixItems' with 'items'. OAS 3.0 has no tuple for it to qualify, so the constraint cannot come across. Describe the array with one schema that admits every position",
		malformedAdvice: "JSON Schema 2020-12 requires 'items' to be a schema. Describe what follows the listed positions with a single schema",
	}
)

func tupleForOAS30(c *Converter, schema *parser.Schema, holders unevaluatedHolders, result *ConversionResult, path docpath.Route, src tupleSource) {
	walkSchemas(schema, func(s *parser.Schema) {
		tuple, ok := s.Items.([]*parser.Schema)
		if !ok {
			// Ignored by draft 4 without an array items, and not a field OAS 3.0
			// has: see tupleToPrefixItems.
			s.AdditionalItems = nil
			return
		}

		if uniform, ok := uniformTupleElement(s, tuple, c.moved); ok {
			// Nothing is reported here, including an array in additionalItems,
			// which the branch below does report. The rule is the same in both:
			// report a malformed value only where it was doing something. A
			// collapse by maxItems means no element past the tuple can exist, so
			// additionalItems constrains nothing whatever it holds, and the other
			// two collapses only happen when it is absent, false, or the same
			// schema as the positions. Inert in every case.
			//
			// `additionalItems: false` capped the array at the tuple's length, and
			// collapsing keeps only the element schema. Without the cap the output
			// accepts any number of them, so it moves to maxItems, which OAS 3.0
			// does have. The other two collapse justifications need nothing: a
			// maxItems bound is already present, and an additionalItems equal to
			// the positions was never a bound at all.
			if b, isBool := s.AdditionalItems.(bool); isBool && !b && s.MaxItems == nil {
				bound := len(tuple)
				s.MaxItems = &bound
			}
			// The positions, and a trailing schema equal to them, are this one
			// schema from here on, so a $ref into any of them names it.
			for _, elem := range tuple[1:] {
				c.moved.carry(elem, uniform)
			}
			if trailing, ok := s.AdditionalItems.(*parser.Schema); ok && c.moved.equal(uniform, trailing) {
				c.moved.carry(trailing, uniform)
			}
			s.Items = uniform
			s.AdditionalItems = nil
			return
		}

		// additionalItems is live here, because a tuple sits beside it, and OAS
		// 3.0 has neither the tuple nor the keyword. Dropping it is a second
		// loss and is reported as one: the tuple message above speaks only for
		// the positions.
		if rest, isArray := s.AdditionalItems.([]*parser.Schema); isArray {
			// Malformed as well as unconvertible, and said so, matching how
			// tupleToPrefixItems reports the same value.
			c.addIssueWithContext(result, path,
				fmt.Sprintf("Schema holds a %d element array in '%s', which no OAS version accepts there; dropped", len(rest), src.trailing),
				src.malformedAdvice)
		} else if s.AdditionalItems != nil {
			c.addIssueWithContext(result, path,
				fmt.Sprintf("Schema uses '%s' to constrain the elements past a tuple, which OAS 3.0 cannot express; dropped along with the tuple it qualified", src.trailing),
				src.trailingAdvice)
		} else {
			c.reportEveryItem(s, len(tuple), holders, result)
		}

		// Not a missing one, which would trade a forbidden tuple for a missing
		// required field.
		s.Items = anyItems()
		s.AdditionalItems = nil
		c.addIssueWithContext(result, path,
			fmt.Sprintf("Schema uses a %d element tuple in '%s', which OAS 3.0 forbids; positional element schemas dropped", len(tuple), src.tuple),
			src.tupleAdvice)
	})
}

// anyItems returns the items of an OAS 3.0 array whose elements nothing
// constrains: the empty schema, which accepts everything. OAS 3.0 says "items
// MUST be present if type is 'array'".
func anyItems() *parser.Schema { return &parser.Schema{} }

// uniformTupleElement reports the single schema a tuple is equivalent to, when
// it has one. A tuple whose positions all carry the same schema says no more
// than that schema applied to every element, PROVIDED nothing longer than the
// tuple can slip past with a different shape.
//
// Three ways that is guaranteed: maxItems stops the array at or before the last
// tuple position, additionalItems forbids anything after it, or additionalItems
// repeats the same schema.
//
// A bare-boolean element is refused even when uniform, because OAS 3.0 has no
// boolean schema form and collapsing to one would trade an invalid tuple for an
// invalid `items`.
func uniformTupleElement(s *parser.Schema, tuple []*parser.Schema, moved *movedRefs) (*parser.Schema, bool) {
	if len(tuple) == 0 {
		return nil, false
	}

	first := tuple[0]
	if first == nil {
		return nil, false
	}
	if _, isBool := first.IsBool(); isBool {
		return nil, false
	}
	for _, elem := range tuple[1:] {
		if !moved.equal(first, elem) {
			return nil, false
		}
	}

	switch {
	case s.MaxItems != nil && *s.MaxItems <= len(tuple):
		return first, true
	case s.AdditionalItems == nil:
		// draft 4 lets anything follow the tuple, so a single schema would say
		// more than the source did.
		return nil, false
	default:
		if b, ok := s.AdditionalItems.(bool); ok && !b {
			return first, true
		}
		if rest, ok := s.AdditionalItems.(*parser.Schema); ok && moved.equal(first, rest) {
			return first, true
		}
		return nil, false
	}
}

// discriminatorToObjectForm clears StringForm on the discriminator s itself
// holds, so it serializes as an OAS 3.x object. The property name carries over
// unchanged; only the spelling differs between dialects.
func discriminatorToObjectForm(s *parser.Schema) {
	if s.Discriminator != nil {
		s.Discriminator.StringForm = false
	}
}

// discriminatorToStringForm sets StringForm on every discriminator in the
// schema tree so they serialize as OAS 2.0 bare strings. OAS 2.0 spells the
// discriminator as a bare string with no object to hang anything off, so both
// the 3.x mapping and any specification extensions are dropped and reported.
func discriminatorToStringForm(c *Converter, schema *parser.Schema, result *ConversionResult, path docpath.Route) {
	walkSchemas(schema, func(s *parser.Schema) {
		d := s.Discriminator
		if d == nil {
			return
		}
		if len(d.Mapping) > 0 {
			c.addIssueWithContext(result, path,
				"Schema discriminator uses 'mapping' which has no OAS 2.0 equivalent; mapping dropped",
				"OAS 2.0 resolves the discriminator by schema name only; rename the target definitions to match the discriminator values")
			d.Mapping = nil
		}
		// defaultMapping (OAS 3.2+) has no OAS 2.0 equivalent either, and unlike
		// mapping it names a single fallback schema, so losing it changes which
		// schema validates a payload with no discriminating value. Reported and
		// cleared here rather than left set: the string form drops it on
		// serialization regardless, and dropping it silently is the defect issue
		// #397 is about.
		if d.DefaultMapping != "" {
			c.addIssueWithContext(result, path,
				fmt.Sprintf("Schema discriminator uses 'defaultMapping' (%s) which has no OAS 2.0 equivalent; defaultMapping dropped", quotedRef(d.DefaultMapping)),
				"OAS 2.0 has no fallback for a missing or unmapped discriminator value; describe the fallback schema explicitly in the enclosing definition")
			d.DefaultMapping = ""
		}
		if len(d.Extra) > 0 {
			c.addIssueWithContext(result, path,
				fmt.Sprintf("Schema discriminator carries extensions (%s) which have no OAS 2.0 equivalent; extensions dropped",
					quotedNames(slices.Sorted(maps.Keys(d.Extra)), ", ")),
				"OAS 2.0 spells the discriminator as a bare string, so it has no object to hold extensions; move them onto the enclosing Schema Object, which does accept them")
			d.Extra = nil
		}
		d.StringForm = true
	})
}

// fixSchemaExclusiveMinMaxForOAS31 recursively converts boolean exclusiveMaximum/exclusiveMinimum
// to OAS 3.1+ numeric semantics (number replaces boolean+maximum pair).
// Schemas with a $ref are skipped -- they are resolved separately.
// Warnings are emitted for malformed constraints (true with no bound).
func fixSchemaExclusiveMinMaxForOAS31(c *Converter, schema *parser.Schema, result *ConversionResult, path docpath.Route) {
	if schema == nil {
		return
	}
	fixExclusiveBoundsOAS31(c, schema, result, path, &docpath.Path{}, make(map[*parser.Schema]bool))
}

// fixExclusiveBoundsOAS31 is fixSchemaExclusiveMinMaxForOAS31 for the schema at
// locates under base, written out only for a warning.
//
// It walks the subschema keywords itself rather than through walkSchemasTrail
// because it leaves a schema holding a $ref, and everything below it, alone,
// and visits a schema reached more than once only the first time. Both callers
// pass a schema built by DeepCopy, which shares no schema between positions, so
// the order a map of subschemas is ranged in decides nothing.
func fixExclusiveBoundsOAS31(c *Converter, schema *parser.Schema, result *ConversionResult, base docpath.Route, at *docpath.Path, visited map[*parser.Schema]bool) {
	if schema == nil || visited[schema] || schema.Ref != "" {
		return
	}
	visited[schema] = true

	if v, ok := schema.ExclusiveMaximum.(bool); ok {
		if v && schema.Maximum != nil {
			schema.ExclusiveMaximum = *schema.Maximum
			schema.Maximum = nil
		} else if v {
			c.addIssueWithContext(result, at.RouteUnder(base),
				"Schema has 'exclusiveMaximum: true' but no 'maximum' value; constraint dropped in OAS 3.1 conversion",
				"Add a 'maximum' value to preserve this exclusive boundary in OAS 3.1")
			schema.ExclusiveMaximum = nil
		} else {
			// false -- remove the no-op keyword
			schema.ExclusiveMaximum = nil
		}
	}
	if v, ok := schema.ExclusiveMinimum.(bool); ok {
		if v && schema.Minimum != nil {
			schema.ExclusiveMinimum = *schema.Minimum
			schema.Minimum = nil
		} else if v {
			c.addIssueWithContext(result, at.RouteUnder(base),
				"Schema has 'exclusiveMinimum: true' but no 'minimum' value; constraint dropped in OAS 3.1 conversion",
				"Add a 'minimum' value to preserve this exclusive boundary in OAS 3.1")
			schema.ExclusiveMinimum = nil
		} else {
			schema.ExclusiveMinimum = nil
		}
	}

	named := func(keyword string, schemas map[string]*parser.Schema) {
		for name, s := range schemas {
			at.Child(keyword, name)
			fixExclusiveBoundsOAS31(c, s, result, base, at, visited)
			at.Pop()
		}
	}
	listed := func(keyword string, schemas []*parser.Schema) {
		for i, s := range schemas {
			at.At(keyword, i)
			fixExclusiveBoundsOAS31(c, s, result, base, at, visited)
			at.Pop()
		}
	}
	schemaOrBool := func(keyword string, value any) {
		for i, s := range schemautil.SchemaOrBoolSchemas(value) {
			at.At(keyword, i)
			fixExclusiveBoundsOAS31(c, s, result, base, at, visited)
			at.Pop()
		}
	}
	single := func(keyword string, s *parser.Schema) {
		if s != nil {
			at.Field(keyword)
			fixExclusiveBoundsOAS31(c, s, result, base, at, visited)
			at.Pop()
		}
	}

	named("properties", schema.Properties)
	named("patternProperties", schema.PatternProperties)
	schemaOrBool(fieldAdditionalProperties, schema.AdditionalProperties)
	schemaOrBool(fieldItems, schema.Items)
	listed("allOf", schema.AllOf)
	listed("anyOf", schema.AnyOf)
	listed("oneOf", schema.OneOf)
	single("not", schema.Not)
	schemaOrBool(fieldAdditionalItems, schema.AdditionalItems)
	listed(fieldPrefixItems, schema.PrefixItems)
	single("contains", schema.Contains)
	single("propertyNames", schema.PropertyNames)
	named("dependentSchemas", schema.DependentSchemas)
	schemaOrBool(fieldUnevaluatedProperties, schema.UnevaluatedProperties)
	schemaOrBool(fieldUnevaluatedItems, schema.UnevaluatedItems)
	single("contentSchema", schema.ContentSchema)
	single("if", schema.If)
	single("then", schema.Then)
	single("else", schema.Else)
	named("$defs", schema.Defs)
}

// convertOAS3SchemaToOAS2 converts an OAS 3.x schema to OAS 2.0 format
func (c *Converter) convertOAS3SchemaToOAS2(schema *parser.Schema, result *ConversionResult, path docpath.Route) *parser.Schema {
	if schema == nil {
		return nil
	}

	// Recursively detect OAS 3.x features in the original schema (read-only traversal)
	walkSchemaFeatures(c, schema, result, path, false)

	return c.rewriteOAS3SchemaToOAS2(schema, result, path)
}

// convertOAS3InlineSchemaToOAS2 converts the schema of a value OAS 2.0 declares
// as a type on a parameter or header. The schema returned keeps the extensions it
// was written with, which are carried to the object declaring it, but its
// nullable, writeOnly and deprecated become none. It lasts until the next such
// value is converted, so what is kept of it is copied.
func (c *Converter) convertOAS3InlineSchemaToOAS2(source *parser.Schema, subject string, result *ConversionResult, path docpath.Route) *parser.Schema {
	declared := c.inlineSchema(source, subject, result, path)
	if declared == nil {
		return nil
	}
	if declared != source {
		// Read from a component, in part at least.
		c.output.add(1, c.declaredSize(declared))
	}
	return c.rewriteDeclaredSchema(declared, result, path.Field("schema"))
}

// rewriteOAS3SchemaToOAS2 returns a copy of schema in the OAS 2.0 spelling.
func (c *Converter) rewriteOAS3SchemaToOAS2(schema *parser.Schema, result *ConversionResult, path docpath.Route) *parser.Schema {
	// Deep copy, since the passes below write to it
	converted := schema.DeepCopy()
	rewrite := c.oas3RefRewriter()

	// Rewrite all $ref paths from OAS 3.x to OAS 2.0 format on the deep copy
	held := surveySchemas(converted, result, func(s *parser.Schema) { rewriteOwnRefs(s, rewrite) })

	// Before the extensions are written, so a writeOnly, readOnly or deprecated
	// beside a $ref is moved with it and becomes an extension OAS 2.0 reads,
	// and before the tuple rewrite, so paths name what was written.
	c.wrapRefsBesideKeywords(converted, held, result, path)
	c.extensionsFromOAS3Keywords(converted, held, result, path)

	// Demote the OAS 3.x discriminator object to the OAS 2.0 bare-string form
	discriminatorToStringForm(c, converted, result, path)

	dropArrayValuedSchemaOrBool(c, converted, result, path)

	// Demote prefixItems to the OAS 2.0 tuple spelling of items
	prefixItemsToTuple(c, converted, result, path, oas20Spelling)

	return converted
}

// prefixItemsToTuple rewrites the 2020-12 tuple spelling into the draft 4 one
// OAS 2.0 uses: `prefixItems` becomes the array form of `items`, and `items`,
// which in 2020-12 constrains whatever follows the listed positions, becomes
// `additionalItems`, which is draft 4's name for that role. A bool is left
// alone there, since draft 4 accepts one in `additionalItems`.
//
// A bool in a POSITION is another matter, because draft 4 has no boolean schema
// form: every member of the items array must be an object. `true` accepts
// anything, which the empty schema also does, so it converts. `false` accepts
// nothing, and draft 4 cannot say that without `not`, which OAS 2.0 does not
// have, so the position becomes the empty schema and the loss is reported.
// tupleTarget names the version a tuple is being rewritten for, and why that
// version cannot hold a boolean schema at a position. OAS 2.0 has neither a
// boolean schema form nor 'not'; OAS 3.0 has 'not' and lacks only the form.
type tupleTarget struct {
	name   string
	noBool string
}

var (
	oas20Spelling = tupleTarget{
		name:   "OAS 2.0",
		noBool: "OAS 2.0 follows JSON Schema draft 4, which has no boolean schema form and no 'not' keyword to build one from.",
	}
	oas30Spelling = tupleTarget{
		name:   "OAS 3.0",
		noBool: "The OAS 3.0 Schema Object has no boolean schema form, so a position spelled 'false' has no OAS 3.0 equivalent.",
	}
)

func prefixItemsToTuple(c *Converter, schema *parser.Schema, result *ConversionResult, path docpath.Route, target tupleTarget) {
	walkSchemas(schema, func(s *parser.Schema) {
		if len(s.PrefixItems) == 0 {
			// An explicit empty prefixItems constrains no positions, and the
			// target dialect does not support the keyword. Drop it without warning.
			s.PrefixItems = nil
			// An array left in items is not touched here. OAS 2.0 spells a tuple
			// exactly that way, so it needs no conversion and loses nothing. The
			// array is only unconvertible when prefixItems already holds the
			// positions, which is the case handled below.
			//
			// An array in additionalItems is another matter: draft 4 takes a
			// schema or a boolean there, so it is invalid in the OAS 2.0 output
			// whatever the source meant by it. Reported only when a tuple in
			// items makes the field live, which matches how the other direction
			// treats the same value.
			if rest, isArray := s.AdditionalItems.([]*parser.Schema); isArray {
				if _, live := s.Items.([]*parser.Schema); live {
					c.addIssueWithContext(result, path,
						fmt.Sprintf("Schema holds a %d element array in '%s', which no OAS version accepts there; dropped", len(rest), fieldAdditionalItems),
						"JSON Schema draft 4 takes a schema or a boolean in 'additionalItems'. Describe what follows the tuple with a single schema")
				}
				s.AdditionalItems = nil
			}
			return
		}

		for i, elem := range s.PrefixItems {
			b, isBool := elem.IsBool()
			if !isBool {
				continue
			}
			s.PrefixItems[i] = &parser.Schema{}
			if !b {
				c.addIssueWithContext(result, path.At(fieldPrefixItems, i),
					fmt.Sprintf("Schema uses the boolean schema 'false' at a tuple position, which %s cannot express; position now accepts any value", target.name),
					target.noBool+" Constrain the position with an explicit schema, or keep the document at OAS 3.1 or later")
			}
		}

		// additionalItems is about to be replaced by items, which is 2020-12's
		// field for the same role. An array already sitting there is malformed
		// in every dialect, so it is reported rather than quietly overwritten.
		if discarded, isArray := s.AdditionalItems.([]*parser.Schema); isArray {
			c.addIssueWithContext(result, path,
				fmt.Sprintf("Schema holds a %d element array in '%s', which no OAS version accepts there; dropped", len(discarded), fieldAdditionalItems),
				"JSON Schema 2020-12 has no 'additionalItems' and constrains the elements past a tuple with 'items', while draft 4 takes a schema or a boolean there. An array is neither")
		}

		// 2020-12 requires items to be a schema, so an array there is malformed,
		// and draft 4 would not accept one in additionalItems either.
		if rest, isTuple := s.Items.([]*parser.Schema); isTuple {
			c.addIssueWithContext(result, path,
				fmt.Sprintf("Schema holds a %d element array in 'items' beside 'prefixItems', which no OAS version accepts there; dropped", len(rest)),
				"JSON Schema 2020-12 uses 'items' for what follows the listed positions and requires it to be a schema. Describe the trailing elements with a single schema, or list them in 'prefixItems'")

			// Only the array reported just above is cleared. Anything else in
			// additionalItems stays: the output spells a draft 4 tuple in items,
			// which makes that field the live trailing constraint rather than the
			// inert one it was beside 2020-12's prefixItems.
			if _, wasArray := s.AdditionalItems.([]*parser.Schema); wasArray {
				s.AdditionalItems = nil
			}
		} else {
			s.AdditionalItems = s.Items
		}
		s.Items = s.PrefixItems
		s.PrefixItems = nil
	})
}

// detectOAS3SchemaFeatures checks a single schema for OAS 3.x-only features
// that are incompatible with OAS 2.0 and records issues in the conversion result.
// The schema is the one at locates under base.
//
// nullable, writeOnly and deprecated are reported only for an inline schema:
// elsewhere extensionsFromOAS3Keywords writes them as the extensions OAS 2.0
// documents use.
func detectOAS3SchemaFeatures(c *Converter, schema *parser.Schema, result *ConversionResult, base docpath.Route, at *docpath.Path, inline bool) {
	where := func() docpath.Route { return at.RouteUnder(base) }

	if inline {
		for _, flag := range inlineFlags(schema, result) {
			c.reportInlineFlag(flag, result, where())
		}
	}

	// Check for if/then/else (JSON Schema 2020-12, OAS 3.1+)
	if schema.If != nil {
		c.addIssueWithContext(result, where(), "Schema uses 'if' which is OAS 3.1+ (JSON Schema 2020-12)",
			"Conditional schema composition has no OAS 2.0 equivalent")
	}
	if schema.Then != nil {
		c.addIssueWithContext(result, where(), "Schema uses 'then' which is OAS 3.1+ (JSON Schema 2020-12)",
			"Conditional schema composition has no OAS 2.0 equivalent")
	}
	if schema.Else != nil {
		c.addIssueWithContext(result, where(), "Schema uses 'else' which is OAS 3.1+ (JSON Schema 2020-12)",
			"Conditional schema composition has no OAS 2.0 equivalent")
	}

	// prefixItems is deliberately absent from this list. OAS 2.0 takes items from
	// JSON Schema draft 4, whose array form says the same thing, so the tuple
	// converts rather than being lost: see prefixItemsToTuple.

	// Check for contains (JSON Schema 2020-12, OAS 3.1+)
	if schema.Contains != nil {
		c.addIssueWithContext(result, where(), "Schema uses 'contains' which is OAS 3.1+ (JSON Schema 2020-12)",
			"Array containment validation has no OAS 2.0 equivalent")
	}

	// Check for propertyNames (JSON Schema 2020-12, OAS 3.1+)
	if schema.PropertyNames != nil {
		c.addIssueWithContext(result, where(), "Schema uses 'propertyNames' which is OAS 3.1+ (JSON Schema 2020-12)",
			"Property name validation has no OAS 2.0 equivalent")
	}
}

// walkSchemaFeatures recursively walks a schema and all nested schemas to detect
// OAS 3.x-only features that are incompatible with OAS 2.0. A schema reached at
// several positions, as one built in Go may be, is reported at each of them;
// the inside set holds the schemas being walked, by pointer, so a cycle ends. A
// referenced definition is checked separately at the top level, so a $ref is
// not followed. What stands beside one is checked where it applies, which the
// schema's dialect says from OAS 3.1, and otherwise from each schema in it that
// another $ref names, or may name.
func walkSchemaFeatures(c *Converter, schema *parser.Schema, result *ConversionResult, path docpath.Route, inline bool) {
	if schema == nil {
		return
	}
	walkSchemaFeaturesAt(c, schema, result, path, &docpath.Path{}, make(map[*parser.Schema]bool), c.documentDialect, false, inline)
}

// walkSchemaFeaturesAt is walkSchemaFeatures for the schema at locates under
// base, written out only for an issue. dialect is the one the schema holding it
// is read by, or the document's. searching is set in a keyword the source ignores
// beside a $ref: nothing is reported until a schema a $ref can name.
func walkSchemaFeaturesAt(c *Converter, schema *parser.Schema, result *ConversionResult, base docpath.Route, at *docpath.Path, inside map[*parser.Schema]bool, dialect string, searching, inline bool) {
	if schema == nil || inside[schema] {
		return
	}
	inside[schema] = true
	defer delete(inside, schema)

	if schema.Schema != "" {
		dialect = schema.Schema
	}
	// The keywords beside a $ref say nothing where they are ignored, and
	// wrapRefsBesideKeywords or inlineSchema reports them where that is not known.
	// A schema in one of them that another $ref names is read through that $ref,
	// with everything it applies, and an inline declaration holds none of them.
	ignoring := schema.Ref != "" && c.refSiblingsUnder(result.SourceOASVersion, dialect) != refSiblingsApply
	if ignoring && inline {
		return
	}
	searching = searching && !canBeNamed(schema)
	if !searching && !ignoring {
		detectOAS3SchemaFeatures(c, schema, result, base, at, inline)
	}

	below := func(s *parser.Schema) {
		searching = searching || ignoring && c.everyRefKnown()
		walkSchemaFeaturesAt(c, s, result, base, at, inside, dialect, searching, inline)
	}
	named := func(keyword string, schemas map[string]*parser.Schema) {
		for name, s := range schemas {
			at.Child(keyword, name)
			below(s)
			at.Pop()
		}
	}
	listed := func(keyword string, schemas []*parser.Schema) {
		for i, s := range schemas {
			at.At(keyword, i)
			below(s)
			at.Pop()
		}
	}
	schemaOrBool := func(keyword string, value any) {
		for i, s := range schemautil.SchemaOrBoolSchemas(value) {
			at.At(keyword, i)
			below(s)
			at.Pop()
		}
	}
	single := func(keyword string, s *parser.Schema) {
		if s != nil {
			at.Field(keyword)
			below(s)
			at.Pop()
		}
	}

	named("properties", schema.Properties)
	named("patternProperties", schema.PatternProperties)

	// Schema-or-bool fields
	schemaOrBool(fieldAdditionalProperties, schema.AdditionalProperties)
	schemaOrBool(fieldItems, schema.Items)

	// Composition keywords
	listed("allOf", schema.AllOf)
	listed("anyOf", schema.AnyOf)
	listed("oneOf", schema.OneOf)
	single("not", schema.Not)

	// Array-related keywords
	schemaOrBool(fieldAdditionalItems, schema.AdditionalItems)
	listed(fieldPrefixItems, schema.PrefixItems)
	single("contains", schema.Contains)

	// Object validation keywords
	single("propertyNames", schema.PropertyNames)
	named("dependentSchemas", schema.DependentSchemas)

	// JSON Schema 2020-12 unevaluated keywords
	schemaOrBool(fieldUnevaluatedProperties, schema.UnevaluatedProperties)
	schemaOrBool(fieldUnevaluatedItems, schema.UnevaluatedItems)

	// JSON Schema 2020-12 content keywords
	single("contentSchema", schema.ContentSchema)

	// Conditional keywords
	single("if", schema.If)
	single("then", schema.Then)
	single("else", schema.Else)

	// Schema definitions
	named("$defs", schema.Defs)
}
