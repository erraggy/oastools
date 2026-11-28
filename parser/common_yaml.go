package parser

import "go.yaml.in/yaml/v4"

// UnmarshalYAML implements custom YAML unmarshaling for ServerVariable.
//
// The alias type sheds this method so default struct decoding, including the
// inline Extra map, applies. The `default` is then read a second time into a
// *string, which is how a missing key or a null is told from "": the YAML
// library resolves anchors and merge keys for that read as it does for the first.
func (sv *ServerVariable) UnmarshalYAML(node *yaml.Node) error {
	type Alias ServerVariable
	var alias Alias
	if err := node.Decode(&alias); err != nil {
		return err
	}

	var written struct {
		Default *string `yaml:"default"`
	}
	if err := node.Decode(&written); err != nil {
		return err
	}

	*sv = ServerVariable(alias)
	sv.DefaultAbsent = written.Default == nil
	return nil
}
