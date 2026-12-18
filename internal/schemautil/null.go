package schemautil

import (
	"reflect"

	"github.com/erraggy/oastools/parser"
)

// NullOnly returns a schema admitting null and nothing else, spelled for
// version, which is OAS 3.0 or later. OAS 3.0 has no null type, so there it is
// an enum whose one member is null.
func NullOnly(version parser.OASVersion) *parser.Schema {
	if version < parser.OASVersion310 {
		return &parser.Schema{Enum: []any{nil}}
	}
	return &parser.Schema{Type: "null"}
}

// IsNullOnly reports whether s is a schema [NullOnly] returns for some version:
// a type of "null" alone, written as a string or a one-element list, or an enum
// of null alone. Any other keyword, an extension included, makes it something
// else.
func IsNullOnly(s *parser.Schema) bool {
	if s == nil {
		return false
	}
	rest := *s
	rest.Type, rest.Enum = nil, nil
	if !reflect.ValueOf(rest).IsZero() {
		return false
	}
	types := GetSchemaTypes(s)
	switch {
	case len(s.Enum) == 0:
		return len(types) == 1 && types[0] == "null"
	case len(types) == 0:
		return len(s.Enum) == 1 && s.Enum[0] == nil
	}
	return false
}

// refusesNullWithoutType reports whether s has a keyword that can refuse null
// and has no type of its own to widen: $ref, allOf, anyOf, oneOf or not.
func refusesNullWithoutType(s *parser.Schema) bool {
	return s.Ref != "" || len(s.AllOf) > 0 || len(s.AnyOf) > 0 || len(s.OneOf) > 0 || s.Not != nil
}

// AdmitNull makes s also admit null, in the spelling of version (#730, #806):
//
//   - OAS 3.1 and later: "null" in `type`.
//   - OAS 3.0: `nullable: true`.
//   - OAS 2.0: `x-nullable: true`.
//
// A $ref, allOf, anyOf, oneOf or not has no type to widen. From OAS 3.0 they
// move into the first member of an anyOf whose second admits only null (an
// allOf of one schema becomes that schema, since it says the same); at OAS 2.0,
// which has no anyOf, the extension says it. A schema with neither a type nor
// one of those keywords is left as it is: nothing in it refuses null. enum and
// const are left as written, so one leaving null out still refuses it.
//
// It reports whether it widened a type and whether it wrote the anyOf.
func AdmitNull(s *parser.Schema, version parser.OASVersion) (widened, wrapped bool) {
	typed := len(GetSchemaTypes(s)) > 0
	composed := refusesNullWithoutType(s)
	if !typed && !composed {
		return false, false
	}
	if version < parser.OASVersion300 {
		if s.Extra == nil {
			s.Extra = make(map[string]any, 1)
		}
		s.Extra[ExtensionNullable] = true
		return typed, false
	}
	if composed {
		branch := &parser.Schema{Ref: s.Ref, AllOf: s.AllOf, AnyOf: s.AnyOf, OneOf: s.OneOf, Not: s.Not}
		if branch.Ref == "" && len(branch.AllOf) == 1 && branch.AllOf[0] != nil &&
			branch.AnyOf == nil && branch.OneOf == nil && branch.Not == nil {
			branch = branch.AllOf[0]
		}
		s.Ref, s.AllOf, s.OneOf, s.Not = "", nil, nil, nil
		s.AnyOf = []*parser.Schema{branch, NullOnly(version)}
	}
	if typed {
		if version >= parser.OASVersion310 {
			s.Type, _ = WithNullType(s.Type)
		} else {
			s.Nullable = true
		}
	}
	return typed, composed
}
