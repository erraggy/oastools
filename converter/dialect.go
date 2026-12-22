// dialect.go reads the JSON Schema dialect an OAS 3.1 or later document says its
// schemas are written in, with `$schema` or `jsonSchemaDialect`. The dialects
// differ in what a keyword beside a $ref does, and in which keywords they have.

package converter

import (
	"fmt"
	"strings"
	"time"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// schemaDraft is the draft of JSON Schema a dialect is built on. The known ones
// are in the order they were published.
type schemaDraft int

const (
	// draftUnknown is a dialect this package has no reading of.
	draftUnknown schemaDraft = iota
	draft04
	draft06
	draft07
	draft2019
	draft2020
)

// draftOf returns the draft dialect is built on. "" is a schema and document
// that name none, which the version's own dialect reads. An id is known with or
// without the empty fragment that ends the older ones, and that fragment alone
// names nothing known.
func draftOf(dialect string) schemaDraft {
	if dialect == "" {
		return draft2020
	}
	id := strings.TrimSuffix(dialect, "#")
	switch id {
	case "http://json-schema.org/draft-04/schema":
		return draft04
	case "http://json-schema.org/draft-06/schema":
		return draft06
	case "http://json-schema.org/draft-07/schema":
		return draft07
	case "https://json-schema.org/draft/2019-09/schema":
		return draft2019
	case "https://json-schema.org/draft/2020-12/schema":
		return draft2020
	}
	if isOASDialect(id) {
		return draft2020
	}
	return draftUnknown
}

// isOASDialect reports whether id is one of the OAS 3.1 or 3.2 dialects, named
// as the base one or by the date it was published. All are built on 2020-12.
func isOASDialect(id string) bool {
	for _, prefix := range []string{"https://spec.openapis.org/oas/3.1/dialect/", schemautil.DialectOAS32Prefix} {
		if name, ok := strings.CutPrefix(id, prefix); ok {
			_, err := time.Parse(time.DateOnly, name)
			return name == "base" || err == nil
		}
	}
	return false
}

// refSiblingReading is what a keyword beside a $ref does in a schema.
type refSiblingReading int

const (
	refSiblingsIgnored refSiblingReading = iota
	refSiblingsApply
	// refSiblingsUnknown is the reading of a dialect this package does not know.
	refSiblingsUnknown
)

// refSiblingsIn is refSiblingsUnder for the dialect of s.
func (c *Converter) refSiblingsIn(version parser.OASVersion, s *parser.Schema, held schemaSurvey) refSiblingReading {
	return c.refSiblingsUnder(version, c.dialectOf(s, held))
}

// refSiblingsUnder returns what a keyword beside a $ref does in a schema read by
// dialect in a document of version. OAS 2.0 and 3.0 ignore it. From OAS 3.1 the
// dialect says: JSON Schema ignores it through draft-07 and applies it from
// 2019-09.
func (c *Converter) refSiblingsUnder(version parser.OASVersion, dialect string) refSiblingReading {
	if !c.isOAS31OrLater(version) {
		return refSiblingsIgnored
	}
	switch draft := draftOf(dialect); {
	case draft == draftUnknown:
		return refSiblingsUnknown
	case draft < draft2019:
		return refSiblingsIgnored
	}
	return refSiblingsApply
}

// dialectOf returns the dialect s is read by, for an OAS 3.1 or later document:
// the nearest `$schema` on s or a schema holding it, else the document's
// `jsonSchemaDialect`, else "".
func (c *Converter) dialectOf(s *parser.Schema, held schemaSurvey) string {
	if dialect, ok := held.dialects[s]; ok {
		return dialect
	}
	return c.documentDialect
}

// refSiblingIgnorer names, for the start of a sentence, what ignores a keyword
// beside the $ref of s in a document of version, written as name.
func (c *Converter) refSiblingIgnorer(version parser.OASVersion, name string, s *parser.Schema, held schemaSurvey) string {
	if !c.isOAS31OrLater(version) {
		return "OAS " + name
	}
	return fmt.Sprintf("The dialect '%s'", c.dialectOf(s, held))
}

// enclosingDialects returns the dialect of schema and of each schema nested in
// it that a `$schema`, its own or the nearest above it, names.
func enclosingDialects(schema *parser.Schema) map[*parser.Schema]string {
	type scope struct {
		depth   int
		dialect string
	}
	// The scopes the schema visited stands in, innermost last.
	var open []scope
	dialects := make(map[*parser.Schema]string)
	var trail docpath.Path
	walkSchemasTrail(schema, &trail, func(s *parser.Schema) {
		depth := trail.Len()
		for len(open) > 0 && open[len(open)-1].depth >= depth {
			open = open[:len(open)-1]
		}
		if s.Schema != "" {
			open = append(open, scope{depth, s.Schema})
		}
		if len(open) > 0 {
			dialects[s] = open[len(open)-1].dialect
		}
	})
	return dialects
}

// withoutUnreadKeywords returns s, or a shallow copy of it without the keywords
// that can refuse null and that dialect does not have: const came with draft-06,
// if with draft-07 and $dynamicRef with 2020-12. Which keywords a dialect that is
// not known has is not known, so s is returned as it is.
func withoutUnreadKeywords(s *parser.Schema, dialect string) *parser.Schema {
	draft := draftOf(dialect)
	if draft == draftUnknown || draft == draft2020 || s.Const == nil && s.If == nil && s.DynamicRef == "" {
		return s
	}
	read := *s
	read.DynamicRef = ""
	if draft < draft07 {
		read.If = nil
	}
	if draft < draft06 {
		read.Const = nil
	}
	return &read
}
