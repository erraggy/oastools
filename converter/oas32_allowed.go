// oas32_allowed.go says where OAS 3.2 allows a field that an extension carries, so
// that a conversion to 3.2 makes no document invalid by reading one back.
// https://spec.openapis.org/oas/v3.2.0.html

package converter

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/carrier"
	"github.com/erraggy/oastools/internal/fieldrules"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// carriedReader reads carried fields back where OAS 3.2 allows them.
type carriedReader struct {
	// parents holds, for each tag of the document by name, the one above it, or
	// "" for one with none. above holds one further up where one is known, so that
	// a long line of tags is not climbed again for each tag in it.
	parents, above map[string]string
}

// newCarriedReader returns a reader for doc, which may hold 3.2 fields already.
func newCarriedReader(doc *parser.OAS3Document) *carriedReader {
	r := &carriedReader{}
	if len(doc.Tags) == 0 {
		return r
	}
	r.parents, r.above = make(map[string]string, len(doc.Tags)), make(map[string]string)
	for _, tag := range doc.Tags {
		if tag != nil {
			r.parents[tag.Name] = ""
		}
	}
	for _, tag := range doc.Tags {
		if tag != nil && tag.Parent != "" {
			// One that is refused is not recorded, and is refused again when asked.
			_ = r.nest(tag)
		}
	}
	return r
}

// read moves the extension of f on at.object into its field, and reports whether
// it did. Where the extension has a value that is not read, why says so, and is ""
// for one that says what its absence would. The extension is then left as it is.
func (r *carriedReader) read(f carrier.Field, at carrying) (read bool, why string) {
	read, err := f.Read(at.object)
	if err != nil {
		return false, fmt.Sprintf("this value is not one: %v", err)
	}
	if !read {
		return false, ""
	}
	if err := r.refusal(f, at); err != nil {
		f.Take(at.object)
		return false, notAllowed(err)
	}
	f.Drop(at.object)
	if xml, isXML := at.object.(*parser.XML); isXML {
		xml.Attribute, xml.Wrapped = false, false
	}
	return true, ""
}

func notAllowed(why error) string {
	return fmt.Sprintf("OAS 3.2 does not allow it here: %v", why)
}

// readBack is what a conversion to 3.2 makes of one carried field.
type readBack struct {
	// read says the field gets its value from the extension.
	read bool
	// refused says why it does not though the extension holds a value of it.
	refused error
}

// afterwards says what a later conversion to 3.2 makes of each field of at.object,
// in the order of [carrier.FieldsOf], once the fields that are set have moved to
// their extensions. It returns nil, with nothing allocated, in the usual case: each
// that is set is read back, and no other has an extension. It works on a copy of
// the object alone, so what a set field holds does not add to the cost.
func (r *carriedReader) afterwards(at carrying) []readBack {
	fields := carrier.FieldsOf(at.object)
	if !carriesValue(at) && !slices.ContainsFunc(fields, func(f carrier.Field) bool {
		return f.IsSet(at.object) && r.refusal(f, at) != nil
	}) {
		return nil
	}
	after := make([]readBack, len(fields))
	held := make([]any, len(fields))
	at.object = carrier.Shallow(at.object)
	for i, f := range fields {
		if f.IsSet(at.object) {
			held[i] = f.Take(at.object)
		}
	}
	for i, f := range fields {
		if held[i] != nil {
			f.Put(at.object, held[i])
		} else if read, err := f.Read(at.object); err != nil || !read {
			continue
		}
		if after[i].refused = r.refusal(f, at); after[i].refused != nil {
			f.Take(at.object)
		} else {
			after[i].read = true
		}
	}
	return after
}

// refusal says why OAS 3.2 does not allow at.object to hold f, which it holds,
// beside its other fields, or returns nil. It asks nothing about what is inside
// a schema or an encoding.
func (r *carriedReader) refusal(f carrier.Field, at carrying) error {
	for _, rule := range fieldrules.Broken(at.object, parser.OASVersion320) {
		// A pair that excludes each other without f is none of its doing.
		if rule.First == f.Name || rule.Second == f.Name {
			other := rule.First
			if other == f.Name {
				other = rule.Second
			}
			return fmt.Errorf("the object has %s, and the two exclude each other", other)
		}
	}
	switch x := at.object.(type) {
	case *parser.OAS3Document:
		if fault := fieldrules.SelfFault(x.Self); fault != "" {
			return errors.New(fault)
		}
	case *parser.Tag:
		if f.Name == "parent" {
			return r.nest(x)
		}
	case *parser.MediaType:
		if !mayHoldPositions(x) {
			return fmt.Errorf("%s needs an itemSchema or an array schema beside it", f.Name)
		}
	case *parser.SecurityScheme:
		if f.Name == "oauth2MetadataUrl" {
			return refusedMetadataURL(x)
		}
	case *parser.OAuthFlows:
		return refusedDeviceFlow(x.DeviceAuthorization)
	case *parser.OAuthFlow:
		// A device flow is carried whole, so this is one of the other four.
		return errors.New("only a deviceAuthorization flow has a deviceAuthorizationUrl")
	case *parser.XML:
		return refusedNodeType(x, at.schema)
	}
	return nil
}

// nest records tag as below its parent, or says why it cannot be: OAS 3.2 has the
// parent be a tag of the document, and no tag be above itself.
// https://spec.openapis.org/oas/v3.2.0.html#tag-parent
func (r *carriedReader) nest(tag *parser.Tag) error {
	if _, exists := r.parents[tag.Parent]; !exists {
		return fmt.Errorf("the document has no tag named %q", tag.Parent)
	}
	switch r.parents[tag.Name] {
	case tag.Parent:
		return nil
	case "":
	default:
		return fmt.Errorf("another tag named %q has the parent %q", tag.Name, r.parents[tag.Name])
	}
	top := r.top(tag.Parent)
	if top == tag.Name {
		return errors.New("the tag would be above itself")
	}
	r.parents[tag.Name], r.above[tag.Name] = tag.Parent, top
	return nil
}

// top returns the tag at the top of the line that the tag called name is in.
func (r *carriedReader) top(name string) string {
	for r.above[name] != "" {
		if next := r.above[r.above[name]]; next != "" {
			r.above[name] = next
		}
		name = r.above[name]
	}
	return name
}

// mayHoldPositions reports whether the body mt describes may be a list, which is
// what the encodings by position are for. It is one beside an itemSchema, and may
// be one under a schema that names no type.
// https://spec.openapis.org/oas/v3.2.0.html#encoding-by-position
func mayHoldPositions(mt *parser.MediaType) bool {
	if mt.ItemSchema != nil {
		return true
	}
	if mt.Schema == nil {
		return false
	}
	types := schemautil.GetSchemaTypes(mt.Schema)
	return len(types) == 0 || slices.Contains(types, schemaTypeArray)
}

func refusedMetadataURL(scheme *parser.SecurityScheme) error {
	if scheme.Type != securityTypeOAuth2 {
		return fmt.Errorf("only an oauth2 scheme has one, and this is of type %q", scheme.Type)
	}
	if !stringutil.IsValidURL(scheme.OAuth2MetadataURL) {
		return fmt.Errorf("%q is not a URL", scheme.OAuth2MetadataURL)
	}
	return nil
}

func refusedDeviceFlow(flow *parser.OAuthFlow) error {
	for _, required := range []struct{ name, url string }{
		{"deviceAuthorizationUrl", flow.DeviceAuthorizationURL}, {"tokenUrl", flow.TokenURL},
	} {
		if required.url == "" {
			return fmt.Errorf("the flow has no %s, which it must have", required.name)
		}
		if !stringutil.IsValidURL(required.url) {
			return fmt.Errorf("the %s of the flow, %q, is not a URL", required.name, required.url)
		}
	}
	if flow.Scopes == nil {
		return errors.New("the flow has no scopes, which it must have")
	}
	return nil
}

// refusedNodeType says why the nodeType of xml is not to be read. OAS 3.2 refuses
// attribute and wrapped beside a nodeType, so either may be there only to say what
// the nodeType does, and goes when it is read.
func refusedNodeType(xml *parser.XML, schema *parser.Schema) error {
	if !slices.Contains(fieldrules.XMLNodeTypes, xml.NodeType) {
		return fmt.Errorf("it is none of %s", strings.Join(fieldrules.XMLNodeTypes, ", "))
	}
	if xml.Attribute && xml.NodeType != nodeTypeAttribute {
		return errors.New("'attribute: true' beside it says something else")
	}
	if xml.Wrapped && (xml.NodeType != nodeTypeElement || !isArraySchema(schema)) {
		return errors.New("'wrapped: true' beside it says something else")
	}
	return nil
}
