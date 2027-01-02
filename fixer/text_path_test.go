package fixer

import (
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
)

// These take the path as text, for a test that starts a walk in the middle.

func (f *Fixer) fixSchemaCSVEnums(schema *parser.Schema, path string, result *FixResult) {
	(&csvEnumPass{f: f, result: result}).fixSchemaCSVEnumsAt(schema, docpath.RouteOf(path))
}

func (c *RefCollector) addRef(ref, location string, refType RefType) {
	c.addRefAt(ref, docpath.RouteOf(location), refType)
}

func (c *RefCollector) collectSchemaOrBoolRefs(field any, parent, member string) {
	c.collectSchemaOrBoolRefsAt(field, docpath.RouteOf(parent), strings.TrimPrefix(member, "."))
}

func (c *RefCollector) collectRefsFromMap(m map[string]any, path string) {
	c.collectRefsFromMapWithDepth(m, docpath.RouteOf(path), 0)
}
