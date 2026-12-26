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
		{"first in a list", "multipart/mixed", `encoding: {a: {contentType: "multipart/mixed, text/plain", encoding: {b: {headers: {X: {}}}}}}`,
			[]string{".encoding.a.encoding.b.headers.X"}},
		{"not a multipart", "multipart/mixed", `encoding: {a: {contentType: application/json, encoding: {b: {headers: {X: {}}}}}}`, nil},
		{"no contentType, whose default is no multipart", "multipart/mixed", `encoding: {a: {headers: {X: {}}, encoding: {b: {headers: {X: {}}}}}}`,
			[]string{".encoding.a.headers.X"}},
		{"a multipart in a form", "application/x-www-form-urlencoded",
			`encoding: {a: {contentType: multipart/mixed, headers: {X: {}}, encoding: {b: {headers: {X: {}}}}}}`,
			[]string{".encoding.a.encoding.b.headers.X"}},
		{"a comma in a quoted parameter", "multipart/mixed",
			`encoding: {a: {contentType: 'application/json; profile="x,multipart/mixed"', encoding: {b: {headers: {X: {}}}}}}`, nil},
		{"after a comma in a quoted parameter", "multipart/mixed",
			`encoding: {a: {contentType: 'application/json; profile="x,y", multipart/mixed', encoding: {b: {headers: {X: {}}}}}}`,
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

// In a form, an encoding that writes style, explode or allowReserved has its
// contentType ignored, and with it the encodings that apply to that media type. In
// any other multipart it is those three that are ignored.
func TestHeadersOfAnEncodingNestedInOneWithAStyle(t *testing.T) {
	const (
		x      = "{headers: {X: {}}}"
		nested = "contentType: multipart/mixed, headers: {X: {}}, encoding: {b: " + x + "}"
		own    = ".encoding.a.headers.X"
		held   = ".encoding.a.encoding.b.headers.X"
	)
	for _, tt := range []struct {
		name, mediaType, encoding string
		want                      []string
	}{
		{"none", "multipart/form-data", `encoding: {a: {` + nested + `}}`, []string{own, held}},
		{"style", "multipart/form-data", `encoding: {a: {style: form, ` + nested + `}}`, []string{own}},
		{"explode", "multipart/form-data", `encoding: {a: {explode: true, ` + nested + `}}`, []string{own}},
		{"explode: false", "multipart/form-data", `encoding: {a: {explode: false, ` + nested + `}}`, []string{own}},
		{"allowReserved", "multipart/form-data", `encoding: {a: {allowReserved: true, ` + nested + `}}`, []string{own}},
		{"allowReserved: false", "multipart/form-data", `encoding: {a: {allowReserved: false, ` + nested + `}}`, []string{own}},
		{"allowReserved: null", "multipart/form-data", `encoding: {a: {allowReserved: null, ` + nested + `}}`, []string{own, held}},
		{"urlencoded, allowReserved: false", "application/x-www-form-urlencoded", `encoding: {a: {allowReserved: false, ` + nested + `}}`, nil},
		{"multipart/mixed, allowReserved: false", "multipart/mixed", `encoding: {a: {allowReserved: false, ` + nested + `}}`, []string{own, held}},
		{"null is not a value", "multipart/form-data", `encoding: {a: {style: null, explode: null, ` + nested + `}}`, []string{own, held}},
		{"another case and a parameter", "Multipart/Form-Data; boundary=b", `encoding: {a: {style: form, ` + nested + `}}`, []string{own}},
		{"by position", "multipart/form-data",
			`itemEncoding: {style: form, contentType: multipart/mixed, itemEncoding: ` + x + `, prefixEncoding: [` + x + `]}`, nil},
		{"by position in multipart/mixed", "multipart/mixed",
			`itemEncoding: {style: form, contentType: multipart/mixed, itemEncoding: ` + x + `, prefixEncoding: [` + x + `]}`,
			[]string{".itemEncoding.itemEncoding.headers.X", ".itemEncoding.prefixEncoding[0].headers.X"}},
		{"urlencoded", "application/x-www-form-urlencoded", `encoding: {a: {style: form, ` + nested + `}}`, nil},
		{"urlencoded without", "application/x-www-form-urlencoded", `encoding: {a: {` + nested + `}}`, []string{held}},
		{"multipart/mixed", "multipart/mixed", `encoding: {a: {style: form, explode: true, allowReserved: true, ` + nested + `}}`, []string{own, held}},
		{"multipart/*", "multipart/*", `encoding: {a: {style: form, ` + nested + `}}`, []string{own, held}},

		// What is around the inner encoding is the contentType of the outer one.
		{"in a form in a multipart", "multipart/mixed",
			`encoding: {o: {contentType: multipart/form-data, encoding: {a: {style: form, ` + nested + `}}}}`, []string{".encoding.o" + own}},
		{"in a multipart in a form", "multipart/form-data",
			`encoding: {o: {contentType: multipart/mixed, encoding: {a: {style: form, ` + nested + `}}}}`, []string{".encoding.o" + own, ".encoding.o" + held}},
		{"in a form or a multipart", "multipart/mixed",
			`encoding: {o: {contentType: "multipart/mixed, multipart/form-data", encoding: {a: {style: form, ` + nested + `}}}}`,
			[]string{".encoding.o" + own, ".encoding.o" + held}},
		{"by position in a form in a multipart", "multipart/mixed",
			`itemEncoding: {contentType: multipart/form-data, itemEncoding: {style: form, contentType: multipart/mixed, headers: {X: {}}, itemEncoding: ` + x + `}}`,
			[]string{".itemEncoding.itemEncoding.headers.X"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := map[string]string{}
			for _, path := range tt.want {
				want["paths./a.post.requestBody.content."+tt.mediaType+path] = "Header must have either a schema or content"
			}
			assert.Equal(t, want, errorsAt(t, `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a: {post: {summary: s, responses: {"200": {description: ok}}, requestBody: {content: {"`+tt.mediaType+`": {`+tt.encoding+`}}}}}
`))
		})
	}
}

// Both formats say whether allowReserved was written.
func TestHeadersOfAnEncodingNestedInOneWithAllowReservedFalse(t *testing.T) {
	const (
		asJSON = `{"openapi": "3.2.0", "info": {"title": "T", "version": "1"}, "paths": {"/a": {"post": {
  "summary": "s", "responses": {"200": {"description": "ok"}},
  "requestBody": {"content": {"multipart/form-data": {
    "schema": {"type": "object", "properties": {"a": {"type": "object"}}},
    "encoding": {"a": {%s"contentType": "multipart/mixed", "encoding": {"b": {"headers": {"X": {}}}}}}}}}}}}}`
		asYAML = `openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /a:
    post:
      summary: s
      requestBody:
        content:
          multipart/form-data:
            schema: {type: object, properties: {a: {type: object}}}
            encoding:
              a: {%s"contentType": multipart/mixed, encoding: {b: {headers: {X: {}}}}}
      responses: {"200": {description: ok}}
`
		held = "paths./a.post.requestBody.content.multipart/form-data.encoding.a.encoding.b.headers.X"
	)
	for ext, spec := range map[string]string{".json": asJSON, ".yaml": asYAML} {
		for written, want := range map[string][]string{
			"":                         {held},
			`"allowReserved": null, `:  {held},
			`"allowReserved": false, `: nil,
			`"allowReserved": true, `:  nil,
		} {
			t.Run(ext+" "+written, func(t *testing.T) {
				var got []string
				for _, e := range validateSpecFile(t, ext, fmt.Sprintf(spec, written)).Errors {
					got = append(got, e.Path)
				}
				assert.Equal(t, want, got)
			})
		}
	}
}

// A value of the wrong type is written all the same. The parser reports it, and
// nothing is said about the headers of the nested encoding.
func TestHeadersOfAnEncodingNestedInOneWithAStyleOfTheWrongType(t *testing.T) {
	for _, field := range []string{"style: 5", `explode: "no"`, `allowReserved: "no"`} {
		result := validateSpec(t, `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a: {post: {summary: s, responses: {"200": {description: ok}}, requestBody: {content: {multipart/form-data: {
    encoding: {a: {`+field+`, contentType: multipart/mixed, encoding: {b: {headers: {X: {}}}}}}}}}}}
`)
		require.Len(t, result.Errors, 1, "%s: %v", field, issueLines(result.Errors))
		assert.Contains(t, result.Errors[0].Message, "invalid type at", field)
	}
}

// An encoding in a form and in another multipart is held to the rules of the
// second, where its contentType counts, whichever the walk reaches first.
func TestSharedEncodingInAFormAndInAMultipart(t *testing.T) {
	for _, order := range [][2]string{{"multipart/form-data", "multipart/mixed"}, {"multipart/mixed", "multipart/form-data"}} {
		shared := &parser.Encoding{
			Style: "form", ContentType: "multipart/mixed",
			Encoding: map[string]*parser.Encoding{"x": {Headers: map[string]*parser.Header{"X": {}}}},
		}
		v, result := New(), &ValidationResult{}
		v.oasVersion = parser.OASVersion320
		v.validateMediaTypeSchemas(&parser.MediaType{Encoding: map[string]*parser.Encoding{"p": {
			ContentType: "multipart/mixed",
			Encoding: map[string]*parser.Encoding{
				"a": {ContentType: order[0], Encoding: map[string]*parser.Encoding{"s": shared}},
				"b": {ContentType: order[1], Encoding: map[string]*parser.Encoding{"s": shared}},
			},
		}}}, "M", encodingApplies, result)
		assert.Len(t, result.Errors, 1, "%v: %v", order, issueLines(result.Errors))
	}
}

// An encoding that two media types share is reported once: its own headers at the
// first place they count, and what it nests at the first place that applies.
func TestSharedEncodingWithHeadersIsReportedOnce(t *testing.T) {
	const form, formData, mixed = "application/x-www-form-urlencoded", "multipart/form-data", "multipart/mixed"
	orders := [][2]string{{formData, mixed}, {mixed, formData}, {form, mixed}, {mixed, form}, {form, formData}, {formData, form}}
	for _, style := range []string{"", "form"} {
		for _, order := range orders {
			shared := &parser.Encoding{
				Style: style, ContentType: "multipart/mixed",
				Headers:  map[string]*parser.Header{"X": {}},
				Encoding: map[string]*parser.Encoding{"x": {Headers: map[string]*parser.Header{"Y": {}}}},
			}
			v, result := New(), &ValidationResult{}
			v.oasVersion = parser.OASVersion320
			v.validateMediaTypeSchemas(&parser.MediaType{Encoding: map[string]*parser.Encoding{"p": {
				ContentType: "multipart/mixed",
				Encoding: map[string]*parser.Encoding{
					"a": {ContentType: order[0], Encoding: map[string]*parser.Encoding{"s": shared}},
					"b": {ContentType: order[1], Encoding: map[string]*parser.Encoding{"s": shared}},
				},
			}}}, "M", encodingApplies, result)
			var own, held int
			for _, issue := range result.Errors {
				switch {
				case strings.HasSuffix(issue.Path, ".encoding.s.headers.X"):
					own++
				case strings.HasSuffix(issue.Path, ".encoding.s.encoding.x.headers.Y"):
					held++
				}
			}
			// With a style, what the encoding nests applies under multipart/mixed alone.
			wantHeld := 1
			if style != "" && order[0] != mixed && order[1] != mixed {
				wantHeld = 0
			}
			assert.Equal(t, 1, own, "style %q, %v: %v", style, order, issueLines(result.Errors))
			assert.Equal(t, wantHeld, held, "style %q, %v: %v", style, order, issueLines(result.Errors))
			assert.Len(t, result.Errors, 1+wantHeld, "style %q, %v: %v", style, order, issueLines(result.Errors))
		}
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
