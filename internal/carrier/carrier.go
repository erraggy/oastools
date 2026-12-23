// Package carrier owns the specification extensions in which an OAS 3.0 or 3.1
// document holds the fields only OAS 3.2 defines.
//
// A conversion from 3.2 to a lower version moves each such field to an extension
// on the same object, and a conversion to 3.2 moves it back. [FieldsOf] lists them,
// each with its extension's name and what a $ref can be in it. The converter
// moves values with [Field.Move] and [Field.Flatten], and back with [Field.Read]
// and [Field.Drop]. Every other
// package that follows or renames references reads those inside the extensions
// with [Refs], and the one a discriminator holds with [DefaultMapping], since a
// tool that reads fields alone would take a component only a carried value names
// for an unused one.
package carrier

import (
	"fmt"
	"reflect"

	"github.com/erraggy/oastools/internal/decodehook"
	"github.com/erraggy/oastools/parser"
)

// Holds says what a reference can be inside a carried value.
type Holds int

const (
	// Nothing is a value no reference is read in.
	Nothing Holds = iota
	// SchemaName is a string naming a schema, by its component name or as a
	// $ref names one.
	SchemaName
	// Schema is a Schema Object, or a boolean schema.
	Schema
	// Encodings is an Encoding Object, a map of them or a list of them, whose
	// headers hold references.
	Encodings
)

// Field is one OAS 3.2 field and the extension that carries it.
type Field struct {
	// Object is the name the specification gives the object the field is on.
	Object string
	// Name is the field, and Extension the extension carrying it on that object.
	Name      string
	Extension string
	Holds     Holds

	isSet func(object any) bool
	take  func(object any) any
	put   func(object, value any)
	give  func(object, value any) error
}

// The objects holding a carried field, as the specification names them.
const (
	objectOpenAPI        = "OpenAPI Object"
	objectServer         = "Server Object"
	objectTag            = "Tag Object"
	objectResponse       = "Response Object"
	objectMediaType      = "Media Type Object"
	objectEncoding       = "Encoding Object"
	objectExample        = "Example Object"
	objectSecurityScheme = "Security Scheme Object"
	objectOAuthFlows     = "OAuth Flows Object"
	objectOAuthFlow      = "OAuth Flow Object"
	objectDiscriminator  = "Discriminator Object"
	objectXML            = "XML Object"
)

// DefaultMappingExtension carries the defaultMapping of a Discriminator Object.
const DefaultMappingExtension = "x-default-mapping"

var (
	openAPIFields = []Field{
		field(objectOpenAPI, "$self", "x-self", Nothing, func(d *parser.OAS3Document) *string { return &d.Self }),
	}
	serverFields = []Field{
		field(objectServer, "name", "x-name", Nothing, func(s *parser.Server) *string { return &s.Name }),
	}
	tagFields = []Field{
		field(objectTag, "summary", "x-summary", Nothing, func(t *parser.Tag) *string { return &t.Summary }),
		field(objectTag, "parent", "x-parent", Nothing, func(t *parser.Tag) *string { return &t.Parent }),
		field(objectTag, "kind", "x-kind", Nothing, func(t *parser.Tag) *string { return &t.Kind }),
	}
	responseFields = []Field{
		field(objectResponse, "summary", "x-summary", Nothing, func(r *parser.Response) *string { return &r.Summary }),
	}
	mediaTypeFields = []Field{
		field(objectMediaType, "itemSchema", "x-item-schema", Schema, func(m *parser.MediaType) **parser.Schema { return &m.ItemSchema }),
		field(objectMediaType, "itemEncoding", "x-item-encoding", Encodings, func(m *parser.MediaType) **parser.Encoding { return &m.ItemEncoding }),
		field(objectMediaType, "prefixEncoding", "x-prefix-encoding", Encodings, func(m *parser.MediaType) *[]*parser.Encoding { return &m.PrefixEncoding }),
	}
	encodingFields = []Field{
		field(objectEncoding, "encoding", "x-encoding", Encodings, func(e *parser.Encoding) *map[string]*parser.Encoding { return &e.Encoding }),
		field(objectEncoding, "itemEncoding", "x-item-encoding", Encodings, func(e *parser.Encoding) **parser.Encoding { return &e.ItemEncoding }),
		field(objectEncoding, "prefixEncoding", "x-prefix-encoding", Encodings, func(e *parser.Encoding) *[]*parser.Encoding { return &e.PrefixEncoding }),
	}
	exampleFields = []Field{
		field(objectExample, "dataValue", "x-data-value", Nothing, func(e *parser.Example) *any { return &e.DataValue }),
		field(objectExample, "serializedValue", "x-serialized-value", Nothing, func(e *parser.Example) *string { return &e.SerializedValue }),
	}
	securitySchemeFields = []Field{
		field(objectSecurityScheme, "deprecated", "x-deprecated", Nothing, func(s *parser.SecurityScheme) *bool { return &s.Deprecated }),
		field(objectSecurityScheme, "oauth2MetadataUrl", "x-oauth2-metadata-url", Nothing, func(s *parser.SecurityScheme) *string { return &s.OAuth2MetadataURL }),
	}
	oauthFlowsFields = []Field{
		field(objectOAuthFlows, "deviceAuthorization", "x-device-authorization", Nothing, func(f *parser.OAuthFlows) **parser.OAuthFlow { return &f.DeviceAuthorization }),
	}
	oauthFlowFields = []Field{
		field(objectOAuthFlow, "deviceAuthorizationUrl", "x-device-authorization-url", Nothing, func(f *parser.OAuthFlow) *string { return &f.DeviceAuthorizationURL }),
	}
	discriminatorFields = []Field{
		field(objectDiscriminator, "defaultMapping", DefaultMappingExtension, SchemaName, func(d *parser.Discriminator) *string { return &d.DefaultMapping }),
	}
	xmlFields = []Field{
		field(objectXML, "nodeType", "x-node-type", Nothing, func(x *parser.XML) *string { return &x.NodeType }),
	}
)

// of returns the carried fields of the type object points to, and its Extra. An
// object no field is carried on has neither.
func of(object any) ([]Field, *map[string]any) {
	switch x := object.(type) {
	case *parser.OAS3Document:
		return openAPIFields, &x.Extra
	case *parser.Server:
		return serverFields, &x.Extra
	case *parser.Tag:
		return tagFields, &x.Extra
	case *parser.Response:
		return responseFields, &x.Extra
	case *parser.MediaType:
		return mediaTypeFields, &x.Extra
	case *parser.Encoding:
		return encodingFields, &x.Extra
	case *parser.Example:
		return exampleFields, &x.Extra
	case *parser.SecurityScheme:
		return securitySchemeFields, &x.Extra
	case *parser.OAuthFlows:
		return oauthFlowsFields, &x.Extra
	case *parser.OAuthFlow:
		return oauthFlowFields, &x.Extra
	case *parser.Discriminator:
		return discriminatorFields, &x.Extra
	case *parser.XML:
		return xmlFields, &x.Extra
	}
	return nil, nil
}

// FieldsOf returns the carried fields of the object given, a pointer to one of
// the parser's types. The slice is shared and not to be written to.
func FieldsOf(object any) []Field {
	fields, _ := of(object)
	return fields
}

// Shallow returns a copy of the object given, a pointer to one of the parser's
// types, which shares what its fields hold.
func Shallow(object any) any {
	given := reflect.ValueOf(object).Elem()
	copied := reflect.New(given.Type())
	copied.Elem().Set(given)
	return copied.Interface()
}

// IsSet reports whether object holds the field itself. An empty map or list the
// document wrote is held, and an empty string or a false is not, since the
// parser does not tell one from an absent field.
func (f Field) IsSet(object any) bool { return f.isSet(object) }

// Carried returns the value object holds under the field's extension.
func (f Field) Carried(object any) (value any, ok bool) {
	_, extra := of(object)
	value, ok = (*extra)[f.Extension]
	return value, ok
}

// Move moves the field of object to its extension, replacing one already there.
// The extension holds the parser's own type until [Field.Flatten] is called on
// object or on one that holds it.
func (f Field) Move(object any) {
	_, extra := of(object)
	if *extra == nil {
		*extra = make(map[string]any, 1)
	}
	(*extra)[f.Extension] = f.take(object)
}

// Flatten writes what [Field.Move] left in the extension of object as the plain
// maps and slices a parsed extension holds, with every carried value inside it.
// One call covers the whole value, so a caller makes none for the objects inside
// it: writing each again inside the next would cost the square of how deep they
// are.
func (f Field) Flatten(object any) error {
	_, extra := of(object)
	value, err := plain((*extra)[f.Extension])
	if err != nil {
		return fmt.Errorf("carrier: cannot write %s as %s: %w", f.Name, f.Extension, err)
	}
	(*extra)[f.Extension] = value
	return nil
}

// Read reads the extension of object into its field, leaves the extension where
// it is, and reports whether the field now holds it. A caller that keeps the field
// calls [Field.Drop], and one that does not calls [Field.Take]. A field that is set
// is not written over. An extension that says what its absence would (null, an
// empty string or false) is not read, and neither is one that is no value of the
// field, which is an error matching [parser.ErrInvalidType].
func (f Field) Read(object any) (bool, error) {
	value, ok := f.Carried(object)
	if !ok || f.isSet(object) {
		return false, nil
	}
	if err := f.give(object, value); err != nil {
		return false, err
	}
	return f.isSet(object), nil
}

// Drop removes the extension of object.
func (f Field) Drop(object any) {
	_, extra := of(object)
	if delete(*extra, f.Extension); len(*extra) == 0 {
		*extra = nil
	}
}

// Take empties the field of object and returns what it held.
func (f Field) Take(object any) any { return f.take(object) }

// Put sets the field of object to a value [Field.Take] returned.
func (f Field) Put(object, value any) { f.put(object, value) }

// field builds a Field from where the parser's type holds it. The value is read
// by decoding an object holding nothing else, so each field is read with its
// own type check.
func field[T parser.OAS3Document | parser.Server | parser.Tag | parser.Response | parser.MediaType |
	parser.Encoding | parser.Example | parser.SecurityScheme | parser.OAuthFlows | parser.OAuthFlow |
	parser.Discriminator | parser.XML, V any](object, name, extension string, holds Holds, at func(*T) *V) Field {
	return Field{
		Object: object, Name: name, Extension: extension, Holds: holds,
		isSet: func(object any) bool { return !reflect.ValueOf(at(object.(*T))).Elem().IsZero() },
		take: func(object any) any {
			held := at(object.(*T))
			value := *held
			var none V
			*held = none
			return value
		},
		put: func(object, value any) { *at(object.(*T)) = value.(V) },
		give: func(object, value any) error {
			read := new(T)
			if err := decodehook.Object(read, map[string]any{name: value}); err != nil {
				return err
			}
			*at(object.(*T)) = *at(read)
			return nil
		},
	}
}

// DefaultMapping returns the schema d names under x-default-mapping, or "" when
// it names none.
func DefaultMapping(d *parser.Discriminator) string {
	name, _ := d.Extra[DefaultMappingExtension].(string)
	return name
}

// SetDefaultMapping writes the schema d names under x-default-mapping.
func SetDefaultMapping(d *parser.Discriminator, name string) {
	d.Extra[DefaultMappingExtension] = name
}
