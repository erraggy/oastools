package validator

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// validateRef validates that a $ref string points to a valid location in the document
func (v *Validator) validateRef(ref, path string, validRefs *refIndex, result *ValidationResult, baseURL string) {
	if ref == "" {
		return
	}

	// Check for refs that reference empty schema names (end with /). A local
	// pointer to a member whose name is empty ends in a slash too, and resolves.
	if strings.HasSuffix(ref, "/") && (!pathutil.IsLocalPointerRef(ref) || !validRefs.resolves(ref)) {
		v.addError(result, path,
			fmt.Sprintf("$ref %q references an empty schema name", ref),
			withSpecRef(baseURL),
			withField("$ref"),
			withValue(ref),
		)
		return
	}

	// Only a local JSON Pointer is checked here. External references (file paths,
	// URLs) are handled by the parser's resolver, and a fragment that is not a
	// pointer ("#anchor") is not this check's syntax.
	if !pathutil.IsLocalPointerRef(ref) {
		return
	}

	if !validRefs.resolves(ref) {
		v.addError(result, path,
			fmt.Sprintf("$ref '%s' does not resolve to a valid component in the document", ref),
			withSpecRef(baseURL),
			withField("$ref"),
			withValue(ref),
		)
	}
}

// oas2Refs returns the index built for doc at the start of the run, or builds one.
func (v *Validator) oas2Refs(doc *parser.OAS2Document) *refIndex {
	if v.refs != nil && v.refs.doc == any(doc) {
		return v.refs
	}
	return buildOAS2ValidRefs(doc)
}

// oas3Refs is [Validator.oas2Refs] for an OAS 3.x document.
func (v *Validator) oas3Refs(doc *parser.OAS3Document) *refIndex {
	if v.refs != nil && v.refs.doc == any(doc) {
		return v.refs
	}
	return buildOAS3ValidRefs(doc)
}

// buildOAS2ValidRefs indexes the references an OAS 2.0 document resolves
func buildOAS2ValidRefs(doc *parser.OAS2Document) *refIndex {
	capacity := len(doc.Definitions) + len(doc.Parameters) + len(doc.Responses) + len(doc.SecurityDefinitions)
	validRefs := newRefIndex(doc, capacity)

	// Add definitions
	for name := range doc.Definitions {
		validRefs.components[pathutil.DefinitionRef(name)] = true
	}

	// Add parameters
	for name := range doc.Parameters {
		validRefs.components[pathutil.ParameterRef(name, true)] = true
	}

	// Add responses
	for name := range doc.Responses {
		validRefs.components[pathutil.ResponseRef(name, true)] = true
	}

	// Add security definitions
	for name := range doc.SecurityDefinitions {
		validRefs.components[pathutil.SecuritySchemeRef(name, true)] = true
	}

	return validRefs
}

// buildOAS3ValidRefs indexes the references an OAS 3.x document resolves
func buildOAS3ValidRefs(doc *parser.OAS3Document) *refIndex {
	if doc.Components == nil {
		return newRefIndex(doc, 0)
	}

	capacity := len(doc.Components.Schemas) +
		len(doc.Components.Responses) +
		len(doc.Components.Parameters) +
		len(doc.Components.Examples) +
		len(doc.Components.RequestBodies) +
		len(doc.Components.Headers) +
		len(doc.Components.SecuritySchemes) +
		len(doc.Components.Links) +
		len(doc.Components.Callbacks) +
		len(doc.Components.CallbackRefs) +
		len(doc.Components.PathItems)
	validRefs := newRefIndex(doc, capacity)

	// Add schemas
	for name := range doc.Components.Schemas {
		validRefs.components[pathutil.SchemaRef(name)] = true
	}

	// Add responses
	for name := range doc.Components.Responses {
		validRefs.components[pathutil.ResponseRef(name, false)] = true
	}

	// Add parameters
	for name := range doc.Components.Parameters {
		validRefs.components[pathutil.ParameterRef(name, false)] = true
	}

	// Add examples
	for name := range doc.Components.Examples {
		validRefs.components[pathutil.ExampleRef(name)] = true
	}

	// Add request bodies
	for name := range doc.Components.RequestBodies {
		validRefs.components[pathutil.RequestBodyRef(name)] = true
	}

	// Add headers
	for name := range doc.Components.Headers {
		validRefs.components[pathutil.HeaderRef(name)] = true
	}

	// Add security schemes
	for name := range doc.Components.SecuritySchemes {
		validRefs.components[pathutil.SecuritySchemeRef(name, false)] = true
	}

	// Add links
	for name := range doc.Components.Links {
		validRefs.components[pathutil.LinkRef(name)] = true
	}

	// Add callbacks, in both the forms a callbacks entry may take: a component
	// written as a Reference Object is still a component something else may
	// reference. See parser.Callback.
	for name := range doc.Components.Callbacks {
		validRefs.components[pathutil.CallbackRef(name)] = true
	}
	for name := range doc.Components.CallbackRefs {
		validRefs.components[pathutil.CallbackRef(name)] = true
	}

	// Add path items (OAS 3.1+)
	for name := range doc.Components.PathItems {
		validRefs.components[pathutil.PathItemRef(name)] = true
	}

	return validRefs
}

// validateSchemaRefs recursively validates all $ref values in a schema
func (v *Validator) validateSchemaRefs(schema *parser.Schema, path string, validRefs *refIndex, result *ValidationResult, baseURL string) {
	if schema == nil {
		return
	}

	// Validate the $ref in this schema
	if schema.Ref != "" {
		v.validateRef(schema.Ref, path, validRefs, result, baseURL)
	}

	// Recursively validate nested schemas
	// Properties
	for propName, propSchema := range schema.Properties {
		if propSchema != nil {
			v.validateSchemaRefs(propSchema, path+".properties."+propName, validRefs, result, baseURL)
		}
	}

	// Pattern properties
	for propName, propSchema := range schema.PatternProperties {
		if propSchema != nil {
			v.validateSchemaRefs(propSchema, path+".patternProperties."+propName, validRefs, result, baseURL)
		}
	}

	// Additional properties
	for i, addProps := range schemautil.SchemaOrBoolSchemas(schema.AdditionalProperties) {
		v.validateSchemaRefs(addProps, path+".additionalProperties"+schemautil.IndexSuffix(i), validRefs, result, baseURL)
	}

	// Items
	for i, items := range schemautil.SchemaOrBoolSchemas(schema.Items) {
		v.validateSchemaRefs(items, path+".items"+schemautil.IndexSuffix(i), validRefs, result, baseURL)
	}

	// AllOf, AnyOf, OneOf
	for i, subSchema := range schema.AllOf {
		if subSchema != nil {
			v.validateSchemaRefs(subSchema, path+".allOf["+strconv.Itoa(i)+"]", validRefs, result, baseURL)
		}
	}

	for i, subSchema := range schema.AnyOf {
		if subSchema != nil {
			v.validateSchemaRefs(subSchema, path+".anyOf["+strconv.Itoa(i)+"]", validRefs, result, baseURL)
		}
	}

	for i, subSchema := range schema.OneOf {
		if subSchema != nil {
			v.validateSchemaRefs(subSchema, path+".oneOf["+strconv.Itoa(i)+"]", validRefs, result, baseURL)
		}
	}

	// Not
	if schema.Not != nil {
		v.validateSchemaRefs(schema.Not, path+".not", validRefs, result, baseURL)
	}

	// Additional items
	for i, addItems := range schemautil.SchemaOrBoolSchemas(schema.AdditionalItems) {
		v.validateSchemaRefs(addItems, path+".additionalItems"+schemautil.IndexSuffix(i), validRefs, result, baseURL)
	}

	// Prefix items (JSON Schema Draft 2020-12)
	for i, prefixItem := range schema.PrefixItems {
		if prefixItem != nil {
			v.validateSchemaRefs(prefixItem, path+".prefixItems["+strconv.Itoa(i)+"]", validRefs, result, baseURL)
		}
	}

	// Contains, PropertyNames (JSON Schema Draft 2020-12)
	if schema.Contains != nil {
		v.validateSchemaRefs(schema.Contains, path+".contains", validRefs, result, baseURL)
	}

	if schema.PropertyNames != nil {
		v.validateSchemaRefs(schema.PropertyNames, path+".propertyNames", validRefs, result, baseURL)
	}

	// Dependent schemas (JSON Schema Draft 2020-12)
	for name, depSchema := range schema.DependentSchemas {
		if depSchema != nil {
			v.validateSchemaRefs(depSchema, path+".dependentSchemas."+name, validRefs, result, baseURL)
		}
	}

	// If/Then/Else (JSON Schema Draft 2020-12, OAS 3.1+)
	if schema.If != nil {
		v.validateSchemaRefs(schema.If, path+".if", validRefs, result, baseURL)
	}
	if schema.Then != nil {
		v.validateSchemaRefs(schema.Then, path+".then", validRefs, result, baseURL)
	}
	if schema.Else != nil {
		v.validateSchemaRefs(schema.Else, path+".else", validRefs, result, baseURL)
	}

	// $defs (JSON Schema Draft 2020-12)
	for name, defSchema := range schema.Defs {
		if defSchema != nil {
			v.validateSchemaRefs(defSchema, path+".$defs."+name, validRefs, result, baseURL)
		}
	}

	// Unevaluated keywords and contentSchema (JSON Schema Draft 2020-12)
	for i, unevalProps := range schemautil.SchemaOrBoolSchemas(schema.UnevaluatedProperties) {
		v.validateSchemaRefs(unevalProps, path+".unevaluatedProperties"+schemautil.IndexSuffix(i), validRefs, result, baseURL)
	}
	for i, unevalItems := range schemautil.SchemaOrBoolSchemas(schema.UnevaluatedItems) {
		v.validateSchemaRefs(unevalItems, path+".unevaluatedItems"+schemautil.IndexSuffix(i), validRefs, result, baseURL)
	}
	if schema.ContentSchema != nil {
		v.validateSchemaRefs(schema.ContentSchema, path+".contentSchema", validRefs, result, baseURL)
	}
}

// validateParameterRef validates a parameter's $ref if present
func (v *Validator) validateParameterRef(param *parser.Parameter, path string, validRefs *refIndex, result *ValidationResult, baseURL string) {
	if param == nil {
		return
	}

	if param.Ref != "" {
		v.validateRef(param.Ref, path, validRefs, result, baseURL)
	}

	// Also validate schema refs within the parameter
	if param.Schema != nil {
		v.validateSchemaRefs(param.Schema, path+".schema", validRefs, result, baseURL)
	}
}

// validateOperationResponses validates all responses for an operation.
// This handles both default and status code responses.
func (v *Validator) validateOperationResponses(op *parser.Operation, opPath string, validRefs *refIndex, result *ValidationResult, baseURL string) {
	if op.Responses == nil {
		return
	}
	if op.Responses.Default != nil {
		v.validateResponseRef(op.Responses.Default, opPath+".responses.default", validRefs, result, baseURL)
	}
	for code, response := range op.Responses.Codes {
		if response != nil {
			v.validateResponseRef(response, opPath+".responses."+code, validRefs, result, baseURL)
		}
	}
}

// validateResponseRef validates a response's $ref if present
func (v *Validator) validateResponseRef(response *parser.Response, path string, validRefs *refIndex, result *ValidationResult, baseURL string) {
	if response == nil {
		return
	}

	if response.Ref != "" {
		v.validateRef(response.Ref, path, validRefs, result, baseURL)
	}

	// Validate schema refs in the response
	if response.Schema != nil {
		v.validateSchemaRefs(response.Schema, path+".schema", validRefs, result, baseURL)
	}

	// Validate content schemas (OAS 3.x)
	for mediaType, mediaTypeObj := range response.Content {
		if mediaTypeObj != nil && mediaTypeObj.Schema != nil {
			v.validateSchemaRefs(mediaTypeObj.Schema, path+".content."+mediaType+".schema", validRefs, result, baseURL)
		}
	}

	// Validate headers
	for headerName, header := range response.Headers {
		if header != nil {
			headerPath := path + ".headers." + headerName
			if header.Ref != "" {
				v.validateRef(header.Ref, headerPath, validRefs, result, baseURL)
			}
			if header.Schema != nil {
				v.validateSchemaRefs(header.Schema, headerPath+".schema", validRefs, result, baseURL)
			}
		}
	}

	// Validate links (OAS 3.x)
	for linkName, link := range response.Links {
		if link != nil && link.Ref != "" {
			v.validateRef(link.Ref, path+".links."+linkName, validRefs, result, baseURL)
		}
	}
}

// validateRequestBodyRef validates a request body's $ref if present
func (v *Validator) validateRequestBodyRef(requestBody *parser.RequestBody, path string, validRefs *refIndex, result *ValidationResult, baseURL string) {
	if requestBody == nil {
		return
	}

	if requestBody.Ref != "" {
		v.validateRef(requestBody.Ref, path, validRefs, result, baseURL)
	}

	// Validate content schemas
	for mediaType, mediaTypeObj := range requestBody.Content {
		if mediaTypeObj != nil && mediaTypeObj.Schema != nil {
			v.validateSchemaRefs(mediaTypeObj.Schema, path+".content."+mediaType+".schema", validRefs, result, baseURL)
		}
	}
}

// validateOAS2Refs validates all $ref values in an OAS 2.0 document
func (v *Validator) validateOAS2Refs(doc *parser.OAS2Document, result *ValidationResult, baseURL string) {
	// Build the map of valid reference paths
	validRefs := v.oas2Refs(doc)

	// Validate refs in definitions
	for name, schema := range doc.Definitions {
		if schema != nil {
			v.validateSchemaRefs(schema, "definitions."+name, validRefs, result, baseURL)
		}
	}

	// Validate refs in parameters
	for name, param := range doc.Parameters {
		if param != nil {
			v.validateParameterRef(param, "parameters."+name, validRefs, result, baseURL)
		}
	}

	// Validate refs in responses
	for name, response := range doc.Responses {
		if response != nil {
			v.validateResponseRef(response, "responses."+name, validRefs, result, baseURL)
		}
	}

	// Validate refs in paths
	for pathPattern, pathItem := range doc.Paths {
		if pathItem == nil {
			continue
		}

		pathPrefix := "paths." + pathPattern

		// Validate path-level parameters
		for i, param := range pathItem.Parameters {
			if param != nil {
				v.validateParameterRef(param, pathPrefix+".parameters["+strconv.Itoa(i)+"]", validRefs, result, baseURL)
			}
		}

		// Validate each operation
		operations := parser.GetOperations(pathItem, parser.OASVersion20)
		for method, op := range operations {
			if op == nil {
				continue
			}

			opPath := pathPrefix + "." + method

			// Validate operation parameters
			for i, param := range op.Parameters {
				if param != nil {
					v.validateParameterRef(param, opPath+".parameters["+strconv.Itoa(i)+"]", validRefs, result, baseURL)
				}
			}

			// Validate operation responses
			v.validateOperationResponses(op, opPath, validRefs, result, baseURL)
		}
	}
}

// validateOAS3Refs validates all $ref values in an OAS 3.x document
func (v *Validator) validateOAS3Refs(doc *parser.OAS3Document, result *ValidationResult, baseURL string) {
	// Build the map of valid reference paths
	validRefs := v.oas3Refs(doc)

	// Validate refs in components
	if doc.Components != nil {
		// Validate schemas
		for name, schema := range doc.Components.Schemas {
			if schema != nil {
				v.validateSchemaRefs(schema, "components.schemas."+name, validRefs, result, baseURL)
			}
		}

		// Validate parameters
		for name, param := range doc.Components.Parameters {
			if param != nil {
				v.validateParameterRef(param, "components.parameters."+name, validRefs, result, baseURL)
			}
		}

		// Validate responses
		for name, response := range doc.Components.Responses {
			if response != nil {
				v.validateResponseRef(response, "components.responses."+name, validRefs, result, baseURL)
			}
		}

		// Validate request bodies
		for name, requestBody := range doc.Components.RequestBodies {
			if requestBody != nil {
				v.validateRequestBodyRef(requestBody, "components.requestBodies."+name, validRefs, result, baseURL)
			}
		}

		// Validate callbacks written as Reference Objects. The Callback Object
		// form holds path items rather than a $ref, and its contents are reached
		// through the schema traversal instead. See parser.Callback.
		for name, ref := range doc.Components.CallbackRefs {
			if ref != nil {
				v.validateRef(ref.Ref, "components.callbacks."+name, validRefs, result, baseURL)
			}
		}

		// Validate headers
		for name, header := range doc.Components.Headers {
			if header != nil {
				headerPath := "components.headers." + name
				if header.Ref != "" {
					v.validateRef(header.Ref, headerPath, validRefs, result, baseURL)
				}
				if header.Schema != nil {
					v.validateSchemaRefs(header.Schema, headerPath+".schema", validRefs, result, baseURL)
				}
			}
		}
	}

	// Validate refs in paths
	if doc.Paths != nil {
		for pathPattern, pathItem := range doc.Paths {
			if pathItem == nil {
				continue
			}

			pathPrefix := "paths." + pathPattern

			// Validate PathItem $ref
			if pathItem.Ref != "" {
				v.validateRef(pathItem.Ref, pathPrefix, validRefs, result, baseURL)
			}

			// Validate path-level parameters
			for i, param := range pathItem.Parameters {
				if param != nil {
					v.validateParameterRef(param, pathPrefix+".parameters["+strconv.Itoa(i)+"]", validRefs, result, baseURL)
				}
			}

			// Validate each operation
			v.validatePathItemOperationRefs(pathItem, pathPrefix, doc.OASVersion, validRefs, result, baseURL)
		}
	}

	// Validate refs in webhooks (OAS 3.1+)
	for webhookName, pathItem := range doc.Webhooks {
		if pathItem == nil {
			continue
		}

		pathPrefix := "webhooks." + webhookName

		// Validate PathItem $ref
		if pathItem.Ref != "" {
			v.validateRef(pathItem.Ref, pathPrefix, validRefs, result, baseURL)
		}

		// Validate webhook operations
		v.validatePathItemOperationRefs(pathItem, pathPrefix, doc.OASVersion, validRefs, result, baseURL)
	}
}

// validatePathItemOperationRefs validates $ref values within all operations of a PathItem.
// This is used by both paths and webhooks validation to avoid code duplication.
func (v *Validator) validatePathItemOperationRefs(pathItem *parser.PathItem, pathPrefix string, version parser.OASVersion, validRefs *refIndex, result *ValidationResult, baseURL string) {
	operations := parser.GetOperations(pathItem, version)
	for method, op := range operations {
		if op == nil {
			continue
		}

		opPath := pathPrefix + "." + parser.OperationPathSegment(pathItem, method, op)

		// Validate operation parameters
		for i, param := range op.Parameters {
			if param != nil {
				v.validateParameterRef(param, opPath+".parameters["+strconv.Itoa(i)+"]", validRefs, result, baseURL)
			}
		}

		// Validate request body
		if op.RequestBody != nil {
			v.validateRequestBodyRef(op.RequestBody, opPath+".requestBody", validRefs, result, baseURL)
		}

		// Validate callbacks written as Reference Objects
		for name, ref := range op.CallbackRefs {
			if ref != nil {
				v.validateRef(ref.Ref, opPath+".callbacks."+name, validRefs, result, baseURL)
			}
		}

		// Validate operation responses
		v.validateOperationResponses(op, opPath, validRefs, result, baseURL)
	}
}
