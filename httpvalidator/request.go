package httpvalidator

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// validatePathParams validates extracted path parameters against the spec.
func (v *Validator) validatePathParams(pathParams map[string]string, pathTemplate string, operation *parser.Operation, result *RequestValidationResult) {
	paramDefs := v.getParametersByLocation(pathTemplate, operation, parser.ParamInPath)
	deserializer := NewParamDeserializer()

	// Build a map of defined parameters
	defined := make(map[string]*parser.Parameter)
	for _, param := range paramDefs {
		defined[param.Name] = param
	}

	// Check each extracted path parameter
	for name, rawValue := range pathParams {
		param, ok := defined[name]
		if !ok {
			// This shouldn't happen if spec and path matcher are in sync
			result.addWarning(
				fmt.Sprintf("path.%s", name),
				fmt.Sprintf("path parameter %q not defined in specification", name),
			)
			result.PathParams[name] = rawValue
			continue
		}

		// Deserialize according to style
		value := deserializer.DeserializePathParam(rawValue, param)
		result.PathParams[name] = value

		// Validate against schema
		if param.Schema != nil {
			errors := v.schemaValidator.Validate(value, param.Schema, fmt.Sprintf("path.%s", name))
			for _, err := range errors {
				result.addError(err.Path, err.Message, err.Severity)
			}
		}
	}

	// Check for required path parameters that are missing
	// (Path params are always required per OAS spec, but check anyway)
	for name, param := range defined {
		if _, found := pathParams[name]; !found {
			if param.Required {
				result.addError(
					fmt.Sprintf("path.%s", name),
					fmt.Sprintf("required path parameter %q is missing", name),
					SeverityError,
				)
			}
		}
	}
}

// validateQueryParams validates query parameters against the spec.
func (v *Validator) validateQueryParams(req *http.Request, pathTemplate string, operation *parser.Operation, result *RequestValidationResult, flags validationFlags) {
	paramDefs := v.getParametersByLocation(pathTemplate, operation, parser.ParamInQuery)
	deserializer := NewParamDeserializer()
	queryValues := req.URL.Query()

	// Build a map of defined parameters
	defined := make(map[string]*parser.Parameter)
	for _, param := range paramDefs {
		defined[param.Name] = param
	}

	// Track which query params we've processed
	processed := make(map[string]bool)

	// Validate each defined query parameter
	for name, param := range defined {
		values, present := queryValues[name]

		if !present {
			// Check for deepObject style parameters
			if param.Style == "deepObject" && param.Schema != nil {
				deepValues := deserializer.DeserializeQueryParamsDeepObject(queryValues, name, param.Schema)
				if len(deepValues) > 0 {
					result.QueryParams[name] = deepValues
					// Mark all related keys as processed
					prefix := name + "["
					for key := range queryValues {
						if strings.HasPrefix(key, prefix) {
							processed[key] = true
						}
					}
					// Validate the deserialized object
					errors := v.schemaValidator.Validate(deepValues, param.Schema, fmt.Sprintf("query.%s", name))
					for _, err := range errors {
						result.addError(err.Path, err.Message, err.Severity)
					}
					continue
				}
			}

			if param.Required {
				result.addError(
					fmt.Sprintf("query.%s", name),
					fmt.Sprintf("required query parameter %q is missing", name),
					SeverityError,
				)
			}
			continue
		}

		processed[name] = true

		// Check for empty value if not allowed
		if len(values) == 1 && values[0] == "" && !param.AllowEmptyValue {
			if flags.includeWarnings {
				result.addWarning(
					fmt.Sprintf("query.%s", name),
					fmt.Sprintf("query parameter %q has empty value", name),
				)
			}
		}

		// Deserialize according to style
		value := deserializer.DeserializeQueryParam(values, param)
		result.QueryParams[name] = value

		// Validate against schema
		if param.Schema != nil {
			errors := v.schemaValidator.Validate(value, param.Schema, fmt.Sprintf("query.%s", name))
			for _, err := range errors {
				result.addError(err.Path, err.Message, err.Severity)
			}
		}
	}

	// In strict mode, reject unknown query parameters
	if flags.strictMode {
		for key := range queryValues {
			if !processed[key] {
				result.addError(
					fmt.Sprintf("query.%s", key),
					fmt.Sprintf("unknown query parameter %q", key),
					SeverityError,
				)
			}
		}
	}
}

// validateHeaderParams validates header parameters against the spec.
func (v *Validator) validateHeaderParams(req *http.Request, pathTemplate string, operation *parser.Operation, result *RequestValidationResult, flags validationFlags) {
	paramDefs := v.getParametersByLocation(pathTemplate, operation, parser.ParamInHeader)
	deserializer := NewParamDeserializer()

	// Build a map of defined parameters (case-insensitive)
	defined := make(map[string]*parser.Parameter)
	for _, param := range paramDefs {
		if httputil.IsIgnoredHeaderParam(param.Name) {
			continue // the specification says such a header parameter SHALL be ignored
		}
		defined[httputil.HeaderKey(param.Name)] = param
	}

	// Track which headers we've processed
	processed := make(map[string]bool)

	// Validate each defined header parameter
	for lowerName, param := range defined {
		// HTTP headers are case-insensitive, so check with canonical form
		canonicalName := http.CanonicalHeaderKey(param.Name)
		value := req.Header.Get(canonicalName)

		if value == "" {
			// Check if header is present but empty vs not present at all
			_, present := req.Header[canonicalName]
			if !present && param.Required {
				result.addError(
					fmt.Sprintf("header.%s", param.Name),
					fmt.Sprintf("required header parameter %q is missing", param.Name),
					SeverityError,
				)
			}
			continue
		}

		processed[lowerName] = true

		// Deserialize according to style
		deserializedValue := deserializer.DeserializeHeaderParam(value, param)
		result.HeaderParams[param.Name] = deserializedValue

		// Validate against schema using redacting validator to prevent
		// credential leakage in error messages (headers may contain Authorization, etc.)
		if param.Schema != nil {
			errors := v.sensitiveSchemaValidator.Validate(deserializedValue, param.Schema, fmt.Sprintf("header.%s", param.Name))
			for _, err := range errors {
				result.addError(err.Path, err.Message, err.Severity)
			}
		}
	}

	// In strict mode, reject unknown header parameters (excluding standard headers)
	if flags.strictMode {
		standardHeaders := map[string]bool{
			"accept": true, "accept-charset": true, "accept-encoding": true,
			"accept-language": true, "authorization": true, "cache-control": true,
			"connection": true, "content-length": true, "content-type": true,
			"cookie": true, "host": true, "origin": true, "referer": true,
			"user-agent": true, "x-forwarded-for": true, "x-forwarded-host": true,
			"x-forwarded-proto": true, "x-real-ip": true, "x-request-id": true,
		}

		for headerName := range req.Header {
			lowerName := strings.ToLower(headerName)
			if !processed[httputil.HeaderKey(headerName)] && !standardHeaders[lowerName] && !strings.HasPrefix(lowerName, "sec-") {
				result.addError(
					fmt.Sprintf("header.%s", headerName),
					fmt.Sprintf("unknown header parameter %q", headerName),
					SeverityError,
				)
			}
		}
	}
}

// validateCookieParams validates cookie parameters against the spec.
func (v *Validator) validateCookieParams(req *http.Request, pathTemplate string, operation *parser.Operation, result *RequestValidationResult, flags validationFlags) {
	paramDefs := v.getParametersByLocation(pathTemplate, operation, parser.ParamInCookie)
	deserializer := NewParamDeserializer()

	// Build a map of defined parameters
	defined := make(map[string]*parser.Parameter)
	for _, param := range paramDefs {
		defined[param.Name] = param
	}

	// Track which cookies we've processed
	processed := make(map[string]bool)

	// Validate each defined cookie parameter
	for name, param := range defined {
		cookie, err := req.Cookie(name)

		if errors.Is(err, http.ErrNoCookie) {
			if param.Required {
				result.addError(
					fmt.Sprintf("cookie.%s", name),
					fmt.Sprintf("required cookie parameter %q is missing", name),
					SeverityError,
				)
			}
			continue
		}

		processed[name] = true

		// Deserialize according to style
		value := deserializer.DeserializeCookieParam(cookie.Value, param)
		result.CookieParams[name] = value

		// Validate against schema using redacting validator to prevent
		// credential leakage in error messages (cookies may contain session tokens, etc.)
		if param.Schema != nil {
			errs := v.sensitiveSchemaValidator.Validate(value, param.Schema, fmt.Sprintf("cookie.%s", name))
			for _, err := range errs {
				result.addError(err.Path, err.Message, err.Severity)
			}
		}
	}

	// In strict mode, reject unknown cookies
	if flags.strictMode {
		for _, cookie := range req.Cookies() {
			if !processed[cookie.Name] {
				result.addError(
					fmt.Sprintf("cookie.%s", cookie.Name),
					fmt.Sprintf("unknown cookie parameter %q", cookie.Name),
					SeverityError,
				)
			}
		}
	}
}

// validateRequestBody validates the request body against the spec.
func (v *Validator) validateRequestBody(req *http.Request, pathTemplate string, operation *parser.Operation, result *RequestValidationResult, flags validationFlags) {
	// Get request body definition
	var requestBody *parser.RequestBody
	var bodySchema *parser.Schema
	var bodyRequired bool

	if v.parsed.IsOAS3() {
		requestBody = operation.RequestBody
		if requestBody != nil {
			bodyRequired = requestBody.Required
		}
	} else {
		// OAS 2.0: Find body parameter
		for _, param := range v.getParameters(pathTemplate, operation) {
			if param.In == "body" {
				bodySchema = param.Schema
				bodyRequired = param.Required
				break
			}
		}
	}

	// Check if body is present
	if req.Body == nil {
		if bodyRequired {
			result.addError(
				string(LocationRequestBody),
				"request body is required but missing",
				SeverityError,
			)
		}
		return
	}

	// Get and validate Content-Type
	contentType := req.Header.Get("Content-Type")
	if contentType == "" {
		if flags.includeWarnings {
			result.addWarning(string(LocationRequestBody), "Content-Type header is missing")
		}
		return
	}

	// Parse media type
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		result.addError(
			string(LocationRequestBody),
			fmt.Sprintf("invalid Content-Type header: %q", truncateForError(contentType, maxErrorValueLen)),
			SeverityError,
		)
		return
	}

	// Get schema for this content type
	if v.parsed.IsOAS3() && requestBody != nil {
		bodySchema = v.getRequestBodySchema(requestBody, mediaType)
		if bodySchema == nil && flags.strictMode {
			result.addError(
				string(LocationRequestBody),
				fmt.Sprintf("unsupported Content-Type: %q", truncateForError(mediaType, maxErrorValueLen)),
				SeverityError,
			)
			return
		}
	}

	// If no schema, we can't validate the body
	if bodySchema == nil {
		return
	}

	// Skip reading body for multipart requests to allow handlers to use FormFile()
	// Multipart validation would require parsing the form data ourselves, which is
	// beyond the scope of basic request validation.
	if strings.HasPrefix(mediaType, "multipart/") {
		if flags.includeWarnings {
			result.addWarning(string(LocationRequestBody), "multipart/form-data validation is limited")
		}
		return
	}

	// Read and parse body based on content type
	maxSize := v.maxBodySizeOrDefault()
	body, readErr := io.ReadAll(io.LimitReader(req.Body, maxSize+1))
	if readErr != nil {
		result.addError(
			string(LocationRequestBody),
			fmt.Sprintf("failed to read request body: %s", truncateForError(readErr.Error(), maxErrorValueLen)),
			SeverityError,
		)
		return
	}

	if int64(len(body)) > maxSize {
		result.addError(string(LocationRequestBody),
			fmt.Sprintf("request body size %d bytes exceeds maximum %d bytes", len(body), maxSize),
			SeverityError)
		return
	}

	// Validate based on media type
	switch {
	case strings.HasPrefix(mediaType, "application/json") || strings.HasSuffix(mediaType, "+json"):
		v.validateJSONBody(body, bodySchema, result)

	case mediaType == "application/x-www-form-urlencoded":
		v.validateFormBody(body, bodySchema, pathTemplate, operation, result)

	case strings.HasPrefix(mediaType, "text/"):
		// Text body - validate as string
		if flags.includeWarnings && len(body) == 0 {
			result.addWarning(string(LocationRequestBody), "request body is empty")
		}

	default:
		if flags.includeWarnings {
			result.addWarning(string(LocationRequestBody), fmt.Sprintf("cannot validate content type: %q", truncateForError(mediaType, maxErrorValueLen)))
		}
	}
}

// getRequestBodySchema returns the schema for the given media type from a request body.
func (v *Validator) getRequestBodySchema(requestBody *parser.RequestBody, mediaType string) *parser.Schema {
	if requestBody == nil {
		return nil
	}
	return contentSchema(requestBody.Content, mediaType)
}

// contentSchema returns the schema a content map holds for a media type, or nil.
// A media type's type and subtype are case-insensitive, so a key is compared as
// HTTP compares it. A key naming the media type outranks `type/*`, which outranks
// `*/*`, and the keys are visited in sorted order, so the answer does not depend
// on the order the map is ranged in.
func contentSchema(content map[string]*parser.MediaType, mediaType string) *parser.Schema {
	var typeRange, anyRange *parser.MediaType
	for _, key := range maputil.SortedKeys(content) {
		entry := content[key]
		switch {
		case entry == nil || !httputil.MatchMediaType(key, mediaType):
		case key == "*/*":
			anyRange = keepFirst(anyRange, entry)
		case strings.HasSuffix(key, "/*"):
			typeRange = keepFirst(typeRange, entry)
		default:
			return entry.Schema
		}
	}
	if typeRange != nil {
		return typeRange.Schema
	}
	if anyRange != nil {
		return anyRange.Schema
	}
	return nil
}

// keepFirst keeps the first entry found, which is the smallest key.
func keepFirst(held, entry *parser.MediaType) *parser.MediaType {
	if held != nil {
		return held
	}
	return entry
}

// validateJSONBody validates a JSON request body against a schema.
func (v *Validator) validateJSONBody(body []byte, schema *parser.Schema, result *RequestValidationResult) {
	const path = string(LocationRequestBody)
	if len(body) == 0 {
		result.addError(path, "request body is empty", SeverityError)
		return
	}

	var data any
	if err := json.Unmarshal(body, &data); err != nil {
		result.addError(
			path,
			fmt.Sprintf("invalid JSON: %s", truncateForError(err.Error(), maxErrorValueLen)),
			SeverityError,
		)
		return
	}

	// Validate against schema
	errors := v.schemaValidator.Validate(data, schema, path)
	for _, err := range errors {
		result.addError(err.Path, err.Message, err.Severity)
	}
}

// validateFormBody validates a form-urlencoded request body.
func (v *Validator) validateFormBody(body []byte, schema *parser.Schema, pathTemplate string, operation *parser.Operation, result *RequestValidationResult) {
	// For OAS 2.0, formData parameters define the form fields
	// For OAS 3.x, the schema properties define the form fields

	if v.parsed.IsOAS2() {
		// OAS 2.0: Validate against formData parameters
		v.validateFormDataParams(body, pathTemplate, operation, result)
		return
	}

	// OAS 3.x: Parse form data and validate against schema
	parsed, parseErr := url.ParseQuery(string(body))
	if parseErr != nil {
		result.addError(string(LocationRequestBody), fmt.Sprintf("invalid form body: %s", truncateForError(parseErr.Error(), maxErrorValueLen)), SeverityError)
		return
	}
	formData := make(map[string]any, len(parsed))
	for key, values := range parsed {
		if len(values) > 0 {
			formData[key] = values[0]
		}
	}

	errors := v.schemaValidator.Validate(formData, schema, string(LocationRequestBody))
	for _, err := range errors {
		result.addError(err.Path, err.Message, err.Severity)
	}
}

// validateFormDataParams validates OAS 2.0 formData parameters.
func (v *Validator) validateFormDataParams(body []byte, pathTemplate string, operation *parser.Operation, result *RequestValidationResult) {
	// Parse form data
	formValues, parseErr := url.ParseQuery(string(body))
	if parseErr != nil {
		result.addError(string(LocationRequestBody), fmt.Sprintf("invalid form body: %s", truncateForError(parseErr.Error(), maxErrorValueLen)), SeverityError)
		return
	}

	// Get formData parameters
	paramDefs := v.getParametersByLocation(pathTemplate, operation, parser.ParamInFormData)
	defined := make(map[string]*parser.Parameter)
	for _, param := range paramDefs {
		defined[param.Name] = param
	}

	// Validate each defined parameter
	for name, param := range defined {
		values, present := formValues[name]
		if !present || len(values) == 0 {
			if param.Required {
				result.addError(
					fmt.Sprintf("requestBody.%s", name),
					fmt.Sprintf("required form field %q is missing", name),
					SeverityError,
				)
			}
			continue
		}

		// For formData, we typically have single values
		value := values[0]
		if param.Schema != nil {
			errors := v.schemaValidator.Validate(value, param.Schema, fmt.Sprintf("requestBody.%s", name))
			for _, err := range errors {
				result.addError(err.Path, err.Message, err.Severity)
			}
		}
	}
}
