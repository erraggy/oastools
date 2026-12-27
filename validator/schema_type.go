// schema_type.go holds the rules for the `type` keyword: which names it takes,
// and in what form. JSON Schema states them, and an OAS 2.0 Parameter, Header or
// Items Object, which carries its `type` itself, narrows them.

package validator

import (
	"fmt"
	"github.com/erraggy/oastools/internal/stringutil"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// The names `type` takes, by the object holding it.
var (
	// jsonTypeNames are the names JSON Schema defines, in draft 4 (OAS 2.0) and
	// in 2020-12 (OAS 3.1 and later) alike.
	jsonTypeNames = []string{"array", "boolean", "integer", "null", "number", "object", "string"}
	// oas30TypeNames leave out "null", which OAS 3.0 does not support.
	oas30TypeNames = []string{"array", "boolean", "integer", "number", "object", "string"}
	// oas2ItemTypeNames are for an OAS 2.0 Items Object, Header Object and
	// non-body parameter. A parameter in formData may also be a file.
	oas2ItemTypeNames     = []string{"array", "boolean", "integer", "number", "string"}
	oas2FormDataTypeNames = []string{"array", "boolean", "file", "integer", "number", "string"}
)

// typeNameFile is the type OAS 2.0 adds for a file.
const typeNameFile = "file"

// maxTypeEntriesChecked is how many entries of a `type` list are read. A valid
// list holds each of the seven names at most once, so a longer list has a fault
// among its first eight entries, and one list repeated by alias costs no more
// than eight errors at each use.
const maxTypeEntriesChecked = 8

// validateSchemaType reports a Schema Object's `type` that is not the name of a
// type or, at OAS 2.0 and from OAS 3.1, a list of one or more names without
// repeats. depth is 0 for a schema that no other schema holds.
//
// At OAS 3.0 "null" and a list are left to validateOAS30Type.
//
// Like the validator's other rules for a schema, these do not read `$schema` or
// `jsonSchemaDialect`.
func (v *Validator) validateSchemaType(schema *parser.Schema, path string, depth int, result *ValidationResult) {
	if schema.Type == nil || v.ignored {
		return
	}

	switch t := schema.Type.(type) {
	case string:
		names := jsonTypeNames
		if isOAS30x(v.oasVersion) {
			if t == "null" {
				return
			}
			names = oas30TypeNames
		}
		// The root of a response's schema may be a file, and a response reaches a
		// definition through a $ref.
		if t == typeNameFile && depth == 0 && v.oasVersion == parser.OASVersion20 {
			return
		}
		if !slices.Contains(names, t) {
			v.addTypeNameError(result, path+".type", t, names, "#schema-object")
		}
	case []any:
		validateTypeList(v, t, path, result)
	case []string:
		validateTypeList(v, t, path, result)
	default:
		v.addTypeError(result, path+".type",
			fmt.Sprintf(`"type" is %s; it must be the name of a type`, describeValue(t)), t, "#schema-object")
	}
}

// validateTypeList checks a `type` written as a list, which a document built in
// Go may hold as a []string.
func validateTypeList[T any](v *Validator, list []T, path string, result *ValidationResult) {
	if isOAS30x(v.oasVersion) {
		return
	}
	if len(list) == 0 {
		v.addTypeError(result, path+".type",
			`"type" is an empty list; it must name at least one type`, nil, "#schema-object")
		return
	}

	list = list[:min(len(list), maxTypeEntriesChecked)]
	for i, entry := range list {
		entryPath := path + ".type" + schemautil.IndexSuffix(i)
		name, isString := any(entry).(string)
		switch {
		case !isString:
			message := fmt.Sprintf(`"type" lists %s; each entry must be the name of a type`, describeValue(entry))
			if any(entry) == nil {
				message += `. To admit null, write it in quotes: "null"`
			}
			v.addTypeError(result, entryPath, message, entry, "#schema-object")
		case typeListed(list[:i], name):
			v.addTypeError(result, entryPath,
				fmt.Sprintf(`"type" lists %s more than once; remove the repeat`, describeValue(name)), name, "#schema-object")
		case !slices.Contains(jsonTypeNames, name):
			v.addTypeNameError(result, entryPath, name, jsonTypeNames, "#schema-object")
		}
	}
}

// typeListed reports whether list holds name.
func typeListed[T any](list []T, name string) bool {
	return slices.ContainsFunc(list, func(entry T) bool {
		text, isString := any(entry).(string)
		return isString && text == name
	})
}

// validateOAS2ObjectType checks the `type` an OAS 2.0 object carries itself. The
// caller reports an object with no type as that.
func (v *Validator) validateOAS2ObjectType(name string, names []string, path, anchor string, result *ValidationResult) {
	if name == "" || slices.Contains(names, name) {
		return
	}
	v.addTypeNameError(result, path+".type", name, names, anchor)
}

// validateOAS2ParameterType checks the `type` of an OAS 2.0 parameter that is not
// a body parameter.
func (v *Validator) validateOAS2ParameterType(param *parser.Parameter, path string, result *ValidationResult) {
	switch {
	case param.In == parser.ParamInFormData:
		v.validateOAS2ObjectType(param.Type, oas2FormDataTypeNames, path, "#parameter-object", result)
	case param.Type == typeNameFile:
		v.addTypeError(result, path+".type",
			`"type" is "file", which only a parameter with in: formData may have`, param.Type, "#parameter-object")
	default:
		v.validateOAS2ObjectType(param.Type, oas2ItemTypeNames, path, "#parameter-object", result)
	}
}

// validateOAS2BodySchema validates the schema of an OAS 2.0 body parameter.
func (v *Validator) validateOAS2BodySchema(schema *parser.Schema, path string, result *ValidationResult) {
	if schema == nil || v.isReference(schema.Ref, path) {
		return // whatever stands beside a $ref is ignored
	}
	if schema.Type == typeNameFile {
		v.addTypeError(result, path+".type",
			`"type" is "file", which a body parameter may not have; send a file with a parameter that has in: formData`,
			schema.Type, "#parameter-object")
	}
	v.validateOAS2ObjectSchema(schema, path, result)
}

// validateOAS2ObjectSchema validates the schema of an OAS 2.0 response or body
// parameter. What stands beside a $ref in it, or under a keyword OAS 2.0 does not
// have, is read by no schema rule but the one that a $ref resolves, where in a
// definition the older rules read it.
func (v *Validator) validateOAS2ObjectSchema(schema *parser.Schema, path string, result *ValidationResult) {
	v.withIgnoredSkipped(func() { v.validateSchema(schema, path, result) })
}

// addTypeNameError reports a name that is none of names.
func (v *Validator) addTypeNameError(result *ValidationResult, path, name string, names []string, anchor string) {
	v.addTypeError(result, path,
		fmt.Sprintf("%s is not a type here; it must be one of: %s", describeValue(name), strings.Join(names, ", ")), name, anchor)
}

func (v *Validator) addTypeError(result *ValidationResult, path, message string, value any, anchor string) {
	switch t := value.(type) {
	case string:
		value = cutText(t)
	case map[string]any, []any:
		value = nil // the message says what it is, and it can be any size
	}
	v.addError(result, path, message, withSpecRef(v.specRef(anchor)), withField("type"), withValue(value))
}

// describeValue says what a value is, in a few words however long it is.
func describeValue(value any) string {
	switch t := value.(type) {
	case nil:
		return "null"
	case string:
		return fmt.Sprintf("%q", cutText(t))
	case []any:
		return "a list"
	case map[string]any:
		return "an object"
	case time.Time:
		return "a date"
	}
	return cutText(equalutil.Text(value))
}

// maxQuotedText is the number of bytes of a document's text that a message quotes.
const maxQuotedText = 100

// cutPath returns a path as a message quotes it: whole, or both ends of a long
// one with "..." between them.
func cutPath(path string) string { return stringutil.QuotedPath(path) }

// cutText returns s, or the start of a long one with "..." after it.
func cutText(s string) string {
	if len(s) <= maxQuotedText {
		return s
	}
	end := maxQuotedText
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + "..."
}

// schemaDialect2020Applies reports whether a Schema Object follows JSON Schema
// 2020-12, as it does from OAS 3.1.
func schemaDialect2020Applies(version parser.OASVersion) bool {
	return version >= parser.OASVersion310
}

// validateDialectSchemas validates the schemas held by the keywords JSON Schema
// 2020-12 brought to OAS 3.1. Before that what such a keyword holds is not a
// schema.
func (v *Validator) validateDialectSchemas(schema *parser.Schema, path string, result *ValidationResult, visited map[*parser.Schema]bool, depth int) {
	if v.ignored || !schemaDialect2020Applies(v.oasVersion) {
		return
	}

	for _, child := range [...]struct {
		keyword string
		schema  *parser.Schema
	}{
		{".contains", schema.Contains},
		{".propertyNames", schema.PropertyNames},
		{".if", schema.If},
		{".then", schema.Then},
		{".else", schema.Else},
		{".contentSchema", schema.ContentSchema},
	} {
		if child.schema != nil {
			v.validateSchemaWithVisited(child.schema, path+child.keyword, result, visited, depth)
		}
	}
	for i, child := range schema.PrefixItems {
		if child != nil {
			v.validateSchemaWithVisited(child, path+".prefixItems"+schemautil.IndexSuffix(i), result, visited, depth)
		}
	}
	v.validateSchemaOrBool(schema.UnevaluatedItems, path, ".unevaluatedItems", result, visited, depth)
	v.validateSchemaOrBool(schema.UnevaluatedProperties, path, ".unevaluatedProperties", result, visited, depth)

	for _, child := range [...]struct {
		keyword string
		schemas map[string]*parser.Schema
	}{
		{".patternProperties.", schema.PatternProperties},
		{".dependentSchemas.", schema.DependentSchemas},
		{".$defs.", schema.Defs},
	} {
		if len(child.schemas) == 0 {
			continue
		}
		for _, name := range maputil.SortedKeys(child.schemas) {
			if held := child.schemas[name]; held != nil {
				v.validateSchemaWithVisited(held, path+child.keyword+name, result, visited, depth)
			}
		}
	}
}

// validateSchemaOrBool validates each schema a schema-or-bool field holds.
func (v *Validator) validateSchemaOrBool(field any, path, keyword string, result *ValidationResult, visited map[*parser.Schema]bool, depth int) {
	for i, held := range schemautil.SchemaOrBoolSchemas(field) {
		v.validateSchemaWithVisited(held, path+keyword+schemautil.IndexSuffix(i), result, visited, depth)
	}
}
