package differ

import (
	"fmt"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// diffSchemaAllOfUnified compares allOf composition schemas
func (d *Differ) diffSchemaAllOfUnified(source, target []*parser.Schema, path docpath.Route, visited *schemaVisited, result *DiffResult) {
	// Removing one relaxes validation, and adding one makes it stricter.
	d.diffSchemaComposedUnified(source, target, path, "allOf",
		func(i int) Severity { return d.ruleRemoved(source[i], SeverityInfo) },
		func(i int) Severity { return d.ruleAdded(target[i], SeverityInfo) }, nil, visited, result)
}

// diffSchemaAnyOfUnified compares anyOf composition schemas
func (d *Differ) diffSchemaAnyOfUnified(source, target []*parser.Schema, path docpath.Route, visited *schemaVisited, result *DiffResult) {
	d.diffSchemaComposedUnified(source, target, path, "anyOf",
		func(i int) Severity {
			return d.alternativeSeverity(inSource, source[i], target, d.alternativeRemoved(source[i], target), SeverityInfo)
		},
		func(i int) Severity {
			return d.alternativeSeverity(inTarget, target[i], source, d.alternativeAdded(source, target[i]), SeverityInfo)
		}, nil, visited, result)
}

// diffSchemaOneOfUnified compares oneOf composition schemas. A value two entries
// accept is refused, so among entries that are not known to exclude each other one
// more can refuse a value and one less let one through, and so can a change inside
// an entry.
func (d *Differ) diffSchemaOneOfUnified(source, target []*parser.Schema, path docpath.Route, visited *schemaVisited, result *DiffResult) {
	d.diffSchemaComposedUnified(source, target, path, "oneOf",
		func(i int) Severity {
			change := d.alternativeRemoved(source[i], target)
			if d.Mode == ModeBreaking && len(target) > 0 && d.sourceRefs.overlaps(source, i) {
				change.effect = unknown
			}
			return d.alternativeSeverity(inSource, source[i], target, change, SeverityWarning)
		},
		func(i int) Severity {
			change := d.alternativeAdded(source, target[i])
			if d.Mode == ModeBreaking && len(source) > 0 && d.targetRefs.overlaps(target, i) {
				change.effect = unknown
			}
			return d.alternativeSeverity(inTarget, target[i], source, change, SeverityWarning)
		},
		func(i, j int) bool {
			// What a shared $ref names is compared where it is declared.
			if refOf(source[i]) != "" && refOf(source[i]) == refOf(target[j]) && !constrainsBesideRef(source[i]) && !constrainsBesideRef(target[j]) {
				return false
			}
			return d.sourceRefs.overlaps(source, i) || d.targetRefs.overlaps(target, j)
		}, visited, result)
}

// alternativeRemoved returns the impact of removing an entry from anyOf or oneOf.
// It leaves fewer choices, except that without any left nothing is asked for.
func (d *Differ) alternativeRemoved(entry *parser.Schema, left []*parser.Schema) impact {
	if len(left) == 0 {
		return d.entryRemoved(entry)
	}
	return impact{effect: narrowed}
}

// alternativeAdded returns the impact of adding an entry to anyOf or oneOf. The
// first ones to be added restrict what was free.
func (d *Differ) alternativeAdded(before []*parser.Schema, entry *parser.Schema) impact {
	if len(before) == 0 {
		return d.entryAdded(entry)
	}
	return impact{effect: widened}
}

// alternativeSeverity grades an entry of anyOf or oneOf coming or going, given what
// that does to the values accepted and the entries the other document has. Where it has
// none, what the entry says of who sends the value comes or goes too.
func (d *Differ) alternativeSeverity(s side, entry *parser.Schema, others []*parser.Schema, change impact, harmless Severity) Severity {
	severity := d.gradeImpact(change, harmless)
	if len(others) > 0 {
		return severity
	}
	return graver(severity, d.annotationSeverity(s, entry))
}

// diffSchemaComposedUnified compares the schemas of allOf, anyOf or oneOf, each
// with the one [Differ.composedPairs] gives it. removed and added grade the one at
// an index of source, or of target, that has none. mixed says whether a change
// inside a pair can do the reverse to the whole, and is nil where none can.
func (d *Differ) diffSchemaComposedUnified(source, target []*parser.Schema, path docpath.Route, keyword string, removed, added func(i int) Severity, mixed func(i, j int) bool, visited *schemaVisited, result *DiffResult) {
	if len(source) == 0 && len(target) == 0 {
		return
	}
	path = path.Field(keyword)

	pairs := d.composedPairs(source, target)
	// partner returns the index in target for source[i], or -1.
	partner := func(i int) int {
		switch {
		case pairs != nil:
			return pairs[i]
		case i < len(target):
			return i
		}
		return -1
	}
	compared := 0
	for i, sourceSchema := range source {
		if j := partner(i); j >= 0 {
			compared++
			at := d.at
			d.at.mixed = at.mixed || d.Mode == ModeBreaking && mixed != nil && mixed(i, j)
			d.diffSchemaInPlaceUnified(sourceSchema, target[j], path.Index(i), visited, result)
			d.at = at
			continue
		}
		d.addChange(result, path.Index(i), ChangeTypeRemoved, CategorySchema,
			removed(i), sourceSchema, nil, fmt.Sprintf("%s schema at index %d removed", keyword, i))
	}
	if compared == len(target) {
		return
	}

	paired := make([]bool, len(target))
	for i := range source {
		if j := partner(i); j >= 0 {
			paired[j] = true
		}
	}
	for j, targetSchema := range target {
		if !paired[j] {
			d.addChange(result, path.Index(j), ChangeTypeAdded, CategorySchema,
				added(j), nil, targetSchema, fmt.Sprintf("%s schema at index %d added", keyword, j))
		}
	}
}

// composedPairs returns, for each schema of source, the index of the one in
// target to compare it with, or -1. The order of allOf, anyOf and oneOf means
// nothing, so two naming one component are paired wherever they stand, and the
// rest in the order they come. nil means each pairs with the one at its index,
// which is so when the two lists name the same components in the same places.
func (d *Differ) composedPairs(source, target []*parser.Schema) []int {
	aligned := true
	for i := range min(len(source), len(target)) {
		if refOf(source[i]) != refOf(target[i]) {
			aligned = false
			break
		}
	}
	if aligned {
		return nil
	}

	named := make(map[string][]int)
	for j, schema := range target {
		if name := refName(schema, d.targetRefs.schemas, d.targetRefs.schemaPrefix); name != "" {
			named[name] = append(named[name], j)
		}
	}
	pairs := make([]int, len(source))
	paired := make([]bool, len(target))
	for i, schema := range source {
		pairs[i] = -1
		name := refName(schema, d.sourceRefs.schemas, d.sourceRefs.schemaPrefix)
		if at := named[name]; name != "" && len(at) > 0 {
			pairs[i], paired[at[0]], named[name] = at[0], true, at[1:]
		}
	}
	next := 0
	for i := range pairs {
		if pairs[i] >= 0 {
			continue
		}
		for next < len(target) && paired[next] {
			next++
		}
		if next < len(target) {
			pairs[i], paired[next] = next, true
		}
	}
	return pairs
}

// refOf returns the $ref a schema holds, if any.
func refOf(schema *parser.Schema) string {
	if schema == nil {
		return ""
	}
	return schema.Ref
}

// refName returns what a schema's $ref names: the component, however it is
// spelled, or the $ref itself, marked so that it matches no component name. One to a place
// inside a component is taken without the prefix, which OAS 2.0 and 3.x spell otherwise.
func refName(schema *parser.Schema, components map[string]*parser.Schema, prefix string) string {
	ref := refOf(schema)
	if ref == "" {
		return ""
	}
	if name, _, ok := pathutil.LookupComponent(components, ref, prefix); ok {
		return name
	}
	if rest, ok := pathutil.CutRefPrefix(ref, prefix); ok {
		return "$ref inside " + rest
	}
	return "$ref " + ref
}

// diffSchemaNotUnified compares not schemas
func (d *Differ) diffSchemaNotUnified(source, target *parser.Schema, path docpath.Route, visited *schemaVisited, result *DiffResult) {
	if source == nil && target == nil {
		return
	}
	notPath := path.Field("not")

	if source == nil {
		d.addChange(result, notPath, ChangeTypeAdded, CategorySchema,
			d.grade(narrowed, SeverityError, SeverityWarning), nil, target, "not schema added")
		return
	}

	if target == nil {
		d.addChange(result, notPath, ChangeTypeRemoved, CategorySchema,
			d.grade(widened, SeverityError, SeverityWarning), source, nil, "not schema removed")
		return
	}

	// What a schema accepts more of, its not refuses.
	at := d.at
	d.at.negated, d.at.underNot = !at.negated, true
	d.diffSchemaRecursiveUnified(source, target, notPath, visited, result)
	d.at = at
}

// diffSchemaConditionalUnified compares conditional schemas (if/then/else).
func (d *Differ) diffSchemaConditionalUnified(sourceIf, sourceThen, sourceElse, targetIf, targetThen, targetElse *parser.Schema, path docpath.Route, visited *schemaVisited, result *DiffResult) {
	// Compare if condition
	if sourceIf != nil || targetIf != nil {
		ifPath := path.Field("if")
		if sourceIf == nil {
			d.addChange(result, ifPath, ChangeTypeAdded, CategorySchema,
				d.branchSeverity(inTarget, d.conditionImpact(inSource, targetIf, targetThen, targetElse), targetIf, targetThen, targetElse), nil, targetIf, "conditional if schema added")
		} else if targetIf == nil {
			d.addChange(result, ifPath, ChangeTypeRemoved, CategorySchema,
				d.branchSeverity(inSource, d.conditionImpact(inTarget, sourceIf, sourceThen, sourceElse).opposite(), sourceIf, sourceThen, sourceElse), sourceIf, nil, "conditional if schema removed")
		} else {
			at := d.at
			d.at.mixed = true
			d.diffSchemaInPlaceUnified(sourceIf, targetIf, ifPath, visited, result)
			d.at = at
		}
	}

	// Compare then branch
	if sourceThen != nil || targetThen != nil {
		thenPath := path.Field("then")
		if sourceThen == nil {
			d.addChange(result, thenPath, ChangeTypeAdded, CategorySchema,
				d.branchSeverity(inTarget, d.branchImpact(inSource, targetIf, targetThen), targetIf, targetThen), nil, targetThen, "conditional then schema added")
		} else if targetThen == nil {
			d.addChange(result, thenPath, ChangeTypeRemoved, CategorySchema,
				d.branchSeverity(inSource, d.branchImpact(inTarget, sourceIf, sourceThen).opposite(), sourceIf, sourceThen), sourceThen, nil, "conditional then schema removed")
		} else {
			d.diffSchemaInPlaceUnified(sourceThen, targetThen, thenPath, visited, result)
		}
	}

	// Compare else branch
	if sourceElse != nil || targetElse != nil {
		elsePath := path.Field("else")
		if sourceElse == nil {
			d.addChange(result, elsePath, ChangeTypeAdded, CategorySchema,
				d.branchSeverity(inTarget, d.branchImpact(inSource, targetIf, targetElse), targetIf, targetElse), nil, targetElse, "conditional else schema added")
		} else if targetElse == nil {
			d.addChange(result, elsePath, ChangeTypeRemoved, CategorySchema,
				d.branchSeverity(inSource, d.branchImpact(inTarget, sourceIf, sourceElse).opposite(), sourceIf, sourceElse), sourceElse, nil, "conditional else schema removed")
		} else {
			d.diffSchemaInPlaceUnified(sourceElse, targetElse, elsePath, visited, result)
		}
	}
}

// diffSchemaUnevaluatedPropertiesUnified compares unevaluatedProperties (JSON Schema 2020-12)
func (d *Differ) diffSchemaUnevaluatedPropertiesUnified(source, target any, path docpath.Route, visited *schemaVisited, result *DiffResult) {
	d.diffSchemaUnevaluatedUnified(source, target, properties, path, "unevaluatedProperties", visited, result)
}

// diffSchemaUnevaluatedItemsUnified compares unevaluatedItems (JSON Schema 2020-12)
func (d *Differ) diffSchemaUnevaluatedItemsUnified(source, target any, path docpath.Route, visited *schemaVisited, result *DiffResult) {
	d.diffSchemaUnevaluatedUnified(source, target, items, path, "unevaluatedItems", visited, result)
}

// diffSchemaUnevaluatedUnified compares the unevaluatedProperties or
// unevaluatedItems field named by fieldName. Both carry one severity policy,
// which differs from additionalProperties in the removed branch: that field
// downgrades to SeverityInfo when the source is false, and these do not.
func (d *Differ) diffSchemaUnevaluatedUnified(source, target any, kind leftoverKind, path docpath.Route, fieldName string, visited *schemaVisited, result *DiffResult) {
	change := func() impact { return d.takeover(kind, source, target) }
	sourceType := getSchemaOrBoolKind(source)
	targetType := getSchemaOrBoolKind(target)
	if sourceType == schemaOrBoolNil && targetType == schemaOrBoolNil {
		return
	}
	fieldPath := path.Field(fieldName)

	// Handle unknown types
	if sourceType == schemaOrBoolUnknown && targetType == schemaOrBoolUnknown {
		return
	}
	if sourceType == schemaOrBoolUnknown {
		d.addChange(result, fieldPath, ChangeTypeModified, CategorySchema,
			d.grade(unknown, SeverityError, SeverityWarning), source, nil, fmt.Sprintf("%s holds an unrecognized value in source", fieldName))
		return
	}
	if targetType == schemaOrBoolUnknown {
		d.addChange(result, fieldPath, ChangeTypeModified, CategorySchema,
			d.grade(unknown, SeverityError, SeverityWarning), nil, target, fmt.Sprintf("%s holds an unrecognized value in target", fieldName))
		return
	}

	// Added
	if sourceType == schemaOrBoolNil && targetType != schemaOrBoolNil {
		d.addChange(result, fieldPath, ChangeTypeAdded, CategorySchema,
			d.readOnlyRuleGrade(d.additionalSeverity(change(), SeverityInfo), source, target), nil, target, fmt.Sprintf("%s constraint added", fieldName))
		return
	}

	// Removed
	if sourceType != schemaOrBoolNil && targetType == schemaOrBoolNil {
		d.addChange(result, fieldPath, ChangeTypeRemoved, CategorySchema,
			d.additionalSeverity(change(), SeverityWarning), source, nil, fmt.Sprintf("%s constraint removed", fieldName))
		return
	}

	// Shape changed
	if sourceType != targetType {
		if acceptsAnything(source) && acceptsAnything(target) {
			return
		}
		d.addChange(result, fieldPath, ChangeTypeModified, CategorySchema,
			d.readOnlyRuleGrade(d.additionalSeverity(change(), SeverityWarning), source, target), source, target, shapeChangeMessage(fieldName, sourceType, targetType))
		return
	}

	// Both same shape - compare
	switch sourceType {
	case schemaOrBoolSchema:
		d.diffSchemaRecursiveUnified(source.(*parser.Schema), target.(*parser.Schema), fieldPath, visited, result)
	case schemaOrBoolTuple:
		d.diffSchemaTupleUnified(source.([]*parser.Schema), target.([]*parser.Schema), nothingAsked, nothingAsked, fieldPath, fieldName, visited, result)
	case schemaOrBoolBool:
		if source.(bool) != target.(bool) {
			d.addChange(result, fieldPath, ChangeTypeModified, CategorySchema,
				d.additionalSeverity(change(), SeverityInfo), source, target, fmt.Sprintf("%s changed from %v to %v", fieldName, source, target))
		}
	case schemaOrBoolNil, schemaOrBoolUnknown:
		// Already handled above
	}
}

// diffSchemaContentFieldsUnified compares content keywords (JSON Schema 2020-12).
// They say what a string holds: a validator need not check it, and a client still
// decodes it as they say.
func (d *Differ) diffSchemaContentFieldsUnified(source, target *parser.Schema, path docpath.Route, visited *schemaVisited, result *DiffResult) {
	// ContentEncoding
	if source.ContentEncoding != target.ContentEncoding {
		if source.ContentEncoding == "" {
			d.addChange(result, path.Field("contentEncoding"), ChangeTypeAdded, CategorySchema,
				d.grade(narrowed, SeverityError, SeverityInfo), nil, target.ContentEncoding, "contentEncoding added")
		} else if target.ContentEncoding == "" {
			d.addChange(result, path.Field("contentEncoding"), ChangeTypeRemoved, CategorySchema,
				d.grade(widened, SeverityError, SeverityWarning), source.ContentEncoding, nil, "contentEncoding removed")
		} else {
			d.addChange(result, path.Field("contentEncoding"), ChangeTypeModified, CategorySchema,
				d.grade(unknown, SeverityError, SeverityWarning), source.ContentEncoding, target.ContentEncoding,
				fmt.Sprintf("contentEncoding changed from %q to %q", source.ContentEncoding, target.ContentEncoding))
		}
	}

	// ContentMediaType
	if source.ContentMediaType != target.ContentMediaType {
		if source.ContentMediaType == "" {
			d.addChange(result, path.Field("contentMediaType"), ChangeTypeAdded, CategorySchema,
				d.grade(narrowed, SeverityError, SeverityInfo), nil, target.ContentMediaType, "contentMediaType added")
		} else if target.ContentMediaType == "" {
			d.addChange(result, path.Field("contentMediaType"), ChangeTypeRemoved, CategorySchema,
				d.grade(widened, SeverityError, SeverityWarning), source.ContentMediaType, nil, "contentMediaType removed")
		} else {
			d.addChange(result, path.Field("contentMediaType"), ChangeTypeModified, CategorySchema,
				d.grade(unknown, SeverityError, SeverityWarning), source.ContentMediaType, target.ContentMediaType,
				fmt.Sprintf("contentMediaType changed from %q to %q", source.ContentMediaType, target.ContentMediaType))
		}
	}

	// ContentSchema
	if source.ContentSchema != nil || target.ContentSchema != nil {
		contentSchemaPath := path.Field("contentSchema")
		if source.ContentSchema == nil {
			d.addChange(result, contentSchemaPath, ChangeTypeAdded, CategorySchema,
				d.grade(acceptedEffect(nil, target.ContentSchema), SeverityError, SeverityInfo), nil, target.ContentSchema, "contentSchema added")
		} else if target.ContentSchema == nil {
			d.addChange(result, contentSchemaPath, ChangeTypeRemoved, CategorySchema,
				d.grade(acceptedEffect(source.ContentSchema, nil), SeverityError, SeverityWarning), source.ContentSchema, nil, "contentSchema removed")
		} else {
			d.diffSchemaRecursiveUnified(source.ContentSchema, target.ContentSchema, contentSchemaPath, visited, result)
		}
	}
}

// diffSchemaPrefixItemsUnified compares prefixItems arrays (JSON Schema 2020-12).
// What the elements after them have to satisfy says whether an entry more lets a
// value through and an entry less refuses one.
func (d *Differ) diffSchemaPrefixItemsUnified(sourceSchema, targetSchema *parser.Schema, path docpath.Route, visited *schemaVisited, result *DiffResult) {
	source, target := sourceSchema.PrefixItems, targetSchema.PrefixItems
	sourceRest, targetRest := d.elementsAfter(inSource, sourceSchema), d.elementsAfter(inTarget, targetSchema)

	// Both nil/empty
	if len(source) == 0 && len(target) == 0 {
		return
	}
	prefixPath := path.Field("prefixItems")

	// Added
	if len(source) == 0 && len(target) > 0 {
		rest := sourceRest()
		if !d.namesPositions(inSource, sourceSchema) {
			// Positions are new to the array, as an items would be: its elements were
			// accepted whatever they were, though no keyword said so.
			rest.unstated = false
		}
		d.addChange(result, prefixPath, ChangeTypeAdded, CategorySchema,
			d.elementAdded(rest, 0, target...), nil, target, "prefixItems added")
		return
	}

	// Removed
	if len(source) > 0 && len(target) == 0 {
		d.addChange(result, prefixPath, ChangeTypeRemoved, CategorySchema,
			d.elementRemoved(targetRest(), 0, source...), source, nil, "prefixItems removed")
		return
	}

	// Compare each item
	maxLen := max(len(source), len(target))

	for i := range maxLen {
		itemPath := prefixPath.Index(i)
		if i >= len(source) {
			d.addChange(result, itemPath, ChangeTypeAdded, CategorySchema,
				d.elementAdded(sourceRest(), i, target[i]), nil, target[i], "prefixItem added")
		} else if i >= len(target) {
			d.addChange(result, itemPath, ChangeTypeRemoved, CategorySchema,
				d.elementRemoved(targetRest(), i, source[i]), source[i], nil, "prefixItem removed")
		} else {
			d.diffSchemaRecursiveUnified(source[i], target[i], itemPath, visited, result)
		}
	}
}

// diffSchemaContainsUnified compares the contains of two schemas (JSON Schema 2020-12).
// One beside minContains: 0 and no maxContains refuses no array. It still names the
// elements it matches, so an unevaluatedItems around it lets those through, and the
// change keeps the grade it has there.
func (d *Differ) diffSchemaContainsUnified(sourceSchema, targetSchema *parser.Schema, path docpath.Route, visited *schemaVisited, result *DiffResult) {
	source, target := sourceSchema.Contains, targetSchema.Contains
	grade := func(holder *parser.Schema, change impact, plain effect, harmless Severity) Severity {
		if holder.MinContains != nil && *holder.MinContains == 0 && holder.MaxContains == nil && change.effect == plain {
			change.effect, harmless = 0, SeverityInfo
		}
		return d.gradeImpact(change, harmless)
	}

	if source == nil && target == nil {
		return
	}
	containsPath := path.Field("contains")

	if source == nil {
		d.addChange(result, containsPath, ChangeTypeAdded, CategorySchema,
			grade(targetSchema, d.entryAdded(&parser.Schema{Contains: target}), narrowed, SeverityInfo), nil, target, "contains constraint added")
		return
	}

	if target == nil {
		d.addChange(result, containsPath, ChangeTypeRemoved, CategorySchema,
			grade(sourceSchema, d.entryRemoved(&parser.Schema{Contains: source}), widened, SeverityWarning), source, nil, "contains constraint removed")
		return
	}

	d.diffSchemaRecursiveUnified(source, target, containsPath, visited, result)
}

// diffSchemaPropertyNamesUnified compares propertyNames schema (JSON Schema 2020-12)
func (d *Differ) diffSchemaPropertyNamesUnified(source, target *parser.Schema, path docpath.Route, visited *schemaVisited, result *DiffResult) {
	if source == nil && target == nil {
		return
	}
	propNamesPath := path.Field("propertyNames")

	if source == nil {
		d.addChange(result, propNamesPath, ChangeTypeAdded, CategorySchema,
			d.grade(acceptedEffect(nil, target), SeverityError, SeverityWarning), nil, target, "propertyNames constraint added")
		return
	}

	if target == nil {
		d.addChange(result, propNamesPath, ChangeTypeRemoved, CategorySchema,
			d.grade(acceptedEffect(source, nil), SeverityError, SeverityWarning), source, nil, "propertyNames constraint removed")
		return
	}

	d.diffSchemaRecursiveUnified(source, target, propNamesPath, visited, result)
}

// diffSchemaDependentSchemasUnified compares dependentSchemas (JSON Schema 2020-12)
func (d *Differ) diffSchemaDependentSchemasUnified(source, target map[string]*parser.Schema, path docpath.Route, visited *schemaVisited, result *DiffResult) {
	d.diffSchemaMapUnified(source, target, path,
		"dependentSchemas", "dependentSchema",
		func(_ string, entry *parser.Schema) Severity {
			return d.ruleRemoved(entry, SeverityWarning)
		},
		func(_ string, entry *parser.Schema) Severity {
			return d.ruleAdded(entry, SeverityWarning)
		}, d.diffSchemaInPlaceUnified, visited, result)
}
