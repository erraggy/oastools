package httpvalidator

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// limitSpec is a document whose every part of a message can be wrong many
// times over.
const limitSpec = `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /items/{id}:
    post:
      parameters:
        - {name: id, in: path, required: true, schema: {type: integer}}
        - {name: q, in: query, schema: {type: array, items: {type: integer}}}
        - {name: e1, in: query, schema: {type: string}}
        - {name: e2, in: query, schema: {type: string}}
        - {name: e3, in: query, schema: {type: string}}
      requestBody: {required: true, content: {application/json: {schema: {$ref: "#/components/schemas/Items"}}}}
      responses:
        "200":
          description: ok
          headers: {X-A: {schema: {type: integer}}}
          content: {application/json: {schema: {$ref: "#/components/schemas/Items"}}}
components:
  schemas:
    Items:
      type: array
      items:
        type: object
        required: [name, z]
        additionalProperties: false
        properties:
          name: {type: string, minLength: 3, format: email}
          tags: {type: array, items: {allOf: [{enum: [a, b]}, {anyOf: [{type: integer}, {pattern: "^x"}]}, {oneOf: [{type: integer}, {type: boolean}]}]}}
`

func limitValidator(t *testing.T, maxIssues, maxIssueBytes int) *Validator {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(limitSpec)), parser.WithResolveRefs(true))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	v.StrictMode, v.MaxIssues, v.MaxIssueBytes = true, maxIssues, maxIssueBytes
	return v
}

func limitBody() string {
	return arrayOf(`{"name": "a", "extra": 1, "more": 2, "tags": ["c", "d", true]}, {"tags": ["x"], "z": 1}`, 900)
}

func limitRequest() *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/items/x?q=a&q=1&q=b&u=1&w=1&e1=&e2=&e3=", strings.NewReader(limitBody()))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Unknown", "1")
	req.Header.Set("X-Another", "1")
	return req
}

// limited is what any of the entry points returns.
type limited struct {
	errors, warnings               []ValidationError
	omittedErrors, omittedWarnings int
}

// limitedRuns validates one wrong message through each entry point.
func limitedRuns(t *testing.T) map[string]func(maxIssues, maxIssueBytes int) limited {
	response := func(result *ResponseValidationResult, err error) limited {
		require.NoError(t, err)
		require.False(t, result.Valid)
		return limited{result.Errors, result.Warnings, result.OmittedErrors, result.OmittedWarnings}
	}
	request := func(result *RequestValidationResult, err error) limited {
		require.NoError(t, err)
		require.False(t, result.Valid)
		return limited{result.Errors, result.Warnings, result.OmittedErrors, result.OmittedWarnings}
	}
	headers := http.Header{"Content-Type": {"application/json"}, "X-A": {"x"}}
	opts := func(maxIssues, maxIssueBytes int) []Option {
		return []Option{WithParsed(limitValidator(t, 0, 0).parsed), WithStrictMode(true), WithMaxIssues(maxIssues), WithMaxIssueBytes(maxIssueBytes)}
	}
	httpResponse := func() *http.Response {
		recorder := httptest.NewRecorder()
		for name, values := range headers {
			recorder.Header()[name] = values
		}
		_, err := recorder.WriteString(limitBody())
		require.NoError(t, err)
		return recorder.Result()
	}
	return map[string]func(int, int) limited{
		"ValidateRequest": func(n, size int) limited { return request(limitValidator(t, n, size).ValidateRequest(limitRequest())) },
		"ValidateRequestWithOptions": func(n, size int) limited {
			return request(ValidateRequestWithOptions(limitRequest(), opts(n, size)...))
		},
		"ValidateRequestWithOptions, a part skipped": func(n, size int) limited {
			return request(ValidateRequestWithOptions(limitRequest(), append(opts(n, size), WithSkipCookieValidation(true))...))
		},
		"ValidateResponse": func(n, size int) limited {
			return response(limitValidator(t, n, size).ValidateResponse(limitRequest(), httpResponse()))
		},
		"ValidateResponseWithOptions": func(n, size int) limited {
			return response(ValidateResponseWithOptions(limitRequest(), httpResponse(), opts(n, size)...))
		},
		"ValidateResponseData": func(n, size int) limited {
			return response(limitValidator(t, n, size).ValidateResponseData(limitRequest(), 200, headers, []byte(limitBody())))
		},
		"ValidateResponseDataWithOptions": func(n, size int) limited {
			return response(ValidateResponseDataWithOptions(limitRequest(), 200, headers, []byte(limitBody()), opts(n, size)...))
		},
		"SchemaValidator": func(n, size int) limited {
			doc, ok := limitValidator(t, 0, 0).parsed.OAS3Document()
			require.True(t, ok)
			var data any
			require.NoError(t, json.Unmarshal([]byte(limitBody()), &data))
			sv := NewSchemaValidator()
			sv.MaxIssues, sv.MaxIssueBytes = n, size
			errors, omitted := sv.ValidateCounted(data, doc.Components.Schemas["Items"], "body")
			require.Equal(t, errors, sv.Validate(data, doc.Components.Schemas["Items"], "body"))
			return limited{errors: errors, omittedErrors: omitted}
		},
	}
}

func TestALimitKeepsTheFirstIssuesAndCountsTheRest(t *testing.T) {
	for name, run := range limitedRuns(t) {
		t.Run(name, func(t *testing.T) {
			all := run(-1, -1)
			require.Greater(t, len(all.errors), 60)
			require.Zero(t, all.omittedErrors)
			require.Zero(t, all.omittedWarnings)
			if strings.HasPrefix(name, "ValidateRequest") {
				require.Len(t, all.warnings, 3)
			}
			require.Equal(t, all, run(0, 0), "a message with few errors is under the default limits")

			for _, limit := range []int{1, 2, 7, 40, len(all.errors) - 1, len(all.errors), len(all.errors) + 1} {
				// The walk ranges over maps, so each run finds the errors in another
				// order.
				for range 20 {
					got := run(limit, -1)
					kept, keptWarnings := min(limit, len(all.errors)), min(limit, len(all.warnings))
					require.Equal(t, all.errors[:kept], got.errors, "limit %d", limit)
					require.Equal(t, len(all.errors)-kept, got.omittedErrors, "limit %d", limit)
					require.Equal(t, all.warnings[:keptWarnings], got.warnings, "limit %d", limit)
					require.Equal(t, len(all.warnings)-keptWarnings, got.omittedWarnings, "limit %d", limit)
				}
			}

			// The error that reaches the size is the last one kept.
			budget := issueSize(all.errors[0]) + issueSize(all.errors[1]) + 1
			got := run(-1, budget)
			assert.Equal(t, all.errors[:3], got.errors)
			assert.Equal(t, len(all.errors)-3, got.omittedErrors)
			got = run(-1, budget-1)
			assert.Equal(t, all.errors[:2], got.errors)
		})
	}
}

func TestTheSizeOfAnIssueIsItsText(t *testing.T) {
	assert.Equal(t, issueOverhead, issueSize(ValidationError{}))
	assert.Equal(t, issueOverhead+5, issueSize(ValidationError{Path: "abc", Message: "de"}))
}

// TestTheDefaultLimits holds a caller that sets no limit to 10,000 errors and
// 16 MiB of text, by either way in.
func TestTheDefaultLimits(t *testing.T) {
	const maxErrors, maxBytes, more = 10_000, 16 << 20, 50
	v := costValidator(t, bodySpec("{type: array, items: {type: integer}}"))
	body := "[" + strings.Repeat(`"x",`, maxErrors+more-1) + `"x"]`

	result, err := v.ValidateRequest(jsonPost(body))
	require.NoError(t, err)
	assert.False(t, result.Valid)
	assert.Len(t, result.Errors, maxErrors)
	assert.Equal(t, more, result.OmittedErrors)

	data := make([]any, maxErrors+more)
	schema := &parser.Schema{Items: &parser.Schema{Type: "integer"}}
	errors, omitted := NewSchemaValidator().ValidateCounted(data, schema, "")
	assert.Len(t, errors, maxErrors)
	assert.Equal(t, more, omitted)

	// By size too: each path begins with 100 KB.
	data = data[:maxBytes/100_000+more]
	errors, omitted = NewSchemaValidator().ValidateCounted(data, schema, strings.Repeat("n", 100_000))
	assert.Len(t, errors, maxBytes/issueSize(errors[0])+1)
	assert.Equal(t, len(data), len(errors)+omitted)
}

// TestWhatAResultHoldsAtTheDefaultLimits covers a request that comes near both
// default limits at once: 10,000 errors, each at a path of about 1,600 bytes.
func TestWhatAResultHoldsAtTheDefaultLimits(t *testing.T) {
	name := strings.Repeat("n", 1_550)
	v := costValidator(t, bodySpec("{properties: {"+name+": {items: {type: integer}}}}"))
	req := jsonPost(`{"` + name + `":` + arrayOf(`"x"`, 100_000) + `}`)
	_, retained, held := costs(func() any {
		result, err := v.ValidateRequest(req)
		require.NoError(t, err)
		return result
	})
	result := held.(*RequestValidationResult)
	size := 0
	for _, issue := range result.Errors {
		size += issueSize(issue)
	}
	t.Logf("%.1f MB retained, %d errors listed, %.1f MB of text", float64(retained)/(1<<20), len(result.Errors), float64(size)/(1<<20))
	assert.Len(t, result.Errors, 10_000)
	assert.Greater(t, size, 15<<20)
	assert.Less(t, retained, uint64(24<<20))
}

// TestAResultLetsGoOfItsLimits keeps what a run needed out of its result, so two
// equal results compare as equal.
func TestAResultLetsGoOfItsLimits(t *testing.T) {
	result, err := limitValidator(t, 5, 0).ValidateRequest(limitRequest())
	require.NoError(t, err)
	assert.Zero(t, result.errs)
	assert.Zero(t, result.warns)
}

func TestAResultWithNothingOmittedSaysNothingOfIt(t *testing.T) {
	for _, result := range []any{newRequestResult(), newResponseResult()} {
		written, err := json.Marshal(result)
		require.NoError(t, err)
		assert.NotContains(t, string(written), "Omitted")
	}
}

// TestAnUnappliedKeywordIsCountedOnce covers a bound no number is read from,
// which several members of a composition reach at one path. It is one error at
// each path, listed or not.
func TestAnUnappliedKeywordIsCountedOnce(t *testing.T) {
	broken := &parser.Schema{ExclusiveMinimum: json.Number("x")}
	alsoFails := &parser.Schema{ExclusiveMinimum: json.Number("x"), Type: "number", MultipleOf: new(float64(7))}
	matches := &parser.Schema{Type: "number"}
	items := func(schemas ...*parser.Schema) []*parser.Schema {
		wrapped := make([]*parser.Schema, len(schemas))
		for i, schema := range schemas {
			wrapped[i] = &parser.Schema{Items: schema}
		}
		return wrapped
	}
	const count = 30
	data := make([]any, count)
	for i := range data {
		data[i] = float64(i*7 + 1)
	}

	for _, tt := range []struct {
		name   string
		schema *parser.Schema
		// each is how many errors every item has, and whole how many the array.
		each, whole int
	}{
		{"allOf", &parser.Schema{AllOf: items(broken, broken, alsoFails)}, 2, 1},
		{"anyOf", &parser.Schema{AnyOf: items(alsoFails, broken, broken)}, 1, 0},
		{"anyOf no member matches", &parser.Schema{AnyOf: items(alsoFails, alsoFails)}, 1, 1},
		{"anyOf a member settles it", &parser.Schema{AnyOf: items(alsoFails, broken, matches)}, 0, 0},
		{"oneOf", &parser.Schema{OneOf: items(broken, alsoFails)}, 1, 0},
		{"oneOf several match", &parser.Schema{OneOf: items(broken, broken, matches)}, 1, 1},
		{"anyOf in oneOf", &parser.Schema{OneOf: []*parser.Schema{{AnyOf: items(alsoFails, broken)}, {AnyOf: items(alsoFails)}}}, 1, 0},
		{"anyOf in anyOf that another member settles", &parser.Schema{AnyOf: []*parser.Schema{{AnyOf: items(broken, broken)}, items(matches)[0]}}, 0, 0},
		{"oneOf in anyOf that another member settles", &parser.Schema{AnyOf: []*parser.Schema{{OneOf: items(broken)}, items(matches)[0]}}, 0, 0},
		{"anyOf in anyOf in allOf", &parser.Schema{AllOf: []*parser.Schema{{AnyOf: []*parser.Schema{{AnyOf: items(alsoFails, broken)}}}}}, 1, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sv := NewSchemaValidator()
			sv.MaxIssues, sv.MaxIssueBytes = -1, -1
			all := sv.Validate(data, tt.schema, "body")
			require.Len(t, all, tt.each*count+tt.whole)
			for limit := 1; limit <= len(all)+1; limit++ {
				sv.MaxIssues = limit
				got, omitted := sv.ValidateCounted(data, tt.schema, "body")
				kept := min(limit, len(all))
				require.Equal(t, all[:kept], got, "limit %d", limit)
				require.Equal(t, len(all)-kept, omitted, "limit %d", limit)
			}
		})
	}
}

func TestAMessageQuotesALongTextInPart(t *testing.T) {
	long := strings.Repeat("a", 50_000)
	object := map[string]any{}
	for i := range 1000 {
		object[fmt.Sprintf("k%03d", i)] = long
	}
	sv := NewSchemaValidator()
	for _, tt := range []struct {
		name   string
		data   any
		schema *parser.Schema
		want   string
	}{
		{"enum of a string", long, &parser.Schema{Enum: []any{"b"}}, "value " + long[:128] + "... is not one of the allowed values"},
		{"enum of a list", []any{1.5, nil, long}, &parser.Schema{Enum: []any{"b"}}, "value [1.5 <nil> " + long[:117] + "... is not one of the allowed values"},
		{"enum of an object", object, &parser.Schema{Enum: []any{"b"}}, "value map[k000:" + long[:119] + "... is not one of the allowed values"},
		{"email", long, &parser.Schema{Format: "email"}, `"` + long[:128] + `..." is not a valid email address`},
		{"date", long, &parser.Schema{Format: "date"}, `"` + long[:128] + `..." is not a valid date (expected YYYY-MM-DD)`},
		{"pattern", "x", &parser.Schema{Pattern: long}, `string does not match pattern "` + long[:128] + `..."`},
		{"type", 1, &parser.Schema{Type: long}, "expected type " + long[:128] + "... but got integer"},
		{"types", 1, &parser.Schema{Type: []any{"null", long, long}}, "expected type null or " + long[:120] + "... but got integer"},
		{"required", map[string]any{}, &parser.Schema{Required: []string{long}}, `required property "` + long[:128] + `..." is missing`},
		{"additional", map[string]any{long: 1}, &parser.Schema{AdditionalProperties: false}, `additional property "` + long[:128] + `..." is not allowed`},
		{"exclusiveMinimum", 0, &parser.Schema{ExclusiveMinimum: json.Number("1" + strings.Repeat("0", 200))}, "value 0 must be greater than 1" + strings.Repeat("0", 127) + "..."},
		{"unread bound", 0, &parser.Schema{ExclusiveMaximum: json.Number(long)}, `exclusiveMaximum "` + long[:128] + `..." cannot be read as a number`},
		{"unread number", json.Number(long), &parser.Schema{Type: "number"}, `json.Number "` + long[:128] + `..." is not a JSON number`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := sv.Validate(tt.data, tt.schema, "body")
			require.Len(t, got, 1)
			assert.Equal(t, tt.want, got[0].Message)
		})
	}

	t.Run("invalid pattern", func(t *testing.T) {
		got := sv.Validate("x", &parser.Schema{Pattern: "[" + long}, "body")
		require.Len(t, got, 1)
		assert.Less(t, len(got[0].Message), 1000)
		assert.Contains(t, got[0].Message, "missing closing ]")
	})

	t.Run("names in a request", func(t *testing.T) {
		v := costValidator(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /items:
    get:
      parameters:
        - {name: `+long+`, in: query, schema: {type: string}}
        - {name: b`+long+`, in: query, required: true, schema: {type: string}}
        - {name: `+long+`, in: header, required: true, schema: {type: string}}
        - {name: `+long+`, in: cookie, required: true, schema: {type: string}}
      responses: {"200": {description: ok, headers: {`+long+`: {required: true, schema: {type: string}}}}}
`)
		v.StrictMode = true
		req := httptest.NewRequest(http.MethodGet, "/items?"+long+"=&c"+long, nil)
		req.Header.Set("B"+long, "")
		req.AddCookie(&http.Cookie{Name: "b" + long, Value: "x"})
		result, err := ValidateRequestWithOptions(req, WithParsed(v.parsed), WithStrictMode(true), WithSkipBodyValidation(true))
		require.NoError(t, err)
		require.Equal(t, 6, len(result.Errors))
		require.Equal(t, 1, len(result.Warnings))
		response, err := v.ValidateResponseData(req, 200, nil, nil)
		require.NoError(t, err)
		require.Equal(t, 1, len(response.Errors))
		method, err := v.ValidateRequest(httptest.NewRequest(long, "/items", nil))
		require.NoError(t, err)
		require.Equal(t, 1, len(method.Errors))
		methodOfResponse, err := v.ValidateResponseData(httptest.NewRequest(long, "/items", nil), 200, nil, nil)
		require.NoError(t, err)
		require.Equal(t, 1, len(methodOfResponse.Errors))
		for _, issues := range [][]ValidationError{result.Errors, result.Warnings, response.Errors, method.Errors, methodOfResponse.Errors} {
			for _, issue := range issues {
				assert.Less(t, len(issue.Message), 300, issue.Path[:20])
				assert.Contains(t, issue.Message, "...")
			}
		}
	})
}

// TestAShownValueIsWhatFmtPrints holds what a message quotes to the start of
// what fmt prints for the value, which is what a message held in full before.
func TestAShownValueIsWhatFmtPrints(t *testing.T) {
	wide := map[string]any{}
	for i := range 60 {
		wide[fmt.Sprintf("k%d", i)] = i
	}
	for _, value := range []any{
		nil, true, 7, 1.5, 1e6, 1e21, float64(9007199254740993), "", "a b", "é", strings.Repeat("é", 100), strings.Repeat("a", 128), strings.Repeat("a", 129),
		[]any{}, []any(nil), map[string]any{}, map[string]any(nil), []any{nil, "a", 1e6, []any{false, map[string]any{"b": 1, "a": []any{}}}},
		map[string]any{"b": []string{"x", "y"}, "a": nil, "": "z"}, []any{json.Number("1e3")}, wide,
		[]any{strings.Repeat("a", 126)}, []any{strings.Repeat("a", 127)}, []any{strings.Repeat("a", 40), strings.Repeat("é", 100), "end"},
		map[string]any{strings.Repeat("k", 200): 1}, []any{strings.Repeat("a", 127), "b"},
	} {
		want := fmt.Sprint(value)
		if len(want) > stringutil.MaxQuoted {
			want = stringutil.Quoted(want)
		}
		assert.Equal(t, want, fmt.Sprint(shown(value)))
	}
}

// TestAShownValueIsNotPrintedWhole covers a value far larger than a message, and
// one that holds itself, which fmt has no end for.
func TestAShownValueIsNotPrintedWhole(t *testing.T) {
	list := []any{nil}
	list[0] = list
	assert.Equal(t, strings.Repeat("[", 128)+"...", shown(list))

	large := make([]any, 1_000_000)
	long := strings.Repeat("a", 1_000_000)
	names := make([]string, 1_000_000)
	for name, quote := range map[string]func() any{
		"a long list":                 func() any { return shown(large) },
		"a long list in a list":       func() any { return shown([]any{names}) },
		"a long string in a list":     func() any { return shown([]any{long}) },
		"a long number in a list":     func() any { return shown([]any{json.Number(long)}) },
		"a long key":                  func() any { return shown(map[string]any{long: 1}) },
		"a schema with many types":    func() any { return typeNames(names) },
		"a schema with a long type":   func() any { return typeNames([]string{long, long}) },
		"a schema with one long type": func() any { return typeNames([]string{long}) },
	} {
		allocated, _, held := costs(quote)
		runtime.KeepAlive(held)
		assert.Less(t, allocated, uint64(100_000), name)
	}
}

// TestErrorsOfOneValueShareItsPath holds a value with several errors to one path
// string, and a path under a long one to no more than itself.
func TestErrorsOfOneValueShareItsPath(t *testing.T) {
	schema := &parser.Schema{Items: &parser.Schema{MinLength: new(9), MaxLength: new(0), Pattern: "^b"}}
	long := strings.Repeat("p", 100_000)
	sv := NewSchemaValidator()
	require.Len(t, sv.Validate([]any{"a"}, schema, long), 3)
	allocated, _, held := costs(func() any { return sv.Validate([]any{"a"}, schema, long) })
	runtime.KeepAlive(held)
	// The path and the buffer it is written in.
	assert.Less(t, allocated, uint64(250_000))
}

// TestAPassingValueCostsNothingMore holds the lists and the objects of a value,
// however many there are, to no allocation of their own, on their own and as
// members of a composition that fail.
func TestAPassingValueCostsNothingMore(t *testing.T) {
	item := &parser.Schema{Properties: map[string]*parser.Schema{"a": {Items: &parser.Schema{MinLength: new(1)}}}}
	fails := &parser.Schema{Items: &parser.Schema{Properties: map[string]*parser.Schema{"a": {Items: &parser.Schema{MinLength: new(9)}}}}}
	schema := &parser.Schema{Items: item, AnyOf: []*parser.Schema{fails, {Items: item}}}
	allocs := func(count int) float64 {
		data := make([]any, count)
		for i := range data {
			data[i] = map[string]any{"a": []any{"x"}}
		}
		sv := NewSchemaValidator()
		require.Empty(t, sv.Validate(data, schema, "body"))
		return testing.AllocsPerRun(20, func() { sv.Validate(data, schema, "body") })
	}
	assert.Equal(t, allocs(1), allocs(1000))
}

// TestAnErrorAtTheLastPathMayStillBeFirst has the error that sorts first found
// last, at the path of the one kept until then.
func TestAnErrorAtTheLastPathMayStillBeFirst(t *testing.T) {
	sv := NewSchemaValidator()
	schema := &parser.Schema{MinLength: new(5), Pattern: "^b", Format: "email"}
	all := sv.Validate("x", schema, "body")
	require.Len(t, all, 3)
	require.Equal(t, `"x" is not a valid email address`, all[0].Message)
	sv.MaxIssues = 1
	got, omitted := sv.ValidateCounted("x", schema, "body")
	assert.Equal(t, all[:1], got)
	assert.Equal(t, 2, omitted)
}

// TestAnUnappliedKeywordMakesARequestInvalid covers a request with no other
// error. Only a document built in Go holds such a bound.
func TestAnUnappliedKeywordMakesARequestInvalid(t *testing.T) {
	v := costValidator(t, bodySpec("{type: number}"))
	doc, ok := v.parsed.OAS3Document()
	require.True(t, ok)
	content := doc.Paths["/items"].Post.RequestBody.Content["application/json"]
	content.Schema = &parser.Schema{ExclusiveMinimum: json.Number("x")}
	result, err := v.ValidateRequest(jsonPost("1"))
	require.NoError(t, err)
	assert.Len(t, result.Errors, 1)
	assert.False(t, result.Valid)
}

// TestARefusedPatternIsCompiledOnce holds a pattern Go cannot read to the one
// attempt that says so.
func TestARefusedPatternIsCompiledOnce(t *testing.T) {
	sv := NewSchemaValidator()
	_, err := sv.matchPattern("(?=x)", "x")
	require.Error(t, err)
	assert.Zero(t, testing.AllocsPerRun(10, func() { _, _ = sv.matchPattern("(?=x)", "x") }))
}

// A body is held to the limits of the validator and not to a default of its own.
func TestABodyMayHaveMoreErrorsThanTheDefault(t *testing.T) {
	const count = defaultMaxIssues + 5000
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`openapi: 3.0.3
info: {title: t, version: '1'}
paths:
  /a:
    post:
      requestBody: {content: {application/json: {schema: {type: array, items: {type: integer}}}}}
      responses: {'200': {description: d}}
`)))
	require.NoError(t, err)
	v, err := New(parsed)
	require.NoError(t, err)
	v.MaxIssues, v.MaxIssueBytes = 20_000, -1
	req := httptest.NewRequest(http.MethodPost, "/a", strings.NewReader(arrayOf(`"x"`, count*len(`"x",`))))
	req.Header.Set("Content-Type", "application/json")
	result, err := v.ValidateRequest(req)
	require.NoError(t, err)
	assert.Equal(t, count, len(result.Errors), "errors listed")
	assert.Zero(t, result.OmittedErrors)
}
