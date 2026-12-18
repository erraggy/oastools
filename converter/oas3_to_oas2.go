package converter

import (
	"fmt"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/parser"
)

// oas2ResponseKey maps a Responses Object key from an OAS 3.x document to the
// key an OAS 2.0 document may use for it.
//
// Wildcard ranges were introduced in OAS 3.0, and the 2.0 Responses Object
// admits one property per HTTP status code, so a range cannot be carried across
// as written. It becomes the first code it covers, "2XX" to "200", which is how
// the generator already reads a range.
//
// The second result is false when the range must be dropped instead, because
// codes already declares the code it would become. That entry is the more
// specific of the two and describes the same response, so it wins.
func oas2ResponseKey(code string, codes map[string]*parser.Response) (string, bool) {
	if !httputil.IsWildcardStatusCode(code) {
		return code, true
	}
	base := string(code[0]) + "00"
	if _, taken := codes[base]; taken {
		return "", false
	}
	return base, true
}

// convertOAS3ToOAS2 converts an OAS 3.x document to OAS 2.0
func (c *Converter) convertOAS3ToOAS2(parseResult parser.ParseResult, result *ConversionResult) error {
	src, ok := parseResult.OAS3Document()
	if !ok {
		return fmt.Errorf("converter: source document is not an OAS3Document")
	}

	c.params3, c.paramEnds = paramutil.NewOAS3Resolver(src), chainEnds[parser.Parameter]{}
	defer func() {
		c.params3, c.paramEnds, c.sourceRequestBodies, c.bodyDefs, c.deep, c.reportedMedia = nil, nil, nil, nil, nil, nil
		c.sourceSchemas, c.droppedSchemes = nil, nil
	}()
	if c.moved != nil {
		c.deep = newDeepTargets(c.moved)
		// The version dispatched on, since a document built in Go may carry none.
		version := parseResult.OASVersion
		c.deep.index(src.Paths, version, false)
		c.deep.index(src.Webhooks, version, true)
		if src.Components != nil {
			c.deep.index(src.Components.PathItems, version, true)
			for _, callback := range src.Components.Callbacks {
				c.deep.indexCallback(callback, version)
			}
		}
	}

	// Create the OAS 2.0 document
	dst := &parser.OAS2Document{
		Swagger:    "2.0",
		OASVersion: parser.OASVersion20,
		Info:       src.Info.DeepCopy(),
		Paths:      make(map[string]*parser.PathItem),
		Tags:       deepCopyTags(src.Tags),
		Extra:      parser.DeepCopyExtensions(src.Extra),
	}
	c.dropOAS31InfoFields(dst.Info, parser.OASVersion20, result)

	// Convert servers to host/basePath/schemes
	c.convertServersToHostBasePath(src, dst, result)

	// Convert components
	if src.Components != nil {
		c.sourceHeaders = src.Components.Headers
		c.sourceSchemas = src.Components.Schemas
		c.sourceRequestBodies = src.Components.RequestBodies

		// Convert schemas
		if len(src.Components.Schemas) > 0 {
			dst.Definitions = make(map[string]*parser.Schema)
			for name, schema := range src.Components.Schemas {
				path := fmt.Sprintf("components.schemas.%s", name)
				dst.Definitions[name] = c.convertOAS3SchemaToOAS2(schema, result, path)
			}
		}

		// Convert parameters and request bodies, which share a map in OAS 2.0
		c.convertOAS3ParameterDefinitions(src, dst, result)
		c.convertOAS3RequestBodyDefinitions(src, dst, result)

		// Convert responses
		if len(src.Components.Responses) > 0 {
			dst.Responses = make(map[string]*parser.Response)
			for name, response := range src.Components.Responses {
				path := fmt.Sprintf("components.responses.%s", name)
				convertedResponse, produces := c.convertOAS3ResponseToOAS2(response, result, path)
				if convertedResponse != nil {
					dst.Responses[name] = convertedResponse
					// Merge produces into document-level produces
					dst.Produces = mergeStringArrays(dst.Produces, produces)
				}
			}
		}

		// Convert security schemes
		c.convertSecuritySchemes(src, dst, result)
	}

	// Convert paths, in order, so that the same one of several copies of a
	// referenced operation keeps its operationId
	written := make(map[*parser.Operation]bool)
	for _, pathPattern := range maputil.SortedKeys(src.Paths) {
		pathItem := src.Paths[pathPattern]
		if pathItem == nil {
			continue
		}

		path := fmt.Sprintf("paths.%s", pathPattern)
		pathItem = c.inlinePathItemRef(pathItem, src, written, result, path)
		dst.Paths[pathPattern] = c.convertOAS3PathItemToOAS2(pathItem, dst, result, path)
	}

	// Handle webhooks (OAS 3.1+)
	if len(src.Webhooks) > 0 {
		c.addIssue(result, "webhooks", "Webhooks are OAS 3.1+ only and cannot be converted to OAS 2.0", SeverityCritical)
	}

	// Handle external docs
	if src.ExternalDocs != nil {
		dst.ExternalDocs = src.ExternalDocs.DeepCopy()
	}

	// Global security is compatible
	if len(src.Security) > 0 {
		dst.Security = parser.DeepCopySecurityRequirements(src.Security)
		c.reportDroppedSchemeRequirements(src.Security, "", result)
	}

	// Report the 3.2 fixed fields against the source document, whose objects still
	// carry them; the OAS 2.0 result has no field to point at for most of them.
	c.detectOAS32Features(src, result)

	// Rewrite all $ref paths from OAS 3.x to OAS 2.0 format
	c.rewriteAllRefsOAS3ToOAS2(dst)
	c.reportUnusedRequestBodyMediaTypes(dst, result)

	c.sourceHeaders = nil

	result.Document = dst
	return nil
}

// convertOAS3PathItemToOAS2 converts an OAS 3.x path item to OAS 2.0
func (c *Converter) convertOAS3PathItemToOAS2(src *parser.PathItem, doc *parser.OAS2Document, result *ConversionResult, pathPrefix string) *parser.PathItem {
	c.reportExternalPathItemRef(src.Ref, result, pathPrefix)
	dst := &parser.PathItem{
		Ref:        src.Ref,
		Parameters: c.convertParametersToOAS2(src.Parameters, result, fmt.Sprintf("%s.parameters", pathPrefix)),
		Extra:      parser.DeepCopyExtensions(src.Extra),
	}
	c.reportDroppedPathItemFields(src, result, pathPrefix)
	c.convertOverridingServers(src.Servers, doc, nil, &dst.Extra, result, pathPrefix, "Path item")

	// Convert each standard operation using the shared helper
	convertStandardOperations(src, dst, pathPrefix, func(op *parser.Operation, path string) *parser.Operation {
		return c.convertOAS3OperationToOAS2(op, doc, result, path)
	})

	// Trace is OAS 3.x only
	if src.Trace != nil {
		c.addIssue(result, fmt.Sprintf("%s.trace", pathPrefix),
			"TRACE method is OAS 3.x only and cannot be converted to OAS 2.0", SeverityCritical)
	}

	// Query is OAS 3.2+ only
	if src.Query != nil {
		c.addIssue(result, fmt.Sprintf("%s.query", pathPrefix),
			"QUERY method is OAS 3.2+ only and cannot be converted to OAS 2.0", SeverityCritical)
	}

	// AdditionalOperations (custom HTTP methods) are OAS 3.2+ only
	for method := range src.AdditionalOperations {
		c.addIssue(result, fmt.Sprintf("%s.additionalOperations.%s", pathPrefix, method),
			fmt.Sprintf("Custom HTTP method %s is OAS 3.2+ only and cannot be converted to OAS 2.0", method), SeverityCritical)
	}

	return dst
}

// reportDroppedPathItemFields reports the fields of a path item that the OAS 2.0
// Path Item Object does not define.
func (c *Converter) reportDroppedPathItemFields(src *parser.PathItem, result *ConversionResult, pathPrefix string) {
	const context = "The OAS 2.0 Path Item Object does not define it"
	if src.Summary != "" {
		c.addInfoWithContext(result, pathPrefix+".summary", "Path item summary is dropped", context)
	}
	if src.Description != "" {
		c.addInfoWithContext(result, pathPrefix+".description", "Path item description is dropped", context)
	}
}

// convertOAS3OperationToOAS2 converts an OAS 3.x operation to OAS 2.0
func (c *Converter) convertOAS3OperationToOAS2(src *parser.Operation, doc *parser.OAS2Document, result *ConversionResult, opPath string) *parser.Operation {
	dst := &parser.Operation{
		Tags:         deepCopyStrings(src.Tags),
		Summary:      src.Summary,
		Description:  src.Description,
		ExternalDocs: src.ExternalDocs.DeepCopy(),
		OperationID:  src.OperationID,
		Parameters:   c.convertParametersToOAS2(src.Parameters, result, fmt.Sprintf("%s.parameters", opPath)),
		Deprecated:   src.Deprecated,
		Security:     parser.DeepCopySecurityRequirements(src.Security),
		Extra:        parser.DeepCopyExtensions(src.Extra),
	}
	c.reportDroppedSchemeRequirements(src.Security, opPath, result)
	c.convertOverridingServers(src.Servers, doc, &dst.Schemes, &dst.Extra, result, opPath, "Operation")

	// Convert requestBody to body parameter and consumes
	if src.RequestBody != nil {
		c.addOAS3RequestBody(src.RequestBody, dst, doc, result, opPath+".requestBody")
	}

	// Convert responses
	if src.Responses != nil {
		dst.Responses = &parser.Responses{
			Codes: make(map[string]*parser.Response),
			Extra: parser.DeepCopyExtensions(src.Responses.Extra),
		}

		if src.Responses.Default != nil {
			convertedDefault, produces := c.convertOAS3ResponseToOAS2(src.Responses.Default, result, fmt.Sprintf("%s.responses.default", opPath))
			dst.Responses.Default = convertedDefault
			if len(produces) > 0 {
				dst.Produces = mergeStringArrays(dst.Produces, produces)
				doc.Produces = mergeStringArrays(doc.Produces, produces)
			}
		}

		for code, response := range src.Responses.Codes {
			codePath := fmt.Sprintf("%s.responses.%s", opPath, code)

			targetCode, carried := oas2ResponseKey(code, src.Responses.Codes)
			if !carried {
				c.addIssueWithContext(result, codePath,
					fmt.Sprintf("Wildcard response range '%s' is not supported in OAS 2.0", code),
					fmt.Sprintf("The operation also declares '%s00', which is more specific, so the range was dropped", string(code[0])))
				continue
			}
			if targetCode != code {
				c.addIssueWithContext(result, codePath,
					fmt.Sprintf("Wildcard response range '%s' is not supported in OAS 2.0", code),
					fmt.Sprintf("Converted to '%s', the first code the range covers", targetCode))
			}

			convertedResponse, produces := c.convertOAS3ResponseToOAS2(response, result, codePath)
			dst.Responses.Codes[targetCode] = convertedResponse
			if len(produces) > 0 {
				dst.Produces = mergeStringArrays(dst.Produces, produces)
				doc.Produces = mergeStringArrays(doc.Produces, produces)
			}
		}
	}

	// Check for callbacks (OAS 3.x only), in both the forms an entry may take
	if len(src.Callbacks) > 0 || len(src.CallbackRefs) > 0 {
		c.addIssue(result, opPath, "Operation contains callbacks which are not supported in OAS 2.0", SeverityCritical)
	}

	return dst
}

// reportDroppedMediaTypeFields reports what the media types of a request body say
// beyond a schema, in the order given.
func (c *Converter) reportDroppedMediaTypeFields(content map[string]*parser.MediaType, order []string, result *ConversionResult, bodyPath string) {
	for _, mediaType := range order {
		media := content[mediaType]
		if media == nil {
			continue
		}
		if media.ItemSchema != nil || media.ItemEncoding != nil || len(media.PrefixEncoding) > 0 {
			if c.reportedMedia == nil {
				c.reportedMedia = make(map[reportedMediaAt]bool)
			}
			c.reportedMedia[reportedMediaAt{media, bodyPath + ".content." + mediaType}] = true
		}
		for _, field := range [...]struct {
			name    string
			present bool
		}{
			{"itemSchema", media.ItemSchema != nil},
			{"encoding", len(media.Encoding) > 0},
			{"itemEncoding", media.ItemEncoding != nil},
			{"prefixEncoding", len(media.PrefixEncoding) > 0},
		} {
			if field.present {
				c.addIssueWithContext(result, fmt.Sprintf("%s.content.%s.%s", bodyPath, mediaType, field.name),
					fmt.Sprintf("RequestBody %s is dropped", field.name),
					"An OAS 2.0 body parameter describes its payload by 'schema' alone")
			}
		}
		// Examples constrain nothing, so their loss is only noted.
		if media.Example != nil {
			c.addInfoWithContext(result, fmt.Sprintf("%s.content.%s.example", bodyPath, mediaType),
				"RequestBody example is dropped", "An OAS 2.0 body parameter carries no example")
		}
		if len(media.Examples) > 0 {
			c.addInfoWithContext(result, fmt.Sprintf("%s.content.%s.examples", bodyPath, mediaType),
				"RequestBody examples are dropped", "An OAS 2.0 body parameter carries no example")
		}
	}
}

// convertOAS3RequestBodyToOAS2 converts an OAS 3.x requestBody to OAS 2.0 body parameter
func (c *Converter) convertOAS3RequestBodyToOAS2(requestBody *parser.RequestBody, result *ConversionResult, bodyPath string) (*parser.Parameter, []string) {
	if requestBody == nil {
		return nil, nil
	}
	if len(requestBody.Content) == 0 {
		c.addIssueWithContext(result, bodyPath,
			"RequestBody has no content; dropped",
			"A request body describes its payload under 'content', which OAS 3.x requires")
		return nil, nil
	}

	consumes := maputil.SortedKeys(requestBody.Content)
	firstMediaType, firstContent := selectContentSchema(requestBody.Content)

	// Warn about multiple media types
	if len(requestBody.Content) > 1 {
		message, context := multipleMediaTypeIssue("RequestBody", len(requestBody.Content), firstMediaType,
			"consumes", "the body parameter falls back to the empty schema")
		c.addIssueWithContext(result, bodyPath, message, context)
	}

	c.reportDroppedMediaTypeFields(requestBody.Content, consumes, result, bodyPath)

	// Create body parameter
	bodyParam := &parser.Parameter{
		Name:        "body",
		In:          "body",
		Description: requestBody.Description,
		Required:    requestBody.Required,
		Extra:       parser.DeepCopyExtensions(requestBody.Extra),
	}

	if firstContent != nil {
		schemaPath := fmt.Sprintf("%s.content.%s.schema", bodyPath, firstMediaType)
		bodyParam.Schema = c.convertOAS3SchemaToOAS2(firstContent.Schema, result, schemaPath)
	}
	if bodyParam.Schema == nil {
		// A Swagger 2.0 body parameter requires 'schema', so one has to be
		// written even when the request body offered none. The empty schema
		// admits any value, which is what an unconstrained body means.
		c.addIssueWithContext(result, bodyPath,
			"RequestBody has no schema, which an OAS 2.0 body parameter requires; recorded as the empty schema",
			"A Swagger 2.0 body parameter must carry 'schema'. Describe the body in the request body's content to keep the constraint")
		bodyParam.Schema = &parser.Schema{}
	}

	return bodyParam, consumes
}

// convertParametersToOAS2 converts a list of parameters from OAS 3.x to OAS 2.0
func (c *Converter) convertParametersToOAS2(params []*parser.Parameter, result *ConversionResult, path string) []*parser.Parameter {
	return c.convertParameterSlice(params, result, path, c.convertOAS3ParameterToOAS2)
}

// dropScheme records that the security scheme name has no OAS 2.0 definition.
func (c *Converter) dropScheme(name string) {
	if c.droppedSchemes == nil {
		c.droppedSchemes = make(map[string]bool)
	}
	c.droppedSchemes[name] = true
}

// reportDroppedSchemeRequirements reports, as critical, each name in a list of
// Security Requirements that is a scheme the OAS 2.0 output does not define
// (#778). owner is the path of the list's operation, or "" for the document.
//
// The requirement is kept as written. Removing it would leave an operation with
// fewer alternatives, or none, which is no security at all, and removing one
// name from it would loosen a requirement that asks for several schemes
// together. Either changes what a server enforces, so the output, which then
// fails validation, is what the source said.
func (c *Converter) reportDroppedSchemeRequirements(requirements []parser.SecurityRequirement, owner string, result *ConversionResult) {
	if len(c.droppedSchemes) == 0 {
		return
	}
	prefix := "security"
	if owner != "" {
		prefix = owner + ".security"
	}
	for i, requirement := range requirements {
		for _, name := range maputil.SortedKeys(requirement) {
			if c.droppedSchemes[name] {
				c.addIssue(result, fmt.Sprintf("%s[%d].%s", prefix, i, name),
					fmt.Sprintf("Security requirement names a security scheme the OAS 2.0 output does not define: %s; the requirement is kept as written", name),
					SeverityCritical)
			}
		}
	}
}

// convertSecuritySchemes converts OAS 3.x components.securitySchemes to OAS 2.0 securityDefinitions
func (c *Converter) convertSecuritySchemes(src *parser.OAS3Document, dst *parser.OAS2Document, result *ConversionResult) {
	if src.Components == nil || len(src.Components.SecuritySchemes) == 0 {
		return
	}

	dst.SecurityDefinitions = make(map[string]*parser.SecurityScheme)

	for _, name := range maputil.SortedKeys(src.Components.SecuritySchemes) {
		scheme := src.Components.SecuritySchemes[name]
		if scheme == nil {
			continue
		}
		path := fmt.Sprintf("components.securitySchemes.%s", name)

		secDef := &parser.SecurityScheme{
			Type:        scheme.Type,
			Description: scheme.Description,
			Name:        scheme.Name,
			In:          scheme.In,
			Extra:       parser.DeepCopyExtensions(scheme.Extra),
		}

		// OAS 2.0 defines one HTTP scheme, basic.
		if scheme.Type == securityTypeHTTP {
			if !httputil.EqualScheme(scheme.Scheme, "basic") {
				c.addIssue(result, path,
					fmt.Sprintf("HTTP scheme '%s' cannot be converted to OAS 2.0, which defines only 'basic'", scheme.Scheme),
					SeverityCritical)
				c.dropScheme(name)
				continue
			}
			secDef.Type = "basic"
		}

		// Convert OAuth2 flows
		if scheme.Type == securityTypeOAuth2 && scheme.Flows != nil {
			// OAS 2.0 only supports a single flow
			flowCount := 0
			if scheme.Flows.Implicit != nil {
				flowCount++
				secDef.Flow = oauthFlowImplicit
				secDef.AuthorizationURL = scheme.Flows.Implicit.AuthorizationURL
				secDef.Scopes = deepCopyScopes(scheme.Flows.Implicit.Scopes)
			}
			if scheme.Flows.Password != nil {
				flowCount++
				secDef.Flow = oauthFlowPassword
				secDef.TokenURL = scheme.Flows.Password.TokenURL
				secDef.Scopes = deepCopyScopes(scheme.Flows.Password.Scopes)
			}
			if scheme.Flows.ClientCredentials != nil {
				flowCount++
				secDef.Flow = oas2FlowApplication
				secDef.TokenURL = scheme.Flows.ClientCredentials.TokenURL
				secDef.Scopes = deepCopyScopes(scheme.Flows.ClientCredentials.Scopes)
			}
			if scheme.Flows.AuthorizationCode != nil {
				flowCount++
				secDef.Flow = oas2FlowAccessCode
				secDef.AuthorizationURL = scheme.Flows.AuthorizationCode.AuthorizationURL
				secDef.TokenURL = scheme.Flows.AuthorizationCode.TokenURL
				secDef.Scopes = deepCopyScopes(scheme.Flows.AuthorizationCode.Scopes)
			}

			if flowCount > 1 {
				c.addIssueWithContext(result, path,
					fmt.Sprintf("Multiple OAuth2 flows defined (%d), using only one", flowCount),
					"OAS 2.0 supports only a single OAuth2 flow per security definition")
			}
			if flowCount == 0 {
				c.addIssue(result, path, "OAuth2 security scheme has no flows defined", SeverityWarning)
			}
		}

		// OpenID Connect and mutual TLS are OAS 3.x only
		if scheme.Type == "openIdConnect" {
			c.addIssue(result, path, "OpenID Connect is OAS 3.x only and cannot be converted to OAS 2.0", SeverityCritical)
			c.dropScheme(name)
			continue
		}
		if scheme.Type == securityTypeMutualTLS {
			c.addIssue(result, path, "Mutual TLS is OAS 3.1+ only and cannot be converted to OAS 2.0", SeverityCritical)
			c.dropScheme(name)
			continue
		}
		// An OAS 2.0 apiKey is sent in a query parameter or a header.
		if scheme.Type == securityTypeAPIKey && scheme.In == parser.ParamInCookie {
			c.addIssue(result, path, "An apiKey in a cookie is OAS 3.x only and cannot be converted to OAS 2.0", SeverityCritical)
			c.dropScheme(name)
			continue
		}

		dst.SecurityDefinitions[name] = secDef
	}
}
