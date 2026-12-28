package converter

import (
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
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
func (c *Converter) planComponentRenames(src *parser.OAS2Document, refs *oas2Refs, result *ConversionResult) *componentRenames {
	// A formData definition becomes no component, so its name needs no rename.
	params := src.Parameters
	for name, param := range src.Parameters {
		if def, _ := refs.follow(param); def != nil && def.In == paramInFormData {
			if len(params) == len(src.Parameters) {
				params = maps.Clone(src.Parameters)
			}
			delete(params, name)
		}
	}
	return &componentRenames{
		schemas:   planKind(c, kindSchemas, src.Definitions, result),
		params:    planKind(c, kindParams, params, result),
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

		c.addIssueWithContext(result, docpath.Route{}.Child(kind.oas2Field, name),
			fmt.Sprintf("%s name %q is not a valid OAS 3.x component name; renamed to %q", kind.label, quotedName(name), quotedName(newName)),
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
		rest, ok := pathutil.CutRefPrefix(ref, k.kind.refPrefix)
		if !ok {
			continue
		}
		if n, suffix, found := r.lookupToken(k.renames, rest); found {
			return k.kind.refPrefix + n + suffix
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
	if c.refRewriter == nil {
		renames := c.renames
		if renames == nil {
			renames = &componentRenames{}
		}
		rewrite := func(ref string) string { return renames.rewriteRef(rewriteRefOAS2ToOAS3(ref)) }
		c.refRewriter = func(ref string) string { return c.oneText(rewrittenRef, ref, rewrite) }
	}
	return c.refRewriter
}

// oas3RefRewriter returns the function that turns an OAS 3.x $ref into its OAS
// 2.0 spelling.
func (c *Converter) oas3RefRewriter() refRewriter {
	if c.refRewriter == nil {
		c.refRewriter = func(ref string) string { return c.oneText(rewrittenRef, ref, rewriteRefOAS3ToOAS2) }
	}
	return c.refRewriter
}

// lookupToken finds the renamed component a reference's remainder starts with
// and returns its new name with the rest of the pointer, so
// "*Pet/properties/id" keeps its "/properties/id".
//
// A component name is one pointer token, so a name that contains "/" arrives
// escaped. Generators do not always escape it, though, so the longest prefix
// that names a renamed component wins, trying each spelling as written before
// its decoded form.
func (r *componentRenames) lookupToken(renames map[string]string, rest string) (newName, suffix string, found bool) {
	end := len(rest)
	for {
		for _, name := range pathutil.TokenSpellings(rest[:end]) {
			if n, ok := renames[name]; ok {
				return n, rest[end:], true
			}
		}
		end = strings.LastIndexByte(rest[:end], '/')
		if end < 0 {
			return "", "", false
		}
	}
}

// addDiscriminatorMappings keeps a renamed schema selectable by the value its
// payloads already carry.
//
// OAS 2.0 identifies a child of a discriminated schema by its definition name,
// and OAS 3.x does the same unless a mapping says otherwise. Renaming the child
// changes the value the 3.x document expects, so each renamed schema that
// inherits a discriminated parent through allOf gets an explicit mapping from
// its original name. A mapping the document already holds for that value wins.
//
// The mapping is written on every parent, so its names count each time.
func (r *componentRenames) addDiscriminatorMappings(src *parser.OAS2Document, dst *parser.OAS3Document, output *outputBudget) {
	if len(r.schemas) == 0 || dst.Components == nil {
		return
	}
	for _, oldName := range maputil.SortedKeys(r.schemas) {
		ref := kindSchemas.refPrefix + r.schemaName(oldName)
		// A discriminated schema is also selected by its own name, so a renamed
		// one keeps its original name as a value too.
		if self := dst.Components.Schemas[r.schemaName(oldName)]; self != nil {
			addDiscriminatorMapping(self, oldName, ref, output)
		}

		child := src.Definitions[oldName]
		if child == nil {
			continue
		}
		for _, part := range child.AllOf {
			if part == nil {
				continue
			}
			rest, ok := pathutil.CutRefPrefix(part.Ref, pathutil.RefPrefixDefinitions)
			if !ok {
				continue
			}
			parentName := rest
			for _, name := range pathutil.TokenSpellings(rest) {
				if _, ok := src.Definitions[name]; ok {
					parentName = name
					break
				}
			}
			parent := dst.Components.Schemas[r.schemaName(parentName)]
			addDiscriminatorMapping(parent, oldName, ref, output)
		}
	}
}

// addDiscriminatorMapping maps value to the schema ref names on schema's
// discriminator, unless schema has none or already maps value.
func addDiscriminatorMapping(schema *parser.Schema, value, ref string, output *outputBudget) {
	if schema == nil || schema.Discriminator == nil {
		return
	}
	if _, mapped := schema.Discriminator.Mapping[value]; mapped {
		return
	}
	if schema.Discriminator.Mapping == nil {
		schema.Discriminator.Mapping = make(map[string]string)
	}
	output.add(1, int64(len(value)+len(ref)+2*valueBytes))
	schema.Discriminator.Mapping[value] = ref
}
