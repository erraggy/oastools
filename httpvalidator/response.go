package httpvalidator

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// ValidateResponseData validates response data without requiring an *http.Response.
// This is useful for middleware scenarios where you've captured response parts
// but don't have an *http.Response object.
//
// Parameters:
//   - req: The original HTTP request (to determine the operation)
//   - statusCode: The HTTP status code of the response
//   - headers: Response headers
//   - body: Response body bytes (can be nil for bodyless responses)
//
// Example middleware usage:
//
//	result, err := v.ValidateResponseData(req, rec.Code, rec.Header(), rec.Body.Bytes())
func (v *Validator) ValidateResponseData(req *http.Request, statusCode int, headers http.Header, body []byte) (*ResponseValidationResult, error) {
	// Snapshot mutable fields so concurrent mutations cannot cause
	// inconsistent behavior within a single validation call.
	flags := validationFlags{
		strictMode:      v.StrictMode,
		includeWarnings: v.IncludeWarnings,
	}

	result := newResponseResult()
	result.errs, result.warns = v.keptIssues(), v.keptIssues()
	result.schemaWarnings = flags.includeWarnings
	defer result.finish()
	result.StatusCode = statusCode
	result.ContentType = headers.Get("Content-Type")

	// Find matching path and operation from the original request
	operation := v.findMatchedOperation(req, result)
	if operation == nil {
		return result, nil
	}

	// Validate response
	v.validateResponseParts(statusCode, headers, body, result.MatchedPath, operation, result, flags)

	return result, nil
}

// validateResponse validates an HTTP response against the operation spec.
func (v *Validator) validateResponse(resp *http.Response, matchedPath string, operation *parser.Operation, result *ResponseValidationResult, flags validationFlags) {
	// Read response body if present
	var body []byte
	if resp.Body != nil {
		maxSize := v.maxBodySizeOrDefault()
		var err error
		body, err = io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
		// Put back what was read, so the caller still receives the response.
		resp.Body = httputil.ReplayBody(resp.Body, body, err)
		if err != nil {
			result.addError(
				string(LocationResponse),
				fmt.Sprintf("failed to read response body: %s", truncateForError(err.Error(), maxErrorValueLen)),
				SeverityError,
			)
			return
		}

		if int64(len(body)) > maxSize {
			result.addError(string(LocationResponse),
				fmt.Sprintf("response body size %d bytes exceeds maximum %d bytes", len(body), maxSize),
				SeverityError)
			return
		}
	}

	v.validateResponseParts(resp.StatusCode, resp.Header, body, matchedPath, operation, result, flags)
}

// validateResponseParts is the shared implementation for response validation.
func (v *Validator) validateResponseParts(statusCode int, headers http.Header, body []byte, _ string, operation *parser.Operation, result *ResponseValidationResult, flags validationFlags) {
	// Find response definition for this status code
	responseDef := v.getResponseDefinition(operation, statusCode)
	if responseDef == nil {
		if flags.strictMode {
			result.addError(
				fmt.Sprintf("response.%d", statusCode),
				fmt.Sprintf("undocumented response status code: %d", statusCode),
				SeverityError,
			)
		} else if flags.includeWarnings {
			result.addWarning(
				fmt.Sprintf("response.%d", statusCode),
				fmt.Sprintf("response status code %d not documented", statusCode),
			)
		}
		return
	}

	// Validate response headers
	v.validateResponseHeaders(headers, responseDef, result)

	// Validate response body
	contentType := headers.Get("Content-Type")
	v.validateResponseBody(body, contentType, responseDef, result, flags)
}

// getResponseDefinition finds the response definition for a status code.
// It first tries exact match, then the class range (2XX, 4XX, 5XX), then default.
func (v *Validator) getResponseDefinition(operation *parser.Operation, statusCode int) *parser.Response {
	return v.resolveResponse(v.declaredResponse(operation, statusCode))
}

// declaredResponse returns the response as the operation writes it, which may
// be a $ref.
func (v *Validator) declaredResponse(operation *parser.Operation, statusCode int) *parser.Response {
	if operation.Responses == nil {
		return nil
	}

	responses := operation.Responses

	// 1. Try exact status code match in Codes map
	if responses.Codes != nil {
		statusStr := strconv.Itoa(statusCode)
		if resp, ok := responses.Codes[statusStr]; ok {
			return resp
		}

		// 2. Try the range for the status code's class. The specification allows
		// only the uppercase X and only 1XX to 5XX.
		if class := statusCode / 100; class >= 1 && class <= 5 {
			if resp, ok := responses.Codes[fmt.Sprintf("%dXX", class)]; ok {
				return resp
			}
		}
	}

	// 3. Try "default" response
	if responses.Default != nil {
		return responses.Default
	}

	return nil
}

// validateResponseHeaders validates response headers against the spec.
func (v *Validator) validateResponseHeaders(headers http.Header, responseDef *parser.Response, result *ResponseValidationResult) {
	if responseDef.Headers == nil {
		return
	}

	for headerName, headerDef := range responseDef.Headers {
		if httputil.IsIgnoredHeaderField(headerName) {
			continue // the specification says a response header named Content-Type SHALL be ignored
		}
		headerDef = v.resolveHeader(headerDef)
		if headerDef == nil {
			continue // written as null, it declares nothing to check
		}
		lines := headers.Values(headerName)

		if len(lines) == 0 {
			if headerDef.Required {
				result.addError(
					"response.header."+headerName,
					fmt.Sprintf("required response header %q is missing", stringutil.Quoted(headerName)),
					SeverityError,
				)
			}
			continue
		}

		// A header is read as a header parameter is: OAS 3.x gives it a schema,
		// OAS 2.0 declares the value inline.
		param := &parser.Parameter{
			Name:             headerName,
			In:               parser.ParamInHeader,
			Schema:           headerDef.Schema,
			Explode:          headerDef.Explode,
			Type:             headerDef.Type,
			Format:           headerDef.Format,
			Items:            headerDef.Items,
			CollectionFormat: headerDef.CollectionFormat,
			Enum:             headerDef.Enum,
			Maximum:          headerDef.Maximum,
			ExclusiveMaximum: headerDef.ExclusiveMaximum,
			Minimum:          headerDef.Minimum,
			ExclusiveMinimum: headerDef.ExclusiveMinimum,
			MaxLength:        headerDef.MaxLength,
			MinLength:        headerDef.MinLength,
			Pattern:          headerDef.Pattern,
			MaxItems:         headerDef.MaxItems,
			MinItems:         headerDef.MinItems,
			UniqueItems:      headerDef.UniqueItems,
			MultipleOf:       headerDef.MultipleOf,
		}
		schema := v.paramSchema(param)
		if schema == nil {
			continue
		}
		value := NewParamDeserializer().deserializeHeaderLines(lines, param)

		// Redacted, as request headers are: either may carry a credential.
		result.addSchemaErrors(v.sensitiveSchemaValidator, value, schema, "response.header."+headerName)
	}
}

// validateResponseBody validates the response body against the spec.
func (v *Validator) validateResponseBody(body []byte, contentType string, responseDef *parser.Response, result *ResponseValidationResult, flags validationFlags) {
	mediaType, err := httputil.ParseContentType(contentType)
	if errors.Is(err, httputil.ErrContentTypeTooLong) {
		result.addError(
			"response.body",
			fmt.Sprintf("invalid Content-Type header: %q", truncateForError(contentType, maxErrorValueLen)),
			SeverityError,
		)
		return
	}

	// Get schema for this response
	var schema *parser.Schema

	if v.parsed.IsOAS3() {
		// OAS 3.x: Get schema from content map
		if responseDef.Content != nil && contentType != "" {
			schema = v.getResponseSchema(responseDef, mediaType)
		}
	} else {
		// OAS 2.0: Schema is directly on response
		schema = responseDef.Schema
	}

	// If no schema defined, nothing to validate
	if schema == nil {
		return
	}

	// If body is empty but schema exists
	if len(body) == 0 {
		// Some schemas allow empty (e.g., nullable: true, or no required fields)
		// For now, just warn
		if flags.includeWarnings {
			result.addWarning("response.body", "response body is empty but schema is defined")
		}
		return
	}

	if err != nil {
		mediaType = contentType
	}

	// Validate based on media type
	switch {
	case strings.HasPrefix(mediaType, "application/json") || strings.HasSuffix(mediaType, "+json"):
		v.validateJSONResponseBody(body, schema, result)

	case strings.HasPrefix(mediaType, "text/"):
		// Text responses - validate as string if schema expects string
		if getSchemaType(schema) == "string" {
			result.addSchemaErrors(v.schemaValidator, string(body), schema, "response.body")
		}

	default:
		if flags.includeWarnings {
			result.addWarning("response.body", fmt.Sprintf("cannot validate content type: %q", truncateForError(mediaType, maxErrorValueLen)))
		}
	}
}

// getResponseSchema returns the schema for the given media type from a response.
func (v *Validator) getResponseSchema(responseDef *parser.Response, mediaType string) *parser.Schema {
	return contentSchema(responseDef.Content, mediaType)
}

// validateJSONResponseBody validates a JSON response body against a schema.
func (v *Validator) validateJSONResponseBody(body []byte, schema *parser.Schema, result *ResponseValidationResult) {
	var data any
	if err := json.Unmarshal(body, &data); err != nil {
		result.addError(
			"response.body",
			fmt.Sprintf("invalid JSON in response: %s", truncateForError(err.Error(), maxErrorValueLen)),
			SeverityError,
		)
		return
	}

	// Validate against schema
	result.addSchemaErrors(v.schemaValidator, data, schema, "response.body")
}
