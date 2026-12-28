// base_code_generator.go contains shared code generation logic for OAS 2.0 and 3.x

package generator

import (
	"fmt"
	"strings"

	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// baseCodeGenerator contains shared fields and methods for both OAS versions
type baseCodeGenerator struct {
	g              *Generator
	result         *GenerateResult
	schemaNames    map[string]string // maps schema references to generated type names
	refNames       map[string]string // maps every other reference seen to its type name
	generatedTypes map[string]bool   // tracks which type names have been generated
	splitPlan      *SplitPlan        // file splitting plan for large APIs

	// Version-agnostic document access (set in constructor)
	paths parser.Paths
	// schemesPath is the path of the security schemes in the document.
	schemesPath string

	// operations lists the document's operations.
	operations operationList
	// failedOperations counts the operations whose client method could not be
	// written, each reported in an issue.
	failedOperations int

	// Version-specific callbacks (set in constructor)
	statusCodeDataBuilder      func(string, *parser.Response) StatusCodeData
	binderOperationDataBuilder func(string, *parser.Operation) BinderOperationData
}

// initBase initializes the base code generator fields
func (b *baseCodeGenerator) initBase(g *Generator, result *GenerateResult) {
	b.g = g
	b.result = result
	b.schemaNames = make(map[string]string)
	b.refNames = make(map[string]string)
	b.generatedTypes = make(map[string]bool)
}

// securityContext returns a securityGenerationContext for shared security generation functions.
func (b *baseCodeGenerator) securityContext() *securityGenerationContext {
	return &securityGenerationContext{
		result:      b.result,
		splitPlan:   b.splitPlan,
		schemesPath: b.schemesPath,
		addIssue:    b.addIssue,
	}
}

// generateServerMiddleware generates validation middleware.
func (b *baseCodeGenerator) generateServerMiddleware() error {
	return generateServerMiddlewareShared(b.result, b.addIssue)
}

// generateCredentialsFile generates the credentials.go file.
func (b *baseCodeGenerator) generateCredentialsFile() {
	generateCredentialsFileShared(b.securityContext())
}

// generateSecurityHelpersFile generates the security_helpers.go file.
func (b *baseCodeGenerator) generateSecurityHelpersFile(schemes map[string]*parser.SecurityScheme) {
	generateSecurityHelpersFileShared(b.securityContext(), schemes)
}

// generateOAuth2Files generates OAuth2 flow files for each OAuth2 security scheme.
func (b *baseCodeGenerator) generateOAuth2Files(schemes map[string]*parser.SecurityScheme) {
	generateOAuth2FilesShared(b.securityContext(), schemes)
}

// generateOIDCDiscoveryFile generates the oidc_discovery.go file.
func (b *baseCodeGenerator) generateOIDCDiscoveryFile(schemes map[string]*parser.SecurityScheme) {
	generateOIDCDiscoveryFileShared(b.securityContext(), schemes)
}

// resolveRef resolves a $ref to a Go type name
func (b *baseCodeGenerator) resolveRef(ref string) string {
	if typeName, ok := b.schemaNames[ref]; ok {
		return typeName
	}
	// Thousands of schemas can hold one long reference, so its name is made once.
	typeName, ok := b.refNames[ref]
	if !ok {
		typeName = toTypeName(ref[strings.LastIndexByte(ref, '/')+1:])
		b.refNames[ref] = typeName
	}
	return typeName
}

// addIssue adds a generation issue
//
//nolint:unparam // severity parameter kept for API consistency and future extensibility
func (b *baseCodeGenerator) addIssue(path, message string, severity Severity) {
	b.result.limit.add(len(path) + len(message))
	issue := GenerateIssue{
		Path:     path,
		Message:  message,
		Severity: severity,
	}
	b.populateIssueLocation(&issue, path)
	b.result.Issues = append(b.result.Issues, issue)
}

// populateIssueLocation fills in Line/Column/File from the SourceMap if available.
func (b *baseCodeGenerator) populateIssueLocation(issue *GenerateIssue, path string) {
	if b.g.SourceMap == nil {
		return
	}

	loc := b.g.SourceMap.GetPath(path)
	if loc.IsKnown() {
		issue.Line = loc.Line
		issue.Column = loc.Column
		issue.File = loc.File
	}
}

// getAdditionalPropertiesType extracts the Go type for additionalProperties
func (b *baseCodeGenerator) getAdditionalPropertiesType(schema *parser.Schema, schemaToGoType func(*parser.Schema, bool) string) string {
	if schema.AdditionalProperties == nil {
		return "any"
	}

	switch addProps := schema.AdditionalProperties.(type) {
	case *parser.Schema:
		return schemaToGoType(addProps, true)
	case map[string]any:
		return schemaTypeFromMap(addProps)
	case bool:
		if addProps {
			return "any"
		}
	}
	return "any"
}

// getArrayItemType extracts the Go type for array items, handling $ref properly
func (b *baseCodeGenerator) getArrayItemType(schema *parser.Schema, schemaToGoType func(*parser.Schema, bool) string) string {
	if schema.Items == nil {
		return "any"
	}

	switch items := schema.Items.(type) {
	case *parser.Schema:
		if items.Ref != "" {
			return b.resolveRef(items.Ref)
		}
		return schemaToGoType(items, true)
	case map[string]any:
		if ref, ok := items["$ref"].(string); ok {
			return b.resolveRef(ref)
		}
		return schemaTypeFromMap(items)
	}
	return "any"
}

// schemaToGoTypeBase is the shared logic for converting a schema to a Go type.
// isNullable is provided by the caller since OAS3 has additional nullable checks.
func (b *baseCodeGenerator) schemaToGoTypeBase(schema *parser.Schema, required bool, isNullable bool, schemaToGoType func(*parser.Schema, bool) string) string {
	if schema == nil {
		return "any"
	}

	// Handle $ref
	if schema.Ref != "" {
		refType := b.resolveRef(schema.Ref)
		if !required && b.g.UsePointers {
			return "*" + refType
		}
		return refType
	}

	schemaType := getSchemaType(schema)
	var goType string

	switch schemaType {
	case "string":
		goType = stringFormatToGoType(schema.Format)
	case "integer":
		goType = integerFormatToGoType(schema.Format)
	case "number":
		goType = numberFormatToGoType(schema.Format)
	case "boolean":
		goType = goTypeBool
	case "array":
		goType = "[]" + b.getArrayItemType(schema, schemaToGoType)
	case "object":
		if schema.Properties == nil && schema.AdditionalProperties != nil {
			// Map type
			goType = "map[string]" + b.getAdditionalPropertiesType(schema, schemaToGoType)
		} else {
			goType = "map[string]any"
		}
	default:
		goType = "any"
	}

	// Handle optional fields with pointers
	if !required && b.g.UsePointers && !strings.HasPrefix(goType, "[]") && !strings.HasPrefix(goType, "map") {
		return "*" + goType
	}

	// Handle nullable with pointers (OAS 3.x)
	if isNullable && b.g.UsePointers && !strings.HasPrefix(goType, "[]") && !strings.HasPrefix(goType, "map") && !strings.HasPrefix(goType, "*") {
		return "*" + goType
	}

	return goType
}

// buildStatusCodes builds status code data for an operation's responses, and
// reports each key it generates no method for. opPath locates the operation.
func (b *baseCodeGenerator) buildStatusCodes(op *parser.Operation, opPath string) []StatusCodeData {
	codes, skipped := buildStatusCodesShared(op, func(code string, resp *parser.Response) StatusCodeData {
		data := b.statusCodeDataBuilder(code, resp)
		b.result.limit.build(len(data.BodyType) + len(data.Description))
		return data
	})
	for _, code := range skipped {
		b.addIssue(opPath+".responses", fmt.Sprintf("response key %q is not a status code, a range such as 2XX, or default: no response method generated", stringutil.Quoted(code)), SeverityWarning)
	}
	return codes
}

// generateServerResponses generates typed response helpers for each operation.
func (b *baseCodeGenerator) generateServerResponses() error {
	if len(b.paths) == 0 {
		return nil
	}

	// Build template data
	data := ServerResponsesFileData{
		Header: HeaderData{
			PackageName: b.result.PackageName,
		},
		Operations: make([]ResponseOperationData, 0),
	}

	for o := range b.operations.named() {
		data.Operations = append(data.Operations, ResponseOperationData{
			MethodName:   o.methodName,
			ResponseType: o.methodName + "Response",
			StatusCodes:  b.buildStatusCodes(o.op, o.location()),
		})
	}

	// Execute template
	formatted, err := executeTemplate("responses.go.tmpl", data, b.result.limit)
	if err != nil {
		b.addIssue("server_responses.go", fmt.Sprintf("failed to execute template: %v", err), SeverityWarning)
		return err
	}

	b.result.Files = append(b.result.Files, GeneratedFile{
		Name:    "server_responses.go",
		Content: formatted,
	})

	return nil
}

// generateServerParamValues generates the conversion of parameter values to
// request field types, which the binder and the router share.
func (b *baseCodeGenerator) generateServerParamValues() error {
	if len(b.paths) == 0 {
		return nil
	}
	// No operation group file can be named this: those start server_, client_,
	// types_ or security_enforce_.
	const name = "param_values.go"
	formatted, err := executeTemplate("param_values.go.tmpl", ServerParamValuesFileData{
		Header: HeaderData{PackageName: b.result.PackageName},
	}, b.result.limit)
	if err != nil {
		b.addIssue(name, fmt.Sprintf("failed to execute template: %v", err), SeverityWarning)
		return err
	}
	b.result.Files = append(b.result.Files, GeneratedFile{Name: name, Content: formatted})
	return nil
}

// generateServerBinder generates parameter binding helpers.
func (b *baseCodeGenerator) generateServerBinder() error {
	if len(b.paths) == 0 {
		return nil
	}

	// Build template data
	data := ServerBinderFileData{
		Header: HeaderData{
			PackageName: b.result.PackageName,
		},
		Operations: make([]BinderOperationData, 0),
	}

	for o := range b.operations.named() {
		data.Operations = append(data.Operations, b.binderOperationDataBuilder(o.methodName, o.op))
	}

	// Execute template
	formatted, err := executeTemplate("binder.go.tmpl", data, b.result.limit)
	if err != nil {
		b.addIssue("server_binder.go", fmt.Sprintf("failed to execute template: %v", err), SeverityWarning)
		return err
	}

	b.result.Files = append(b.result.Files, GeneratedFile{
		Name:    "server_binder.go",
		Content: formatted,
	})

	return nil
}

// generateServerStubs generates testable stub implementations.
func (b *baseCodeGenerator) generateServerStubs() error {
	if len(b.paths) == 0 {
		return nil
	}
	return generateServerStubsShared(&serverStubsContext{
		operations:  b.operations,
		packageName: b.result.PackageName,
		schemaTypes: b.generatedTypes,
		result:      b.result,
		addIssue:    b.addIssue,
		getResponseType: func(methodName string) string {
			if !b.g.ServerResponses {
				return "any"
			}
			return "*" + methodName + "Response"
		},
	})
}
