// unevaluated_items.go reports an unevaluatedItems that the items a conversion
// to OAS 3.0 writes leaves with nothing to refuse.

package converter

import (
	"reflect"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/parser"
)

// unevaluatedHolder is a schema whose unevaluatedItems refuses some array in the
// source, and where it is.
type unevaluatedHolder struct {
	at       docpath.Place
	reported bool
}

// unevaluatedHolders holds, for each schema that applies to the same array as an
// unevaluatedItems and that it takes account of, the schema holding it: that
// schema itself, and those in its allOf, anyOf, oneOf and if, and in its then and
// else where it has an if, without which neither applies. A dependentSchemas
// applies to objects alone, so its schemas are not among them. A nil one holds
// none.
type unevaluatedHolders map[*parser.Schema]*unevaluatedHolder

// unevaluatedItemsApply reports whether s has an unevaluatedItems with elements
// to constrain as far as the other keywords of s alone say: items covers every
// element, and prefixItems the first ones.
func unevaluatedItemsApply(s *parser.Schema) bool {
	switch u := s.UnevaluatedItems.(type) {
	case nil:
		return false
	case bool:
		if u {
			return false
		}
	case *parser.Schema:
		if u == nil || onlyDescribes(u) {
			return false
		}
	}
	return s.Items == nil && holdsMoreThan(s, len(s.PrefixItems))
}

// onlyDescribes reports whether s holds nothing but keywords that refuse no
// value: none at all, or those that describe (title, description, $comment,
// default, example, examples, deprecated, readOnly, writeOnly, externalDocs, xml)
// and extensions. A keyword the converter has no field for may refuse a value, so
// it is not among them.
func onlyDescribes(s *parser.Schema) bool {
	rest := *s
	rest.Title, rest.Description, rest.Comment = "", "", ""
	rest.Default, rest.Example, rest.Examples = nil, nil, nil
	rest.Deprecated, rest.ReadOnly, rest.WriteOnly = false, false, false
	rest.ExternalDocs, rest.XML = nil, nil
	for key := range rest.Extra {
		if !httputil.IsExtensionKey(key) {
			return false
		}
	}
	rest.Extra = nil
	return reflect.ValueOf(rest).IsZero()
}

// describesEveryItem reports whether each element of an array s accepts is one
// that the items or unevaluatedItems of s describes, or an earlier position of its
// prefixItems, so that an unevaluatedItems further out has none left to refuse.
// A list in items describes only its own positions.
func describesEveryItem(s *parser.Schema) bool {
	return written(s.UnevaluatedItems) || written(s.Items)
}

// written reports whether v, the value of a keyword taking a schema or a boolean,
// is one of the two.
func written(v any) bool {
	switch v := v.(type) {
	case bool:
		return true
	case *parser.Schema:
		return v != nil
	}
	return false
}

// holdsMoreThan reports whether the maxItems of s lets an array have more than n
// elements.
func holdsMoreThan(s *parser.Schema, n int) bool { return s.MaxItems == nil || *s.MaxItems > n }

// findUnevaluatedItems returns the holders of schema and everything nested in it.
// It is called before the passes that move a schema.
func findUnevaluatedItems(schema *parser.Schema, held schemaSurvey, path string) unevaluatedHolders {
	if !held.unevaluatedItems {
		return nil
	}
	holders := make(unevaluatedHolders)
	for _, p := range schemasHolding(schema, path, unevaluatedItemsApply) {
		holders.add(p.schema, &unevaluatedHolder{at: p.at})
	}
	return holders
}

// add records holder for s and the schemas in it that apply to the same array.
// One that describes every element itself is left out, with the schemas below it:
// holder refuses nothing there, and an unevaluatedItems of its own is the one they
// answer to, so none is visited for two holders.
func (u unevaluatedHolders) add(s *parser.Schema, holder *unevaluatedHolder) {
	u[s] = holder
	visit := func(sub *parser.Schema) {
		if sub != nil && !describesEveryItem(sub) {
			u.add(sub, holder)
		}
	}
	for _, list := range [][]*parser.Schema{s.AllOf, s.AnyOf, s.OneOf} {
		for _, sub := range list {
			visit(sub)
		}
	}
	if s.If != nil {
		visit(s.If)
		visit(s.Then)
		visit(s.Else)
	}
}

// follow has to, which takes the array keywords of from, answer to the
// unevaluatedItems that from does, or to none where from does.
func (u unevaluatedHolders) follow(from, to *parser.Schema) {
	if holder := u[from]; holder != nil {
		u[to] = holder
	} else {
		delete(u, to)
	}
}

// reportEveryItem reports, once for each, the unevaluatedItems that s answers to,
// where `items: {}` is written on s, whose array had only its first n elements
// described: every element is then one that unevaluatedItems passes over.
func (c *Converter) reportEveryItem(s *parser.Schema, n int, holders unevaluatedHolders, result *ConversionResult) {
	holder := holders[s]
	if holder == nil || holder.reported || !holdsMoreThan(s, n) {
		return
	}
	holder.reported = true
	c.addIssueWithContext(result, holder.at.String(),
		"'unevaluatedItems' refuses no element of an array beside the 'items: {}' written for OAS 3.0, so an array it refused may be accepted",
		"OAS 3.0 requires 'items' for an array and has no 'unevaluatedItems', which constrains only the elements no 'items' describes. Write the constraint as 'items', or keep the document at OAS 3.1 or later")
}

// giveItems writes on s, an array this conversion spells the type of, the items
// that OAS 3.0 requires, where s has none. What a prefixItems becomes is up to
// tupleForOAS30.
func (c *Converter) giveItems(s *parser.Schema, holders unevaluatedHolders, result *ConversionResult) {
	if s.Items != nil || len(s.PrefixItems) > 0 {
		return
	}
	s.Items = anyItems()
	c.reportEveryItem(s, 0, holders, result)
}
