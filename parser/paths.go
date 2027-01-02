package parser

import (
	"errors"
	"fmt"
	"slices"

	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/yamlutil"
)

// Paths holds the relative paths to the individual endpoints
type Paths map[string]*PathItem

// IsZero reports whether the Paths Object is absent. An empty one is not zero:
// `paths: {}` is how an OAS 3.0 document with no operations satisfies the
// requirement that `paths` be present, so the writers keep it (#519). Both the
// YAML `omitempty` and the JSON `omitzero` options consult this method.
func (p Paths) IsZero() bool {
	return p == nil
}

// PathItem describes the operations available on a single path
type PathItem struct {
	Ref         string       `yaml:"$ref,omitempty" json:"$ref,omitempty"`
	Summary     string       `yaml:"summary,omitempty" json:"summary,omitempty"`         // OAS 3.0+
	Description string       `yaml:"description,omitempty" json:"description,omitempty"` // OAS 3.0+
	Get         *Operation   `yaml:"get,omitempty" json:"get,omitempty"`
	Put         *Operation   `yaml:"put,omitempty" json:"put,omitempty"`
	Post        *Operation   `yaml:"post,omitempty" json:"post,omitempty"`
	Delete      *Operation   `yaml:"delete,omitempty" json:"delete,omitempty"`
	Options     *Operation   `yaml:"options,omitempty" json:"options,omitempty"`
	Head        *Operation   `yaml:"head,omitempty" json:"head,omitempty"`
	Patch       *Operation   `yaml:"patch,omitempty" json:"patch,omitempty"`
	Trace       *Operation   `yaml:"trace,omitempty" json:"trace,omitempty"`     // OAS 3.0+
	Query       *Operation   `yaml:"query,omitempty" json:"query,omitempty"`     // OAS 3.2+
	Servers     []*Server    `yaml:"servers,omitempty" json:"servers,omitempty"` // OAS 3.0+
	Parameters  []*Parameter `yaml:"parameters,omitempty" json:"parameters,omitempty"`
	// OAS 3.2+ additions
	AdditionalOperations map[string]*Operation `yaml:"additionalOperations,omitempty" json:"additionalOperations,omitempty"` // OAS 3.2+
	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`
}

// Operation describes a single API operation on a path.
//
// Security, Consumes and Produces are written whenever they are non-nil, even
// when empty: an empty list on an operation replaces the document's list, while
// a nil one inherits it (#725, #700). Their YAML tags say omitempty because a YAML tag
// cannot say "omit only when nil"; [Operation.MarshalYAML] writes the empty ones
// back. Responses is omitted when nil, since OAS 3.1 lets an operation leave it
// out and null is not a Responses Object.
type Operation struct {
	Tags         []string             `yaml:"tags,omitempty" json:"tags,omitempty"`
	Summary      string               `yaml:"summary,omitempty" json:"summary,omitempty"`
	Description  string               `yaml:"description,omitempty" json:"description,omitempty"`
	ExternalDocs *ExternalDocs        `yaml:"externalDocs,omitempty" json:"externalDocs,omitempty"`
	OperationID  string               `yaml:"operationId,omitempty" json:"operationId,omitempty"`
	Parameters   []*Parameter         `yaml:"parameters,omitempty" json:"parameters,omitempty"`
	RequestBody  *RequestBody         `yaml:"requestBody,omitempty" json:"requestBody,omitempty"` // OAS 3.0+
	Responses    *Responses           `yaml:"responses,omitempty" json:"responses,omitempty"`
	Callbacks    map[string]*Callback `yaml:"callbacks,omitempty" json:"callbacks,omitempty"` // OAS 3.0+
	// CallbackRefs holds the `callbacks` entries written as Reference Objects.
	// See [Callback] for why they are carried apart from Callbacks.
	CallbackRefs map[string]*Reference `yaml:"-" json:"-"` // OAS 3.0+
	Deprecated   bool                  `yaml:"deprecated,omitempty" json:"deprecated,omitempty"`
	Security     []SecurityRequirement `yaml:"security,omitempty" json:"security,omitzero"`
	Servers      []*Server             `yaml:"servers,omitempty" json:"servers,omitempty"` // OAS 3.0+
	// OAS 2.0 specific
	Consumes []string `yaml:"consumes,omitempty" json:"consumes,omitzero"` // OAS 2.0
	Produces []string `yaml:"produces,omitempty" json:"produces,omitzero"` // OAS 2.0
	Schemes  []string `yaml:"schemes,omitempty" json:"schemes,omitempty"`  // OAS 2.0
	// ResolvedFrom is the reference to the path item this operation is written in,
	// when [WithResolveRefs] copied it to a path item of `paths`, `webhooks` or
	// `components.pathItems` that the document writes as that $ref. For a chain of
	// references within the document it is the last one, as a JSON Pointer with no
	// percent-encoding ("#/components/pathItems/Pets"). It is never written to JSON
	// or YAML, and two operations that differ only in it are equal.
	ResolvedFrom string `yaml:"-" json:"-"`
	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`
}

// Responses is a container for the expected responses of an operation
type Responses struct {
	Default *Response            `yaml:"default,omitempty" json:"default,omitempty"`
	Codes   map[string]*Response `yaml:"-" json:"-"` // Handled by custom marshaler
	// Extra holds the specification extensions (keys starting with "x-"). Any
	// other key that is not `default` is held in Codes, a status code or not.
	// The Responses Object admits them like any other OAS object, and they are
	// not status codes, so they are held apart from Codes: a caller ranging
	// Codes is asking about status codes and must not be handed an extension.
	//
	// Both marshalers merge Default, Codes and Extra back into the single
	// object the specification describes. Codes cannot carry the `,inline`
	// tag alongside this field because the YAML library permits only one
	// inline map per struct.
	Extra map[string]any `yaml:"-" json:"-"`
}

// IsEmpty reports whether a Responses Object that is present holds no response.
// Only Default and the entries of Codes are responses: the specification
// extensions in Extra are not. A nil receiver is an absent object, which is a
// different question, so it reports false.
func (r *Responses) IsEmpty() bool {
	return r != nil && r.Default == nil && len(r.Codes) == 0
}

// UnmarshalYAML implements custom unmarshaling for Responses. It sorts the
// mapping's keys into Default, Extra and Codes: `default` to its own field, a
// specification extension (e.g. "x-custom") to Extra, and everything else to
// Codes.
//
// A key that is no legal status code is not rejected here. It lands in Codes and
// validateStructure reports it, so that a document's verdict does not depend on
// which decoder read it. It returns an error only when a value cannot be decoded
// into the type its key calls for.
func (r *Responses) UnmarshalYAML(unmarshal func(any) error) error {
	node, err := yamlNodeOf(unmarshal)
	if err != nil {
		return err
	}
	if node == nil {
		// Another YAML library, which cannot hand over its nodes.
		return r.unmarshalYAMLFromText(unmarshal)
	}
	if node.Kind != yaml.MappingNode {
		// Left to the library, which refuses it by the type it is read as.
		var mapping map[string]any
		return unmarshal(&mapping)
	}

	// The mapping is read by the caller's decoder each time. The first read
	// takes each value as the node it is, building nothing, which gives the
	// keys. The second builds each value that is not an extension's as a
	// response, and keeps what it was refused for until the keys are gone
	// through in order. A third, further down, is made only where a key is an
	// extension, and builds those.
	var nodes map[string]yaml.Node
	if err := unmarshal(&nodes); err != nil {
		return err
	}
	// With a merge key in the mapping, both later reads take plain strings
	// for keys and so build every value: the library knows what is written
	// beside a merge by its keys as plain values, and a key of another type
	// lets what is merged in replace it.
	merged := yamlHasMergeKey(node)
	var (
		entries      map[yamlResponseKey]yamlResponseEntry
		mergeEntries map[string]yamlResponseEntry
	)
	if merged {
		err = unmarshal(&mergeEntries)
	} else {
		err = unmarshal(&entries)
	}
	if err != nil {
		// What the library refuses here itself, the first read having passed,
		// is a list tagged as a null, which it will not put into an entry. The
		// loop below reads such a value from its node. Anything else ends it.
		var refused *yaml.LoadErrors
		if !errors.As(err, &refused) {
			return err
		}
	}

	// Filled apart from r, which is left as it was when the document is
	// refused. Nothing it held before is kept when it is not: a reused value
	// reflects this document alone.
	read := Responses{Codes: make(map[string]*Response)}

	// In key order, so that which of several faulty values is reported is the
	// same on every run.
	var extensions []string
	for _, key := range maputil.SortedKeys(nodes) {
		if httputil.IsExtensionKey(key) {
			// A specification extension, which the Responses Object admits.
			// It is not a status code, so it does not belong in Codes.
			extensions = append(extensions, key)
			continue
		}
		value := nodes[key]
		if value.Kind == yaml.AliasNode && value.Alias != nil {
			value = *value.Alias
		}
		entry := entries[yamlResponseKey(key)]
		if merged {
			entry = mergeEntries[key]
		}
		response, err := entry.decoded(&value)
		if err != nil {
			if key == jsonKeyDefault {
				return fmt.Errorf("failed to unmarshal default response: %w", err)
			}
			return fmt.Errorf("failed to unmarshal response for status code %s: %w", key, err)
		}
		if key == jsonKeyDefault {
			read.Default = response
			continue
		}
		// Everything else is a status code, and a key that is not one is kept
		// rather than rejected here: validateStructure reports it, the way it
		// does for a document decoded from a map. Rejecting at this depth is
		// what made the same document pass or fail depending on which decoder
		// ran (#449).
		read.Codes[key] = response
	}

	if len(extensions) > 0 {
		// An extension is read as the decoder reads a value with no type to go
		// by, and by the caller's decoder as well: a decoder of its own would
		// see little but what an alias inside the extension leads to, and
		// refuse one use of a large anchor as excessive aliasing.
		var (
			generic      map[yamlExtensionKey]yamlGeneric
			mergeGeneric map[string]any
		)
		if merged {
			err = unmarshal(&mergeGeneric)
		} else {
			err = unmarshal(&generic)
		}
		if err != nil {
			return err
		}
		read.Extra = make(map[string]any, len(extensions))
		for _, key := range extensions {
			if merged {
				read.Extra[key] = mergeGeneric[key]
				continue
			}
			read.Extra[key] = generic[yamlExtensionKey(key)]
		}
		for key, built := range read.Extra {
			value := nodes[key]
			read.Extra[key] = yamlWithMergeText(&value, built)
		}
	}
	*r = read
	return nil
}

// yamlHasMergeKey reports whether a mapping holds a merge key itself.
func yamlHasMergeKey(mapping *yaml.Node) bool {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if key := mapping.Content[i]; key.Kind == yaml.ScalarNode && key.ShortTag() == yamlTagMerge {
			return true
		}
	}
	return false
}

// yamlResponseKey and yamlExtensionKey are the keys of a `responses` mapping
// in a read that builds only some of its values: the library builds no value
// for a key it could not read, so each key type refuses the keys of the other
// kind. A response is then never built as an extension. Nor is an extension
// built as a response, which would be refused as one with a message for each
// alias of it that quotes the whole of a long tag. A mapping with a merge key
// is read with plain strings for keys instead, and pays for both.
type (
	yamlResponseKey  string
	yamlExtensionKey string
)

// yamlGeneric is a value read with no type to go by. It is a type of its own
// because the library would take a map of yamlExtensionKey to `any` as the
// type for every mapping with string keys below it.
type yamlGeneric any

// errYAMLKeySkipped is what a key type returns for a key of the other kind.
// The library reads an empty list as a refusal with nothing to report.
var errYAMLKeySkipped = &yaml.LoadErrors{}

// UnmarshalYAML reads the key unless it is an extension's.
func (k *yamlResponseKey) UnmarshalYAML(unmarshal func(any) error) error {
	key, err := yamlResponsesKey(unmarshal, false)
	*k = yamlResponseKey(key)
	return err
}

// UnmarshalYAML reads the key only if it is an extension's.
func (k *yamlExtensionKey) UnmarshalYAML(unmarshal func(any) error) error {
	key, err := yamlResponsesKey(unmarshal, true)
	*k = yamlExtensionKey(key)
	return err
}

// yamlResponsesKey reads a key as the text a map of strings is given, and
// refuses it when it is not of the kind asked for.
func yamlResponsesKey(unmarshal func(any) error, extension bool) (string, error) {
	var key string
	if err := unmarshal(&key); err != nil {
		return "", err
	}
	if httputil.IsExtensionKey(key) != extension {
		return "", errYAMLKeySkipped
	}
	return key, nil
}

// yamlResponseEntry is one value of a `responses` mapping built as a response,
// with what it was refused for.
//
// Each response used to be written out as text and read back by a decoder of
// its own. A long text used through an alias was written once for every use of
// it. Decoding each from its node instead would not do either: a decoder that
// starts inside a response cannot hold the document to the library's limit on
// aliases, which is a share of all the values built, and refuses a valid
// document for one alias of a large schema.
type yamlResponseEntry struct {
	response *Response // set by UnmarshalYAML, which the library does not call for a null
	err      error
}

// decoded returns the response the entry holds, or what it was refused for.
// value is the node of the same value, which decoded may change.
func (e yamlResponseEntry) decoded(value *yaml.Node) (*Response, error) {
	switch {
	case value.Kind == yaml.ScalarNode && value.ShortTag() == yamlTagNull:
		// Written as a null: a response with nothing set. The entry may hold
		// another value of the key, which a null merged in does not replace.
		return new(Response), nil
	case value.Kind != yaml.ScalarNode && value.ShortTag() == yamlTagNull:
		// A collection tagged as a null. The library calls no method for it
		// and fills an entry with nothing, so it is read from its node, by a
		// decoder of its own, as the collection it is.
		value.Tag = ""
		response := new(Response)
		return response, value.Decode(response)
	case e.response == nil:
		// The library built no entry for the key.
		return new(Response), nil
	case e.err != nil:
		return nil, e.err
	}
	return e.response, nil
}

// UnmarshalYAML builds the value as a response and keeps the refusal.
func (e *yamlResponseEntry) UnmarshalYAML(unmarshal func(any) error) error {
	*e = yamlResponseEntry{response: new(Response)}
	e.err = unmarshal(e.response)
	// The library's list shares its storage with the decoder's own, which goes
	// on to write there, so the refusals are taken out of it. The copy is also
	// what makes it safe to wrap (see yaml_shape.go).
	var list *yaml.LoadErrors
	if errors.As(e.err, &list) {
		e.err = &yaml.LoadErrors{Errors: slices.Clone(list.Errors)}
	}
	return nil
}

// unmarshalYAMLFromText is UnmarshalYAML as it was before it read nodes, for a
// caller from another YAML library: every value is read with no type to go by,
// and a response is then written out as text and read back by this package's
// library.
func (r *Responses) unmarshalYAMLFromText(unmarshal func(any) error) error {
	// First unmarshal into a raw map to inspect all fields
	var raw map[string]any
	if err := unmarshal(&raw); err != nil {
		return err
	}

	// Reset every field, so decoding into a reused value reflects this document
	// alone rather than merging with whatever it held before.
	r.Codes = make(map[string]*Response)
	r.Extra = nil
	r.Default = nil

	// Process each field
	for _, key := range maputil.SortedKeys(raw) {
		value := raw[key]
		if key == jsonKeyDefault {
			// Handle the default response
			valueBytes, err := yamlMarshalValue(value)
			if err != nil {
				return fmt.Errorf("failed to marshal default response: %w", err)
			}
			var defaultResp Response
			if err := yamlUnmarshalValue(valueBytes, &defaultResp); err != nil {
				return fmt.Errorf("failed to unmarshal default response: %w", err)
			}
			r.Default = &defaultResp
		} else if httputil.IsExtensionKey(key) {
			// A specification extension, which the Responses Object admits.
			// It is not a status code, so it does not belong in Codes.
			if r.Extra == nil {
				r.Extra = make(map[string]any)
			}
			r.Extra[key] = value
		} else {
			// Everything else is a status code, and a key that is not one is
			// kept rather than rejected here: validateStructure reports it, the
			// way it does for a document decoded from a map. Rejecting at this
			// depth is what made the same document pass or fail depending on
			// which decoder ran (#449).
			valueBytes, err := yamlMarshalValue(value)
			if err != nil {
				return fmt.Errorf("failed to marshal response for status code %s: %w", key, err)
			}
			var resp Response
			if err := yamlUnmarshalValue(valueBytes, &resp); err != nil {
				return fmt.Errorf("failed to unmarshal response for status code %s: %w", key, err)
			}
			r.Codes[key] = &resp
		}
	}

	return nil
}

// defaultValue resolves the `default` key, which the Default field holds for
// any parsed document and which a caller-assembled one may also place in Codes
// or Extra. Codes wins, then Default, then Extra, which is the order
// [Responses.MarshalJSON] produces by construction.
//
// No decode path can produce a clash: all three route `default` to the field.
func (r *Responses) defaultValue() (any, bool) {
	if resp, ok := r.Codes[jsonKeyDefault]; ok {
		return resp, true
	}
	if r.Default != nil {
		return r.Default, true
	}
	value, ok := r.Extra[jsonKeyDefault]
	return value, ok
}

// MarshalYAML implements custom YAML marshaling for Responses, merging Default,
// Codes and Extra back into the single object the specification describes.
//
// Key order is fixed rather than left to map iteration: `default` first, then
// the status codes and extensions together in sorted order. A result that
// varies between runs of the same binary makes any diff of the output useless
// (#425).
func (r *Responses) MarshalYAML() (any, error) {
	if r == nil {
		return nil, nil
	}
	out := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}

	appendPair := func(key string, value any) error {
		keyNode := scalarNode(yamlTagStr, key)
		// A plain node says less than the encoder writes for some other keys: it
		// leaves "yes" unquoted.
		if key != jsonKeyDefault && !httputil.IsStatusCode(key) {
			var err error
			if keyNode, err = yamlutil.EncodeNode(key); err != nil {
				return fmt.Errorf("failed to encode responses key %s: %w", key, err)
			}
		}
		valueNode, err := yamlutil.EncodeNode(value)
		if err != nil {
			return fmt.Errorf("failed to encode response for key %s: %w", key, err)
		}
		out.Content = append(out.Content, keyNode, valueNode)
		return nil
	}

	// `default` has a field of its own and can also be held as a map entry by
	// a caller-assembled document. Resolve it to one value, with the same
	// precedence [Responses.MarshalJSON] applies, and emit it once: a mapping
	// carrying the key twice does not parse back.
	if value, ok := r.defaultValue(); ok {
		if err := appendPair(jsonKeyDefault, value); err != nil {
			return nil, err
		}
	}

	keys := make([]string, 0, len(r.Codes)+len(r.Extra))
	for code := range r.Codes {
		if code != jsonKeyDefault {
			keys = append(keys, code)
		}
	}
	for key := range r.Extra {
		// A caller-assembled document can hold one key in both maps. Codes
		// wins, and emitting the key once keeps the output a valid mapping.
		if _, dup := r.Codes[key]; dup || key == jsonKeyDefault {
			continue
		}
		keys = append(keys, key)
	}
	slices.Sort(keys)

	for _, key := range keys {
		var value any
		if resp, ok := r.Codes[key]; ok {
			value = resp
		} else {
			value = r.Extra[key]
		}
		if err := appendPair(key, value); err != nil {
			return nil, err
		}
	}

	return out, nil
}

// Response describes a single response from an API Operation.
//
// Description is tagged omitempty for the same reason as [Parameter.Name]: a
// $ref response would otherwise serialize with an empty description sibling.
type Response struct {
	Ref         string                `yaml:"$ref,omitempty" json:"$ref,omitempty"`
	Description string                `yaml:"description,omitempty" json:"description,omitempty"`
	Headers     map[string]*Header    `yaml:"headers,omitempty" json:"headers,omitempty"`
	Content     map[string]*MediaType `yaml:"content,omitempty" json:"content,omitempty"` // OAS 3.0+
	Links       map[string]*Link      `yaml:"links,omitempty" json:"links,omitempty"`     // OAS 3.0+

	// Summary is a short description of the response, alongside the longer
	// Description (OAS 3.2+).
	Summary string `yaml:"summary,omitempty" json:"summary,omitempty"` // OAS 3.2+

	// OAS 2.0 specific
	Schema   *Schema        `yaml:"schema,omitempty" json:"schema,omitempty"`     // OAS 2.0
	Examples map[string]any `yaml:"examples,omitempty" json:"examples,omitempty"` // OAS 2.0
	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`

	// EmptyDescription records that the document wrote the description as "". The
	// field is required before OAS 3.2 and "" is a valid value for it, which
	// Description alone cannot tell from a missing one. Every decoder sets it, and
	// it is written back as `description: ""`. It says nothing where Description
	// holds text. Use [Response.HasDescription] rather than reading this directly.
	EmptyDescription bool `yaml:"-" json:"-"`
}

// HasDescription reports whether the response has a description, "" included. A
// response built in Go with neither field set has none.
func (r *Response) HasDescription() bool {
	return r.Description != "" || r.EmptyDescription
}

// writesEmptyDescription reports whether r is written with `description: ""`,
// which omitempty would drop.
func (r *Response) writesEmptyDescription() bool {
	return r.Description == "" && r.EmptyDescription
}

// Link represents a possible design-time link for a response (OAS 3.0+)
type Link struct {
	Ref          string         `yaml:"$ref,omitempty" json:"$ref,omitempty"`
	OperationRef string         `yaml:"operationRef,omitempty" json:"operationRef,omitempty"`
	OperationID  string         `yaml:"operationId,omitempty" json:"operationId,omitempty"`
	Parameters   map[string]any `yaml:"parameters,omitempty" json:"parameters,omitempty"`
	RequestBody  any            `yaml:"requestBody,omitempty" json:"requestBody,omitempty"`
	Description  string         `yaml:"description,omitempty" json:"description,omitempty"`
	Server       *Server        `yaml:"server,omitempty" json:"server,omitempty"`
	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`
}

// MediaType provides schema and examples for the media type (OAS 3.0+)
//
// The three OAS 3.2 fields describe sequential media types (a stream of items such
// as JSON Lines or multipart), where the schema and encoding apply to each item
// rather than to the payload as a whole.
// https://spec.openapis.org/oas/v3.2.0.html#media-type-object
type MediaType struct {
	Schema   *Schema              `yaml:"schema,omitempty" json:"schema,omitempty"`
	Example  any                  `yaml:"example,omitempty" json:"example,omitempty"`
	Examples map[string]*Example  `yaml:"examples,omitempty" json:"examples,omitempty"`
	Encoding map[string]*Encoding `yaml:"encoding,omitempty" json:"encoding,omitempty"`

	// ItemSchema describes each item of a sequential media type (OAS 3.2+).
	ItemSchema *Schema `yaml:"itemSchema,omitempty" json:"itemSchema,omitempty"` // OAS 3.2+
	// ItemEncoding describes how each item of a sequential media type is encoded
	// (OAS 3.2+).
	ItemEncoding *Encoding `yaml:"itemEncoding,omitempty" json:"itemEncoding,omitempty"` // OAS 3.2+
	// PrefixEncoding describes the encoding of the leading items of a sequential
	// media type positionally, the way prefixItems does for a schema (OAS 3.2+).
	PrefixEncoding []*Encoding `yaml:"prefixEncoding,omitempty" json:"prefixEncoding,omitempty"` // OAS 3.2+

	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`
}

// Example represents an example object (OAS 3.0+)
type Example struct {
	Ref           string `yaml:"$ref,omitempty" json:"$ref,omitempty"`
	Summary       string `yaml:"summary,omitempty" json:"summary,omitempty"`
	Description   string `yaml:"description,omitempty" json:"description,omitempty"`
	Value         any    `yaml:"value,omitempty" json:"value,omitempty"`
	ExternalValue string `yaml:"externalValue,omitempty" json:"externalValue,omitempty"`

	// DataValue holds the example as structured data, superseding Value (OAS 3.2+).
	// https://spec.openapis.org/oas/v3.2.0.html#example-data-value
	//
	// Its exclusivity with Value is enforced by the validator, not here: a parser
	// that rejected the pair could not round trip the document to report it.
	DataValue any `yaml:"dataValue,omitempty" json:"dataValue,omitempty"` // OAS 3.2+
	// SerializedValue holds the example already serialized for its media type,
	// excluding Value and ExternalValue (OAS 3.2+).
	// https://spec.openapis.org/oas/v3.2.0.html#example-serialized-value
	SerializedValue string `yaml:"serializedValue,omitempty" json:"serializedValue,omitempty"` // OAS 3.2+

	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`
}

// Encoding defines encoding for a specific property (OAS 3.0+)
// https://spec.openapis.org/oas/v3.2.0.html#encoding-object
//
// OAS 3.2 makes this type recursive: an encoding may describe its own nested
// properties or sequence items. Anything walking an Encoding must recurse through
// Encoding, ItemEncoding, and PrefixEncoding.
type Encoding struct {
	ContentType   string             `yaml:"contentType,omitempty" json:"contentType,omitempty"`
	Headers       map[string]*Header `yaml:"headers,omitempty" json:"headers,omitempty"`
	Style         string             `yaml:"style,omitempty" json:"style,omitempty"`
	Explode       *bool              `yaml:"explode,omitempty" json:"explode,omitempty"`
	AllowReserved bool               `yaml:"allowReserved,omitempty" json:"allowReserved,omitempty"`

	// Encoding describes the encoding of nested properties (OAS 3.2+).
	Encoding map[string]*Encoding `yaml:"encoding,omitempty" json:"encoding,omitempty"` // OAS 3.2+
	// ItemEncoding describes the encoding of each item of a sequence (OAS 3.2+).
	ItemEncoding *Encoding `yaml:"itemEncoding,omitempty" json:"itemEncoding,omitempty"` // OAS 3.2+
	// PrefixEncoding describes the encoding of the leading items of a sequence
	// positionally (OAS 3.2+).
	PrefixEncoding []*Encoding `yaml:"prefixEncoding,omitempty" json:"prefixEncoding,omitempty"` // OAS 3.2+

	// Extra holds each key of the object that has no field here: the specification
	// extensions (keys starting with "x-") and any key the specification does not
	// define.
	Extra map[string]any `yaml:",inline" json:"-"`

	// AllowReservedFalse records that the document wrote `allowReserved: false`.
	// From OAS 3.2 a value written there, false included, means that ContentType is
	// ignored in a form, and AllowReserved alone cannot tell false from a missing
	// field. Every decoder sets it, and it is written back as `allowReserved: false`.
	// It says nothing where AllowReserved is true. Use [Encoding.HasAllowReserved]
	// rather than reading this directly.
	AllowReservedFalse bool `yaml:"-" json:"-"`
}

// HasAllowReserved reports whether the encoding has a value for allowReserved,
// false included. An encoding built in Go with neither field set has none.
func (e *Encoding) HasAllowReserved() bool {
	return e.AllowReserved || e.AllowReservedFalse
}

// withAllowReservedWritten returns e as a type that writes allowReserved when it is
// false too, which omitempty drops. The type is declared here because the decoder
// generator takes every type of the package with an Extra field for one a document
// holds. The conversion
// compiles only while the type has the fields of Encoding in the same order, and
// TestEncodingWithAllowReservedWrittenHasTheSameTags compares the tags.
func (e *Encoding) withAllowReservedWritten() any {
	type written struct {
		ContentType        string               `yaml:"contentType,omitempty" json:"contentType,omitempty"`
		Headers            map[string]*Header   `yaml:"headers,omitempty" json:"headers,omitempty"`
		Style              string               `yaml:"style,omitempty" json:"style,omitempty"`
		Explode            *bool                `yaml:"explode,omitempty" json:"explode,omitempty"`
		AllowReserved      bool                 `yaml:"allowReserved" json:"allowReserved"`
		Encoding           map[string]*Encoding `yaml:"encoding,omitempty" json:"encoding,omitempty"`
		ItemEncoding       *Encoding            `yaml:"itemEncoding,omitempty" json:"itemEncoding,omitempty"`
		PrefixEncoding     []*Encoding          `yaml:"prefixEncoding,omitempty" json:"prefixEncoding,omitempty"`
		Extra              map[string]any       `yaml:",inline" json:"-"`
		AllowReservedFalse bool                 `yaml:"-" json:"-"`
	}
	return (*written)(e)
}

// yamlMarshalValue marshals a value to YAML bytes for re-parsing
func yamlMarshalValue(value any) ([]byte, error) {
	return yamlutil.Marshal(value)
}

// yamlUnmarshalValue unmarshals YAML bytes into a target
func yamlUnmarshalValue(data []byte, target any) error {
	return yaml.Unmarshal(data, target)
}
