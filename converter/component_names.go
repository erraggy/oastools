package converter

import (
	"fmt"
	"strconv"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/naming"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// componentKind is one of the four OAS 2.0 maps that become a fixed field of the
// OAS 3.x Components Object, together with the 3.x $ref prefix that reaches it.
type componentKind struct {
	// label names the kind in an issue path and message.
	label string
	// oas2Field is the OAS 2.0 field the names come from, for an issue path.
	oas2Field string
	// refPrefix is the OAS 3.x $ref prefix.
	refPrefix string
	// fallback names a component whose name leaves no usable character.
	fallback string
}

var (
	kindSchemas   = componentKind{"schema", "definitions", pathutil.RefPrefixSchemas, "Schema"}
	kindParams    = componentKind{"parameter", "parameters", pathutil.RefPrefixParameters3, "Parameter"}
	kindResponses = componentKind{"response", "responses", pathutil.RefPrefixResponses3, "Response"}
	kindSecurity  = componentKind{"security scheme", "securityDefinitions", "#/components/securitySchemes/", "SecurityScheme"}
)

// componentRenames records the OAS 2.0 names that cannot be OAS 3.x component
// names, and what each becomes.
//
// OAS 2.0 puts no charset constraint on the keys of definitions, parameters,
// responses and securityDefinitions, while OAS 3.x requires every Components
// key to match [naming.ComponentNamePattern]. A name such as "*Pet" or
// "map[string]interface {}" is therefore valid in the source and invalid in the
// result, so the conversion renames it and rewrites every reference to it.
type componentRenames struct {
	schemas, params, responses, security map[string]string
}

// planComponentRenames chooses a replacement for each name in src that fails
// [naming.IsValidComponentName] and reports each as a warning.
//
// A replacement never equals a name the document already holds in the same map,
// nor one chosen for another name, so no two components merge. Names are visited
// in sorted order so the suffix a collision receives does not depend on Go's map
// order.
func (c *Converter) planComponentRenames(src *parser.OAS2Document, result *ConversionResult) *componentRenames {
	return &componentRenames{
		schemas:   planKind(c, kindSchemas, src.Definitions, result),
		params:    planKind(c, kindParams, src.Parameters, result),
		responses: planKind(c, kindResponses, src.Responses, result),
		security:  planKind(c, kindSecurity, src.SecurityDefinitions, result),
	}
}

func planKind[V any](c *Converter, kind componentKind, m map[string]V, result *ConversionResult) map[string]string {
	var renames map[string]string
	var taken map[string]bool

	for _, name := range maputil.SortedKeys(m) {
		if naming.IsValidComponentName(name) {
			continue
		}
		if renames == nil {
			renames = make(map[string]string)
			taken = make(map[string]bool, len(m))
			for existing := range m {
				taken[existing] = true
			}
		}

		base := naming.SanitizeComponentName(name)
		if base == "" {
			base = kind.fallback
		}
		newName := base
		for n := 2; taken[newName]; n++ {
			newName = base + "_" + strconv.Itoa(n)
		}
		taken[newName] = true
		renames[name] = newName

		c.addIssueWithContext(result, fmt.Sprintf("%s.%s", kind.oas2Field, name),
			fmt.Sprintf("%s name %q is not a valid OAS 3.x component name; renamed to %q", kind.label, name, newName),
			"OAS 3.x requires component names to match "+naming.ComponentNamePattern)
	}
	return renames
}

// name returns the converted name of an OAS 2.0 component.
func (r *componentRenames) name(renames map[string]string, name string) string {
	if n, ok := renames[name]; ok {
		return n
	}
	return name
}

func (r *componentRenames) schemaName(name string) string   { return r.name(r.schemas, name) }
func (r *componentRenames) paramName(name string) string    { return r.name(r.params, name) }
func (r *componentRenames) responseName(name string) string { return r.name(r.responses, name) }
func (r *componentRenames) securityName(name string) string { return r.name(r.security, name) }

// rewriteRef renames the component an OAS 3.x $ref points at. It tries the
// token as written before its decoded form, so a component genuinely named
// "Foo%20Bar" is not mistaken for "Foo Bar".
func (r *componentRenames) rewriteRef(ref string) string {
	for _, k := range []struct {
		kind    componentKind
		renames map[string]string
	}{
		{kindSchemas, r.schemas}, {kindParams, r.params}, {kindResponses, r.responses}, {kindSecurity, r.security},
	} {
		if len(k.renames) == 0 {
			continue
		}
		token, ok := pathutil.CutRefPrefix(ref, k.kind.refPrefix)
		if !ok {
			continue
		}
		if n, found := k.renames[token]; found {
			return k.kind.refPrefix + n
		}
		if n, found := k.renames[pathutil.DecodeRefToken(token)]; found {
			return k.kind.refPrefix + n
		}
		return ref
	}
	return ref
}

// securityRequirements returns reqs with each scheme name renamed. A requirement
// is keyed by scheme name, so it has to follow a renamed scheme. The result is a
// new slice, so the source document's requirements are never written through.
func (r *componentRenames) securityRequirements(reqs []parser.SecurityRequirement) []parser.SecurityRequirement {
	if len(r.security) == 0 || reqs == nil {
		return reqs
	}
	out := make([]parser.SecurityRequirement, len(reqs))
	for i, req := range reqs {
		if req == nil {
			continue
		}
		renamed := make(parser.SecurityRequirement, len(req))
		for name, scopes := range req {
			renamed[r.securityName(name)] = scopes
		}
		out[i] = renamed
	}
	return out
}

// any reports whether any name was renamed.
func (r *componentRenames) any() bool {
	return len(r.schemas)+len(r.params)+len(r.responses)+len(r.security) > 0
}

// renameOperationSecurity applies the security scheme renames to every
// operation's own requirements.
func (r *componentRenames) renameOperationSecurity(doc *parser.OAS3Document) {
	if len(r.security) == 0 {
		return
	}
	for _, item := range doc.Paths {
		if item == nil {
			continue
		}
		for _, op := range parser.GetOperations(item, doc.OASVersion) {
			if op != nil {
				op.Security = r.securityRequirements(op.Security)
			}
		}
	}
}

// oas2RefRewriter returns the function that turns an OAS 2.0 $ref into its
// OAS 3.x spelling: the prefix mapping, then the rename of any component whose
// name the 3.x charset forbids. It is idempotent, so a $ref converted at one
// point and visited again by the document-wide pass comes out unchanged.
func (c *Converter) oas2RefRewriter() refRewriter {
	if c.renames == nil || !c.renames.any() {
		return rewriteRefOAS2ToOAS3
	}
	return func(ref string) string { return c.renames.rewriteRef(rewriteRefOAS2ToOAS3(ref)) }
}
