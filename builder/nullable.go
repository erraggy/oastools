package builder

import (
	"reflect"

	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

const xNullable = schemautil.ExtensionNullable

// The extensions that stand in at OAS 2.0 for keywords it lacks.
const (
	xWriteOnly  = "x-write-only"
	xDeprecated = "x-deprecated"
	xExample    = "x-example"
)

// admitNull makes s also admit null, in the spelling of b's version (#730):
//
//   - OAS 3.1 and later: "null" in `type`.
//   - OAS 3.0: `nullable: true`.
//   - OAS 2.0: `x-nullable: true`.
//
// A $ref has no type to widen. From OAS 3.0 it becomes an anyOf of the $ref and
// a schema admitting only null; at OAS 2.0, which has no anyOf, it gets the
// extension. A schema with neither a type nor a $ref is left as it is: no
// type means every type, null included. enum is left as written.
func (b *Builder) admitNull(s *parser.Schema) {
	switch {
	case s.Ref != "" && b.version >= parser.OASVersion300:
		null := &parser.Schema{Type: "null"}
		if b.version < parser.OASVersion310 {
			// OAS 3.0 has no null type, and nullable needs a type beside it.
			null = &parser.Schema{Enum: []any{nil}}
		}
		s.AnyOf = []*parser.Schema{{Ref: s.Ref}, null}
		s.Ref = ""
		return
	case s.Ref == "" && !hasType(s.Type):
		return
	}
	switch {
	case b.version >= parser.OASVersion310:
		s.Type, _ = schemautil.WithNullType(s.Type)
	case b.version >= parser.OASVersion300:
		s.Nullable = true
	default:
		if s.Extra == nil {
			s.Extra = make(map[string]any, 1)
		}
		s.Extra[xNullable] = true
	}
}

// excludeNull removes the null admitNull adds to a schema with a type. The type
// is replaced, not edited, so a type list s shares is left as it is.
func excludeNull(s *parser.Schema) {
	s.Nullable = false
	delete(s.Extra, xNullable)
	if !schemautil.IsNullable(s) {
		return
	}
	types := schemautil.GetSchemaTypes(s)
	kept := make([]any, 0, len(types))
	for _, t := range types {
		if t != "null" {
			kept = append(kept, t)
		}
	}
	switch len(kept) {
	case 0: // null alone: there is no other type to leave
	case 1:
		s.Type = kept[0]
	default:
		s.Type = kept
	}
}

// hasType reports whether typ, a schema's `type`, names at least one type.
func hasType(typ any) bool {
	switch t := typ.(type) {
	case string:
		return t != ""
	case []any:
		return len(t) > 0
	case []string:
		return len(t) > 0
	}
	return false
}

// wrapRef returns s with its $ref moved into an allOf when s has a keyword
// beside the $ref and version is OAS 2.0 or 3.0, which ignore such a keyword.
// It returns s itself when there is nothing to move, and a copy otherwise, so a
// schema the caller holds is never changed.
func wrapRef(s *parser.Schema, version parser.OASVersion) *parser.Schema {
	if s == nil || s.Ref == "" || version >= parser.OASVersion310 {
		return s
	}
	rest := *s
	rest.Ref = ""
	if reflect.ValueOf(rest).IsZero() {
		return s
	}
	wrapped := copySchema(s)
	wrapped.AllOf = append([]*parser.Schema{{Ref: s.Ref}}, s.AllOf...)
	wrapped.Ref = ""
	return wrapped
}
