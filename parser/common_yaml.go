package parser

import (
	"go.yaml.in/yaml/v4"
)

// UnmarshalYAML implements custom YAML unmarshaling for ServerVariable.
//
// The alias type sheds this method so default struct decoding, including the
// inline Extra map, applies. The `default` is then read a second time into an
// any, which is how a string, including "", is told from a missing key, a null,
// or a scalar that is not a string: the YAML library resolves anchors and merge
// keys for that read as it does for the first. The first read would take an
// unquoted 8443 as the text "8443", so Default is set from the second, and only a
// string counts, as it does in the JSON and map decoders.
func (sv *ServerVariable) UnmarshalYAML(unmarshal func(any) error) error {
	type Alias ServerVariable
	node, err := yamlNodeOf(unmarshal)
	if err != nil {
		return err
	}
	if node == nil {
		// Another YAML library: the fields as declared. Its second read could
		// not be told from this library's, and would put its own reading of an
		// unquoted default in place of the text the first read made of it.
		return unmarshal((*Alias)(sv))
	}
	var alias Alias
	var written yamlWrittenDefault
	if err := unmarshal(&alias); err != nil {
		return err
	}
	if err := unmarshal(&written); err != nil {
		return err
	}

	serverVariableYAMLAnyFields().restoreMergeText(node, &alias)
	writtenDefaultYAMLAnyFields().restoreMergeText(node, &written)

	*sv = ServerVariable(alias)
	text, isString := written.Default.(string)
	sv.Default, sv.DefaultAbsent = text, !isString
	return nil
}

// yamlWrittenDefault reads the `default` of a ServerVariable as what was written.
type yamlWrittenDefault struct {
	Default any                  `yaml:"default"`
	Rest    map[string]yaml.Node `yaml:",inline"`
}

var (
	serverVariableYAMLAnyFields = yamlAnyFieldsOf[ServerVariable]()
	writtenDefaultYAMLAnyFields = yamlAnyFieldsOf[yamlWrittenDefault]()
)

// UnmarshalYAML implements custom YAML unmarshaling for Server.
//
// A variable written with no value (`port:`) never reaches
// ServerVariable.UnmarshalYAML, which is what records that no default was
// written, so it is recorded here. Such a variable is left with nothing set, as
// is one written `{default: ""}`, so only a server holding a variable with
// nothing set is read a second time, into a generic map that tells the two
// apart. The YAML library resolves anchors and merge keys for that read as it
// did for the first.
func (s *Server) UnmarshalYAML(unmarshal func(any) error) error {
	type Alias Server
	var alias Alias
	if err := unmarshal(&alias); err != nil {
		return err
	}
	if yamlMayLackExtension(alias.Extra) {
		// Only an extension has room for a `<<` that was left out.
		node, err := yamlNodeOf(unmarshal)
		if err != nil {
			return err
		}
		serverYAMLAnyFields().restoreMergeText(node, &alias)
	}
	*s = Server(alias)
	unset := false
	for _, variable := range s.Variables {
		if serverVariableIsUnset(variable) {
			unset = true
			break
		}
	}
	if !unset {
		return nil
	}
	var written struct {
		Variables map[string]any       `yaml:"variables"`
		Rest      map[string]yaml.Node `yaml:",inline"`
	}
	if err := unmarshal(&written); err != nil {
		if yamlFromAnotherLibrary(unmarshal) {
			return nil
		}
		return err
	}
	for name, value := range written.Variables {
		if variable, ok := s.Variables[name]; ok && value == nil {
			variable.DefaultAbsent = true
			s.Variables[name] = variable
		}
	}
	return nil
}

var serverYAMLAnyFields = yamlAnyFieldsOf[Server]()

// serverVariableIsUnset reports whether no field of v holds anything.
func serverVariableIsUnset(v ServerVariable) bool {
	return v.Default == "" && !v.DefaultAbsent && v.Description == "" && v.Enum == nil && v.Extra == nil
}

// MarshalYAML writes the variable with its default only when it has one, including
// "", so that writing a document out does not turn a missing default into a valid
// empty one. It has a value receiver because ServerVariable is held by value in
// Server.Variables.
func (sv ServerVariable) MarshalYAML() (any, error) {
	var out struct {
		Enum        []string       `yaml:"enum,omitempty"`
		Default     *string        `yaml:"default,omitempty"`
		Description string         `yaml:"description,omitempty"`
		Extra       map[string]any `yaml:",inline"`
	}
	out.Enum, out.Description, out.Extra = sv.Enum, sv.Description, sv.Extra
	if sv.HasDefault() {
		out.Default = &sv.Default
	}
	return out, nil
}

// UnmarshalYAML implements custom YAML unmarshaling for Response. A response left
// with no description is read a second time, into an any, to tell one written as
// "" from a missing one or a null.
func (r *Response) UnmarshalYAML(unmarshal func(any) error) error {
	type Alias Response
	var alias Alias
	if err := unmarshal(&alias); err != nil {
		return err
	}
	if yamlMayLackExtension(alias.Extra) || alias.Examples != nil {
		// Only these two have room for a `<<` that was left out.
		node, err := yamlNodeOf(unmarshal)
		if err != nil {
			return err
		}
		responseYAMLAnyFields().restoreMergeText(node, &alias)
	}
	*r = Response(alias)
	if r.Description != "" {
		return nil
	}
	var written struct {
		Description any                  `yaml:"description"`
		Rest        map[string]yaml.Node `yaml:",inline"`
	}
	if err := unmarshal(&written); err != nil {
		if yamlFromAnotherLibrary(unmarshal) {
			return nil
		}
		return err
	}
	_, r.EmptyDescription = written.Description.(string)
	return nil
}

// MarshalYAML writes the response as its fields say, with `description: ""` where
// the document wrote it.
func (r *Response) MarshalYAML() (any, error) {
	if r == nil {
		return nil, nil
	}
	type Alias Response
	if !r.writesEmptyDescription() {
		return (*Alias)(r), nil
	}
	node, err := yamlEncodedMapping((*Alias)(r))
	if err != nil {
		return nil, err
	}
	insertYAMLKey(node, responseYAMLOrder(), jsonKeyDescription,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: yamlTagStr, Style: yaml.DoubleQuotedStyle})
	return node, nil
}

var responseYAMLAnyFields = yamlAnyFieldsOf[Response]()

var responseYAMLOrder = yamlFieldOrder[Response]()

// UnmarshalYAML implements custom YAML unmarshaling for Encoding. An encoding left
// with no allowReserved is read a second time, into a pointer, to tell one written
// as false from a missing one or a null.
//
// It takes the unmarshal function and not the node, and looks over what is below
// it first, since an encoding can hold encodings: yaml_shape.go says why.
func (e *Encoding) UnmarshalYAML(unmarshal func(any) error) error {
	node, err := yamlCheckedNodeOf(unmarshal)
	if err != nil {
		return err
	}
	return e.unmarshalYAMLNode(node, unmarshal)
}

// unmarshalYAMLNode decodes node, which is what unmarshal decodes, into e. The
// caller has seen that no anchor below it holds itself.
func (e *Encoding) unmarshalYAMLNode(node *yaml.Node, unmarshal func(any) error) error {
	type Alias Encoding
	switch {
	case node == nil:
		// Another YAML library: the fields as declared.
		var alias Alias
		if err := unmarshal(&alias); err != nil {
			return err
		}
		*e = Encoding(alias)
	case node.Kind != yaml.MappingNode:
		// The alias type sheds this method, and the library's refusal names it
		// and the kind that was written.
		return unmarshal(new(Alias))
	default:
		if _, err := encodingYAMLShape().decode(unmarshal, e); err != nil {
			return err
		}
		encodingYAMLAnyFields().restoreMergeText(node, e)
	}
	if e.AllowReserved {
		return nil
	}
	// The other keys are taken as nodes, which reads nothing below them, so that a
	// decoder set to refuse unknown fields does not refuse them here.
	var written struct {
		AllowReserved *bool                `yaml:"allowReserved"`
		Rest          map[string]yaml.Node `yaml:",inline"`
	}
	if err := unmarshal(&written); err != nil {
		if node == nil {
			return nil // another YAML library
		}
		return err
	}
	e.AllowReservedFalse = written.AllowReserved != nil
	return nil
}

var encodingYAMLAnyFields = yamlAnyFieldsOf[Encoding]()

// An encoding leads back to itself by its own fields and through the content of
// a header, so each type on both ways is read below one as a type that does not
// look again. yamlCheckedSchema says what such a type is.
var (
	encodingYAMLShape = newYAMLShape[Encoding](
		readHeldAs[Encoding, yamlCheckedEncoding](),
		readHeldAs[Header, yamlCheckedHeader](),
	)
	headerYAMLShape = newYAMLShape[Header](
		readHeldAs[Schema, yamlCheckedSchema](),
		readHeldAs[MediaType, yamlCheckedMediaType](),
	)
	mediaTypeYAMLShape = newYAMLShape[MediaType](
		readHeldAs[Schema, yamlCheckedSchema](),
		readHeldAs[Encoding, yamlCheckedEncoding](),
	)
)

// yamlCheckedEncoding is an Encoding below an encoding.
type yamlCheckedEncoding struct {
	encoding Encoding
}

// UnmarshalYAML decodes as Encoding.UnmarshalYAML does, without the look.
func (e *yamlCheckedEncoding) UnmarshalYAML(unmarshal func(any) error) error {
	node, err := yamlNodeOf(unmarshal)
	if err != nil {
		return err
	}
	return e.encoding.unmarshalYAMLNode(node, unmarshal)
}

// yamlCheckedHeader is a Header below an encoding.
type yamlCheckedHeader struct {
	header Header
}

// UnmarshalYAML decodes the fields as declared, what they hold as checked.
func (h *yamlCheckedHeader) UnmarshalYAML(unmarshal func(any) error) error {
	_, err := headerYAMLShape().decode(unmarshal, &h.header)
	return err
}

// yamlCheckedMediaType is a MediaType below an encoding.
type yamlCheckedMediaType struct {
	mediaType MediaType
}

// UnmarshalYAML decodes the fields as declared, what they hold as checked.
func (m *yamlCheckedMediaType) UnmarshalYAML(unmarshal func(any) error) error {
	_, err := mediaTypeYAMLShape().decode(unmarshal, &m.mediaType)
	return err
}

// MarshalYAML writes the encoding as its fields say, with `allowReserved: false`
// where the document wrote it. It returns no node, since encodings nest and each
// level that built one would write and read back everything below it.
func (e *Encoding) MarshalYAML() (any, error) {
	if e == nil {
		return nil, nil
	}
	if e.HasAllowReserved() {
		return e.withAllowReservedWritten(), nil
	}
	type Alias Encoding
	return (*Alias)(e), nil
}
