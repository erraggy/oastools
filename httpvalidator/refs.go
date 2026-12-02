package httpvalidator

import (
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// The parser keeps a $ref as written, so a referenced parameter, request body,
// response or header arrives empty and has to be followed before it says
// anything. Only references within the document are followed.

// parameterResolver returns the reader for the document's reusable parameters.
func parameterResolver(parsed *parser.ParseResult) paramutil.Resolver {
	if doc, ok := parsed.OAS2Document(); ok {
		return paramutil.NewOAS2Resolver(doc)
	}
	if doc, ok := parsed.OAS3Document(); ok {
		return paramutil.NewOAS3Resolver(doc)
	}
	return nil
}

// followRef follows value through the definitions its reference names. It
// returns value unchanged when the chain does not reach an inline definition.
func followRef[T any](value *T, ref func(*T) string, prefix string, defs map[string]*T) *T {
	current := value
	// A chain longer than the definitions it can name has repeated one.
	for range len(defs) + 1 {
		if current == nil || ref(current) == "" {
			break
		}
		name, ok := pathutil.CutRefPrefix(ref(current), prefix)
		if !ok {
			return value
		}
		// Exact first: a name may hold a literal percent sequence.
		next, found := defs[name]
		if !found {
			next = defs[pathutil.DecodeRefToken(name)]
		}
		current = next
	}
	if current == nil || ref(current) != "" {
		return value
	}
	return current
}

func (v *Validator) resolveRequestBody(body *parser.RequestBody) *parser.RequestBody {
	if body == nil || body.Ref == "" {
		return body
	}
	doc, ok := v.parsed.OAS3Document()
	if !ok || doc.Components == nil {
		return body
	}
	return followRef(body, func(b *parser.RequestBody) string { return b.Ref },
		pathutil.RefPrefixRequestBodies, doc.Components.RequestBodies)
}

func (v *Validator) resolveResponse(response *parser.Response) *parser.Response {
	if response == nil || response.Ref == "" {
		return response
	}
	ref := func(r *parser.Response) string { return r.Ref }
	if doc, ok := v.parsed.OAS2Document(); ok {
		return followRef(response, ref, pathutil.RefPrefixResponses, doc.Responses)
	}
	if doc, ok := v.parsed.OAS3Document(); ok && doc.Components != nil {
		return followRef(response, ref, pathutil.RefPrefixResponses3, doc.Components.Responses)
	}
	return response
}

func (v *Validator) resolveHeader(header *parser.Header) *parser.Header {
	if header == nil || header.Ref == "" {
		return header
	}
	doc, ok := v.parsed.OAS3Document()
	if !ok || doc.Components == nil {
		return header
	}
	return followRef(header, func(h *parser.Header) string { return h.Ref },
		pathutil.RefPrefixHeaders, doc.Components.Headers)
}
