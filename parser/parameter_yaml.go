package parser

// MarshalYAML preserves a Parameter's explicit empty OAS 2.0 enum, which
// omitempty would silently drop even though it permits no values.
func (p *Parameter) MarshalYAML() (any, error) {
	if p == nil {
		return nil, nil
	}
	type Alias Parameter
	if p.Enum == nil || len(p.Enum) != 0 {
		return (*Alias)(p), nil
	}
	node, err := yamlEncodedMapping((*Alias)(p))
	if err != nil {
		return nil, err
	}
	insertYAMLKey(node, parameterYAMLOrder(), jsonKeyEnum, emptyYAMLSequence())
	return node, nil
}

var parameterYAMLOrder = yamlFieldOrder[Parameter]()
