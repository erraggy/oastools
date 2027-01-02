package schemautil

import (
	"reflect"
	"slices"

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
// else, as an enum with no member does, which admits nothing.
func IsNullOnly(s *parser.Schema) bool {
	// The type and enum settle it for most schemas, before the copy below, which
	// allocates.
	switch {
	case s == nil || EnumIsEmpty(s):
		return false
	case len(s.Enum) == 0:
		if !namesOnlyNull(s.Type) {
			return false
		}
	case len(s.Enum) != 1 || s.Enum[0] != nil || len(GetSchemaTypes(s)) > 0:
		return false
	}
	rest := *s
	rest.Type, rest.Enum = nil, nil
	return reflect.ValueOf(rest).IsZero()
}

// namesOnlyNull reports whether typ, a schema's `type`, is "null" or a list of
// "null" alone.
func namesOnlyNull(typ any) bool {
	switch t := typ.(type) {
	case string:
		return t == "null"
	case []any:
		return len(t) == 1 && t[0] == "null"
	case []string:
		return len(t) == 1 && t[0] == "null"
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

// NullReading is what [ReadNull] finds a schema to say about null.
type NullReading int

const (
	// NullUnsettled: another schema decides, one named by a $ref or held in a
	// composition.
	NullUnsettled NullReading = iota
	// NullAdmitted: null is accepted.
	NullAdmitted
	// NullRefused: null is not accepted.
	NullRefused
)

// ReadNull reports whether s, read at version, accepts null, from the keywords
// of s alone:
//
//   - An enum with no null member refuses it at every version, and from OAS 3.1
//     a const that is not null does.
//   - At OAS 2.0 nothing else stands against `x-nullable: true`.
//   - A type that [TypeAdmitsNull] does not find to admit null refuses it.
//   - Otherwise a keyword that [LeavesNullUnsettled] names leaves it unsettled.
//
// Before OAS 3.1 a $ref hides everything beside it, so it is always unsettled.
// A const of null reads as no const, which [parser.Schema] cannot tell from it,
// and an empty enum, which admits nothing, reads as no enum.
func ReadNull(s *parser.Schema, version parser.OASVersion) NullReading {
	switch {
	case s.Ref != "" && version < parser.OASVersion310:
		return NullUnsettled
	case EnumRefusesNull(s) || ConstRefusesNull(s, version):
		return NullRefused
	case version < parser.OASVersion300 && HasNullableExtension(s):
		return NullAdmitted
	case !TypeAdmitsNull(s, version):
		return NullRefused
	case LeavesNullUnsettled(s, version):
		return NullUnsettled
	}
	return NullAdmitted
}

// LeavesNullUnsettled reports whether s has a keyword holding or naming another
// schema that can refuse null whatever the type of s admits: a $ref, allOf,
// oneOf, not, an anyOf with no member that is null alone, and from OAS 3.1 a
// $dynamicRef or if.
func LeavesNullUnsettled(s *parser.Schema, version parser.OASVersion) bool {
	return s.Ref != "" || len(s.AllOf) > 0 || len(s.OneOf) > 0 || s.Not != nil ||
		len(s.AnyOf) > 0 && !slices.ContainsFunc(s.AnyOf, IsNullOnly) ||
		version >= parser.OASVersion310 && (s.DynamicRef != "" || s.If != nil)
}

// EnumIsEmpty reports whether s has an enum with no member, which admits nothing,
// null included.
func EnumIsEmpty(s *parser.Schema) bool { return s.Enum != nil && len(s.Enum) == 0 }

// EnumRefusesNull reports whether s has an enum with members that leaves null
// out. [EnumIsEmpty] answers for one with none.
func EnumRefusesNull(s *parser.Schema) bool {
	return len(s.Enum) > 0 && !slices.Contains(s.Enum, nil)
}

// ConstRefusesNull reports whether s has a const that is not null, which only
// OAS 3.1 and later give meaning.
func ConstRefusesNull(s *parser.Schema, version parser.OASVersion) bool {
	return s.Const != nil && version >= parser.OASVersion310
}

// TypeAdmitsNull reports whether the type of s lets null through at version: s
// has no type, names "null" in it, or has a nullable that applies.
func TypeAdmitsNull(s *parser.Schema, version parser.OASVersion) bool {
	types := GetSchemaTypes(s)
	return len(types) == 0 || slices.Contains(types, "null") || NullableApplies(s, version)
}

// NullableApplies reports whether s has a `nullable: true` that version gives
// effect: only OAS 3.0 has the keyword, and applies it only beside a type, and
// not beside a $ref.
func NullableApplies(s *parser.Schema, version parser.OASVersion) bool {
	return s.Nullable && s.Ref == "" && version >= parser.OASVersion300 && version < parser.OASVersion310 &&
		len(GetSchemaTypes(s)) > 0
}
