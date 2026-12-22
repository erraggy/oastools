package builder

import (
	"reflect"

	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

const xNullable = schemautil.ExtensionNullable

// The extensions that stand in at OAS 2.0 for keywords it lacks.
const (
	xWriteOnly  = schemautil.ExtensionWriteOnly
	xDeprecated = schemautil.ExtensionDeprecated
	xExample    = schemautil.ExtensionExample
)

// admitNull makes s also admit null, in the spelling of b's version (#730). The
// rule is [schemautil.AdmitNull], which the converter shares.
func (b *Builder) admitNull(s *parser.Schema) {
	schemautil.AdmitNull(s, b.version)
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
