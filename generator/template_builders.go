package generator

import (
	"fmt"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// buildTypesFileData builds the template data for types.go file generation.
// This is the main entry point for template-based type generation.
func (cg *oas3CodeGenerator) buildTypesFileData() *TypesFileData {
	data := &TypesFileData{}

	// Process schemas from components
	schemas := cg.collectSchemas()

	// Build type definitions
	for _, entry := range schemas {
		typeDef := cg.buildTypeDefinition(entry.name, entry.schema)
		data.Types = append(data.Types, typeDef)
		cg.result.GeneratedTypes++
	}

	// Build header with package name and imports
	data.Header = cg.buildHeaderData(data.Types)

	return data
}

// buildHeaderData builds the header data with package name and imports.
func (cg *oas3CodeGenerator) buildHeaderData(types []TypeDefinition) HeaderData {
	imports := make(map[string]bool)

	addJSONImports(types, imports)
	if cg.doc.Components != nil && cg.doc.Components.Schemas != nil {
		for _, schema := range cg.doc.Components.Schemas {
			if needsTimeImport(schema) {
				imports["time"] = true
			}
		}
	}

	// Convert to sorted slice
	importList := maputil.SortedKeys(imports)

	return HeaderData{
		PackageName: cg.result.PackageName,
		Imports:     importList,
	}
}

// addJSONImports records the imports that the JSON methods of types need.
func addJSONImports(types []TypeDefinition, imports map[string]bool) {
	for _, t := range types {
		if t.OneOf != nil || t.AllOf != nil && len(t.AllOf.EmbeddedJSON) > 0 {
			imports["encoding/json"] = true
			imports["fmt"] = true // taken out again where no method of the file needs it
		}
		if t.AllOf != nil && t.AllOf.HasWithout() {
			imports["strings"] = true
		}
	}
}

// buildTypeDefinition builds a TypeDefinition from a schema.
// This determines which kind of type to generate and calls the appropriate builder.
func (cg *oas3CodeGenerator) buildTypeDefinition(name string, schema *parser.Schema) TypeDefinition {
	typeName := toTypeName(name)

	// Handle $ref - creates alias
	if schema.Ref != "" {
		return cg.buildAliasTypeDefinition(typeName, schema)
	}

	// Determine schema type
	schemaType := getSchemaType(schema)

	switch schemaType {
	case "object":
		return cg.buildStructTypeDefinition(typeName, name, schema)

	case "array":
		return cg.buildArrayAliasTypeDefinition(typeName, schema)

	case "string":
		// Check for enum
		if len(schema.Enum) > 0 {
			return cg.buildEnumTypeDefinition(typeName, schema)
		}
		return cg.buildStringAliasTypeDefinition(typeName, schema)

	case "integer":
		return cg.buildIntegerAliasTypeDefinition(typeName, schema)

	case "number":
		return cg.buildNumberAliasTypeDefinition(typeName, schema)

	case "boolean":
		return cg.buildBooleanAliasTypeDefinition(typeName, schema)

	default:
		// Handle allOf, oneOf, anyOf
		if len(schemautil.Members(schema.AllOf)) > 0 {
			return cg.buildAllOfTypeDefinition(typeName, name, schema)
		}
		if len(schemautil.Members(schema.OneOf)) > 0 || len(schemautil.Members(schema.AnyOf)) > 0 {
			return cg.buildOneOfTypeDefinition(typeName, name, schema)
		}
		// Default to any
		return cg.buildAnyAliasTypeDefinition(typeName)
	}
}

// buildStructTypeDefinition builds a struct type definition from an object schema.
func (cg *oas3CodeGenerator) buildStructTypeDefinition(typeName, originalName string, schema *parser.Schema) TypeDefinition {
	structData := &StructData{
		TypeName:     typeName,
		OriginalName: originalName,
	}

	// Set comment
	if schema.Description != "" {
		structData.Comment = cleanDescription(schema.Description)
	}

	// Build fields from properties
	if schema.Properties != nil {
		propNames := maputil.SortedKeys(schema.Properties)

		// Track used field names to avoid duplicates (e.g., @id and id both become Id)
		usedFieldNames := make(map[string]int)

		for _, propName := range propNames {
			propSchema := schema.Properties[propName]
			if propSchema == nil {
				continue
			}

			field := cg.buildFieldData(propName, propSchema, isRequired(schema.Required, propName))

			// Check for self-reference (recursive type) - needs pointer indirection
			// e.g., type UserGroup struct { Children UserGroup } is invalid, needs *UserGroup
			if (field.Type == typeName || isSelfReference(propSchema, typeName)) &&
				!strings.HasPrefix(field.Type, "*") &&
				!strings.HasPrefix(field.Type, "[]") {
				field.Type = "*" + field.Type
			}

			// Handle duplicate field names (e.g., @id and id both become Id)
			baseName := field.Name
			if count, exists := usedFieldNames[baseName]; exists {
				// Append suffix to make unique
				field.Name = fmt.Sprintf("%s%d", baseName, count+1)
			}
			usedFieldNames[baseName]++

			structData.Fields = append(structData.Fields, field)
		}
	}

	// Handle additionalProperties
	if schema.AdditionalProperties != nil {
		var addPropsType string
		switch addProps := schema.AdditionalProperties.(type) {
		case *parser.Schema:
			addPropsType = cg.schemaToGoType(addProps, true)
		case map[string]any:
			addPropsType = schemaTypeFromMap(addProps)
		case bool:
			if addProps {
				addPropsType = "any"
			}
			// If false, don't add AdditionalProperties field
		default:
			// Unknown type, default to any
			addPropsType = "any"
		}
		// Only set HasAdditionalProps if we have a valid type
		if addPropsType != "" {
			structData.HasAdditionalProps = true
			structData.AdditionalPropsType = addPropsType
			cg.result.limit.build(len(addPropsType))
		}
	}

	return TypeDefinition{
		Kind:   "struct",
		Struct: structData,
	}
}

// buildFieldData builds field data for a struct field.
func (cg *oas3CodeGenerator) buildFieldData(propName string, propSchema *parser.Schema, required bool) FieldData {
	goType := cg.schemaToGoType(propSchema, required)
	fieldName := toFieldName(propName)

	jsonTag := propName
	if !required {
		jsonTag += ",omitempty"
		// omitempty keeps every struct, and a union that is not set is no value of
		// its schema.
		// With pointers the type is another one, which omitempty leaves out.
		if cg.unions.methods[goType] {
			jsonTag += ",omitzero"
		}
	}

	// Build struct tags
	tags := fmt.Sprintf("json:%q", jsonTag)
	if cg.g.IncludeValidation {
		if validateTag := cg.buildValidateTag(propSchema, required); validateTag != "" {
			tags += fmt.Sprintf(" validate:%q", validateTag)
		}
	}

	field := FieldData{
		Name: fieldName,
		Type: goType,
		Tags: tags,
	}

	if propSchema.Description != "" {
		field.Comment = cleanDescription(propSchema.Description)
	}
	cg.result.limit.build(len(field.Name) + len(field.Type) + len(field.Tags) + len(field.Comment))

	return field
}

// buildEnumTypeDefinition builds an enum type definition from a string schema with enum values.
func (cg *oas3CodeGenerator) buildEnumTypeDefinition(typeName string, schema *parser.Schema) TypeDefinition {
	enumData := &EnumData{
		TypeName: typeName,
		BaseType: "string",
	}

	if schema.Description != "" {
		enumData.Comment = cleanDescription(schema.Description)
	}

	// Build enum values
	for _, enumVal := range enumTexts(schema.Enum, cg.result.limit) {
		enumName := typeName + toFieldName(enumVal)
		cg.result.limit.build(len(enumName) + len(enumVal))
		enumData.Values = append(enumData.Values, EnumValueData{
			ConstName: enumName,
			Type:      typeName,
			Value:     enumVal,
		})
	}

	return TypeDefinition{
		Kind: "enum",
		Enum: enumData,
	}
}

// buildAliasTypeDefinition builds a type alias from a $ref schema.
func (cg *oas3CodeGenerator) buildAliasTypeDefinition(typeName string, schema *parser.Schema) TypeDefinition {
	refType := cg.resolveRef(schema.Ref)

	aliasData := &AliasData{
		TypeName:   typeName,
		TargetType: refType,
		Comment:    fmt.Sprintf("is an alias for %s.", refType),
		IsDefined:  false,
	}
	cg.result.limit.build(2 * len(refType))

	return TypeDefinition{
		Kind:  kindAlias,
		Alias: aliasData,
	}
}

// buildArrayAliasTypeDefinition builds a defined type (not alias) for array types.
func (cg *oas3CodeGenerator) buildArrayAliasTypeDefinition(typeName string, schema *parser.Schema) TypeDefinition {
	itemType := cg.getArrayItemType(schema)

	aliasData := &AliasData{
		TypeName:   typeName,
		TargetType: "[]" + itemType,
		IsDefined:  true, // Arrays use defined types, not type aliases
	}
	cg.result.limit.build(len(itemType))

	if schema.Description != "" {
		aliasData.Comment = cleanDescription(schema.Description)
	}

	return TypeDefinition{
		Kind:  kindAlias,
		Alias: aliasData,
	}
}

// buildStringAliasTypeDefinition builds a type alias for string types.
func (cg *oas3CodeGenerator) buildStringAliasTypeDefinition(typeName string, schema *parser.Schema) TypeDefinition {
	goType := stringFormatToGoType(schema.Format)

	aliasData := &AliasData{
		TypeName:   typeName,
		TargetType: goType,
		IsDefined:  false,
	}

	if schema.Description != "" {
		aliasData.Comment = cleanDescription(schema.Description)
	}

	return TypeDefinition{
		Kind:  kindAlias,
		Alias: aliasData,
	}
}

// buildIntegerAliasTypeDefinition builds a type alias for integer types.
func (cg *oas3CodeGenerator) buildIntegerAliasTypeDefinition(typeName string, schema *parser.Schema) TypeDefinition {
	goType := integerFormatToGoType(schema.Format)

	aliasData := &AliasData{
		TypeName:   typeName,
		TargetType: goType,
		IsDefined:  false,
	}

	if schema.Description != "" {
		aliasData.Comment = cleanDescription(schema.Description)
	}

	return TypeDefinition{
		Kind:  kindAlias,
		Alias: aliasData,
	}
}

// buildNumberAliasTypeDefinition builds a type alias for number types.
func (cg *oas3CodeGenerator) buildNumberAliasTypeDefinition(typeName string, schema *parser.Schema) TypeDefinition {
	goType := numberFormatToGoType(schema.Format)

	aliasData := &AliasData{
		TypeName:   typeName,
		TargetType: goType,
		IsDefined:  false,
	}

	if schema.Description != "" {
		aliasData.Comment = cleanDescription(schema.Description)
	}

	return TypeDefinition{
		Kind:  kindAlias,
		Alias: aliasData,
	}
}

// buildBooleanAliasTypeDefinition builds a type alias for boolean types.
func (cg *oas3CodeGenerator) buildBooleanAliasTypeDefinition(typeName string, schema *parser.Schema) TypeDefinition {
	aliasData := &AliasData{
		TypeName:   typeName,
		TargetType: goTypeBool,
		IsDefined:  false,
	}

	if schema.Description != "" {
		aliasData.Comment = cleanDescription(schema.Description)
	}

	return TypeDefinition{
		Kind:  kindAlias,
		Alias: aliasData,
	}
}

// buildAnyAliasTypeDefinition builds a type alias for any/unknown types.
func (cg *oas3CodeGenerator) buildAnyAliasTypeDefinition(typeName string) TypeDefinition {
	aliasData := &AliasData{
		TypeName:   typeName,
		TargetType: "any",
		IsDefined:  false,
	}

	return TypeDefinition{
		Kind:  kindAlias,
		Alias: aliasData,
	}
}

// buildAllOfTypeDefinition builds a struct type definition for allOf composition.
func (cg *oas3CodeGenerator) buildAllOfTypeDefinition(typeName, originalName string, schema *parser.Schema) TypeDefinition {
	allOfData := &AllOfData{
		TypeName: typeName,
		Comment:  "combines multiple schemas.",
	}

	for _, subSchema := range schema.AllOf {
		if subSchema == nil {
			continue
		}
		if subSchema.Ref != "" {
			// Embedded type
			refType := cg.resolveRef(subSchema.Ref)
			cg.result.limit.build(len(refType))
			allOfData.EmbeddedTypes = append(allOfData.EmbeddedTypes, refType)
		} else if subSchema.Properties != nil {
			// Inline properties
			propNames := maputil.SortedKeys(subSchema.Properties)

			for _, propName := range propNames {
				propSchema := subSchema.Properties[propName]
				if propSchema == nil {
					continue
				}
				field := cg.buildFieldData(propName, propSchema, isRequired(subSchema.Required, propName))
				// Go refuses a struct with a field of its own type
				if field.Type == typeName {
					field.Type = "*" + field.Type
				}
				if cg.unions.methods[typeName] {
					field.Name = besideJSONMethods(field.Name)
				}
				allOfData.Fields = append(allOfData.Fields, field)
			}
		}
	}

	// The embedded type keeps its Go name. Only a selector that would be a
	// JSON method name needs to become an explicitly named field.
	if cg.unions.methods[typeName] {
		for _, name := range allOfData.EmbeddedTypes {
			field := besideJSONMethods(name)
			if field == name {
				continue
			}
			for slices.ContainsFunc(allOfData.Fields, func(f FieldData) bool { return f.Name == field }) {
				field += "_"
			}
			if allOfData.fieldNames == nil {
				allOfData.fieldNames = make(map[string]string)
			}
			cg.result.limit.build(len(field))
			allOfData.fieldNames[name] = field
		}
	}

	cg.setEmbeddedJSON(allOfData, schema, "components.schemas."+originalName)

	return TypeDefinition{
		Kind:  "allof",
		AllOf: allOfData,
	}
}

// besideJSONMethods returns the name of a field for a type that has JSON methods,
// since Go refuses a field and a method of one name.
func besideJSONMethods(name string) string {
	if name == "MarshalJSON" || name == "UnmarshalJSON" {
		return name + "_"
	}
	return name
}

// buildOneOfTypeDefinition builds a struct type definition for oneOf/anyOf union types.
func (cg *oas3CodeGenerator) buildOneOfTypeDefinition(typeName, originalName string, schema *parser.Schema) TypeDefinition {
	oneOfData := &OneOfData{
		TypeName: typeName,
		Comment:  "represents a union type.",
	}

	schemas := unionMembers(schema)
	hasDiscriminator := schema.Discriminator != nil && schema.Discriminator.PropertyName != ""
	if hasDiscriminator {
		// Counted before the field name is made from it, once for each union.
		cg.result.limit.build(len(schema.Discriminator.PropertyName))
		oneOfData.Discriminator = schema.Discriminator.PropertyName
		oneOfData.DiscriminatorField = besideJSONMethods(toFieldName(schema.Discriminator.PropertyName))
		oneOfData.DiscriminatorJSONName = schema.Discriminator.PropertyName
		oneOfData.HasUnmarshal = true
	}

	// Build variants
	seen := make(map[string]bool, len(schemas))
	fields := make([]string, 0, len(schemas)) // the field of each schema
	for i, subSchema := range schemas {
		if subSchema.Ref != "" {
			refType := cg.resolveRef(subSchema.Ref)
			fields = append(fields, refType)
			if seen[refType] {
				continue // one type, one field
			}
			seen[refType] = true
			cg.result.limit.build(2 * len(refType))
			// Keep the original variant identity for discriminator mappings,
			// recursive-type analysis and the type of a new value. Rename only
			// its field when the union will declare a method of that name.
			if refType == "MarshalJSON" || hasDiscriminator && refType == "UnmarshalJSON" {
				field := besideJSONMethods(refType)
				if field == oneOfData.DiscriminatorField {
					field += "_"
				}
				if oneOfData.fieldNames == nil {
					oneOfData.fieldNames = make(map[string]string)
				}
				cg.result.limit.build(len(field))
				oneOfData.fieldNames[refType] = field
			}
			oneOfData.Variants = append(oneOfData.Variants, OneOfVariant{
				Name: refType,
				Type: "*" + refType,
			})
		} else {
			fields = append(fields, fmt.Sprintf("Variant%d", i))
			oneOfData.Variants = append(oneOfData.Variants, OneOfVariant{
				Name: fields[i],
				Type: "any",
			})
		}
	}

	path := "components.schemas." + originalName
	if hasDiscriminator {
		cg.setDiscriminatorCases(oneOfData, schemas, fields, schema.Discriminator, path)
	}

	message := "union types (oneOf/anyOf) are generated as structs with pointer fields"
	if !hasDiscriminator {
		message += "; this one has no discriminator, so reading JSON sets none of them"
	}
	cg.addIssue(path, message, SeverityInfo)

	return TypeDefinition{
		Kind:  "oneof",
		OneOf: oneOfData,
	}
}

// enumTexts returns the text of each member of an enum, once each and in the
// order written. The number 1000000 and the string "1000000" have one text, and
// a constant can be declared once. The texts are held to limit together.
func enumTexts(enum []any, limit *outputLimit) []string {
	texts := make([]string, 0, len(enum))
	seen := make(map[string]struct{}, len(enum))
	size := 0
	for _, member := range enum {
		text, isText := member.(string)
		if !isText {
			// By itself first, as it may be one the enum repeats.
			limit.holdValue(0, member)
			text = equalutil.Text(member)
		}
		if _, repeated := seen[text]; repeated {
			continue
		}
		size += len(text)
		limit.hold(size)
		seen[text] = struct{}{}
		texts = append(texts, text)
	}
	return texts
}
