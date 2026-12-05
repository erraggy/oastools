// This file implements $ref rewriting between OAS 2.0 and OAS 3.x formats.
// It provides functions to traverse documents and update all reference paths
// when converting between specification versions.

package converter

import (
	"strings"

	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// refMapping defines a prefix substitution for $ref rewriting.
type refMapping struct {
	from string
	to   string
}

// oas2ToOAS3Mappings maps OAS 2.0 $ref prefixes to their OAS 3.x equivalents.
var oas2ToOAS3Mappings = []refMapping{
	{"#/definitions/", "#/components/schemas/"},
	{"#/parameters/", "#/components/parameters/"},
	{"#/responses/", "#/components/responses/"},
	{"#/securityDefinitions/", "#/components/securitySchemes/"},
}

// oas3ToOAS2Mappings maps OAS 3.x $ref prefixes to their OAS 2.0 equivalents.
var oas3ToOAS2Mappings = []refMapping{
	{"#/components/schemas/", "#/definitions/"},
	{"#/components/parameters/", "#/parameters/"},
	{"#/components/responses/", "#/responses/"},
	{"#/components/securitySchemes/", "#/securityDefinitions/"},
}

// rewriteRefOAS2ToOAS3 rewrites an OAS 2.0 $ref to OAS 3.x format
// Only rewrites local references (starting with #/)
func rewriteRefOAS2ToOAS3(ref string) string {
	if !strings.HasPrefix(ref, "#/") {
		return ref
	}

	for _, m := range oas2ToOAS3Mappings {
		if strings.HasPrefix(ref, m.from) {
			return m.to + ref[len(m.from):]
		}
	}

	// Unknown reference format, return as-is
	return ref
}

// rewriteRefOAS3ToOAS2 rewrites an OAS 3.x $ref to OAS 2.0 format
// Only rewrites local references (starting with #/)
func rewriteRefOAS3ToOAS2(ref string) string {
	if !strings.HasPrefix(ref, "#/") {
		return ref
	}

	for _, m := range oas3ToOAS2Mappings {
		if strings.HasPrefix(ref, m.from) {
			return m.to + ref[len(m.from):]
		}
	}

	// Unknown reference format, return as-is
	return ref
}

// refRewriter is a function that rewrites a $ref string to a different format.
// It is used by [walkSchemaRefs] to apply version-specific reference transformations.
// The function receives the original $ref value and returns the rewritten value.
type refRewriter func(ref string) string

// walkSchemas recursively walks a schema and every schema nested within it,
// calling visit once per schema. This is the generic traversal that handles all
// nested schema locations; callers supply the per-schema work.
func walkSchemas(schema *parser.Schema, visit func(*parser.Schema)) {
	walkSchemasTrail(schema, nil, visit)
}

// walkSchemasTrail is walkSchemas for a visit that reports where it is: while
// visit runs, trail holds the way from the starting schema to the one visited.
// A nil trail records nothing.
func walkSchemasTrail(schema *parser.Schema, trail *schemaTrail, visit func(*parser.Schema)) {
	if schema == nil {
		return
	}

	visit(schema)

	named := func(keyword string, schemas map[string]*parser.Schema) {
		for name, sub := range schemas {
			trail.push(schemaStep{keyword: keyword, name: name, named: true})
			walkSchemasTrail(sub, trail, visit)
			trail.pop()
		}
	}
	listed := func(keyword string, schemas []*parser.Schema) {
		for i, sub := range schemas {
			trail.push(schemaStep{keyword: keyword, index: i})
			walkSchemasTrail(sub, trail, visit)
			trail.pop()
		}
	}
	single := func(keyword string, sub *parser.Schema) {
		trail.push(schemaStep{keyword: keyword, index: schemautil.SingleForm})
		walkSchemasTrail(sub, trail, visit)
		trail.pop()
	}
	schemaOrBool := func(keyword string, value any) {
		for i, sub := range schemautil.SchemaOrBoolSchemas(value) {
			trail.push(schemaStep{keyword: keyword, index: i})
			walkSchemasTrail(sub, trail, visit)
			trail.pop()
		}
	}

	named("properties", schema.Properties)
	named("patternProperties", schema.PatternProperties)

	// Schema-or-bool fields
	schemaOrBool(fieldAdditionalProperties, schema.AdditionalProperties)
	schemaOrBool(fieldItems, schema.Items)

	// Composition keywords
	listed("allOf", schema.AllOf)
	listed("anyOf", schema.AnyOf)
	listed("oneOf", schema.OneOf)
	single("not", schema.Not)

	// Array-related keywords
	schemaOrBool(fieldAdditionalItems, schema.AdditionalItems)
	listed(fieldPrefixItems, schema.PrefixItems)
	single("contains", schema.Contains)

	// Object validation keywords
	single("propertyNames", schema.PropertyNames)
	named("dependentSchemas", schema.DependentSchemas)

	// JSON Schema 2020-12 unevaluated keywords
	schemaOrBool(fieldUnevaluatedProperties, schema.UnevaluatedProperties)
	schemaOrBool(fieldUnevaluatedItems, schema.UnevaluatedItems)

	// JSON Schema 2020-12 content keywords
	single("contentSchema", schema.ContentSchema)

	// Conditional keywords
	single("if", schema.If)
	single("then", schema.Then)
	single("else", schema.Else)

	// Schema definitions
	named("$defs", schema.Defs)
}

// schemaStep is one keyword of a schemaTrail, with the member name or position
// under it. An index of schemautil.SingleForm means the keyword holds the schema itself.
type schemaStep struct {
	keyword string
	name    string
	named   bool
	index   int
}

// schemaTrail is the way to a nested schema. It is written out only where
// something is reported, so a walk that reports nothing builds no strings.
type schemaTrail []schemaStep

func (t *schemaTrail) push(step schemaStep) {
	if t != nil {
		*t = append(*t, step)
	}
}

func (t *schemaTrail) pop() {
	if t != nil {
		*t = (*t)[:len(*t)-1]
	}
}

// path writes the trail out after base.
func (t schemaTrail) path(base string) string {
	var b strings.Builder
	b.WriteString(base)
	for _, step := range t {
		b.WriteByte('.')
		b.WriteString(step.keyword)
		if step.named {
			b.WriteByte('.')
			b.WriteString(step.name)
		} else {
			b.WriteString(schemautil.IndexSuffix(step.index))
		}
	}
	return b.String()
}

// walkSchemaRefs recursively walks a schema and rewrites all $ref values using the provided rewriter function.
func walkSchemaRefs(schema *parser.Schema, rewrite refRewriter) {
	walkSchemas(schema, func(s *parser.Schema) {
		if s.Ref != "" {
			s.Ref = rewrite(s.Ref)
		}

		// Discriminator mapping values are schema refs too
		if s.Discriminator != nil {
			for key, ref := range s.Discriminator.Mapping {
				s.Discriminator.Mapping[key] = rewrite(ref)
			}
			// defaultMapping (OAS 3.2+) is a schema ref on the same terms. Left
			// alone, a downconvert would emit an OAS 2.0 document whose fallback
			// still points into #/components/schemas/.
			if s.Discriminator.DefaultMapping != "" {
				s.Discriminator.DefaultMapping = rewrite(s.Discriminator.DefaultMapping)
			}
		}
	})
}

// rewriteSchemaRefsOAS2ToOAS3With recursively rewrites all $ref values in a schema from OAS 2.0 to OAS 3.x format.
func rewriteSchemaRefsOAS2ToOAS3With(schema *parser.Schema, rw refRewriter) {
	walkSchemaRefs(schema, rw)
}

// rewriteSchemaRefsOAS2ToOAS3 rewrites with the plain OAS 2.0 to OAS 3.x prefix mapping.
func rewriteSchemaRefsOAS2ToOAS3(schema *parser.Schema) {
	rewriteSchemaRefsOAS2ToOAS3With(schema, rewriteRefOAS2ToOAS3)
}

// rewriteSchemaRefsOAS3ToOAS2 recursively rewrites all $ref values in a schema from OAS 3.x to OAS 2.0 format.
func rewriteSchemaRefsOAS3ToOAS2(schema *parser.Schema) {
	walkSchemaRefs(schema, rewriteRefOAS3ToOAS2)
}

// rewriteParameterRefsOAS2ToOAS3With rewrites $ref values in a parameter from OAS 2.0 to OAS 3.x format
func rewriteParameterRefsOAS2ToOAS3With(param *parser.Parameter, rw refRewriter) {
	if param == nil {
		return
	}

	if param.Ref != "" {
		param.Ref = rw(param.Ref)
	}

	// Rewrite refs in the schema
	rewriteSchemaRefsOAS2ToOAS3With(param.Schema, rw)
}

// rewriteParameterRefsOAS3ToOAS2 rewrites $ref values in a parameter from OAS 3.x to OAS 2.0 format
func rewriteParameterRefsOAS3ToOAS2(param *parser.Parameter) {
	if param == nil {
		return
	}

	if param.Ref != "" {
		param.Ref = rewriteRefOAS3ToOAS2(param.Ref)
	}

	// Rewrite refs in the schema
	rewriteSchemaRefsOAS3ToOAS2(param.Schema)

	// Rewrite refs in content media types (OAS 3.x)
	for _, mediaType := range param.Content {
		if mediaType != nil {
			rewriteSchemaRefsOAS3ToOAS2(mediaType.Schema)
		}
	}
}

// rewriteResponseRefsOAS2ToOAS3With rewrites $ref values in a response from OAS 2.0 to OAS 3.x format
func rewriteResponseRefsOAS2ToOAS3With(response *parser.Response, rw refRewriter) {
	if response == nil {
		return
	}

	if response.Ref != "" {
		response.Ref = rw(response.Ref)
	}

	// Rewrite refs in the schema
	rewriteSchemaRefsOAS2ToOAS3With(response.Schema, rw)

	// Rewrite refs in headers
	for _, header := range response.Headers {
		if header != nil {
			if header.Ref != "" {
				header.Ref = rw(header.Ref)
			}
			rewriteSchemaRefsOAS2ToOAS3With(header.Schema, rw)
		}
	}
}

// rewriteResponseRefsOAS3ToOAS2 rewrites $ref values in a response from OAS 3.x to OAS 2.0 format
func rewriteResponseRefsOAS3ToOAS2(response *parser.Response) {
	if response == nil {
		return
	}

	if response.Ref != "" {
		response.Ref = rewriteRefOAS3ToOAS2(response.Ref)
	}

	// Rewrite refs in the schema
	rewriteSchemaRefsOAS3ToOAS2(response.Schema)

	// Rewrite refs in content media types (OAS 3.x)
	for _, mediaType := range response.Content {
		if mediaType != nil {
			rewriteSchemaRefsOAS3ToOAS2(mediaType.Schema)
		}
	}

	// Rewrite refs in headers
	for _, header := range response.Headers {
		if header != nil {
			if header.Ref != "" {
				header.Ref = rewriteRefOAS3ToOAS2(header.Ref)
			}
			rewriteSchemaRefsOAS3ToOAS2(header.Schema)

			// Rewrite refs in header content (OAS 3.x)
			for _, mediaType := range header.Content {
				if mediaType != nil {
					rewriteSchemaRefsOAS3ToOAS2(mediaType.Schema)
				}
			}
		}
	}

	// Rewrite refs in links (OAS 3.x)
	for _, link := range response.Links {
		if link != nil && link.Ref != "" {
			link.Ref = rewriteRefOAS3ToOAS2(link.Ref)
		}
	}
}

// rewriteRequestBodyRefsOAS2ToOAS3With rewrites $ref values in a request body from OAS 2.0 to OAS 3.x format
func rewriteRequestBodyRefsOAS2ToOAS3With(requestBody *parser.RequestBody, rw refRewriter) {
	if requestBody == nil {
		return
	}

	if requestBody.Ref != "" {
		requestBody.Ref = rw(requestBody.Ref)
	}

	// Rewrite refs in content media types
	for _, mediaType := range requestBody.Content {
		if mediaType != nil {
			rewriteSchemaRefsOAS2ToOAS3With(mediaType.Schema, rw)
		}
	}
}

// rewriteRequestBodyRefsOAS2ToOAS3 rewrites with the plain OAS 2.0 to OAS 3.x prefix mapping.
func rewriteRequestBodyRefsOAS2ToOAS3(requestBody *parser.RequestBody) {
	rewriteRequestBodyRefsOAS2ToOAS3With(requestBody, rewriteRefOAS2ToOAS3)
}

// rewriteRequestBodyRefsOAS3ToOAS2 rewrites $ref values in a request body from OAS 3.x to OAS 2.0 format
func rewriteRequestBodyRefsOAS3ToOAS2(requestBody *parser.RequestBody) {
	if requestBody == nil {
		return
	}

	if requestBody.Ref != "" {
		requestBody.Ref = rewriteRefOAS3ToOAS2(requestBody.Ref)
	}

	// Rewrite refs in content media types
	for _, mediaType := range requestBody.Content {
		if mediaType != nil {
			rewriteSchemaRefsOAS3ToOAS2(mediaType.Schema)
		}
	}
}

// rewritePathItemRefsOAS2ToOAS3With rewrites $ref values in a path item from OAS 2.0 to OAS 3.x format
func rewritePathItemRefsOAS2ToOAS3With(pathItem *parser.PathItem, rw refRewriter) {
	if pathItem == nil {
		return
	}

	if pathItem.Ref != "" {
		pathItem.Ref = rw(pathItem.Ref)
	}

	// Rewrite refs in parameters
	for _, param := range pathItem.Parameters {
		rewriteParameterRefsOAS2ToOAS3With(param, rw)
	}

	// Rewrite refs in each operation
	operations := parser.GetOperations(pathItem, parser.OASVersion20)
	for _, op := range operations {
		if op == nil {
			continue
		}

		// Rewrite operation parameters
		for _, param := range op.Parameters {
			rewriteParameterRefsOAS2ToOAS3With(param, rw)
		}

		// Rewrite operation responses
		if op.Responses != nil {
			rewriteResponseRefsOAS2ToOAS3With(op.Responses.Default, rw)

			for _, response := range op.Responses.Codes {
				rewriteResponseRefsOAS2ToOAS3With(response, rw)
			}
		}
	}
}

// rewritePathItemRefsOAS3ToOAS2 rewrites $ref values in a path item from OAS 3.x to OAS 2.0 format
func rewritePathItemRefsOAS3ToOAS2(pathItem *parser.PathItem) {
	if pathItem == nil {
		return
	}

	if pathItem.Ref != "" {
		pathItem.Ref = rewriteRefOAS3ToOAS2(pathItem.Ref)
	}

	// Rewrite refs in parameters
	for _, param := range pathItem.Parameters {
		rewriteParameterRefsOAS3ToOAS2(param)
	}

	// Rewrite refs in each operation
	// Note: We use OASVersion300 here as a representative OAS 3.x version since this function
	// is only called during OAS3→OAS2 conversion and the QUERY method (OAS 3.2+) cannot be
	// converted to OAS 2.0 anyway (handled separately in convertOAS3PathItemToOAS2).
	operations := parser.GetOperations(pathItem, parser.OASVersion300)
	for _, op := range operations {
		if op == nil {
			continue
		}

		// Rewrite operation parameters
		for _, param := range op.Parameters {
			rewriteParameterRefsOAS3ToOAS2(param)
		}

		// Rewrite request body
		rewriteRequestBodyRefsOAS3ToOAS2(op.RequestBody)

		// Rewrite operation responses
		if op.Responses != nil {
			rewriteResponseRefsOAS3ToOAS2(op.Responses.Default)

			for _, response := range op.Responses.Codes {
				rewriteResponseRefsOAS3ToOAS2(response)
			}
		}
	}
}

// rewriteAllRefsOAS2ToOAS3 rewrites all $ref values in an OAS 3.x document from OAS 2.0 to OAS 3.x format
func (c *Converter) rewriteAllRefsOAS2ToOAS3(doc *parser.OAS3Document, rw refRewriter) {
	if doc == nil {
		return
	}

	// Rewrite refs in components
	if doc.Components != nil {
		for _, schema := range doc.Components.Schemas {
			rewriteSchemaRefsOAS2ToOAS3With(schema, rw)
		}

		for _, param := range doc.Components.Parameters {
			rewriteParameterRefsOAS2ToOAS3With(param, rw)
		}

		for _, response := range doc.Components.Responses {
			rewriteResponseRefsOAS2ToOAS3With(response, rw)
		}

		for _, requestBody := range doc.Components.RequestBodies {
			rewriteRequestBodyRefsOAS2ToOAS3With(requestBody, rw)
		}

		for _, header := range doc.Components.Headers {
			if header != nil {
				if header.Ref != "" {
					header.Ref = rw(header.Ref)
				}
				rewriteSchemaRefsOAS2ToOAS3With(header.Schema, rw)
			}
		}

		for _, securityScheme := range doc.Components.SecuritySchemes {
			if securityScheme != nil && securityScheme.Ref != "" {
				securityScheme.Ref = rw(securityScheme.Ref)
			}
		}
	}

	// Rewrite refs in paths
	for _, pathItem := range doc.Paths {
		rewritePathItemRefsOAS2ToOAS3With(pathItem, rw)
	}

	// Rewrite refs in webhooks (OAS 3.1+)
	for _, pathItem := range doc.Webhooks {
		rewritePathItemRefsOAS2ToOAS3With(pathItem, rw)
	}
}

// rewriteAllRefsOAS3ToOAS2 rewrites all $ref values in an OAS 2.0 document from OAS 3.x to OAS 2.0 format
func (c *Converter) rewriteAllRefsOAS3ToOAS2(doc *parser.OAS2Document) {
	if doc == nil {
		return
	}

	// Rewrite refs in definitions
	for _, schema := range doc.Definitions {
		rewriteSchemaRefsOAS3ToOAS2(schema)
	}

	// Rewrite refs in parameters
	for _, param := range doc.Parameters {
		rewriteParameterRefsOAS3ToOAS2(param)
	}

	// Rewrite refs in responses
	for _, response := range doc.Responses {
		rewriteResponseRefsOAS3ToOAS2(response)
	}

	// Rewrite refs in security definitions
	for _, securityScheme := range doc.SecurityDefinitions {
		if securityScheme != nil && securityScheme.Ref != "" {
			securityScheme.Ref = rewriteRefOAS3ToOAS2(securityScheme.Ref)
		}
	}

	// Rewrite refs in paths
	for _, pathItem := range doc.Paths {
		rewritePathItemRefsOAS3ToOAS2(pathItem)
	}
}
