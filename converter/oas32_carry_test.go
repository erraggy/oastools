package converter

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/carrier"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
)

// readCarried moves what object carries back into its fields, so a test can
// look at it there.
func readCarried(t *testing.T, object any) {
	t.Helper()
	for _, f := range carrier.FieldsOf(object) {
		_, err := f.Lift(object)
		require.NoError(t, err)
	}
}

// carriedFields returns every field an extension carries.
func carriedFields() []carrier.Field {
	fields := make([]carrier.Field, 0, 32)
	for _, object := range []any{
		&parser.OAS3Document{}, &parser.Server{}, &parser.Tag{}, &parser.Response{}, &parser.MediaType{}, &parser.Encoding{},
		&parser.Example{}, &parser.SecurityScheme{}, &parser.OAuthFlows{}, &parser.OAuthFlow{}, &parser.Discriminator{}, &parser.XML{},
	} {
		fields = append(fields, carrier.FieldsOf(object)...)
	}
	return fields
}

// issueLines returns every issue but the one saying the version changed, as
// "severity path: message | context".
func issueLines(result *ConversionResult) []string {
	var lines []string
	for _, issue := range result.Issues {
		if issue.Path != "openapi" {
			lines = append(lines, fmt.Sprintf("%s %s: %s | %s", issue.Severity, issue.Path, issue.Message, issue.Context))
		}
	}
	return lines
}

// throughBytes writes a converted document in the format given and parses it.
func throughBytes(t *testing.T, result *ConversionResult, format string) *parser.ParseResult {
	t.Helper()
	marshal := yaml.Marshal
	if format == "json" {
		marshal = json.Marshal
	}
	data, err := marshal(result.Document)
	require.NoError(t, err)
	parsed, err := parser.ParseWithOptions(parser.WithBytes(data))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors, "%s", data)
	return parsed
}

func requireValid(t *testing.T, parsed *parser.ParseResult) {
	t.Helper()
	valid, err := validator.ValidateWithOptions(validator.WithParsed(*parsed))
	require.NoError(t, err)
	require.Empty(t, valid.Errors)
}

func parseText(t *testing.T, spec string) *parser.ParseResult {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	require.Empty(t, parsed.Errors)
	return parsed
}

type carryCase struct {
	name string
	spec string
	// carries names the fields the case is for, as "Object.field".
	carries []string
	// want is every issue, with VERSION for the target's.
	want []string
}

var carryCases = []carryCase{
	{
		name:    "$self",
		carries: []string{"OpenAPI Object.$self"},
		spec: `
openapi: 3.2.0
$self: https://example.com/api.yaml
info: {title: t, version: "1"}
paths: {}
`,
		want: []string{
			"warning $self: '$self' is OAS 3.2+ only; carried as 'x-self' | OAS VERSION has no $self on an OpenAPI Object, so a relative reference in the output resolves against the address it is retrieved from; a conversion to 3.2 reads it back",
		},
	},
	{
		name:    "server names",
		carries: []string{"Server Object.name"},
		spec: `
openapi: 3.2.0
info: {title: t, version: "1"}
servers:
  - {url: https://a.example.com, name: root}
paths:
  /a:
    servers:
      - {url: https://b.example.com}
      - {url: https://c.example.com, name: item}
    get:
      operationId: getA
      servers:
        - {url: https://d.example.com, name: operation}
      responses:
        "200":
          description: ok
          links:
            l:
              operationId: getA
              server: {url: https://e.example.com, name: link}
`,
		want: []string{
			"warning paths./a.get.responses.200.links.l.server: 'name' is OAS 3.2+ only; carried as 'x-name' | OAS VERSION has no name on a Server Object, so a reader of the output ignores it; a conversion to 3.2 reads it back",
			"warning paths./a.get.servers[0]: 'name' is OAS 3.2+ only; carried as 'x-name' | OAS VERSION has no name on a Server Object, so a reader of the output ignores it; a conversion to 3.2 reads it back",
			"warning paths./a.servers[1]: 'name' is OAS 3.2+ only; carried as 'x-name' | OAS VERSION has no name on a Server Object, so a reader of the output ignores it; a conversion to 3.2 reads it back",
			"warning servers[0]: 'name' is OAS 3.2+ only; carried as 'x-name' | OAS VERSION has no name on a Server Object, so a reader of the output ignores it; a conversion to 3.2 reads it back",
		},
	},
	{
		name:    "tag fields",
		carries: []string{"Tag Object.summary", "Tag Object.parent", "Tag Object.kind"},
		spec: `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
tags:
  - {name: a, summary: A}
  - {name: b, parent: a, kind: nav}
`,
		want: []string{
			"warning tags[0]: 'summary' is OAS 3.2+ only; carried as 'x-summary' | OAS VERSION has no summary on a Tag Object, so a reader of the output ignores it; a conversion to 3.2 reads it back",
			"warning tags[1]: 'kind' is OAS 3.2+ only; carried as 'x-kind' | OAS VERSION has no kind on a Tag Object, so a reader of the output ignores it; a conversion to 3.2 reads it back",
			"warning tags[1]: 'parent' is OAS 3.2+ only; carried as 'x-parent' | OAS VERSION has no parent on a Tag Object, so a reader of the output ignores it; a conversion to 3.2 reads it back",
		},
	},
	{
		name:    "response summary",
		carries: []string{"Response Object.summary"},
		spec: `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200": {description: ok, summary: fine}
`,
		want: []string{
			"warning paths./a.get.responses.200: 'summary' is OAS 3.2+ only; carried as 'x-summary' | OAS VERSION has no summary on a Response Object, so a reader of the output ignores it; a conversion to 3.2 reads it back",
		},
	},
	{
		name:    "media type fields",
		carries: []string{"Media Type Object.itemSchema", "Media Type Object.itemEncoding", "Media Type Object.prefixEncoding"},
		spec: `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            multipart/mixed:
              itemSchema: {type: string, maxLength: 9}
              prefixEncoding:
                - {contentType: text/plain}
              itemEncoding: {contentType: image/png}
`,
		want: []string{
			"warning paths./a.get.responses.200.content.multipart/mixed: 'itemEncoding' is OAS 3.2+ only; carried as 'x-item-encoding' | OAS VERSION has no itemEncoding on a Media Type Object, so a reader of the output does not know how the items of the body are encoded; a conversion to 3.2 reads it back",
			"warning paths./a.get.responses.200.content.multipart/mixed: 'itemSchema' is OAS 3.2+ only; carried as 'x-item-schema' | OAS VERSION has no itemSchema on a Media Type Object, so a reader of the output has no schema for the items of the body; a conversion to 3.2 reads it back",
			"warning paths./a.get.responses.200.content.multipart/mixed: 'prefixEncoding' is OAS 3.2+ only; carried as 'x-prefix-encoding' | OAS VERSION has no prefixEncoding on a Media Type Object, so a reader of the output does not know how the first parts of the body are encoded; a conversion to 3.2 reads it back",
		},
	},
	{
		name:    "encoding fields",
		carries: []string{"Encoding Object.encoding", "Encoding Object.itemEncoding", "Encoding Object.prefixEncoding"},
		spec: `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody:
        content:
          multipart/form-data:
            schema: {type: object}
            encoding:
              named:
                contentType: multipart/form-data
                encoding:
                  inner: {contentType: text/plain}
              listed:
                contentType: multipart/mixed
                prefixEncoding:
                  - {contentType: text/plain}
                itemEncoding: {contentType: image/png}
      responses:
        "200": {description: ok}
`,
		want: []string{
			"warning paths./a.post.requestBody.content.multipart/form-data.encoding.listed: 'itemEncoding' is OAS 3.2+ only; carried as 'x-item-encoding' | OAS VERSION has no itemEncoding on an Encoding Object, so a reader of the output does not know how the items of the body are encoded; a conversion to 3.2 reads it back",
			"warning paths./a.post.requestBody.content.multipart/form-data.encoding.listed: 'prefixEncoding' is OAS 3.2+ only; carried as 'x-prefix-encoding' | OAS VERSION has no prefixEncoding on an Encoding Object, so a reader of the output does not know how the first parts of the body are encoded; a conversion to 3.2 reads it back",
			"warning paths./a.post.requestBody.content.multipart/form-data.encoding.named: 'encoding' is OAS 3.2+ only; carried as 'x-encoding' | OAS VERSION has no encoding on an Encoding Object, so a reader of the output does not know how the parts nested in this one are encoded; a conversion to 3.2 reads it back",
		},
	},
	{
		name:    "example values",
		carries: []string{"Example Object.dataValue", "Example Object.serializedValue"},
		spec: `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  examples:
    e: {dataValue: {when: 2024-01-02, n: 3}, serializedValue: '{"n":3}'}
`,
		want: []string{
			"warning components.examples.e: 'dataValue' is OAS 3.2+ only; carried as 'x-data-value' | OAS VERSION has no dataValue on an Example Object, so a reader of the output ignores it; a conversion to 3.2 reads it back",
			"warning components.examples.e: 'serializedValue' is OAS 3.2+ only; carried as 'x-serialized-value' | OAS VERSION has no serializedValue on an Example Object, so a reader of the output ignores it; a conversion to 3.2 reads it back",
		},
	},
	{
		name:    "security scheme fields",
		carries: []string{"Security Scheme Object.deprecated", "Security Scheme Object.oauth2MetadataUrl", "OAuth Flows Object.deviceAuthorization"},
		spec: `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  securitySchemes:
    s:
      type: oauth2
      deprecated: true
      oauth2MetadataUrl: https://example.com/meta
      flows:
        password: {tokenUrl: https://example.com/token, scopes: {}}
        deviceAuthorization:
          deviceAuthorizationUrl: https://example.com/device
          tokenUrl: https://example.com/token
          scopes: {read: Read}
`,
		want: []string{
			"warning components.securitySchemes.s: 'deprecated' is OAS 3.2+ only; carried as 'x-deprecated' | OAS VERSION has no deprecated on a Security Scheme Object, so a reader of the output ignores it; a conversion to 3.2 reads it back",
			"warning components.securitySchemes.s: 'oauth2MetadataUrl' is OAS 3.2+ only; carried as 'x-oauth2-metadata-url' | OAS VERSION has no oauth2MetadataUrl on a Security Scheme Object, so a client of the output cannot discover the authorization server's metadata; a conversion to 3.2 reads it back",
			"warning components.securitySchemes.s.flows: 'deviceAuthorization' is OAS 3.2+ only; carried as 'x-device-authorization' | OAS VERSION has no deviceAuthorization on an OAuth Flows Object, so a client of the output cannot use the device flow; a conversion to 3.2 reads it back",
		},
	},
	{
		name:    "a scheme with a device flow alone",
		carries: []string{"OAuth Flows Object.deviceAuthorization"},
		spec: `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  securitySchemes:
    s:
      type: oauth2
      flows:
        deviceAuthorization:
          deviceAuthorizationUrl: https://example.com/device
          tokenUrl: https://example.com/token
          scopes: {}
`,
		want: []string{
			"critical components.securitySchemes.s.flows: 'deviceAuthorization' is OAS 3.2+ only; carried as 'x-device-authorization' | OAS VERSION has no deviceAuthorization on an OAuth Flows Object, so a client of the output is given no flow to get a token with, since the scheme has no other; a conversion to 3.2 reads it back",
		},
	},
	{
		name:    "defaultMapping",
		carries: []string{"Discriminator Object.defaultMapping"},
		spec: `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Cat: {type: object}
    Pet:
      oneOf:
        - $ref: '#/components/schemas/Cat'
      discriminator: {propertyName: kind, defaultMapping: Cat}
`,
		want: []string{
			"warning components.schemas.Pet.discriminator: 'defaultMapping' is OAS 3.2+ only; carried as 'x-default-mapping' | OAS VERSION has no defaultMapping on a Discriminator Object, so a reader of the output has no schema for a missing or unmapped value; a conversion to 3.2 reads it back",
		},
	},
	{
		name:    "nodeType",
		carries: []string{"XML Object.nodeType"},
		spec: `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Attribute: {type: string, xml: {nodeType: attribute}}
    Element: {type: string, xml: {nodeType: element, name: e}}
    None: {type: object, xml: {nodeType: none}}
    Text: {type: string, xml: {nodeType: text}}
    Unwrapped: {type: array, items: {type: string}, xml: {nodeType: none}}
    Wrapped: {type: array, items: {type: string}, xml: {nodeType: element}}
`,
		want: []string{
			"info components.schemas.Attribute.xml: 'nodeType' is OAS 3.2+ only; carried as 'x-node-type' | OAS VERSION has no nodeType on an XML Object, so 'attribute: true' is written, which says the same; a conversion to 3.2 reads it back",
			"info components.schemas.Element.xml: 'nodeType' is OAS 3.2+ only; carried as 'x-node-type' | OAS VERSION has no nodeType on an XML Object, so the schema is read as it is without one, which means the same; a conversion to 3.2 reads it back",
			"warning components.schemas.None.xml: 'nodeType' is OAS 3.2+ only; carried as 'x-node-type' | OAS VERSION has no nodeType on an XML Object, so a reader of the output writes the value as XML by the rules for a schema without one; a conversion to 3.2 reads it back",
			"warning components.schemas.Text.xml: 'nodeType' is OAS 3.2+ only; carried as 'x-node-type' | OAS VERSION has no nodeType on an XML Object, so a reader of the output writes the value as XML by the rules for a schema without one; a conversion to 3.2 reads it back",
			"info components.schemas.Unwrapped.xml: 'nodeType' is OAS 3.2+ only; carried as 'x-node-type' | OAS VERSION has no nodeType on an XML Object, so the schema is read as it is without one, which means the same; a conversion to 3.2 reads it back",
			"info components.schemas.Wrapped.xml: 'nodeType' is OAS 3.2+ only; carried as 'x-node-type' | OAS VERSION has no nodeType on an XML Object, so 'wrapped: true' is written, which says the same; a conversion to 3.2 reads it back",
		},
	},
}

// Each field comes back as it was after a conversion down and up again through
// the text of the document between, which is valid at the version it declares.
func TestCarriedFieldsRoundTrip(t *testing.T) {
	for _, tt := range carryCases {
		for _, target := range []string{"3.1.0", "3.0.3"} {
			for _, format := range []string{"yaml", "json"} {
				t.Run(tt.name+"/"+target+"/"+format, func(t *testing.T) {
					source := parseText(t, tt.spec)
					requireValid(t, source)
					doc, _ := source.OAS3Document()
					before := doc.DeepCopy()

					down, err := New().ConvertParsed(*source, target)
					require.NoError(t, err)
					assert.True(t, before.Equals(doc), "the conversion changed its source")
					want := make([]string, len(tt.want))
					for i, line := range tt.want {
						want[i] = strings.ReplaceAll(line, "VERSION", target)
					}
					assert.Equal(t, want, issueLines(down))

					between := throughBytes(t, down, format)
					requireValid(t, between)
					betweenDoc, _ := between.OAS3Document()
					betweenBefore := betweenDoc.DeepCopy()

					up, err := New().ConvertParsed(*between, "3.2.0")
					require.NoError(t, err)
					assert.True(t, betweenBefore.Equals(betweenDoc), "the conversion back changed its source")
					for _, issue := range up.Issues {
						assert.Equal(t, SeverityInfo, issue.Severity, issue.Message)
					}

					// A date in a JSON document is its text.
					again := doc
					if format == "json" {
						again, _ = throughBytes(t, &ConversionResult{Document: doc}, "json").OAS3Document()
					}
					restored := up.Document.(*parser.OAS3Document)
					assert.True(t, again.Equals(restored), "got\n%s", documentText(t, restored))
					assert.Equal(t, documentText(t, again), documentText(t, restored))
				})
			}
		}
	}
}

// A field the carrier package lists has a case above, so none is carried
// untested. deviceAuthorizationUrl belongs to the device flow alone, and OAS 3.2
// refuses it on any other, so no valid document has it carried on its own.
func TestEveryCarriedFieldHasACase(t *testing.T) {
	covered := map[string]bool{"OAuth Flow Object.deviceAuthorizationUrl": true}
	for _, tt := range carryCases {
		for _, field := range tt.carries {
			covered[field] = true
		}
	}
	for _, f := range carriedFields() {
		assert.True(t, covered[f.Object+"."+f.Name], "%s of the %s has no case in carryCases", f.Name, f.Object)
	}
}

// eachPointer calls visit for every pointer to a struct reachable from v.
func eachPointer(v reflect.Value, visit func(any)) {
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			eachPointer(v.Elem(), visit)
		}
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		if v.Type().Elem().Kind() == reflect.Struct {
			visit(v.Interface())
		}
		eachPointer(v.Elem(), visit)
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				eachPointer(v.Field(i), visit)
			}
		}
	case reflect.Map:
		for _, key := range v.MapKeys() {
			eachPointer(v.MapIndex(key), visit)
		}
	case reflect.Slice:
		for i := range v.Len() {
			eachPointer(v.Index(i), visit)
		}
	}
}

// Every object of a document filled by reflection has its 3.2 fields carried, so
// a position the walk misses is found without listing the positions here.
func TestFieldsAreCarriedAtEveryPosition(t *testing.T) {
	doc := &parser.OAS3Document{}
	count := 0
	fill(reflect.ValueOf(doc).Elem(), map[reflect.Type]bool{}, "", map[string]string{}, &count)
	doc.OpenAPI, doc.OASVersion = "3.2.0", parser.OASVersion320

	texts, positions := 0, 0
	eachPointer(reflect.ValueOf(doc), func(object any) {
		// Nothing is carried on an object that is a $ref.
		if ref := reflect.ValueOf(object).Elem().FieldByName("Ref"); ref.IsValid() {
			ref.SetString("")
		}
		switch x := object.(type) {
		case *parser.Operation:
			// A name is one or the other.
			x.CallbackRefs = nil
			return
		case *parser.Components:
			x.CallbackRefs = nil
			return
		case *parser.Schema:
			// OAS 3.1 and later have no such keyword, and drop it.
			x.AdditionalItems = nil
			return
		case *parser.OAS3Document:
			x.Self = "https://example.com"
		case *parser.Server:
			x.Name = "n"
		case *parser.Tag:
			x.Summary, x.Parent, x.Kind = "s", "p", "k"
		case *parser.Response:
			x.Summary = "s"
		case *parser.Example:
			x.DataValue, x.SerializedValue = 1, "1"
		case *parser.SecurityScheme:
			x.Deprecated, x.OAuth2MetadataURL = true, "https://example.com"
		case *parser.OAuthFlow:
			x.DeviceAuthorizationURL, x.Scopes = "https://example.com", map[string]string{}
		case *parser.Discriminator:
			x.DefaultMapping = "Pet"
		case *parser.XML:
			// What an older reader makes of these is written beside them.
			x.NodeType, x.Attribute, x.Wrapped = "text", false, false
		default:
			return
		}
		texts++
	})
	require.Greater(t, texts, 50, "the filled document holds the objects")
	source := parser.ParseResult{Document: doc, Version: "3.2.0", OASVersion: parser.OASVersion320}

	for _, target := range []string{"3.1.0", "3.0.3"} {
		down, err := New().ConvertParsed(source, target)
		require.NoError(t, err)
		eachPointer(reflect.ValueOf(down.Document), func(object any) {
			for _, f := range carrier.FieldsOf(object) {
				positions++
				assert.False(t, f.IsSet(object), "%s is left on a %s at %s", f.Name, f.Object, target)
				value, _ := f.Carried(object)
				eachPointer(reflect.ValueOf(value), func(typed any) {
					assert.Fail(t, "a carried value is not plain", "%s on a %s holds a %T", f.Extension, f.Object, typed)
				})
			}
		})
		if target != "3.1.0" {
			continue
		}
		up, err := New().ConvertParsed(*down.ToParseResult(), "3.2.0")
		require.NoError(t, err)
		eachPointer(reflect.ValueOf(up.Document), func(object any) {
			for _, f := range carrier.FieldsOf(object) {
				_, held := f.Carried(object)
				assert.False(t, held, "%s is left on a %s", f.Extension, f.Object)
			}
		})
		// Compared in part, since the text is too long to show.
		want, got := documentText(t, doc), documentText(t, up.Document)
		for i := range min(len(want), len(got)) {
			if want[i] != got[i] {
				from := max(0, i-200)
				require.Equal(t, want[from:min(i+100, len(want))], got[from:min(i+100, len(got))])
			}
		}
		assert.Len(t, got, len(want))
	}
	assert.Greater(t, positions, 100)
}

// What a conversion carries is under a name the carrier list has, which is what
// the packages reading the extensions go by.
func TestOnlyListedExtensionsAreWritten(t *testing.T) {
	listed := map[string]bool{}
	for _, f := range carriedFields() {
		listed[f.Extension] = true
	}
	for _, tt := range carryCases {
		down := convertSpecText(t, tt.spec, "3.1.0")
		var tree any
		require.NoError(t, json.Unmarshal([]byte(documentText(t, down.Document)), &tree))
		var walk func(any)
		walk = func(v any) {
			switch x := v.(type) {
			case map[string]any:
				for key, value := range x {
					assert.True(t, !strings.HasPrefix(key, "x-") || listed[key], "%s: %s is not listed", tt.name, key)
					walk(value)
				}
			case []any:
				for _, value := range x {
					walk(value)
				}
			}
		}
		walk(tree)
	}
}

// A field inside a carried value is carried in it, and a schema in one is
// written for the target: OAS 3.0 has an exclusive bound
// as a flag beside the bound.
func TestCarriedValuesAreSpelledForTheTarget(t *testing.T) {
	const spec = `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            multipart/mixed:
              itemSchema: {type: integer, exclusiveMinimum: 5, xml: {nodeType: text}}
              itemEncoding:
                contentType: multipart/mixed
                headers:
                  X-H:
                    schema: {type: integer, exclusiveMinimum: 7}
                itemEncoding:
                  contentType: multipart/mixed
                  prefixEncoding:
                    - {contentType: text/plain}
`
	const at30 = `{
  "x-item-schema": {"type": "integer", "minimum": 5, "exclusiveMinimum": true, "xml": {"x-node-type": "text"}},
  "x-item-encoding": {
    "contentType": "multipart/mixed",
    "headers": {"X-H": {"schema": {"type": "integer", "minimum": 7, "exclusiveMinimum": true}}},
    "x-item-encoding": {
      "contentType": "multipart/mixed",
      "x-prefix-encoding": [{"contentType": "text/plain"}]
    }
  }
}`
	const at31 = `{
  "x-item-schema": {"type": "integer", "exclusiveMinimum": 5, "xml": {"x-node-type": "text"}},
  "x-item-encoding": {
    "contentType": "multipart/mixed",
    "headers": {"X-H": {"schema": {"type": "integer", "exclusiveMinimum": 7}}},
    "x-item-encoding": {
      "contentType": "multipart/mixed",
      "x-prefix-encoding": [{"contentType": "text/plain"}]
    }
  }
}`
	mediaType := func(result *ConversionResult) string {
		doc := result.Document.(*parser.OAS3Document)
		return documentText(t, doc.Paths["/a"].Get.Responses.Codes["200"].Content["multipart/mixed"])
	}
	source := parseText(t, spec)
	doc, _ := source.OAS3Document()

	to31, err := New().ConvertParsed(*source, "3.1.0")
	require.NoError(t, err)
	assert.JSONEq(t, at31, mediaType(to31))
	to30, err := New().ConvertParsed(*source, "3.0.3")
	require.NoError(t, err)
	assert.JSONEq(t, at30, mediaType(to30))

	// A document already carrying is converted as one holding the fields.
	from31, err := New().ConvertParsed(*throughBytes(t, to31, "yaml"), "3.0.3")
	require.NoError(t, err)
	assert.JSONEq(t, at30, mediaType(from31))
	from30, err := New().ConvertParsed(*throughBytes(t, to30, "yaml"), "3.1.0")
	require.NoError(t, err)
	assert.JSONEq(t, at31, mediaType(from30))

	back, err := New().ConvertParsed(*throughBytes(t, from31, "yaml"), "3.2.0")
	require.NoError(t, err)
	assert.Equal(t, documentText(t, doc), documentText(t, back.Document))
}

// A $ref leading through a carried object names it where it is carried, from
// inside another carried object too, and names the field again afterwards.
func TestRefsThroughCarriedObjects(t *testing.T) {
	const spec = `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a~b:
    get:
      responses:
        "200":
          description: ok
          content:
            multipart/mixed:
              itemSchema:
                type: object
                properties:
                  é: {type: string}
              prefixEncoding:
                - contentType: multipart/mixed
                  itemEncoding:
                    headers:
                      X-H: {schema: {type: integer}}
            application/jsonl:
              itemSchema:
                type: object
                properties:
                  other: {$ref: '#/paths/~1a~0b/get/responses/200/content/multipart~1mixed/itemSchema/properties/%C3%A9'}
components:
  schemas:
    Deep: {$ref: '#/paths/~1a~0b/get/responses/200/content/multipart~1mixed/prefixEncoding/0/itemEncoding/headers/X-H/schema'}
    Outside: {$ref: '#/components/schemas/Named/properties/itemSchema'}
    Named:
      type: object
      properties:
        itemSchema: {type: string}
`
	const (
		content    = "#/paths/~1a~0b/get/responses/200/content/multipart~1mixed/"
		outsideRef = "#/components/schemas/Named/properties/itemSchema"
	)
	source := parseText(t, spec)
	requireValid(t, source)
	doc, _ := source.OAS3Document()
	for _, target := range []string{"3.1.0", "3.0.3"} {
		down, err := New().ConvertParsed(*source, target)
		require.NoError(t, err)
		got := down.Document.(*parser.OAS3Document)
		assert.Equal(t, content+"x-prefix-encoding/0/x-item-encoding/headers/X-H/schema", got.Components.Schemas["Deep"].Ref)
		assert.Equal(t, outsideRef, got.Components.Schemas["Outside"].Ref)
		assert.Contains(t, documentText(t, got.Paths["/a~b"].Get.Responses.Codes["200"].Content["application/jsonl"]),
			content+"x-item-schema/properties/%C3%A9")

		between := throughBytes(t, down, "yaml")
		requireValid(t, between)
		up, err := New().ConvertParsed(*between, "3.2.0")
		require.NoError(t, err)
		assert.Equal(t, documentText(t, doc), documentText(t, up.Document))
	}
}

// An extension the author wrote under a carrier's name is replaced, and the
// value it had is in the report.
func TestAuthorExtensionIsReplaced(t *testing.T) {
	result := convertSpecText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
tags:
  - {name: a, kind: nav, x-kind: {b: 1, a: [x]}}
`, "3.1.0")
	assert.Equal(t, []string{
		"warning tags[0]: 'kind' is OAS 3.2+ only; carried as 'x-kind' | OAS 3.1.0 has no kind on a Tag Object, so a reader of the output ignores it; a conversion to 3.2 reads it back",
		`warning tags[0].x-kind: The x-kind extension ({"a":["x"],"b":1}) is replaced by kind | An OAS 3.1.0 document keeps the kind of its OAS 3.2 source under this name`,
	}, issueLines(result))
	assert.Equal(t, map[string]any{"x-kind": "nav"}, result.Document.(*parser.OAS3Document).Tags[0].Extra)
}

func TestQuoteValueWithoutJSONSpelling(t *testing.T) {
	assert.Equal(t, "map[a:NaN b:1]", quoteValue(map[string]any{"b": 1, "a": math.NaN()}))
}

// Going up, an extension is read when it is a value of the field and the field
// is not written. Each one that is not read stays, with the reason.
func TestReadingExtensionsAsFields(t *testing.T) {
	const notRead = " | A conversion from OAS 3.2 keeps "
	tests := []struct {
		name string
		spec string
		want []string
		// held is an object that is to be in the output.
		held string
	}{
		{
			name: "a value of the field",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
tags:
  - {name: a, x-kind: nav, x-other: 1}
`,
			want: []string{"info tags[0].x-kind: Read 'x-kind' as kind | "},
			held: `{"name":"a","kind":"nav","x-other":1}`,
		},
		{
			name: "a value of another type",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
tags:
  - {name: a, x-kind: [nav]}
`,
			want: []string{"warning tags[0].x-kind: The x-kind extension cannot be read as kind; it is left as an extension" + notRead},
			held: `{"name":"a","x-kind":["nav"]}`,
		},
		{
			name: "beside the field",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
tags:
  - {name: a, kind: badge, x-kind: nav}
`,
			held: `{"name":"a","kind":"badge","x-kind":"nav"}`,
		},
		{
			name: "values that say nothing",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
tags:
  - {name: a, x-kind: "", x-parent: null}
`,
			held: `{"name":"a","x-kind":"","x-parent":null}`,
		},
		{
			name: "a node type and what was written to say it",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: string, xml: {x-node-type: attribute, attribute: true}}
`,
			want: []string{"info components.schemas.A.xml.x-node-type: Read 'x-node-type' as nodeType | "},
			held: `{"type":"string","xml":{"nodeType":"attribute"}}`,
		},
		{
			name: "no node type",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: string, xml: {x-node-type: comment}}
`,
			want: []string{"warning components.schemas.A.xml.x-node-type: The x-node-type extension cannot be read as nodeType; it is left as an extension | A conversion from OAS 3.2 keeps nodeType under this name, and this value is not one: it is none of element, attribute, text, cdata, none"},
			held: `{"type":"string","xml":{"x-node-type":"comment"}}`,
		},
		{
			name: "a node type beside another attribute",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: string, xml: {x-node-type: text, attribute: true}}
`,
			want: []string{"warning components.schemas.A.xml.x-node-type: The x-node-type extension cannot be read as nodeType; it is left as an extension | A conversion from OAS 3.2 keeps nodeType under this name, and this value is not one: 'attribute: true' beside it says something else"},
			held: `{"type":"string","xml":{"attribute":true,"x-node-type":"text"}}`,
		},
		{
			name: "a node type beside another wrapped",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: array, xml: {x-node-type: none, wrapped: true}}
`,
			want: []string{"warning components.schemas.A.xml.x-node-type: The x-node-type extension cannot be read as nodeType; it is left as an extension | A conversion from OAS 3.2 keeps nodeType under this name, and this value is not one: 'wrapped: true' beside it says something else"},
			held: `{"type":"array","xml":{"wrapped":true,"x-node-type":"none"}}`,
		},
		{
			name: "an element node wrapping what is no array",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: string, xml: {x-node-type: element, wrapped: true}}
`,
			want: []string{"warning components.schemas.A.xml.x-node-type: The x-node-type extension cannot be read as nodeType; it is left as an extension | A conversion from OAS 3.2 keeps nodeType under this name, and this value is not one: 'wrapped: true' beside it says something else"},
			held: `{"type":"string","xml":{"wrapped":true,"x-node-type":"element"}}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := convertSpecText(t, tt.spec, "3.2.0")
			lines := issueLines(result)
			require.Len(t, lines, len(tt.want))
			for i, want := range tt.want {
				if strings.HasSuffix(want, notRead) {
					assert.True(t, strings.HasPrefix(lines[i], want), lines[i])
				} else {
					assert.Equal(t, want, lines[i])
				}
			}
			doc := result.Document.(*parser.OAS3Document)
			if len(doc.Tags) > 0 {
				assert.JSONEq(t, tt.held, documentText(t, doc.Tags[0]))
			} else {
				assert.JSONEq(t, tt.held, documentText(t, doc.Components.Schemas["A"]))
			}
		})
	}
}

// nodeType says the same as an older field, or as nothing at all, only where the
// schema's type makes it so. Beside a $ref the output's version may ignore xml.
func TestCarriedNodeTypeSeverity(t *testing.T) {
	tests := []struct {
		nodeType string
		schema   parser.Schema
		severity Severity
		want     parser.XML
	}{
		{"attribute", parser.Schema{Type: "string"}, SeverityInfo, parser.XML{Attribute: true}},
		{"attribute", parser.Schema{Ref: "#/components/schemas/A"}, SeverityWarning, parser.XML{}},
		{"element", parser.Schema{Type: "string"}, SeverityInfo, parser.XML{}},
		{"element", parser.Schema{}, SeverityInfo, parser.XML{}},
		{"element", parser.Schema{Type: "array"}, SeverityInfo, parser.XML{Wrapped: true}},
		{"element", parser.Schema{Type: "array", Ref: "#/components/schemas/A"}, SeverityWarning, parser.XML{}},
		{"element", parser.Schema{Type: []any{"array", "string"}}, SeverityWarning, parser.XML{}},
		{"element", parser.Schema{Ref: "#/components/schemas/A"}, SeverityWarning, parser.XML{}},
		{"element", parser.Schema{DynamicRef: "#a"}, SeverityWarning, parser.XML{}},
		{"none", parser.Schema{Type: "array"}, SeverityInfo, parser.XML{}},
		{"none", parser.Schema{Ref: "#/components/schemas/A"}, SeverityInfo, parser.XML{}},
		{"none", parser.Schema{Type: "object"}, SeverityWarning, parser.XML{}},
		{"none", parser.Schema{Type: []any{"array", "string"}}, SeverityWarning, parser.XML{}},
	}
	for _, tt := range tests {
		xml := &parser.XML{NodeType: tt.nodeType}
		severity, _ := carriedNodeType(xml, &tt.schema)
		assert.Equal(t, tt.severity, severity, "%s on %+v", tt.nodeType, tt.schema)
		tt.want.NodeType = tt.nodeType
		assert.Equal(t, tt.want, *xml, "%s on %+v", tt.nodeType, tt.schema)
	}
}

// Any other flow leaves a client a way to get a token.
func TestDeviceFlowIsCriticalOnlyAlone(t *testing.T) {
	flow := &parser.OAuthFlow{}
	field := carrier.FieldsOf(&parser.OAuthFlows{})[0]
	for _, tt := range []struct {
		flows parser.OAuthFlows
		want  Severity
	}{
		{parser.OAuthFlows{DeviceAuthorization: flow}, SeverityCritical},
		{parser.OAuthFlows{DeviceAuthorization: flow, Implicit: flow}, SeverityWarning},
		{parser.OAuthFlows{DeviceAuthorization: flow, Password: flow}, SeverityWarning},
		{parser.OAuthFlows{DeviceAuthorization: flow, ClientCredentials: flow}, SeverityWarning},
		{parser.OAuthFlows{DeviceAuthorization: flow, AuthorizationCode: flow}, SeverityWarning},
	} {
		severity, _ := carriedLoss(field, carrying{object: &tt.flows})
		assert.Equal(t, tt.want, severity)
	}
}

// A path item may hold servers beside its $ref.
func TestServerNameBesideAPathItemRefIsCarried(t *testing.T) {
	result := convertSpecText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    $ref: '#/paths/~1b'
    servers: [{url: https://example.com, name: a}]
  /b: {}
`, "3.1.0")
	server := result.Document.(*parser.OAS3Document).Paths["/a"].Servers[0]
	assert.JSONEq(t, `{"url":"https://example.com","x-name":"a"}`, documentText(t, server))
}

// A 3.2 source has the fields themselves, so an extension there is its author's.
func TestExtensionsOfA32SourceAreNotRead(t *testing.T) {
	result := convertSpecText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
tags:
  - {name: a, x-kind: nav}
`, "3.1.0")
	assert.Empty(t, issueLines(result))
	assert.Equal(t, map[string]any{"x-kind": "nav"}, result.Document.(*parser.OAS3Document).Tags[0].Extra)
}

// A field the version of the source lacks too is carried all the same.
func TestFieldOfAnOlderSourceIsCarried(t *testing.T) {
	for _, tt := range []struct{ spec, target string }{
		{`
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
tags: [{name: a, kind: nav}]
`, "3.0.3"},
		{`
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
tags: [{name: a, kind: nav}]
`, "3.1.0"},
	} {
		result := convertSpecText(t, tt.spec, tt.target)
		assert.JSONEq(t, `{"name":"a","x-kind":"nav"}`, documentText(t, result.Document.(*parser.OAS3Document).Tags[0]))
	}
}

// A percent-encoded pointer is written so that it is not read as the member
// whose name is the encoded text.
func TestRefThroughACarriedObjectKeepsItsTarget(t *testing.T) {
	down := convertSpecText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  requestBodies:
    b:
      content:
        text/plain:
          itemSchema:
            type: object
            properties:
              é: {type: string}
              "%C3%A9": {type: integer}
  schemas:
    Text: {$ref: '#/components/requestBodies/b/content/text~1plain/itemSchema/properties/é'}
    Number: {$ref: '#/components/requestBodies/b/content/text~1plain/itemSchema/properties/%C3%A9'}
`, "3.1.0")
	schemas := down.Document.(*parser.OAS3Document).Components.Schemas
	const properties = "omponents/requestBodies/b/content/text~1plain/x-item-schema/properties/"
	assert.Equal(t, "#/%63"+properties+"%C3%A9", schemas["Text"].Ref)
	assert.Equal(t, "#/c"+properties+"%25C3%25A9", schemas["Number"].Ref)
	requireValid(t, throughBytes(t, down, "yaml"))
}

// An object is inside another's carried value through any number of objects
// between them, and not when it is only below the holder.
func TestOuterMoves(t *testing.T) {
	mediaType, encoding := carrier.FieldsOf(&parser.MediaType{}), carrier.FieldsOf(&parser.Encoding{})
	var o outerMoves
	for _, tt := range []struct {
		path   []string
		fields []carrier.Field
		inside bool
	}{
		{[]string{"a"}, mediaType[:1], false},
		{[]string{"a", "encoding", "x"}, encoding, false},
		{[]string{"a", "encoding", "x", "itemEncoding"}, encoding[:1], true},
		{[]string{"a", "encoding", "x", "itemEncoding", "headers", "h"}, mediaType, true},
		{[]string{"a", "encoding", "y"}, encoding, false},
		{[]string{"a", "itemSchema", "xml"}, encoding, true},
		{[]string{"ab"}, encoding, false},
	} {
		assert.Equal(t, tt.inside, o.enter(tt.path, tt.fields), "%v", tt.path)
	}
}

// A $ref beside a summary is a Reference Object, whose summary is its own.
func TestReferenceSummaryIsNotCarried(t *testing.T) {
	result := convertSpecText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200": {$ref: '#/components/responses/R', summary: mine}
components:
  responses:
    R: {description: ok}
`, "3.1.0")
	assert.Empty(t, issueLines(result))
	assert.Equal(t, "mine", result.Document.(*parser.OAS3Document).Paths["/a"].Get.Responses.Codes["200"].Summary)
}

// Below 3.2 and at 2.0 alike a source keeps its extensions where the target is
// 2.0, which reads none of them.
func TestExtensionsAreNotReadForOAS2(t *testing.T) {
	result := convertSpecText(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
tags:
  - {name: a, x-kind: nav}
`, "2.0")
	assert.JSONEq(t, `{"name":"a","x-kind":"nav"}`, documentText(t, result.Document.(*parser.OAS2Document).Tags[0]))
}

// What a carried value holds is the output's own.
func TestCarriedValueIsNotTheSources(t *testing.T) {
	source := parseText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  examples:
    e: {dataValue: {list: [1]}}
`)
	down, err := New().ConvertParsed(*source, "3.1.0")
	require.NoError(t, err)
	up, err := New().ConvertParsed(*down.ToParseResult(), "3.2.0")
	require.NoError(t, err)

	held := down.Document.(*parser.OAS3Document).Components.Examples["e"].Extra["x-data-value"].(map[string]any)
	held["list"].([]any)[0] = "changed"
	doc, _ := source.OAS3Document()
	assert.Equal(t, `{"list":[1]}`, documentText(t, doc.Components.Examples["e"].DataValue))
	assert.Equal(t, `{"list":[1]}`, documentText(t, up.Document.(*parser.OAS3Document).Components.Examples["e"].DataValue))
}

// A key of Extra that names a field of the object holding it cannot be written
// out, which only a document built in Go has.
func TestCarryRefusesAnExtraKeyThatNamesAField(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0", OASVersion: parser.OASVersion320, Info: &parser.Info{Title: "t", Version: "1"},
		Components: &parser.Components{RequestBodies: map[string]*parser.RequestBody{"b": {Content: map[string]*parser.MediaType{
			"text/plain": {ItemEncoding: &parser.Encoding{Extra: map[string]any{"contentType": "a"}}},
		}}}},
	}
	_, err := New().ConvertParsed(parser.ParseResult{Document: doc, Version: "3.2.0", OASVersion: parser.OASVersion320}, "3.1.0")
	require.ErrorContains(t, err, "converter: components.requestBodies.b.content.text/plain: carrier: cannot write itemEncoding as x-item-encoding: ")
}

// A document whose path item leads back to itself is refused, not copied.
func TestLiftRefusesACycle(t *testing.T) {
	// A copy would recurse until the stack is spent, which ends the process.
	defer debug.SetMaxStack(debug.SetMaxStack(32 << 20))
	item := &parser.PathItem{Get: &parser.Operation{}}
	item.Get.Callbacks = map[string]*parser.Callback{"c": {"{$url}": item}}
	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Info: &parser.Info{Title: "t", Version: "1"},
		Paths: parser.Paths{"/a": item}, Extra: map[string]any{"x-self": "https://example.com"},
	}
	_, err := New().ConvertParsed(parser.ParseResult{Document: doc, Version: "3.1.0", OASVersion: parser.OASVersion310}, "3.2.0")
	require.Error(t, err)
}

func TestCarryingIsDeterministic(t *testing.T) {
	for _, target := range []string{"3.1.0", "3.0.3"} {
		down, up := map[string]bool{}, map[string]bool{}
		for range 50 {
			result, err := New().Convert("../testdata/oas32-all-fields.yaml", target)
			require.NoError(t, err)
			down[documentText(t, result.Document)+strings.Join(issueLines(result), "\n")] = true
			back, err := New().ConvertParsed(*result.ToParseResult(), "3.2.0")
			require.NoError(t, err)
			up[documentText(t, back.Document)+strings.Join(issueLines(back), "\n")] = true
		}
		assert.Len(t, down, 1)
		assert.Len(t, up, 1)
	}
}

// Looking for something to carry or read costs a document holding none the
// same few allocations however large it is.
func TestScanForCarriedFieldsAllocatesLittle(t *testing.T) {
	document := func(n int) *parser.OAS3Document {
		return cleanOAS32Document(oas32CleanCounts{
			componentWidth: n, bodyWidth: n, pathItemParams: n, operationParams: n, paramContent: n,
			responseHeaders: n, headerContent: n, responseMedia: n, bodyMedia: n, encodings: n,
		})
	}
	c := New()
	allocs := func(doc *parser.OAS3Document) float64 {
		parsed := &parser.ParseResult{Document: doc, OASVersion: parser.OASVersion310}
		return testing.AllocsPerRun(10, func() {
			result := &ConversionResult{TargetVersion: "3.1.0"}
			c.liftOAS32Fields(parsed, result)
			if err := c.carryOAS32Fields(doc, result); err != nil || len(result.Issues) > 0 {
				panic("nothing is carried here")
			}
		})
	}
	small, large := allocs(document(2)), allocs(document(60))
	assert.InDelta(t, small, large, 5)
}

// A value is written once however many others it is inside of, so twice the
// depth costs twice the allocations.
func TestCarryingNestedValuesIsLinear(t *testing.T) {
	allocs := func(depth int) float64 {
		enc := &parser.Encoding{ContentType: "text/plain"}
		for range depth {
			enc = &parser.Encoding{ItemEncoding: enc}
		}
		doc := &parser.OAS3Document{Components: &parser.Components{RequestBodies: map[string]*parser.RequestBody{
			"b": {Content: map[string]*parser.MediaType{"multipart/mixed": {ItemEncoding: enc}}},
		}}}
		return testing.AllocsPerRun(2, func() {
			// The carry empties the fields of the document it is given.
			if err := New().carryOAS32Fields(doc.DeepCopy(), &ConversionResult{TargetVersion: "3.1.0"}); err != nil {
				panic(err)
			}
		})
	}
	assert.Less(t, allocs(200), 2.5*allocs(100))
}

func TestWithArticle(t *testing.T) {
	fields := carriedFields()
	got := make([]string, 0, len(fields))
	for _, f := range fields {
		got = append(got, withArticle(f.Object))
	}
	assert.Equal(t, []string{
		"an OpenAPI Object", "a Server Object", "a Tag Object", "a Response Object", "a Media Type Object",
		"an Encoding Object", "an Example Object", "a Security Scheme Object", "an OAuth Flows Object",
		"an OAuth Flow Object", "a Discriminator Object", "an XML Object",
	}, slices.Compact(got))
}
