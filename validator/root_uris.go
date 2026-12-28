package validator

import (
	"fmt"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// validateOAS3RootURIs checks the two OpenAPI Object fields that hold a URI
// reference. Both are `format: uri-reference` in the published schemas:
//
//   - jsonSchemaDialect, from 3.1. The prose says "URI", and the schema accepts a
//     reference, so a value is refused only when no URI reference could spell it.
//     That is [stringutil.IsValidURIReference], not [stringutil.IsValidURL], whose
//     host rule for http and https would refuse "http:relative".
//   - $self, from 3.2. It is the document's base URI, so it also may not carry a
//     fragment (RFC 3986 section 5.1.1; the schema asserts `^[^#]*$`).
//
// Below the version that introduced a field, whether it may appear at all is the
// version gate's question ([Validator.validateOAS32FieldsNotYetIntroduced]), so its
// value is left alone. An unrecognized version counts as in scope, as it does for
// the other version gates.
func (v *Validator) validateOAS3RootURIs(doc *parser.OAS3Document, result *ValidationResult, baseURL string) {
	ref := baseURL + "#openapi-object"

	if doc.JSONSchemaDialect != "" && (!v.oasVersion.IsValid() || v.oasVersion >= parser.OASVersion310) &&
		!stringutil.IsValidURIReference(doc.JSONSchemaDialect) {
		v.addError(result, docpath.RouteOf("jsonSchemaDialect"),
			fmt.Sprintf("jsonSchemaDialect must be a URI reference (RFC 3986), but %q is not one", stringutil.QuotedPath(doc.JSONSchemaDialect)),
			withSpecRef(ref),
			withField("jsonSchemaDialect"),
			withValue(doc.JSONSchemaDialect),
		)
	}

	if doc.Self == "" || (v.oasVersion.IsValid() && v.oasVersion < parser.OASVersion320) {
		return
	}
	switch {
	case !stringutil.IsValidURIReference(doc.Self):
		v.addError(result, docpath.RouteOf("$self"),
			fmt.Sprintf("$self must be a URI reference (RFC 3986), but %q is not one", stringutil.QuotedPath(doc.Self)),
			withSpecRef(ref),
			withField("$self"),
			withValue(doc.Self),
		)
	case strings.Contains(doc.Self, "#"):
		v.addError(result, docpath.RouteOf("$self"),
			fmt.Sprintf("$self must not contain a fragment, but %q does: it is the document's base URI", stringutil.QuotedPath(doc.Self)),
			withSpecRef(ref),
			withField("$self"),
			withValue(doc.Self),
		)
	}
}
