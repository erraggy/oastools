package builder

import (
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/erraggy/oastools/parser"
)

const (
	strUUID  = "uuid"
	strInt32 = "int32"
	strInt64 = "int64"
)

// generateSchema converts a Go type to an OpenAPI schema.
func (b *Builder) generateSchema(v any) *parser.Schema {
	if v == nil {
		return &parser.Schema{} // Empty schema for nil
	}

	t := reflect.TypeOf(v)
	return b.generateSchemaFromType(t)
}

// generateSchemaInternal generates a schema with a custom name override.
func (b *Builder) generateSchemaInternal(v any, nameOverride string) *parser.Schema {
	if v == nil {
		return &parser.Schema{}
	}

	t := reflect.TypeOf(v)
	return b.generateSchemaFromTypeWithName(t, nameOverride)
}

// generateSchemaFromType generates a schema from a reflect.Type.
func (b *Builder) generateSchemaFromType(t reflect.Type) *parser.Schema {
	return b.generateSchemaFromTypeWithName(t, "")
}

// generateSchemaFromTypeWithName generates a schema with optional name override.
func (b *Builder) generateSchemaFromTypeWithName(t reflect.Type, nameOverride string) *parser.Schema {
	// Dereference pointers
	isPointer := false
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
		isPointer = true
	}

	// Special types such as time.Time have fixed schemas and are never named.
	if specialSchema := b.generateSpecialTypeSchema(t); specialSchema != nil {
		if isPointer {
			b.admitNull(specialSchema)
		}
		return specialSchema
	}

	// Generate schema based on kind
	var schema *parser.Schema
	switch t.Kind() {
	case reflect.Struct:
		if ref := b.structComponentRef(t, nameOverride); ref != nil {
			return ref
		}
		// An anonymous struct with no name is written inline at each use.
		schema = b.generateStructSchema(t)

	case reflect.Slice, reflect.Array:
		schema = b.generateArraySchema(t)

	case reflect.Map:
		schema = b.generateMapSchema(t)

	default:
		schema = b.generatePrimitiveSchema(t)
	}

	// A pointer to a named struct is a bare $ref, returned above.
	if isPointer && schema != nil {
		b.admitNull(schema)
	}

	return schema
}

// structComponentRef returns a $ref to the named schema for struct type t,
// generating and registering the schema the first time t is met. It returns
// nil for an anonymous struct nothing names, which is written inline.
//
// The name is decided once, from the first of: nameOverride, the type name
// function,
// then (for a named type) the naming function, template or strategy. It is
// reserved before t's fields are generated, so a field reaching t refers to it.
func (b *Builder) structComponentRef(t reflect.Type, nameOverride string) *parser.Schema {
	cache := b.schemaCache
	if name, ok := cache.nameOf(t); ok {
		if name == "" {
			return &parser.Schema{}
		}
		return b.refToSchema(name)
	}

	name, explicit := nameOverride, nameOverride != ""
	if !explicit && b.namer.typeFn != nil {
		name, explicit = b.namer.typeFn(t)
	}
	var ctx SchemaNameContext
	if !explicit {
		if t.Name() == "" {
			return nil
		}
		ctx = b.namer.buildContext(t)
		name = b.namer.nameFor(ctx)
	}

	if name == "" {
		cache.pointAt(t, "")
		b.errors = append(b.errors, &BuilderError{
			Component: ComponentSchema,
			Message:   "empty schema name for type " + describeType(t),
		})
		return &parser.Schema{}
	}
	if holder := b.schemaNameHolder(name, nameOverride != ""); holder != nil {
		// A derived name falls back to one qualified by the package path.
		if explicit {
			return b.refuseSchemaName(t, name, holder)
		}
		name = ctx.PackagePathSanitized + "_" + ctx.TypeSanitized
		if holder := b.schemaNameHolder(name, false); holder != nil {
			return b.refuseSchemaName(t, name, holder)
		}
	}

	cache.reserve(t, name)
	b.schemas[name] = b.generateStructSchema(t)
	// A name folded earlier is a schema of its own again, so a reference to it
	// stays as written.
	delete(b.schemaAliases, name)
	return b.refToSchema(name)
}

// schemaNameHolder returns the type holding name, or nil if none does. A name
// deduplication folded into another stays held, except that RegisterTypeAs
// (registeredAs) may take it: its holder then refers to the name it was folded
// into.
func (b *Builder) schemaNameHolder(name string, registeredAs bool) reflect.Type {
	holder := b.schemaCache.holder(name)
	if holder == nil || !registeredAs {
		return holder
	}
	if target, folded := b.schemaAliases[name]; folded {
		if _, kept := b.schemas[name]; !kept {
			b.schemaCache.pointAt(holder, target)
			return nil
		}
	}
	return holder
}

// refuseSchemaName records that t cannot have name because holder has it, and
// returns a $ref to name so generation can continue. The build then fails.
func (b *Builder) refuseSchemaName(t reflect.Type, name string, holder reflect.Type) *parser.Schema {
	b.schemaCache.pointAt(t, name)
	b.errors = append(b.errors, &BuilderError{
		Component: ComponentSchema,
		Path:      name,
		Message:   "name used by both " + describeType(holder) + " and " + describeType(t),
	})
	return b.refToSchema(name)
}

// describeType names t in an error, with its full package path so two types
// from packages with the same base name read differently.
func describeType(t reflect.Type) string {
	if pkg := t.PkgPath(); pkg != "" {
		return pkg + "." + t.Name()
	}
	return t.String()
}

// generateSpecialTypeSchema handles special types like time.Time
func (b *Builder) generateSpecialTypeSchema(t reflect.Type) *parser.Schema {
	// Handle time.Time
	if t == reflect.TypeOf(time.Time{}) {
		return &parser.Schema{
			Type:   "string",
			Format: "date-time",
		}
	}

	// Handle uuid.UUID (check by type name since we don't want to import the uuid package)
	if t.String() == "uuid.UUID" {
		return &parser.Schema{
			Type:   "string",
			Format: strUUID,
		}
	}

	return nil
}

// generateStructSchema reflects on a struct type to generate an object schema.
func (b *Builder) generateStructSchema(t reflect.Type) *parser.Schema {
	properties := make(map[string]*parser.Schema)
	var required []string

	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)

		// Skip unexported fields
		if !field.IsExported() {
			continue
		}

		// Handle embedded structs
		if field.Anonymous {
			embeddedSchema := b.generateSchemaFromType(field.Type)
			// Skip if nil schema was returned
			if embeddedSchema == nil {
				continue
			}
			// If embedded schema is a ref, resolve it for inlining
			if embeddedSchema.Ref != "" {
				// Get the referenced schema and merge its properties. A
				// schema a document wrote blank holds nil, with nothing to
				// merge.
				refName := extractRefName(embeddedSchema.Ref)
				if refSchema := b.schemas[refName]; refSchema != nil {
					for propName, propSchema := range refSchema.Properties {
						if _, exists := properties[propName]; !exists {
							properties[propName] = propSchema
						}
					}
					for _, req := range refSchema.Required {
						if !slices.Contains(required, req) {
							required = append(required, req)
						}
					}
				}
			} else if embeddedSchema.Properties != nil {
				// Inline the properties
				for propName, propSchema := range embeddedSchema.Properties {
					if _, exists := properties[propName]; !exists {
						properties[propName] = propSchema
					}
				}
				for _, req := range embeddedSchema.Required {
					if !slices.Contains(required, req) {
						required = append(required, req)
					}
				}
			}
			continue
		}

		// Parse json tag for field name and options
		jsonTag := field.Tag.Get("json")
		if jsonTag == "-" {
			continue // Explicitly excluded
		}

		name, jsonOpts := parseJSONTag(jsonTag)
		if name == "" {
			name = field.Name
		}

		// Generate schema for field type
		fieldSchema := b.generateSchemaFromType(field.Type)

		// Apply oas tag customizations
		oasTag := field.Tag.Get("oas")
		if oasTag != "" {
			fieldSchema = b.applyOASTag(fieldSchema, oasTag, t, field)
		}

		// Apply custom field processor if set
		if b.schemaFieldProcessor != nil {
			fieldSchema = b.schemaFieldProcessor(fieldSchema, field)
		}
		if oasTag != "" || b.schemaFieldProcessor != nil {
			fieldSchema = wrapRef(fieldSchema, b.version)
		}
		// A processor that returns no schema leaves the field out.
		if fieldSchema == nil {
			continue
		}

		properties[name] = fieldSchema

		// Determine if required
		if isFieldRequired(field, jsonOpts) {
			required = append(required, name)
		}
	}

	return &parser.Schema{
		Type:       "object",
		Properties: properties,
		Required:   required,
	}
}

// generateArraySchema generates a schema for slice/array types.
func (b *Builder) generateArraySchema(t reflect.Type) *parser.Schema {
	elemType := t.Elem()
	itemsSchema := b.generateSchemaFromType(elemType)

	return &parser.Schema{
		Type:  "array",
		Items: itemsSchema,
	}
}

// generateMapSchema generates a schema for map types.
func (b *Builder) generateMapSchema(t reflect.Type) *parser.Schema {
	// Maps with string keys become objects with additionalProperties
	valueType := t.Elem()
	valueSchema := b.generateSchemaFromType(valueType)

	return &parser.Schema{
		Type:                 "object",
		AdditionalProperties: valueSchema,
	}
}

// generatePrimitiveSchema generates a schema for primitive types.
func (b *Builder) generatePrimitiveSchema(t reflect.Type) *parser.Schema {
	// Handle basic types
	switch t.Kind() {
	case reflect.String:
		return &parser.Schema{Type: "string"}

	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32:
		return &parser.Schema{Type: "integer", Format: strInt32}

	case reflect.Int64:
		return &parser.Schema{Type: "integer", Format: strInt64}

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32:
		return &parser.Schema{Type: "integer", Format: strInt32}

	case reflect.Uint64:
		return &parser.Schema{Type: "integer", Format: strInt64}

	case reflect.Float32:
		return &parser.Schema{Type: "number", Format: "float"}

	case reflect.Float64:
		return &parser.Schema{Type: "number", Format: "double"}

	case reflect.Bool:
		return &parser.Schema{Type: "boolean"}

	case reflect.Interface:
		// any becomes an empty schema (accepts anything)
		return &parser.Schema{}

	default:
		// Unknown type - return empty schema
		return &parser.Schema{}
	}
}

// schemaRefPrefix returns the appropriate $ref prefix based on the OAS version.
// OAS 2.0 uses "#/definitions/" while OAS 3.x uses "#/components/schemas/".
func (b *Builder) schemaRefPrefix() string {
	if b.version == parser.OASVersion20 {
		return "#/definitions/"
	}
	return "#/components/schemas/"
}

// SchemaRef returns a reference string to a named schema.
// This method returns the version-appropriate ref path:
//   - OAS 2.0: "#/definitions/{name}"
//   - OAS 3.x: "#/components/schemas/{name}"
func (b *Builder) SchemaRef(name string) string {
	return b.schemaRefPrefix() + name
}

// refToSchema creates a schema with a $ref to a named schema.
// The ref path is version-appropriate (definitions for OAS 2.0, components/schemas for OAS 3.x).
func (b *Builder) refToSchema(name string) *parser.Schema {
	return &parser.Schema{
		Ref: b.schemaRefPrefix() + name,
	}
}

// extractRefName extracts the schema name from a $ref string.
// Handles both OAS 2.0 (#/definitions/) and OAS 3.x (#/components/schemas/) formats.
func extractRefName(ref string) string {
	const oas3Prefix = "#/components/schemas/"
	const oas2Prefix = "#/definitions/"

	if strings.HasPrefix(ref, oas3Prefix) {
		return ref[len(oas3Prefix):]
	}
	if strings.HasPrefix(ref, oas2Prefix) {
		return ref[len(oas2Prefix):]
	}
	return ""
}
