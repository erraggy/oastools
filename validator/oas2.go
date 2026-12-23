package validator

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/parser"
)

// validateOAS2 performs OAS 2.0 specific validation
func (v *Validator) validateOAS2(doc *parser.OAS2Document, result *ValidationResult) {
	baseURL := "https://spec.openapis.org/oas/v2.0.html"

	// Validate required fields in info object
	v.validateOAS2Info(doc, result, baseURL)

	// Validate paths and operations
	v.validateOAS2Paths(doc, result, baseURL)

	// Validate definitions (schemas)
	v.validateOAS2Definitions(doc, result, baseURL)

	// Validate parameters
	v.validateOAS2Parameters(doc, result, baseURL)

	// Validate responses
	v.validateOAS2Responses(doc, result, baseURL)

	// Validate security definitions and requirements
	v.validateOAS2Security(doc, result, baseURL)

	// Validate path parameters match path templates
	v.validateOAS2PathParameterConsistency(doc, result, baseURL)

	// Validate duplicate operationIds
	v.validateOAS2OperationIds(doc, result, baseURL)

	// Validate all $ref values point to valid components
	v.validateOAS2Refs(doc, result, baseURL)
}

// validateOAS2Info validates the info object in OAS 2.0
func (v *Validator) validateOAS2Info(doc *parser.OAS2Document, result *ValidationResult, baseURL string) {
	if doc.Info == nil {
		v.addError(result, "info", "Document must have an info object",
			withSpecRef(fmt.Sprintf("%s#info-object", baseURL)),
			withField("info"),
		)
		return
	}
	v.validateInfoObject(doc.Info, parser.OASVersion20, result, baseURL)
}

// validateOAS2OperationIds validates that operationIds are unique across the document
func (v *Validator) validateOAS2OperationIds(doc *parser.OAS2Document, result *ValidationResult, baseURL string) {
	operationIds := make(map[string]string) // map of operationId -> path where first seen

	for _, pathPattern := range maputil.SortedKeys(doc.Paths) {
		pathItem := doc.Paths[pathPattern]
		if pathItem == nil {
			continue
		}

		operations := parser.GetOperations(pathItem, parser.OASVersion20)

		v.checkDuplicateOperationIds(pathItem, operations, "paths", pathPattern, operationIds, result, baseURL)
	}
}

// validateOAS2Paths validates paths in OAS 2.0
func (v *Validator) validateOAS2Paths(doc *parser.OAS2Document, result *ValidationResult, baseURL string) {
	v.validateEquivalentPaths(doc.Paths, result, baseURL)

	for pathPattern, pathItem := range doc.Paths {
		if pathItem == nil {
			continue
		}

		// Validate path pattern starts with "/"
		if !strings.HasPrefix(pathPattern, "/") {
			v.addError(result, "paths."+pathPattern,
				"Path must start with '/'",
				withSpecRef(fmt.Sprintf("%s#paths-object", baseURL)),
				withValue(pathPattern),
			)
		}

		// Validate path template is well-formed
		if err := validatePathTemplate(pathPattern); err != nil {
			v.addError(result, "paths."+pathPattern,
				fmt.Sprintf("Invalid path template: %s", err),
				withSpecRef(fmt.Sprintf("%s#paths-object", baseURL)),
				withValue(pathPattern),
			)
		}

		// Warning: trailing slash in path (REST best practice)
		checkTrailingSlash(v, pathPattern, result, baseURL)

		pathPrefix := "paths." + pathPattern

		// Path-item-level parameters are inherited by every operation, so the
		// primitives constraints apply to them just as they do to an
		// operation's own parameters.
		v.validateOAS2PrimitiveParameters(pathItem.Parameters, pathPrefix, result, baseURL)
		v.validateDuplicateParameters(pathItem.Parameters, pathPrefix, result)

		// Validate QUERY method is not used in OAS 2.0
		if pathItem.Query != nil {
			v.addError(result, pathPrefix+".query",
				"QUERY method is only supported in OAS 3.2+, not in OAS 2.0",
				withSpecRef(fmt.Sprintf("%s#path-item-object", baseURL)),
				withField("query"),
			)
		}

		// Validate TRACE method is not used in OAS 2.0
		if pathItem.Trace != nil {
			v.addError(result, pathPrefix+".trace",
				"TRACE method is only supported in OAS 3.0+, not in OAS 2.0",
				withSpecRef(fmt.Sprintf("%s#path-item-object", baseURL)),
				withField("trace"),
			)
		}

		// Validate each operation
		operations := parser.GetOperations(pathItem, parser.OASVersion20)

		for method, op := range operations {
			if op == nil {
				continue
			}

			opPath := pathPrefix + "." + method
			v.validateOAS2Operation(op, opPath, result, baseURL)

			// Warning: recommend description
			if v.IncludeWarnings && op.Description == "" && op.Summary == "" {
				v.addWarning(result, opPath,
					"Operation should have a description or summary for better documentation",
					withSpecRef(fmt.Sprintf("%s#operation-object", baseURL)),
					withField("description"),
				)
			}
		}
	}
}

// validateOAS2Operation validates an operation in OAS 2.0
func (v *Validator) validateOAS2Operation(op *parser.Operation, path string, result *ValidationResult, baseURL string) {
	// Validate response status codes
	v.validateResponseStatusCodes(op.Responses, path, result, baseURL)
	v.validateResponsesNotEmpty(op.Responses, path, result)

	// Validate the primitives constraints on this operation's own parameters
	// and on the headers of its responses.
	v.validateOAS2PrimitiveParameters(op.Parameters, path, result, baseURL)
	v.validateDuplicateParameters(op.Parameters, path, result)
	v.validateSecurityRequirements(op.Security, path, result)
	if op.Responses != nil {
		if op.Responses.Default != nil {
			v.validateOAS2Response(op.Responses.Default, path+".responses.default", result, baseURL)
		}
		for code, resp := range op.Responses.Codes {
			if resp == nil {
				continue
			}
			v.validateOAS2Response(resp, path+".responses."+code, result, baseURL)
		}
	}

	// Validate consumes/produces media types
	for i, mediaType := range op.Consumes {
		if !isValidMediaType(mediaType) {
			v.addError(result, path+".consumes["+strconv.Itoa(i)+"]",
				fmt.Sprintf("Invalid media type: %s", mediaType),
				withSpecRef(fmt.Sprintf("%s#operation-object", baseURL)),
				withValue(mediaType),
			)
		}
	}

	for i, mediaType := range op.Produces {
		if !isValidMediaType(mediaType) {
			v.addError(result, path+".produces["+strconv.Itoa(i)+"]",
				fmt.Sprintf("Invalid media type: %s", mediaType),
				withSpecRef(fmt.Sprintf("%s#operation-object", baseURL)),
				withValue(mediaType),
			)
		}
	}
}

// validateOAS2Definitions validates schema definitions in OAS 2.0
func (v *Validator) validateOAS2Definitions(doc *parser.OAS2Document, result *ValidationResult, _ string) {
	for name, schema := range doc.Definitions {
		v.validateSchemaName(name, "definitions", result)
		if schema == nil {
			continue
		}
		v.validateSchema(schema, "definitions."+name, result)
	}
}

// validateOAS2Parameters validates parameters definitions in OAS 2.0
func (v *Validator) validateOAS2Parameters(doc *parser.OAS2Document, result *ValidationResult, baseURL string) {
	for name, param := range doc.Parameters {
		if param == nil {
			continue
		}
		// A pure $ref alias to another parameter definition is valid OAS, and
		// arrives from the parser with every sibling field empty because
		// references are preserved verbatim for lossless round-trips. Checking
		// the fields below would read those empties as missing content. The
		// referenced definition is validated in its own right, so nothing is
		// lost. Mirrors validateOAS3RequestBody, which returns early for the
		// same reason.
		if param.Ref != "" {
			continue
		}

		path := "parameters." + name

		// Path parameters must have required: true. Swagger 2.0 states the
		// property is required and its value MUST be true for in: path.
		if paramutil.NeedsRequiredTrue(param) {
			v.addError(result, path,
				"Path parameters must have required: true",
				withSpecRef(fmt.Sprintf("%s#parameter-object", baseURL)),
				withField("required"),
			)
		}

		// Body parameters must have a schema
		if param.In == "body" && param.Schema == nil {
			v.addError(result, path,
				"Body parameter must have a schema",
				withSpecRef(fmt.Sprintf("%s#parameter-object", baseURL)),
				withField("schema"),
			)
		}

		// Non-body parameters must have a type
		if param.In != "body" && param.Type == "" {
			v.addError(result, path,
				"Non-body parameter must have a type",
				withSpecRef(fmt.Sprintf("%s#parameter-object", baseURL)),
				withField("type"),
			)
		}

		v.validateOAS2PrimitiveParameter(param, path, result, baseURL)
	}
}

// validateOAS2Responses validates response definitions in OAS 2.0
func (v *Validator) validateOAS2Responses(doc *parser.OAS2Document, result *ValidationResult, baseURL string) {
	for name, response := range doc.Responses {
		if response == nil {
			continue
		}

		if response.Description == "" {
			v.addError(result, "responses."+name,
				"Response must have a description",
				withSpecRef(fmt.Sprintf("%s#response-object", baseURL)),
				withField("description"),
			)
		}

		v.validateOAS2Response(response, "responses."+name, result, baseURL)
	}
}

// validateOAS2Response validates the schema and the headers of an OAS 2.0
// Response Object.
func (v *Validator) validateOAS2Response(response *parser.Response, path string, result *ValidationResult, baseURL string) {
	if response.Ref != "" {
		return // whatever stands beside a $ref is ignored
	}
	if response.Schema != nil && response.Schema.Ref == "" {
		v.validateSchema(response.Schema, path+".schema", result)
	}
	v.validateOAS2ResponseHeaders(response, path, result, baseURL)
}

// validateOAS2ResponseHeaders checks the primitives constraints on every header
// of an OAS 2.0 Response Object.
func (v *Validator) validateOAS2ResponseHeaders(response *parser.Response, path string, result *ValidationResult, baseURL string) {
	for name, header := range response.Headers {
		if header == nil || header.Ref != "" {
			continue
		}
		headerPath := path + ".headers." + name
		// Swagger 2.0 Header Object: `items` is "Required if type is 'array'".
		if header.Type == "array" && header.Items == nil {
			v.addError(result, headerPath,
				`Header with type "array" must have 'items' defined`,
				withSpecRef(fmt.Sprintf("%s#header-object", baseURL)),
				withField("items"),
			)
		}
		v.validateOAS2ObjectType(header.Type, oas2ItemTypeNames, headerPath, "#header-object", result)
		v.validateOAS2Items(header.Items, headerPath+".items", result, baseURL)
	}
}

// validateOAS2PrimitiveParameters applies validateOAS2PrimitiveParameter to
// each entry of an inline parameter list.
func (v *Validator) validateOAS2PrimitiveParameters(params []*parser.Parameter, path string, result *ValidationResult, baseURL string) {
	for i, param := range params {
		if param == nil || param.Ref != "" {
			continue
		}
		v.validateOAS2PrimitiveParameter(param, path+".parameters["+strconv.Itoa(i)+"]", result, baseURL)
	}
}

// validateOAS2PrimitiveParameter checks the constraints Swagger 2.0 places on a
// non-body parameter (the "primitives" form, which is an Items Object rather
// than a Schema Object), and validates the schema of a body parameter.
//
// Requiring `items` is deliberately *not* a Schema Object rule. Swagger 2.0
// requires it when `type` is "array" on the Parameter, Header and Items Objects only; no OAS
// version requires it on a Schema Object. See validateSchemaTypeConstraints.
func (v *Validator) validateOAS2PrimitiveParameter(param *parser.Parameter, path string, result *ValidationResult, baseURL string) {
	if param.In == parser.ParamInBody {
		v.validateOAS2BodySchema(param.Schema, path+".schema", result)
		return
	}
	v.validateOAS2ParameterType(param, path, result)
	if param.Type == "array" && param.Items == nil {
		v.addError(result, path,
			`Non-body parameter with type "array" must have 'items' defined`,
			withSpecRef(fmt.Sprintf("%s#parameter-object", baseURL)),
			withField("items"),
		)
	}
	v.validateOAS2Items(param.Items, path+".items", result, baseURL)
}

// validateOAS2Items walks a chain of Swagger 2.0 Items Objects, which nest
// through their own `items` field when describing an array of arrays.
func (v *Validator) validateOAS2Items(items *parser.Items, path string, result *ValidationResult, baseURL string) {
	for depth := 0; items != nil; depth++ {
		// The Items Object nests only through `items`, so the chain is linear
		// and cannot cycle — but a hand-written document can still make it
		// arbitrarily deep, so bound it the way schema traversal is bounded.
		if depth > maxSchemaNestingDepth {
			v.addError(result, path,
				fmt.Sprintf("Items nesting depth (%d) exceeds maximum allowed (%d)", depth, maxSchemaNestingDepth),
				withSpecRef(fmt.Sprintf("%s#items-object", baseURL)),
			)
			return
		}
		if items.Type == "array" && items.Items == nil {
			v.addError(result, path,
				`Items with type "array" must have 'items' defined`,
				withSpecRef(fmt.Sprintf("%s#items-object", baseURL)),
				withField("items"),
			)
		}
		v.validateOAS2ObjectType(items.Type, oas2ItemTypeNames, path, "#items-object", result)
		items = items.Items
		path += ".items"
	}
}

// validateOAS2Security validates security definitions and requirements in OAS 2.0
func (v *Validator) validateOAS2Security(doc *parser.OAS2Document, result *ValidationResult, baseURL string) {
	// The document's own requirements; an operation's are checked with the
	// operation.
	v.validateSecurityRequirements(doc.Security, "", result)

	// Validate security definitions
	for name, secDef := range doc.SecurityDefinitions {
		path := "securityDefinitions." + name

		if secDef == nil {
			v.addError(result, path, "Security scheme must be an object")
			continue
		}
		if secDef.Type == "" {
			v.addError(result, path,
				"Security scheme must have a type",
				withSpecRef(fmt.Sprintf("%s#security-scheme-object", baseURL)),
				withField("type"),
			)
		}

		// Validate type-specific requirements
		switch secDef.Type {
		case securitySchemeTypeAPIKey:
			if secDef.Name == "" {
				v.addError(result, path,
					"API key security scheme must have a name",
					withSpecRef(fmt.Sprintf("%s#security-scheme-object", baseURL)),
					withField("name"),
				)
			}
			if secDef.In == "" {
				v.addError(result, path,
					"API key security scheme must specify 'in' (query or header)",
					withSpecRef(fmt.Sprintf("%s#security-scheme-object", baseURL)),
					withField("in"),
				)
			}
		case securitySchemeTypeOAuth2:
			if secDef.Flow == "" {
				v.addError(result, path,
					"OAuth2 security scheme must have a flow",
					withSpecRef(fmt.Sprintf("%s#security-scheme-object", baseURL)),
					withField("flow"),
				)
			}
			// Validate flow-specific requirements
			switch secDef.Flow {
			case "implicit", "accessCode":
				if secDef.AuthorizationURL == "" {
					v.addError(result, path,
						fmt.Sprintf("OAuth2 flow '%s' requires authorizationUrl", secDef.Flow),
						withSpecRef(fmt.Sprintf("%s#security-scheme-object", baseURL)),
						withField("authorizationUrl"),
					)
				} else if !isValidURL(secDef.AuthorizationURL) {
					v.addError(result, path,
						fmt.Sprintf("Invalid URL format for authorizationUrl: %s", secDef.AuthorizationURL),
						withSpecRef(fmt.Sprintf("%s#security-scheme-object", baseURL)),
						withField("authorizationUrl"),
						withValue(secDef.AuthorizationURL),
					)
				}
			}
			if secDef.Flow == "password" || secDef.Flow == "application" || secDef.Flow == "accessCode" {
				if secDef.TokenURL == "" {
					v.addError(result, path,
						fmt.Sprintf("OAuth2 flow '%s' requires tokenUrl", secDef.Flow),
						withSpecRef(fmt.Sprintf("%s#security-scheme-object", baseURL)),
						withField("tokenUrl"),
					)
				} else if !isValidURL(secDef.TokenURL) {
					v.addError(result, path,
						fmt.Sprintf("Invalid URL format for tokenUrl: %s", secDef.TokenURL),
						withSpecRef(fmt.Sprintf("%s#security-scheme-object", baseURL)),
						withField("tokenUrl"),
						withValue(secDef.TokenURL),
					)
				}
			}
		}
	}
}

// validateOAS2PathParameterConsistency checks that path parameters match the path template
func (v *Validator) validateOAS2PathParameterConsistency(doc *parser.OAS2Document, result *ValidationResult, baseURL string) {
	// Parameters may be hoisted into the document's root-level `parameters` and
	// referenced by $ref, in which case Name and In only exist on the definition.
	resolver := paramutil.NewOAS2Resolver(doc)
	validRefs := v.oas2Refs(doc)

	// Checked before the paths below, whose use-site checks defer downstream
	// breaks to the definition that carries them.
	for _, param := range doc.Parameters {
		if param != nil && param.Ref != "" {
			resolver = validRefs.addInlineParameter(resolver, param.Ref)
		}
	}
	v.validateParameterDefinitionRefs(doc.Parameters, "parameters", resolver, validRefs, result, baseURL)

	for pathPattern, pathItem := range doc.Paths {
		if pathItem == nil {
			continue
		}

		// Extract parameter names from path template
		pathParams := extractPathParameters(pathPattern)

		// Check all operations in this path
		operations := parser.GetOperations(pathItem, parser.OASVersion20)
		pathPrefix := "paths." + pathPattern

		// Path-level parameters apply to every operation in the item, so they
		// are checked once here rather than once per operation.
		v.validatePathParamsRequired(pathItem.Parameters, pathPrefix, result, baseURL)
		resolver = validRefs.withInlineParameters(resolver, pathItem.Parameters)
		v.validateParameterRefs(pathItem.Parameters, pathPrefix, resolver, validRefs, result, baseURL)

		// A path-item parameter is declared once, so an unused one is warned
		// about once here rather than repeated for every operation in the item.
		// Resolving the item's parameters here also keeps them out of the
		// operation loop below.
		itemDeclared, itemComplete := resolver.DeclaredPathParams(pathItem.Parameters)
		v.warnUnusedPathParams(itemDeclared, pathParams, pathPrefix, result, baseURL)

		for method, op := range operations {
			if op == nil {
				continue
			}

			opPath := pathPrefix + "." + method
			v.validatePathParamsRequired(op.Parameters, opPath, result, baseURL)
			resolver = validRefs.withInlineParameters(resolver, op.Parameters)
			v.validateParameterRefs(op.Parameters, opPath, resolver, validRefs, result, baseURL)

			decls := declaresPathParams(resolver, itemDeclared, itemComplete, op.Parameters)
			v.reportUndeclaredPathParams(decls, pathParams, opPath, result, baseURL)

			// Warn only about parameters this operation declares itself; the
			// path item's were warned about once, above.
			v.warnUnusedPathParams(decls.operationOnly(), pathParams, opPath, result, baseURL)
		}
	}
}
