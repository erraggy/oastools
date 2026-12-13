package builder

import (
	"reflect"

	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// xNullable is the extension OAS 2.0 tooling reads as nullable, since OAS 2.0
// has no keyword for it.
const xNullable = "x-nullable"

// admitNull makes s also admit null, in the spelling of b's version (#730):
//
//   - OAS 3.1 and later: "null" in `type`, or for a $ref an anyOf of the $ref
//     and a null schema.
//   - OAS 3.0: `nullable: true`.
//   - OAS 2.0: `x-nullable: true`.
//
// In OAS 2.0 and 3.0 a $ref is wrapped in an allOf, since a keyword beside a
// $ref is ignored there. A schema with neither a type nor a $ref already admits
// null and is left as it is. enum is left as written.
func (b *Builder) admitNull(s *parser.Schema) {
	if s.Ref != "" {
		ref := &parser.Schema{Ref: s.Ref}
		s.Ref = ""
		if b.version >= parser.OASVersion310 {
			s.AnyOf = []*parser.Schema{ref, {Type: "null"}}
			return
		}
		s.AllOf = []*parser.Schema{ref}
	} else if !hasType(s.Type) {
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

// wrapRef moves the $ref of s into an allOf when s has a keyword beside it and
// b's version is below OAS 3.1, which ignores a keyword beside a $ref.
func (b *Builder) wrapRef(s *parser.Schema) {
	if s.Ref == "" || b.version >= parser.OASVersion310 {
		return
	}
	rest := *s
	rest.Ref = ""
	if reflect.ValueOf(rest).IsZero() {
		return
	}
	s.AllOf = []*parser.Schema{{Ref: s.Ref}}
	s.Ref = ""
}
