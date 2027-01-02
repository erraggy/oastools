package converter

import (
	"fmt"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// getDefaultMediaType returns a default media type if none is specified
func getDefaultMediaType() string {
	return mediaTypeJSON
}

// mediaTypeNames gathers a produces or consumes list from the many places that
// add to it, each name once. The zero value has gathered nothing.
type mediaTypeNames struct {
	names []string
	// seen holds what names does once that is more than maxScannedNames, since
	// an ordinary list is short and quicker to read through than to index.
	seen map[string]bool
}

const maxScannedNames = 16

// add gathers names, which may be none: the list is then one with nothing in it
// and no longer nil.
func (m *mediaTypeNames) add(names []string) {
	if m.names == nil {
		m.names = make([]string, 0, len(names))
	}
	for _, name := range names {
		if m.has(name) {
			continue
		}
		m.names = append(m.names, name)
		switch {
		case m.seen != nil:
			m.seen[name] = true
		case len(m.names) > maxScannedNames:
			m.seen = make(map[string]bool, 2*len(m.names))
			for _, held := range m.names {
				m.seen[held] = true
			}
		}
	}
}

func (m *mediaTypeNames) has(name string) bool {
	if m.seen != nil {
		return m.seen[name]
	}
	return slices.Contains(m.names, name)
}

// sorted returns the list gathered, nil where nothing was added. It is sorted,
// since the names come from content maps reached through a map range, whose order
// must not reach the converted document (#531).
func (m *mediaTypeNames) sorted() []string {
	slices.Sort(m.names)
	return m.names
}

// convertOAS2ParameterToOAS3 converts an OAS 2.0 parameter to OAS 3.x format
func (c *Converter) convertOAS2ParameterToOAS3(param *parser.Parameter, result *ConversionResult, path docpath.Route) *parser.Parameter {
	if param == nil {
		return nil
	}

	converted := &parser.Parameter{
		Ref:             param.Ref, // Copy $ref field
		Name:            param.Name,
		In:              param.In,
		Description:     param.Description,
		Required:        param.Required,
		Deprecated:      param.Deprecated,
		AllowEmptyValue: param.AllowEmptyValue,
		Extra:           parser.DeepCopyExtensions(param.Extra),
	}

	// Handle schema
	if param.Schema != nil {
		converted.Schema = c.convertOAS2SchemaToOAS3(param.Schema, result.TargetOASVersion, result, path.Field("schema"))
	} else if param.Type != "" {
		converted.Schema = c.oas2TypedValueToSchema(oas2TypedValueOfParameter(param), "Parameter", result, path)
	}
	c.writeOAS3Serialization(param, converted, result, path)

	// A body or formData parameter becomes a request body or a property, which
	// take its extensions elsewhere.
	switch param.In {
	case parser.ParamInQuery, parser.ParamInHeader, parser.ParamInPath:
		c.flagFromExtension(&converted.Extra, schemautil.ExtensionDeprecated, "deprecated", &converted.Deprecated, result, path)
		c.exampleFromExtension(&converted.Extra, &converted.Example, result, path)
	}

	return converted
}

// convertOAS3ParameterToOAS2 converts an OAS 3.x parameter to OAS 2.0 format
func (c *Converter) convertOAS3ParameterToOAS2(param *parser.Parameter, result *ConversionResult, path docpath.Route) *parser.Parameter {
	if param == nil {
		return nil
	}

	if param.Ref != "" {
		return c.convertOAS3ParameterRefToOAS2(param, result, path)
	}

	// Cookie parameters are not supported in OAS 2.0
	if param.In == "cookie" {
		c.addIssue(result, path, "Cookie parameters are not supported in OAS 2.0", SeverityCritical)
		return nil
	}

	converted := &parser.Parameter{
		Name:        param.Name,
		In:          param.In,
		Description: param.Description,
		Required:    param.Required,
		Extra:       parser.DeepCopyExtensions(param.Extra),
	}
	// OAS 3.x defines allowEmptyValue for a query parameter only.
	if param.In == parser.ParamInQuery {
		converted.AllowEmptyValue = param.AllowEmptyValue
	}

	// Convert schema to type/format
	if param.Schema != nil {
		if param.In == parser.ParamInBody {
			// The one position OAS 2.0 describes with a Schema Object.
			converted.Schema = c.convertOAS3SchemaToOAS2(param.Schema, result, path.Field("schema"))
		} else if schema := c.convertOAS3InlineSchemaToOAS2(param.Schema, "Parameter", result, path); schema != nil {
			// Elsewhere OAS 2.0 defines no 'schema' field, so it is read into
			// the type declaration rather than carried alongside it.
			value := c.oas2TypedValueFromSchema(schema, "Parameter", result, path)
			value.applyToParameter(converted)
			c.mergeInlineExtensions(&converted.Extra, value.Extra, "Parameter", result, path)
		}
	}

	// OAS 2.0 requires a type, and the schema may name none.
	if converted.Type == "" && param.In != parser.ParamInBody {
		converted.Type = "string"
		c.addIssueWithContext(result, path,
			"Could not infer type from schema, defaulting to 'string'",
			"OAS 2.0 requires explicit type for non-body parameters")
	}

	c.writeOAS2Serialization(param, converted, result, path)
	converted.Deprecated = param.Deprecated
	c.flagToExtension(&converted.Extra, schemautil.ExtensionDeprecated, "deprecated", &converted.Deprecated, result, path)
	converted.Example = deepCopyValue(param.Example)
	c.exampleToExtension(&converted.Extra, &converted.Example, param.Examples, result, path)
	c.examplesToExtension(param.Examples, &converted.Extra, "parameter", result, path)

	return converted
}

// resolveHeaderRef returns the component a #/components/headers/* ref names, to be
// written in its place, or nil where there is none.
func (c *Converter) resolveHeaderRef(ref string, result *ConversionResult, path docpath.Route) *parser.Header {
	if !strings.HasPrefix(ref, componentHeadersPrefix) {
		return nil
	}
	if c.sourceHeaders == nil {
		return nil
	}
	name := ref[len(componentHeadersPrefix):]
	header, ok := c.sourceHeaders[name]
	if !ok {
		c.addIssueWithContext(result, path,
			fmt.Sprintf("Unresolved header ref: %s", quotedRef(ref)),
			"Header not found in components.headers")
		return nil
	}
	if header == nil {
		c.addIssueWithContext(result, path,
			fmt.Sprintf("Unresolved header ref: %s", quotedRef(ref)),
			"The header is written blank in components.headers, so there is nothing to inline")
		return nil
	}
	c.addIssue(result, path,
		fmt.Sprintf("Inlined component header ref %s", quotedRef(ref)), SeverityInfo)
	return header
}

// convertOAS2ResponseToOAS3Old converts an OAS 2.0 response to OAS 3.x format
//
// A response with no schema still names the media types the operation produces,
// as schemaless Media Type Objects, unless its status code admits no body. Where
// the operation names none either, those of its examples are all there is to go by.
// code is the response's status code, empty for a component response.
func (c *Converter) convertOAS2ResponseToOAS3Old(response *parser.Response, produces []string, code string, targetVersion parser.OASVersion, result *ConversionResult, path docpath.Route) *parser.Response {
	if response == nil {
		return nil
	}

	converted := &parser.Response{
		Ref:              response.Ref,
		Description:      response.Description,
		EmptyDescription: response.EmptyDescription,
		Headers:          c.convertHeadersToOAS3(response.Headers, result, path),
		Extra:            parser.DeepCopyExtensions(response.Extra),
	}

	if response.Ref == "" {
		c.reportForeignFields(result, path, "Response",
			foreignField{"content", response.Content != nil},
			foreignField{"links", response.Links != nil},
			foreignField{"summary", response.Summary != ""})
	}

	// Convert schema to content
	if response.Schema != nil {
		// Use produces array or default to application/json
		mediaTypes := produces
		if len(mediaTypes) == 0 {
			mediaTypes = []string{getDefaultMediaType()}
		}

		schemaPath := path.Field("schema")
		convertedSchema := c.convertOAS2SchemaToOAS3(c.oas2ResponseSchema(response.Schema, result, schemaPath), targetVersion, result, schemaPath)
		converted.Content = c.contentOf(mediaTypes, convertedSchema)
	} else if response.Ref == "" && len(produces) > 0 && statusAllowsBody(code) {
		converted.Content = c.contentOf(produces, nil)
	} else if response.Ref == "" && len(response.Examples) > 0 && statusAllowsBody(code) {
		converted.Content = c.contentOf(maputil.SortedKeys(response.Examples), nil)
	}
	if response.Ref == "" {
		c.responseExamplesToContent(response.Examples, converted.Content, result, path)
	}

	return converted
}

// statusAllowsBody reports whether a response with the given status code may carry
// a message body: RFC 9110 allows none on 1xx, 204 and 304.
func statusAllowsBody(code string) bool {
	return code != "204" && code != "304" && !strings.HasPrefix(code, "1")
}

// convertOAS3ResponseToOAS2 converts an OAS 3.x response to OAS 2.0 format
func (c *Converter) convertOAS3ResponseToOAS2(response *parser.Response, result *ConversionResult, path docpath.Route) (*parser.Response, []string) {
	if response == nil {
		return nil, nil
	}

	converted := &parser.Response{
		Ref:              c.oas3RefRewriter()(response.Ref),
		Description:      response.Description,
		EmptyDescription: response.EmptyDescription,
		Extra:            parser.DeepCopyExtensions(response.Extra),
	}

	if len(response.Headers) > 0 {
		converted.Headers = c.convertHeadersToOAS2(response.Headers, result, path)
	}

	if response.Ref == "" {
		c.reportForeignFields(result, path, "Response",
			foreignField{"schema", response.Schema != nil},
			foreignField{"examples", response.Examples != nil})
	}

	var produces []string

	// Convert content to schema
	if len(response.Content) > 0 {
		produces = append(produces, maputil.SortedKeys(response.Content)...)
		selected, media := selectContentSchema(response.Content)

		if len(response.Content) > 1 {
			message, context := multipleMediaTypeIssue("Response", len(response.Content), selected,
				"produces", "an OAS 2.0 response may carry none")
			c.addIssueWithContext(result, path, message, context)
		}

		if media != nil {
			converted.Schema = c.convertOAS3SchemaToOAS2(media.Schema, result, path.Child("content", selected).Field("schema"))
		}
		if response.Ref == "" {
			converted.Examples = c.contentToResponseExamples(response.Content, produces, result, path)
		}
	}

	// Check for links (OAS 3.x only)
	if len(response.Links) > 0 {
		c.addIssue(result, path, "Response contains links which are not supported in OAS 2.0", SeverityCritical)
	}

	return converted, produces
}

// httpMethod defines an HTTP method with accessors for a PathItem.
// This enables table-driven operation conversion without repetitive if-statements.
type httpMethod struct {
	name   string
	getter func(*parser.PathItem) *parser.Operation
	setter func(*parser.PathItem, *parser.Operation)
}

// standardHTTPMethods are HTTP methods common to OAS 2.0 and OAS 3.x.
// TRACE (OAS 3.0+), QUERY (OAS 3.2+), and AdditionalOperations are handled separately.
var standardHTTPMethods = []httpMethod{
	{httputil.MethodGet, func(p *parser.PathItem) *parser.Operation { return p.Get }, func(p *parser.PathItem, op *parser.Operation) { p.Get = op }},
	{httputil.MethodPut, func(p *parser.PathItem) *parser.Operation { return p.Put }, func(p *parser.PathItem, op *parser.Operation) { p.Put = op }},
	{httputil.MethodPost, func(p *parser.PathItem) *parser.Operation { return p.Post }, func(p *parser.PathItem, op *parser.Operation) { p.Post = op }},
	{httputil.MethodDelete, func(p *parser.PathItem) *parser.Operation { return p.Delete }, func(p *parser.PathItem, op *parser.Operation) { p.Delete = op }},
	{httputil.MethodOptions, func(p *parser.PathItem) *parser.Operation { return p.Options }, func(p *parser.PathItem, op *parser.Operation) { p.Options = op }},
	{httputil.MethodHead, func(p *parser.PathItem) *parser.Operation { return p.Head }, func(p *parser.PathItem, op *parser.Operation) { p.Head = op }},
	{httputil.MethodPatch, func(p *parser.PathItem) *parser.Operation { return p.Patch }, func(p *parser.PathItem, op *parser.Operation) { p.Patch = op }},
}

// convertStandardOperations converts all standard HTTP method operations from src to dst.
// The convert function is called for each non-nil operation with its path prefix.
// This is the shared implementation for both OAS2->OAS3 and OAS3->OAS2 path item conversion.
func convertStandardOperations(src, dst *parser.PathItem, pathPrefix docpath.Route, convert func(*parser.Operation, docpath.Route) *parser.Operation) {
	for _, method := range standardHTTPMethods {
		if op := method.getter(src); op != nil {
			method.setter(dst, convert(op, pathPrefix.Field(method.name)))
		}
	}
}

// paramConvertFunc is the signature for parameter conversion functions.
type paramConvertFunc func(param *parser.Parameter, result *ConversionResult, path docpath.Route) *parser.Parameter

// convertParameterSlice converts a slice of parameters using the provided conversion function.
// This helper reduces duplication between OAS2->OAS3 and OAS3->OAS2 parameter list conversion.
func (c *Converter) convertParameterSlice(params []*parser.Parameter, result *ConversionResult, path docpath.Route, convert paramConvertFunc) []*parser.Parameter {
	if len(params) == 0 {
		return nil
	}

	converted := make([]*parser.Parameter, 0, len(params))
	for i, param := range params {
		if param == nil {
			continue
		}
		paramPath := path.Index(i)
		convertedParam := convert(param, result, paramPath)
		if convertedParam != nil {
			converted = append(converted, convertedParam)
		}
	}

	return converted
}

// selectContentSchema picks the media type an OAS 2.0 target should keep from a
// content map, which admits one schema where OAS 3.x admits many.
//
// A media type carrying no schema is skipped: it cannot describe the body, and
// selecting it loses the schema a sibling was offering. Among the rest the
// choice is by rank and then by name, so it does not depend on map iteration
// order.
func selectContentSchema(content map[string]*parser.MediaType) (string, *parser.MediaType) {
	var name string
	var chosen *parser.MediaType
	for mt, media := range content {
		if media == nil || media.Schema == nil {
			continue
		}
		if chosen == nil || httputil.PreferredMediaType(mt, name) == mt {
			name, chosen = mt, media
		}
	}
	return name, chosen
}

// multipleMediaTypeIssue reports which media type's schema survived, or that
// none was on offer, since a content map may carry several entries and no
// schema between them. The context follows the message: saying one schema came
// across is wrong when none did.
//
// listedIn names the OAS 2.0 array the other media types still reach, and
// noneKept describes what the target is left holding.
func multipleMediaTypeIssue(subject string, count int, selected, listedIn, noneKept string) (message, context string) {
	if selected == "" {
		return fmt.Sprintf("%s has multiple media types (%d) and none carries a schema", subject, count),
			fmt.Sprintf("No source schema was kept. The media types are listed in '%s', and %s", listedIn, noneKept)
	}
	return fmt.Sprintf("%s has multiple media types (%d), keeping the schema from '%s'", subject, count, quoted(selected)),
		fmt.Sprintf("An OAS 2.0 %s has a single schema. The other media types are listed in '%s', but only one schema comes across", strings.ToLower(subject), listedIn)
}
