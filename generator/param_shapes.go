package generator

import (
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// schemaShape reports what the binder must know of a parameter's schema beyond
// the Go type generated for it: whether bytes in it are format binary, and
// whether it lists more types than one Go type holds. lookup returns the schema
// a $ref names, or nil. seen holds the schemas already read, which ends a cycle
// without bounding a chain of aliases; the caller passes nil.
func schemaShape(schema *parser.Schema, lookup func(ref string) *parser.Schema, seen map[*parser.Schema]bool) (binary, wide bool) {
	if schema == nil || seen[schema] {
		return false, false
	}
	if seen == nil {
		seen = make(map[*parser.Schema]bool)
	}
	seen[schema] = true
	if schema.Ref != "" {
		return schemaShape(lookup(schema.Ref), lookup, seen)
	}
	types := 0
	for _, t := range schemautil.GetSchemaTypes(schema) {
		if t != "null" {
			types++
		}
	}
	binary, wide = schema.Format == formatBinary, types > 1
	// The values a list or a map holds are converted as the parameter's own is.
	for _, held := range [...]any{schema.Items, schema.AdditionalProperties} {
		for _, inner := range schemautil.SchemaOrBoolSchemas(held) {
			innerBinary, innerWide := schemaShape(inner, lookup, seen)
			binary, wide = binary || innerBinary, wide || innerWide
		}
	}
	return binary, wide
}

// namedSchema returns the entry of schemas that ref names under prefix, or nil.
func namedSchema(schemas map[string]*parser.Schema, prefix, ref string) *parser.Schema {
	token, ok := pathutil.CutRefPrefix(ref, prefix)
	if !ok {
		return nil
	}
	if schema, found := schemas[token]; found {
		return schema
	}
	return schemas[pathutil.DecodeRefToken(token)]
}

// shapeParam records on data what the schema of an OAS 3.x parameter says.
func (cg *oas3CodeGenerator) shapeParam(data *ParamBindData, param *parser.Parameter) {
	data.AllowEmpty = param.AllowEmptyValue
	data.Binary, data.Lenient = schemaShape(param.Schema, func(ref string) *parser.Schema {
		if cg.doc.Components == nil {
			return nil
		}
		return namedSchema(cg.doc.Components.Schemas, pathutil.RefPrefixSchemas, ref)
	}, nil)
}

// shapeParam records on data what an OAS 2.0 parameter, which declares its type
// on itself, says. Nested arrays are typed as one list of strings.
func (cg *oas2CodeGenerator) shapeParam(data *ParamBindData, param *parser.Parameter) {
	data.AllowEmpty = param.AllowEmptyValue
	data.Binary = param.Format == formatBinary
	// A document built in Go may make the chain a circle.
	seen := make(map[*parser.Items]bool)
	for items := param.Items; items != nil && !seen[items]; items = items.Items {
		seen[items] = true
		data.Binary = data.Binary || items.Format == formatBinary
		data.Lenient = data.Lenient || items.Type == "array"
	}
}
