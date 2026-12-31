package parser

// MarshalYAML preserves a Parameter's explicit empty OAS 2.0 enum.
func (p *Parameter) MarshalYAML() (any, error) {
	if p == nil {
		return nil, nil
	}
	type Alias Parameter
	if view, needed := parameterYAMLView(p); needed {
		return view, nil
	}
	return (*Alias)(p), nil
}

var parameterYAMLView = yamlOmitZeroView[Parameter]()

// MarshalYAML preserves an Items object's explicit empty OAS 2.0 enum.
func (i *Items) MarshalYAML() (any, error) {
	if i == nil {
		return nil, nil
	}
	type Alias Items
	if view, needed := itemsYAMLView(i); needed {
		return view, nil
	}
	return (*Alias)(i), nil
}

var itemsYAMLView = yamlOmitZeroView[Items]()

// MarshalYAML preserves a Header's explicit empty OAS 2.0 enum.
func (h *Header) MarshalYAML() (any, error) {
	if h == nil {
		return nil, nil
	}
	type Alias Header
	if view, needed := headerYAMLView(h); needed {
		return view, nil
	}
	return (*Alias)(h), nil
}

var headerYAMLView = yamlOmitZeroView[Header]()
