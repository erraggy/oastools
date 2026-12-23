// object_structure.go holds the rules a Parameter, Header or Response Object
// satisfies on its own: the fields it must have, and those that exclude each
// other. There is one function for each object, called by the walk that reaches
// every position the object has. A Reference Object is none of the three; what it
// refers to is checked once, where that is declared.

package validator

import (
	"fmt"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/parser"
)

// The values a parameter's `in` takes.
var (
	oas2ParameterLocations  = []string{parser.ParamInQuery, parser.ParamInHeader, parser.ParamInPath, parser.ParamInFormData, parser.ParamInBody}
	oas30ParameterLocations = []string{parser.ParamInQuery, parser.ParamInHeader, parser.ParamInPath, parser.ParamInCookie}
	oas32ParameterLocations = []string{parser.ParamInQuery, parser.ParamInQueryString, parser.ParamInHeader, parser.ParamInPath, parser.ParamInCookie}
)

// parameterLocations returns the values `in` takes at version.
func parameterLocations(version parser.OASVersion) []string {
	switch {
	case version == parser.OASVersion20:
		return oas2ParameterLocations
	case version.IsValid() && version < parser.OASVersion320:
		return oas30ParameterLocations
	}
	return oas32ParameterLocations
}

// validateParameterStructure checks the fields of a Parameter Object.
func (v *Validator) validateParameterStructure(param *parser.Parameter, path string, result *ValidationResult) {
	if param == nil || param.Ref != "" {
		return
	}

	if param.Name == "" {
		v.addStructureError(result, path, "Parameter must have a name", "#parameter-object", "name", nil)
	}
	locations := parameterLocations(v.oasVersion)
	known := slices.Contains(locations, param.In)
	switch {
	case param.In == "":
		v.addStructureError(result, path,
			"Parameter must have an 'in', one of: "+strings.Join(locations, ", "), "#parameter-object", "in", nil)
	case !known:
		v.addStructureError(result, path,
			fmt.Sprintf("%s is not a location of a parameter in this version; 'in' must be one of: %s", describeValue(param.In), strings.Join(locations, ", ")),
			"#parameter-object", "in", cutText(param.In))
	}
	if paramutil.NeedsRequiredTrue(param) {
		v.addStructureError(result, path, "Path parameters must have required: true", "#parameter-object", "required", nil)
	}

	if v.oasVersion == parser.OASVersion20 {
		switch {
		case param.In == parser.ParamInBody:
			if param.Schema == nil {
				v.addStructureError(result, path, "Body parameter must have a schema", "#parameter-object", "schema", nil)
			}
		case known && param.Type == "":
			v.addStructureError(result, path, "Non-body parameter must have a type", "#parameter-object", "type", nil)
		}
		return
	}

	// What describes a querystring parameter is validateQueryStringParam's to say.
	if param.In == parser.ParamInQueryString && known {
		return
	}
	v.validateSchemaOrContent("Parameter", param.Schema, param.Content, path, "#parameter-object", result)
	if known && param.Schema != nil && param.Style != "" {
		v.validateStyle("a parameter with in: "+param.In, param.Style, param.In, path, "#parameter-object", result)
	}
}

// validateHeaderStructure checks the fields of an OAS 3.x Header Object, which
// follows the structure of a parameter with `in: header`.
func (v *Validator) validateHeaderStructure(header *parser.Header, path string, result *ValidationResult) {
	if header == nil || header.Ref != "" {
		return
	}
	v.validateSchemaOrContent("Header", header.Schema, header.Content, path, "#header-object", result)
	if header.Schema != nil && header.Style != "" {
		v.validateStyle("a Header Object", header.Style, parser.ParamInHeader, path, "#header-object", result)
	}
}

// validateSchemaOrContent checks that an object is described by a schema or by a
// content map with one entry, and not by both. A content map written empty is
// there, and has no entry.
func (v *Validator) validateSchemaOrContent(object string, schema *parser.Schema, content map[string]*parser.MediaType, path, anchor string, result *ValidationResult) {
	switch {
	case schema == nil && content == nil:
		// The wrong type for content is reported as that, and leaves it empty.
		if v.typeFaults == nil || !v.typeFaults[path+".content"] {
			v.addStructureError(result, path, object+" must have either a schema or content", anchor, "schema", nil)
		}
	case schema != nil && content != nil:
		v.addStructureError(result, path, object+" must not have both schema and content", anchor, "", nil)
	}
	if content != nil && len(content) != 1 {
		v.addStructureError(result, path,
			fmt.Sprintf("%s content must have exactly one entry, not %d", object, len(content)), anchor, "content", nil)
	}
}

// validateStyle checks that style, as written, is one the location in takes. Whether the
// schema's type suits the style is not looked into.
func (v *Validator) validateStyle(object, style, in, path, anchor string, result *ValidationResult) {
	styles := paramutil.Styles(in, v.oasVersion)
	if slices.Contains(styles, style) {
		return
	}
	v.addStructureError(result, path,
		fmt.Sprintf("style %s is not permitted on %s; it must be one of: %s", describeValue(style), object, strings.Join(styles, ", ")),
		anchor, "style", cutText(style))
}

// responseDescriptionRequired reports whether a Response Object must have a
// description. OAS 3.2 made it optional, and a version this build does not
// recognize is taken for a later one.
func responseDescriptionRequired(version parser.OASVersion) bool {
	return version.IsValid() && version < parser.OASVersion320
}

// validateResponseStructure checks the fields of a Response Object. An empty
// description is one.
func (v *Validator) validateResponseStructure(response *parser.Response, path string, result *ValidationResult) {
	if response == nil || response.Ref != "" || response.HasDescription() || !responseDescriptionRequired(v.oasVersion) {
		return
	}
	v.addStructureError(result, path, "Response must have a description", "#response-object", "description", nil)
}

// addStructureError reports a fault in an object's own fields. A field the parser
// left empty because its value has the wrong type has been reported as that, so
// it is not also called missing.
func (v *Validator) addStructureError(result *ValidationResult, path, message, anchor, field string, value any) {
	if v.typeFaults != nil && v.typeFaults[path+"."+field] {
		return
	}
	// The copy keeps path from escaping, so a caller whose object has no fault can
	// build it without allocating.
	v.addError(result, strings.Clone(path), message, withSpecRef(v.specRef(anchor)), withField(field), withValue(value))
}
