package parser

import (
	"errors"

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
func (sv *ServerVariable) UnmarshalYAML(node *yaml.Node) error {
	type Alias ServerVariable
	var alias Alias
	var written struct {
		Default any `yaml:"default"`
	}
	if err := errors.Join(node.Decode(&alias), node.Decode(&written)); err != nil {
		return err
	}

	*sv = ServerVariable(alias)
	text, isString := written.Default.(string)
	sv.Default, sv.DefaultAbsent = text, !isString
	return nil
}

// UnmarshalYAML implements custom YAML unmarshaling for Server.
//
// A variable written with no value (`port:`) never reaches
// ServerVariable.UnmarshalYAML, which is what records that no default was
// written, so it is recorded here. Such a variable is left with nothing set, as
// is one written `{default: ""}`, so only a server holding a variable with
// nothing set is read a second time, into a generic map that tells the two
// apart. The YAML library resolves anchors and merge keys for that read as it
// did for the first.
func (s *Server) UnmarshalYAML(node *yaml.Node) error {
	type Alias Server
	var alias Alias
	if err := node.Decode(&alias); err != nil {
		return err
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
		Variables map[string]any `yaml:"variables"`
	}
	if err := node.Decode(&written); err != nil {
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
