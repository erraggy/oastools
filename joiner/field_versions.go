package joiner

import (
	"reflect"
	"strings"

	"github.com/erraggy/oastools/parser"
)

// everyVersion marks a field every version of its object defines.
const everyVersion = parser.Unknown

// fieldVersions holds, for each object the joiner writes at the root of the
// joined document, the OpenAPI version that introduced each of its fields, by
// JSON name, as the specification texts give them. Every check that leaves out
// a field the joined document's version does not define reads its version
// here, and a test fails for a parser field this table does not name, so a new
// field is not carried into a version without one being chosen (#771).
var fieldVersions = map[reflect.Type]objectVersions{
	reflect.TypeFor[parser.OAS3Document](): {object: "OpenAPI Object", fields: map[string]parser.OASVersion{
		"openapi": everyVersion, "info": everyVersion, "servers": everyVersion, "paths": everyVersion,
		"components": everyVersion, "security": everyVersion, "tags": everyVersion, "externalDocs": everyVersion,
		"jsonSchemaDialect": parser.OASVersion310, "webhooks": parser.OASVersion310, "$self": parser.OASVersion320,
	}},
	reflect.TypeFor[parser.Components](): {object: "Components Object", fields: map[string]parser.OASVersion{
		"schemas": everyVersion, "responses": everyVersion, "parameters": everyVersion, "examples": everyVersion,
		"requestBodies": everyVersion, "headers": everyVersion, "securitySchemes": everyVersion, "links": everyVersion,
		"callbacks": everyVersion, "pathItems": parser.OASVersion310, "mediaTypes": parser.OASVersion320,
	}},
	reflect.TypeFor[parser.Info](): {object: "Info Object", fields: map[string]parser.OASVersion{
		"title": everyVersion, "description": everyVersion, "termsOfService": everyVersion, "contact": everyVersion,
		"license": everyVersion, "version": everyVersion, "summary": parser.OASVersion310,
	}},
	reflect.TypeFor[parser.License](): {object: "License Object", fields: map[string]parser.OASVersion{
		"name": everyVersion, "url": everyVersion, "identifier": parser.OASVersion310,
	}},
	reflect.TypeFor[parser.Contact](): {object: "Contact Object", fields: map[string]parser.OASVersion{
		"name": everyVersion, "url": everyVersion, "email": everyVersion,
	}},
	reflect.TypeFor[parser.Server](): {object: "Server Object", fields: map[string]parser.OASVersion{
		"url": everyVersion, "description": everyVersion, "variables": everyVersion, "name": parser.OASVersion320,
	}},
	reflect.TypeFor[parser.ServerVariable](): {object: "Server Variable Object", fields: map[string]parser.OASVersion{
		"enum": everyVersion, "default": everyVersion, "description": everyVersion,
	}},
	reflect.TypeFor[parser.Tag](): {object: "Tag Object", fields: map[string]parser.OASVersion{
		"name": everyVersion, "description": everyVersion, "externalDocs": everyVersion,
		"summary": parser.OASVersion320, "parent": parser.OASVersion320, "kind": parser.OASVersion320,
	}},
	reflect.TypeFor[parser.ExternalDocs](): {object: "External Documentation Object", fields: map[string]parser.OASVersion{
		"description": everyVersion, "url": everyVersion,
	}},
	reflect.TypeFor[parser.OAS2Document](): {object: "Swagger Object", fields: map[string]parser.OASVersion{
		"swagger": everyVersion, "info": everyVersion, "host": everyVersion, "basePath": everyVersion,
		"schemes": everyVersion, "consumes": everyVersion, "produces": everyVersion, "paths": everyVersion,
		"definitions": everyVersion, "parameters": everyVersion, "responses": everyVersion,
		"securityDefinitions": everyVersion, "security": everyVersion, "tags": everyVersion, "externalDocs": everyVersion,
	}},
}

// objectVersions is the entry of fieldVersions for one object: its name in
// the specification, and the version each field came in with.
type objectVersions struct {
	object string
	fields map[string]parser.OASVersion
}

// versionedField is a field of an object that some version of the object
// does not define.
type versionedField struct {
	index      int
	name       string
	introduced parser.OASVersion
}

// newerFields holds, per type of fieldVersions, its fields some version does
// not define, in field order, and the latest version that introduced one.
var newerFields = func() map[reflect.Type]newer {
	out := make(map[reflect.Type]newer, len(fieldVersions))
	for t, versions := range fieldVersions {
		var n newer
		for i := range t.NumField() {
			name := jsonName(t.Field(i))
			if introduced := versions.fields[name]; introduced != everyVersion {
				n.fields = append(n.fields, versionedField{index: i, name: name, introduced: introduced})
				n.latest = max(n.latest, introduced)
			}
		}
		out[t] = n
	}
	return out
}()

type newer struct {
	fields []versionedField
	latest parser.OASVersion
}

// jsonName returns the name a field is written under in JSON, or "" for one
// that is not written.
func jsonName(field reflect.StructField) string {
	name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
	if name == "-" {
		return ""
	}
	return name
}

// introducedIn returns the version that introduced the field written under
// name on an object of type T.
func introducedIn[T any](name string) parser.OASVersion {
	return fieldVersions[reflect.TypeFor[T]()].fields[name]
}

// Versions the checks for one field read from fieldVersions.
var (
	webhooksIntroduced = introducedIn[parser.OAS3Document]("webhooks")
	dialectIntroduced  = introducedIn[parser.OAS3Document]("jsonSchemaDialect")
	selfIntroduced     = introducedIn[parser.OAS3Document]("$self")
)

// clearNewer clears, on v, a pointer to an object of a type fieldVersions
// lists, each field version does not define that v sets, and returns those
// fields in field order. A slice or map counts as set when it holds an entry.
// It returns at once when version defines every field of the type.
func clearNewer(v any, version parser.OASVersion) []versionedField {
	value := reflect.ValueOf(v)
	if value.IsNil() {
		return nil
	}
	n := newerFields[value.Type().Elem()]
	if version >= n.latest {
		return nil
	}
	value = value.Elem()
	var cleared []versionedField
	for _, field := range n.fields {
		if version >= field.introduced {
			continue
		}
		f := value.Field(field.index)
		if isUnset(f) {
			continue
		}
		f.SetZero()
		cleared = append(cleared, field)
	}
	return cleared
}

// setsNewer reports whether v, a pointer to an object of a type
// fieldVersions lists, sets a field version does not define.
func setsNewer(v any, version parser.OASVersion) bool {
	value := reflect.ValueOf(v)
	if value.IsNil() {
		return false
	}
	n := newerFields[value.Type().Elem()]
	if version >= n.latest {
		return false
	}
	value = value.Elem()
	for _, field := range n.fields {
		if version < field.introduced && !isUnset(value.Field(field.index)) {
			return true
		}
	}
	return false
}

// isUnset reports whether a field holds nothing to write.
func isUnset(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Map, reflect.Slice:
		return v.Len() == 0
	default:
		return v.IsZero()
	}
}

// objectName returns the specification's name for an object of v's type, a
// pointer to one fieldVersions lists.
func objectName(v any) string {
	return fieldVersions[reflect.TypeOf(v).Elem()].object
}
