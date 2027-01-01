package fixer

import (
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/pathutil"
)

// templateParameterNames returns the parameter names of a path template, each
// once, in sorted order.
// e.g., "/pets/{petId}/owners/{ownerId}" -> ["ownerId", "petId"]
func templateParameterNames(pathPattern string) []string {
	matches := pathutil.PathParamRegex.FindAllStringSubmatchIndex(pathPattern, -1)
	if len(matches) == 0 {
		return nil
	}
	names := make([]string, 0, len(matches))
	for _, match := range matches {
		names = append(names, pathPattern[match[2]:match[3]])
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// templateParams are the parameter names of a path template, in sorted order.
type templateParams struct {
	names []string
	// bare is the name within each of names that is written with template syntax,
	// as "name" is within "+name". It has no entry for a name without any, nor
	// where the template has a second place for the bare one: an expression of its
	// own, which a parameter of that name is then for, or another that is written
	// around it, when nothing says which of the two it is for. A list counts as
	// one name. Most templates have no such name, and the map is nil.
	bare map[string]string
}

// readTemplateParams returns the parameter names of a path template.
func readTemplateParams(pathPattern string) templateParams {
	t := templateParams{names: templateParameterNames(pathPattern)}
	var first map[string]string // each bare name, to the first of names around it
	for _, name := range t.names {
		bare := bareTemplateName(name)
		if bare == "" {
			continue
		}
		// A name without template syntax is its own bare name and is found here,
		// so most templates need no map.
		if _, named := slices.BinarySearch(t.names, bare); named {
			continue
		}
		if other, shared := first[bare]; shared {
			delete(t.bare, other)
			continue
		}
		if t.bare == nil {
			t.bare, first = make(map[string]string), make(map[string]string)
		}
		t.bare[name], first[bare] = bare, name
	}
	return t
}

// accountedFor reports whether declared, a set of declared path parameters,
// leaves nothing to add for a name of the template: it holds the name, or the
// bare one. OpenAPI reads {+name} as a parameter called "+name", but beside a
// declared "name" that the template has no other place for it is that parameter,
// written in the syntax of another template language. Adding "+name" would
// describe a second parameter the API does not have, in a document that then
// validates. With nothing added, validate reports the expression.
func (t templateParams) accountedFor(name string, declared map[string]bool) bool {
	if declared[name] {
		return true
	}
	bare, ok := t.bare[name]
	return ok && declared[bare]
}

// bareTemplateName returns the parameter name within a template expression that
// is written with the syntax of another template language, and a name without any
// as it is. It knows the operators and modifiers of RFC 6570 ({+name}, {name*},
// {name:3}) and what routers add to a name ({proxy+}, {*path}, {path...}, {id?},
// {id:[0-9]+}, {name=projects/*}), and it leaves out spaces around the name. A
// list ({x,y}, {x:3,y}) has no one name and is returned as it is, which a comma in
// a constraint ({id:[a,b]}) does not make it.
func bareTemplateName(expression string) string {
	name := expression
	if i := strings.IndexAny(name, ":="); i >= 0 {
		if strings.HasPrefix(strings.TrimLeft(name[i+1:], "0123456789"), ",") {
			return expression
		}
		name = name[:i]
	}
	if strings.Contains(name, ",") {
		return expression
	}
	name = strings.TrimRight(strings.TrimLeft(name, " +#./;?&*"), " ")
	// A dot is no modifier, and one at the end belongs to the name.
	return strings.TrimRight(strings.TrimSuffix(name, "..."), " *+?")
}

// inferParameterType returns the inferred type and format for a parameter name.
// Returns (type, format) where format may be empty.
//
// Inference rules:
//   - Names ending in "id", "Id", or "ID" -> ("integer", "")
//   - Names containing "uuid" or "guid" (case-insensitive) -> ("string", "uuid")
//   - All other names -> ("string", "")
func inferParameterType(paramName string) (string, string) {
	nameLower := strings.ToLower(paramName)

	// Check for UUID/GUID pattern
	if strings.Contains(nameLower, "uuid") || strings.Contains(nameLower, "guid") {
		return "string", "uuid"
	}

	// Check for ID suffix (case-sensitive patterns)
	if strings.HasSuffix(paramName, "id") ||
		strings.HasSuffix(paramName, "Id") ||
		strings.HasSuffix(paramName, "ID") {
		return "integer", ""
	}

	// Default to string
	return "string", ""
}
