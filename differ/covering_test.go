package differ

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// coveringDoc holds one operation, in paths or webhooks, with the given responses and
// request body content.
func coveringDoc(root, responses, content string) string {
	return `
openapi: 3.2.0
info: {title: T, version: "1"}
` + root + `:
  /a:
    post:
      requestBody: {content: ` + content + `}
      responses: ` + responses + `
components:
  schemas:
    Error: {type: object}
  headers:
    H: {required: true, schema: {type: string}}
  mediaTypes:
    M: {schema: {type: string}}
  responses:
    Error: {description: ok, content: {a/b: {schema: {$ref: "#/components/schemas/Error"}}}}
    Alias: {$ref: "#/components/responses/Error"}
    Text: {description: ok, content: {a/b: {schema: {type: string}}}}
`
}

// What a client can get for a status code that a document stops listing is what its
// range or default says from then on, and the reverse for one it starts to list.
func TestDiffResponseCodeTakenOver(t *testing.T) {
	const info, warning, breaks = "info", "warning", "error"
	const text, object, anything = `{description: a, content: {a/b: {schema: {type: string}}}}`, `{description: b, content: {a/b: {schema: {type: object}}}}`, `{description: c, content: {a/b: {}}}`
	for _, tt := range []struct {
		name, code, listed, cover string
		// The entry named cover stands in both documents, and the code in one.
		coverKey                     string
		removed, added               string
		webhookRemoved, webhookAdded string
	}{
		{"nothing covers it", "404", text, object, `"5XX"`, warning, warning, breaks, warning},
		{"default alike but for the description", "404", text, strings.Replace(text, "a,", "z,", 1), "default", warning, warning, breaks, warning},
		{"default of another type", "404", text, object, "default", breaks, breaks, breaks, breaks},
		{"its range of another type", "404", text, object, `"4XX"`, breaks, breaks, breaks, breaks},
		{"a range under default", `4XX`, text, object, "default", breaks, breaks, breaks, breaks},
		{"a success code", "201", text, object, "default", breaks, breaks, breaks, breaks},
		{"a success code alike", "201", text, text, "default", breaks, info, breaks, info},
		{"default asks nothing", "404", text, anything, "default", breaks, warning, breaks, breaks},
		{"the code asks nothing", "404", anything, text, "default", warning, breaks, breaks, warning},
		{"default without a body", "404", text, `{description: d}`, "default", breaks, warning, breaks, warning},
		{"the code without a body", "404", `{description: d}`, text, "default", warning, breaks, breaks, breaks},
		{"default blank", "404", text, ``, `"4XX"`, breaks, warning, breaks, warning},
		{"one component", "404", `{$ref: "#/components/responses/Error"}`, `{$ref: "#/components/responses/Error"}`, "default", warning, warning, breaks, warning},
		{"one component through another name", "404", `{$ref: "#/components/responses/Alias"}`, `{$ref: "#/components/responses/Error"}`, "default", warning, warning, breaks, warning},
		{"another component", "404", `{$ref: "#/components/responses/Text"}`, `{$ref: "#/components/responses/Error"}`, "default", breaks, breaks, breaks, breaks},
		{"a component alike in place", "404", `{$ref: "#/components/responses/Text"}`, text, "default", warning, warning, breaks, warning},
		{"a component that is not there", "404", `{$ref: "#/components/responses/Gone"}`, text, "default", breaks, breaks, breaks, breaks},
		{"one place in another document", "404", `{$ref: "o.yaml#/r"}`, `{$ref: "o.yaml#/r"}`, "default", warning, warning, breaks, warning},

		{"nothing covers it, and it requires a header", "404", `{description: d, headers: {H: {required: true}}}`, object, `"5XX"`, warning, warning, breaks, warning},
		{"a required header both have", "404", `{description: d, headers: {H: {required: true}}}`, `{description: d, headers: {H: {required: true}}}`, "default", warning, warning, breaks, warning},
		{"a required header the code has", "404", `{description: d, headers: {H: {required: true}}}`, `{description: d}`, "default", breaks, warning, breaks, breaks},
		{"a required header default has", "404", `{description: d}`, `{description: d, headers: {H: {$ref: "#/components/headers/H"}}}`, "default", warning, breaks, breaks, breaks},
		{"an optional header the code has", "404", `{description: d, headers: {H: {schema: {type: string}}}}`, `{description: d}`, "default", breaks, warning, breaks, warning},
		{"a Content-Type header the code has", "404", `{description: d, headers: {Content-Type: {schema: {type: string}}}}`, `{description: d}`, "default", warning, warning, breaks, warning},
		{"a required Content-Type header the code has", "404", `{description: d, headers: {Content-Type: {required: true}}}`, `{description: d}`, "default", warning, warning, breaks, warning},
		{"a Content-Type header of another schema", "404", `{description: d, headers: {Content-Type: {schema: {type: string}}}}`, `{description: d, headers: {content-type: {schema: {type: integer}}}}`, "default", warning, warning, breaks, warning},
		{"a header required by the code alone", "404", `{description: d, headers: {h: {required: true}}}`, `{description: d, headers: {H: {}}}`, "default", breaks, warning, breaks, breaks},
		{"a header of another schema", "404", `{description: d, headers: {H: {schema: {type: string}}}}`, `{description: d, headers: {H: {schema: {type: integer}}}}`, "default", breaks, breaks, breaks, breaks},
		{"a header of other content", "404", `{description: d, headers: {H: {content: {a/b: {schema: {type: string}}}}}}`, `{description: d, headers: {H: {content: {a/b: {schema: {type: integer}}}}}}`, "default", breaks, breaks, breaks, breaks},
		{"a header with a schema for content", "404", `{description: d, headers: {H: {content: {a/b: {}}}}}`, `{description: d, headers: {H: {schema: {type: integer}}}}`, "default", breaks, breaks, breaks, breaks},

		{"another media type", "404", text, `{description: d, content: {c/d: {schema: {type: string}}}}`, "default", breaks, breaks, breaks, breaks},
		{"a media type in another case", "404", text, `{description: d, content: {A/B: {schema: {type: string}}}}`, "default", warning, warning, breaks, warning},
		{"a media type by reference", "404", text, `{description: d, content: {a/b: {$ref: "#/components/mediaTypes/M"}}}`, "default", warning, warning, breaks, warning},
		{"a media type by a reference not followed", "404", text, `{description: d, content: {a/b: {$ref: "o.yaml#/m"}}}`, "default", breaks, breaks, breaks, breaks},
		{"another itemSchema", "404", `{description: d, content: {a/b: {itemSchema: {type: string}}}}`, `{description: d, content: {a/b: {itemSchema: {type: integer}}}}`, "default", breaks, breaks, breaks, breaks},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for root, want := range map[string][2]string{"paths": {tt.removed, tt.added}, "webhooks": {tt.webhookRemoved, tt.webhookAdded}} {
				with := coveringDoc(root, `{`+tt.coverKey+`: `+tt.cover+`, "`+tt.code+`": `+tt.listed+`}`, `{}`)
				without := coveringDoc(root, `{`+tt.coverKey+`: `+tt.cover+`}`, `{}`)
				at := " document." + root + "./a.post.responses[" + tt.code + "]"
				assert.Equal(t, []string{want[0] + " removed" + at}, gradedSummaries(diffCaseSpecs(t, with, without)), root)
				assert.Equal(t, []string{want[1] + " added" + at}, gradedSummaries(diffCaseSpecs(t, without, with)), root)
			}
		})
	}
}

// The range is the nearer of two entries that cover a code.
func TestDiffResponseCodeRangeBeforeDefault(t *testing.T) {
	doc := func(rest string) string {
		return coveringDoc("paths", `{"4XX": {description: r, content: {a/b: {schema: {type: string}}}}, default: {description: d}`+rest+`}`, `{}`)
	}
	with := doc(`, "404": {description: l, content: {a/b: {schema: {type: string}}}}`)
	assert.Equal(t, []string{"warning added document.paths./a.post.responses[404]"}, gradedSummaries(diffCaseSpecs(t, doc(""), with)))
	assert.Equal(t, []string{"warning removed document.paths./a.post.responses[404]"}, gradedSummaries(diffCaseSpecs(t, with, doc(""))))
}

func TestDiffResponseCodeTakenOverMessages(t *testing.T) {
	const codes = `{default: {description: d, content: {a/b: {schema: {type: string}}}}`
	without, with := coveringDoc("paths", codes+`}`, `{}`), coveringDoc("paths", codes+`, "404": {description: l, content: {a/b: {schema: {type: integer}}}}}`, `{}`)
	alike := coveringDoc("paths", codes+`, "404": {description: l, content: {a/b: {schema: {type: string}}}}}`, `{}`)
	message := func(source, target string) string {
		result := diffCaseSpecs(t, source, target)
		require.Len(t, result.Changes, 1)
		return result.Changes[0].Message
	}
	assert.Equal(t, `response code 404 removed; "default" covers it now, and may say something else of it`, message(with, without))
	assert.Equal(t, `response code 404 added; "default" covered it before, and may have said something else of it`, message(without, with))
	assert.Equal(t, `response code 404 removed`, message(alike, without))
	assert.Equal(t, `response code 404 added`, message(without, alike))

	// A header OAS 3 says is ignored makes no difference between the two.
	plain := coveringDoc("paths", `{default: {description: d}}`, `{}`)
	ignored := coveringDoc("paths", `{default: {description: d}, "404": {description: l, headers: {Content-Type: {required: true}}}}`, `{}`)
	assert.Equal(t, `response code 404 added`, message(plain, ignored))
	assert.Equal(t, `response code 404 removed`, message(ignored, plain))
}

// A component is graded where it is declared, whatever name led to it.
func TestDiffResponseCodeTakenOverByChangedComponent(t *testing.T) {
	source := coveringDoc("paths", `{default: {$ref: "#/components/responses/Error"}, "404": {$ref: "#/components/responses/Alias"}}`, `{}`)
	target := strings.Replace(coveringDoc("paths", `{default: {$ref: "#/components/responses/Error"}}`, `{}`), "Error: {type: object}", "Error: {type: string}", 1)
	target = strings.Replace(target, `a/b: {schema: {$ref: "#/components/schemas/Error"}}`, `a/b: {schema: {type: integer}}`, 1)
	assert.Contains(t, gradedSummaries(diffCaseSpecs(t, source, target)), "warning removed document.paths./a.post.responses[404]")
}

// A document built in Go can hold a range without a response, which says nothing of
// its codes and covers them all the same.
func TestDiffResponseCodeTakenOverByNil(t *testing.T) {
	d := New()
	d.Mode, d.at = ModeBreaking, position{fixed: received}
	listed := &parser.Response{Content: map[string]*parser.MediaType{"a/b": {Schema: &parser.Schema{Type: "string"}}}}
	result := &DiffResult{}
	d.diffResponsesUnified(&parser.Responses{Codes: map[string]*parser.Response{"4XX": nil, "404": listed}},
		&parser.Responses{Codes: map[string]*parser.Response{"4XX": nil}}, docpath.RouteOf("r"), result)
	assert.Equal(t, []string{"error removed r[404]"}, gradedSummaries(result))
}

func TestDiffResponseCodeTakenOverOAS2(t *testing.T) {
	doc := func(rest string) string {
		return `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /a: {get: {responses: {default: {description: d, schema: {type: string}}` + rest + `}}}
`
	}
	for listed, want := range map[string]string{`{description: l, schema: {type: string}}`: "warning", `{description: l, schema: {type: integer}}`: "error",
		`{description: l, schema: {type: string}, headers: {H: {type: string}}}`: "error",
		// OAS 2.0 does not say that a Content-Type header is ignored.
		`{description: l, schema: {type: string}, headers: {Content-Type: {type: string}}}`: "error"} {
		assert.Equal(t, []string{want + " removed document.paths./a.get.responses[404]"}, gradedSummaries(diffCaseSpecs(t, doc(`, "404": `+listed), doc(""))))
	}
	header := func(kind string) string {
		return strings.ReplaceAll(doc(""), "d,", "d, headers: {H: {type: "+kind+"}},")
	}
	listed := strings.Replace(header("integer"), "}}}\n", `, "404": {description: l, schema: {type: string}, headers: {H: {type: number}}}}}}`+"\n", 1)
	assert.Equal(t, []string{"warning removed document.paths./a.get.responses[404]"}, gradedSummaries(diffCaseSpecs(t, listed, header("integer"))))
	assert.Equal(t, []string{"error added document.paths./a.get.responses[404]"}, gradedSummaries(diffCaseSpecs(t, header("integer"), listed)))
}

// The most specific key of a content map applies, so a media type that is listed
// takes over from a range that covered it, and the range from one that is not listed
// any more.
func TestDiffMediaTypeTakenOver(t *testing.T) {
	const info, breaks = "info", "error"
	const text, object = `{schema: {type: string}}`, `{schema: {type: object}}`
	for _, tt := range []struct {
		name, key, listed, rest string
		// The grades in a request body, of a webhook too, and in a response.
		removed, added, webhookRemoved, webhookAdded string
		responseAdded, webhookResponseAdded          string
	}{
		{"nothing covers it", "a/b", text, `c/d: ` + object, breaks, info, info, breaks, info, info},
		{"another type's range", "a/b", text, `"c/*": ` + object, breaks, info, info, breaks, info, info},
		{"any range alike", "a/b", text, `"*/*": ` + text, breaks, info, info, breaks, info, info},
		{"any range", "a/b", text, `"*/*": ` + object, breaks, breaks, breaks, breaks, breaks, breaks},
		{"its range", "a/b", text, `"a/*": ` + object, breaks, breaks, breaks, breaks, breaks, breaks},
		{"its range in another case", "a/b", text, `"A/*": ` + object, breaks, breaks, breaks, breaks, breaks, breaks},
		{"its range alike under any range", "a/b", text, `"a/*": ` + text + `, "*/*": ` + object, breaks, info, info, breaks, info, info},
		{"a range under any range", `a/*`, text, `"*/*": ` + object, breaks, breaks, breaks, breaks, breaks, breaks},
		{"the same without a parameter", `a/b; v=1`, text, `a/b: ` + object, breaks, breaks, breaks, breaks, breaks, breaks},
		{"the same with another parameter", `a/b; v=1`, text, `"a/b; v=2": ` + object, breaks, info, info, breaks, info, info},
		{"a range that takes anything", "a/b", text, `"*/*": {}`, breaks, breaks, breaks, breaks, info, breaks},
		{"anything under a range", "a/b", `{}`, `"*/*": ` + text, breaks, info, info, breaks, breaks, info},
		{"one component", "a/b", `{$ref: "#/components/mediaTypes/M"}`, `"*/*": {$ref: "#/components/mediaTypes/M"}`, breaks, info, info, breaks, info, info},
	} {
		t.Run(tt.name, func(t *testing.T) {
			with, without := `{"`+tt.key+`": `+tt.listed+`, `+tt.rest+`}`, `{`+tt.rest+`}`
			for root, want := range map[string][3]string{"paths": {tt.removed, tt.added, tt.responseAdded}, "webhooks": {tt.webhookRemoved, tt.webhookAdded, tt.webhookResponseAdded}} {
				at := " document." + root + "./a.post.requestBody.content." + tt.key
				const plain = `{"200": {description: ok}}`
				assert.Equal(t, []string{want[0] + " removed" + at}, gradedSummaries(diffCaseSpecs(t, coveringDoc(root, plain, with), coveringDoc(root, plain, without))), root)
				assert.Equal(t, []string{want[1] + " added" + at}, gradedSummaries(diffCaseSpecs(t, coveringDoc(root, plain, without), coveringDoc(root, plain, with))), root)

				response := func(content string) string {
					return coveringDoc(root, `{"200": {description: ok, content: `+content+`}}`, `{}`)
				}
				at = " document." + root + "./a.post.responses[200].content." + tt.key
				assert.Equal(t, []string{want[2] + " added" + at}, gradedSummaries(diffCaseSpecs(t, response(without), response(with))), root)
				assert.Equal(t, []string{"error removed" + at}, gradedSummaries(diffCaseSpecs(t, response(with), response(without))), root)
			}
		})
	}
}

// Many headers and media types are asked, in any order.
func TestDiffResponseCodeTakenOverIsDeterministic(t *testing.T) {
	const listed = `headers: {A: {required: true}, B: {}, C: {schema: {type: string}}}, content: {a/a: {}, a/b: {schema: {type: string}}, a/c: {}}`
	const cover = `headers: {B: {}, C: {schema: {type: string}}, D: {}}, content: {a/a: {}, a/b: {schema: {type: integer}}, a/d: {}}`
	doc := func(rest string) parser.ParseResult {
		return parseCase(t, coveringDoc("paths", `{default: {description: d, `+cover+`}`+rest+`}`, `{a/b: {}}`))
	}
	source, target := doc(`, "404": {description: l, `+listed+`}`), doc("")
	d := New()
	d.Mode = ModeBreaking
	first, err := d.DiffParsed(source, target)
	require.NoError(t, err)
	require.True(t, first.HasBreakingChanges)
	for range 50 {
		again, err := d.DiffParsed(source, target)
		require.NoError(t, err)
		require.Equal(t, first.Changes, again.Changes)
	}
}

// Each document goes by its own version: a Content-Type header describes something
// in OAS 2.0 and nothing in OAS 3.
func TestHeadersReplacedAcrossVersions(t *testing.T) {
	contentType := map[string]*parser.Header{"Content-Type": {Required: true, Type: "string"}}
	d := New()
	d.Mode = ModeBreaking

	d.sourceVersion, d.targetVersion = parser.OASVersion20, parser.OASVersion303
	assert.Equal(t, unknown, d.headersReplaced(contentType, contentType), "the header of the 2.0 entry is lost")
	assert.Equal(t, unknown, d.headersReplaced(contentType, nil))
	assert.Zero(t, d.headersReplaced(nil, contentType))

	d.sourceVersion, d.targetVersion = parser.OASVersion303, parser.OASVersion20
	assert.Equal(t, narrowed, d.headersReplaced(contentType, contentType), "the header of the 2.0 entry is new and required")
	assert.Equal(t, narrowed, d.headersReplaced(nil, contentType))
	assert.Zero(t, d.headersReplaced(contentType, nil))
}
