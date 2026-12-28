package differ

import (
	"slices"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// The schemas of a oneOf exclude each other where a value matches exactly one, so
// what one of them accepts more of the oneOf refuses, as far as another accepts it
// too. The functions here say where two schemas are known to share no value.

// maxDisjointDepth bounds how far down properties two schemas are told apart by
// theirs.
const maxDisjointDepth = 4

// The work of telling entries apart is bounded for each entry of a oneOf, and for
// all of them, counted in values compared. Past the bound an entry is not known to
// be apart from the rest. It is counted anew for each entry, so that the order they
// are asked about in changes no answer.
const (
	maxEntryWork = 50_000
	maxOneOfWork = 20_000_000
	// schemaWork is the work of comparing two schemas, beside that of their values.
	schemaWork = 10
)

// valueTypes is a set of the types a value can have. A number is an integer or not.
type valueTypes uint8

const (
	nullType valueTypes = 1 << iota
	booleanType
	integerType
	fractionType
	stringType
	arrayType
	objectType

	anyType = nullType | booleanType | integerType | fractionType | stringType | arrayType | objectType
)

func namedTypes(typ any) valueTypes {
	names, ok := schemautil.TypeNames(typ)
	if !ok || len(names) == 0 {
		return anyType
	}
	var types valueTypes
	for _, name := range names {
		switch name {
		case "null":
			types |= nullType
		case "boolean":
			types |= booleanType
		case "integer":
			types |= integerType
		case "number":
			types |= integerType | fractionType
		case "string":
			types |= stringType
		case "array":
			types |= arrayType
		case "object":
			types |= objectType
		default:
			return anyType
		}
	}
	return types
}

func typeOfValue(value any) valueTypes {
	switch equalutil.JSONShape(value).(type) {
	case nil:
		return nullType
	case bool:
		return booleanType
	case string:
		return stringType
	case []any:
		return arrayType
	case map[string]any:
		return objectType
	}
	return integerType | fractionType
}

// shape is what a schema asks of a value, as far as two schemas are told apart by
// it. What is left out of it can only make the schema accept less.
type shape struct {
	types valueTypes // none if it accepts nothing
	// limits holds the values each enum or const allows, and required the
	// properties an object has to have wherever the schema is used.
	limits   [][]any
	required []string
	// parts are the schema, what its $ref names and its allOf entries.
	parts []*parser.Schema
}

func (r *refDoc) shapeOf(schema *parser.Schema) *shape {
	if known := r.shapes[schema]; known != nil {
		return known
	}
	s := &shape{types: anyType}
	r.addPart(s, schema, make(map[*parser.Schema]bool))
	if len(s.required) > 0 {
		s.required = r.alwaysRequired(schema, s.required)
	}
	if r.shapes == nil {
		r.shapes = make(map[*parser.Schema]*shape)
	}
	r.shapes[schema] = s
	return s
}

func (r *refDoc) addPart(s *shape, schema *parser.Schema, seen map[*parser.Schema]bool) {
	if schema == nil || seen[schema] {
		return
	}
	seen[schema] = true
	if schema.Ref != "" {
		if _, target, ok := pathutil.LookupComponent(r.schemas, schema.Ref, r.schemaPrefix); ok {
			r.addPart(s, target, seen)
		}
		if !r.besideSchemaRef {
			return
		}
	}
	if acceptsNothing(schema) {
		s.types = 0
		return
	}
	s.parts = append(s.parts, schema)

	types := namedTypes(schema.Type)
	if values, limited := allowedValues(schema); limited {
		if schema.Nullable {
			values = append(slices.Clone(values), nil)
		}
		s.limits = append(s.limits, values)
		var held valueTypes
		for _, value := range values {
			held |= typeOfValue(value)
		}
		types &= held
	}
	if schema.Nullable {
		types |= nullType
	}
	s.types &= types

	s.required = append(s.required, schema.Required...)
	for _, entry := range schema.AllOf {
		r.addPart(s, entry, seen)
	}
}

// alwaysRequired returns the required names of a schema but for those of a property
// that it, or a schema applied with it, says is left out one way: a writeOnly one,
// and before OAS 3.1 a readOnly one (see [refDoc.unusedWays]), whether the property's
// schema says so or one applied to the property does.
func (r *refDoc) alwaysRequired(schema *parser.Schema, names []string) []string {
	left := make(map[string]bool)
	if r.anyInPlace(schema, func(part *parser.Schema) bool {
		for name, property := range part.Properties {
			// The annotation can stand on a schema applied to the property, and a
			// reference that is not followed may lead to either one.
			// A property that is both is asked for either way.
			if readOnly, writeOnly := r.readOrWriteOnly(property); readOnly && writeOnly {
				continue
			}
			left[name] = left[name] || r.anyInPlace(property, func(applied *parser.Schema) bool {
				return applied.WriteOnly || applied.ReadOnly && r.readOnlyUnsent
			})
		}
		return false
	}) {
		return nil // a reference that is not followed may say so of any
	}
	return slices.DeleteFunc(names, func(name string) bool { return left[name] })
}

// disjoint reports whether two schemas are known to accept no value both do: their
// types differ, or the values of their enums, or where both take only objects, a
// property that one of them requires and the other refuses. It takes what it does
// from work, and knows nothing once that is used up.
func (r *refDoc) disjoint(a, b *parser.Schema, depth int, work *int) bool {
	if *work -= schemaWork; *work < 0 {
		return false
	}
	one, two := r.shapeOf(a), r.shapeOf(b)
	shared := one.types & two.types
	if shared == 0 {
		return true
	}
	for _, values := range one.limits {
		for _, others := range two.limits {
			if *work -= len(values) * len(others); *work < 0 {
				return false
			}
			if !slices.ContainsFunc(values, func(value any) bool { return containsValue(others, value) }) {
				return true
			}
		}
	}
	return shared == objectType && depth < maxDisjointDepth && (r.requiresRefused(one, two, depth, work) || r.requiresRefused(two, one, depth, work))
}

// requiresRefused reports whether a schema requires a property with values that
// another is known to refuse.
func (r *refDoc) requiresRefused(one, two *shape, depth int, work *int) bool {
	return slices.ContainsFunc(one.required, func(name string) bool {
		return slices.ContainsFunc(two.parts, func(other *parser.Schema) bool {
			property, defined := other.Properties[name]
			if !defined {
				return acceptsNothingUnder(other, name)
			}
			return slices.ContainsFunc(one.parts, func(own *parser.Schema) bool {
				value, ok := own.Properties[name]
				return ok && r.disjoint(value, property, depth+1, work)
			})
		})
	})
}

// acceptsNothingUnder reports whether a schema is known to refuse every object that
// has a property it does not define.
func acceptsNothingUnder(schema *parser.Schema, name string) bool {
	if accepted(schema.AdditionalProperties) != acceptedNone {
		return false
	}
	for pattern := range schema.PatternProperties {
		if matches, known := plainPatternMatches(pattern, name); matches || !known {
			return false
		}
	}
	return true
}

// overlaps reports whether the entry of a oneOf at an index may accept a value
// another entry does.
func (r *refDoc) overlaps(entries []*parser.Schema, index int) bool {
	work := min(maxEntryWork, maxOneOfWork/len(entries))
	for i, entry := range entries {
		if i != index && !r.disjoint(entries[index], entry, 0, &work) {
			return true
		}
	}
	return false
}
