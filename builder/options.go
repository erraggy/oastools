package builder

import (
	"reflect"
	"text/template"

	"github.com/erraggy/oastools/parser"
)

// BuilderOption configures a Builder instance.
// Options are applied when creating a new Builder with New(), FromDocument()
// or FromOAS2Document().
type BuilderOption func(*builderConfig)

// SchemaFieldProcessor is called for each struct field during schema generation.
// It receives the generated schema and the struct field, and returns a potentially
// modified schema. The processor is called after oastools applies any oas:"..." tags.
//
// This hook enables libraries to support custom tag formats alongside the standard
// oas:"..." tags. For example, a library could support legacy standalone tags:
//
//	type User struct {
//	    Name string `json:"name" description:"User's full name"`
//	}
//
// The processor can read these tags and apply them to the schema:
//
//	func(schema *parser.Schema, field reflect.StructField) *parser.Schema {
//	    if desc := field.Tag.Get("description"); desc != "" {
//	        schema.Description = desc
//	    }
//	    return schema
//	}
type SchemaFieldProcessor func(schema *parser.Schema, field reflect.StructField) *parser.Schema

// builderConfig holds builder configuration applied via options.
type builderConfig struct {
	namingStrategy        SchemaNamingStrategy
	namingTemplate        *template.Template
	namingFunc            SchemaNameFunc
	typeNameFunc          SchemaTypeNameFunc
	genericConfig         GenericNamingConfig
	templateError         error // Stores template parse errors for Build() to return
	semanticDeduplication bool  // Enable semantic schema deduplication
	schemaFieldProcessor  SchemaFieldProcessor
	ownedDocument         bool // FromDocument and FromOAS2Document use the given document, not a copy
}

// defaultBuilderConfig returns a new builderConfig with default values.
// The defaults produce backward-compatible behavior: SchemaNamingDefault
// produces "package.TypeName" format, and GenericNamingUnderscore replaces
// brackets with underscores.
//
// This function is used by newBuilderConfig when processing BuilderOptions.
func defaultBuilderConfig() *builderConfig {
	return &builderConfig{
		namingStrategy: SchemaNamingDefault,
		genericConfig:  DefaultGenericNamingConfig(),
	}
}

// newBuilderConfig returns the default configuration with opts applied in
// order.
func newBuilderConfig(opts []BuilderOption) *builderConfig {
	cfg := defaultBuilderConfig()
	for _, opt := range opts {
		opt(cfg)
	}
	return cfg
}

// WithSchemaNaming sets a built-in schema naming strategy.
// The default is SchemaNamingDefault which produces "package.TypeName" format.
//
// Available strategies:
//   - SchemaNamingDefault: "package.TypeName" (e.g., models.User)
//   - SchemaNamingPascalCase: "PackageTypeName" (e.g., ModelsUser)
//   - SchemaNamingCamelCase: "packageTypeName" (e.g., modelsUser)
//   - SchemaNamingSnakeCase: "package_type_name" (e.g., models_user)
//   - SchemaNamingKebabCase: "package-type-name" (e.g., models-user)
//   - SchemaNamingTypeOnly: "TypeName" (e.g., User) - may cause conflicts
//   - SchemaNamingFullPath: "full_path_TypeName" (e.g., github.com_org_models_User)
//
// Setting a naming strategy clears any previously set template or custom function.
func WithSchemaNaming(strategy SchemaNamingStrategy) BuilderOption {
	return func(cfg *builderConfig) {
		cfg.namingStrategy = strategy
		cfg.namingTemplate = nil
		cfg.namingFunc = nil
		cfg.templateError = nil
	}
}

// WithSchemaNameTemplate sets a custom Go text/template for schema naming.
// Template receives SchemaNameContext with type metadata.
// Template parse errors are returned by Build*() methods.
//
// Available template functions: pascal, camel, snake, kebab, upper, lower,
// title, sanitize, trimPrefix, trimSuffix, replace, join.
//
// Available context fields:
//   - .Type: Go type name without package (e.g., "User", "Response[T]")
//   - .TypeSanitized: Type with generic brackets replaced per GenericNamingStrategy
//   - .TypeBase: Base type name without generic parameters (e.g., "Response")
//   - .Package: Package base name (e.g., "models")
//   - .PackagePath: Full import path (e.g., "github.com/org/models")
//   - .PackagePathSanitized: PackagePath with slashes replaced
//   - .IsGeneric: Whether the type has type parameters
//   - .GenericParams: Type parameter names if IsGeneric is true
//   - .GenericParamsSanitized: Sanitized type parameter names
//   - .GenericSuffix: Formatted generic parameters portion
//   - .IsAnonymous: Always false; an anonymous struct never reaches a template
//   - .IsPointer: Always false; pointers are removed before a type is named
//   - .Kind: The reflect.Kind as a string
//
// Example:
//
//	WithSchemaNameTemplate(`{{pascal .Package}}{{pascal .Type}}`)
//
// Template parse errors are returned by BuildOAS3() or BuildOAS2().
// If template execution fails at runtime for a specific type (e.g., due to
// accessing an invalid field), the naming falls back to the default
// "package.TypeName" format silently. Ensure templates are tested with
// representative types to avoid unexpected fallback behavior.
//
// Setting a template clears any previously set custom function.
func WithSchemaNameTemplate(tmpl string) BuilderOption {
	return func(cfg *builderConfig) {
		t, err := parseSchemaNameTemplate(tmpl)
		if err != nil {
			cfg.templateError = err
			cfg.namingTemplate = nil
			return
		}
		cfg.namingTemplate = t
		cfg.namingFunc = nil
		cfg.templateError = nil
	}
}

// WithSchemaNameFunc sets a custom function for schema naming.
// Provides maximum flexibility for programmatic naming logic.
// The function receives SchemaNameContext and returns the schema name.
// It is asked about named struct types only; an anonymous struct is written
// inline unless WithSchemaTypeNameFunc names it. A name already held by a
// different type falls back to the package path qualified name, and the build
// fails if that is held too or the name is empty.
//
// Example:
//
//	WithSchemaNameFunc(func(ctx builder.SchemaNameContext) string {
//	    return strings.ToUpper(ctx.Package) + "_" + ctx.Type
//	})
//
// Setting a custom function clears any previously set template.
func WithSchemaNameFunc(fn SchemaNameFunc) BuilderOption {
	return func(cfg *builderConfig) {
		cfg.namingFunc = fn
		cfg.namingTemplate = nil
		cfg.templateError = nil
	}
}

// WithSchemaTypeNameFunc sets a function that names a struct type's schema
// from the type itself. It is asked first about each struct type the builder
// reaches, named or anonymous, with pointers removed; a name given to
// RegisterTypeAs takes precedence, and time.Time is never passed to it. A type
// it names is asked about once, and an anonymous struct it leaves inline is
// asked about at each use, so fn must give the same answer for a type every
// time. fn must not call the Builder.
//
// Returning ok=false falls back: a named type to the function, template or
// strategy, an anonymous struct to being written inline at each use. Returning
// ok=true uses name as given, and for an anonymous struct makes it a named
// schema. A name given to two different types fails the build, as does an
// empty one. A nil fn sets no function. Setting it does not clear the function
// or template, nor is it cleared by them.
//
// Example, naming each anonymous struct by a checksum of its type:
//
//	WithSchemaTypeNameFunc(func(t reflect.Type) (string, bool) {
//	    if t.Name() != "" {
//	        return "", false
//	    }
//	    return fmt.Sprintf("Anonymous_%08x", crc32.ChecksumIEEE([]byte(t.String()))), true
//	})
func WithSchemaTypeNameFunc(fn SchemaTypeNameFunc) BuilderOption {
	return func(cfg *builderConfig) {
		cfg.typeNameFunc = fn
	}
}

// WithGenericNaming sets the strategy for handling generic type names.
// The default is GenericNamingUnderscore which produces "Response_User_" format.
//
// Available strategies:
//   - GenericNamingUnderscore: "Response_User_" (default)
//   - GenericNamingOf: "ResponseOfUser"
//   - GenericNamingFor: "ResponseForUser"
//   - GenericNamingAngleBrackets: "Response<User>" (URI-encoded in $ref)
//   - GenericNamingFlattened: "ResponseUser"
func WithGenericNaming(strategy GenericNamingStrategy) BuilderOption {
	return func(cfg *builderConfig) {
		cfg.genericConfig.Strategy = strategy
	}
}

// WithGenericNamingConfig provides fine-grained control over generic type naming.
// This replaces any previous generic naming settings.
//
// Example:
//
//	WithGenericNamingConfig(builder.GenericNamingConfig{
//	    Strategy:        builder.GenericNamingOf,
//	    ParamSeparator:  "And",
//	    ApplyBaseCasing: true,
//	})
func WithGenericNamingConfig(config GenericNamingConfig) BuilderOption {
	return func(cfg *builderConfig) {
		cfg.genericConfig = config
	}
}

// WithGenericSeparator sets the separator used for generic type parameters.
// Only applies to GenericNamingUnderscore strategy.
// Default is "_".
//
// Example:
//
//	WithGenericSeparator("__")
//	// Response[User] becomes Response__User__
func WithGenericSeparator(sep string) BuilderOption {
	return func(cfg *builderConfig) {
		cfg.genericConfig.Separator = sep
	}
}

// WithGenericParamSeparator sets the separator between multiple type parameters.
// Default is "_".
//
// Example:
//
//	WithGenericParamSeparator("And")
//	// Map[string,int] with GenericNamingOf becomes MapOfStringAndOfInt
func WithGenericParamSeparator(sep string) BuilderOption {
	return func(cfg *builderConfig) {
		cfg.genericConfig.ParamSeparator = sep
	}
}

// WithGenericIncludePackage includes the import path of each type in generic
// type parameters.
// When true, Response[models.User], with models imported from
// github.com/org/models, becomes Response_github_com_org_models_User_.
// Default is false.
func WithGenericIncludePackage(include bool) BuilderOption {
	return func(cfg *builderConfig) {
		cfg.genericConfig.IncludePackage = include
	}
}

// WithGenericApplyBaseCasing applies the base naming strategy to type parameters.
// When true with SchemaNamingPascalCase, Response[user_profile] becomes ResponseOfUserProfile.
// Default is false.
func WithGenericApplyBaseCasing(apply bool) BuilderOption {
	return func(cfg *builderConfig) {
		cfg.genericConfig.ApplyBaseCasing = apply
	}
}

// WithSemanticDeduplication enables semantic schema deduplication.
// When enabled, the builder identifies schemas that are structurally identical
// and consolidates them to a single canonical schema. All references to
// duplicate schemas are rewritten to point to the canonical schema.
//
// Schema names that one schema tree references are held apart (e.g., if Shipment
// requires both OriginAddress and DestinationAddress, both persist even if
// structurally identical). Other equivalent schemas merge to a canonical name
// selected alphabetically (e.g., if "Address" and "Location" are identical,
// "Address" becomes canonical).
//
// This option reduces document size when multiple types converge to the
// same structure. It is disabled by default.
//
// Example:
//
//	spec := builder.New(parser.OASVersion320,
//	    builder.WithSemanticDeduplication(true),
//	)
func WithSemanticDeduplication(enabled bool) BuilderOption {
	return func(cfg *builderConfig) {
		cfg.semanticDeduplication = enabled
	}
}

// WithOwnedDocument tells FromDocument and FromOAS2Document, when owned is
// true, that the caller hands the given document over to the builder, so the
// builder works on the document itself instead of a deep copy of it (#769).
// The copy is the default, and it is most of what FromDocument costs, since it
// allocates for every object the document holds.
//
// With it, the caller gives up the given document and reads the result from
// the built document only. Some of what the builder does reaches the given
// document and some does not:
//   - An object the document holds is changed in place. AddOperation and
//     AddWebhook at a path or webhook the document holds add to its Path
//     Item, SetTitle and the other setters of one Info field change its Info
//     when it has one, and a build with semantic deduplication rewrites each
//     reference in its objects to a schema the deduplication folded.
//   - An entry the builder adds to the paths, webhooks, schemas, responses,
//     parameters or security schemes (in OAS 2.0 the paths, definitions,
//     parameters, responses and security definitions) goes into the
//     document's map when the document has one, written empty included. Where
//     the document has none, such as a document with no components, the
//     builder makes its own map, and only the built document holds it.
//     Semantic deduplication replaces the builder's schema map, so a schema
//     registered after it does not go into the document's.
//   - AddTag and AddServer may write into the arrays behind its tags and
//     servers.
//   - A document a build returns shares the given document's objects.
//
// A document built in Go can hold one Path Item under two paths. With the
// option, an operation added at one of those paths is added at both, since
// the builder adds to the Path Item itself. A parsed document never shares
// one.
//
// A change to an object the given document shares with another document
// reaches that document too. A document joiner.JoinParsed returns shares its
// sources' objects, and a document a build returns shares the maps and objects
// of the builder that built it. converter.ConvertParsed returns the source
// document itself when it is already at the target version, as does the fixer
// given WithMutableInput(true). ParseResult.Copy, a conversion to another
// version and a fix without WithMutableInput share nothing with their input.
//
// FromDocument and FromOAS2Document themselves do not change the given
// document. New ignores the option, since there is no document to own.
//
// Example:
//
//	parsed, _ := parser.ParseWithOptions(parser.WithFilePath("openapi.yaml"))
//	doc, _ := parsed.OAS3Document()
//	spec := builder.FromDocument(doc, builder.WithOwnedDocument(true))
func WithOwnedDocument(owned bool) BuilderOption {
	return func(cfg *builderConfig) {
		cfg.ownedDocument = owned
	}
}

// WithSchemaFieldProcessor sets a custom function for processing struct field tags.
// This enables libraries to support custom tag formats alongside the standard oas:"..." tags.
//
// The processor is called for each struct field after the base schema is generated
// and after any oas:"..." tags are applied. It receives the generated schema and
// the reflect.StructField, allowing access to all struct tags. A field the
// processor returns nil for is left out of the schema.
//
// Example - supporting legacy standalone tags:
//
//	spec := builder.New(parser.OASVersion320,
//	    builder.WithSchemaFieldProcessor(func(schema *parser.Schema, field reflect.StructField) *parser.Schema {
//	        // Skip if oas tag is present (already processed)
//	        if field.Tag.Get("oas") != "" {
//	            return schema
//	        }
//	        // Apply legacy description tag
//	        if desc := field.Tag.Get("description"); desc != "" {
//	            schema.Description = desc
//	        }
//	        // Apply legacy enum tag
//	        if enumStr := field.Tag.Get("enum"); enumStr != "" {
//	            values := strings.Split(enumStr, "|")
//	            schema.Enum = make([]any, len(values))
//	            for i, v := range values {
//	                schema.Enum[i] = strings.TrimSpace(v)
//	            }
//	        }
//	        return schema
//	    }),
//	)
//
// Use cases:
//   - Migration support from other OpenAPI libraries with different tag formats
//   - Custom validation tag integration (e.g., reading from validator tags)
//   - Documentation generators pulling from godoc-style comments or other sources
//   - Framework integration with existing struct tag conventions
func WithSchemaFieldProcessor(fn SchemaFieldProcessor) BuilderOption {
	return func(cfg *builderConfig) {
		cfg.schemaFieldProcessor = fn
	}
}

// ComposeSchemaFieldProcessors chains multiple processors into a single processor.
// Processors are executed in order, with each receiving the schema returned by the previous.
// This enables composing multiple independent tag processors into a single pipeline.
//
// If no processors are provided, returns nil.
// If only one processor is provided, returns that processor directly.
// Nil processors in the list are skipped.
//
// Example - combining legacy tag support with custom validation:
//
//	descriptionProcessor := func(schema *parser.Schema, field reflect.StructField) *parser.Schema {
//	    if desc := field.Tag.Get("description"); desc != "" {
//	        schema.Description = desc
//	    }
//	    return schema
//	}
//
//	enumProcessor := func(schema *parser.Schema, field reflect.StructField) *parser.Schema {
//	    if enumStr := field.Tag.Get("enum"); enumStr != "" {
//	        values := strings.Split(enumStr, "|")
//	        schema.Enum = make([]any, len(values))
//	        for i, v := range values {
//	            schema.Enum[i] = strings.TrimSpace(v)
//	        }
//	    }
//	    return schema
//	}
//
//	// Combine both processors
//	spec := builder.New(parser.OASVersion320,
//	    builder.WithSchemaFieldProcessor(
//	        builder.ComposeSchemaFieldProcessors(descriptionProcessor, enumProcessor),
//	    ),
//	)
func ComposeSchemaFieldProcessors(processors ...SchemaFieldProcessor) SchemaFieldProcessor {
	// Filter out nil processors
	var nonNil []SchemaFieldProcessor
	for _, p := range processors {
		if p != nil {
			nonNil = append(nonNil, p)
		}
	}

	switch len(nonNil) {
	case 0:
		return nil
	case 1:
		return nonNil[0]
	default:
		return func(schema *parser.Schema, field reflect.StructField) *parser.Schema {
			for _, p := range nonNil {
				// No schema leaves the field out, so there is nothing to pass on.
				if schema = p(schema, field); schema == nil {
					return nil
				}
			}
			return schema
		}
	}
}
