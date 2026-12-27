package generator

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/walker"
)

// jsonTagNameChars is the punctuation encoding/json accepts in a struct tag
// name, besides letters, digits and the space.
const jsonTagNameChars = "!#$%&()*+-./:;<=>?@[]^_{|}~ "

// representableInJSONTag reports whether encoding/json would use name as the
// key for a field tagged with it. It mirrors that package's own check, because
// a tag name it rejects is silently replaced by the Go field name, and a comma
// ends the name and starts the options. A backtick also cannot sit in a raw
// string tag at all.
func representableInJSONTag(name string) bool {
	// "-" alone is a tag that tells encoding/json to omit the field.
	if name == "" || name == "-" {
		return false
	}
	for _, c := range name {
		if !strings.ContainsRune(jsonTagNameChars, c) && !unicode.IsLetter(c) && !unicode.IsDigit(c) {
			return false
		}
	}
	return true
}

// heldByMediaType returns the media type that directly holds the current node,
// or nil.
func heldByMediaType(ctx *walker.WalkContext) *parser.MediaType {
	if ctx.Parent == nil {
		return nil
	}
	mt, _ := ctx.Parent.Node.(*parser.MediaType)
	return mt
}

// isWebhookPathItemParameter reports whether the current parameter is declared
// on a webhook's path item itself, not on an operation.
func isWebhookPathItemParameter(ctx *walker.WalkContext) bool {
	if ctx.Parent == nil || ctx.Parent.Parent != nil || !strings.HasPrefix(ctx.JSONPath, "$.webhooks[") {
		return false
	}
	_, ok := ctx.Parent.Node.(*parser.PathItem)
	return ok
}

// rejectUnrepresentableNames refuses a document that names a property, a query
// parameter or a discriminator with a name that cannot be a `json` struct tag
// name (see representableInJSONTag). The generated field would be sent under
// its Go field name instead of the name the spec gives it, so refusing is the
// only output that keeps the wire name. A backtick is the sharpest case: it
// ends a raw string tag and is how generated code could be injected.
//
// Query parameters are checked only when a client is generated, since that is
// the only place they reach a tag.
func rejectUnrepresentableNames(pr *parser.ParseResult, client bool) error {
	var found []string
	note := func(kind, name, path string) {
		if !representableInJSONTag(name) {
			found = append(found, fmt.Sprintf("%s %q at %s", kind, stringutil.Quoted(name), stringutil.QuotedPath(path)))
		}
	}

	// Nothing is generated from itemSchema, an encoding's headers,
	// components.mediaTypes or a webhook's own parameters, so a name found only
	// there reaches no tag.
	opts := []walker.Option{
		walker.WithParentTracking(),
		walker.WithMediaTypeHandler(func(ctx *walker.WalkContext, _ *parser.MediaType) walker.Action {
			// Only an entry of components.mediaTypes has no parent.
			if ctx.Parent == nil {
				return walker.SkipChildren
			}
			return walker.Continue
		}),
		walker.WithHeaderHandler(func(ctx *walker.WalkContext, _ *parser.Header) walker.Action {
			if heldByMediaType(ctx) != nil {
				return walker.SkipChildren
			}
			return walker.Continue
		}),
		walker.WithParameterHandler(func(ctx *walker.WalkContext, param *parser.Parameter) walker.Action {
			if isWebhookPathItemParameter(ctx) {
				return walker.SkipChildren
			}
			if client && param.In == "query" {
				note("query parameter", param.Name, ctx.JSONPath)
			}
			return walker.Continue
		}),
		walker.WithSchemaHandler(func(ctx *walker.WalkContext, schema *parser.Schema) walker.Action {
			if mt := heldByMediaType(ctx); mt != nil && mt.ItemSchema == schema && mt.Schema != schema {
				return walker.SkipChildren
			}
			for name := range schema.Properties {
				note("property", name, ctx.JSONPath)
			}
			if schema.Discriminator != nil {
				note("discriminator property", schema.Discriminator.PropertyName, ctx.JSONPath)
			}
			return walker.Continue
		}),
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
	return fmt.Errorf("generator: a name that becomes a Go struct tag may use only letters, digits, spaces and %s, "+
		"because encoding/json would send the field under its Go name instead (a backtick is refused for the same reason, and so is the name - on its own, which omits a field): %s%s",
		strings.TrimSuffix(jsonTagNameChars, " "), strings.Join(list, "; "), more)
}
