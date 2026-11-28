package generator

import (
	"fmt"
	"sort"
	"strings"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/walker"
)

// rejectBacktickNames refuses a document that names a property, a query
// parameter or a discriminator with a backtick. Those names become the name in
// a `json` struct tag, and encoding/json ignores a tag name it does not accept,
// so the generated field would be sent under its Go field name instead of the
// name the spec gives it. Refusing is the only output that keeps the wire name.
//
// Query parameters are checked only when a client is generated, since that is
// the only place they reach a tag.
func rejectBacktickNames(pr *parser.ParseResult, client bool) error {
	var found []string
	note := func(kind, name, path string) {
		if strings.ContainsRune(name, '`') {
			found = append(found, fmt.Sprintf("%s %q at %s", kind, name, path))
		}
	}

	opts := []walker.Option{
		walker.WithSchemaHandler(func(ctx *walker.WalkContext, schema *parser.Schema) walker.Action {
			for name := range schema.Properties {
				note("property", name, ctx.JSONPath)
			}
			if schema.Discriminator != nil {
				note("discriminator property", schema.Discriminator.PropertyName, ctx.JSONPath)
			}
			return walker.Continue
		}),
	}
	if client {
		opts = append(opts, walker.WithParameterHandler(func(ctx *walker.WalkContext, param *parser.Parameter) walker.Action {
			if param.In == "query" {
				note("query parameter", param.Name, ctx.JSONPath)
			}
			return walker.Continue
		}))
	}
	if err := walker.Walk(pr, opts...); err != nil {
		return fmt.Errorf("generator: checking names: %w", err)
	}
	if len(found) == 0 {
		return nil
	}

	sort.Strings(found)
	const shown = 5
	list := found
	more := ""
	if len(list) > shown {
		more = fmt.Sprintf(" (and %d more)", len(list)-shown)
		list = list[:shown]
	}
	return fmt.Errorf("generator: a backtick cannot appear in a name that becomes a Go struct tag: %s%s", strings.Join(list, "; "), more)
}
