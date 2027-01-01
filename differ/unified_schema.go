package differ

import (
	"fmt"
	"strings"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// diffSchemasUnified compares schema maps
func (d *Differ) diffSchemasUnified(source, target map[string]*parser.Schema, path string, result *DiffResult) {
	// Find removed schemas
	for name, sourceSchema := range source {
		d.at = position{component: componentKey{schemaComponent, name}, rooted: true}
		targetSchema, exists := target[name]
		if !exists {
			d.addChange(result, fmt.Sprintf("%s.%s", path, name), ChangeTypeRemoved, CategorySchema,
				SeverityError, sourceSchema, nil, fmt.Sprintf("schema %q removed", name))
			continue
		}

		// Compare schema details
		d.diffSchemaUnified(sourceSchema, targetSchema, fmt.Sprintf("%s.%s", path, name), result)
	}

	// Find added schemas
	for name, targetSchema := range target {
		if _, exists := source[name]; !exists {
			d.addChange(result, fmt.Sprintf("%s.%s", path, name), ChangeTypeAdded, CategorySchema,
				SeverityInfo, nil, targetSchema, fmt.Sprintf("schema %q added", name))
		}
	}
}

// diffSchemaUnified compares individual Schema objects
func (d *Differ) diffSchemaUnified(source, target *parser.Schema, path string, result *DiffResult) {
	// Use recursive diffing with cycle detection
	visited := newSchemaVisited()
	d.diffSchemaInPlaceUnified(source, target, path, visited, result)
}

// diffSchemaRecursiveUnified compares the schemas of a value inside the one being
// compared, such as a property, or of the same value under a `not`. What is around
// them says nothing about what they leave over.
func (d *Differ) diffSchemaRecursiveUnified(source, target *parser.Schema, path string, visited *schemaVisited, result *DiffResult) {
	scopes, whole, rooted := d.at.scopes, d.at.whole, d.at.rooted
	d.at.scopes, d.at.whole, d.at.rooted = ownPlace, [documents]*parser.Schema{}, false
	d.diffSchemaInPlaceUnified(source, target, path, visited, result)
	d.at.scopes, d.at.whole, d.at.rooted = scopes, whole, rooted
}

// ignoredBesideRef ends the message of a change to a keyword that a document ignores.
const ignoredBesideRef = "; before OAS 3.1 what is written beside a $ref is ignored"

// gradeIgnored makes every change to what the schemas at path write beside their $refs
// INFO, where both documents ignore it. changes and refs count what was found before those
// were compared. A $ref inside such a keyword is reported without reading what it names.
func (d *Differ) gradeIgnored(path string, changes, refs int, result *DiffResult) {
	for _, site := range d.refChanges[refs:] {
		d.addChange(result, site.path+".$ref", refChangeType(site.from, site.to), site.category, SeverityInfo,
			orNil(site.from), orNil(site.to), refChangeMessage(site.label, site.from, site.to))
	}
	d.refChanges = d.refChanges[:refs]
	for i := range result.Changes[changes:] {
		change := &result.Changes[changes+i]
		switch strings.TrimPrefix(change.Path, path) {
		case ".title", ".description", ".deprecated":
			continue
		}
		if change.Category != CategoryExtension {
			change.Severity = SeverityInfo
			change.Message += ignoredBesideRef
		}
	}
}

// diffSchemaInPlaceUnified performs recursive schema comparison with cycle
// detection, for schemas that apply where d.at stands. Where the version decides whether
// what is written beside a $ref applies, each schema is compared by what it asks in its own
// document.
func (d *Differ) diffSchemaInPlaceUnified(source, target *parser.Schema, path string, visited *schemaVisited, result *DiffResult) {
	// Nil handling
	if source == nil && target == nil {
		return
	}
	if source == nil {
		d.addChange(result, path, ChangeTypeAdded, CategorySchema,
			graver(d.grade(acceptedEffect(nil, target), SeverityError, SeverityInfo), d.annotationSeverity(inTarget, target)), nil, target, "schema added")
		return
	}
	if target == nil {
		d.addChange(result, path, ChangeTypeRemoved, CategorySchema,
			graver(d.grade(acceptedEffect(source, nil), SeverityError, SeverityInfo), d.annotationSeverity(inSource, source)), source, nil, "schema removed")
		return
	}

	if d.Mode == ModeBreaking && d.sourceRefs.besideSchemaRef != d.targetRefs.besideSchemaRef {
		before, after := d.sourceRefs.refAlone(source, target), d.targetRefs.refAlone(target, source)
		if before != source || after != target {
			start, written := len(result.Changes), [documents]*parser.Schema{source, target}
			defer func() {
				for i := range result.Changes[start:] {
					if change := &result.Changes[start+i]; leavesOut(written[inSource], before, change, path) || leavesOut(written[inTarget], after, change, path) {
						change.Message += ignoredBesideRef
					}
				}
			}()
		}
		source, target = d.sourceRefs.withoutRepeats(before, after), d.targetRefs.withoutRepeats(after, before)
	}

	around, whole := d.at.scopes, d.at.whole
	defer func() { d.at.scopes, d.at.whole = around, whole }()
	d.at.within(source, inSource)
	d.at.within(target, inTarget)

	// The string comparison is all that references spelled alike cost.
	if source.Ref != target.Ref && !diffRefs(d, d.schemaRefs(), source, target, path, result, d.diffSchemaUnified) {
		return
	}
	if d.Mode == ModeBreaking && d.sourceRefs.onlyRef(source) && d.targetRefs.onlyRef(target) {
		defer d.gradeIgnored(path, len(result.Changes), len(d.refChanges), result)
	}

	if d.diffBoolSchemaUnified(source, target, path, result) {
		return
	}

	// Cycle detection
	if visited.enter(source, target, path) {
		return
	}
	defer visited.leave(source, target)

	// Compare metadata
	d.diffSchemaMetadataUnified(source, target, path, result)

	// Compare type and format
	d.diffSchemaTypeUnified(source, target, path, result)

	// Compare constraints
	d.diffSchemaNumericConstraintsUnified(source, target, path, result)
	d.diffSchemaStringConstraintsUnified(source, target, path, result)
	d.diffSchemaArrayConstraintsUnified(source, target, path, result)
	d.diffSchemaObjectConstraintsUnified(source, target, path, result)

	// Compare required fields
	d.diffSchemaRequiredFieldsUnified(source, target, path, result)

	// Compare OAS-specific fields
	d.diffSchemaOASFieldsUnified(source, target, path, result)

	d.diffSchemaValuesUnified(source, target, path, result)
	d.diffSchemaIdentifiersUnified(source, target, path, result)

	// Compare recursive/complex fields
	d.diffSchemaPropertiesUnified(source, target, path, visited, result)
	d.diffSchemaItemsUnified(source, target, path, visited, result)
	d.diffSchemaAdditionalPropertiesUnified(source, target, path, visited, result)
	d.diffSchemaAdditionalItemsUnified(source, target, path, visited, result)
	d.diffSchemaMapUnified(source.PatternProperties, target.PatternProperties, path,
		"patternProperties", "patternProperty",
		func(pattern string, entry *parser.Schema) Severity {
			return d.gradeImpact(d.patternImpact(inTarget, target, pattern, entry).opposite(), SeverityWarning)
		},
		func(pattern string, entry *parser.Schema) Severity {
			severity := d.gradeImpact(d.patternImpact(inSource, source, pattern, entry), SeverityWarning)
			if d.patternImpact(inSource, source, pattern, parser.NewBoolSchema(false)).effect&narrowed == 0 || d.patternReadOnly(source, pattern) {
				return severity // nothing could stand under a name it matches, or what could was readOnly
			}
			return d.readOnlyRuleGrade(severity, nil, entry)
		}, d.diffSchemaRecursiveUnified, visited, result)
	// A $defs entry constrains nothing until something refers to it, so it is
	// graded as a reusable parameter or response is.
	d.diffSchemaMapUnified(source.Defs, target.Defs, path,
		"$defs", "$defs entry", always(SeverityWarning), always(SeverityInfo), d.diffSchemaInPlaceUnified, visited, result)

	// Compare composition fields
	d.diffSchemaAllOfUnified(source.AllOf, target.AllOf, path, visited, result)
	d.diffSchemaAnyOfUnified(source.AnyOf, target.AnyOf, path, visited, result)
	d.diffSchemaOneOfUnified(source.OneOf, target.OneOf, path, visited, result)
	d.diffSchemaNotUnified(source.Not, target.Not, path, visited, result)

	// Compare conditional schemas
	d.diffSchemaConditionalUnified(source.If, source.Then, source.Else, target.If, target.Then, target.Else, path, visited, result)

	// JSON Schema 2020-12 fields
	d.diffSchemaUnevaluatedPropertiesUnified(source.UnevaluatedProperties, target.UnevaluatedProperties, path, visited, result)
	d.diffSchemaUnevaluatedItemsUnified(source.UnevaluatedItems, target.UnevaluatedItems, path, visited, result)
	d.diffSchemaContentFieldsUnified(source, target, path, visited, result)
	d.diffSchemaPrefixItemsUnified(source, target, path, visited, result)
	at := d.at
	if source.Contains != nil && target.Contains != nil && (source.MaxContains != nil || target.MaxContains != nil) {
		// maxContains counts the matches, so accepting more there can refuse the array.
		d.at.mixed = true
	}
	d.diffSchemaContainsUnified(source, target, path, visited, result)
	d.at = at
	d.diffSchemaPropertyNamesUnified(source.PropertyNames, target.PropertyNames, path, visited, result)
	d.diffSchemaDependentSchemasUnified(source.DependentSchemas, target.DependentSchemas, path, visited, result)

	// Compare extensions
	d.diffExtrasUnified(source.Extra, target.Extra, path, result)
}

// diffSchemaMetadataUnified compares schema metadata fields
func (d *Differ) diffSchemaMetadataUnified(source, target *parser.Schema, path string, result *DiffResult) {
	if source.Title != target.Title {
		d.addChange(result, path+".title", ChangeTypeModified, CategorySchema,
			SeverityInfo, source.Title, target.Title, "schema title changed")
	}

	if source.Description != target.Description {
		d.addChange(result, path+".description", ChangeTypeModified, CategorySchema,
			SeverityInfo, source.Description, target.Description, "schema description changed")
	}
}

// diffSchemaTypeUnified compares schema type and format fields
func (d *Differ) diffSchemaTypeUnified(source, target *parser.Schema, path string, result *DiffResult) {
	// Type can be string or []string in OAS 3.1+
	sourceTypeStr := formatSchemaType(source.Type)
	targetTypeStr := formatSchemaType(target.Type)
	if sourceTypeStr != targetTypeStr {
		d.addChange(result, path+".type", ChangeTypeModified, CategorySchema,
			d.grade(typeEffect(source.Type, target.Type), SeverityError, SeverityWarning), source.Type, target.Type, "schema type changed")
	}

	if source.Format != target.Format {
		d.addChange(result, path+".format", ChangeTypeModified, CategorySchema,
			d.grade(formatEffect(source.Format, target.Format), SeverityError, SeverityWarning), source.Format, target.Format, "schema format changed")
	}
}

// diffSchemaNumericConstraintsUnified compares numeric validation constraints
func (d *Differ) diffSchemaNumericConstraintsUnified(source, target *parser.Schema, path string, result *DiffResult) {
	switch {
	case source.MultipleOf == nil && target.MultipleOf == nil:
	case source.MultipleOf == nil:
		d.addChange(result, path+".multipleOf", ChangeTypeAdded, CategorySchema,
			d.grade(narrowed, SeverityError, SeverityWarning), nil, *target.MultipleOf, "multipleOf constraint added")
	case target.MultipleOf == nil:
		d.addChange(result, path+".multipleOf", ChangeTypeRemoved, CategorySchema,
			d.grade(widened, SeverityError, SeverityWarning), *source.MultipleOf, nil, "multipleOf constraint removed")
	case *source.MultipleOf != *target.MultipleOf:
		d.addChange(result, path+".multipleOf", ChangeTypeModified, CategorySchema,
			d.grade(multipleOfEffect(*source.MultipleOf, *target.MultipleOf), SeverityError, SeverityWarning),
			*source.MultipleOf, *target.MultipleOf, "multipleOf constraint changed")
	}

	d.diffBoundUnified(source.Maximum, target.Maximum, source.ExclusiveMaximum, target.ExclusiveMaximum, true, path, "maximum", result)
	d.diffBoundUnified(source.Minimum, target.Minimum, source.ExclusiveMinimum, target.ExclusiveMinimum, false, path, "minimum", result)
}

// diffBoundUnified compares a maximum or a minimum. The exclusive bounds are not
// compared (#675), so where one document writes the keyword and the other writes its
// exclusive bound as a number (OAS 3.1), which side accepts more is not worked out,
// unless the keyword stands beside `exclusive...: true` with that same number: that is
// one bound in the spellings of two versions.
func (d *Differ) diffBoundUnified(source, target *float64, sourceExclusive, targetExclusive any, upper bool, path, keyword string, result *DiffResult) {
	if (source == nil) == (target == nil) {
		diffLimitUnified(d, source, target, upper, path, keyword, result)
		return
	}
	written, beside, instead, change := source, sourceExclusive, targetExclusive, ChangeTypeRemoved
	if source == nil {
		written, beside, instead, change = target, targetExclusive, sourceExclusive, ChangeTypeAdded
	}
	order, isNumber := equalutil.CompareNumbers(instead, *written)
	switch {
	case !isNumber:
		diffLimitUnified(d, source, target, upper, path, keyword, result)
	case order == 0 && beside == true:
	case change == ChangeTypeRemoved:
		d.addChange(result, path+"."+keyword, change, CategorySchema,
			d.grade(unknown, SeverityError, SeverityWarning), *written, nil, keyword+" constraint removed")
	default:
		d.addChange(result, path+"."+keyword, change, CategorySchema,
			d.grade(unknown, SeverityError, SeverityWarning), nil, *written, keyword+" constraint added")
	}
}

// diffLimitUnified compares a limit on a number, a length or a count. One that is
// removed lets through what it refused, as one that is relaxed does, and one that
// refuses nothing (see [limitPresence]) has no effect.
func diffLimitUnified[T int | float64](d *Differ, source, target *T, upper bool, path, keyword string, result *DiffResult) {
	switch {
	case source == nil && target == nil:
	case target == nil:
		d.addChange(result, path+"."+keyword, ChangeTypeRemoved, CategorySchema,
			d.grade(limitPresence(*source, upper, widened), SeverityError, SeverityWarning), *source, nil, keyword+" constraint removed")
	case source == nil:
		d.addChange(result, path+"."+keyword, ChangeTypeAdded, CategorySchema,
			d.grade(limitPresence(*target, upper, narrowed), SeverityError, SeverityWarning), nil, *target, keyword+" constraint added")
	case *source != *target:
		d.addChange(result, path+"."+keyword, ChangeTypeModified, CategorySchema,
			d.grade(limitEffect(*source, *target, upper), SeverityError, SeverityWarning),
			*source, *target, keyword+" constraint changed")
	}
}

// diffSchemaStringConstraintsUnified compares string validation constraints
func (d *Differ) diffSchemaStringConstraintsUnified(source, target *parser.Schema, path string, result *DiffResult) {
	diffLimitUnified(d, source.MaxLength, target.MaxLength, true, path, "maxLength", result)
	diffLimitUnified(d, source.MinLength, target.MinLength, false, path, "minLength", result)

	// Pattern
	if source.Pattern != target.Pattern {
		d.addChange(result, path+".pattern", ChangeTypeModified, CategorySchema,
			d.grade(replacedEffect(source.Pattern, target.Pattern), SeverityError, SeverityWarning), source.Pattern, target.Pattern, "pattern constraint changed")
	}
}

// diffSchemaArrayConstraintsUnified compares array validation constraints
func (d *Differ) diffSchemaArrayConstraintsUnified(source, target *parser.Schema, path string, result *DiffResult) {
	diffLimitUnified(d, source.MaxItems, target.MaxItems, true, path, "maxItems", result)
	diffLimitUnified(d, source.MinItems, target.MinItems, false, path, "minItems", result)

	// UniqueItems
	if source.UniqueItems != target.UniqueItems {
		d.addChange(result, path+".uniqueItems", ChangeTypeModified, CategorySchema,
			d.grade(requiredEffect(target.UniqueItems), SeverityError, SeverityWarning), source.UniqueItems, target.UniqueItems, "uniqueItems constraint changed")
	}
}

// diffSchemaObjectConstraintsUnified compares object validation constraints
func (d *Differ) diffSchemaObjectConstraintsUnified(source, target *parser.Schema, path string, result *DiffResult) {
	diffLimitUnified(d, source.MaxProperties, target.MaxProperties, true, path, "maxProperties", result)
	diffLimitUnified(d, source.MinProperties, target.MinProperties, false, path, "minProperties", result)
}

// diffSchemaRequiredFieldsUnified compares required field lists. The entry of a
// writeOnly property takes effect only on what is sent, and in OAS 2.0 and 3.0 that
// of a readOnly one only on what is received (see [refDoc.requiredUnused]). So an entry
// both documents have can hold for a request, or for a response, in one of them alone. One
// that both ignore, because it stands beside a $ref, holds in neither.
func (d *Differ) diffSchemaRequiredFieldsUnified(source, target *parser.Schema, path string, result *DiffResult) {
	sourceRequired := make(map[string]bool)
	for _, req := range source.Required {
		sourceRequired[req] = true
	}
	targetRequired := make(map[string]bool)
	for _, req := range target.Required {
		targetRequired[req] = true
	}

	at := d.at
	defer func() { d.at = at }()

	// Removed required fields - relaxing
	for req := range sourceRequired {
		if !targetRequired[req] {
			d.at.hidden = at.hidden | d.sourceRefs.entryUnused(source, req)
			d.addChange(result, fmt.Sprintf("%s.required[%s]", path, req), ChangeTypeRemoved, CategorySchema,
				d.grade(widened, SeverityError, SeverityInfo), req, nil, fmt.Sprintf("required field %q removed", req))
		}
	}

	// Added required fields - stricter
	for req := range targetRequired {
		if !sourceRequired[req] {
			d.at.hidden = at.hidden | d.targetRefs.entryUnused(target, req)
			d.addChange(result, fmt.Sprintf("%s.required[%s]", path, req), ChangeTypeAdded, CategorySchema,
				d.grade(narrowed, SeverityError, SeverityInfo), nil, req, fmt.Sprintf("required field %q added", req))
		}
	}
	d.at = at

	if d.Mode != ModeBreaking || d.sourceRefs.onlyRef(source) && d.targetRefs.onlyRef(target) {
		return
	}
	report := func(req, message string, required bool, ways direction) {
		if ways &= d.direction(); ways == 0 {
			return
		}
		severity := SeverityInfo
		if !d.at.ignored && ways.breaks(requiredEffect(required)) {
			severity = SeverityError
		}
		d.addChange(result, fmt.Sprintf("%s.required[%s]", path, req), ChangeTypeModified, CategorySchema, severity, req, req, message)
	}
	for req := range sourceRequired {
		if !targetRequired[req] {
			continue
		}
		if d.sourceRefs.readOnlyUnsent || d.targetRefs.readOnlyUnsent {
			if message, required, changed := d.requiredInEffectUnified(source, target, req); changed {
				report(req, message, required, readOnlyBreaks)
			}
		}
		if message, required, changed := d.requiredReceivedUnified(source, target, req); changed {
			report(req, message, required, writeOnlyBreaks)
		}
	}
	if d.at.whole == [documents]*parser.Schema{source, target} {
		d.diffRequiredInValueUnified(source, target, report)
	}
}

// requiredReceivedUnified is [Differ.requiredInEffectUnified] for what is received, where the
// entry of a writeOnly property holds for nothing at every version.
func (d *Differ) requiredReceivedUnified(source, target *parser.Schema, name string) (message string, required, changed bool) {
	from, to := d.sourceRefs.unreceivedRequired(), d.targetRefs.unreceivedRequired()
	if !from.names[name] && !to.names[name] && !to.unfollowed {
		return "", false, false
	}
	was, is := from.of(source, name, maxAppliedPairs), to.of(target, name, maxAppliedPairs)
	if was == is || was == isUnsent && is == mayBeUnsent || was == mayBeUnsent && is == isSent {
		return "", false, false // the entry holds for a response as before, or may hold for more
	}
	before, inSourceProperties := source.Properties[name]
	after, inTargetProperties := target.Properties[name]
	_, sourceWriteOnly := d.sourceRefs.readOrWriteOnly(before)
	_, targetWriteOnly := d.targetRefs.readOrWriteOnly(after)
	switch {
	case !inTargetProperties && d.sourceRefs.unusedInPart(before)&received != 0, !inSourceProperties && d.targetRefs.unusedInPart(after)&received != 0:
		return "", false, false // graded with the property, which one side alone defines
	case inSourceProperties && inTargetProperties && sourceWriteOnly != targetWriteOnly:
		return "", false, false // graded as a changed writeOnly, in the property or in the schema its $ref names
	case is == mayBeUnsent && to.holdsEitherWay(target, name):
		return "", false, false
	case is == mayBeUnsent:
		return fmt.Sprintf("required field %q may no longer hold for a response: whether the property is writeOnly now is not worked out", name), false, true
	case was == mayBeUnsent:
		return fmt.Sprintf("required field %q may no longer hold for a response: the property is writeOnly now, and whether it was before is not worked out", name), false, true
	case is == isUnsent:
		return fmt.Sprintf("required field %q no longer holds for a response: the property is writeOnly now", name), false, true
	case to.both(target, name):
		return fmt.Sprintf("required field %q holds for a response now: the property is readOnly too", name), true, true
	}
	return fmt.Sprintf("required field %q holds for a response now: the property is no longer writeOnly", name), true, true
}

// requiredInEffectUnified compares what a required entry both schemas have asks of what is
// sent. It reports whether the entry holds there in one document alone, whether that is
// the target, and what to say of it.
func (d *Differ) requiredInEffectUnified(source, target *parser.Schema, name string) (message string, required, changed bool) {
	was, is := d.requiredUnsent(inSource, source, name), d.requiredUnsent(inTarget, target, name)
	oneVersion := d.sourceRefs.readOnlyUnsent == d.targetRefs.readOnlyUnsent
	mayHold := was == isUnsent && is == mayBeUnsent
	if (was == isSent) == (is == isSent) && !mayHold {
		return "", false, false
	}
	before, inSourceProperties := source.Properties[name]
	after, inTargetProperties := target.Properties[name]
	sourceReadOnly, _ := d.sourceRefs.readOrWriteOnly(before)
	targetReadOnly, _ := d.targetRefs.readOrWriteOnly(after)
	switch {
	case !inTargetProperties && d.sourceRefs.unusedWays(before)&sent != 0, !inSourceProperties && d.targetRefs.unusedWays(after)&sent != 0:
		return "", false, false // graded with the property, which one side alone defines
	case oneVersion && !mayHold && is == mayBeUnsent:
		return "", false, false // the entry holds for a request as before, or for less
	case oneVersion && inSourceProperties && inTargetProperties && sourceReadOnly != targetReadOnly:
		return "", false, false // graded as a changed readOnly, in the property or in the schema its $ref names
	case is == isSent && inTargetProperties && sourceReadOnly && !targetReadOnly && refOf(before) == "" && refOf(after) == "":
		return "", false, false // graded as a changed readOnly in the property
	case mayHold:
		return fmt.Sprintf("required field %q may hold for a request now: the property is no longer known to be readOnly", name), true, true
	case was == mayBeUnsent && d.sourceRefs.unsentRequired().holdsEitherWay(source, name):
		return "", false, false
	case oneVersion && was == mayBeUnsent:
		return fmt.Sprintf("required field %q may hold for a request only now: whether the property was readOnly is not worked out", name), true, true
	case oneVersion && is == isSent && d.targetRefs.unsentRequired().both(target, name):
		return fmt.Sprintf("required field %q holds for a request now: the property is writeOnly too", name), true, true
	case oneVersion && is == isSent:
		return fmt.Sprintf("required field %q holds for a request now: the property is no longer readOnly", name), true, true
	case oneVersion:
		return fmt.Sprintf("required field %q no longer holds for a request: the property is readOnly now", name), false, true
	case was == isUnsent:
		return fmt.Sprintf("required field %q holds for a request now: before OAS 3.1 that of a readOnly property does not", name), true, true
	case was == mayBeUnsent:
		return fmt.Sprintf("required field %q may hold for a request only now: before OAS 3.1 that of a readOnly property does not, and whether this one was readOnly is not worked out", name), true, true
	case is == isUnsent:
		return fmt.Sprintf("required field %q no longer holds for a request: before OAS 3.1 a readOnly property is not sent", name), false, true
	}
	return fmt.Sprintf("required field %q may no longer hold for a request: before OAS 3.1 a readOnly property is not sent, and whether this one is readOnly is not worked out", name), false, true
}

// requiredUnsent says whether a required entry of a schema holds for nothing that is
// sent, because the property it names is readOnly and the version of the document says
// such a property is not sent. The schema can say so, and so can another that applies to
// the same object: see [refDoc.unsentRequired]. One of another document may lead back to
// the component d.at is in, so what is written beside a reference to it counts where neither
// the schema nor one that the component applies together with it defines the property.
func (d *Differ) requiredUnsent(s side, schema *parser.Schema, name string) unsentness {
	doc := d.refsOf(s)
	known := doc.unsentRequired().of(schema, name, maxAppliedPairs)
	if _, defined := schema.Properties[name]; known != isSent || defined || !doc.readOnlyUnsent || d.refsOf(s.other()).readOnlyUnsent || d.at.component.kind != schemaComponent {
		return known
	}
	if !doc.unsentRequired().namedLoose(d.documentUses()[s].beside.loose)[name] {
		return isSent
	}
	if doc.unsentRequired().definedBeside(schema, name) && doc.anyWritten(d.at.whole[s], func(part *parser.Schema) bool {
		_, defined := part.Properties[name]
		return defined
	}, make(map[*parser.Schema]bool)) {
		return isSent
	}
	return mayBeUnsent
}

// diffSchemaOASFieldsUnified compares OAS-specific schema fields
func (d *Differ) diffSchemaOASFieldsUnified(source, target *parser.Schema, path string, result *DiffResult) {
	// Nullable
	if source.Nullable != target.Nullable {
		d.addChange(result, path+".nullable", ChangeTypeModified, CategorySchema,
			d.grade(requiredEffect(source.Nullable), SeverityError, SeverityWarning), source.Nullable, target.Nullable, "nullable changed")
	}

	if source.ReadOnly != target.ReadOnly {
		in := inTarget
		if source.ReadOnly {
			in = inSource
		}
		d.addChange(result, path+".readOnly", ChangeTypeModified, CategorySchema,
			d.readOnlyGrade(in), source.ReadOnly, target.ReadOnly, "readOnly changed")
	}

	// In OAS 2.0 and 3.0 a writeOnly property should not be received, and at every version
	// its required entry holds only for what is sent.
	if source.WriteOnly != target.WriteOnly {
		d.addChange(result, path+".writeOnly", ChangeTypeModified, CategorySchema,
			d.gradeWhere(writeOnlyBreaks), source.WriteOnly, target.WriteOnly, "writeOnly changed")
	}

	// Deprecated
	if source.Deprecated != target.Deprecated {
		severity := SeverityInfo
		if d.Mode == ModeBreaking && !source.Deprecated && target.Deprecated {
			severity = SeverityWarning
		}
		d.addChange(result, path+".deprecated", ChangeTypeModified, CategorySchema,
			severity, source.Deprecated, target.Deprecated, "deprecated status changed")
	}
}

// diffEnumUnified compares enum values as JSON values, which tells "1" from 1
// and reads a number alike whatever its Go type.
func (d *Differ) diffEnumUnified(source, target []any, path string, result *DiffResult) {
	// Equal enums, which most are, need no set of keys.
	if equalutil.JSONEqualSlices(source, target) {
		return
	}

	var before, after valueSet
	texts := make(map[string]bool)
	note := func(value any, set *valueSet) {
		set.add(value)
		if text, ok := equalutil.JSONShape(value).(string); ok {
			texts[text] = true
		}
	}
	for _, value := range source {
		note(value, &before)
	}
	for _, value := range target {
		note(value, &after)
	}

	// Without an enum every value is allowed, so a whole enum added restricts and
	// one removed relaxes, whatever its values.
	removed, added := narrowed, widened
	if target == nil {
		removed = widened
	}
	if source == nil {
		added = narrowed
	}

	// An empty enum allows no value, and has none to report.
	switch {
	case source == nil && len(target) == 0:
		d.addChange(result, path, ChangeTypeAdded, CategorySchema,
			d.grade(added, SeverityError, SeverityInfo), nil, target, "enum that allows no value added")
	case target == nil && len(source) == 0:
		d.addChange(result, path, ChangeTypeRemoved, CategorySchema,
			d.grade(removed, SeverityError, SeverityInfo), source, nil, "enum that allows no value removed")
	}

	for _, value := range missingValues(source, &after) {
		d.addChange(result, path, ChangeTypeRemoved, CategorySchema,
			d.grade(removed, SeverityError, SeverityInfo), value, nil, fmt.Sprintf("enum value %s removed", enumText(value, texts)))
	}

	for _, value := range missingValues(target, &before) {
		d.addChange(result, path, ChangeTypeAdded, CategorySchema,
			d.grade(added, SeverityError, SeverityInfo), nil, value, fmt.Sprintf("enum value %s added", enumText(value, texts)))
	}
}

// diffSchemaPropertiesUnified compares the properties of two schemas. In the ways a
// property is not used (see [refDoc.unusedWays]), its schema is as good as one that
// accepts nothing and its required entry holds for nothing. An entry both documents
// have therefore takes effect where such a property is removed, and loses it where
// one is defined.
func (d *Differ) diffSchemaPropertiesUnified(source, target *parser.Schema, path string, visited *schemaVisited, result *DiffResult) {
	if len(source.Properties) == 0 && len(target.Properties) == 0 {
		return
	}
	at := d.at
	defer func() { d.at = at }()
	requiredByBoth := func(name string) bool {
		return isPropertyRequired(name, source.Required) && isPropertyRequired(name, target.Required)
	}

	for name, sourceSchema := range source.Properties {
		propPath := fmt.Sprintf("%s.properties.%s", path, name)
		hidden := d.sourceRefs.unusedWays(sourceSchema)
		if targetSchema, exists := target.Properties[name]; !exists {
			severity := SeverityWarning
			if unused := d.sourceRefs.unusedInPart(sourceSchema); unused != 0 {
				d.at.hidden = at.hidden | everyWay&^unused
				change := d.propertyRemoved(name, parser.NewBoolSchema(false), source, target)
				if requiredByBoth(name) {
					change.effect |= narrowed
				}
				severity = d.gradeImpact(change, SeverityWarning)
			}
			d.at.hidden = at.hidden | hidden
			d.addChange(result, propPath, ChangeTypeRemoved, CategorySchema,
				graver(severity, d.propertyRemovedSeverity(name, source, target)), sourceSchema, nil, fmt.Sprintf("property %q removed", name))
		} else {
			// Property exists in both - recursive comparison
			d.at.hidden = at.hidden | hidden&d.targetRefs.unusedWays(targetSchema)
			d.diffReadOnlyByVersionUnified(name, sourceSchema, targetSchema, target, propPath, result)
			d.diffSchemaRecursiveUnified(sourceSchema, targetSchema, propPath, visited, result)
		}
	}

	for name, targetSchema := range target.Properties {
		if _, exists := source.Properties[name]; !exists {
			severity, hidden := SeverityInfo, d.targetRefs.unusedWays(targetSchema)
			if unused := d.targetRefs.unusedInPart(targetSchema); unused != 0 {
				d.at.hidden = at.hidden | everyWay&^unused
				change := d.propertyAdded(name, parser.NewBoolSchema(false), source, target)
				if requiredByBoth(name) && !d.refTookEntry(source, target, name) {
					change.effect |= widened
				}
				severity = d.gradeImpact(change, SeverityInfo)
			}
			// A server may refuse a readOnly property at every version, and its required
			// entry can hold all the same.
			if d.targetRefs.annotated(targetSchema, saysReadOnly) == yes && !d.undefinedReadOnly(source, name) {
				d.at.hidden = at.hidden | everyWay&^readOnlyBreaks
				severity = graver(severity, d.gradeImpact(d.propertyAdded(name, parser.NewBoolSchema(false), source, target), SeverityInfo))
			}
			d.at.hidden = at.hidden | hidden
			d.addChange(result, fmt.Sprintf("%s.properties.%s", path, name), ChangeTypeAdded, CategorySchema,
				graver(severity, d.propertyAddedSeverity(name, source, target)), nil, targetSchema, fmt.Sprintf("property %q added", name))
		}
	}
}

// refTookEntry reports whether a required entry that the source ignores beside a $ref, where the
// target does not, held for no response before: what the $ref names calls the property writeOnly.
func (d *Differ) refTookEntry(source, target *parser.Schema, name string) bool {
	return d.sourceRefs.onlyRef(source) && !d.targetRefs.onlyRef(target) &&
		d.sourceRefs.unreceivedRequired().of(source, name, maxAppliedPairs) == isUnsent
}

// propertyRemovedSeverity grades the removal of a property. A client that receives
// it loses what it was promised if the property was required, and can get another
// value where the target writes a keyword for the properties it does not define
// that is not as strict (see [Differ.leftoverTook]). One that sends it is refused
// unless what the target asks of such a property lets the value through.
func (d *Differ) propertyRemovedSeverity(name string, source, target *parser.Schema) Severity {
	severity := SeverityWarning
	if isPropertyRequired(name, source.Required) {
		severity = d.grade(widened, SeverityError, SeverityWarning)
	}
	return graver(severity, d.gradeImpact(d.propertyRemoved(name, source.Properties[name], source, target), SeverityWarning))
}

// propertyRemoved returns the impact of removing a property with the given schema.
func (d *Differ) propertyRemoved(name string, property, source, target *parser.Schema) impact {
	return d.undefinedRefuses(inTarget, target, name, property, source, narrowed).
		with(d.undefinedTook(property, inTarget, target, name, widened))
}

// propertyAddedSeverity grades the definition of a property. A client that receives
// it can get a value it could not before unless the source, which did not define it,
// let the value through. One that sent something under that name already is refused
// where the source wrote a keyword for the properties it did not define and the
// definition does not accept all that this took (see [Differ.leftoverTook]). A new
// entry in the required list is a change of its own.
func (d *Differ) propertyAddedSeverity(name string, source, target *parser.Schema) Severity {
	severity := SeverityInfo
	if isPropertyRequired(name, target.Required) && !isPropertyRequired(name, source.Required) {
		severity = d.grade(narrowed, SeverityWarning, SeverityInfo)
	}
	return graver(severity, d.gradeImpact(d.propertyAdded(name, target.Properties[name], source, target), SeverityInfo))
}

// propertyAdded returns the impact of adding a property with the given schema.
func (d *Differ) propertyAdded(name string, property, source, target *parser.Schema) impact {
	return d.undefinedRefuses(inSource, source, name, property, target, widened).
		with(d.undefinedTook(property, inSource, source, name, narrowed))
}

// diffSchemaTupleUnified compares two OAS 2.0 tuple-form values element by
// element, using the same severities as [Differ.diffSchemaPrefixItemsUnified]:
// prefixItems is the JSON Schema 2020-12 spelling of the same construct, so an
// identical edit must report identically under either name. sourceRest and
// targetRest are what each schema asks of the elements past its tuple.
//
// This walks the slices by index rather than with
// [schemautil.SchemaOrBoolSchemas]. That helper skips nil elements, which suits
// a single-document traversal and breaks a paired one: a tuple position is
// meaningful, and a nil on one side alone would shift every later index. Nil
// elements are reachable, since YAML decodes `- null` to one (#510).
func (d *Differ) diffSchemaTupleUnified(source, target []*parser.Schema, sourceRest, targetRest func() leftover, fieldPath, fieldName string, visited *schemaVisited, result *DiffResult) {
	maxLen := max(len(source), len(target))

	for i := range maxLen {
		itemPath := fieldPath + schemautil.IndexSuffix(i)
		switch {
		case i >= len(source):
			d.addChange(result, itemPath, ChangeTypeAdded, CategorySchema,
				d.elementAdded(sourceRest(), i, target[i]), nil, target[i], fmt.Sprintf("%s tuple element added", fieldName))
		case i >= len(target):
			d.addChange(result, itemPath, ChangeTypeRemoved, CategorySchema,
				d.elementRemoved(targetRest(), i, source[i]), source[i], nil, fmt.Sprintf("%s tuple element removed", fieldName))
		default:
			d.diffReadOnlyRuleByVersionUnified(source[i], target[i], itemPath, result)
			d.diffSchemaRecursiveUnified(source[i], target[i], itemPath, visited, result)
		}
	}
}

// shapeChangeMessage describes a schema-or-bool field changing shape, naming
// both shapes in OAS terms rather than in Go type names.
func shapeChangeMessage(fieldName string, sourceKind, targetKind schemaOrBoolKind) string {
	return fmt.Sprintf("%s changed from %s to %s", fieldName,
		schemaOrBoolShapeName(sourceKind), schemaOrBoolShapeName(targetKind))
}

// diffSchemaItemsUnified compares schema Items field
func (d *Differ) diffSchemaItemsUnified(sourceSchema, targetSchema *parser.Schema, path string, visited *schemaVisited, result *DiffResult) {
	source, target := sourceSchema.Items, targetSchema.Items
	grade := func() Severity {
		if tupleRewritten(sourceSchema, targetSchema) {
			return d.tupleRewrittenSeverity(sourceSchema, targetSchema)
		}
		return d.gradeImpact(d.takeover(items, source, target), SeverityWarning)
	}
	sourceType := getSchemaOrBoolKind(source)
	targetType := getSchemaOrBoolKind(target)
	itemsPath := path + ".items"

	// Handle unknown types
	if sourceType == schemaOrBoolUnknown && targetType == schemaOrBoolUnknown {
		return
	}
	if sourceType == schemaOrBoolUnknown {
		d.addChange(result, itemsPath, ChangeTypeModified, CategorySchema,
			d.grade(unknown, SeverityError, SeverityWarning), source, nil, "items holds an unrecognized value in source")
		return
	}
	if targetType == schemaOrBoolUnknown {
		d.addChange(result, itemsPath, ChangeTypeModified, CategorySchema,
			d.grade(unknown, SeverityError, SeverityWarning), nil, target, "items holds an unrecognized value in target")
		return
	}

	// Both nil
	if sourceType == schemaOrBoolNil && targetType == schemaOrBoolNil {
		return
	}

	// Items added
	if sourceType == schemaOrBoolNil && targetType != schemaOrBoolNil {
		d.addChange(result, itemsPath, ChangeTypeAdded, CategorySchema,
			d.readOnlyRuleGrade(grade(), d.ruleReplaced(items, sourceSchema), target), nil, target, "items schema added")
		return
	}

	// Items removed
	if sourceType != schemaOrBoolNil && targetType == schemaOrBoolNil {
		d.addChange(result, itemsPath, ChangeTypeRemoved, CategorySchema,
			grade(), source, nil, "items schema removed")
		return
	}

	// Shape changed
	if sourceType != targetType {
		if acceptsAnything(source) && acceptsAnything(target) {
			return
		}
		d.addChange(result, itemsPath, ChangeTypeModified, CategorySchema,
			d.readOnlyRuleGrade(grade(), source, target), source, target, shapeChangeMessage("items", sourceType, targetType))
		return
	}

	// Both same shape - compare
	switch sourceType {
	case schemaOrBoolSchema:
		d.diffReadOnlyRuleByVersionUnified(source.(*parser.Schema), target.(*parser.Schema), itemsPath, result)
		d.diffSchemaRecursiveUnified(source.(*parser.Schema), target.(*parser.Schema), itemsPath, visited, result)
	case schemaOrBoolTuple:
		d.diffSchemaTupleUnified(source.([]*parser.Schema), target.([]*parser.Schema), d.elementsAfter(inSource, sourceSchema), d.elementsAfter(inTarget, targetSchema), itemsPath, "items", visited, result)
	case schemaOrBoolBool:
		sourceBool := source.(bool)
		targetBool := target.(bool)
		if sourceBool != targetBool {
			d.addChange(result, itemsPath, ChangeTypeModified, CategorySchema,
				grade(), sourceBool, targetBool, fmt.Sprintf("items changed from %v to %v", sourceBool, targetBool))
		}
	case schemaOrBoolNil, schemaOrBoolUnknown:
		// Already handled above before the switch
	}
}

// diffSchemaAdditionalPropertiesUnified compares additionalProperties field
func (d *Differ) diffSchemaAdditionalPropertiesUnified(source, target *parser.Schema, path string, visited *schemaVisited, result *DiffResult) {
	change := func() impact { return d.takeover(properties, source.AdditionalProperties, target.AdditionalProperties) }
	d.diffSchemaAdditionalUnified(source, source.AdditionalProperties, target.AdditionalProperties, properties, change, path, "additionalProperties", visited, result)
}

// diffSchemaAdditionalItemsUnified compares the additionalItems field, which
// carries the same severity policy as additionalProperties.
func (d *Differ) diffSchemaAdditionalItemsUnified(source, target *parser.Schema, path string, visited *schemaVisited, result *DiffResult) {
	change := func() impact {
		if tupleRewritten(source, target) {
			return d.afterTuple(d.elementsAfter(inSource, source)(), d.elementsAfter(inTarget, target)())
		}
		return d.takeover(items, source.AdditionalItems, target.AdditionalItems)
	}
	d.diffSchemaAdditionalUnified(source, source.AdditionalItems, target.AdditionalItems, items, change, path, "additionalItems", visited, result)
}

// diffSchemaAdditionalUnified compares an additionalProperties or
// additionalItems field, named by fieldName, which governs leftovers of the given
// kind. sourceSchema is the schema of the source that may hold it, and change returns what
// the change does.
func (d *Differ) diffSchemaAdditionalUnified(sourceSchema *parser.Schema, source, target any, kind leftoverKind, change func() impact, path, fieldName string, visited *schemaVisited, result *DiffResult) {
	sourceType := getSchemaOrBoolKind(source)
	targetType := getSchemaOrBoolKind(target)
	addPropsPath := path + "." + fieldName

	// Handle unknown types
	if sourceType == schemaOrBoolUnknown && targetType == schemaOrBoolUnknown {
		return
	}
	if sourceType == schemaOrBoolUnknown {
		d.addChange(result, addPropsPath, ChangeTypeModified, CategorySchema,
			d.grade(unknown, SeverityError, SeverityWarning), source, nil, fmt.Sprintf("%s holds an unrecognized value in source", fieldName))
		return
	}
	if targetType == schemaOrBoolUnknown {
		d.addChange(result, addPropsPath, ChangeTypeModified, CategorySchema,
			d.grade(unknown, SeverityError, SeverityWarning), nil, target, fmt.Sprintf("%s holds an unrecognized value in target", fieldName))
		return
	}

	// Both nil
	if sourceType == schemaOrBoolNil && targetType == schemaOrBoolNil {
		return
	}

	// Constraint added
	if sourceType == schemaOrBoolNil && targetType != schemaOrBoolNil {
		d.addChange(result, addPropsPath, ChangeTypeAdded, CategorySchema,
			d.readOnlyRuleGrade(d.additionalSeverity(change(), SeverityInfo), d.ruleReplaced(kind, sourceSchema), target), nil, target, fmt.Sprintf("%s constraint added", fieldName))
		return
	}

	// Constraint removed
	if sourceType != schemaOrBoolNil && targetType == schemaOrBoolNil {
		harmless := SeverityWarning
		if accepted(source) == acceptedNone {
			harmless = SeverityInfo
		}
		d.addChange(result, addPropsPath, ChangeTypeRemoved, CategorySchema,
			d.additionalSeverity(change(), harmless), source, nil, fmt.Sprintf("%s constraint removed", fieldName))
		return
	}

	// Shape changed
	if sourceType != targetType {
		if acceptsAnything(source) && acceptsAnything(target) {
			return
		}
		d.addChange(result, addPropsPath, ChangeTypeModified, CategorySchema,
			d.readOnlyRuleGrade(d.additionalSeverity(change(), SeverityWarning), source, target), source, target, shapeChangeMessage(fieldName, sourceType, targetType))
		return
	}

	// Both same shape - compare
	switch sourceType {
	case schemaOrBoolSchema:
		d.diffReadOnlyRuleByVersionUnified(source.(*parser.Schema), target.(*parser.Schema), addPropsPath, result)
		d.diffSchemaRecursiveUnified(source.(*parser.Schema), target.(*parser.Schema), addPropsPath, visited, result)
	case schemaOrBoolTuple:
		d.diffSchemaTupleUnified(source.([]*parser.Schema), target.([]*parser.Schema), nothingAsked, nothingAsked, addPropsPath, fieldName, visited, result)
	case schemaOrBoolBool:
		sourceBool := source.(bool)
		targetBool := target.(bool)
		if sourceBool != targetBool {
			d.addChange(result, addPropsPath, ChangeTypeModified, CategorySchema,
				d.additionalSeverity(change(), SeverityInfo), sourceBool, targetBool, fmt.Sprintf("%s changed from %v to %v", fieldName, sourceBool, targetBool))
		}
	case schemaOrBoolNil, schemaOrBoolUnknown:
		// Already handled above before the switch
	}
}
