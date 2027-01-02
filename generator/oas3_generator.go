package generator

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/internal/serverurl"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// oas3CodeGenerator handles code generation for OAS 3.x documents
type oas3CodeGenerator struct {
	baseCodeGenerator
	doc *parser.OAS3Document
	// unions says which types are unions. collectSchemas fills it in.
	unions *unionTypes
}

func newOAS3CodeGenerator(g *Generator, doc *parser.OAS3Document, behindRef map[operationKey]bool, result *GenerateResult) *oas3CodeGenerator {
	cg := &oas3CodeGenerator{
		doc: doc,
	}
	cg.initBase(g, result)

	cg.operations = documentOperations(doc.Paths, oas3Version(doc.OASVersion), behindRef)

	// Analyze document for file splitting
	splitter := &FileSplitter{
		MaxLinesPerFile:      g.MaxLinesPerFile,
		MaxTypesPerFile:      g.MaxTypesPerFile,
		MaxOperationsPerFile: g.MaxOperationsPerFile,
		SplitByTag:           g.SplitByTag,
		SplitByPathPrefix:    g.SplitByPathPrefix,
	}
	cg.splitPlan = splitter.analyzeOAS3(doc, cg.operations, g.serverGroupFileNames())

	// Populate base fields for shared methods
	cg.paths = doc.Paths
	cg.schemesPath = "components.securitySchemes"
	cg.statusCodeDataBuilder = cg.buildStatusCodeData
	cg.binderOperationDataBuilder = cg.buildBinderOperationData

	return cg
}

// generateTypes generates type definitions from schemas
func (cg *oas3CodeGenerator) generateTypes() error {
	// Check if we should split into multiple files
	if cg.splitPlan != nil && cg.splitPlan.NeedsSplit {
		return cg.generateSplitTypes()
	}

	return cg.generateSingleTypes()
}

// generateSingleTypes generates all types in a single file (original behavior)
func (cg *oas3CodeGenerator) generateSingleTypes() error {
	// Build template data
	data := cg.buildTypesFileData()

	// Execute template
	formatted, err := executeTemplate("types.go.tmpl", data, cg.result.limit)
	if err != nil {
		cg.addIssue(fileNameTypes, fmt.Sprintf("failed to execute template: %v", err), SeverityWarning)
		return err
	}

	cg.result.Files = append(cg.result.Files, GeneratedFile{
		Name:    fileNameTypes,
		Content: formatted,
	})

	return nil
}

// generateSplitTypes generates types split across multiple files
func (cg *oas3CodeGenerator) generateSplitTypes() error {
	// Build type maps from split plan
	sharedTypes, groupTypes := buildTypeGroupMaps(cg.splitPlan)

	// Get all schemas (with deduplication)
	allSchemas := cg.collectSchemas()

	// Generate shared types file (types.go)
	if err := cg.generateTypesFile(fileNameTypes, "Shared types used across multiple operations", allSchemas, sharedTypes); err != nil {
		return err
	}

	// Generate per-group type files
	for _, group := range cg.splitPlan.Groups {
		if group.IsShared {
			continue
		}

		types := groupTypes[group.Name]
		if len(types) == 0 {
			continue
		}

		fileName := fmt.Sprintf("types_%s.go", group.Name)
		comment := fmt.Sprintf("%s types", group.DisplayName)
		if err := cg.generateTypesFile(fileName, comment, allSchemas, types); err != nil {
			cg.addIssue(fileName, fmt.Sprintf("failed to generate: %v", err), SeverityWarning)
		}
	}

	return nil
}

// generateTypesFile generates a types file with only the types of the schemas
// includeTypes names
func (cg *oas3CodeGenerator) generateTypesFile(fileName, comment string, allSchemas []schemaEntry, includeTypes map[string]bool) error {
	// Build filtered types list (pre-allocate with reasonable capacity)
	filteredSchemas := make([]schemaEntry, 0, len(includeTypes))
	for _, entry := range allSchemas {
		if includeTypes[entry.name] {
			filteredSchemas = append(filteredSchemas, entry)
		}
	}

	if len(filteredSchemas) == 0 {
		return nil // Skip empty files
	}

	// Build template data for filtered types
	data := cg.buildTypesFileDataForSchemas(filteredSchemas, comment)

	// Execute template
	formatted, err := executeTemplate("types.go.tmpl", data, cg.result.limit)
	if err != nil {
		cg.addIssue(fileName, fmt.Sprintf("failed to execute template: %v", err), SeverityWarning)
		return err
	}

	cg.result.Files = append(cg.result.Files, GeneratedFile{
		Name:    fileName,
		Content: formatted,
	})

	return nil
}

// buildTypesFileDataForSchemas builds template data for a specific set of schemas
func (cg *oas3CodeGenerator) buildTypesFileDataForSchemas(schemas []schemaEntry, comment string) *TypesFileData {
	data := &TypesFileData{}

	imports := make(map[string]bool)
	for _, entry := range schemas {
		if needsTimeImport(entry.schema) {
			imports["time"] = true
		}
	}

	// Build type definitions
	for _, entry := range schemas {
		typeDef := cg.buildTypeDefinition(entry.name, entry.schema)
		data.Types = append(data.Types, typeDef)
		cg.result.GeneratedTypes++
	}
	addJSONImports(data.Types, imports)

	data.Header = HeaderData{
		PackageName: cg.result.PackageName,
		Imports:     maputil.SortedKeys(imports),
		Comment:     comment,
	}

	return data
}

// schemaEntry holds a schema name and its definition
type schemaEntry struct {
	name   string
	schema *parser.Schema
}

// collectSchemas returns the schemas a type is generated for, in name order, and
// populates generatedTypes and schemaNames. Of the schemas that come to one Go
// type name, the first in that order is returned and each other one is reported,
// as is one returned whose type refers to itself through another.
func (cg *oas3CodeGenerator) collectSchemas() []schemaEntry {
	if cg.doc.Components == nil || cg.doc.Components.Schemas == nil {
		return nil
	}

	schemas := make([]schemaEntry, 0, len(cg.doc.Components.Schemas))
	var skipped []string
	for _, name := range maputil.SortedKeys(cg.doc.Components.Schemas) {
		schema := cg.doc.Components.Schemas[name]
		if schema == nil {
			continue
		}
		// Check for duplicate type names (e.g., "user_profile" and "UserProfile" both become "UserProfile")
		typeName := toTypeName(name)
		cg.schemaNames[pathutil.SchemaRef(name)] = typeName
		if cg.generatedTypes[typeName] {
			cg.addIssue(fmt.Sprintf("components.schemas.%s", name),
				fmt.Sprintf("duplicate type name %s - skipping", stringutil.Quoted(typeName)), SeverityWarning)
			skipped = append(skipped, name)
			continue
		}
		cg.generatedTypes[typeName] = true

		schemas = append(schemas, schemaEntry{name: name, schema: schema})
	}
	cg.reportSelfTypes(schemas, skipped, "components.schemas", pathutil.SchemaRef, false)
	cg.unions = cg.newUnionTypes(schemas)

	return schemas
}

// schemaToGoType converts a schema to a Go type string
func (cg *oas3CodeGenerator) schemaToGoType(schema *parser.Schema, required bool) string {
	// OAS 3.x handles nullable via schema.Nullable or type array with null
	isNullable := schema != nil && (schema.Nullable || schemautil.IsNullable(schema))
	return cg.schemaToGoTypeBase(schema, required, isNullable, cg.schemaToGoType)
}

// getArrayItemType extracts the Go type for array items, handling $ref properly
func (cg *oas3CodeGenerator) getArrayItemType(schema *parser.Schema) string {
	return cg.baseCodeGenerator.getArrayItemType(schema, cg.schemaToGoType)
}

// buildValidateTag builds a validate tag from schema constraints
func (cg *oas3CodeGenerator) buildValidateTag(schema *parser.Schema, required bool) string {
	if schema == nil {
		return ""
	}

	var parts []string

	if required {
		parts = append(parts, "required")
	}

	schemaType := getSchemaType(schema)

	// String constraints
	if schemaType == "string" {
		if schema.MinLength != nil && *schema.MinLength > 0 {
			parts = append(parts, fmt.Sprintf("min=%d", *schema.MinLength))
		}
		if schema.MaxLength != nil {
			parts = append(parts, fmt.Sprintf("max=%d", *schema.MaxLength))
		}
		if schema.Pattern != "" {
			// Note: complex patterns may need escaping
			parts = append(parts, "regexp")
		}
		if schema.Format == "email" {
			parts = append(parts, "email")
		}
		if schema.Format == "uri" || schema.Format == "url" {
			parts = append(parts, "url")
		}
	}

	// Numeric constraints
	if schemaType == "integer" || schemaType == "number" {
		if schema.Minimum != nil {
			isExclusive := false
			if schema.ExclusiveMinimum != nil {
				if b, ok := schema.ExclusiveMinimum.(bool); ok && b {
					isExclusive = true
				}
			}
			if isExclusive {
				parts = append(parts, fmt.Sprintf("gt=%v", *schema.Minimum))
			} else {
				parts = append(parts, fmt.Sprintf("gte=%v", *schema.Minimum))
			}
		}
		if schema.Maximum != nil {
			isExclusive := false
			if schema.ExclusiveMaximum != nil {
				if b, ok := schema.ExclusiveMaximum.(bool); ok && b {
					isExclusive = true
				}
			}
			if isExclusive {
				parts = append(parts, fmt.Sprintf("lt=%v", *schema.Maximum))
			} else {
				parts = append(parts, fmt.Sprintf("lte=%v", *schema.Maximum))
			}
		}
	}

	// Array constraints
	if schemaType == "array" {
		if schema.MinItems != nil && *schema.MinItems > 0 {
			parts = append(parts, fmt.Sprintf("min=%d", *schema.MinItems))
		}
		if schema.MaxItems != nil {
			parts = append(parts, fmt.Sprintf("max=%d", *schema.MaxItems))
		}
	}

	// Enum constraint
	if len(schema.Enum) > 0 {
		parts = append(parts, "oneof="+strings.Join(enumTexts(schema.Enum, cg.result.limit), " "))
	}

	return strings.Join(parts, ",")
}

// generateClient generates HTTP client code
func (cg *oas3CodeGenerator) generateClient() error {
	// Check if we should split into multiple files
	if cg.splitPlan != nil && cg.splitPlan.NeedsSplit {
		if err := cg.generateSplitClient(); err != nil {
			return err
		}
	} else if err := cg.generateSingleClient(); err != nil {
		return err
	}

	return cg.checkClientOperations()
}

// generateSingleClient generates all client code in a single file (original behavior)
func (cg *oas3CodeGenerator) generateSingleClient() error {
	var buf bytes.Buffer

	// Write header
	buf.WriteString("// Code generated by oastools. DO NOT EDIT.\n\n")
	fmt.Fprintf(&buf, "package %s\n\n", cg.result.PackageName)

	// Write imports
	buf.WriteString("import (\n")
	buf.WriteString("\t\"bytes\"\n")
	buf.WriteString("\t\"context\"\n")
	buf.WriteString("\t\"encoding/json\"\n")
	buf.WriteString("\t\"fmt\"\n")
	buf.WriteString("\t\"io\"\n")
	buf.WriteString("\t\"net/http\"\n")
	buf.WriteString("\t\"net/url\"\n")
	buf.WriteString("\t\"strings\"\n")
	writeQueryHelperImports(&buf)
	// time is always needed: writeClientBoilerplate emits a default HTTP timeout using time.Second.
	buf.WriteString("\t\"time\"\n")
	buf.WriteString(")\n\n")

	// Write client struct, types, constructor, and options using shared boilerplate
	writeClientBoilerplate(&buf, cg.doc.Info)

	// Generate methods for each operation
	for o := range cg.operations.named() {
		code, err := cg.generateClientMethod(o.methodName, o.path, o.method, o.op)
		if err != nil {
			cg.addIssue(o.location(), fmt.Sprintf("failed to generate client method: %v", err), SeverityWarning)
			cg.failedOperations++
			continue
		}
		buf.WriteString(code)
		cg.result.limit.hold(buf.Len())
		cg.result.GeneratedOperations++
	}

	// Write helper functions
	writeClientHelpers(&buf, cg.operations)

	// Format and append the file
	appendFormattedFile(cg.result, fileNameClient, &buf, cg.addIssue)

	return nil
}

// generateSplitClient generates client code split across multiple files
func (cg *oas3CodeGenerator) generateSplitClient() error {
	// Generate the base client.go (struct, constructor, options, helpers - no operations)
	if err := cg.generateBaseClient(); err != nil {
		return err
	}

	// Build a map of method name to path/method for quick lookup
	opToPathMethod := buildOperationMap(cg.operations)

	// Generate a client file for each group
	for _, group := range cg.splitPlan.Groups {
		if group.IsShared {
			continue // Skip shared types group
		}

		if err := cg.generateClientGroupFile(group, opToPathMethod); err != nil {
			cg.addIssue(fmt.Sprintf("client_%s.go", group.Name), fmt.Sprintf("failed to generate: %v", err), SeverityWarning)
		}
	}

	return nil
}

// generateBaseClient generates the base client.go with struct, constructor, and options (no operations)
func (cg *oas3CodeGenerator) generateBaseClient() error {
	return generateBaseClientShared(cg.result.PackageName, cg.doc.Info, cg.operations, cg.result, cg.addIssue)
}

// generateClientGroupFile generates a client_{group}.go file with operations for a specific group
//
//nolint:unparam // error return kept for API consistency with other generate methods
func (cg *oas3CodeGenerator) generateClientGroupFile(group FileGroup, opToPathMethod map[string]OperationMapping) error {
	var buf bytes.Buffer

	// Write header with comment about the group
	buf.WriteString("// Code generated by oastools. DO NOT EDIT.\n")
	fmt.Fprintf(&buf, "// This file contains %s operations.\n\n", oneLine(group.DisplayName))
	fmt.Fprintf(&buf, "package %s\n\n", cg.result.PackageName)

	// Determine needed imports based on operations
	needsTime := false
	needsBytes := false
	needsJSON := false
	needsURL := false

	for _, opID := range group.Operations {
		info, ok := opToPathMethod[opID]
		if !ok {
			continue
		}
		op := info.Op

		// Check if any parameters need time
		for _, param := range op.Parameters {
			if param != nil && param.Schema != nil {
				if param.Schema.Format == formatDateTime || param.Schema.Format == "date" {
					needsTime = true
				}
			}
		}

		// Request body means we need bytes and json
		if op.RequestBody != nil {
			needsBytes = true
			needsJSON = true
		}

		// Response parsing needs json
		if op.Responses != nil {
			needsJSON = true
		}

		// Query params need url
		for _, param := range op.Parameters {
			if param != nil && param.In == "query" {
				needsURL = true
			}
		}
	}

	// Write imports
	buf.WriteString("import (\n")
	if needsBytes {
		buf.WriteString("\t\"bytes\"\n")
	}
	buf.WriteString("\t\"context\"\n")
	if needsJSON {
		buf.WriteString("\t\"encoding/json\"\n")
	}
	buf.WriteString("\t\"fmt\"\n")
	buf.WriteString("\t\"io\"\n")
	buf.WriteString("\t\"net/http\"\n")
	if needsURL {
		buf.WriteString("\t\"net/url\"\n")
	}
	buf.WriteString("\t\"strings\"\n")
	if needsTime {
		buf.WriteString("\t\"time\"\n")
	}
	buf.WriteString(")\n\n")

	// Generate each operation in this group using shared helper
	cg.failedOperations += generateGroupClientMethods(&buf, group, opToPathMethod, cg.result, cg.addIssue, cg.generateClientMethod)

	// Format and append the file
	fileName := fmt.Sprintf("client_%s.go", group.Name)
	appendFormattedFile(cg.result, fileName, &buf, cg.addIssue)

	return nil
}

// generateClientMethod generates a client method for an operation
//
//nolint:unparam // error return kept for API consistency with interface requirements
func (cg *oas3CodeGenerator) generateClientMethod(methodName, path, method string, op *parser.Operation) (string, error) {
	var buf bytes.Buffer

	// Build parameter list
	var params []string
	params = append(params, "ctx context.Context")

	// Process all parameters in a single pass
	var pathParams []pathParam
	var queryParams []*parser.Parameter
	argNames := map[string]bool{}
	arguments := 0
	for _, param := range op.Parameters {
		if param == nil {
			continue
		}
		switch param.In {
		case parser.ParamInPath:
			goType := cg.paramToGoType(param)
			paramName := uniqueName(toParamName(param.Name), "Param", argNames, clientMethodNames())
			params = append(params, fmt.Sprintf("%s %s", paramName, goType))
			arguments += len(paramName) + len(goType)
			cg.result.limit.hold(arguments)
			pathParams = append(pathParams, pathParam{name: param.Name, varName: paramName})
		case parser.ParamInQuery:
			queryParams = append(queryParams, param)
		}
	}
	if len(queryParams) > 0 {
		params = append(params, "params *"+methodName+"Params")
	}

	// Request body
	hasBody := op.RequestBody != nil
	contentType := "application/json" // default
	if hasBody {
		bodyType := cg.getRequestBodyType(op.RequestBody)
		params = append(params, "body "+bodyType)
		contentType = cg.getRequestBodyContentType(op.RequestBody)
	}

	// Generate method using shared helpers
	responseType := cg.getResponseType(op)

	writeClientMethod(&buf, op, methodName, method, path, params, pathParams, queryParams,
		hasBody, contentType, responseType, cg.paramToGoType, cg.querySerial, cg.result.limit)

	return buf.String(), nil
}

// paramToGoType converts a parameter to its Go type
func (cg *oas3CodeGenerator) paramToGoType(param *parser.Parameter) string {
	if param.Schema != nil {
		goType := cg.schemaToGoType(param.Schema, param.Required)
		// A path segment is never absent, so a nullable one is not a pointer.
		if param.In == parser.ParamInPath {
			return strings.TrimPrefix(goType, "*")
		}
		return goType
	}
	// Fallback for OAS 2.0 style parameters
	return paramTypeToGoType(param.Type, param.Format)
}

// getRequestBodyType determines the Go type for a request body
func (cg *oas3CodeGenerator) getRequestBodyType(rb *parser.RequestBody) string {
	if rb == nil {
		return "any"
	}
	// Look for JSON content type
	for _, contentType := range schemautil.SortedContentTypes(rb.Content) {
		mediaType := rb.Content[contentType]
		if strings.Contains(contentType, "json") && mediaType != nil && mediaType.Schema != nil {
			return cg.schemaToGoType(mediaType.Schema, true)
		}
	}
	return "any"
}

// getRequestBodyContentType returns the primary content type for a request body
func (cg *oas3CodeGenerator) getRequestBodyContentType(rb *parser.RequestBody) string {
	if rb == nil || rb.Content == nil {
		return "application/json"
	}
	ordered := schemautil.SortedContentTypes(rb.Content)
	// Prefer JSON content types
	for _, contentType := range ordered {
		if strings.Contains(contentType, "json") {
			return contentType
		}
	}
	// Fall back to the first available content type
	if len(ordered) > 0 {
		return ordered[0]
	}
	return httputil.MediaTypeJSON
}

// findJSONSchemaType searches a content map for a JSON schema and returns its Go type.
// Returns the type string and true if found, or empty string and false if not found.
func (cg *oas3CodeGenerator) findJSONSchemaType(content map[string]*parser.MediaType) (string, bool) {
	for _, contentType := range schemautil.SortedContentTypes(content) {
		mediaType := content[contentType]
		if strings.Contains(contentType, "json") && mediaType != nil && mediaType.Schema != nil {
			goType := cg.schemaToGoType(mediaType.Schema, true)
			if !strings.HasPrefix(goType, "*") && !strings.HasPrefix(goType, "[]") && !strings.HasPrefix(goType, "map") {
				return "*" + goType, true
			}
			return goType, true
		}
	}
	return "", false
}

// getResponseType determines the Go type for the success response
func (cg *oas3CodeGenerator) getResponseType(op *parser.Operation) string {
	if op.Responses == nil {
		return httpResponseType
	}

	// Check for 200, 201, 2XX responses
	for _, code := range []string{"200", "201", "2XX"} {
		if resp := op.Responses.Codes[code]; resp != nil {
			if goType, found := cg.findJSONSchemaType(resp.Content); found {
				return goType
			}
		}
	}

	// Check default response
	if op.Responses.Default != nil {
		if goType, found := cg.findJSONSchemaType(op.Responses.Default.Content); found {
			return goType
		}
	}

	return httpResponseType
}

// generateServer generates server interface code
func (cg *oas3CodeGenerator) generateServer() error {
	// Check if we should split into multiple files
	if cg.splitPlan != nil && cg.splitPlan.NeedsSplit {
		return cg.generateSplitServer()
	}

	cg.generateSingleServer()
	return nil
}

// generateSingleServer generates all server code in a single file (original behavior)
func (cg *oas3CodeGenerator) generateSingleServer() {
	// Use shared function with request type callback for single-file mode
	generateBaseServerShared(&baseServerContext{
		operations:              cg.operations,
		packageName:             cg.result.PackageName,
		needsTime:               cg.operationsNeedTimeImport(),
		result:                  cg.result,
		addIssue:                cg.addIssue,
		generateMethodSignature: cg.generateServerMethodSignature,
		getResponseType:         cg.getResponseType,
		generateRequestTypes:    cg.writeRequestTypes,
		schemaTypes:             cg.generatedTypes,
	})
}

// writeRequestTypes generates request types for all operations.
// This is used as a callback for single-file server generation.
func (cg *oas3CodeGenerator) writeRequestTypes(buf *bytes.Buffer) {
	for o := range cg.operations.named() {
		buf.WriteString(cg.generateRequestType(o.methodName, o.op))
		cg.result.limit.hold(buf.Len())
	}
}

// generateSplitServer generates server code split across multiple files
func (cg *oas3CodeGenerator) generateSplitServer() error {
	return generateSplitServerShared(&splitServerContext{
		operations:          cg.operations,
		splitPlan:           cg.splitPlan,
		result:              cg.result,
		addIssue:            cg.addIssue,
		generateBaseServer:  cg.generateBaseServer,
		generateRequestType: cg.generateRequestType,
	})
}

// generateBaseServer generates the base server.go with interface and unimplemented struct.
func (cg *oas3CodeGenerator) generateBaseServer() {
	generateBaseServerShared(&baseServerContext{
		operations:              cg.operations,
		packageName:             cg.result.PackageName,
		needsTime:               cg.operationsNeedTimeImport(),
		schemaTypes:             cg.generatedTypes,
		result:                  cg.result,
		addIssue:                cg.addIssue,
		generateMethodSignature: cg.generateServerMethodSignature,
		getResponseType:         cg.getResponseType,
	})
}

// generateServerMethodSignature generates the interface method signature
func (cg *oas3CodeGenerator) generateServerMethodSignature(methodName string, op *parser.Operation) string {
	return buildServerMethodSignature(methodName, op, cg.getResponseType(op), cg.generatedTypes)
}

// generateRequestType generates a request struct for an operation
func (cg *oas3CodeGenerator) generateRequestType(methodName string, op *parser.Operation) string {
	var buf bytes.Buffer

	wrapperName := resolveWrapperName(methodName, cg.generatedTypes)

	fmt.Fprintf(&buf, "// %s contains the request data for %s.\n", wrapperName, methodName)
	fmt.Fprintf(&buf, "type %s struct {\n", wrapperName)

	// Categorize parameters in a single pass
	var pathParams, queryParams, headerParams, cookieParams []*parser.Parameter
	for _, param := range op.Parameters {
		if param == nil {
			continue
		}
		switch param.In {
		case parser.ParamInPath:
			pathParams = append(pathParams, param)
		case parser.ParamInQuery:
			queryParams = append(queryParams, param)
		case parser.ParamInHeader:
			headerParams = append(headerParams, param)
		case parser.ParamInCookie:
			cookieParams = append(cookieParams, param)
		}
	}

	fields := requestFieldNames(op)

	// paramToGoType already handles pointer for optional params
	for _, param := range slices.Concat(pathParams, queryParams, headerParams, cookieParams) {
		fmt.Fprintf(&buf, "\t%s %s\n", fields[param], cg.paramToGoType(param))
		cg.result.limit.hold(buf.Len())
	}

	// Request body
	if op.RequestBody != nil {
		bodyType := cg.getRequestBodyType(op.RequestBody)
		fmt.Fprintf(&buf, "\tBody %s\n", bodyType)
	}

	// HTTP request
	buf.WriteString("\tHTTPRequest *http.Request\n")

	buf.WriteString("}\n\n")

	return buf.String()
}

// httpMethods returns all HTTP methods in a consistent order
var httpMethods = []string{
	httputil.MethodGet,
	httputil.MethodPut,
	httputil.MethodPost,
	httputil.MethodDelete,
	httputil.MethodOptions,
	httputil.MethodHead,
	httputil.MethodPatch,
	httputil.MethodTrace,
	httputil.MethodQuery,
}

// operationsNeedTimeImport checks if any operation parameters or responses use time.Time
func (cg *oas3CodeGenerator) operationsNeedTimeImport() bool {
	for o := range cg.operations.named() {
		op := o.op

		// Check parameters
		for _, param := range op.Parameters {
			if param == nil || param.Schema == nil {
				continue
			}
			if needsTimeImport(param.Schema) {
				return true
			}
		}

		// Check request body
		if op.RequestBody != nil {
			for _, mediaType := range op.RequestBody.Content {
				if mediaType != nil && mediaType.Schema != nil && needsTimeImport(mediaType.Schema) {
					return true
				}
			}
		}

		// Check responses
		if op.Responses != nil {
			for _, resp := range op.Responses.Codes {
				if resp == nil {
					continue
				}
				for _, mediaType := range resp.Content {
					if mediaType != nil && mediaType.Schema != nil && needsTimeImport(mediaType.Schema) {
						return true
					}
				}
			}
			if op.Responses.Default != nil {
				for _, mediaType := range op.Responses.Default.Content {
					if mediaType != nil && mediaType.Schema != nil && needsTimeImport(mediaType.Schema) {
						return true
					}
				}
			}
		}
	}

	return false
}

// Helper constants
const clientHelpers = `
// APIError represents an API error response.
type APIError struct {
	StatusCode int
	Body       []byte
}

func (e *APIError) Error() string {
	return fmt.Sprintf("API error: status %d: %s", e.StatusCode, string(e.Body))
}
`

// requestPathHelpers are the declarations that fill the path of a request.
const requestPathHelpers = `
// requestPath fills each {name} of template from params, which holds the name
// and the value of each parameter in turn. A value is percent-encoded, so it
// stays within its place in the path. It is an error when a value is empty or
// values make a "." or ".." segment, since neither can be encoded.
func (c *Client) requestPath(template string, params ...any) (string, error) {
	var replacements []string
	for i := 0; i+1 < len(params); i += 2 {
		value := fmt.Sprint(params[i+1])
		if value == "" {
			return "", fmt.Errorf("path parameter %q is empty", params[i])
		}
		encoded := strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
		replacements = append(replacements, fmt.Sprintf("{%v}", params[i]), encoded)
	}
	path := strings.NewReplacer(replacements...).Replace(template)
	if countDotSegments(path) > countDotSegments(template) {
		return "", fmt.Errorf("path parameters make a dot segment: %q", path)
	}
	return path, nil
}

// countDotSegments counts the "." and ".." segments of path, up to its query or
// fragment.
func countDotSegments(path string) int {
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	n := 0
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			n++
		}
	}
	return n
}

// encodedBaseURL returns the base URL with its path percent-encoded. When a part
// of a path is not, net/url writes all of it anew from its decoded form, without
// the encoding of the values.
func (c *Client) encodedBaseURL() string {
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return c.BaseURL // the request reports the error
	}
	return u.String()
}
`

// generateSecurityHelpers generates security helper code based on configuration
func (cg *oas3CodeGenerator) generateSecurityHelpers() {
	var schemes map[string]*parser.SecurityScheme
	if cg.doc.Components != nil {
		schemes = cg.doc.Components.SecuritySchemes
	}
	generateAllSecurityHelpers(cg.g, schemes, fullSecurityCallbacks{
		generateSecurityHelpersFile: cg.generateSecurityHelpersFile,
		generateOAuth2Files:         cg.generateOAuth2Files,
		generateCredentials:         cg.generateCredentialsFile,
		generateSecurityEnforce:     cg.generateSecurityEnforceFile,
		generateOIDCDiscovery:       cg.generateOIDCDiscoveryFile,
		generateReadme:              cg.generateReadmeFile,
	})
}

// generateSecurityEnforceFile generates security enforcement code.
// If file splitting is enabled and needed, generates multiple files.
func (cg *oas3CodeGenerator) generateSecurityEnforceFile() {
	// Check if we should split
	if cg.splitPlan != nil && cg.splitPlan.NeedsSplit {
		cg.generateSplitSecurityEnforce()
		return
	}
	cg.generateSingleSecurityEnforce()
}

// generateSingleSecurityEnforce generates all security enforcement in a single file.
func (cg *oas3CodeGenerator) generateSingleSecurityEnforce() {
	opSecurity := operationSecurity(cg.operations, cg.doc.Security)
	generateSingleSecurityEnforceShared(cg.securityContext(), opSecurity, cg.doc.Security)
}

// generateSplitSecurityEnforce generates security enforcement split across multiple files.
func (cg *oas3CodeGenerator) generateSplitSecurityEnforce() {
	opSecurity := operationSecurity(cg.operations, cg.doc.Security)
	generateSplitSecurityEnforceShared(cg.securityContext(), opSecurity, cg.doc.Security)
}

// generateReadmeFile generates the README.md file
func (cg *oas3CodeGenerator) generateReadmeFile(schemes map[string]*parser.SecurityScheme) {
	g := NewReadmeGenerator()

	// Build version-specific security scheme summaries
	secSummaries := buildSecuritySchemeSummariesOAS3(schemes)

	// Build context using shared helper
	builder := &readmeContextBuilder{
		PackageName: cg.result.PackageName,
		OASVersion:  cg.doc.OpenAPI, // Use the OpenAPI version string field
		Config:      cg.g,
		SplitPlan:   cg.splitPlan,
		Files:       cg.result.Files,
		Info:        cg.doc.Info,
	}
	ctx := buildReadmeContextShared(builder, secSummaries)

	g.limit = cg.result.limit
	content := g.GenerateReadme(ctx)
	cg.result.limit.add(len(content))

	cg.result.Files = append(cg.result.Files, GeneratedFile{
		Name:    "README.md",
		Content: []byte(content),
	})
}

// getFileDescription returns a description for a generated file
func getFileDescription(name string) string {
	switch name {
	case fileNameTypes:
		return "Data types and models"
	case fileNameClient:
		return "HTTP client implementation"
	case fileNameServer:
		return "Server interface"
	case "security_helpers.go":
		return "Security authentication helpers"
	case "credentials.go":
		return "Credential management"
	case "security_enforce.go":
		return "Security enforcement and validation"
	case "oidc_discovery.go":
		return "OpenID Connect discovery client"
	default:
		if strings.HasPrefix(name, "oauth2_") {
			return "OAuth2 token flow management"
		}
		return "Generated code"
	}
}

// toFileName converts a name to a valid Go file name.
// It lowercases, replaces hyphens/spaces with underscores, and strips all
// characters outside the [a-z0-9_] allowlist to prevent path traversal.
func toFileName(name string) string {
	name = strings.ToLower(name)
	name = strings.ReplaceAll(name, "-", "_")
	name = strings.ReplaceAll(name, " ", "_")
	// Strip all characters except [a-z0-9_]
	var result strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			result.WriteRune(r)
		}
	}
	out := result.String()
	if out == "" {
		return "unnamed"
	}
	return out
}

// convertFlows converts parser.OAuthFlows to readme generator OAuthFlows
func convertFlows(flows *parser.OAuthFlows) *OAuthFlows {
	if flows == nil {
		return nil
	}

	result := &OAuthFlows{}

	if flows.Implicit != nil {
		result.Implicit = &OAuthFlow{
			AuthorizationURL: flows.Implicit.AuthorizationURL,
			Scopes:           flows.Implicit.Scopes,
		}
	}
	if flows.Password != nil {
		result.Password = &OAuthFlow{
			TokenURL: flows.Password.TokenURL,
			Scopes:   flows.Password.Scopes,
		}
	}
	if flows.ClientCredentials != nil {
		result.ClientCredentials = &OAuthFlow{
			TokenURL: flows.ClientCredentials.TokenURL,
			Scopes:   flows.ClientCredentials.Scopes,
		}
	}
	if flows.AuthorizationCode != nil {
		result.AuthorizationCode = &OAuthFlow{
			AuthorizationURL: flows.AuthorizationCode.AuthorizationURL,
			TokenURL:         flows.AuthorizationCode.TokenURL,
			RefreshURL:       flows.AuthorizationCode.RefreshURL,
			Scopes:           flows.AuthorizationCode.Scopes,
		}
	}

	return result
}

// buildBinderOperationData builds binding data for a single operation
func (cg *oas3CodeGenerator) buildBinderOperationData(methodName string, op *parser.Operation) BinderOperationData {
	opData := BinderOperationData{
		MethodName:  methodName,
		RequestType: resolveWrapperName(methodName, cg.generatedTypes),
	}

	fields := requestFieldNames(op)

	// Process parameters
	for _, param := range op.Parameters {
		if param == nil {
			continue
		}

		paramData := ParamBindData{
			Name:      param.Name,
			FieldName: fields[param],
			GoType:    cg.paramToGoType(param),
			Required:  param.Required,
			IsPointer: !param.Required && param.In != parser.ParamInPath,
		}

		// Determine schema type
		if param.Schema != nil {
			paramData.SchemaType = cg.getSchemaType(param.Schema)
		}
		cg.shapeParam(&paramData, param)

		switch param.In {
		case parser.ParamInPath:
			opData.PathParams = append(opData.PathParams, paramData)
		case parser.ParamInQuery:
			opData.QueryParams = append(opData.QueryParams, paramData)
		case parser.ParamInHeader:
			opData.HeaderParams = append(opData.HeaderParams, paramData)
		case parser.ParamInCookie:
			opData.CookieParams = append(opData.CookieParams, paramData)
		}
	}

	// Check for request body
	if op.RequestBody != nil {
		opData.HasBody = true
		if op.RequestBody.Content != nil {
			for _, contentType := range schemautil.SortedContentTypes(op.RequestBody.Content) {
				mediaType := op.RequestBody.Content[contentType]
				if mediaType != nil && mediaType.Schema != nil {
					opData.BodyType = cg.schemaToGoType(mediaType.Schema, true)
					break
				}
			}
		}
	}

	return opData
}

// getSchemaType returns the basic schema type string
func (cg *oas3CodeGenerator) getSchemaType(schema *parser.Schema) string {
	if schema == nil {
		return "string"
	}

	// Handle type as string or array
	switch t := schema.Type.(type) {
	case string:
		return t
	case []any:
		if len(t) > 0 {
			if s, ok := t[0].(string); ok {
				return s
			}
		}
	case []string:
		if len(t) > 0 {
			return t[0]
		}
	}

	return "string"
}

// buildStatusCodeData builds data for a single status code response
func (cg *oas3CodeGenerator) buildStatusCodeData(code string, resp *parser.Response) StatusCodeData {
	// Parse status code metadata using shared helper
	statusData := parseStatusCodeMetadata(code)
	statusData.Description = resp.Description

	// OAS 3.x: Determine body type from response content map
	if resp.Content != nil {
		for _, contentType := range schemautil.SortedContentTypes(resp.Content) {
			mediaType := resp.Content[contentType]
			if mediaType != nil && mediaType.Schema != nil {
				statusData.HasBody = true
				statusData.ContentType = contentType
				statusData.BodyType = cg.schemaToGoType(mediaType.Schema, true)
				break
			}
		}
	}

	return statusData
}

// generateServerRouter generates HTTP router code
func (cg *oas3CodeGenerator) generateServerRouter() error {
	if len(cg.paths) == 0 {
		return nil
	}
	return generateServerRouterShared(&serverRouterContext{
		operations:   cg.operations,
		basePaths:    func() *serverurl.BasePaths { return serverurl.OAS3BasePaths(cg.doc) },
		packageName:  cg.result.PackageName,
		serverRouter: cg.g.ServerRouter,
		hasResponses: cg.g.ServerResponses,
		schemaTypes:  cg.generatedTypes,
		result:       cg.result,
		addIssue:     cg.addIssue,
		paramToBindData: func(param *parser.Parameter) ParamBindData {
			data := ParamBindData{
				Name:     param.Name,
				GoType:   cg.paramToGoType(param),
				Required: param.Required,
			}
			if param.Schema != nil {
				data.SchemaType = cg.getSchemaType(param.Schema)
			}
			cg.shapeParam(&data, param)
			return data
		},
	})
}
