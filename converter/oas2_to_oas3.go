package converter

import (
	"fmt"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/parser"
)

// convertOAS2ToOAS3 converts an OAS 2.0 document to OAS 3.x
func (c *Converter) convertOAS2ToOAS3(parseResult *parser.ParseResult, targetVersion parser.OASVersion, result *ConversionResult) error {
	src, ok := parseResult.OAS2Document()
	if !ok {
		return fmt.Errorf("source document is not an OAS2Document")
	}

	// Create the OAS 3.x document
	dst := &parser.OAS3Document{
		OpenAPI:    result.TargetVersion,
		OASVersion: targetVersion,
		Info:       src.Info.DeepCopy(),
		Paths:      make(map[string]*parser.PathItem),
		Tags:       deepCopyTags(src.Tags),
		Extra:      parser.DeepCopyExtensions(src.Extra),
	}
	c.leaveOutTargetFields(dst.Extra, parser.Declares[parser.OAS3Document], result, docpath.Route{},
		"an OAS 2.0 document", fmt.Sprintf("the OAS %s document", result.TargetVersion))
	dst.Servers = c.convertServers(src, dst.Extra, result)
	c.dropOAS31InfoFields(dst.Info, targetVersion, result)
	c.dropFreeTextTermsOfService(dst.Info, result)

	if c.moved != nil {
		c.deep = newDeepTargets(c.moved)
		c.deep.index(src.Paths, parser.OASVersion20, false)
	}
	params := paramutil.NewOAS2Resolver(src)
	ends := chainEnds[parser.Parameter]{}
	renames := c.planComponentRenames(src, &oas2Refs{params: params, ends: ends, deep: c.deep}, result)
	c.renames = renames
	c.refs2 = newOAS2Refs(src, params, ends, c.deep, renames)

	// Convert components
	if src.Definitions != nil || src.Parameters != nil || src.Responses != nil || src.SecurityDefinitions != nil {
		dst.Components = &parser.Components{
			Schemas:         make(map[string]*parser.Schema),
			Parameters:      make(map[string]*parser.Parameter),
			Responses:       make(map[string]*parser.Response),
			SecuritySchemes: make(map[string]*parser.SecurityScheme),
		}

		// Convert definitions to schemas
		for name, schema := range src.Definitions {
			dst.Components.Schemas[renames.schemaName(name)] = c.convertOAS2SchemaToOAS3(schema, targetVersion, result, docpath.Route{}.Child("components.schemas", renames.schemaName(name)))
		}

		renames.addDiscriminatorMappings(src, dst, &c.output)

		c.convertOAS2ParameterDefinitions(src, dst, result)

		// Convert responses
		for name, response := range src.Responses {
			dst.Components.Responses[renames.responseName(name)] = c.convertOAS2ResponseToOAS3Old(response, src.Produces, "", targetVersion, result, docpath.Route{}.Child("components.responses", renames.responseName(name)))
		}

		// Convert security definitions
		c.convertSecurityDefinitions(src, dst, renames, result)
	}

	// Convert paths
	for pathPattern, pathItem := range src.Paths {
		convertedPathItem := c.convertOAS2PathItemToOAS3(pathItem, src, result, docpath.Route{}.Child("paths", pathPattern))
		dst.Paths[pathPattern] = convertedPathItem
	}

	c.reportOAS2FormDataDefinitions(src, result)
	c.reportUnusedRootConsumes(src, result)

	// Handle external docs
	if src.ExternalDocs != nil {
		dst.ExternalDocs = src.ExternalDocs.DeepCopy()
	}

	// Global security is compatible
	if len(src.Security) > 0 {
		dst.Security = renames.securityRequirements(parser.DeepCopySecurityRequirements(src.Security))
	}

	// Rewrite all $ref paths from OAS 2.0 to OAS 3.x format, following any
	// component renamed to satisfy the OAS 3.x name charset
	renames.renameOperationSecurity(dst)
	c.rewriteAllRefsOAS2ToOAS3(dst, c.oas2RefRewriter())

	result.Document = dst
	return nil
}

// convertOAS2PathItemToOAS3 converts an OAS 2.0 path item to OAS 3.x
func (c *Converter) convertOAS2PathItemToOAS3(src *parser.PathItem, doc *parser.OAS2Document, result *ConversionResult, pathPrefix docpath.Route) *parser.PathItem {
	// nil in, nil out...
	if src == nil {
		return nil
	}

	// OAS 3.x has no body or formData parameter location, so a path item's own
	// belong to each operation under it, which turns them into a request body.
	params, _ := c.resolveBodyParams(src.Parameters)
	var remapped []inheritedParam
	hasOperation := slices.ContainsFunc(standardHTTPMethods, func(m httpMethod) bool { return m.getter(src) != nil })
	for i, param := range params {
		if !isRequestBodyParam(param) {
			continue
		}
		remapped = append(remapped, inheritedParam{param: param})
		if !hasOperation {
			c.addIssueWithContext(result, pathPrefix.At("parameters", i),
				fmt.Sprintf("Path item %s parameter is dropped: the path item has no operation to give a request body", param.In),
				"OAS 3.x has no body or formData parameter location")
		}
	}

	c.reportExternalPathItemRef(src.Ref, result, pathPrefix)
	dst := &parser.PathItem{
		Ref:         src.Ref,
		Summary:     src.Summary,
		Description: src.Description,
		Parameters:  c.convertNonBodyParameters(params, result, pathPrefix.Field("parameters")),
		Extra:       parser.DeepCopyExtensions(src.Extra),
	}
	dst.Servers = c.restoreServers(dst.Extra, result, pathPrefix)

	// Convert each standard operation using the shared helper
	convertStandardOperations(src, dst, pathPrefix, func(op *parser.Operation, path docpath.Route) *parser.Operation {
		if resolved, replaced := c.resolveBodyParams(op.Parameters); replaced {
			own := *op
			own.Parameters = resolved
			op = &own
		}
		return c.convertOAS2OperationToOAS3(c.withInheritedBodyParams(op, remapped), doc, result, path)
	})

	return dst
}

// convertOAS2OperationToOAS3 converts an OAS 2.0 operation to OAS 3.x
func (c *Converter) convertOAS2OperationToOAS3(src *parser.Operation, doc *parser.OAS2Document, result *ConversionResult, opPath docpath.Route) *parser.Operation {
	dst := &parser.Operation{
		Tags:         deepCopyStrings(src.Tags),
		Summary:      src.Summary,
		Description:  src.Description,
		ExternalDocs: src.ExternalDocs.DeepCopy(),
		OperationID:  src.OperationID,
		Parameters:   c.convertNonBodyParameters(src.Parameters, result, opPath.Field("parameters")),
		Deprecated:   src.Deprecated,
		Security:     parser.DeepCopySecurityRequirements(src.Security),
		Extra:        parser.DeepCopyExtensions(src.Extra),
	}
	dst.Servers = c.convertOperationServers(src, dst.Extra, doc, result, opPath)
	c.reportForeignFields(result, opPath, "Operation",
		foreignField{"requestBody", src.RequestBody != nil},
		foreignField{"callbacks", src.Callbacks != nil || src.CallbackRefs != nil},
		foreignField{"servers", src.Servers != nil})

	// Convert responses
	if src.Responses != nil {
		dst.Responses = &parser.Responses{
			Default: c.convertOAS2ResponseToOAS3Old(src.Responses.Default, c.getProduces(src, doc), "default", result.TargetOASVersion, result, opPath.Child("responses", "default")),
			Codes:   make(map[string]*parser.Response),
			Extra:   parser.DeepCopyExtensions(src.Responses.Extra),
		}

		for code, response := range src.Responses.Codes {
			dst.Responses.Codes[code] = c.convertOAS2ResponseToOAS3Old(response, c.getProduces(src, doc), code, result.TargetOASVersion, result, opPath.Child("responses", code))
		}
	}

	// Convert consumes to requestBody
	if i := slices.IndexFunc(src.Parameters, func(p *parser.Parameter) bool { return p != nil && p.In == parser.ParamInBody }); i >= 0 {
		dst.RequestBody = c.convertOAS2RequestBody(src.Parameters[i], src, doc, result, opPath)
	}

	// Convert formData parameters to requestBody
	hasFormData := false
	for _, param := range src.Parameters {
		if param != nil && param.In == paramInFormData {
			hasFormData = true
			break
		}
	}

	if hasFormData {
		if dst.RequestBody != nil {
			c.addIssueWithContext(result, opPath,
				"Operation has both body and formData parameters",
				"OAS 2.0 spec forbids this; formData parameters ignored")
		} else {
			dst.RequestBody = c.convertOAS2FormDataToRequestBody(src, doc, result, opPath)
		}
	}

	if dst.RequestBody != nil && src.Consumes == nil {
		c.rootConsumesUsed = true
	}
	if dst.RequestBody == nil && len(src.Consumes) > 0 {
		c.addInfoWithContext(result, opPath.Field("consumes"),
			"Operation consumes is dropped: it has no body or formData parameter to give a request body",
			"An OAS 3.x request body is written only for a body or formData parameter; a schemaless one would declare a body the operation does not take")
	}

	return dst
}

// oas2RequestBodyFromParameter converts a body parameter into a request body
// taking the given media types. schemaPath locates the schema in issues.
func (c *Converter) oas2RequestBodyFromParameter(bodyParam *parser.Parameter, mediaTypes []string, result *ConversionResult, schemaPath docpath.Route) *parser.RequestBody {
	requestBody := &parser.RequestBody{
		Description: bodyParam.Description,
		Required:    bodyParam.Required,
		Extra:       parser.DeepCopyExtensions(bodyParam.Extra),
	}

	convertedSchema := c.convertOAS2SchemaToOAS3(bodyParam.Schema, result.TargetOASVersion, result, schemaPath)
	requestBody.Content = c.contentOf(mediaTypes, convertedSchema)

	return requestBody
}

// convertOAS2FormDataToRequestBody converts OAS 2.0 formData parameters to OAS 3.x requestBody.
func (c *Converter) convertOAS2FormDataToRequestBody(src *parser.Operation, doc *parser.OAS2Document, result *ConversionResult, opPath docpath.Route) *parser.RequestBody {
	var formDataParams []*parser.Parameter
	hasFile := false
	for _, param := range src.Parameters {
		if param != nil && param.In == paramInFormData {
			if c.refs2.formUsed != nil {
				c.refs2.formUsed[c.refs2.original(param)] = true
			}
			formDataParams = append(formDataParams, param)
			if param.Type == typeFile {
				hasFile = true
			}
		}
	}
	if len(formDataParams) == 0 {
		return nil
	}

	schema := &parser.Schema{
		Type:       "object",
		Properties: make(map[string]*parser.Schema),
	}
	var required []string
	for _, param := range formDataParams {
		propPath := opPath.Child("requestBody.properties", param.Name)
		if param.AllowEmptyValue {
			c.addIssueWithContext(result, propPath,
				"FormData parameter has 'allowEmptyValue'; it is dropped",
				"OAS 3.x defines allowEmptyValue only for query parameters, and a request body property has no equivalent")
		}
		propSchema := &parser.Schema{Type: param.Type, Format: param.Format}
		c.fileToBinaryString(propSchema, result, propPath)
		// Transfer validation properties from OAS 2.0 parameter to schema
		propSchema.Default = deepCopyValue(param.Default)
		propSchema.Enum = deepCopyEnumValues(param.Enum)
		propSchema.Maximum = clonePtr(param.Maximum)
		propSchema.Minimum = clonePtr(param.Minimum)
		propSchema.MaxLength = clonePtr(param.MaxLength)
		propSchema.MinLength = clonePtr(param.MinLength)
		propSchema.Pattern = param.Pattern
		propSchema.MaxItems = clonePtr(param.MaxItems)
		propSchema.MinItems = clonePtr(param.MinItems)
		propSchema.UniqueItems = param.UniqueItems
		propSchema.MultipleOf = clonePtr(param.MultipleOf)
		if param.ExclusiveMaximum {
			if c.isOAS31OrLater(result.TargetOASVersion) {
				if param.Maximum != nil {
					propSchema.ExclusiveMaximum = *param.Maximum
					propSchema.Maximum = nil
				} else {
					c.addIssueWithContext(result, propPath,
						"FormData parameter has 'exclusiveMaximum: true' but no 'maximum' value; constraint dropped in OAS 3.1 conversion",
						"Add a 'maximum' value to preserve this exclusive boundary in OAS 3.1")
				}
			} else {
				propSchema.ExclusiveMaximum = true
			}
		}
		if param.ExclusiveMinimum {
			if c.isOAS31OrLater(result.TargetOASVersion) {
				if param.Minimum != nil {
					propSchema.ExclusiveMinimum = *param.Minimum
					propSchema.Minimum = nil
				} else {
					c.addIssueWithContext(result, propPath,
						"FormData parameter has 'exclusiveMinimum: true' but no 'minimum' value; constraint dropped in OAS 3.1 conversion",
						"Add a 'minimum' value to preserve this exclusive boundary in OAS 3.1")
				}
			} else {
				propSchema.ExclusiveMinimum = true
			}
		}
		if param.Description != "" {
			propSchema.Description = param.Description
		}
		// The property schema is where this parameter ends up, so it is the only
		// place its extensions can go.
		propSchema.Extra = parser.DeepCopyExtensions(param.Extra)
		mergeRefExtensions(&propSchema.Extra, c.refs2.refExtra[param])
		c.leaveOutTargetFields(propSchema.Extra, parser.Declares[parser.Schema], result,
			propPath, "an OAS 2.0 formData parameter", "the Schema Object")
		c.keywordsFromOAS2Extensions(propSchema, surveySchemas(propSchema, result, nil), result, propPath)
		c.exampleFromExtension(&propSchema.Extra, &propSchema.Example, result, propPath)
		// After the passes above, since an Items Object keeps its extensions here
		// as it does under any other parameter.
		if param.Type == "array" && param.Items != nil {
			propSchema.Items = convertOAS2ItemsToSchema(c, param.Items, result, propPath.Field("items"))
		}
		schema.Properties[param.Name] = propSchema
		if param.Required {
			required = append(required, param.Name)
		}
	}
	if len(required) > 0 {
		schema.Required = required
	}

	content := c.contentOf(c.formContentTypes(src, doc, hasFile), schema)
	c.writeFormEncoding(formDataParams, content, result, opPath)

	return &parser.RequestBody{
		Required: len(required) > 0,
		Content:  content,
	}
}

// formContentTypes is formContentTypes for what op consumes. The document's list
// is read once for all the operations that take it.
func (c *Converter) formContentTypes(op *parser.Operation, doc *parser.OAS2Document, hasFile bool) []string {
	if hasFile || op.Consumes != nil {
		return formContentTypes(op.Consumes, hasFile)
	}
	if c.rootFormTypes == nil {
		c.rootFormTypes = formContentTypes(doc.Consumes, false)
	}
	return c.rootFormTypes
}

// formContentTypes returns the media types a form request body takes: every form
// encoding the operation consumes, of which only multipart carries a file.
func formContentTypes(consumes []string, hasFile bool) []string {
	if hasFile {
		return []string{mediaTypeMultipartForm}
	}
	var out []string
	for _, mediaType := range consumes {
		key := httputil.MediaTypeEssence(mediaType)
		if key == mediaTypeURLEncoded || strings.HasPrefix(key, "multipart/") {
			out = append(out, mediaType)
		}
	}
	if len(out) == 0 {
		return []string{mediaTypeURLEncoded}
	}
	return out
}

// convertOAS2ItemsToSchema converts an OAS 2.0 Items object to an OAS 3.x Schema.
func convertOAS2ItemsToSchema(c *Converter, items *parser.Items, result *ConversionResult, path docpath.Route) *parser.Schema {
	if items == nil {
		return nil
	}
	s := &parser.Schema{
		Type:        items.Type,
		Format:      items.Format,
		Default:     deepCopyValue(items.Default),
		Enum:        deepCopyEnumValues(items.Enum),
		Maximum:     clonePtr(items.Maximum),
		Minimum:     clonePtr(items.Minimum),
		MaxLength:   clonePtr(items.MaxLength),
		MinLength:   clonePtr(items.MinLength),
		Pattern:     items.Pattern,
		MaxItems:    clonePtr(items.MaxItems),
		MinItems:    clonePtr(items.MinItems),
		UniqueItems: items.UniqueItems,
		MultipleOf:  clonePtr(items.MultipleOf),
		Extra:       parser.DeepCopyExtensions(items.Extra),
	}
	c.leaveOutTargetFields(s.Extra, parser.Declares[parser.Schema], result, path,
		"an OAS 2.0 Items Object", "the Schema Object")
	if items.ExclusiveMaximum {
		if c.isOAS31OrLater(result.TargetOASVersion) {
			if items.Maximum != nil {
				s.ExclusiveMaximum = *items.Maximum
				s.Maximum = nil
			} else {
				c.addIssueWithContext(result, path,
					"Items has 'exclusiveMaximum: true' but no 'maximum' value; constraint dropped in OAS 3.1 conversion",
					"Add a 'maximum' value to preserve this exclusive boundary in OAS 3.1")
			}
		} else {
			s.ExclusiveMaximum = true
		}
	}
	if items.ExclusiveMinimum {
		if c.isOAS31OrLater(result.TargetOASVersion) {
			if items.Minimum != nil {
				s.ExclusiveMinimum = *items.Minimum
				s.Minimum = nil
			} else {
				c.addIssueWithContext(result, path,
					"Items has 'exclusiveMinimum: true' but no 'minimum' value; constraint dropped in OAS 3.1 conversion",
					"Add a 'minimum' value to preserve this exclusive boundary in OAS 3.1")
			}
		} else {
			s.ExclusiveMinimum = true
		}
	}
	if items.Items != nil {
		s.Items = convertOAS2ItemsToSchema(c, items.Items, result, path.Field("items"))
	}
	return s
}

// convertParameters converts a list of parameters from OAS 2.0 to OAS 3.x
// isRequestBodyParam reports whether a parameter is one OAS 3.x has no location for,
// which becomes part of a request body.
func isRequestBodyParam(param *parser.Parameter) bool {
	return param != nil && (param.In == "body" || param.In == paramInFormData)
}

// convertNonBodyParameters converts the parameters OAS 3.x keeps as parameters.
// Body and formData parameters are remapped to a request body separately, so
// converting them here too would repeat their warnings. They are skipped in
// place, which keeps each report's index the parameter's place in the source.
func (c *Converter) convertNonBodyParameters(params []*parser.Parameter, result *ConversionResult, path docpath.Route) []*parser.Parameter {
	return c.convertParameterSlice(params, result, path, func(param *parser.Parameter, result *ConversionResult, path docpath.Route) *parser.Parameter {
		if isRequestBodyParam(param) {
			return nil
		}
		c.reportUnreadParamRef(param, result, path)
		return c.convertOAS2ParameterToOAS3(param, result, path)
	})
}

func (c *Converter) convertParameters(params []*parser.Parameter, result *ConversionResult, path docpath.Route) []*parser.Parameter {
	return c.convertParameterSlice(params, result, path, c.convertOAS2ParameterToOAS3)
}

// convertSecurityDefinitions converts OAS 2.0 securityDefinitions to OAS 3.x components.securitySchemes
func (c *Converter) convertSecurityDefinitions(src *parser.OAS2Document, dst *parser.OAS3Document, renames *componentRenames, result *ConversionResult) {
	for name, secDef := range src.SecurityDefinitions {
		if secDef == nil {
			dst.Components.SecuritySchemes[renames.securityName(name)] = nil
			continue
		}
		path := docpath.Route{}.Child("securityDefinitions", name)

		scheme := &parser.SecurityScheme{
			Type:        secDef.Type,
			Description: secDef.Description,
			Name:        secDef.Name,
			In:          secDef.In,
			Extra:       parser.DeepCopyExtensions(secDef.Extra),
		}

		// Convert OAuth2 flows
		if secDef.Type == securityTypeOAuth2 {
			scheme.Flows = &parser.OAuthFlows{}

			switch secDef.Flow {
			case oauthFlowImplicit:
				scheme.Flows.Implicit = &parser.OAuthFlow{
					AuthorizationURL: secDef.AuthorizationURL,
					Scopes:           deepCopyScopes(secDef.Scopes),
				}
			case oauthFlowPassword:
				scheme.Flows.Password = &parser.OAuthFlow{
					TokenURL: secDef.TokenURL,
					Scopes:   deepCopyScopes(secDef.Scopes),
				}
			case oas2FlowApplication:
				scheme.Flows.ClientCredentials = &parser.OAuthFlow{
					TokenURL: secDef.TokenURL,
					Scopes:   deepCopyScopes(secDef.Scopes),
				}
			case oas2FlowAccessCode:
				scheme.Flows.AuthorizationCode = &parser.OAuthFlow{
					AuthorizationURL: secDef.AuthorizationURL,
					TokenURL:         secDef.TokenURL,
					Scopes:           deepCopyScopes(secDef.Scopes),
				}
			default:
				c.addIssueWithContext(result, path,
					fmt.Sprintf("Unknown OAuth2 flow type: %s", quoted(secDef.Flow)),
					"This may not convert correctly to OAS 3.x")
			}
		}

		// Convert basic/apiKey (these are compatible)
		if secDef.Type == "basic" {
			scheme.Type = securityTypeHTTP
			scheme.Scheme = "basic"
		}

		dst.Components.SecuritySchemes[renames.securityName(name)] = scheme
	}
}

// getConsumes returns the consumes array for an operation, falling back to document-level consumes
// when the operation has none. An empty array clears the document's.
func (c *Converter) getConsumes(op *parser.Operation, doc *parser.OAS2Document) []string {
	if op.Consumes != nil {
		return op.Consumes
	}
	return doc.Consumes
}

// getProduces returns the produces array for an operation, falling back to document-level produces
// when the operation has none. An empty array clears the document's.
func (c *Converter) getProduces(op *parser.Operation, doc *parser.OAS2Document) []string {
	if op.Produces != nil {
		return op.Produces
	}
	return doc.Produces
}

// withInheritedBodyParams returns op with the path item's body and formData
// parameters added to its own, those of the same name and location overridden by
// the operation's, and a body parameter by any body parameter it declares. op is
// returned as it is when there is nothing to add.
//
// Each operation is given a request body of its own, so each after the first to
// take a parameter is one more copy of it.
func (c *Converter) withInheritedBodyParams(op *parser.Operation, inherited []inheritedParam) *parser.Operation {
	if len(inherited) == 0 {
		return op
	}
	own := make(map[string]bool, len(op.Parameters))
	for _, param := range op.Parameters {
		if param != nil {
			own[bodyParamKey(param)] = true
		}
	}
	merged := *op
	merged.Parameters = slices.Clone(op.Parameters)
	for i := range inherited {
		given := &inherited[i]
		param := given.param
		if own[bodyParamKey(param)] {
			continue
		}
		merged.Parameters = append(merged.Parameters, param)
		if given.written {
			c.addInheritedCopy(param)
		}
		given.written = true
	}
	return &merged
}

// inheritedParam is a body or formData parameter of a path item.
type inheritedParam struct {
	param *parser.Parameter
	// written is whether an operation of the path item has taken it.
	written bool
}

// addInheritedCopy counts what one more operation writes of a path item's
// parameter.
func (c *Converter) addInheritedCopy(param *parser.Parameter) {
	if c.output.max == 0 {
		return
	}
	// convertOAS2RequestBody counts one that has a component, where it is written
	// out and not referred to.
	def := c.refs2.original(param)
	if _, component := c.refs2.bodies[def]; !component {
		c.addBodyParam(def)
	}
	if beside := c.refs2.refExtra[param]; beside != nil {
		c.output.add(1, c.output.sizeOf(beside))
	}
}

// bodyParamKey identifies a body or formData parameter for overriding: an
// operation takes one body parameter whatever its name.
func bodyParamKey(param *parser.Parameter) string {
	if param.In == "body" {
		return "body"
	}
	return param.In + ":" + param.Name
}

// reportUnusedRootConsumes reports a root consumes list that no operation took for
// a request body: none has a body or formData parameter, written or inherited,
// that falls back to it.
func (c *Converter) reportUnusedRootConsumes(src *parser.OAS2Document, result *ConversionResult) {
	if len(src.Consumes) == 0 || c.rootConsumesUsed {
		return
	}
	c.addInfoWithContext(result, docpath.RouteOf("consumes"),
		"Root consumes is dropped: no operation with a body or formData parameter uses it",
		"An OAS 3.x request body is written only for a body or formData parameter, and names its own media types")
}
