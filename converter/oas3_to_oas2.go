package converter

import (
	"fmt"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/naming"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/internal/pathutil"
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
func (c *Converter) convertOAS3ToOAS2(parseResult *parser.ParseResult, result *ConversionResult) error {
	src, ok := parseResult.OAS3Document()
	if !ok {
		return fmt.Errorf("converter: source document is not an OAS3Document")
	}

	c.params3, c.paramEnds = paramutil.NewOAS3Resolver(src), chainEnds[parser.Parameter]{}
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
	c.leaveOutTargetFields(dst.Extra, parser.Declares[parser.OAS2Document], result, docpath.Route{},
		fmt.Sprintf("an OAS %s document", quoted(result.SourceVersion)), "the OAS 2.0 document")
	c.dropOAS31InfoFields(dst.Info, parser.OASVersion20, result)

	// Convert servers to host/basePath/schemes
	c.convertServersToHostBasePath(src, dst, result)

	// Convert components
	if src.Components != nil {
		c.sourceHeaders = src.Components.Headers
		c.sourceSchemas, c.schemaEnds, c.refusesNull = src.Components.Schemas, chainEnds[parser.Schema]{}, map[*parser.Schema]bool{}
		c.sourceRequestBodies = src.Components.RequestBodies
		c.sourceSecuritySchemes = src.Components.SecuritySchemes

		// Convert schemas
		if len(src.Components.Schemas) > 0 {
			dst.Definitions = make(map[string]*parser.Schema)
			for name, schema := range src.Components.Schemas {
				path := docpath.Route{}.Child("components.schemas", name)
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
				path := docpath.Route{}.Child("components.responses", name)
				convertedResponse, produces := c.convertOAS3ResponseToOAS2(response, result, path)
				dst.Responses[name] = convertedResponse
				c.rootProduces.add(produces)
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
			dst.Paths[pathPattern] = nil
			continue
		}

		path := docpath.Route{}.Child("paths", pathPattern)
		pathItem, copied := c.inlinePathItemRef(pathItem, src, written, result, path)
		dst.Paths[pathPattern] = c.convertOAS3PathItemToOAS2(pathItem, copied, dst, result, path)
	}

	dst.Consumes, dst.Produces = c.rootConsumes.sorted(), c.rootProduces.sorted()

	// Handle webhooks (OAS 3.1+)
	if len(src.Webhooks) > 0 {
		c.addIssue(result, docpath.RouteOf("webhooks"), "Webhooks are OAS 3.1+ only and cannot be converted to OAS 2.0", SeverityCritical)
	}

	// Handle external docs
	if src.ExternalDocs != nil {
		dst.ExternalDocs = src.ExternalDocs.DeepCopy()
	}

	// Global security is compatible
	if len(src.Security) > 0 {
		dst.Security = c.convertSecurityRequirementsToOAS2(src.Security, docpath.Route{}, result)
	}

	// Report the 3.2 fixed fields against the source document, whose objects still
	// carry them; the OAS 2.0 result has no field to point at for most of them.
	c.detectOAS32Features(src, result)

	// Rewrite all $ref paths from OAS 3.x to OAS 2.0 format
	c.rewriteAllRefsOAS3ToOAS2(dst)
	c.reportUnusedRequestBodyMediaTypes(dst, result)

	result.Document = dst
	return nil
}

// convertOAS3PathItemToOAS2 converts an OAS 3.x path item to OAS 2.0. copied says
// what of it another path item holds, which is written once more here.
func (c *Converter) convertOAS3PathItemToOAS2(src *parser.PathItem, copied copiedFields, doc *parser.OAS2Document, result *ConversionResult, pathPrefix docpath.Route) *parser.PathItem {
	c.reportExternalPathItemRef(src.Ref, result, pathPrefix)
	used := c.output.used
	dst := &parser.PathItem{
		Ref:        src.Ref,
		Parameters: c.convertParametersToOAS2(src.Parameters, result, pathPrefix.Field("parameters")),
		Extra:      parser.DeepCopyExtensions(src.Extra),
	}
	if copied.parameters {
		c.output.addWritten(&src.Parameters[0], dst.Parameters, used)
	}
	c.reportDroppedPathItemFields(src, result, pathPrefix)
	c.convertOverridingServers(src.Servers, doc, nil, &dst.Extra, result, pathPrefix, "Path item")
	if copied.servers {
		c.output.addWritten(&src.Servers[0], dst.Extra[extServers], c.output.used)
	}

	// Convert each standard operation using the shared helper
	convertStandardOperations(src, dst, pathPrefix, func(op *parser.Operation, path docpath.Route) *parser.Operation {
		used := c.output.used
		converted := c.convertOAS3OperationToOAS2(op, doc, result, path)
		if original := copied.operations[op]; original != nil {
			// Only one of the copies keeps the operationId.
			c.output.addWrittenApart(original, converted, used, &converted.OperationID)
		}
		return converted
	})

	// Trace is OAS 3.x only
	if src.Trace != nil {
		c.addIssue(result, pathPrefix.Field("trace"),
			"TRACE method is OAS 3.x only and cannot be converted to OAS 2.0", SeverityCritical)
	}

	// Query is OAS 3.2+ only
	if src.Query != nil {
		c.addIssue(result, pathPrefix.Field("query"),
			"QUERY method is OAS 3.2+ only and cannot be converted to OAS 2.0", SeverityCritical)
	}

	// AdditionalOperations (custom HTTP methods) are OAS 3.2+ only
	for method := range src.AdditionalOperations {
		c.addIssue(result, pathPrefix.Child("additionalOperations", method),
			fmt.Sprintf("Custom HTTP method %s is OAS 3.2+ only and cannot be converted to OAS 2.0", quotedName(method)), SeverityCritical)
	}

	return dst
}

// reportDroppedPathItemFields reports the fields of a path item that the OAS 2.0
// Path Item Object does not define.
func (c *Converter) reportDroppedPathItemFields(src *parser.PathItem, result *ConversionResult, pathPrefix docpath.Route) {
	const context = "The OAS 2.0 Path Item Object does not define it"
	if src.Summary != "" {
		c.addInfoWithContext(result, pathPrefix.Field("summary"), "Path item summary is dropped", context)
	}
	if src.Description != "" {
		c.addInfoWithContext(result, pathPrefix.Field("description"), "Path item description is dropped", context)
	}
}

// convertOAS3OperationToOAS2 converts an OAS 3.x operation to OAS 2.0
func (c *Converter) convertOAS3OperationToOAS2(src *parser.Operation, doc *parser.OAS2Document, result *ConversionResult, opPath docpath.Route) *parser.Operation {
	dst := &parser.Operation{
		Tags:         deepCopyStrings(src.Tags),
		Summary:      src.Summary,
		Description:  src.Description,
		ExternalDocs: src.ExternalDocs.DeepCopy(),
		OperationID:  src.OperationID,
		Parameters:   c.convertParametersToOAS2(src.Parameters, result, opPath.Field("parameters")),
		Deprecated:   src.Deprecated,
		Security:     c.convertSecurityRequirementsToOAS2(src.Security, opPath, result),
		Extra:        parser.DeepCopyExtensions(src.Extra),
	}
	c.convertOverridingServers(src.Servers, doc, &dst.Schemes, &dst.Extra, result, opPath, "Operation")
	c.reportForeignFields(result, opPath, "Operation",
		foreignField{"schemes", src.Schemes != nil},
		foreignField{"consumes", src.Consumes != nil},
		foreignField{"produces", src.Produces != nil})

	// Convert requestBody to body parameter and consumes
	if src.RequestBody != nil {
		c.addOAS3RequestBody(src.RequestBody, dst, result, opPath.Field("requestBody"))
	}

	// Convert responses
	if src.Responses != nil {
		var operationProduces mediaTypeNames
		dst.Responses = &parser.Responses{
			Codes: make(map[string]*parser.Response),
			Extra: parser.DeepCopyExtensions(src.Responses.Extra),
		}

		if src.Responses.Default != nil {
			convertedDefault, produces := c.convertOAS3ResponseToOAS2(src.Responses.Default, result, opPath.Child("responses", "default"))
			dst.Responses.Default = convertedDefault
			if len(produces) > 0 {
				operationProduces.add(produces)
				c.rootProduces.add(produces)
			}
		}

		for code, response := range src.Responses.Codes {
			codePath := opPath.Child("responses", code)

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
				operationProduces.add(produces)
				c.rootProduces.add(produces)
			}
		}
		dst.Produces = operationProduces.sorted()
	}

	if lacksRequiredResponses(result.SourceOASVersion, result.TargetOASVersion) {
		if problem := missingResponse(dst); problem != "" {
			c.addMissingResponse(dst, problem, result, opPath)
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
func (c *Converter) reportDroppedMediaTypeFields(content map[string]*parser.MediaType, order []string, result *ConversionResult, bodyPath docpath.Route) {
	var body string
	for _, mediaType := range order {
		media := content[mediaType]
		if media == nil {
			continue
		}
		if holdsReportedOnceField(media) {
			if c.reportedMedia == nil {
				c.reportedMedia = make(map[*parser.MediaType]reportedPlaces)
			}
			places := c.reportedMedia[media]
			if body == "" {
				// Once for all the media types of the body.
				body = bodyPath.String()
			}
			places.add(reportedMediaAt{body, mediaType})
			c.reportedMedia[media] = places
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
				c.addIssueWithContext(result, bodyPath.Child("content", mediaType).Field(field.name),
					fmt.Sprintf("RequestBody %s is dropped", field.name),
					"An OAS 2.0 body parameter describes its payload by 'schema' alone")
			}
		}
		// Examples constrain nothing, so their loss is only noted.
		if media.Example != nil {
			c.addInfoWithContext(result, bodyPath.Child("content", mediaType).Field("example"),
				"RequestBody example is dropped", "An OAS 2.0 body parameter carries no example")
		}
		if len(media.Examples) > 0 {
			c.addInfoWithContext(result, bodyPath.Child("content", mediaType).Field("examples"),
				"RequestBody examples are dropped", "An OAS 2.0 body parameter carries no example")
		}
	}
}

// convertOAS3RequestBodyToOAS2 converts an OAS 3.x requestBody to OAS 2.0 body parameter
//
// copied says the body is one a reference at bodyPath leads to, not the object
// written there, and override is the description the references to it give it, ""
// for its own.
func (c *Converter) convertOAS3RequestBodyToOAS2(requestBody *parser.RequestBody, copied bool, override string, result *ConversionResult, bodyPath docpath.Route) (*parser.Parameter, []string) {
	if requestBody == nil {
		return nil, nil
	}
	used := c.output.used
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
	if copied {
		c.leaveOutCopiedBodyFields(bodyParam, result, bodyPath)
	} else {
		c.leaveOutBodyParameterFields(bodyParam, result, bodyPath)
	}

	if firstContent != nil {
		schemaPath := bodyPath.Child("content", firstMediaType).Field("schema")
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
	if copied {
		c.addDescribedCopy(requestBody, []any{bodyParam, consumes}, used, &bodyParam.Description, override, result)
	}

	return bodyParam, consumes
}

// convertParametersToOAS2 converts a list of parameters from OAS 3.x to OAS 2.0
func (c *Converter) convertParametersToOAS2(params []*parser.Parameter, result *ConversionResult, path docpath.Route) []*parser.Parameter {
	return c.convertParameterSlice(params, result, path, c.convertOAS3ParameterToOAS2)
}

// convertSecurityRequirementsToOAS2 copies a list of Security Requirements into
// the OAS 2.0 output. owner is where the list's operation is, or the zero
// Route for the document. It reads the output's security definitions, so it runs after
// convertSecuritySchemes.
//
// OAS 2.0 names a scheme only by its securityDefinitions key, so a name an OAS
// 3.2 source writes as the URI of a scheme the output defines is written as
// that key, which loses nothing. Each name the output does not define is
// reported as critical (#778): a scheme OAS 2.0 cannot define, a name the
// source declares no scheme for, and a URI naming something other than a
// declared scheme. The requirement is kept as written. Removing it would leave
// an operation with fewer alternatives, or none, which is no security at all,
// and removing one name from it would loosen a requirement that asks for
// several schemes together. Either changes what a server enforces, so the
// output, which then fails validation, is what the source said.
func (c *Converter) convertSecurityRequirementsToOAS2(requirements []parser.SecurityRequirement, owner docpath.Route, result *ConversionResult) []parser.SecurityRequirement {
	dst := parser.DeepCopySecurityRequirements(requirements)
	byURI := result.SourceOASVersion >= parser.OASVersion320
	for i, requirement := range requirements {
		if c.requirementIsDefined(requirement) {
			continue
		}
		// merged holds, for each name this requirement has merged scopes
		// under, the scopes that name holds.
		var merged map[string]map[string]bool
		for _, name := range maputil.SortedKeys(requirement) {
			if c.securityDefinitions[name] != nil {
				continue
			}
			key, ref := naming.ReadSecurityRequirementName(name, byURI, c.sourceSecuritySchemes)
			at := owner.At("security", i).Key(name)
			switch {
			case ref == naming.SchemeElsewhere:
				c.addIssue(result, at,
					fmt.Sprintf("Security requirement name is a URI outside the declared schemes, which OAS 2.0 cannot refer to: %s; the requirement is kept as written", quotedRef(name)),
					SeverityCritical)
			case ref == naming.SchemeDeclared && c.securityDefinitions[key] != nil:
				scopes := dst[i][name]
				delete(dst[i], name)
				message := fmt.Sprintf("Security scheme URI %s written as its name %s", quotedRef(name), quotedName(key))
				if held, named := dst[i][key]; named {
					// A requirement naming one scheme more than once asks for a
					// token holding every list, so the name gets the scopes it
					// held and then those it lacks.
					seen := merged[key]
					if seen == nil {
						seen = make(map[string]bool, len(held)+len(scopes))
						for _, scope := range held {
							seen[scope] = true
						}
						if merged == nil {
							merged = make(map[string]map[string]bool)
						}
						merged[key] = seen
					}
					for _, scope := range scopes {
						if !seen[scope] {
							seen[scope] = true
							held = append(held, scope)
						}
					}
					scopes = held
					message += ", which the requirement names more than once, so the scopes of each are merged under it"
				}
				if scopes == nil {
					scopes = []string{}
				}
				dst[i][key] = scopes
				c.addInfoWithContext(result, at, message,
					"OAS 2.0 names a security scheme only by its securityDefinitions key")
			default:
				c.addIssue(result, at,
					fmt.Sprintf("Security requirement names a security scheme the OAS 2.0 output does not define: %s; the requirement is kept as written", quotedName(name)),
					SeverityCritical)
			}
		}
	}
	return dst
}

// requirementIsDefined reports whether every name of a Security Requirement is
// a key of the output's security definitions, so that a requirement with
// nothing to report or rewrite costs no sort.
func (c *Converter) requirementIsDefined(requirement parser.SecurityRequirement) bool {
	for name := range requirement {
		if c.securityDefinitions[name] == nil {
			return false
		}
	}
	return true
}

// convertSecuritySchemes converts OAS 3.x components.securitySchemes to OAS 2.0 securityDefinitions
func (c *Converter) convertSecuritySchemes(src *parser.OAS3Document, dst *parser.OAS2Document, result *ConversionResult) {
	if src.Components == nil || len(src.Components.SecuritySchemes) == 0 {
		return
	}

	dst.SecurityDefinitions = make(map[string]*parser.SecurityScheme)
	c.securityDefinitions = dst.SecurityDefinitions
	// ends remembers where each $ref followed so far ends, so that a map of
	// aliases naming one another costs one walk. Most documents have none.
	var ends chainEnds[parser.SecurityScheme]

	for _, name := range maputil.SortedKeys(src.Components.SecuritySchemes) {
		scheme := src.Components.SecuritySchemes[name]
		path := docpath.Route{}.Child("components.securitySchemes", name)
		if scheme == nil {
			dst.SecurityDefinitions[name] = nil
			c.addIssue(result, path, "Blank security definition is preserved, but OAS 2.0 requires a security scheme object", SeverityWarning)
			continue
		}
		alias := scheme.Ref != ""
		var description string
		if alias {
			if ends == nil {
				ends = chainEnds[parser.SecurityScheme]{}
			}
			end := c.followSecuritySchemeRef(scheme, src.Components.SecuritySchemes, ends, result, path)
			if end.target == nil {
				continue
			}
			scheme, description = end.target, end.description
		}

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
					fmt.Sprintf("HTTP scheme '%s' cannot be converted to OAS 2.0, which defines only 'basic'", quoted(scheme.Scheme)),
					SeverityCritical)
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
			continue
		}
		if scheme.Type == securityTypeMutualTLS {
			c.addIssue(result, path, "Mutual TLS is OAS 3.1+ only and cannot be converted to OAS 2.0", SeverityCritical)
			continue
		}
		// An OAS 2.0 apiKey is sent in a query parameter or a header.
		if scheme.Type == securityTypeAPIKey && scheme.In == parser.ParamInCookie {
			c.addIssue(result, path, "An apiKey in a cookie is OAS 3.x only and cannot be converted to OAS 2.0", SeverityCritical)
			continue
		}

		if alias {
			c.addDescribedCopy(scheme, secDef, c.output.used, &secDef.Description, description, result)
			c.addInfoWithContext(result, path,
				fmt.Sprintf("Security scheme $ref %s written as a copy of the scheme it names", quotedRef(src.Components.SecuritySchemes[name].Ref)),
				"An OAS 2.0 security definition cannot be a reference")
		}
		dst.SecurityDefinitions[name] = secDef
	}
}

// followSecuritySchemeRef returns where the $ref a Security Scheme is written as
// ends, whose target is to be written in its place, since an OAS 2.0 security
// definition cannot be a reference. It returns no target for one that names no
// scheme, names something outside the document's security schemes or leads
// into a loop of references, which is reported as critical: the scheme it
// stood for cannot be told. ends remembers the chains followed.
func (c *Converter) followSecuritySchemeRef(scheme *parser.SecurityScheme, schemes map[string]*parser.SecurityScheme, ends chainEnds[parser.SecurityScheme], result *ConversionResult, path docpath.Route) chainEnd[parser.SecurityScheme] {
	end := ends.follow(scheme, securitySchemeLink, func(ref string) (*parser.SecurityScheme, bool) {
		_, next, found := pathutil.LookupComponent(schemes, ref, pathutil.RefPrefixSecuritySchemes)
		return next, found && next != nil
	})
	switch {
	case end.unfollowed != "":
		message := "Security scheme $ref %s names no security scheme, so the scheme is not written"
		if _, declared := pathutil.CutRefPrefix(end.unfollowed, pathutil.RefPrefixSecuritySchemes); !declared {
			message = "Security scheme $ref %s names something outside the document's security schemes, which is not followed, so the scheme is not written"
		}
		c.addIssue(result, path, fmt.Sprintf(message, quotedRef(end.unfollowed)), SeverityCritical)
	case end.target == nil:
		c.addIssue(result, path,
			fmt.Sprintf("Security scheme $ref %s leads into a loop of references, so the scheme is not written", quotedRef(scheme.Ref)),
			SeverityCritical)
	}
	return end
}

func securitySchemeLink(scheme *parser.SecurityScheme) (ref, description string) {
	return scheme.Ref, scheme.Description
}
