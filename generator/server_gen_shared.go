package generator

import (
	"bytes"
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/serverurl"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// ═══════════════════════════════════════════════════════════════════════════════
// Server Generation Helpers
// ═══════════════════════════════════════════════════════════════════════════════

// wrapperSuffixes is the ordered list of suffixes to try when naming server wrapper types.
var wrapperSuffixes = []string{"Request", "Input", "Req"}

// resolveWrapperName picks a wrapper type name that doesn't collide with schema types.
// It tries {methodName}Request, then Input, then Req, then numeric fallback.
func resolveWrapperName(methodName string, schemaTypes map[string]bool) string {
	for _, suffix := range wrapperSuffixes {
		candidate := methodName + suffix
		if !schemaTypes[candidate] {
			return candidate
		}
	}
	const maxAttempts = 1000
	for i := 2; i <= maxAttempts; i++ {
		candidate := fmt.Sprintf("%sRequest%d", methodName, i)
		if !schemaTypes[candidate] {
			return candidate
		}
	}
	// All candidates exhausted — practically unreachable.
	// Return a novel numeric suffix so generated code fails with a clear compile error
	// rather than silently reusing a known-colliding name.
	return fmt.Sprintf("%sRequest%d", methodName, maxAttempts+1)
}

// buildServerMethodSignature builds an interface method signature for an operation.
// This is 100% identical between OAS 2.0 and OAS 3.x.
func buildServerMethodSignature(methodName string, op *parser.Operation, responseType string, schemaTypes map[string]bool) string {
	var buf bytes.Buffer

	wrapperName := resolveWrapperName(methodName, schemaTypes)

	// Write comment - handle multiline descriptions properly
	if op.Summary != "" {
		buf.WriteString(formatMultilineComment(op.Summary, methodName, "\t"))
	} else if op.Description != "" {
		buf.WriteString(formatMultilineComment(op.Description, methodName, "\t"))
	}
	if op.Deprecated {
		buf.WriteString("\t// Deprecated: This operation is deprecated.\n")
	}

	fmt.Fprintf(&buf, "\t%s(ctx context.Context, req *%s) (%s, error)\n", methodName, wrapperName, responseType)

	return buf.String()
}

// clientMethodGenerator is a callback for generating a client method.
type clientMethodGenerator func(methodName, path, method string, op *parser.Operation) (string, error)

// generateGroupClientMethods generates client methods for all operations in a group.
// It returns the number of operations it reported as failed.
// This is 100% identical between OAS 2.0 and OAS 3.x.
func generateGroupClientMethods(
	buf *bytes.Buffer,
	group FileGroup,
	opToPathMethod map[string]OperationMapping,
	result *GenerateResult,
	addIssue issueAdder,
	generateMethod clientMethodGenerator,
) (failed int) {
	for _, opID := range group.Operations {
		info, ok := opToPathMethod[opID]
		if !ok {
			continue
		}

		code, err := generateMethod(opID, info.Path, info.Method, info.Op)
		if err != nil {
			addIssue(fmt.Sprintf("paths.%s.%s", info.Path, info.segment),
				fmt.Sprintf("failed to generate client method: %v", err), SeverityWarning)
			failed++
			continue
		}
		buf.WriteString(code)
		result.limit.hold(buf.Len())
		result.GeneratedOperations++
	}
	return failed
}

// writeNotImplementedError writes the ErrNotImplemented variable and NotImplementedError type.
// This is identical across OAS 2.0, OAS 3.x, and split-file generation.
func writeNotImplementedError(buf *bytes.Buffer) {
	buf.WriteString("// ErrNotImplemented is returned by UnimplementedServer methods.\n")
	buf.WriteString("var ErrNotImplemented = &NotImplementedError{}\n\n")
	buf.WriteString("// NotImplementedError indicates an operation is not implemented.\n")
	buf.WriteString("type NotImplementedError struct{}\n\n")
	buf.WriteString("func (e *NotImplementedError) Error() string { return \"not implemented\" }\n\n")
}

// generateServerMiddlewareShared generates the server middleware file.
// This is 100% identical between OAS 2.0 and OAS 3.x.
func generateServerMiddlewareShared(result *GenerateResult, addIssue issueAdder) error {
	data := ServerMiddlewareFileData{
		Header: HeaderData{
			PackageName: result.PackageName,
		},
	}

	formatted, err := executeTemplate("middleware.go.tmpl", data, result.limit)
	if err != nil {
		addIssue("server_middleware.go", fmt.Sprintf("failed to execute template: %v", err), SeverityWarning)
		return err
	}

	result.Files = append(result.Files, GeneratedFile{
		Name:    "server_middleware.go",
		Content: formatted,
	})
	return nil
}

// serverRouterContext holds the context for generating server router code.
type serverRouterContext struct {
	operations operationList
	// basePaths reads where the document says the paths are served. Only the chi
	// router asks.
	basePaths    func() *serverurl.BasePaths
	packageName  string
	serverRouter string
	// hasResponses reports that server_responses.go is generated too.
	hasResponses bool
	schemaTypes  map[string]bool
	result       *GenerateResult
	addIssue     issueAdder
	// paramToBindData converts a parameter to ParamBindData (version-specific)
	paramToBindData func(param *parser.Parameter) ParamBindData
}

// generateServerRouterShared generates HTTP router code.
// This is shared between OAS 2.0 and OAS 3.x generators.
func generateServerRouterShared(ctx *serverRouterContext) error {
	// Build router data
	data := ServerRouterFileData{
		Header: HeaderData{
			PackageName: ctx.packageName,
		},
		Operations:     make([]RouterOperationData, 0),
		DeclareWriters: !ctx.hasResponses,
	}
	// The stdlib router reads the base paths from the document it is given.
	chi := ctx.serverRouter == "chi"
	var basePaths *serverurl.BasePaths
	if chi {
		basePaths = ctx.basePaths()
		data.BasePaths = ctx.chiBasePaths("the document", basePaths.Root())
	}

	for o := range ctx.operations.named() {
		opData := RouterOperationData{
			Path:        o.path,
			Method:      strings.ToUpper(o.method),
			MethodName:  o.methodName,
			RequestType: resolveWrapperName(o.methodName, ctx.schemaTypes),
		}

		if chi {
			if bases, own := basePaths.Of(o.path, o.op); own {
				opData.OwnBasePaths = true
				opData.BasePaths = ctx.chiBasePaths(o.methodName, bases)
			} else {
				data.UsesBasePaths = true
			}
		}

		// Collect path parameters with type info for proper conversion in templates
		fields := requestFieldNames(o.op)
		for _, param := range o.op.Parameters {
			if param != nil && param.In == parser.ParamInPath {
				bind := ctx.paramToBindData(param)
				bind.FieldName = fields[param]
				opData.PathParams = append(opData.PathParams, bind)
				data.HasPathParams = true
			}
		}

		data.Operations = append(data.Operations, opData)
	}
	if chi {
		ctx.leaveOutSharedChiRoutes(&data, basePaths.All())
	}

	// Select template based on router type
	templateName := "router.go.tmpl"
	if chi {
		templateName = "router_chi.go.tmpl"
	}

	formatted, err := executeTemplate(templateName, data, ctx.result.limit)
	if err != nil {
		ctx.addIssue("server_router.go", fmt.Sprintf("failed to execute template: %v", err), SeverityWarning)
		return err
	}

	ctx.result.Files = append(ctx.result.Files, GeneratedFile{
		Name:    "server_router.go",
		Content: formatted,
	})
	return nil
}

// chiParameter is a parameter of a chi route, whose name is no part of what the
// route matches.
var chiParameter = regexp.MustCompile(`\{[^{}]*\}`)

// chiPattern is the beginning of a parameter that has a pattern.
var chiPattern = regexp.MustCompile(`\{[^{}]*:`)

// basePathsNest reports whether one base path begins, where a segment ends, with
// another: only then can a path under the one be a path under the other.
func basePathsNest(all []string) bool {
	if len(all) < 2 {
		return false
	}
	set := make(map[string]struct{}, len(all))
	for _, base := range all {
		set[base] = struct{}{}
	}
	for _, base := range all {
		for i := 0; i < len(base); i++ {
			if base[i] == '/' {
				if _, ok := set[base[:i]]; ok {
					return true
				}
			}
		}
	}
	return false
}

// routeSize is what a route takes to compare beside its text, about.
const routeSize = 96

// leaveOutSharedChiRoutes reports each method and route that two operations come
// to under the base paths of the document, as /pets under "/v1" and /v1/pets at
// the root do, and has NewChiRouter answer such a route with not found. Chi keeps
// one handler for a method and a route, so the operation registered last would
// take every request, where the stdlib router refuses one that names two paths.
// Under another base path both are served, and under the prefix of
// NewChiRouterAt too.
//
// Two paths that differ in the names of their parameters alone are one route
// under any prefix, which is not for this pass: such a pair under one base path
// is left as it is.
func (ctx *serverRouterContext) leaveOutSharedChiRoutes(data *ServerRouterFileData, all []string) {
	if !basePathsNest(all) {
		return
	}
	type route struct{ method, path string }
	type owners struct {
		first, second *RouterOperationData // in the order of the document
		count         int                  // of the operations that have the route
		base          string               // of the first
	}
	// text is the route as the first of its operations writes it.
	text := func(held owners) string { return held.base + held.first.Path }
	routes := make(map[route]owners)
	var shared []route
	// each calls visit with every route of an operation. A document with many
	// servers has a route for each of them in each operation, so each one made
	// is counted.
	each := func(op *RouterOperationData, visit func(base string, at route)) {
		bases := data.BasePaths
		if op.OwnBasePaths {
			bases = op.BasePaths
		}
		blank := op.Path
		// A ":" after a name begins a pattern, which is part of what a chi
		// route matches.
		if !chiPattern.MatchString(blank) {
			blank = chiParameter.ReplaceAllString(blank, "{}")
		}
		for _, base := range bases {
			ctx.result.limit.build(len(base) + len(blank))
			visit(base, route{op.Method, base + blank})
		}
	}
	for i := range data.Operations {
		op := &data.Operations[i]
		each(op, func(base string, at route) {
			held, ok := routes[at]
			switch {
			case !ok:
				ctx.result.limit.build(routeSize)
				routes[at] = owners{first: op, count: 1, base: base}
				return
			case held.second == nil && held.base != base:
				held.second = op
				shared = append(shared, at)
			}
			held.count++
			routes[at] = held
		})
	}
	if len(shared) == 0 {
		return
	}

	slices.SortFunc(shared, func(a, b route) int {
		return cmp.Or(strings.Compare(text(routes[a]), text(routes[b])), strings.Compare(a.method, b.method))
	})
	for _, at := range shared {
		held := routes[at]
		ctx.result.limit.build(len(at.method) + len(text(held)))
		data.SharedRoutes = append(data.SharedRoutes, SharedRouteData{Method: at.method, Route: text(held)})
		names := held.first.MethodName + " and " + held.second.MethodName
		if held.count > 2 {
			names = fmt.Sprintf("%s, %s and %d more", held.first.MethodName, held.second.MethodName, held.count-2)
		}
		ctx.addIssue("server_router.go", fmt.Sprintf("%s %s is the route of %s, and a chi router keeps one handler for a route: NewChiRouter answers it with not found",
			at.method, stringutil.QuotedPath(text(held)), names), SeverityWarning)
	}
	data.UsesBasePaths = false
	for i := range data.Operations {
		op := &data.Operations[i]
		kept, left := []string{}, false
		each(op, func(base string, at route) {
			if routes[at].second != nil {
				left = true
				return
			}
			kept = append(kept, base)
		})
		if left {
			op.OwnBasePaths, op.BasePaths = true, kept
		}
		data.UsesBasePaths = data.UsesBasePaths || !op.OwnBasePaths
	}
}

// chiBasePaths returns the base paths a chi route can hold. Chi reads "{", "}"
// and "*" in a route as its own syntax and has no way to write them as text.
func (ctx *serverRouterContext) chiBasePaths(owner string, bases []string) []string {
	size := 0
	for _, base := range bases {
		size += len(base) + len(`"", `)
	}
	ctx.result.limit.build(size)
	kept := make([]string, 0, len(bases))
	for _, base := range bases {
		if strings.ContainsAny(base, "{}*") {
			ctx.addIssue("server_router.go", fmt.Sprintf("base path %s of %s is not served: a chi route cannot hold the characters {, } and *", stringutil.QuotedPath(base), owner), SeverityWarning)
			continue
		}
		kept = append(kept, base)
	}
	return kept
}

// serverStubsContext holds the context for generating server stubs.
type serverStubsContext struct {
	operations  operationList
	packageName string
	schemaTypes map[string]bool
	result      *GenerateResult
	addIssue    issueAdder
	// getResponseType returns the Go type for the operation's response given the method name
	getResponseType func(methodName string) string
}

// generateServerStubsShared generates testable stub implementations.
// This is shared between OAS 2.0 and OAS 3.x generators.
func generateServerStubsShared(ctx *serverStubsContext) error {
	// Build stubs data
	data := ServerStubsFileData{
		Header: HeaderData{
			PackageName: ctx.packageName,
		},
		Operations: make([]StubOperationData, 0),
	}

	for o := range ctx.operations.named() {
		data.Operations = append(data.Operations, StubOperationData{
			MethodName:   o.methodName,
			RequestType:  resolveWrapperName(o.methodName, ctx.schemaTypes),
			ResponseType: ctx.getResponseType(o.methodName),
		})
	}

	formatted, err := executeTemplate("stubs.go.tmpl", data, ctx.result.limit)
	if err != nil {
		ctx.addIssue("server_stubs.go", fmt.Sprintf("failed to execute template: %v", err), SeverityWarning)
		return err
	}

	ctx.result.Files = append(ctx.result.Files, GeneratedFile{
		Name:    "server_stubs.go",
		Content: formatted,
	})
	return nil
}

// baseServerContext holds the context for generating base server code.
type baseServerContext struct {
	operations  operationList
	packageName string
	needsTime   bool // Whether the time import is needed
	schemaTypes map[string]bool
	result      *GenerateResult
	addIssue    issueAdder
	// generateMethodSignature generates a server method signature for the interface
	generateMethodSignature func(methodName string, op *parser.Operation) string
	// getResponseType returns the Go type for the operation's response
	getResponseType func(op *parser.Operation) string
	// generateRequestTypes is an optional callback to generate request types inline.
	// When set, it's called after the interface and before UnimplementedServer.
	// This is used for single-file mode. For split mode, leave nil.
	generateRequestTypes func(buf *bytes.Buffer)
}

// generateBaseServerShared generates the base server.go with interface and unimplemented server.
func generateBaseServerShared(ctx *baseServerContext) {
	var buf bytes.Buffer

	// Write header
	buf.WriteString("// Code generated by oastools. DO NOT EDIT.\n\n")
	fmt.Fprintf(&buf, "package %s\n\n", ctx.packageName)

	// Write imports - include net/http upfront to avoid expensive goimports scanning
	buf.WriteString("import (\n")
	buf.WriteString("\t\"context\"\n")
	buf.WriteString("\t\"net/http\"\n")
	if ctx.needsTime {
		buf.WriteString("\t\"time\"\n")
	}
	buf.WriteString(")\n\n")

	// Generate server interface (must be complete)
	buf.WriteString("// ServerInterface represents the server API.\n")
	buf.WriteString("type ServerInterface interface {\n")

	methods := 0
	for o := range ctx.operations.named() {
		methods++
		buf.WriteString(ctx.generateMethodSignature(o.methodName, o.op))
		ctx.result.limit.hold(buf.Len())
	}

	buf.WriteString("}\n\n")

	// The client, when there is one, counted the same operations.
	ctx.result.GeneratedOperations = max(ctx.result.GeneratedOperations, methods)

	// Generate request types if callback is provided (single-file mode)
	if ctx.generateRequestTypes != nil {
		ctx.generateRequestTypes(&buf)
	}

	// Write unimplemented server (must be complete)
	buf.WriteString("// UnimplementedServer provides default implementations that return errors.\n")
	buf.WriteString("type UnimplementedServer struct{}\n\n")

	for o := range ctx.operations.named() {
		responseType := ctx.getResponseType(o.op)
		wrapperName := resolveWrapperName(o.methodName, ctx.schemaTypes)

		fmt.Fprintf(&buf, "func (s *UnimplementedServer) %s(ctx context.Context, req *%s) (%s, error) {\n",
			o.methodName, wrapperName, responseType)
		fmt.Fprintf(&buf, "\treturn %s, ErrNotImplemented\n", zeroValue(responseType))
		buf.WriteString("}\n\n")
		ctx.result.limit.hold(buf.Len())
	}

	// Write error type
	writeNotImplementedError(&buf)

	// Format and append the file
	appendFormattedFile(ctx.result, fileNameServer, &buf, ctx.addIssue)
}

// ═══════════════════════════════════════════════════════════════════════════════
// Split Server Helpers
// ═══════════════════════════════════════════════════════════════════════════════

// splitServerContext holds context for generating split server files.
type splitServerContext struct {
	operations          operationList
	splitPlan           *SplitPlan
	result              *GenerateResult
	addIssue            issueAdder
	generateBaseServer  func()
	generateRequestType func(methodName string, op *parser.Operation) string
}

// generateSplitServerShared generates server code split across multiple files.
// This is shared between OAS 2.0 and OAS 3.x generators.
func generateSplitServerShared(ctx *splitServerContext) error {
	// Generate the base server.go (interface, unimplemented, error types)
	ctx.generateBaseServer()

	// Build a map of method name to path/method for quick lookup
	opToPathMethod := buildOperationMap(ctx.operations)

	// Generate a server file for each group (request types only)
	requestTypes := 0
	for _, group := range ctx.splitPlan.Groups {
		if group.IsShared {
			continue // Skip shared types group
		}

		requestTypes += generateServerGroupFileShared(&serverGroupContext{
			group:               group,
			opToPathMethod:      opToPathMethod,
			packageName:         ctx.result.PackageName,
			result:              ctx.result,
			addIssue:            ctx.addIssue,
			generateRequestType: ctx.generateRequestType,
		})
	}

	return checkOperationCount("server request type", requestTypes, count(ctx.operations.named()))
}

// serverGroupContext holds context for generating a single server group file.
type serverGroupContext struct {
	group               FileGroup
	opToPathMethod      map[string]OperationMapping
	packageName         string
	result              *GenerateResult
	addIssue            issueAdder
	generateRequestType func(methodName string, op *parser.Operation) string
}

// generateServerGroupFileShared generates a server_{group}.go file with request types.
// It returns the number of request types written.
// This is shared between OAS 2.0 and OAS 3.x generators.
func generateServerGroupFileShared(ctx *serverGroupContext) (requestTypes int) {
	var buf bytes.Buffer

	// Write header with comment about the group
	buf.WriteString("// Code generated by oastools. DO NOT EDIT.\n")
	fmt.Fprintf(&buf, "// This file contains %s server request types.\n\n", oneLine(ctx.group.DisplayName))
	fmt.Fprintf(&buf, "package %s\n\n", ctx.packageName)

	// Write minimal imports - formatAndFixImports will add/remove as needed
	buf.WriteString("import (\n")
	buf.WriteString("\t\"net/http\"\n")
	buf.WriteString(")\n\n")

	// Generate request types for each operation in this group
	for _, opID := range ctx.group.Operations {
		info, ok := ctx.opToPathMethod[opID]
		if !ok {
			continue
		}

		reqType := ctx.generateRequestType(opID, info.Op)
		if reqType != "" {
			buf.WriteString(reqType)
			ctx.result.limit.hold(buf.Len())
			requestTypes++
		}
	}

	// Format and append the file
	fileName := fmt.Sprintf("server_%s.go", ctx.group.Name)
	appendFormattedFile(ctx.result, fileName, &buf, ctx.addIssue)

	return requestTypes
}

// ═══════════════════════════════════════════════════════════════════════════════
// Client Generation Helpers
// ═══════════════════════════════════════════════════════════════════════════════

// generateBaseClientShared generates the base client.go with struct, constructor, and options.
// This is 100% identical between OAS 2.0 and OAS 3.x.
func generateBaseClientShared(packageName string, info *parser.Info, operations operationList, result *GenerateResult, addIssue issueAdder) error {
	var buf bytes.Buffer

	// Write header
	buf.WriteString("// Code generated by oastools. DO NOT EDIT.\n\n")
	fmt.Fprintf(&buf, "package %s\n\n", packageName)

	// Write imports (base client needs these imports for clientHelpers)
	buf.WriteString("import (\n")
	buf.WriteString("\t\"bytes\"\n")
	buf.WriteString("\t\"context\"\n")
	buf.WriteString("\t\"encoding/json\"\n")
	buf.WriteString("\t\"fmt\"\n")
	buf.WriteString("\t\"io\"\n")
	buf.WriteString("\t\"net/http\"\n")
	buf.WriteString("\t\"net/url\"\n")
	buf.WriteString("\t\"strings\"\n")
	buf.WriteString(")\n\n")

	// Write client struct, types, constructor, and options using shared boilerplate
	writeClientBoilerplate(&buf, info)

	// Write helper functions
	writeClientHelpers(&buf, operations)

	// Format and append the file
	appendFormattedFile(result, fileNameClient, &buf, addIssue)

	return nil
}
