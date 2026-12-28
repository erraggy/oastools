package generator

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/erraggy/oastools/internal/issuecap"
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

// heldByOutermostPathItem reports whether the current node is declared on a path
// item itself, not on an operation, and that path item is in no other object, as
// one under a callback is.
func heldByOutermostPathItem(ctx *walker.WalkContext) bool {
	if ctx.Parent == nil || ctx.Parent.Parent != nil {
		return false
	}
	_, ok := ctx.Parent.Node.(*parser.PathItem)
	return ok
}

// refusedName is a name of the document that cannot be a tag name. The path is
// kept as a place and not as text, since a document can have many such names
// under one long path.
type refusedName struct {
	kind, name string
	at         walker.Path
}

// String is what the error says of a refused name.
func (r refusedName) String() string {
	return fmt.Sprintf("%s %q at %s", r.kind, stringutil.Quoted(r.name), stringutil.QuotedPath(r.at.String()))
}

// compareRefusedNames orders refused names as their full texts sort: the kind,
// the name in quotes and the path.
func compareRefusedNames(a, b refusedName) int {
	return cmp.Or(
		strings.Compare(a.kind, b.kind),
		compareQuoted(a.name, b.name),
		a.at.Compare(b.at),
	)
}

// compareQuoted compares two strings as strconv.Quote writes them, which is not
// always how they compare themselves: a newline is written \n. A string is
// quoted one character at a time, so only the first one that differs decides.
func compareQuoted(a, b string) int {
	for a != "" && b != "" {
		_, sizeA := utf8.DecodeRuneInString(a)
		_, sizeB := utf8.DecodeRuneInString(b)
		if a[:sizeA] != b[:sizeB] {
			return strings.Compare(strconv.Quote(a[:sizeA]), strconv.Quote(b[:sizeB]))
		}
		a, b = a[sizeA:], b[sizeB:]
	}
	_, sizeA := utf8.DecodeRuneInString(a)
	_, sizeB := utf8.DecodeRuneInString(b)
	return strings.Compare(strconv.Quote(a[:sizeA]), strconv.Quote(b[:sizeB]))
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
	var found []refusedName
	first := issuecap.Keeper[refusedName]{Max: 5, Compare: compareRefusedNames}
	note := func(kind, name string, ctx *walker.WalkContext) {
		if !representableInJSONTag(name) {
			first.Offer(&found, refusedName{kind: kind, name: name, at: ctx.Path()})
		}
	}
	// inWebhook says whether the path item met last, of those that are in no
	// other object, is a webhook. One under components never is, and is not
	// asked for the text of its path: a callback there can hold many of them
	// under one long name.
	inWebhook := false

	// Nothing is generated from itemSchema, an encoding's headers,
	// components.mediaTypes or a webhook's own parameters, so a name found only
	// there reaches no tag.
	opts := []walker.Option{
		walker.WithParentTracking(),
		walker.WithLazyPaths(),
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
		walker.WithPathItemHandler(func(ctx *walker.WalkContext, _ *parser.PathItem) walker.Action {
			if ctx.Parent == nil {
				inWebhook = !ctx.IsComponent && strings.HasPrefix(ctx.Path().String(), "$.webhooks[")
			}
			return walker.Continue
		}),
		walker.WithParameterHandler(func(ctx *walker.WalkContext, param *parser.Parameter) walker.Action {
			if inWebhook && heldByOutermostPathItem(ctx) {
				return walker.SkipChildren
			}
			if client && param.In == "query" {
				note("query parameter", param.Name, ctx)
			}
			return walker.Continue
		}),
		walker.WithSchemaHandler(func(ctx *walker.WalkContext, schema *parser.Schema) walker.Action {
			if mt := heldByMediaType(ctx); mt != nil && mt.ItemSchema == schema && mt.Schema != schema {
				return walker.SkipChildren
			}
			for name := range schema.Properties {
				note("property", name, ctx)
			}
			if schema.Discriminator != nil {
				note("discriminator property", schema.Discriminator.PropertyName, ctx)
			}
			return walker.Continue
		}),
	}
	if err := walker.Walk(pr, opts...); err != nil {
		return fmt.Errorf("generator: checking names: %w", err)
	}
	omitted := first.Finish(&found)
	if len(found) == 0 {
		return nil
	}

	shown := make([]string, 0, len(found))
	for _, name := range found {
		shown = append(shown, name.String())
	}
	more := ""
	if omitted > 0 {
		more = fmt.Sprintf(" (and %d more)", omitted)
	}
	return fmt.Errorf("generator: a name that becomes a Go struct tag may use only letters, digits, spaces and %s, "+
		"because encoding/json would send the field under its Go name instead (a backtick is refused for the same reason, and so is the name - on its own, which omits a field): %s%s",
		strings.TrimSuffix(jsonTagNameChars, " "), strings.Join(shown, "; "), more)
}
