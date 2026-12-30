package builder

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/erraggy/oastools/internal/fileutil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/schemarefs"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/internal/yamlutil"
	"github.com/erraggy/oastools/joiner"
	"github.com/erraggy/oastools/parser"
)

const (
	strBuilder     = "builder"
	pascal         = "pascal"
	binary         = "binary"
	defaultKeyword = "default"
	minimumKeyword = "minimum"
)

// Builder is the main entry point for constructing OAS documents.
// It maintains internal state for accumulated components and reflection cache.
//
// Concurrency: Builder instances are not safe for concurrent use.
// Create separate Builder instances for concurrent operations.
type Builder struct {
	// Configuration
	version parser.OASVersion

	// Document sections
	info         *parser.Info
	servers      []*parser.Server
	paths        parser.Paths
	tags         []*parser.Tag
	security     []parser.SecurityRequirement
	externalDocs *parser.ExternalDocs
	webhooks     map[string]*parser.PathItem // OAS 3.1+ only
	// webhooksAdded holds the names AddWebhook was called with on a builder
	// whose version has no webhooks (below 3.1); nil otherwise.
	webhooksAdded map[string]struct{}

	// Components (tracked separately for deduplication)
	schemas         map[string]*parser.Schema
	responses       map[string]*parser.Response
	parameters      map[string]*parser.Parameter
	securitySchemes map[string]*parser.SecurityScheme

	// The document FromDocument or FromOAS2Document was given (a copy of it
	// unless WithOwnedDocument is set), nil for a builder made with New. A
	// build starts from it, so every field the builder does not own is written
	// as the document gave it (#729).
	source3 *parser.OAS3Document
	source2 *parser.OAS2Document
	// The openapi string a build from source3 writes; empty means the
	// builder's version.
	sourceOpenAPI string

	// Reflection cache for schema generation
	schemaCache *schemaCache

	// Tracking
	errors []error // Accumulated errors

	// Schema naming configuration
	namer       *schemaNamer
	configError error // Stores configuration errors (e.g., invalid templates)

	// Semantic deduplication
	dedupeEnabled bool              // Whether deduplication is enabled
	schemaAliases map[string]string // Maps alias names to canonical names

	// Schema field processing hook
	schemaFieldProcessor SchemaFieldProcessor
}

// New creates a new Builder instance for the specified OAS version.
// Use BuildOAS2() for OAS 2.0 (Swagger) or BuildOAS3() for OAS 3.x documents.
//
// Options can be provided to customize schema naming:
//
//	// Use PascalCase naming (e.g., "ModelsUser" instead of "models.User")
//	spec := builder.New(parser.OASVersion320,
//	    builder.WithSchemaNaming(builder.SchemaNamingPascalCase),
//	)
//
// The builder does not perform OAS specification validation. Use the validator
// package to validate built documents.
//
// Example:
//
//	spec := builder.New(parser.OASVersion320).
//		SetTitle("My API").
//		SetVersion("1.0.0")
//	doc, err := spec.BuildOAS3()
func New(version parser.OASVersion, opts ...BuilderOption) *Builder {
	return newWithConfig(version, newBuilderConfig(opts))
}

// newWithConfig creates a Builder for version configured by cfg.
func newWithConfig(version parser.OASVersion, cfg *builderConfig) *Builder {
	// Create namer from config
	namer := newSchemaNamer()
	namer.strategy = cfg.namingStrategy
	namer.genericConfig = cfg.genericConfig
	namer.template = cfg.namingTemplate
	namer.fn = cfg.namingFunc
	namer.typeFn = cfg.typeNameFunc

	return &Builder{
		version:              version,
		paths:                make(parser.Paths),
		webhooks:             make(map[string]*parser.PathItem),
		schemas:              make(map[string]*parser.Schema),
		responses:            make(map[string]*parser.Response),
		parameters:           make(map[string]*parser.Parameter),
		securitySchemes:      make(map[string]*parser.SecurityScheme),
		schemaCache:          newSchemaCache(),
		errors:               make([]error, 0),
		namer:                namer,
		configError:          cfg.templateError,
		dedupeEnabled:        cfg.semanticDeduplication,
		schemaAliases:        make(map[string]string),
		schemaFieldProcessor: cfg.schemaFieldProcessor,
	}
}

// NewWithInfo creates a Builder with pre-configured Info.
//
// Example:
//
//	info := &parser.Info{Title: "My API", Version: "1.0.0"}
//	spec := builder.NewWithInfo(parser.OASVersion320, info)
func NewWithInfo(version parser.OASVersion, info *parser.Info) *Builder {
	b := New(version)
	b.info = info
	return b
}

// DeduplicateSchemas identifies semantically identical schemas and consolidates
// them to a single canonical schema. This method should be called after all
// schemas have been added but before Build*() methods.
//
// Schemas are considered semantically identical when joiner.CompareSchemas finds
// no difference between them in deep mode, which reads every keyword and the
// extensions.
//
// The canonical schema name is selected alphabetically. For example, if
// "Address" and "Location" schemas are identical, "Address" becomes canonical
// and all references to "Location" are rewritten to point to "Address".
// Registering a different schema under a name an earlier pass kept does not
// undo that pass.
//
// Returns the Builder for method chaining.
//
// Note: This method is automatically called by Build*() methods when
// WithSemanticDeduplication(true) is set. Call it manually only if you need
// to inspect schemaAliases before building.
func (b *Builder) DeduplicateSchemas() *Builder {
	if len(b.schemas) < 2 {
		return b
	}

	// Create compare function using joiner's deep comparison
	compare := func(left, right *parser.Schema) bool {
		result := joiner.CompareSchemas(left, right, joiner.EquivalenceModeDeep)
		return result.Equivalent
	}

	// Create deduplicator and run deduplication
	config := schemautil.DefaultDeduplicationConfig()

	// Two schemas a single schema references are two things however alike
	// their shapes are, so consolidating them would lose what only their names
	// carried. References are rewritten at build, so one can still name an
	// alias from an earlier pass, and it counts as naming the alias's target.
	split, err := schemarefs.CollectAliased(b.referenceSnapshot(), b.schemaAliases)
	if err != nil {
		b.errors = append(b.errors, fmt.Errorf("builder: reading schema references for deduplication failed: %w", err))
		return b
	}
	config.Split = split.Split

	deduper := schemautil.NewSchemaDeduplicator(config, compare)

	result, err := deduper.Deduplicate(b.schemas)
	if err != nil {
		b.errors = append(b.errors, fmt.Errorf("builder: schema deduplication failed: %w", err))
		return b
	}

	// An alias from an earlier pass is kept, following its target into
	// whatever this pass folded the target into. One whose name was added
	// again took part in this pass as a schema, so this pass's result alone
	// decides it.
	for alias, target := range b.schemaAliases {
		if _, readded := b.schemas[alias]; readded {
			continue
		}
		if folded, ok := result.Aliases[target]; ok {
			target = folded
		}
		result.Aliases[alias] = target
	}
	b.schemas = result.CanonicalSchemas
	b.schemaAliases = result.Aliases

	return b
}

// referenceSnapshot assembles what the builder holds so far into a document,
// for reading references out of. Deduplication runs before the document is
// built, so this is the only view of the paths and components together.
//
// The maps and schemas are shared with the builder rather than copied, which
// is safe because the reader does not modify them.
func (b *Builder) referenceSnapshot() any {
	if b.version == parser.OASVersion20 {
		return &parser.OAS2Document{
			Paths:       b.paths,
			Definitions: b.schemas,
			Parameters:  b.parameters,
			Responses:   b.responses,
			OASVersion:  b.version,
		}
	}
	// A given document's other components (request bodies, headers, callbacks,
	// path items and the rest) can hold schemas that reference components too.
	components := &parser.Components{}
	if b.source3 != nil && b.source3.Components != nil {
		*components = *b.source3.Components
	}
	components.Schemas = b.schemas
	components.Parameters = b.parameters
	components.Responses = b.responses
	return &parser.OAS3Document{
		Paths:      b.paths,
		Webhooks:   b.webhooks,
		Components: components,
		OASVersion: b.version,
	}
}

// SetInfo sets the Info object for the document.
func (b *Builder) SetInfo(info *parser.Info) *Builder {
	b.info = info
	return b
}

// SetTitle sets the title in the Info object.
func (b *Builder) SetTitle(title string) *Builder {
	if b.info == nil {
		b.info = &parser.Info{}
	}
	b.info.Title = title
	return b
}

// SetVersion sets the version in the Info object.
// Note: This is the API version, not the OpenAPI specification version.
func (b *Builder) SetVersion(version string) *Builder {
	if b.info == nil {
		b.info = &parser.Info{}
	}
	b.info.Version = version
	return b
}

// SetDescription sets the description in the Info object.
func (b *Builder) SetDescription(desc string) *Builder {
	if b.info == nil {
		b.info = &parser.Info{}
	}
	b.info.Description = desc
	return b
}

// SetTermsOfService sets the terms of service URL in the Info object.
func (b *Builder) SetTermsOfService(url string) *Builder {
	if b.info == nil {
		b.info = &parser.Info{}
	}
	b.info.TermsOfService = url
	return b
}

// SetContact sets the contact information in the Info object.
func (b *Builder) SetContact(contact *parser.Contact) *Builder {
	if b.info == nil {
		b.info = &parser.Info{}
	}
	b.info.Contact = contact
	return b
}

// SetLicense sets the license information in the Info object.
func (b *Builder) SetLicense(license *parser.License) *Builder {
	if b.info == nil {
		b.info = &parser.Info{}
	}
	b.info.License = license
	return b
}

// SetExternalDocs sets the external documentation for the document.
// This is used for providing additional documentation at the document level.
func (b *Builder) SetExternalDocs(externalDocs *parser.ExternalDocs) *Builder {
	b.externalDocs = externalDocs
	return b
}

// AddWebhook adds a webhook to the specification (OAS 3.1+ only).
// Webhooks are callbacks that are triggered by the API provider.
// A build fails if AddWebhook was called on a builder whose version is
// earlier than 3.1.
//
// An operation added for a webhook and method that already has one replaces it.
// A webhook's operationId shares one namespace with the paths' operations, and
// is checked when the document is built.
//
// Example:
//
//	spec.AddWebhook("newUser", http.MethodPost,
//	    builder.WithResponse(http.StatusOK, UserCreatedEvent{}),
//	)
func (b *Builder) AddWebhook(name, method string, opts ...OperationOption) *Builder {
	// Create operation config with defaults
	cfg := &operationConfig{
		responses: make(map[string]*responseBuilder),
	}

	// Apply all options
	for _, opt := range opts {
		opt(cfg)
	}

	b.checkOperationExtensions(cfg, method, name, ComponentWebhook)

	// Unwrap and process request body
	var requestBody *parser.RequestBody
	if cfg.requestBody != nil {
		requestBody = cfg.requestBody.body
		if cfg.requestBody.bType != nil {
			schema := b.generateSchema(cfg.requestBody.bType)
			for contentType := range requestBody.Content {
				requestBody.Content[contentType].Schema = schema
			}
		}
	}

	// Unwrap and process responses
	responseMap := make(map[string]*parser.Response)
	for code, respBuilder := range cfg.responses {
		resp := respBuilder.response
		if respBuilder.rType != nil {
			schema := b.generateSchema(respBuilder.rType)
			for contentType := range resp.Content {
				resp.Content[contentType].Schema = schema
			}
		}
		responseMap[code] = resp
	}

	// Process parameters using shared helper
	parameters := b.processParameters(cfg.parameters)

	// Process form parameters (webhooks are OAS 3.1+ only, so always use request body)
	if len(cfg.formParams) > 0 {
		formSchema := b.buildFormParamSchema(cfg.formParams)
		contentType := "application/x-www-form-urlencoded"
		if hasFileParam(cfg.formParams) {
			contentType = "multipart/form-data"
		}
		requestBody = addFormParamsToRequestBody(requestBody, formSchema, contentType)
	}

	// Build responses object
	responses := buildResponsesFromMap(responseMap)

	// Build security
	var security []parser.SecurityRequirement
	if cfg.noSecurity {
		security = []parser.SecurityRequirement{{}}
	} else if len(cfg.security) > 0 {
		security = cfg.security
	}

	// Build Operation struct
	op := &parser.Operation{
		OperationID: cfg.operationID,
		Summary:     cfg.summary,
		Description: cfg.description,
		Tags:        cfg.tags,
		Parameters:  parameters,
		RequestBody: requestBody,
		Responses:   responses,
		Security:    security,
		Deprecated:  cfg.deprecated,
	}

	if b.version < parser.OASVersion310 {
		if b.webhooksAdded == nil {
			b.webhooksAdded = make(map[string]struct{})
		}
		b.webhooksAdded[name] = struct{}{}
	}

	// Get or create PathItem for webhook. A webhook written blank holds nil,
	// which is no Path Item to add to.
	pathItem := b.webhooks[name]
	if pathItem == nil {
		pathItem = &parser.PathItem{}
		b.webhooks[name] = pathItem
	}

	// Assign operation to method
	b.setOperation(pathItem, method, name, op)

	return b
}

// BuildOAS2 creates an OAS 2.0 (Swagger) document.
// Returns an error if the builder was created with an OAS 3.x version,
// or if the info object is missing or invalid (it needs a title and version; see the
// package documentation for the full list of rules checked).
//
// The built document shares its maps and objects with the builder, so a
// caller that builds again should not modify an earlier result, and what the
// builder adds afterwards can reach an earlier result.
//
// Beyond that the builder does not perform OAS specification validation. Use
// the validator package to validate built documents.
//
// Example:
//
//	spec := builder.New(parser.OASVersion20).
//		SetTitle("My API").
//		SetVersion("1.0.0")
//	doc, err := spec.BuildOAS2()
//	// doc is *parser.OAS2Document - no type assertion needed
func (b *Builder) BuildOAS2() (*parser.OAS2Document, error) {
	if b.configError != nil {
		return nil, fmt.Errorf("builder: configuration error: %w", b.configError)
	}

	if b.version != parser.OASVersion20 {
		return nil, fmt.Errorf("builder: BuildOAS2() called but builder was created with version %s; use BuildOAS3() instead", b.version)
	}

	if err := b.prepareBuild(); err != nil {
		return nil, err
	}

	// Start from the given document, if any, and set the fields the builder
	// owns. OAS 2.0 requires `paths`, so a document with no operations carries
	// an empty Paths Object.
	doc := &parser.OAS2Document{}
	if b.source2 != nil {
		*doc = *b.source2
	}
	doc.Swagger = "2.0"
	doc.OASVersion = b.version
	doc.Info = b.info
	doc.Paths = b.paths
	doc.Tags = b.tags
	doc.Security = b.security
	doc.ExternalDocs = b.externalDocs

	// A map the builder holds nothing in keeps the given value, so nil stays
	// nil and a non-nil empty map stays non-nil empty.
	if len(b.schemas) > 0 {
		doc.Definitions = b.schemas
	}
	if len(b.parameters) > 0 {
		doc.Parameters = b.parameters
	}
	if len(b.responses) > 0 {
		doc.Responses = b.responses
	}
	if len(b.securitySchemes) > 0 {
		doc.SecurityDefinitions = b.securitySchemes
	}

	// Rewrite references if schema aliases exist
	if err := b.applySchemaAliases(doc); err != nil {
		return nil, err
	}

	return doc, nil
}

// BuildOAS3 creates an OAS 3.x document.
// Returns an error if the builder was created with OAS 2.0 version,
// or if the info object is missing or invalid (it needs a title and version; see the
// package documentation for the full list of rules checked).
//
// The built document shares its maps and objects with the builder, so a
// caller that builds again should not modify an earlier result, and what the
// builder adds afterwards can reach an earlier result.
//
// Beyond that the builder does not perform OAS specification validation. Use
// the validator package to validate built documents.
//
// Example:
//
//	spec := builder.New(parser.OASVersion320).
//		SetTitle("My API").
//		SetVersion("1.0.0")
//	doc, err := spec.BuildOAS3()
//	// doc is *parser.OAS3Document - no type assertion needed
func (b *Builder) BuildOAS3() (*parser.OAS3Document, error) {
	if b.configError != nil {
		return nil, fmt.Errorf("builder: configuration error: %w", b.configError)
	}

	if b.version == parser.OASVersion20 {
		return nil, fmt.Errorf("builder: BuildOAS3() called but builder was created with OAS 2.0; use BuildOAS2() instead")
	}

	if err := b.prepareBuild(); err != nil {
		return nil, err
	}

	// Start from the given document, if any, and set the fields the builder
	// owns.
	doc := &parser.OAS3Document{}
	if b.source3 != nil {
		*doc = *b.source3
		doc.OpenAPI = b.sourceOpenAPI
	}
	// FromDocument keeps the given openapi string only when it names the
	// builder's version with no prerelease suffix.
	if doc.OpenAPI == "" {
		doc.OpenAPI = b.version.String()
	}
	doc.OASVersion = b.version
	doc.Info = b.info
	doc.Servers = b.servers
	doc.Tags = b.tags
	doc.Security = b.security
	doc.ExternalDocs = b.externalDocs

	// A map the builder holds nothing in keeps the given value, so nil stays
	// nil and a non-nil empty map stays non-nil empty. OAS 3.0 requires
	// `paths`, so a 3.0 document with no operations has an empty Paths Object.
	if len(b.paths) > 0 || b.version < parser.OASVersion310 {
		doc.Paths = b.paths
	}
	if len(b.webhooks) > 0 {
		doc.Webhooks = b.webhooks
	}

	// The given Components is copied before it is filled in, since the
	// builder keeps it for the next build. A map the builder holds nothing in
	// keeps the given value, as above.
	if doc.Components != nil {
		components := *doc.Components
		doc.Components = &components
	} else if len(b.schemas) > 0 || len(b.responses) > 0 || len(b.parameters) > 0 ||
		len(b.securitySchemes) > 0 {
		doc.Components = &parser.Components{}
	}
	if components := doc.Components; components != nil {
		if len(b.schemas) > 0 {
			components.Schemas = b.schemas
		}
		if len(b.responses) > 0 {
			components.Responses = b.responses
		}
		if len(b.parameters) > 0 {
			components.Parameters = b.parameters
		}
		if len(b.securitySchemes) > 0 {
			components.SecuritySchemes = b.securitySchemes
		}
	}

	// Rewrite references if schema aliases exist
	if err := b.applySchemaAliases(doc); err != nil {
		return nil, err
	}

	return doc, nil
}

// webhookVersionErrors returns an error for each webhook name AddWebhook was
// called with on a builder whose version has no webhooks (below 3.1), in
// sorted name order.
func (b *Builder) webhookVersionErrors() []*BuilderError {
	if len(b.webhooksAdded) == 0 {
		return nil
	}
	errs := make([]*BuilderError, 0, len(b.webhooksAdded))
	for _, name := range maputil.SortedKeys(b.webhooksAdded) {
		errs = append(errs, NewUnsupportedWebhookError(name, b.version.String()))
	}
	return errs
}

// applySchemaAliases rewrites schema references using the deduplicated alias map.
// This is shared between BuildOAS2 and BuildOAS3.
func (b *Builder) applySchemaAliases(doc any) error {
	if len(b.schemaAliases) == 0 {
		return nil
	}
	rewriter := joiner.NewSchemaRewriter()
	for alias, canonical := range b.schemaAliases {
		rewriter.RegisterRename(alias, canonical, b.version)
	}
	if err := rewriter.RewriteDocument(doc); err != nil {
		return fmt.Errorf("builder: failed to rewrite deduplicated references: %w", err)
	}
	return nil
}

// prepareBuild checks for errors, applies semantic deduplication if enabled,
// and checks again when deduplication recorded an error. The first check runs
// before deduplication so a refused build leaves the builder's schemas as they
// were.
func (b *Builder) prepareBuild() error {
	if err := b.checkErrors(); err != nil {
		return err
	}
	if !b.dedupeEnabled {
		return nil
	}
	b.DeduplicateSchemas()
	// The first check passed, so b.errors was empty and the document's info,
	// operationIds and webhooks, which deduplication does not touch, were in
	// order.
	if len(b.errors) == 0 {
		return nil
	}
	return b.checkErrors()
}

// checkErrors checks for accumulated errors during building.
// The builder does not perform full OAS specification validation; besides
// the errors recorded as methods and options were applied (methods, parameter
// constraints, tag values, extension names), it checks only the info object,
// through infoErrors, that each operationId under paths and webhooks is used
// once, through duplicateOperationIDErrors, and that no webhook is added below
// OAS 3.1, through webhookVersionErrors. Use the validator package to validate
// the rest of a built document.
//
// Returns a BuilderErrors collection if there are errors, which provides
// detailed locality information for each error including component type,
// HTTP method, path, and operationID context.
func (b *Builder) checkErrors() error {
	// Info, operationId and webhook version errors are computed here, not
	// stored in b.errors, so a failed build does not affect a later one.
	errs := b.errors
	infoErrs, idErrs, webhookErrs := b.infoErrors(), b.duplicateOperationIDErrors(), b.webhookVersionErrors()
	if len(infoErrs)+len(idErrs)+len(webhookErrs) > 0 {
		errs = make([]error, 0, len(b.errors)+len(infoErrs)+len(idErrs)+len(webhookErrs))
		errs = append(errs, b.errors...)
		for _, e := range idErrs {
			errs = append(errs, e)
		}
		for _, e := range webhookErrs {
			errs = append(errs, e)
		}
		for _, e := range infoErrs {
			errs = append(errs, e)
		}
	}
	if len(errs) == 0 {
		return nil
	}

	// Convert to BuilderErrors for structured output
	builderErrs := make(BuilderErrors, 0, len(errs))
	for _, err := range errs {
		var be *BuilderError
		if errors.As(err, &be) {
			builderErrs = append(builderErrs, be)
		} else {
			// Wrap legacy errors (e.g., from ConstraintError)
			// Set only Cause to preserve the error chain for errors.Unwrap()
			// The Message is derived from Cause.Error() in BuilderError.Error()
			builderErrs = append(builderErrs, &BuilderError{
				Cause: err,
			})
		}
	}
	return builderErrs
}

// BuildResult creates a ParseResult for compatibility with other packages.
// This is useful for validating the built document with the validator package.
//
// The builder does not perform OAS specification validation. Use the validator
// package to validate built documents:
//
//	result, err := spec.BuildResult()
//	if err != nil { return err }
//	valResult, err := validator.ValidateParsed(result)
func (b *Builder) BuildResult() (*parser.ParseResult, error) {
	var doc any
	var err error

	if b.version == parser.OASVersion20 {
		doc, err = b.BuildOAS2()
	} else {
		doc, err = b.BuildOAS3()
	}
	if err != nil {
		return nil, err
	}

	return &parser.ParseResult{
		SourcePath:   strBuilder,
		SourceFormat: parser.SourceFormatYAML,
		Version:      documentVersion(doc),
		OASVersion:   b.version,
		Document:     doc,
		Errors:       make([]error, 0),
		Warnings:     make([]string, 0),
	}, nil
}

// documentVersion returns the version string a built document declares, as
// the parser reports it in ParseResult.Version.
func documentVersion(doc any) string {
	if oas2, ok := doc.(*parser.OAS2Document); ok {
		return oas2.Swagger
	}
	oas3, _ := doc.(*parser.OAS3Document)
	return oas3.GetVersionString()
}

// MarshalYAML returns the document as YAML bytes.
func (b *Builder) MarshalYAML() ([]byte, error) {
	var doc any
	var err error

	if b.version == parser.OASVersion20 {
		doc, err = b.BuildOAS2()
	} else {
		doc, err = b.BuildOAS3()
	}
	if err != nil {
		return nil, err
	}
	return yamlutil.Marshal(doc)
}

// MarshalJSON returns the document as JSON bytes.
func (b *Builder) MarshalJSON() ([]byte, error) {
	var doc any
	var err error

	if b.version == parser.OASVersion20 {
		doc, err = b.BuildOAS2()
	} else {
		doc, err = b.BuildOAS3()
	}
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(doc, "", "  ")
}

// WriteFile writes the document to a file.
// The format is inferred from the file extension (.json for JSON, .yaml/.yml for YAML).
func (b *Builder) WriteFile(path string) error {
	var data []byte
	var err error

	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".json":
		data, err = b.MarshalJSON()
	case ".yaml", ".yml":
		data, err = b.MarshalYAML()
	default:
		// Default to YAML
		data, err = b.MarshalYAML()
	}

	if err != nil {
		return fmt.Errorf("builder: failed to marshal document: %w", err)
	}

	if err := os.WriteFile(path, data, fileutil.OwnerReadWrite); err != nil {
		return fmt.Errorf("builder: failed to write file: %w", err)
	}

	return nil
}

// getOrCreatePathItem gets or creates a PathItem for the given path. A path
// written blank holds nil, which is no Path Item to add to.
func (b *Builder) getOrCreatePathItem(path string) *parser.PathItem {
	if pathItem := b.paths[path]; pathItem != nil {
		return pathItem
	}
	pathItem := &parser.PathItem{}
	b.paths[path] = pathItem
	return pathItem
}

// RegisterType generates the schema for v's type via reflection. A named struct
// type is added to the schemas (components.schemas in OAS 3.x, definitions in
// OAS 2.0) and a $ref to it is returned. An anonymous struct is returned inline
// and nothing is added, unless WithSchemaTypeNameFunc names it.
func (b *Builder) RegisterType(v any) *parser.Schema {
	return b.generateSchema(v)
}

// RegisterTypeAs registers a Go struct type, named or anonymous, under name and
// returns a $ref to it. A type already registered keeps its name and a $ref to
// that name is returned. The build fails if a different type already has name,
// unless DeduplicateSchemas folded that name into another, in which case name
// is registered again for v's type.
func (b *Builder) RegisterTypeAs(name string, v any) *parser.Schema {
	schema := b.generateSchemaInternal(v, name)
	return schema
}

// FromDocument creates a builder from an existing OAS3Document.
// This allows modifying an existing document by adding operations, webhooks
// and components. The builder works on a deep copy, so doc is left as given,
// unless WithOwnedDocument(true) is among opts: then the builder works on doc
// itself and saves the copy, and some of what the builder does reaches doc
// (WithOwnedDocument says what). Any other option configures the builder as
// for New.
//
// A build writes every field of doc back: what the builder adds is merged into
// the paths, webhooks and the components it manages (schemas, responses,
// parameters and security schemes), and every other field, such as $self,
// jsonSchemaDialect, the other component maps and specification extensions,
// is carried as given. Three are derived: openapi is kept as written when it
// is a 3.x version with no prerelease suffix and is the builder's version
// otherwise, a 3.0 document with no paths is built with an empty Paths Object,
// and OASVersion is the builder's version. Any other nil field stays nil and a non-nil empty
// one stays non-nil empty, so `paths: {}` and `components: {}` are written as
// given. An empty map inside Components stays in the built document but is
// left out by the writers, as for a parsed document, so `components:
// {schemas: {}}` is written as `components: {}`.
//
// The builder's version is the one doc.OpenAPI names when that is a 3.x
// version (a prerelease such as 3.1.0-rc1 names its release), else
// doc.OASVersion when that is a 3.x version, else the latest.
//
// A Go type registered under the name of a schema the document holds replaces
// that schema: the builder checks a name against the Go types it has named,
// not against the document's schemas.
//
// For OAS 2.0 documents, use FromOAS2Document instead.
func FromDocument(doc *parser.OAS3Document, opts ...BuilderOption) *Builder {
	cfg := newBuilderConfig(opts)
	if !cfg.ownedDocument {
		doc = doc.DeepCopy()
	}
	parsed, ok := parser.ParseVersion(doc.OpenAPI)
	version := parsed
	if !ok || version == parser.OASVersion20 {
		version = parser.OASVersion321 // Default to latest
		if doc.OASVersion.IsValid() && doc.OASVersion != parser.OASVersion20 {
			version = doc.OASVersion
		}
	}
	// A version string with no prerelease suffix naming the version the
	// builder builds is written back as given (3.1 and a later patch such as
	// 3.0.5 included); any other, a prerelease such as 3.1.0-rc1 included, is
	// replaced. ParseVersion reads past a suffix only at a '-' and refuses a
	// '+' build suffix alone.
	openAPI := doc.OpenAPI
	if version != parsed || strings.IndexByte(openAPI, '-') >= 0 {
		openAPI = ""
	}

	b := newWithConfig(version, cfg)
	b.source3 = doc
	b.sourceOpenAPI = openAPI
	b.info = doc.Info
	b.servers = doc.Servers
	b.tags = doc.Tags
	b.security = doc.Security
	b.externalDocs = doc.ExternalDocs
	b.paths = takeMap(b.paths, doc.Paths)
	b.webhooks = takeMap(b.webhooks, doc.Webhooks)
	if doc.Components != nil {
		b.schemas = takeMap(b.schemas, doc.Components.Schemas)
		b.responses = takeMap(b.responses, doc.Components.Responses)
		b.parameters = takeMap(b.parameters, doc.Components.Parameters)
		b.securitySchemes = takeMap(b.securitySchemes, doc.Components.SecuritySchemes)
	}
	return b
}

// takeMap returns the map a builder made from a document keeps: the
// document's own map when it has one, and dst otherwise. Unless
// WithOwnedDocument is set the document is the builder's own deep copy, so
// the caller's document does not hold the map. A document a build returns
// does.
func takeMap[M ~map[K]V, K comparable, V any](dst, src M) M {
	if src != nil {
		return src
	}
	return dst
}

// FromOAS2Document creates a builder from an existing OAS2Document (Swagger 2.0).
// This allows modifying an existing document by adding operations and
// definitions. The builder works on a deep copy, so doc is left as given,
// unless WithOwnedDocument(true) is among opts: then the builder works on doc
// itself and saves the copy, and some of what the builder does reaches doc
// (WithOwnedDocument says what). Any other option configures the builder as
// for New.
//
// A build writes every field of doc back: what the builder adds is merged into
// the paths, definitions, parameters, responses and security definitions, and
// every other field, such as host, basePath, schemes, consumes, produces and
// specification extensions, is carried as given. Three are derived: swagger
// is "2.0", OASVersion is the builder's version, and paths is always written,
// as an empty Paths Object when doc has none. Any other nil field stays nil
// and a non-nil empty one stays non-nil empty in the built document. The
// writers leave out an empty definitions, parameters, responses or
// securityDefinitions map, as for a parsed document.
//
// A Go type registered under the name of a definition the document holds
// replaces that definition, as for FromDocument.
//
// For OAS 3.x documents, use FromDocument instead.
func FromOAS2Document(doc *parser.OAS2Document, opts ...BuilderOption) *Builder {
	cfg := newBuilderConfig(opts)
	if !cfg.ownedDocument {
		doc = doc.DeepCopy()
	}
	b := newWithConfig(parser.OASVersion20, cfg)
	b.source2 = doc
	b.info = doc.Info
	b.tags = doc.Tags
	b.security = doc.Security
	b.externalDocs = doc.ExternalDocs
	b.paths = takeMap(b.paths, doc.Paths)
	b.schemas = takeMap(b.schemas, doc.Definitions)
	b.parameters = takeMap(b.parameters, doc.Parameters)
	b.responses = takeMap(b.responses, doc.Responses)
	b.securitySchemes = takeMap(b.securitySchemes, doc.SecurityDefinitions)
	return b
}

// addFormParamsToRequestBody adds form parameters to a request body.
// If requestBody is nil, a new one is created. Otherwise, the form content type is added.
// The contentType parameter specifies which content type to use (e.g., "application/x-www-form-urlencoded" or "multipart/form-data").
func addFormParamsToRequestBody(requestBody *parser.RequestBody, formSchema *parser.Schema, contentType string) *parser.RequestBody {
	if requestBody != nil {
		// Merge form parameters into existing request body
		if requestBody.Content == nil {
			requestBody.Content = make(map[string]*parser.MediaType)
		}
		requestBody.Content[contentType] = &parser.MediaType{
			Schema: formSchema,
		}
		return requestBody
	}

	// Create new request body for form parameters
	return &parser.RequestBody{
		Content: map[string]*parser.MediaType{
			contentType: {
				Schema: formSchema,
			},
		},
	}
}
