package parser

// OAS3Document represents an OpenAPI Specification 3.x document
// Supports OAS 3.0.x, 3.1.x, and 3.2.x
// References:
// - OAS 3.0.0: https://spec.openapis.org/oas/v3.0.0.html
// - OAS 3.1.0: https://spec.openapis.org/oas/v3.1.0.html
// - OAS 3.2.0: https://spec.openapis.org/oas/v3.2.0.html
type OAS3Document struct {
	OpenAPI      string                `yaml:"openapi" json:"openapi"` // Required: "3.0.x", "3.1.x", or "3.2.x"
	Info         *Info                 `yaml:"info" json:"info"`       // Required
	Servers      []*Server             `yaml:"servers,omitempty" json:"servers,omitempty"`
	Paths        Paths                 `yaml:"paths,omitempty" json:"paths,omitzero"`       // Required in 3.0, optional in 3.1+; see [Paths.IsZero]
	Webhooks     map[string]*PathItem  `yaml:"webhooks,omitempty" json:"webhooks,omitzero"` // OAS 3.1+; written when non-nil, see [OAS3Document.MarshalYAML]
	Components   *Components           `yaml:"components,omitempty" json:"components,omitempty"`
	Security     []SecurityRequirement `yaml:"security,omitempty" json:"security,omitzero"` // Written when non-nil, see [OAS3Document.MarshalYAML]
	Tags         []*Tag                `yaml:"tags,omitempty" json:"tags,omitempty"`
	ExternalDocs *ExternalDocs         `yaml:"externalDocs,omitempty" json:"externalDocs,omitempty"`
	OASVersion   OASVersion            `yaml:"-" json:"-"`

	// OAS 3.1+ additions
	JSONSchemaDialect string `yaml:"jsonSchemaDialect,omitempty" json:"jsonSchemaDialect,omitempty"` // OAS 3.1+

	// OAS 3.2+ additions
	Self string `yaml:"$self,omitempty" json:"$self,omitempty"` // OAS 3.2+ - Document identity/base URI

	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`
}

// MarshalYAML implements custom YAML marshaling for OAS3Document, writing a
// non-nil empty Webhooks as `{}` and Security as `[]`, which the omitempty tags
// drop. OAS 3.1 and 3.2 require one of `paths`, `components` or `webhooks`, and an
// empty map is how a document holding only webhooks satisfies that. An empty
// `security` says that no operation needs any unless it says so itself.
func (d *OAS3Document) MarshalYAML() (any, error) {
	if d == nil {
		return nil, nil
	}
	type Alias OAS3Document
	emptyWebhooks := d.Webhooks != nil && len(d.Webhooks) == 0
	emptySecurity := d.Security != nil && len(d.Security) == 0
	if !emptyWebhooks && !emptySecurity {
		return (*Alias)(d), nil
	}
	node, err := yamlEncodedMapping((*Alias)(d))
	if err != nil {
		return nil, err
	}
	order := oas3DocumentYAMLOrder()
	if emptyWebhooks {
		insertYAMLKey(node, order, "webhooks", emptyYAMLMapping())
	}
	if emptySecurity {
		insertYAMLKey(node, order, "security", emptyYAMLSequence())
	}
	return node, nil
}

var oas3DocumentYAMLOrder = yamlFieldOrder[OAS3Document]()

// Components holds reusable objects for different aspects of the OAS (OAS 3.0+)
type Components struct {
	Schemas         map[string]*Schema         `yaml:"schemas,omitempty" json:"schemas,omitempty"`
	Responses       map[string]*Response       `yaml:"responses,omitempty" json:"responses,omitempty"`
	Parameters      map[string]*Parameter      `yaml:"parameters,omitempty" json:"parameters,omitempty"`
	Examples        map[string]*Example        `yaml:"examples,omitempty" json:"examples,omitempty"`
	RequestBodies   map[string]*RequestBody    `yaml:"requestBodies,omitempty" json:"requestBodies,omitempty"`
	Headers         map[string]*Header         `yaml:"headers,omitempty" json:"headers,omitempty"`
	SecuritySchemes map[string]*SecurityScheme `yaml:"securitySchemes,omitempty" json:"securitySchemes,omitempty"`
	Links           map[string]*Link           `yaml:"links,omitempty" json:"links,omitempty"`
	Callbacks       map[string]*Callback       `yaml:"callbacks,omitempty" json:"callbacks,omitempty"`
	// CallbackRefs holds the `callbacks` entries written as Reference Objects.
	// See [Callback] for why they are carried apart from Callbacks.
	CallbackRefs map[string]*Reference `yaml:"-" json:"-"`

	// OAS 3.1+ additions
	PathItems map[string]*PathItem `yaml:"pathItems,omitempty" json:"pathItems,omitempty"` // OAS 3.1+

	// OAS 3.2+ additions
	MediaTypes map[string]*MediaType `yaml:"mediaTypes,omitempty" json:"mediaTypes,omitempty"` // OAS 3.2+

	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`
}
