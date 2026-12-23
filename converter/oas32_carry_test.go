package converter

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/carrier"
	"github.com/erraggy/oastools/internal/stacktest"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
)

// readCarried moves what object carries back into its fields, so a test can
// look at it there.
func readCarried(t *testing.T, object any) {
	t.Helper()
	for _, f := range carrier.FieldsOf(object) {
		read, err := f.Read(object)
		require.NoError(t, err)
		if read {
			f.Drop(object)
		}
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
	// OAS 3.2 refuses encodings by name beside encodings by position.
	t.Run("encodings by name", func(t *testing.T) { testEveryPosition(t, true) })
	t.Run("encodings by position", func(t *testing.T) { testEveryPosition(t, false) })
}

func testEveryPosition(t *testing.T, byName bool) {
	doc := &parser.OAS3Document{}
	count := 0
	fill(reflect.ValueOf(doc).Elem(), map[reflect.Type]bool{}, "", map[string]string{}, &count)
	doc.OpenAPI, doc.OASVersion = "3.2.0", parser.OASVersion320

	otherFlows := map[*parser.OAuthFlow]bool{}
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
			x.Tags = append(x.Tags, &parser.Tag{Name: "p"})
		case *parser.MediaType:
			if byName {
				x.ItemEncoding, x.PrefixEncoding = nil, nil
			} else {
				x.Encoding = nil
			}
			return
		case *parser.Encoding:
			if byName {
				x.ItemEncoding, x.PrefixEncoding = nil, nil
			} else {
				x.Encoding = nil
			}
			return
		case *parser.Server:
			x.Name = "n"
		case *parser.Tag:
			x.Summary, x.Kind = "s", "k"
			if x.Name != "p" {
				x.Parent = "p"
			}
		case *parser.Response:
			x.Summary = "s"
		case *parser.Example:
			x.DataValue, x.SerializedValue, x.ExternalValue = 1, "1", ""
		case *parser.SecurityScheme:
			x.Type, x.Deprecated, x.OAuth2MetadataURL = "oauth2", true, "https://example.com"
		case *parser.OAuthFlows:
			for _, flow := range []*parser.OAuthFlow{x.Implicit, x.Password, x.ClientCredentials, x.AuthorizationCode} {
				otherFlows[flow] = true
			}
			return
		case *parser.OAuthFlow:
			x.Scopes = map[string]string{}
			if !otherFlows[x] {
				x.DeviceAuthorizationURL, x.TokenURL = "https://example.com", "https://example.com"
			}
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

	back, err := New().ConvertParsed(*throughBytes(t, to30, "yaml"), "3.2.0")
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

// The one deep $ref of a document may be inside a carried value, where it is no
// field of the document until the value is read.
func TestTheOnlyDeepRefIsInsideACarriedValue(t *testing.T) {
	const (
		head = `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /p:
    post:
      responses:
        "200": {description: d}
      requestBody:
        content:
`
		content = "#/paths/~1p/post/requestBody/content/"
	)
	tests := []struct {
		name, content string
		// carried is the $ref as it is between the two conversions.
		carried string
	}{
		{"into the schema it is in", `
          application/jsonl:
            itemSchema: {type: object, properties: {id: {type: string}, parent: {$ref: '#/paths/~1p/post/requestBody/content/application~1jsonl/itemSchema/properties/id'}}}
`, "application~1jsonl/x-item-schema/properties/id"},
		{"into another carried schema", `
          application/jsonl: {itemSchema: {type: array, items: {$ref: '#/paths/~1p/post/requestBody/content/text~1event-stream/itemSchema/properties/id'}}}
          text/event-stream: {itemSchema: {type: object, properties: {id: {type: string}}}}
`, "text~1event-stream/x-item-schema/properties/id"},
		{"in an item encoding", `
          multipart/mixed:
            itemSchema: {type: object, properties: {id: {type: string}}}
            itemEncoding: {headers: {X-H: {schema: {$ref: '#/paths/~1p/post/requestBody/content/multipart~1mixed/itemSchema/properties/id'}}}}
`, "multipart~1mixed/x-item-schema/properties/id"},
		{"below several carried values", `
          multipart/form-data:
            schema: {type: object, properties: {a: {type: array}}}
            encoding:
              a:
                prefixEncoding:
                  - encoding:
                      n:
                        headers:
                          X-H: {content: {application/jsonl: {itemSchema: {type: object, properties: {id: {type: string}, same: {$ref: '#/paths/~1p/post/requestBody/content/multipart~1form-data/encoding/a/prefixEncoding/0/encoding/n/headers/X-H/content/application~1jsonl/itemSchema/properties/id'}}}}}}
`, "multipart~1form-data/encoding/a/x-prefix-encoding/0/x-encoding/n/headers/X-H/content/application~1jsonl/x-item-schema/properties/id"},
		{"a default mapping of a schema in a field", `
          application/jsonl: {itemSchema: {type: object, properties: {cat: {type: object}}}}
          application/json:
            schema:
              anyOf: [{type: object}]
              discriminator: {propertyName: kind, defaultMapping: '#/paths/~1p/post/requestBody/content/application~1jsonl/itemSchema/properties/cat'}
`, "application~1jsonl/x-item-schema/properties/cat"},
	}
	for _, tt := range tests {
		for _, target := range []string{"3.1.0", "3.0.3"} {
			t.Run(tt.name+"/"+target, func(t *testing.T) {
				source := parseText(t, head+strings.TrimPrefix(tt.content, "\n"))
				requireValid(t, source)
				down, err := New().ConvertParsed(*source, target)
				require.NoError(t, err)
				between := throughBytes(t, down, "yaml")
				requireValid(t, between)
				assert.Contains(t, documentText(t, between.Document), `"`+content+tt.carried+`"`)

				up, err := New().ConvertParsed(*between, "3.2.0")
				require.NoError(t, err)
				requireValid(t, throughBytes(t, up, "yaml"))
				assert.Equal(t, documentText(t, source.Document), documentText(t, up.Document))
			})
		}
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
		`warning tags[0].x-kind: The x-kind extension ({"a":["x"],"b":1}) is replaced by kind | OAS 3.1.0 has no kind on a Tag Object, and the output holds the one of the source under this name`,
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
			name: "an empty node type",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: string, xml: {x-node-type: ""}}
`,
			held: `{"type":"string","xml":{"x-node-type":""}}`,
		},
		{
			name: "no node type beside the field",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: string, xml: {nodeType: text, x-node-type: comment}}
`,
			held: `{"type":"string","xml":{"nodeType":"text","x-node-type":"comment"}}`,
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
			want: []string{"warning components.schemas.A.xml.x-node-type: The x-node-type extension cannot be read as nodeType; it is left as an extension | A conversion from OAS 3.2 keeps nodeType under this name, and OAS 3.2 does not allow it here: it is none of element, attribute, text, cdata, none"},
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
			want: []string{"warning components.schemas.A.xml.x-node-type: The x-node-type extension cannot be read as nodeType; it is left as an extension | A conversion from OAS 3.2 keeps nodeType under this name, and OAS 3.2 does not allow it here: 'attribute: true' beside it says something else"},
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
			want: []string{"warning components.schemas.A.xml.x-node-type: The x-node-type extension cannot be read as nodeType; it is left as an extension | A conversion from OAS 3.2 keeps nodeType under this name, and OAS 3.2 does not allow it here: 'wrapped: true' beside it says something else"},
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
			want: []string{"warning components.schemas.A.xml.x-node-type: The x-node-type extension cannot be read as nodeType; it is left as an extension | A conversion from OAS 3.2 keeps nodeType under this name, and OAS 3.2 does not allow it here: 'wrapped: true' beside it says something else"},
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

// An extension is not read where OAS 3.2 does not allow its field: beside another,
// without one it needs, or with a value the field cannot have. The document is
// valid at 3.2 all the same, and holds the extension as it was written.
func TestExtensionsOAS32DoesNotAllowAreLeft(t *testing.T) {
	const (
		head    = "\nopenapi: 3.1.0\ninfo: {title: t, version: \"1\"}\npaths: {}\n"
		content = "components: {requestBodies: {b: {content: {multipart/mixed: "
		schemes = "components: {securitySchemes: {s: "
		device  = "deviceAuthorizationUrl: https://example.com/d"
		token   = "tokenUrl: https://example.com/t"
	)
	mediaType := func(value string) string { return content + value + "}}}}\n" }
	example := func(value string) string { return "components: {examples: {e: " + value + "}}\n" }
	scheme := func(value string) string { return schemes + value + "}}\n" }
	flows := func(value string) string {
		return scheme("{type: oauth2, flows: {x-device-authorization: {" + value + "}}}")
	}
	tests := []struct {
		name, spec string
		// refused holds the reason by the extension it is given for.
		refused map[string]string
		// read holds the extensions that are read.
		read []string
	}{
		{"dataValue beside value", example("{value: {id: 1}, x-data-value: {id: 1}}"),
			map[string]string{"x-data-value": "the object has value, and the two exclude each other"}, nil},
		{"serializedValue beside value", example("{value: a, x-serialized-value: a}"),
			map[string]string{"x-serialized-value": "the object has value, and the two exclude each other"}, nil},
		{"serializedValue beside externalValue", example("{externalValue: https://example.com/a, x-serialized-value: a}"),
			map[string]string{"x-serialized-value": "the object has externalValue, and the two exclude each other"}, nil},
		{"dataValue beside externalValue", example("{externalValue: https://example.com/a, x-data-value: 1}"), nil, []string{"x-data-value"}},
		{"dataValue beside serializedValue", example("{x-serialized-value: a, x-data-value: 1}"), nil, []string{"x-data-value", "x-serialized-value"}},
		{"fields that exclude each other without it", mediaType("{example: 1, examples: {e: {value: 1}}, schema: {type: array}, x-item-encoding: {}}"), nil, []string{"x-item-encoding"}},
		{"encodings beside encoding", mediaType("{schema: {type: array}, encoding: {}, x-item-encoding: {}, x-prefix-encoding: [{}]}"),
			map[string]string{
				"x-item-encoding":   "the object has encoding, and the two exclude each other",
				"x-prefix-encoding": "the object has encoding, and the two exclude each other",
			}, nil},
		{"encodings beside no array", mediaType("{schema: {type: object}, x-item-encoding: {}, x-prefix-encoding: [{}]}"),
			map[string]string{
				"x-item-encoding":   "itemEncoding needs an itemSchema or an array schema beside it",
				"x-prefix-encoding": "prefixEncoding needs an itemSchema or an array schema beside it",
			}, nil},
		{"encodings beside no schema", mediaType("{x-item-encoding: {}}"),
			map[string]string{"x-item-encoding": "itemEncoding needs an itemSchema or an array schema beside it"}, nil},
		{"encodings beside an array", mediaType("{schema: {type: [array, 'null']}, x-item-encoding: {}, x-prefix-encoding: [{}]}"), nil, []string{"x-item-encoding", "x-prefix-encoding"}},
		{"encodings beside a schema of no type", mediaType("{schema: {title: a}, x-item-encoding: {}}"), nil, []string{"x-item-encoding"}},
		{"encodings beside itemSchema", mediaType("{x-item-schema: {type: string}, x-item-encoding: {}}"), nil, []string{"x-item-encoding", "x-item-schema"}},
		{"two that exclude each other", mediaType("{schema: {type: object}, encoding: {a: {x-encoding: {b: {}}, x-item-encoding: {}}}}"),
			map[string]string{"x-item-encoding": "the object has encoding, and the two exclude each other"}, []string{"x-encoding"}},
		{"$self is no URI reference", "x-self: 'not a uri'\n",
			map[string]string{"x-self": `$self must be a URI reference (RFC 3986), but "not a uri" is not one`}, nil},
		{"$self with a fragment", "x-self: /a#b\n",
			map[string]string{"x-self": `$self must not contain a fragment, but "/a#b" does: it is the document's base URI`}, nil},
		{"a parent that is no tag", "tags: [{name: a, x-parent: b, x-kind: nav}]\n",
			map[string]string{"x-parent": `the document has no tag named "b"`}, []string{"x-kind"}},
		{"a tag above itself", "tags: [{name: a, x-parent: a}]\n",
			map[string]string{"x-parent": "the tag would be above itself"}, nil},
		{"metadata of another scheme", scheme("{type: http, scheme: basic, x-deprecated: true, x-oauth2-metadata-url: https://example.com/m}"),
			map[string]string{"x-oauth2-metadata-url": `only an oauth2 scheme has one, and this is of type "http"`}, []string{"x-deprecated"}},
		{"metadata at no URL", scheme("{type: oauth2, flows: {}, x-oauth2-metadata-url: 'https://'}"),
			map[string]string{"x-oauth2-metadata-url": `"https://" is not a URL`}, nil},
		{"a device flow with no device URL", flows(token + ", scopes: {}"),
			map[string]string{"x-device-authorization": "the flow has no deviceAuthorizationUrl, which it must have"}, nil},
		{"a device flow with no token URL", flows(device + ", scopes: {}"),
			map[string]string{"x-device-authorization": "the flow has no tokenUrl, which it must have"}, nil},
		{"a device flow with no scopes", flows(device + ", " + token),
			map[string]string{"x-device-authorization": "the flow has no scopes, which it must have"}, nil},
		{"a device flow at no URL", flows("deviceAuthorizationUrl: a b, scopes: {}, " + token),
			map[string]string{"x-device-authorization": `the deviceAuthorizationUrl of the flow, "a b", is not a URL`}, nil},
		{"a device URL in another flow", scheme("{type: oauth2, flows: {password: {" + token + ", scopes: {}, x-device-authorization-url: https://example.com/d}}}"),
			map[string]string{"x-device-authorization-url": "only a deviceAuthorization flow has a deviceAuthorizationUrl"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := parseText(t, head+tt.spec)
			up, err := New().ConvertParsed(*source, "3.2.0")
			require.NoError(t, err)
			refused := map[string]string{}
			var read []string
			for _, issue := range up.Issues {
				_, name, _ := cutLast(issue.Path)
				switch issue.Severity {
				case SeverityWarning:
					_, why, _ := strings.Cut(issue.Context, " under this name, and OAS 3.2 does not allow it here: ")
					refused[name] = why
				case SeverityInfo:
					if issue.Path != "openapi" {
						read = append(read, name)
					}
				}
			}
			if tt.refused == nil {
				tt.refused = map[string]string{}
			}
			assert.Equal(t, tt.refused, refused)
			slices.Sort(read)
			assert.Equal(t, tt.read, read)

			text := documentText(t, up.Document)
			for _, name := range tt.read {
				assert.NotContains(t, text, `"`+name+`"`)
			}
			written := up.Document.(*parser.OAS3Document)
			valid, err := validator.ValidateWithOptions(validator.WithParsed(*throughBytes(t, up, "yaml")))
			require.NoError(t, err)
			if tt.name != "metadata at no URL" {
				before, err := validator.ValidateWithOptions(validator.WithParsed(*source))
				require.NoError(t, err)
				assert.Len(t, valid.Errors, len(before.Errors))
			}
			if len(tt.read) == 0 {
				written.OpenAPI, written.OASVersion = "3.1.0", parser.OASVersion310
				assert.Equal(t, documentText(t, source.Document), documentText(t, written), "what is left is as it was")
			}
		})
	}
}

// A $ref into an extension that is left goes on naming it there, beside one that
// follows a value which is read.
func TestRefsIntoAnExtensionThatIsLeft(t *testing.T) {
	const spec = `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  requestBodies:
    b:
      content:
        multipart/mixed:
          encoding: {a: {contentType: a/b}}
          x-item-encoding: {headers: {H: {schema: {type: integer}}}}
          x-item-schema: {type: object, properties: {id: {type: string}}}
  schemas:
    Left: {$ref: '#/components/requestBodies/b/content/multipart~1mixed/x-item-encoding/headers/H/schema'}
    Read: {$ref: '#/components/requestBodies/b/content/multipart~1mixed/x-item-schema/properties/id'}
`
	up := convertSpecText(t, spec, "3.2.0")
	schemas := up.Document.(*parser.OAS3Document).Components.Schemas
	const at = "#/components/requestBodies/b/content/multipart~1mixed/"
	assert.Equal(t, at+"x-item-encoding/headers/H/schema", schemas["Left"].Ref)
	assert.Equal(t, at+"itemSchema/properties/id", schemas["Read"].Ref)
	requireValid(t, throughBytes(t, up, "yaml"))
}

// Saying what comes of a field costs nothing for an object whose fields all come
// back.
func TestAfterwardsAllocatesNothingInTheUsualCase(t *testing.T) {
	r := newCarriedReader(&parser.OAS3Document{})
	for _, object := range []any{
		&parser.MediaType{ItemSchema: &parser.Schema{}, ItemEncoding: &parser.Encoding{}},
		&parser.Encoding{Encoding: map[string]*parser.Encoding{}}, &parser.Example{DataValue: 1}, &parser.Response{Summary: "s"},
	} {
		at := carrying{object: object}
		assert.Zero(t, testing.AllocsPerRun(10, func() { r.afterwards(at) }), "%T", object)
	}
}

func cutLast(path string) (before, last string, found bool) {
	i := strings.LastIndexByte(path, '.')
	return path[:max(i, 0)], path[i+1:], i >= 0
}

// Tags are read in the order of the list, so the one that closes a circle is the
// one left, and what is climbed for each tag does not grow with the line above it.
func TestParentsAreReadToATree(t *testing.T) {
	up := convertSpecText(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
tags:
  - {name: a, x-parent: b}
  - {name: b, x-parent: c}
  - {name: c, x-parent: a}
  - {name: d, x-parent: a}
  - {name: d, x-parent: b}
  - {name: d, x-parent: a}
`, "3.2.0")
	tags := up.Document.(*parser.OAS3Document).Tags
	parents := make([]string, 0, len(tags))
	for _, tag := range tags {
		parents = append(parents, tag.Parent)
	}
	assert.Equal(t, []string{"b", "c", "", "a", "", "a"}, parents)
	assert.Contains(t, issueLines(up), `warning tags[4].x-parent: The x-parent extension cannot be read as parent; it is left as an extension | A conversion from OAS 3.2 keeps parent under this name, and OAS 3.2 does not allow it here: another tag named "d" has the parent "a"`)

	const n = 1 << 10
	r := &carriedReader{parents: map[string]string{}, above: map[string]string{}}
	name := func(i int) string { return fmt.Sprint("t", i) }
	for i := range n + 1 {
		r.parents[name(i)] = ""
	}
	// Each tag goes below the last, so the line grows from its top down.
	for i := range n {
		require.NoError(t, r.nest(&parser.Tag{Name: name(i + 1), Parent: name(i)}))
	}
	assert.Equal(t, name(0), r.above[name(n)])
	assert.EqualError(t, r.nest(&parser.Tag{Name: name(0), Parent: name(n)}), "the tag would be above itself")
}

// A field that a 3.2 source holds where OAS 3.2 does not allow it is carried, and
// its issue does not promise that it comes back.
func TestFieldsTheSourceMayNotHoldAreCarried(t *testing.T) {
	down := convertSpecText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  examples:
    e: {value: 1, dataValue: 1}
  securitySchemes:
    s: {type: oauth2, flows: {password: {tokenUrl: https://example.com/t, scopes: {}, deviceAuthorizationUrl: https://example.com/d}}}
`, "3.1.0")
	assert.Equal(t, []string{
		"warning components.examples.e: 'dataValue' is OAS 3.2+ only; carried as 'x-data-value' | OAS 3.1.0 has no dataValue on an Example Object, so a reader of the output ignores it; OAS 3.2 does not allow it here: the object has value, and the two exclude each other",
		"warning components.securitySchemes.s.flows.password: 'deviceAuthorizationUrl' is OAS 3.2+ only; carried as 'x-device-authorization-url' | OAS 3.1.0 has no deviceAuthorizationUrl on an OAuth Flow Object, so a reader of the output ignores it; OAS 3.2 does not allow it here: only a deviceAuthorization flow has a deviceAuthorizationUrl",
	}, issueLines(down))
	up, err := New().ConvertParsed(*down.ToParseResult(), "3.2.0")
	require.NoError(t, err)
	assert.JSONEq(t, `{"value":1,"x-data-value":1}`, documentText(t, up.Document.(*parser.OAS3Document).Components.Examples["e"]))
	assert.Equal(t, 2, up.WarningCount)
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

// An extension of a 3.2 source that has a carrier's name and no field beside it
// is its author's. It stays, with a warning where a conversion to 3.2 would read
// it as the field.
func TestAuthorExtensionOfA32Source(t *testing.T) {
	const context = "OAS 3.1.0 has no kind on a Tag Object, and this is the name a conversion from 3.2 carries it under; rename the extension to keep it one"
	tests := []struct {
		name, value string
		want        []string
	}{
		{"a value of the field", "internal", []string{"warning tags[0].x-kind: The x-kind extension is left as it is; a later conversion to 3.2 will read it as kind | " + context}},
		{"no value of the field", "5", nil},
		{"a value that says nothing", `""`, nil},
		{"null", "null", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			source := parseText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
tags:
  - {name: a, x-kind: `+tt.value+`}
`)
			result, err := New().ConvertParsed(*source, "3.1.0")
			require.NoError(t, err)
			assert.Equal(t, tt.want, issueLines(result))
			doc, _ := source.OAS3Document()
			assert.Equal(t, doc.Tags[0].Extra, result.Document.(*parser.OAS3Document).Tags[0].Extra)

			up, err := New().ConvertParsed(*result.ToParseResult(), "3.2.0")
			require.NoError(t, err)
			assert.Equal(t, len(tt.want) > 0, up.Document.(*parser.OAS3Document).Tags[0].Kind != "")
		})
	}
}

// A node type is read back only where nothing beside it says something else, so
// only then does an author's extension bring the warning.
func TestAuthorNodeTypeExtensionOfA32Source(t *testing.T) {
	result := convertSpecText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: string, xml: {x-node-type: text}}
    B: {type: string, xml: {x-node-type: text, attribute: true}}
    C: {type: string, xml: {x-node-type: comment}}
`, "3.1.0")
	assert.Equal(t, []string{
		"warning components.schemas.A.xml.x-node-type: The x-node-type extension is left as it is; a later conversion to 3.2 will read it as nodeType | OAS 3.1.0 has no nodeType on an XML Object, and this is the name a conversion from 3.2 carries it under; rename the extension to keep it one",
	}, issueLines(result))
}

// The warning about an author's extension says what the next conversion does with
// it, which depends on the fields that are carried beside it.
func TestAuthorExtensionBesideFieldsOfA32Source(t *testing.T) {
	down := convertSpecText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
tags:
  - {name: a, parent: b}
  - {name: b, x-parent: a}
components:
  examples:
    beside: {value: 1, x-data-value: 1}
    carried: {serializedValue: "1", x-data-value: 1}
  requestBodies:
    b:
      content:
        multipart/mixed:
          schema: {type: object}
          encoding:
            first: {itemEncoding: {contentType: a/b}, x-encoding: {n: {contentType: a/b}}}
`, "3.1.0")
	var authors []string
	for _, issue := range down.Issues {
		if strings.Contains(issue.Message, "is left as it is") {
			authors = append(authors, issue.Path)
		}
	}
	assert.Equal(t, []string{
		"components.examples.carried.x-data-value",
		"components.requestBodies.b.content.multipart/mixed.encoding.first.x-encoding",
	}, authors)
	up, err := New().ConvertParsed(*down.ToParseResult(), "3.2.0")
	require.NoError(t, err)
	var read []string
	for _, issue := range up.Issues {
		if issue.Severity == SeverityInfo && slices.Contains(authors, issue.Path) {
			read = append(read, issue.Path)
		}
	}
	assert.Equal(t, authors, read)
	assert.Equal(t, 3, up.WarningCount, "the two that are not read, and the one x-encoding keeps out")
}

// Between two versions that have the fields, an extension is left as well.
func TestExtensionsAreLeftFrom32On(t *testing.T) {
	result := convertSpecText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  examples: {e: {x-data-value: 1}}
`, "3.2.1")
	assert.Empty(t, issueLines(result))
	assert.JSONEq(t, `{"x-data-value":1}`, documentText(t, result.Document.(*parser.OAS3Document).Components.Examples["e"]))
}

// everyCarrierName holds an extension of nearly every carrier's name, with
// values of the field, of another type, and that a decode would change.
const everyCarrierName = `
info: {title: t, version: "1"}
x-self: https://example.com/a
servers: [{url: https://example.com, x-name: n}]
tags:
  - {name: a, x-kind: nav, x-parent: b, x-summary: s}
  - {name: b, x-kind: 5, x-summary: {a: 1}}
paths:
  /a:
    post:
      requestBody:
        content:
          multipart/mixed:
            schema: {type: object}
            encoding: {p: {contentType: a/b, x-encoding: {q: {contentType: a/b}}}}
            x-item-schema: {type: string, nullable: true, default: null, example: null, enum: [a, null], x-n: null, minLength: 1.0, properties: {}, required: []}
            x-item-encoding: {contentType: a/b, headers: {}, explode: false, allowReserved: false, style: ""}
            x-prefix-encoding: [null, {}]
      responses:
        "200": {description: ok, x-summary: Success}
components:
  examples: {e: {x-data-value: null, x-serialized-value: a}}
  schemas:
    A: {type: string, xml: {x-node-type: attribute}}
    B: {type: array, items: {type: string}, xml: {x-node-type: element}}
    C: {type: object, discriminator: {propertyName: k, x-default-mapping: A}}
  securitySchemes:
    s: {type: http, scheme: basic, x-deprecated: since 2020}
    o: {type: oauth2, flows: {x-device-authorization: x, implicit: {authorizationUrl: https://example.com, scopes: {}}}}
`

// eachVersionBelow32 calls visit for every version of OAS 3.x the parser knows below
// 3.2.
func eachVersionBelow32(visit func(version string)) {
	for v := parser.OASVersion300; v.IsValid() && v < parser.OASVersion320; v++ {
		visit(v.String())
	}
}

// Between two versions below 3.2 an extension is its author's, whatever its name
// and value: nothing is read, written or reported, and a 3.2 field the source
// wrongly holds stays too.
func TestExtensionsAreLeftBelow32(t *testing.T) {
	texts := func(source, target string, spec string) (string, string, []string) {
		parsed := parseText(t, "openapi: "+source+spec)
		result, err := New().ConvertParsed(*parsed, target)
		require.NoError(t, err)
		doc := result.Document.(*parser.OAS3Document)
		doc.OpenAPI = source
		write := func(doc any) string {
			data, err := yaml.Marshal(doc)
			require.NoError(t, err)
			return string(data)
		}
		return write(parsed.Document), write(doc), issueLines(result)
	}
	compared := 0
	eachVersionBelow32(func(source string) {
		eachVersionBelow32(func(target string) {
			if source == target || source[:3] != target[:3] {
				// Another minor version spells nullable and an exclusive bound
				// otherwise, outside the extensions too.
				return
			}
			compared++
			before, after, issues := texts(source, target, everyCarrierName)
			assert.Equal(t, before, after, "%s to %s", source, target)
			assert.Empty(t, issues, "%s to %s", source, target)
		})
	})
	assert.Greater(t, compared, 5)

	before, after, issues := texts("3.0.3", "3.1.0", everyCarrierName)
	assert.Equal(t, before, after)
	assert.Empty(t, issues)

	const real = `
info: {title: t, version: "1"}
tags: [{name: a, kind: nav}]
paths: {/a: {query: {responses: {"200": {description: ok, summary: s}}}}}
`
	before, after, issues = texts("3.1.0", "3.0.3", real)
	assert.Equal(t, before, after)
	const context = " | The field is preserved in the output, which is no longer a valid OAS 3.0.3 document; remove it or keep the target at 3.2"
	assert.Equal(t, []string{
		"warning paths./a: 'query' is OAS 3.2+ only and has no equivalent in OAS 3.0.3" + context,
		"warning paths./a.query.responses.200: 'summary' is OAS 3.2+ only and has no equivalent in OAS 3.0.3" + context,
		"warning tags[0]: 'kind' is OAS 3.2+ only and has no equivalent in OAS 3.0.3" + context,
	}, issues)
}

// Every version below 3.2 has the fields carried, and every one from it on has
// them read back.
func TestEveryTargetVersionCarriesOrReads(t *testing.T) {
	const spec = `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
tags: [{name: a, kind: nav}]
`
	eachVersionBelow32(func(target string) {
		down := convertSpecText(t, spec, target)
		assert.JSONEq(t, `{"name":"a","x-kind":"nav"}`, documentText(t, down.Document.(*parser.OAS3Document).Tags[0]), target)
		for v := parser.OASVersion320; v.IsValid(); v++ {
			up, err := New().ConvertParsed(*down.ToParseResult(), v.String())
			require.NoError(t, err)
			assert.JSONEq(t, `{"name":"a","kind":"nav"}`, documentText(t, up.Document.(*parser.OAS3Document).Tags[0]), "%s to %s", target, v)
		}
	})
	// The later 3.2 versions carry as the first does.
	for v := parser.OASVersion320; v.IsValid(); v++ {
		down := convertSpecText(t, strings.Replace(spec, "3.2.0", v.String(), 1), "3.1.0")
		assert.JSONEq(t, `{"name":"a","x-kind":"nav"}`, documentText(t, down.Document.(*parser.OAS3Document).Tags[0]), v)
	}
}

// An OAS 2.0 document has no such field either, and one it holds is carried
// like that of a 3.2 source.
func TestFieldOfAnOAS2SourceIsCarried(t *testing.T) {
	result := convertSpecText(t, `
swagger: "2.0"
info: {title: t, version: "1"}
paths: {}
tags: [{name: a, kind: nav, x-kind: 1}, {name: b, x-kind: nav}]
`, "3.1.0")
	assert.JSONEq(t, `[{"name":"a","x-kind":"nav"},{"name":"b","x-kind":"nav"}]`, documentText(t, result.Document.(*parser.OAS3Document).Tags))
	assert.Contains(t, issueLines(result),
		"warning tags[0].x-kind: The x-kind extension (1) is replaced by kind | OAS 3.1.0 has no kind on a Tag Object, and the output holds the one of the source under this name")
	assert.NotContains(t, strings.Join(issueLines(result), "\n"), "tags[1]")
}

// Each OAS 3.2 feature no extension carries is reported wherever a 3.2 source
// holds it, and stays there.
func TestFeaturesLeftInPlaceAreReportedAtEveryPosition(t *testing.T) {
	result := convertSpecText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    parameters:
      - {name: p, in: querystring, content: {a/b: {schema: {type: string}}}}
    query:
      parameters:
        - {name: o, in: querystring, content: {a/b: {schema: {type: string}}}}
      responses: {"200": {description: ok}}
    additionalOperations:
      PURGE:
        parameters:
          - {name: q, in: query, schema: {type: string}}
          - {name: r, in: querystring, content: {a/b: {schema: {type: string}}}}
        responses: {"200": {description: ok}}
    post:
      responses: {"200": {description: ok}}
      callbacks:
        c:
          "{$request.body#/url}":
            query: {responses: {"200": {description: ok}}}
            additionalOperations: {LINK: {responses: {"200": {description: ok}}}}
            post:
              parameters:
                - {name: s, in: querystring, content: {a/b: {schema: {type: string}}}}
              responses: {"200": {description: ok}}
webhooks:
  w: {query: {responses: {"200": {description: ok}}}}
components:
  parameters:
    P: {name: p, in: querystring, content: {a/b: {schema: {type: string}}}}
    R: {$ref: '#/components/parameters/P'}
  pathItems:
    I: {query: {responses: {"200": {description: ok}}}}
  callbacks:
    C:
      "{$request.body#/url}":
        query: {responses: {"200": {description: ok}}}
  mediaTypes:
    M: {schema: {type: string}}
`, "3.1.0")
	const querystring = `'in: "querystring"'`
	want := []string{
		"components.callbacks.C.{$request.body#/url}: 'query'",
		"components.mediaTypes: 'mediaTypes'",
		"components.parameters.P: " + querystring,
		"components.pathItems.I: 'query'",
		"paths./a: 'additionalOperations'",
		"paths./a: 'query'",
		"paths./a.additionalOperations.PURGE.parameters[1]: " + querystring,
		"paths./a.parameters[0]: " + querystring,
		"paths./a.post.callbacks.c.{$request.body#/url}: 'additionalOperations'",
		"paths./a.post.callbacks.c.{$request.body#/url}: 'query'",
		"paths./a.post.callbacks.c.{$request.body#/url}.post.parameters[0]: " + querystring,
		"paths./a.query.parameters[0]: " + querystring,
		"webhooks.w: 'query'",
	}
	for i := range want {
		want[i] = "warning " + want[i] + " is OAS 3.2+ only and has no equivalent in OAS 3.1.0" +
			" | The field is preserved in the output, which is no longer a valid OAS 3.1.0 document; remove it or keep the target at 3.2"
	}
	assert.Equal(t, want, issueLines(result))
	doc := result.Document.(*parser.OAS3Document)
	assert.NotNil(t, doc.Paths["/a"].Query)
	assert.Contains(t, doc.Components.MediaTypes, "M")
}

// OAS 3.1 reads the keywords beside a schema's $ref, so the fields on them are
// carried too.
func TestFieldsBesideASchemaRefAreCarried(t *testing.T) {
	result := convertSpecText(t, `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: string}
    B:
      $ref: '#/components/schemas/A'
      xml: {nodeType: text}
      discriminator: {propertyName: k, defaultMapping: A}
`, "3.1.0")
	assert.JSONEq(t, `{"$ref":"#/components/schemas/A","xml":{"x-node-type":"text"},"discriminator":{"propertyName":"k","x-default-mapping":"A"}}`,
		documentText(t, result.Document.(*parser.OAS3Document).Components.Schemas["B"]))
}

// Going up, a $ref is read in the document it was written for.
func TestRefIntoAnExtensionKeepsItsTargetGoingUp(t *testing.T) {
	up := convertSpecText(t, `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  requestBodies:
    b:
      content:
        text/plain:
          x-item-schema:
            type: object
            properties:
              é: {type: string}
              "%C3%A9": {type: integer}
  schemas:
    Text: {$ref: '#/%63omponents/requestBodies/b/content/text~1plain/x-item-schema/properties/%C3%A9'}
    Number: {$ref: '#/components/requestBodies/b/content/text~1plain/x-item-schema/properties/%C3%A9'}
`, "3.2.0")
	schemas := up.Document.(*parser.OAS3Document).Components.Schemas
	const properties = "omponents/requestBodies/b/content/text~1plain/itemSchema/properties/"
	assert.Equal(t, "#/%63"+properties+"%C3%A9", schemas["Text"].Ref)
	assert.Equal(t, "#/c"+properties+"%25C3%25A9", schemas["Number"].Ref)
	requireValid(t, throughBytes(t, up, "yaml"))
}

// An issue names the line of the object that held the field.
func TestCarriedIssuesHaveALine(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithSourceMap(true), parser.WithBytes([]byte(`openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
tags:
  - name: a
    kind: nav
`)))
	require.NoError(t, err)
	c := New()
	c.SourceMap = parsed.SourceMap
	result, err := c.ConvertParsed(*parsed, "3.1.0")
	require.NoError(t, err)
	lines := map[string]int{}
	for _, issue := range result.Issues {
		lines[issue.Path] = issue.Line
	}
	assert.Equal(t, 5, lines["tags[0]"])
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
	v := &refVisitor{track: true}
	for _, tt := range []struct {
		path   []string
		fields []carrier.Field
		inside bool
		depth  int
	}{
		{[]string{"a"}, mediaType[:1], false, 1},
		{[]string{"a", "encoding", "x"}, encoding, false, 2},
		{[]string{"a", "encoding", "x", "itemEncoding"}, encoding[:1], true, 3},
		{[]string{"a", "encoding", "x", "itemEncoding", "headers", "h"}, mediaType, true, 4},
		{[]string{"a", "encoding", "y"}, encoding, false, 2},
		{[]string{"a", "itemSchema", "xml"}, encoding, true, 2},
		{[]string{"b"}, mediaType[:1], false, 1},
		{[]string{"b", "itemEncoding"}, encoding, false, 2},
		{[]string{"ab"}, encoding, false, 1},
	} {
		same := 0
		for same < min(len(v.path), len(tt.path)) && v.path[same] == tt.path[same] {
			same++
		}
		for len(v.path) > same {
			v.pop()
		}
		for _, token := range tt.path[same:] {
			v.push(token)
		}
		assert.Equal(t, tt.inside, o.enter(v, tt.fields), "%v", tt.path)
		assert.Len(t, o, tt.depth, "%v", tt.path)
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
	stacktest.Run(t, stacktest.Small, func(t *testing.T) {
		item := &parser.PathItem{Get: &parser.Operation{}}
		item.Get.Callbacks = map[string]*parser.Callback{"c": {"{$url}": item}}
		doc := &parser.OAS3Document{
			OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Info: &parser.Info{Title: "t", Version: "1"},
			Paths: parser.Paths{"/a": item}, Extra: map[string]any{"x-self": "https://example.com"},
		}
		_, err := New().ConvertParsed(parser.ParseResult{Document: doc, Version: "3.1.0", OASVersion: parser.OASVersion310}, "3.2.0")
		require.Error(t, err)
	})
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
			if err := c.carryOAS32Fields(doc, parser.OASVersion320, result); err != nil || len(result.Issues) > 0 {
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
			if err := New().carryOAS32Fields(doc.DeepCopy(), parser.OASVersion320, &ConversionResult{TargetVersion: "3.1.0"}); err != nil {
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

// A chain of nested encodings is carried whole and reported to a set depth, so
// the paths in its issues do not grow with the square of its length.
func TestNestedCarriedValuesAreReportedToADepth(t *testing.T) {
	const depth = 150
	enc := &parser.Encoding{ContentType: "text/plain"}
	for range depth {
		enc = &parser.Encoding{ItemEncoding: enc}
	}
	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0", OASVersion: parser.OASVersion320, Info: &parser.Info{Title: "t", Version: "1"},
		Components: &parser.Components{RequestBodies: map[string]*parser.RequestBody{
			"b": {Content: map[string]*parser.MediaType{"multipart/mixed": {Schema: &parser.Schema{Type: "array"}, ItemEncoding: enc}}},
		}},
	}
	down, err := New().ConvertParsed(parser.ParseResult{Document: doc, Version: "3.2.0", OASVersion: parser.OASVersion320}, "3.1.0")
	require.NoError(t, err)
	// The media type and each encoding that nests one are the holders.
	assert.Len(t, issueLines(down), maxEncodingNestingDepth)
	assert.NotContains(t, documentText(t, down.Document), `"itemEncoding"`)

	up, err := New().ConvertParsed(*down.ToParseResult(), "3.2.0")
	require.NoError(t, err)
	assert.Len(t, issueLines(up), maxEncodingNestingDepth)
	assert.Equal(t, documentText(t, doc), documentText(t, up.Document))
}

// What a conversion costs is in proportion to what it carries.
func TestConversionOfCarriedFieldsIsLinear(t *testing.T) {
	convert := func(doc *parser.OAS3Document, target string) *ConversionResult {
		result, err := New().ConvertParsed(parser.ParseResult{Document: doc, Version: doc.OpenAPI, OASVersion: doc.OASVersion}, target)
		require.NoError(t, err)
		return result
	}
	document := func(content *parser.MediaType) *parser.OAS3Document {
		return &parser.OAS3Document{
			OpenAPI: "3.2.0", OASVersion: parser.OASVersion320, Info: &parser.Info{Title: "t", Version: "1"},
			Components: &parser.Components{RequestBodies: map[string]*parser.RequestBody{
				"b": {Content: map[string]*parser.MediaType{"multipart/mixed": content}},
			}},
		}
	}
	bytes := func(run func()) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		run()
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	for _, tt := range []struct {
		name  string
		build func(n int) *parser.MediaType
		// deepRef gives the document a $ref past a component, so the moves are kept.
		deepRef bool
	}{
		{name: "nested encodings", build: func(n int) *parser.MediaType {
			enc := &parser.Encoding{ContentType: "text/plain"}
			for range n {
				enc = &parser.Encoding{ItemEncoding: enc}
			}
			return &parser.MediaType{ItemSchema: &parser.Schema{Type: "string"}, ItemEncoding: enc}
		}},
		{name: "nested encodings beside a deep $ref", deepRef: true, build: func(n int) *parser.MediaType {
			enc := &parser.Encoding{ContentType: "text/plain"}
			for range n {
				enc = &parser.Encoding{ItemEncoding: enc}
			}
			return &parser.MediaType{ItemSchema: &parser.Schema{Type: "string"}, ItemEncoding: enc}
		}},
		{name: "item encodings in header content", build: func(n int) *parser.MediaType {
			mt := &parser.MediaType{ItemSchema: &parser.Schema{Type: "string"}}
			for range n {
				mt = &parser.MediaType{Encoding: map[string]*parser.Encoding{"p": {ItemEncoding: &parser.Encoding{
					Headers: map[string]*parser.Header{"X": {Content: map[string]*parser.MediaType{"a/b": mt}}},
				}}}}
			}
			return mt
		}},
		{name: "many node types", build: func(n int) *parser.MediaType {
			properties := make(map[string]*parser.Schema, n)
			for i := range n {
				properties[fmt.Sprint("p", i)] = &parser.Schema{Type: "string", XML: &parser.XML{NodeType: "cdata"}}
			}
			return &parser.MediaType{ItemSchema: &parser.Schema{Properties: properties}}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var down, up [2]uint64
			for i, n := range []int{400, 1600} {
				doc := document(tt.build(n))
				if tt.deepRef {
					doc.Components.Schemas = map[string]*parser.Schema{
						"Deep":  {Ref: "#/components/schemas/Named/properties/a"},
						"Named": {Properties: map[string]*parser.Schema{"a": {Type: "string"}}},
					}
				}
				var carried *ConversionResult
				down[i] = bytes(func() { carried = convert(doc, "3.1.0") })
				up[i] = bytes(func() { convert(carried.Document.(*parser.OAS3Document), "3.2.0") })
			}
			// Four times the size, with room for maps that grow in steps.
			assert.Less(t, down[1], 6*down[0], "3.2 to 3.1")
			assert.Less(t, up[1], 6*up[0], "3.1 to 3.2")
		})
	}
}

// Values a decode keeps come back from an extension as from a conversion between
// two 3.2 versions: an empty map or list the author wrote, a null inside a value
// and an integer no float64 holds.
func TestEveryKindOfValueRoundTrips(t *testing.T) {
	const spec = `
openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  requestBodies:
    b:
      content:
        multipart/mixed:
          itemSchema:
            type: [string, "null"]
            default: null
            enum: [a, null, 1.0]
            maximum: 9007199254740993
            maxLength: 9007199254740993
            required: []
            properties: {}
            patternProperties: {a: null}
            x-n: null
            unknown: {a: null}
          prefixEncoding: [null, {}, {encoding: {}}, {prefixEncoding: []}]
          itemEncoding: {contentType: a/b, headers: {}}
  examples:
    e: {dataValue: {a: null, b: 1.0, c: 9007199254740993, d: []}}
    f: {dataValue: false}
`
	for _, format := range []string{"yaml", "json"} {
		text := spec
		if format == "json" {
			// A parse of JSON text holds every number of an extension as a float64.
			text = strings.ReplaceAll(spec, "9007199254740993", "9")
		}
		source := parseText(t, text)
		between, err := New().ConvertParsed(*source, "3.2.1")
		require.NoError(t, err)
		down, err := New().ConvertParsed(*source, "3.1.0")
		require.NoError(t, err)
		up, err := New().ConvertParsed(*throughBytes(t, down, format), "3.2.1")
		require.NoError(t, err)
		assert.Equal(t, documentText(t, between.Document), documentText(t, up.Document), format)
	}
}
