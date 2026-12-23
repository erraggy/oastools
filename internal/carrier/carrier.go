// Package carrier owns the specification extensions in which an OAS 3.0 or 3.1
// document holds the fields only OAS 3.2 defines.
//
// A conversion below 3.2 moves each such field to an extension on the same
// object, and a conversion from below 3.2 moves it back. [Fields] lists them,
// each with its extension's name and what a $ref can be in it. The converter
// moves values with [Field.Move], [Field.Flatten] and [Field.Lift]. A package
// that has to know which components a document uses reads the extensions with
// [Walk] and [DefaultMapping], since a tool that reads fields alone would take a
// component only a carried value names for an unused one.
package carrier

import (
	"fmt"
	"reflect"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/yamlutil"
	"github.com/erraggy/oastools/parser"
	"go.yaml.in/yaml/v4"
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
		field(objectDiscriminator, "defaultMapping", "x-default-mapping", SchemaName, func(d *parser.Discriminator) *string { return &d.DefaultMapping }),
	}
	xmlFields = []Field{
		field(objectXML, "nodeType", "x-node-type", Nothing, func(x *parser.XML) *string { return &x.NodeType }),
	}
)

// Fields returns every carried field.
func Fields() []Field {
	var all []Field
	for _, fields := range [][]Field{
		openAPIFields, serverFields, tagFields, responseFields, mediaTypeFields, encodingFields, exampleFields,
		securitySchemeFields, oauthFlowsFields, oauthFlowFields, discriminatorFields, xmlFields,
	} {
		all = append(all, fields...)
	}
	return all
}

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
// maps and slices a parsed extension holds, with every carried value inside it,
// and with a whole number an int, as a YAML document's is. One call covers the
// whole value, so a caller makes none for the objects inside it: writing each
// again inside the next would cost the square of how deep they are.
func (f Field) Flatten(object any) error {
	_, extra := of(object)
	value, err := plain((*extra)[f.Extension])
	if err != nil {
		return fmt.Errorf("carrier: cannot write %s as %s: %w", f.Name, f.Extension, err)
	}
	(*extra)[f.Extension] = value
	return nil
}

// Lift moves the extension of object to its field and reports whether it did. A
// field that is set is not written over. An extension that says what its
// absence would (null, an empty string or false) is left where it is, and so is
// one that is no value of the field, which is an error matching
// [parser.ErrInvalidType].
func (f Field) Lift(object any) (bool, error) {
	value, ok := f.Carried(object)
	if !ok || f.isSet(object) {
		return false, nil
	}
	if err := f.give(object, value); err != nil {
		return false, err
	}
	if !f.isSet(object) {
		return false, nil
	}
	_, extra := of(object)
	if delete(*extra, f.Extension); len(*extra) == 0 {
		*extra = nil
	}
	return true, nil
}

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
		give: func(object, value any) error {
			read, err := parser.DecodeObject[T](map[string]any{name: value})
			if err != nil {
				return err
			}
			*at(object.(*T)) = *at(read)
			return nil
		},
	}
}

// plain returns v as the maps, slices and scalars a parse of it written out as
// YAML holds.
func plain(v any) (value any, err error) {
	switch v.(type) {
	case string, bool, map[string]any, []any, nil:
		return v, nil
	}
	// The YAML writer panics on an Extra key that names a field of the type
	// holding it, which only a document built in Go has.
	defer func() {
		if r := recover(); r != nil {
			value, err = nil, fmt.Errorf("%v", r)
		}
	}()
	data, err := yaml.Marshal(map[string]any{"value": v})
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	var out map[string]any
	if err := yamlutil.DecodeTextKeys(&root, &out); err != nil {
		return nil, err
	}
	return out["value"], nil
}

// Part is one place inside a carried value that holds references: a Schema
// Object, or the headers of an Encoding Object.
type Part struct {
	Schema  *parser.Schema
	Headers map[string]*parser.Header
}

// Walk calls visit for each part of the values mt carries, and of those its
// Encoding Objects carry, with the path the document holds it at under base. A
// value that cannot be read as its field is passed over. A media type carrying
// nothing costs no allocation.
//
// A part is decoded for the visit, so its pointers are new ones on every walk,
// and it says nothing about the media types its own headers and schemas hold,
// which the caller walks as it does any other. A visit that writes to its part
// returns true, and the extension is written again.
func Walk(mt *parser.MediaType, base string, visit func(path string, part Part) (changed bool)) {
	if mt == nil || len(mt.Extra) == 0 && len(mt.Encoding) == 0 && mt.ItemEncoding == nil && len(mt.PrefixEncoding) == 0 {
		return
	}
	w := &walk{visit: visit}
	w.carried(mt, base, false)
	w.nested(mt.Encoding, mt.ItemEncoding, mt.PrefixEncoding, base, false)
}

type walk struct {
	visit func(path string, part Part) bool
	// seen holds the encodings that nest others, which one built in Go may do
	// in a loop.
	seen map[*parser.Encoding]bool
}

// carried visits what the extensions of object, a media type or an encoding,
// hold. inside says object is part of a carried value, which is written again
// with everything in it.
func (w *walk) carried(object any, base string, inside bool) bool {
	fields, extra := of(object)
	if len(*extra) == 0 {
		return false
	}
	wrote := false
	for _, f := range fields {
		value, ok := (*extra)[f.Extension]
		if !ok || value == nil {
			continue
		}
		path := base + "." + f.Extension
		// Read into an object of its own, so that a field already set beside
		// the extension stays as it is.
		var changed bool
		var held any
		switch object.(type) {
		case *parser.MediaType:
			read := &parser.MediaType{}
			if f.give(read, value) != nil {
				continue
			}
			if read.ItemSchema != nil {
				changed = w.visit(path, Part{Schema: read.ItemSchema})
			}
			changed = w.values(nil, read.ItemEncoding, read.PrefixEncoding, path) || changed
			held = read
		default:
			read := &parser.Encoding{}
			if f.give(read, value) != nil {
				continue
			}
			changed = w.values(read.Encoding, read.ItemEncoding, read.PrefixEncoding, path)
			held = read
		}
		if !changed {
			continue
		}
		written := f.take(held)
		if !inside {
			var err error
			if written, err = plain(written); err != nil {
				continue
			}
		}
		(*extra)[f.Extension] = written
		wrote = true
	}
	return wrote
}

// values visits the encodings that are the value at path, in whichever of the
// three forms it has.
func (w *walk) values(byName map[string]*parser.Encoding, item *parser.Encoding, prefix []*parser.Encoding, path string) bool {
	changed := false
	for _, name := range maputil.SortedKeys(byName) {
		changed = w.encoding(byName[name], path+"."+name, true) || changed
	}
	changed = w.encoding(item, path, true) || changed
	for i, enc := range prefix {
		if enc != nil {
			changed = w.encoding(enc, fmt.Sprintf("%s[%d]", path, i), true) || changed
		}
	}
	return changed
}

// nested visits the encodings an object holds in its fields. inside says they
// are part of a carried value.
func (w *walk) nested(byName map[string]*parser.Encoding, item *parser.Encoding, prefix []*parser.Encoding, base string, inside bool) bool {
	changed := false
	if len(byName) > 0 {
		for _, name := range maputil.SortedKeys(byName) {
			if enc := byName[name]; holdsMore(enc, inside) {
				changed = w.encoding(enc, base+".encoding."+name, inside) || changed
			}
		}
	}
	if holdsMore(item, inside) {
		changed = w.encoding(item, base+".itemEncoding", inside) || changed
	}
	for i, enc := range prefix {
		if holdsMore(enc, inside) {
			changed = w.encoding(enc, fmt.Sprintf("%s.prefixEncoding[%d]", base, i), inside) || changed
		}
	}
	return changed
}

// holdsMore reports whether there is anything to visit under enc.
func holdsMore(enc *parser.Encoding, inside bool) bool {
	return enc != nil && (len(enc.Extra) > 0 || nests(enc) || inside && len(enc.Headers) > 0)
}

func nests(enc *parser.Encoding) bool {
	return len(enc.Encoding) > 0 || enc.ItemEncoding != nil || len(enc.PrefixEncoding) > 0
}

func (w *walk) encoding(enc *parser.Encoding, path string, inside bool) bool {
	if enc == nil || w.seen[enc] {
		return false
	}
	changed := false
	if inside && len(enc.Headers) > 0 {
		changed = w.visit(path+".headers", Part{Headers: enc.Headers})
	}
	changed = w.carried(enc, path, inside) || changed
	if !nests(enc) {
		return changed
	}
	if w.seen == nil {
		w.seen = make(map[*parser.Encoding]bool)
	}
	w.seen[enc] = true
	return w.nested(enc.Encoding, enc.ItemEncoding, enc.PrefixEncoding, path, inside) || changed
}

// DefaultMapping returns the schema d names under x-default-mapping, or "" when
// it names none.
func DefaultMapping(d *parser.Discriminator) string {
	name, _ := d.Extra[discriminatorFields[0].Extension].(string)
	return name
}

// SetDefaultMapping writes the schema d names under x-default-mapping.
func SetDefaultMapping(d *parser.Discriminator, name string) {
	d.Extra[discriminatorFields[0].Extension] = name
}
