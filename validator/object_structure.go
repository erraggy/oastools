// object_structure.go holds the rules a Parameter, Header or Response Object
// satisfies on its own: the fields it must have, and those that exclude each
// other. There is one function for each object, called by the walk that reaches
// every position the object has. None applies to a Reference Object, or to a header
// the specification says SHALL be ignored: see ignored.go.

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
	case version < parser.OASVersion320:
		return oas30ParameterLocations
	}
	return oas32ParameterLocations
}

// validateParameterStructure checks the fields of a Parameter Object.
func (v *Validator) validateParameterStructure(param *parser.Parameter, path string, result *ValidationResult) {
	if v.ignored {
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
	v.validatePathParamRequired(param, path, result)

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

	// What else describes a querystring parameter is validateQueryStringParam's to say.
	if param.In == parser.ParamInQueryString && known {
		if entries := v.contentEntries(param.Content, path); entries > 1 {
			v.addContentCountError(result, "Parameter", entries, path, "#parameter-object")
		}
		return
	}
	v.validateSchemaOrContent("Parameter", param.Schema, param.Content, path, "#parameter-object", result)
	if known && param.Schema != nil && param.Style != "" {
		v.validateParameterStyle(param, path, result)
	}
}

// validatePathParamRequired checks that a parameter with `in: path` has
// `required: true`.
func (v *Validator) validatePathParamRequired(param *parser.Parameter, path string, result *ValidationResult) {
	if paramutil.NeedsRequiredTrue(param) {
		v.addStructureError(result, path, "Path parameters must have required: true", "#parameter-object", "required", nil)
	}
}

// validateHeaderStructure checks the fields of an OAS 3.x Header Object, which
// follows the structure of a parameter with `in: header`.
func (v *Validator) validateHeaderStructure(header *parser.Header, path string, result *ValidationResult) {
	if v.ignored {
		return
	}
	v.validateSchemaOrContent("Header", header.Schema, header.Content, path, "#header-object", result)
	// "`style`, if used, MUST be limited to `simple`": from 3.0.4 and 3.1.1 in these
	// words, and before that as what is applicable to a location of header.
	if header.Schema != nil && header.Style != "" {
		if styles := paramutil.Styles(parser.ParamInHeader, v.oasVersion); !slices.Contains(styles, header.Style) {
			v.addStyleError(result, "a Header Object", header.Style, styles, path, "#header-object")
		}
	}
}

// validateSchemaOrContent checks that an object is described by a schema or by a
// content map with one entry, and not by both. A content map written empty is
// there, and has no entry.
func (v *Validator) validateSchemaOrContent(object string, schema *parser.Schema, content map[string]*parser.MediaType, path, anchor string, result *ValidationResult) {
	switch {
	case schema == nil && content == nil:
		// The wrong type for content is reported as that, and leaves it empty.
		if !v.typeFaults.Has(path + ".content") {
			v.addStructureError(result, path, object+" must have either a schema or content", anchor, "schema", nil)
		}
	case schema != nil && content != nil:
		v.addStructureError(result, path, object+" must not have both schema and content", anchor, "", nil)
		return
	}
	if content == nil {
		return
	}
	if entries := v.contentEntries(content, path); entries != 1 {
		v.addContentCountError(result, object, entries, path, anchor)
	}
}

// contentEntries returns how many entries the document wrote in the content map
// of the object at path. An entry of the wrong type is one, though the parser
// leaves it out of the map.
func (v *Validator) contentEntries(content map[string]*parser.MediaType, path string) int {
	if v.typeFaults == nil {
		return len(content)
	}
	return len(content) + v.typeFaults.Entries(path+".content")
}

func (v *Validator) addContentCountError(result *ValidationResult, object string, entries int, path, anchor string) {
	v.addStructureError(result, path,
		fmt.Sprintf("%s content must have exactly one entry, not %d", object, entries), anchor, "content", nil)
}

// validateParameterStyle checks that the style of a parameter is one the Style
// Values table gives its location. Whether the schema's type suits the style is not
// looked into.
//
// "Combinations not represented in this table are not permitted" came with OAS
// 3.2. Before that no sentence forbids a style, even one the version does not
// define, so it is a warning.
func (v *Validator) validateParameterStyle(param *parser.Parameter, path string, result *ValidationResult) {
	styles := paramutil.Styles(param.In, v.oasVersion)
	if slices.Contains(styles, param.Style) {
		return
	}
	object := "a parameter with in: " + param.In
	if v.oasVersion >= parser.OASVersion320 {
		v.addStyleError(result, object, param.Style, styles, path, "#parameter-object")
		return
	}
	v.addWarning(result, path,
		fmt.Sprintf("style %s is not defined for %s, so how its value is sent is unknown; the styles defined for it are: %s", describeValue(param.Style), object, strings.Join(styles, ", ")),
		withSpecRef(v.specRef("#style-values")), withField("style"), withValue(cutText(param.Style)))
}

func (v *Validator) addStyleError(result *ValidationResult, object, style string, styles []string, path, anchor string) {
	v.addStructureError(result, path,
		fmt.Sprintf("style %s is not permitted on %s; it must be one of: %s", describeValue(style), object, strings.Join(styles, ", ")),
		anchor, "style", cutText(style))
}

// responseDescriptionRequired reports whether a Response Object must have a
// description. OAS 3.2 made it optional.
func responseDescriptionRequired(version parser.OASVersion) bool {
	return version < parser.OASVersion320
}

// validateResponseStructure checks the fields of a Response Object. An empty
// description is one.
func (v *Validator) validateResponseStructure(response *parser.Response, path string, result *ValidationResult) {
	if v.ignored || response.HasDescription() || !responseDescriptionRequired(v.oasVersion) {
		return
	}
	v.addStructureError(result, path, "Response must have a description", "#response-object", "description", nil)
}

// addStructureError reports a fault in an object's own fields. A field the parser
// left empty because its value has the wrong type has been reported as that, so
// it is not also called missing, and neither are the fields of an object whose own
// value has the wrong type. In a document parsed with $ref resolution the
// value was reported where it was written, and a copy of the object says missing.
func (v *Validator) addStructureError(result *ValidationResult, path, message, anchor, field string, value any) {
	if v.typeFaults != nil && (v.typeFaults.Has(path) || v.typeFaults.Has(path+"."+field)) {
		return
	}
	// The copy keeps path from escaping, so a caller whose object has no fault can
	// build it without allocating.
	v.addError(result, strings.Clone(path), message, withSpecRef(v.specRef(anchor)), withField(field), withValue(value))
}
