package parser

// Info provides metadata about the API
// Common across all OAS versions (2.0, 3.0, 3.1, 3.2)
type Info struct {
	Title          string   `yaml:"title" json:"title"`
	Description    string   `yaml:"description,omitempty" json:"description,omitempty"`
	TermsOfService string   `yaml:"termsOfService,omitempty" json:"termsOfService,omitempty"`
	Contact        *Contact `yaml:"contact,omitempty" json:"contact,omitempty"`
	License        *License `yaml:"license,omitempty" json:"license,omitempty"`
	Version        string   `yaml:"version" json:"version"`
	// OAS 3.1+ additions
	Summary string `yaml:"summary,omitempty" json:"summary,omitempty"`
	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	// and any other fields not explicitly defined in the struct
	Extra map[string]any `yaml:",inline" json:"-"`
}

// Contact information for the exposed API
type Contact struct {
	Name  string `yaml:"name,omitempty" json:"name,omitempty"`
	URL   string `yaml:"url,omitempty" json:"url,omitempty"`
	Email string `yaml:"email,omitempty" json:"email,omitempty"`
	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`
}

// License information for the exposed API
type License struct {
	Name       string `yaml:"name" json:"name"`
	URL        string `yaml:"url,omitempty" json:"url,omitempty"`
	Identifier string `yaml:"identifier,omitempty" json:"identifier,omitempty"` // OAS 3.1+
	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`
}

// ExternalDocs allows referencing external documentation
type ExternalDocs struct {
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	URL         string `yaml:"url" json:"url"`
	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`
}

// Tag adds metadata to a single tag used by operations
type Tag struct {
	Name         string        `yaml:"name" json:"name"`
	Description  string        `yaml:"description,omitempty" json:"description,omitempty"`
	ExternalDocs *ExternalDocs `yaml:"externalDocs,omitempty" json:"externalDocs,omitempty"`

	// Summary is a short display name for the tag (OAS 3.2+).
	Summary string `yaml:"summary,omitempty" json:"summary,omitempty"` // OAS 3.2+
	// Parent names another tag this one nests under, forming a tag hierarchy
	// (OAS 3.2+). The value is a tag name, not a reference.
	Parent string `yaml:"parent,omitempty" json:"parent,omitempty"` // OAS 3.2+
	// Kind classifies how tooling should treat the tag, e.g. "nav" or "badge"
	// (OAS 3.2+).
	Kind string `yaml:"kind,omitempty" json:"kind,omitempty"` // OAS 3.2+

	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`
}

// Server represents a Server object (OAS 3.0+)
type Server struct {
	URL         string                    `yaml:"url" json:"url"`
	Description string                    `yaml:"description,omitempty" json:"description,omitempty"`
	Variables   map[string]ServerVariable `yaml:"variables,omitempty" json:"variables,omitempty"`

	// Name is a short identifier for the server, unique among the servers of the
	// document it appears in (OAS 3.2+).
	Name string `yaml:"name,omitempty" json:"name,omitempty"` // OAS 3.2+

	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`
}

// ServerVariable represents a Server Variable object (OAS 3.0+)
type ServerVariable struct {
	Enum        []string `yaml:"enum,omitempty" json:"enum,omitempty"`
	Default     string   `yaml:"default" json:"default"`
	Description string   `yaml:"description,omitempty" json:"description,omitempty"`
	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`

	// DefaultAbsent records that the document wrote no string `default`. The field
	// is REQUIRED and is a string, so that is an error, but "" is a valid default
	// and a string cannot tell the two apart. Every decoder sets this when the key
	// is missing or its value is not a string, a null, a number and a boolean
	// included; a ServerVariable built in Go leaves it false, which reads as "the
	// default is whatever Default holds". It is not part of the serialized form.
	DefaultAbsent bool `yaml:"-" json:"-"`
}

// HasDefault reports whether the variable has the default the specification
// requires. An empty Default counts, unless a decoder recorded that none was
// written.
func (sv ServerVariable) HasDefault() bool {
	return sv.Default != "" || !sv.DefaultAbsent
}

// Reference represents a JSON Reference ($ref)
type Reference struct {
	Ref         string `yaml:"$ref" json:"$ref"`
	Summary     string `yaml:"summary,omitempty" json:"summary,omitempty"`         // OAS 3.1+
	Description string `yaml:"description,omitempty" json:"description,omitempty"` // OAS 3.1+
	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`
}
