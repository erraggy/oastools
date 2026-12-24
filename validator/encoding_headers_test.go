package validator

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// The headers of an Encoding Object SHALL be ignored unless the media type is a
// multipart, and before OAS 3.2 the encoding applies to a request body only.
func TestHeadersOfAnEncodingThatDoesNotApply(t *testing.T) {
	const encoded = `{schema: {type: object, properties: {p: {type: string}}}, encoding: {p: {headers: {X: {description: d}, Y: {schema: {type: strang}}}}}}`
	for _, place := range []struct {
		name, path, spec string
		requestBody      bool
	}{
		{"request body", "paths./a.post.requestBody", `
paths:
  /a: {post: {summary: s, responses: {"200": {description: ok}}, requestBody: {content: {%s: %s}}}}
`, true},
		{"components.requestBodies", "components.requestBodies.B", `
paths: {}
components: {requestBodies: {B: {content: {%s: %s}}}}
`, true},
		{"callback request body", "paths./a.get.callbacks.c.https://h.post.requestBody", `
paths:
  /a: {get: {summary: s, responses: {"200": {description: ok}}, callbacks: {c: {https://h: {post: {summary: s, responses: {"200": {description: ok}}, requestBody: {content: {%s: %s}}}}}}}}
`, true},
		{"response", "paths./a.get.responses.200", `
paths:
  /a: {get: {summary: s, responses: {"200": {description: ok, content: {%s: %s}}}}}
`, false},
		{"components.responses", "components.responses.R", `
paths: {}
components: {responses: {R: {description: ok, content: {%s: %s}}}}
`, false},
		{"parameter", "components.parameters.P", `
paths: {}
components: {parameters: {P: {name: p, in: query, content: {%s: %s}}}}
`, false},
		{"header", "components.headers.H", `
paths: {}
components: {headers: {H: {content: {%s: %s}}}}
`, false},
	} {
		for mediaType, multipart := range map[string]bool{
			"multipart/form-data":               true,
			"multipart/mixed":                   true,
			"Multipart/Mixed; boundary=b":       true,
			"multipart/*":                       true,
			"application/x-www-form-urlencoded": false,
			"application/json":                  false,
			"text/multipart":                    false,
			"*/*":                               false,
		} {
			for _, version := range oas3Versions {
				t.Run(place.name+"/"+mediaType+"/"+version, func(t *testing.T) {
					want := map[string]string{}
					if multipart && (place.requestBody || version >= "3.2") {
						headers := place.path + ".content." + mediaType + ".encoding.p.headers."
						want[headers+"X"] = "Header must have either a schema or content"
						want[headers+"Y.schema.type"] = notJSONType
						if version == "3.0.3" {
							want[headers+"Y.schema.type"] = notOAS30
						}
					}
					assert.Equal(t, want, errorsAt(t, "openapi: "+version+"\ninfo: {title: t, version: \"1\"}"+
						fmt.Sprintf(place.spec, `"`+mediaType+`"`, encoded)))
				})
			}
		}
	}
}

// Under components.mediaTypes nothing says which media type an object describes,
// so its encoding is taken to apply.
func TestHeadersOfAnEncodingInAComponentMediaType(t *testing.T) {
	assert.Equal(t, map[string]string{
		"components.mediaTypes.M.encoding.p.headers.X":        "Header must have either a schema or content",
		"components.mediaTypes.N.itemEncoding.headers.X":      "Header must have either a schema or content",
		"components.mediaTypes.N.prefixEncoding[0].headers.X": "Header must have either a schema or content",
	}, errorsAt(t, `openapi: 3.2.0
info: {title: t, version: "1"}
paths: {}
components:
  mediaTypes:
    M: {encoding: {p: {headers: {X: {}}}}}
    N: {itemEncoding: {headers: {X: {}}}, prefixEncoding: [{headers: {X: {}}}]}
`))
}

// The media type that decides for a nested encoding is the contentType of the
// encoding around it.
func TestHeadersOfANestedEncoding(t *testing.T) {
	const neither = "Header must have either a schema or content"
	for _, tt := range []struct {
		name, mediaType, encoding string
		want                      []string
	}{
		{"multipart", "multipart/mixed", `encoding: {a: {contentType: Multipart/mixed, encoding: {b: {headers: {X: {}}}}}}`,
			[]string{".encoding.a.encoding.b.headers.X"}},
		{"by position", "multipart/mixed", `itemEncoding: {contentType: multipart/mixed, prefixEncoding: [{headers: {X: {}}}], itemEncoding: {headers: {X: {}}}}`,
			[]string{".itemEncoding.itemEncoding.headers.X", ".itemEncoding.prefixEncoding[0].headers.X"}},
		{"in a list", "multipart/mixed", `encoding: {a: {contentType: "text/plain, multipart/mixed", encoding: {b: {headers: {X: {}}}}}}`,
			[]string{".encoding.a.encoding.b.headers.X"}},
		{"not a multipart", "multipart/mixed", `encoding: {a: {contentType: application/json, encoding: {b: {headers: {X: {}}}}}}`, nil},
		{"no contentType, whose default is no multipart", "multipart/mixed", `encoding: {a: {headers: {X: {}}, encoding: {b: {headers: {X: {}}}}}}`,
			[]string{".encoding.a.headers.X"}},
		{"a multipart in a form", "application/x-www-form-urlencoded",
			`encoding: {a: {contentType: multipart/mixed, headers: {X: {}}, encoding: {b: {headers: {X: {}}}}}}`,
			[]string{".encoding.a.encoding.b.headers.X"}},
		{"by position in a form", "application/x-www-form-urlencoded",
			`itemEncoding: {contentType: multipart/mixed, encoding: {b: {headers: {X: {}}}}}`, nil},
		{"in an encoding that does not apply", "application/json",
			`encoding: {a: {contentType: multipart/mixed, encoding: {b: {headers: {X: {}}}}}}`, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := map[string]string{}
			for _, path := range tt.want {
				want["paths./a.get.responses.200.content."+tt.mediaType+path] = neither
			}
			assert.Equal(t, want, errorsAt(t, `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a: {get: {summary: s, responses: {"200": {content: {`+tt.mediaType+`: {`+tt.encoding+`}}}}}}
`))
		})
	}
}

// Before OAS 3.2 an encoding does not nest and is not given by position. Writing
// one is an error, and what it holds gets none.
func TestHeadersOfAnEncodingFieldTheVersionLacks(t *testing.T) {
	const body = "paths./a.post.requestBody.content.multipart/mixed"
	found := errorsAt(t, `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      summary: s
      requestBody:
        content:
          multipart/mixed:
            encoding: {a: {contentType: multipart/mixed, headers: {X: {}}, encoding: {b: {headers: {X: {}}}}}}
            itemEncoding: {headers: {X: {}}}
`)
	assert.Equal(t, []string{body + ".encoding.a.encoding", body + ".encoding.a.headers.X", body + ".itemEncoding"}, maputil.SortedKeys(found))
}

// The rules for a header's name and the older ones for its schema read an
// encoding that does not apply.
func TestOlderRulesReadAnEncodingThatDoesNotApply(t *testing.T) {
	result := validateSpec(t, `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      summary: s
      responses:
        "200":
          description: ok
          content:
            application/json:
              encoding:
                p: {headers: {Content-Type: {}, "bad name": {}, X: {schema: {type: integer, enum: [a]}}}}
`)
	const headers = "paths./a.get.responses.200.content.application/json.encoding.p.headers."
	require.Len(t, result.Errors, 1)
	assert.Equal(t, headers+"bad name", result.Errors[0].Path)
	assert.Contains(t, result.Errors[0].Message, "is not a valid HTTP field name")
	require.Len(t, result.Warnings, 2)
	assert.True(t, strings.HasPrefix(result.Warnings[0].Message, `Header "Content-Type" SHALL be ignored`))
	assert.Equal(t, headers+"X.schema.enum[0]", result.Warnings[1].Path)
}

// An encoding that stands where it does not apply and where it does is held to the
// rules where it does, whichever the walk reaches first.
func TestSharedEncodingIsCheckedWhereItApplies(t *testing.T) {
	for range 50 {
		shared := &parser.Encoding{Headers: map[string]*parser.Header{"X": {}}}
		shared.Encoding = map[string]*parser.Encoding{"loop": shared}
		v, result := New(), &ValidationResult{}
		v.oasVersion = parser.OASVersion320
		v.validateMediaTypeSchemas(&parser.MediaType{Encoding: map[string]*parser.Encoding{"p": {
			ContentType: "multipart/mixed",
			Encoding: map[string]*parser.Encoding{
				"a": {ContentType: "text/plain", Encoding: map[string]*parser.Encoding{"x": shared}},
				"b": shared,
				"c": shared,
			},
		}}}, "M", encodingApplies, result)
		require.Equal(t, []string{"M.encoding.p.encoding.b.headers.X: Header must have either a schema or content"}, issueLines(result.Errors))
	}
}
