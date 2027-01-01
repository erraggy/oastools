package fixer

import (
	"slices"

	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// fixNullable writes the `nullable: true` of a schema in an OAS 3.1 or later
// document as "null" in its type. OAS 3.1 removed the keyword, so there it says
// nothing, and a schema written with it refuses the null its author meant to
// admit.
//
// It does what the converter does for a 3.0 source: OAS 3.0 applies the keyword
// only beside a type in the same Schema Object, and every other keyword still
// has its say over null. A nullable with no type beside it is left as written,
// since what the author meant by it cannot be told from the schema, and the
// validator goes on warning about it.
func (f *Fixer) fixNullable(doc *parser.OAS3Document, result *FixResult) {
	if doc.OASVersion < parser.OASVersion310 {
		return
	}
	walkSchemas(doc, func(w *schemaWalk, s *parser.Schema) {
		if !s.Nullable {
			return
		}
		before := s.Type
		after, typed := schemautil.WithNullType(typeList(before))
		if !typed {
			return
		}
		hadNull := schemautil.IsNullable(s)
		s.Type, s.Nullable = after, false

		f.addFix(result, func() Fix {
			description := "replaced 'nullable: true' by 'null' in 'type'"
			if hadNull {
				description = "removed 'nullable: true' beside a 'type' that has 'null' already"
			}
			if schemautil.EnumRefusesNull(s) || schemautil.ConstRefusesNull(s, doc.OASVersion) {
				description += "; null is still not accepted, since 'enum' or 'const' leaves it out"
			}
			return Fix{
				Type:        FixTypeNullableReplaced,
				Path:        w.at().String(),
				Description: description,
				Before:      before,
				After:       after,
			}
		})
	})
}

// typeList returns typ with no room left in a list, so that appending to it makes
// a new list and writes nothing another holder of this one could come to see.
func typeList(typ any) any {
	switch t := typ.(type) {
	case []any:
		return slices.Clip(t)
	case []string:
		return slices.Clip(t)
	}
	return typ
}
