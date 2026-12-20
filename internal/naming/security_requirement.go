package naming

import (
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/stringutil"
)

// SchemeReference says what a Security Requirement name refers to.
type SchemeReference int

const (
	// SchemeUndefined is a name that refers to no security scheme.
	SchemeUndefined SchemeReference = iota
	// SchemeDeclared is a name that refers to a security scheme the document
	// declares, by its key or by a local URI.
	SchemeDeclared
	// SchemeElsewhere is a URI that refers somewhere other than the document's
	// declared schemes: an external URI, or a local pointer elsewhere in the
	// document. What it names cannot be checked from the scheme map.
	SchemeElsewhere
)

// ReadSecurityRequirementName reads a name written in a Security Requirement
// Object against the security schemes a document declares (an OAS 3.x
// Components Object's securitySchemes, or an OAS 2.0 document's
// securityDefinitions), and returns the key of the scheme it refers to when
// that is one of them.
//
// A name is a key of schemes. From OAS 3.2 (byURI) it may instead be the URI of
// a Security Scheme Object, and it is read that way only when it cannot be a
// key, which is to say it falls outside the component-name grammar, so a
// mistyped key is still undefined. Any URI reference qualifies, relative ones
// included, and a name that is no URI reference (a space, a caret, an unencoded
// non-ASCII character, a bad escape, an empty name) is undefined. A local
// pointer into the declared schemes is looked up as a $ref is, through
// [pathutil.LookupComponent].
func ReadSecurityRequirementName[V any](name string, byURI bool, schemes map[string]V) (key string, ref SchemeReference) {
	if _, ok := schemes[name]; ok {
		return name, SchemeDeclared
	}
	if !byURI || IsValidComponentName(name) || !stringutil.IsValidURL(name) {
		return "", SchemeUndefined
	}
	if _, local := pathutil.CutRefPrefix(name, pathutil.RefPrefixSecuritySchemes); !local {
		return "", SchemeElsewhere
	}
	if key, _, ok := pathutil.LookupComponent(schemes, name, pathutil.RefPrefixSecuritySchemes); ok {
		return key, SchemeDeclared
	}
	return "", SchemeUndefined
}
