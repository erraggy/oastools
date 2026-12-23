// Package fieldrules owns rules of OpenAPI objects that more than one package asks
// about: which two fields of an object exclude each other, and which values some
// fields take. The validator reports a document that breaks one, and the converter
// asks before it writes a field, so neither can hold a rule the other does not.
package fieldrules

import (
	"fmt"
	"strings"

	"github.com/erraggy/oastools/internal/stringutil"
)

// XMLNodeTypes is the closed set `nodeType` accepts.
// https://spec.openapis.org/oas/v3.2.0.html#xml-node-type
//
// Its default is not modeled: the default depends on the enclosing Schema Object,
// which an XML Object cannot see.
var XMLNodeTypes = []string{"element", "attribute", "text", "cdata", "none"}

// SelfFault says what is wrong with self as the value of $self, or returns "".
// It is the document's base URI, so besides being a URI reference it may not carry
// a fragment (RFC 3986 section 5.1.1; the published schema asserts `^[^#]*$`).
func SelfFault(self string) string {
	switch {
	case !stringutil.IsValidURIReference(self):
		return fmt.Sprintf("$self must be a URI reference (RFC 3986), but %q is not one", self)
	case strings.Contains(self, "#"):
		return fmt.Sprintf("$self must not contain a fragment, but %q does: it is the document's base URI", self)
	}
	return ""
}
