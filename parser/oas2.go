package parser

// OAS2Document represents an OpenAPI Specification 2.0 (Swagger) document
// Reference: https://spec.openapis.org/oas/v2.0.html
type OAS2Document struct {
	Swagger             string                     `yaml:"swagger" json:"swagger"` // Required: "2.0"
	Info                *Info                      `yaml:"info" json:"info"`       // Required
	Host                string                     `yaml:"host,omitempty" json:"host,omitempty"`
	BasePath            string                     `yaml:"basePath,omitempty" json:"basePath,omitempty"`
	Schemes             []string                   `yaml:"schemes,omitempty" json:"schemes,omitempty"` // e.g., ["http", "https"]
	Consumes            []string                   `yaml:"consumes,omitempty" json:"consumes,omitempty"`
	Produces            []string                   `yaml:"produces,omitempty" json:"produces,omitempty"`
	Paths               Paths                      `yaml:"paths" json:"paths"` // Required
	Definitions         map[string]*Schema         `yaml:"definitions,omitempty" json:"definitions,omitempty"`
	Parameters          map[string]*Parameter      `yaml:"parameters,omitempty" json:"parameters,omitempty"`
	Responses           map[string]*Response       `yaml:"responses,omitempty" json:"responses,omitempty"`
	SecurityDefinitions map[string]*SecurityScheme `yaml:"securityDefinitions,omitempty" json:"securityDefinitions,omitempty"`
	Security            []SecurityRequirement      `yaml:"security,omitempty" json:"security,omitzero"` // Written when non-nil, see [OAS2Document.MarshalYAML]
	Tags                []*Tag                     `yaml:"tags,omitempty" json:"tags,omitempty"`
	ExternalDocs        *ExternalDocs              `yaml:"externalDocs,omitempty" json:"externalDocs,omitempty"`
	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra      map[string]any `yaml:",inline" json:"-"`
	OASVersion OASVersion     `yaml:"-" json:"-"`
}

// MarshalYAML implements custom YAML marshaling for OAS2Document, writing a
// non-nil empty Security as `[]`, as [OAS3Document.MarshalYAML] does.
func (d *OAS2Document) MarshalYAML() (any, error) {
	if d == nil {
		return nil, nil
	}
	type Alias OAS2Document
	if d.Security == nil || len(d.Security) > 0 {
		return (*Alias)(d), nil
	}
	node, err := yamlEncodedMapping((*Alias)(d))
	if err != nil {
		return nil, err
	}
	insertYAMLKey(node, oas2DocumentYAMLOrder(), "security", emptyYAMLSequence())
	return node, nil
}

var oas2DocumentYAMLOrder = yamlFieldOrder[OAS2Document]()
