// made_schemas.go holds the schemas made while an inline declaration is read and
// copied. A component can take a thousand of them to read, is read again at each
// use, and what is kept of them is a type and a few keywords, so each declaration
// is made from the schemas of the one before it.

package converter

import (
	"slices"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// madeSchemas is the schemas made for one declaration at a time. They last until
// reset, so nothing that outlives the declaration may hold one or be keyed by
// one.
type madeSchemas struct {
	// schemas holds the ones made so far, of which this declaration uses the first
	// used.
	schemas []*parser.Schema
	used    int
	// from holds the schema of the source each was copied from, nil for one copied
	// from none.
	from map[*parser.Schema]*parser.Schema
	// types holds what typesOnly returned for each, and sourceTypes for each
	// schema of the source, which lasts as long as the conversion does.
	types, sourceTypes map[*parser.Schema]*parser.Schema
	// open holds the schemas being read, to stop at a cycle, and at is where the
	// reader stands. Both are empty between declarations.
	open map[*parser.Schema]bool
	at   docpath.Path
}

// reset gives back every schema made.
func (m *madeSchemas) reset() {
	m.used = 0
	clear(m.types)
}

// source returns the schema of the source that s was copied from, and whether s
// was made and is not one of the source itself.
func (m *madeSchemas) source(s *parser.Schema) (*parser.Schema, bool) {
	from, made := m.from[s]
	return from, made
}

// blank returns a schema with nothing in it.
func (m *madeSchemas) blank() *parser.Schema {
	if m.used == len(m.schemas) {
		m.schemas = append(m.schemas, &parser.Schema{})
		if m.from == nil {
			m.from = make(map[*parser.Schema]*parser.Schema)
		}
	}
	s := m.schemas[m.used]
	m.used++
	*s = parser.Schema{}
	m.from[s] = nil
	return s
}

// copyOf returns a shallow copy of s.
func (m *madeSchemas) copyOf(s *parser.Schema) *parser.Schema {
	from, made := m.source(s)
	if !made {
		from = s
	}
	own := m.blank()
	*own = *s
	m.from[own] = from
	return own
}

// typesOnly returns the types s and its elements have, and none of their
// constraints, with a const read where consts is set. s is one that
// inlineReader.read has returned, so it holds no cycle. The schema returned is
// not to be written to: it is returned again for s and for itself.
func (m *madeSchemas) typesOnly(s *parser.Schema, consts bool) *parser.Schema {
	if s == nil {
		return nil
	}
	_, made := m.source(s)
	known := &m.sourceTypes
	if made {
		known = &m.types
	}
	if out, ok := (*known)[s]; ok {
		return out
	}
	var out *parser.Schema
	if made {
		out = m.blank()
	} else {
		out = &parser.Schema{}
	}
	out.Type = s.Type
	if schemautil.GetPrimaryType(s) == "" {
		values := s.Enum
		if consts && s.Const != nil {
			values = []any{s.Const}
		}
		if t := typeOfValues(values); t != "" {
			out.Type = t
		}
	}
	each := func(schemas []*parser.Schema) []*parser.Schema {
		types, _ := replaceEach(schemas, func(_ int, s *parser.Schema) *parser.Schema { return m.typesOnly(s, consts) })
		return types
	}
	switch items := s.Items.(type) {
	case *parser.Schema:
		if items != nil {
			out.Items = m.typesOnly(items, consts)
		}
	case []*parser.Schema:
		out.Items = each(items)
	}
	out.PrefixItems = each(s.PrefixItems)
	if *known == nil {
		*known = make(map[*parser.Schema]*parser.Schema)
	}
	(*known)[s], (*known)[out] = out, out
	return out
}

// replaceEach returns schemas with what replace returns in the place of each, and
// whether that changes any. It returns schemas itself where it does not.
func replaceEach(schemas []*parser.Schema, replace func(int, *parser.Schema) *parser.Schema) ([]*parser.Schema, bool) {
	replaced, changed := schemas, false
	for i, s := range schemas {
		by := replace(i, s)
		if by == s {
			continue
		}
		if !changed {
			replaced, changed = slices.Clone(schemas), true
		}
		replaced[i] = by
	}
	return replaced, changed
}
