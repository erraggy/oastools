package parser

import "go.yaml.in/yaml/v4"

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
	if err := node.Decode(&alias); err != nil {
		return err
	}

	var written struct {
		Default any `yaml:"default"`
	}
	if err := node.Decode(&written); err != nil {
		return err
	}

	*sv = ServerVariable(alias)
	text, isString := written.Default.(string)
	sv.Default, sv.DefaultAbsent = text, !isString
	return nil
}
