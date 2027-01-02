package generator

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/erraggy/oastools/parser"
)

// ═══════════════════════════════════════════════════════════════════════════════
// Shared Client Code Generation Helpers
// ═══════════════════════════════════════════════════════════════════════════════

// pathParam represents a path parameter with its original name and Go variable name.
type pathParam struct {
	name    string // Original parameter name from spec (e.g., "user_id")
	varName string // Go variable name (e.g., "userId")
}

// writeMethodDoc writes the documentation comment for a client method.
func writeMethodDoc(buf *bytes.Buffer, op *parser.Operation, methodName, method, path, responseType string) {
	if op.Summary != "" {
		buf.WriteString(formatMultilineComment(op.Summary, methodName, ""))
	} else if op.Description != "" {
		buf.WriteString(formatMultilineComment(op.Description, methodName, ""))
	} else {
		fmt.Fprintf(buf, "// %s calls %s %s\n", methodName, strings.ToUpper(method), oneLine(path))
	}
	if responseType == httpResponseType {
		buf.WriteString("//\n// The caller closes the body of the returned response.\n")
	}
	if op.Deprecated {
		buf.WriteString("// Deprecated: This operation is deprecated.\n")
	}
}

// writeMethodSignature writes the method signature line.
func writeMethodSignature(buf *bytes.Buffer, methodName string, params []string, responseType string) {
	fmt.Fprintf(buf, "func (c *Client) %s(%s) (%s, error) {\n", methodName, strings.Join(params, ", "), responseType)
}

// writeURLBuilding writes the URL path construction code. The path and the
// parameter names come from the spec, so each is written as a quoted Go literal.
// It returns the expression for the base URL that goes before the path.
func writeURLBuilding(buf *bytes.Buffer, path string, pathParams []pathParam, responseType string) string {
	template, args := pathTemplate(path, pathParams)
	if len(args) == 0 {
		fmt.Fprintf(buf, "\tpath := %q\n", path)
		return "c.BaseURL"
	}
	fmt.Fprintf(buf, "\tpath, err := c.requestPath(%q", template)
	for _, arg := range args {
		fmt.Fprintf(buf, ", %q, %s", arg.name, arg.varName)
	}
	buf.WriteString(")\n")
	buf.WriteString("\tif err != nil {\n")
	fmt.Fprintf(buf, "\t\treturn %s, err\n", zeroValue(responseType))
	buf.WriteString("\t}\n")
	return "c.encodedBaseURL()"
}

// writeClientHelpers writes the declarations the client methods use beside the
// client itself. Those for a path with parameters are left out when no method
// has one.
func writeClientHelpers(buf *bytes.Buffer, operations operationList) {
	buf.WriteString(clientHelpers)
	if operations.fillPaths() {
		buf.WriteString(requestPathHelpers)
	}
}

// pathTemplate returns an OpenAPI path as the generated requestPath takes it,
// and the declared path parameters whose {name} it holds, each once and in the
// order declared, which decides between two names that match at one place. The
// text around them is percent-encoded where a URL cannot hold it as written:
// net/url would otherwise write the whole path anew from its decoded form,
// without the encoding of the values.
func pathTemplate(path string, params []pathParam) (template string, args []pathParam) {
	// Match each placeholder as a declared "{name}" token at the current
	// position. Searching ahead for a closing brace instead would rescan the
	// rest of the path at every "{", which is quadratic in a path the spec
	// controls.
	tokens := make([]string, len(params))
	for i, pp := range params {
		tokens[i] = "{" + pp.name + "}"
	}
	used := make([]bool, len(params))
	var b strings.Builder
	for i := 0; i < len(path); {
		if path[i] == '{' {
			matched := false
			for k, token := range tokens {
				if strings.HasPrefix(path[i:], token) {
					b.WriteString(token)
					i += len(token)
					used[k] = true
					matched = true
					break
				}
			}
			if matched {
				continue
			}
		}
		if isURLText(path, i) {
			b.WriteByte(path[i])
		} else {
			// Not fmt: a path the spec controls can hold millions of these.
			b.WriteByte('%')
			b.WriteByte(upperHex[path[i]>>4])
			b.WriteByte(upperHex[path[i]&15])
		}
		i++
	}
	for k, pp := range params {
		if used[k] {
			args = append(args, pp)
		}
	}
	return b.String(), args
}

// upperHex holds the digits of a percent-encoded byte.
const upperHex = "0123456789ABCDEF"

// isURLText reports whether a URL's path, query or fragment can hold the byte
// of s at i as written: one of RFC 3986's unreserved and reserved characters, or
// a percent sign that begins an escape. A percent sign alone would make one of
// the value after it.
func isURLText(s string, i int) bool {
	c := s[i]
	if c == '%' {
		return i+2 < len(s) && isHexDigit(s[i+1]) && isHexDigit(s[i+2])
	}
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' ||
		strings.IndexByte("-._~:/?#[]@!$&'()*+,;=", c) >= 0
}

func isHexDigit(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

// queryFieldType is the type of a query parameter's field in the params struct:
// a pointer when the parameter may be left out, and never a pointer to one.
func queryFieldType(param *parser.Parameter, goType string) string {
	if !param.Required && !strings.HasPrefix(goType, "*") {
		return "*" + goType
	}
	return goType
}

// writeQueryStringBuilding writes the query string construction code. A pointer
// is sent as what it points to, and not at all when it is nil.
func writeQueryStringBuilding(buf *bytes.Buffer, queryParams []*parser.Parameter, fields map[*parser.Parameter]string, paramToGoType func(*parser.Parameter) string, limit *outputLimit) {
	if len(queryParams) == 0 {
		return
	}
	buf.WriteString("\tquery := make(url.Values)\n")
	buf.WriteString("\tif params != nil {\n")
	types := 0
	for _, param := range queryParams {
		paramName := fields[param]
		goType := queryFieldType(param, paramToGoType(param))
		// writeParamsStruct, which has no limit of its own, writes each of
		// these types.
		types += len(goType)
		limit.hold(buf.Len() + types)
		if strings.HasPrefix(goType, "*") {
			fmt.Fprintf(buf, "\t\tif params.%s != nil {\n", paramName)
			fmt.Fprintf(buf, "\t\t\tquery.Set(%q, fmt.Sprintf(\"%%v\", *params.%s))\n", param.Name, paramName)
			buf.WriteString("\t\t}\n")
		} else {
			fmt.Fprintf(buf, "\t\tquery.Set(%q, fmt.Sprintf(\"%%v\", params.%s))\n", param.Name, paramName)
		}
	}
	buf.WriteString("\t}\n")
	buf.WriteString("\tif len(query) > 0 {\n")
	buf.WriteString("\t\tpath += \"?\" + query.Encode()\n")
	buf.WriteString("\t}\n")
}

// writeRequestCreation writes the HTTP request creation code.
// baseURL is the expression the path follows.
func writeRequestCreation(buf *bytes.Buffer, hasBody bool, method, baseURL, responseType string) {
	if hasBody {
		buf.WriteString("\tbodyData, err := json.Marshal(body)\n")
		buf.WriteString("\tif err != nil {\n")
		fmt.Fprintf(buf, "\t\treturn %s, fmt.Errorf(\"marshal request body: %%w\", err)\n", zeroValue(responseType))
		buf.WriteString("\t}\n")
		fmt.Fprintf(buf, "\treq, err := http.NewRequestWithContext(ctx, %q, %s+path, bytes.NewReader(bodyData))\n", strings.ToUpper(method), baseURL)
	} else {
		fmt.Fprintf(buf, "\treq, err := http.NewRequestWithContext(ctx, %q, %s+path, nil)\n", strings.ToUpper(method), baseURL)
	}
	buf.WriteString("\tif err != nil {\n")
	fmt.Fprintf(buf, "\t\treturn %s, fmt.Errorf(\"create request: %%w\", err)\n", zeroValue(responseType))
	buf.WriteString("\t}\n")
}

// writeRequestHeaders writes the header setting code.
func writeRequestHeaders(buf *bytes.Buffer, hasBody bool, contentType string) {
	if hasBody {
		fmt.Fprintf(buf, "\treq.Header.Set(\"Content-Type\", %q)\n", contentType)
	}
	buf.WriteString("\treq.Header.Set(\"Accept\", \"application/json\")\n")
	buf.WriteString("\tif c.UserAgent != \"\" {\n")
	buf.WriteString("\t\treq.Header.Set(\"User-Agent\", c.UserAgent)\n")
	buf.WriteString("\t}\n")
}

// writeRequestEditors writes the request editor application code.
func writeRequestEditors(buf *bytes.Buffer, responseType string) {
	buf.WriteString("\tfor _, editor := range c.RequestEditors {\n")
	buf.WriteString("\t\tif err := editor(ctx, req); err != nil {\n")
	fmt.Fprintf(buf, "\t\t\treturn %s, fmt.Errorf(\"request editor: %%w\", err)\n", zeroValue(responseType))
	buf.WriteString("\t\t}\n")
	buf.WriteString("\t}\n")
}

// writeRequestExecution writes the request execution and error handling code. A
// response the method returns is left open for its caller to read.
func writeRequestExecution(buf *bytes.Buffer, responseType string) {
	buf.WriteString("\tresp, err := c.HTTPClient.Do(req)\n")
	buf.WriteString("\tif err != nil {\n")
	fmt.Fprintf(buf, "\t\treturn %s, fmt.Errorf(\"execute request: %%w\", err)\n", zeroValue(responseType))
	buf.WriteString("\t}\n")
	if responseType != httpResponseType {
		buf.WriteString("\tdefer resp.Body.Close()\n")
	}
}

// writeErrorResponseHandling writes the error response handling code.
func writeErrorResponseHandling(buf *bytes.Buffer, responseType string) {
	buf.WriteString("\tif resp.StatusCode >= 400 {\n")
	if responseType == httpResponseType {
		buf.WriteString("\t\tdefer resp.Body.Close()\n")
	}
	buf.WriteString("\t\t// Keep at most 1 MiB of the error body: a hostile server can send far more.\n")
	buf.WriteString("\t\tbody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))\n")
	fmt.Fprintf(buf, "\t\treturn %s, &APIError{StatusCode: resp.StatusCode, Body: body}\n", zeroValue(responseType))
	buf.WriteString("\t}\n")
}

// writeResponseParsing writes the response body parsing code.
func writeResponseParsing(buf *bytes.Buffer, responseType string) {
	if responseType != "" && responseType != httpResponseType {
		if strings.HasPrefix(responseType, "*") {
			fmt.Fprintf(buf, "\tvar result %s\n", responseType[1:])
			buf.WriteString("\tif err := json.NewDecoder(resp.Body).Decode(&result); err != nil {\n")
			fmt.Fprintf(buf, "\t\treturn %s, fmt.Errorf(\"decode response: %%w\", err)\n", zeroValue(responseType))
			buf.WriteString("\t}\n")
			buf.WriteString("\treturn &result, nil\n")
		} else {
			fmt.Fprintf(buf, "\tvar result %s\n", responseType)
			buf.WriteString("\tif err := json.NewDecoder(resp.Body).Decode(&result); err != nil {\n")
			fmt.Fprintf(buf, "\t\treturn %s, fmt.Errorf(\"decode response: %%w\", err)\n", zeroValue(responseType))
			buf.WriteString("\t}\n")
			buf.WriteString("\treturn result, nil\n")
		}
	} else {
		buf.WriteString("\treturn resp, nil\n")
	}
	buf.WriteString("}\n\n")
}

// writeParamsStruct writes the query parameters struct definition.
// paramToGoType is a callback to get the Go type for a parameter (version-specific).
func writeParamsStruct(buf *bytes.Buffer, methodName string, queryParams []*parser.Parameter, fields map[*parser.Parameter]string, paramToGoType func(*parser.Parameter) string) {
	if len(queryParams) == 0 {
		return
	}
	fmt.Fprintf(buf, "// %sParams contains query parameters for %s.\n", methodName, methodName)
	fmt.Fprintf(buf, "type %sParams struct {\n", methodName)
	for _, param := range queryParams {
		goType := queryFieldType(param, paramToGoType(param))
		fieldName := fields[param]
		if param.Description != "" {
			fmt.Fprintf(buf, "\t// %s\n", cleanDescription(param.Description))
		}
		if !param.Required {
			fmt.Fprintf(buf, "\t%s %s %s\n", fieldName, goType, tagLiteral(fmt.Sprintf("json:%q", param.Name+",omitempty")))
		} else {
			fmt.Fprintf(buf, "\t%s %s %s\n", fieldName, goType, tagLiteral(fmt.Sprintf("json:%q", param.Name)))
		}
	}
	buf.WriteString("}\n\n")
}

// writeClientMethod writes all the shared client method code.
// This is identical between OAS 2.0 and OAS 3.x generators.
func writeClientMethod(buf *bytes.Buffer, op *parser.Operation, methodName, method, path string,
	params []string, pathParams []pathParam, queryParams []*parser.Parameter,
	hasBody bool, contentType, responseType string, paramToGoType func(*parser.Parameter) string, limit *outputLimit) {
	writeMethodDoc(buf, op, methodName, method, path, responseType)
	writeMethodSignature(buf, methodName, params, responseType)
	baseURL := writeURLBuilding(buf, path, pathParams, responseType)
	fields := paramFieldNames(queryParams, map[string]bool{})
	writeQueryStringBuilding(buf, queryParams, fields, paramToGoType, limit)
	writeRequestCreation(buf, hasBody, method, baseURL, responseType)
	writeRequestHeaders(buf, hasBody, contentType)
	writeRequestEditors(buf, responseType)
	writeRequestExecution(buf, responseType)
	writeErrorResponseHandling(buf, responseType)
	writeResponseParsing(buf, responseType)
	writeParamsStruct(buf, methodName, queryParams, fields, paramToGoType)
}
