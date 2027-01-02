// schema_oas3_to_oas3_test.go covers the per-schema passes on a conversion
// between two OAS 3.x versions, and the positions that conversion has to reach.
package converter

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func convertOAS3(t *testing.T, source, target string) (*ConversionResult, *parser.OAS3Document) {
	t.Helper()

	parsed, err := parser.New().ParseBytes([]byte(source))
	require.NoError(t, err)

	result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion(target))
	require.NoError(t, err)

	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok, "expected an OAS3Document, got %T", result.Document)
	return result, doc
}

// TestOAS31ToOAS30RunsTheSchemaPasses pins that a conversion between two OAS 3.x
// versions runs the per-schema passes, so no construct the target forbids
// survives in the output.
func TestOAS31ToOAS30RunsTheSchemaPasses(t *testing.T) {
	const source = `openapi: 3.1.0
info:
  title: t
  version: "1.0.0"
paths:
  /a:
    get:
      operationId: a
      responses:
        "200":
          description: OK
components:
  schemas:
    Row:
      type: object
      additionalProperties:
        - type: string
    Tup:
      type: array
      prefixItems:
        - type: string
        - type: integer
    Bound:
      type: integer
      exclusiveMinimum: 3
`

	result, doc := convertOAS3(t, source, "3.0.3")

	row := doc.Components.Schemas["Row"]
	require.NotNil(t, row)
	assert.Nil(t, row.AdditionalProperties, "an array is not a legal additionalProperties in any dialect")
	assertIssueMentioning(t, result, "additionalProperties")

	tup := doc.Components.Schemas["Tup"]
	require.NotNil(t, tup)
	assert.Empty(t, tup.PrefixItems, "OAS 3.0 has no prefixItems")
	items, ok := tup.Items.(*parser.Schema)
	require.True(t, ok, "OAS 3.0 requires items to be a single schema, got %T", tup.Items)
	assert.NotNil(t, items)
	assertIssueMentioning(t, result, "tuple")

	bound := doc.Components.Schemas["Bound"]
	require.NotNil(t, bound)
	assert.Equal(t, true, bound.ExclusiveMinimum, "OAS 3.0 spells an exclusive bound as a boolean")
	require.NotNil(t, bound.Minimum)
	assert.InDelta(t, 3.0, *bound.Minimum, 0.0001)
}

// TestExclusiveBoundsPickTheBindingOne covers the case where a 2020-12 schema
// carries both an inclusive and an exclusive bound. Draft 4 has one value to put
// them in, and nothing is lost by that: one of the two always implies the other.
func TestExclusiveBoundsPickTheBindingOne(t *testing.T) {
	const source = `openapi: 3.1.0
info:
  title: t
  version: "1.0.0"
paths:
  /a:
    get:
      operationId: a
      responses:
        "200":
          description: OK
components:
  schemas:
    ExclusiveIsTighter:
      type: integer
      maximum: 10
      exclusiveMaximum: 5
    InclusiveIsTighter:
      type: integer
      maximum: 3
      exclusiveMaximum: 8
`

	_, doc := convertOAS3(t, source, "3.0.3")

	// x <= 10 and x < 5 is x < 5.
	tighter := doc.Components.Schemas["ExclusiveIsTighter"]
	require.NotNil(t, tighter)
	require.NotNil(t, tighter.Maximum)
	assert.InDelta(t, 5.0, *tighter.Maximum, 0.0001)
	assert.Equal(t, true, tighter.ExclusiveMaximum)

	// x <= 3 and x < 8 is x <= 3, so the exclusive bound says nothing more.
	inclusive := doc.Components.Schemas["InclusiveIsTighter"]
	require.NotNil(t, inclusive)
	require.NotNil(t, inclusive.Maximum)
	assert.InDelta(t, 3.0, *inclusive.Maximum, 0.0001)
	assert.Nil(t, inclusive.ExclusiveMaximum)
}

func TestOAS30ToOAS31RunsTheSchemaPasses(t *testing.T) {
	const source = `openapi: 3.0.3
info:
  title: t
  version: "1.0.0"
paths:
  /a:
    get:
      operationId: a
      responses:
        "200":
          description: OK
components:
  schemas:
    Bound:
      type: integer
      minimum: 3
      exclusiveMinimum: true
`

	_, doc := convertOAS3(t, source, "3.1.0")

	bound := doc.Components.Schemas["Bound"]
	require.NotNil(t, bound)
	assert.Nil(t, bound.Minimum, "the bound moves into exclusiveMinimum in 2020-12")
	assert.InDelta(t, 3.0, bound.ExclusiveMinimum, 0.0001)
}

// TestOAS3ToOAS3ReachesEverySchemaPosition pins the positional walk rather than
// the passes. Every position forEachOAS3Schema implements holds the same illegal
// array here, so a position dropped from the walk leaves one behind.
//
// The fixture has to keep pace with the walk: a position the walk visits and the
// fixture omits is one a deletion could remove with this test still green.
func TestOAS3ToOAS3ReachesEverySchemaPosition(t *testing.T) {
	const arr = "{type: object, additionalProperties: [{type: string}]}"

	source := `openapi: 3.1.0
info:
  title: t
  version: "1.0.0"
paths:
  /a:
    parameters:
      - name: shared
        in: query
        schema: ` + arr + `
    get:
      operationId: a
      parameters:
        - name: q
          in: query
          schema: ` + arr + `
        - name: c
          in: query
          content:
            application/json:
              schema: ` + arr + `
      responses:
        default:
          description: fallback
          content:
            application/json:
              schema: ` + arr + `
        "200":
          description: OK
          headers:
            X-H:
              schema: ` + arr + `
            X-HC:
              content:
                application/json:
                  schema: ` + arr + `
          content:
            application/json:
              schema: ` + arr + `
              itemSchema: ` + arr + `
              encoding:
                field:
                  headers:
                    X-E:
                      schema: ` + arr + `
                  encoding:
                    nested:
                      headers:
                        X-N:
                          schema: ` + arr + `
                  itemEncoding:
                    headers:
                      X-IE:
                        schema: ` + arr + `
                  prefixEncoding:
                    - headers:
                        X-PE:
                          schema: ` + arr + `
              itemEncoding:
                headers:
                  X-MIE:
                    schema: ` + arr + `
              prefixEncoding:
                - headers:
                    X-MPE:
                      schema: ` + arr + `
      callbacks:
        onEvent:
          '{$request.body#/u}':
            post:
              operationId: cb
              requestBody:
                content:
                  application/json:
                    schema: ` + arr + `
              responses:
                "200":
                  description: OK
    additionalOperations:
      LINK:
        operationId: linked
        parameters:
          - name: extra
            in: query
            schema: ` + arr + `
        responses:
          "200":
            description: OK
webhooks:
  hook:
    post:
      operationId: hook
      requestBody:
        content:
          application/json:
            schema: ` + arr + `
      responses:
        "200":
          description: OK
components:
  headers:
    Shared:
      schema: ` + arr + `
  requestBodies:
    Body:
      content:
        application/json:
          schema: ` + arr + `
  parameters:
    Comp:
      name: c
      in: query
      schema: ` + arr + `
  responses:
    Resp:
      description: OK
      headers:
        X-CR:
          schema: ` + arr + `
      content:
        application/json:
          schema: ` + arr + `
  mediaTypes:
    Media:
      schema: ` + arr + `
  pathItems:
    Item:
      get:
        operationId: pi
        parameters:
          - name: p
            in: query
            schema: ` + arr + `
        responses:
          "200":
            description: OK
  callbacks:
    CompCallback:
      '{$request.body#/u}':
        post:
          operationId: ccb
          requestBody:
            content:
              application/json:
                schema: ` + arr + `
          responses:
            "200":
              description: OK
`

	_, doc := convertOAS3(t, source, "3.0.3")

	// Navigated by hand rather than through forEachOAS3Schema. Checking the
	// walk with the walk is no check at all: a position deleted from it would
	// be skipped by the conversion and by the assertion together.
	item := doc.Paths["/a"]
	require.NotNil(t, item)
	op := item.Get
	require.NotNil(t, op)
	media := op.Responses.Codes["200"].Content["application/json"]
	require.NotNil(t, media)
	enc := media.Encoding["field"]
	require.NotNil(t, enc)
	callback := op.Callbacks["onEvent"]
	require.NotNil(t, callback)
	cbItem := (*callback)["{$request.body#/u}"]
	require.NotNil(t, cbItem)
	compCallback := doc.Components.Callbacks["CompCallback"]
	require.NotNil(t, compCallback)
	compCbItem := (*compCallback)["{$request.body#/u}"]
	require.NotNil(t, compCbItem)

	positions := map[string]*parser.Schema{
		"path item parameter":      item.Parameters[0].Schema,
		"operation parameter":      op.Parameters[0].Schema,
		"parameter content":        op.Parameters[1].Content["application/json"].Schema,
		"header content":           op.Responses.Codes["200"].Headers["X-HC"].Content["application/json"].Schema,
		"responses default":        op.Responses.Default.Content["application/json"].Schema,
		"response header":          op.Responses.Codes["200"].Headers["X-H"].Schema,
		"response content":         media.Schema,
		"media type itemSchema":    media.ItemSchema,
		"encoding header":          enc.Headers["X-E"].Schema,
		"nested encoding header":   enc.Encoding["nested"].Headers["X-N"].Schema,
		"encoding itemEncoding":    enc.ItemEncoding.Headers["X-IE"].Schema,
		"encoding prefixEncoding":  enc.PrefixEncoding[0].Headers["X-PE"].Schema,
		"media itemEncoding":       media.ItemEncoding.Headers["X-MIE"].Schema,
		"media prefixEncoding":     media.PrefixEncoding[0].Headers["X-MPE"].Schema,
		"callback request body":    cbItem.Post.RequestBody.Content["application/json"].Schema,
		"additionalOperations":     item.AdditionalOperations["LINK"].Parameters[0].Schema,
		"webhook request body":     doc.Webhooks["hook"].Post.RequestBody.Content["application/json"].Schema,
		"components header":        doc.Components.Headers["Shared"].Schema,
		"components request body":  doc.Components.RequestBodies["Body"].Content["application/json"].Schema,
		"components parameter":     doc.Components.Parameters["Comp"].Schema,
		"components response hdr":  doc.Components.Responses["Resp"].Headers["X-CR"].Schema,
		"components response body": doc.Components.Responses["Resp"].Content["application/json"].Schema,
		"components mediaTypes":    doc.Components.MediaTypes["Media"].Schema,
		"components pathItems":     doc.Components.PathItems["Item"].Get.Parameters[0].Schema,
		"components callback body": compCbItem.Post.RequestBody.Content["application/json"].Schema,
	}

	for name, schema := range positions {
		require.NotNil(t, schema, "the fixture should place a schema at the %s position", name)
		assert.Nil(t, schema.AdditionalProperties, "the %s position was not reached by the conversion", name)
	}
}

// TestExclusiveBoundConversionAcceptsTheSameValues proves the claim the
// conversion rests on: 2020-12 states an inclusive and an exclusive bound as two
// independent keywords, draft 4 has one number and a flag, and the rewrite is
// exact for every combination rather than merely close.
//
// It compares the two dialects by what they ACCEPT. For each pair of bounds it
// evaluates the 2020-12 reading of the source and the draft 4 reading of the
// converted schema over a range of values, and requires them to agree
// everywhere. A conversion that lost a constraint would accept a value the
// source rejected, and one that invented a constraint would reject a value the
// source accepted.
func TestExclusiveBoundConversionAcceptsTheSameValues(t *testing.T) {
	ptr := func(f float64) *float64 { return &f }

	for _, tc := range []struct {
		name    string
		maximum *float64
		excl    any
		minimum *float64
		exclMin any
	}{
		{name: "exclusive alone", excl: 5.0},
		{name: "inclusive alone", maximum: ptr(5)},
		{name: "exclusive tighter", maximum: ptr(10), excl: 5.0},
		{name: "inclusive tighter", maximum: ptr(3), excl: 8.0},
		{name: "bounds equal", maximum: ptr(4), excl: 4.0},
		{name: "min exclusive alone", exclMin: 5.0},
		{name: "min exclusive tighter", minimum: ptr(1), exclMin: 5.0},
		{name: "min inclusive tighter", minimum: ptr(7), exclMin: 2.0},
		{name: "min bounds equal", minimum: ptr(4), exclMin: 4.0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schema := &parser.Schema{
				Type:             "number",
				Maximum:          tc.maximum,
				ExclusiveMaximum: tc.excl,
				Minimum:          tc.minimum,
				ExclusiveMinimum: tc.exclMin,
			}
			// The 2020-12 reading, taken before the schema is rewritten.
			source := func(x float64) bool {
				if tc.maximum != nil && x > *tc.maximum {
					return false
				}
				if e, ok := tc.excl.(float64); ok && x >= e {
					return false
				}
				if tc.minimum != nil && x < *tc.minimum {
					return false
				}
				if e, ok := tc.exclMin.(float64); ok && x <= e {
					return false
				}
				return true
			}

			c := &Converter{}
			c.fixSchemaExclusiveMinMaxForOAS30(schema, &ConversionResult{}, docpath.RouteOf(""))

			// The draft 4 reading of the result, where the flag qualifies the
			// bound beside it rather than standing on its own.
			converted := func(x float64) bool {
				if schema.Maximum != nil {
					if excl, _ := schema.ExclusiveMaximum.(bool); excl {
						if x >= *schema.Maximum {
							return false
						}
					} else if x > *schema.Maximum {
						return false
					}
				}
				if schema.Minimum != nil {
					if excl, _ := schema.ExclusiveMinimum.(bool); excl {
						if x <= *schema.Minimum {
							return false
						}
					} else if x < *schema.Minimum {
						return false
					}
				}
				return true
			}

			// Quarter steps, so a boundary is landed on exactly and straddled.
			for step := -40; step <= 40; step++ {
				x := float64(step) / 4
				assert.Equal(t, source(x), converted(x), "the two dialects disagree at x=%v", x)
			}

			// A numeric exclusive bound must not survive: 2020-12 spells it as a
			// number and draft 4 only as a bool.
			_, numericMax := schema.ExclusiveMaximum.(float64)
			_, numericMin := schema.ExclusiveMinimum.(float64)
			assert.False(t, numericMax, "a numeric exclusiveMaximum is not draft 4")
			assert.False(t, numericMin, "a numeric exclusiveMinimum is not draft 4")
		})
	}
}

// TestTupleDiagnosticsNameTheSourceSpelling pins that a diagnostic quotes the
// keywords the author wrote. A 3.1 document spells a tuple with prefixItems and
// constrains the rest with items; an OAS 2.0 one uses the draft 4 pair. Both
// reach tupleForOAS30, the second by way of prefixItemsToTuple, so without the
// source spelling the 3.1 case is told about a keyword it never used.
func TestTupleDiagnosticsNameTheSourceSpelling(t *testing.T) {
	const from31 = `openapi: 3.1.0
info:
  title: t
  version: "1.0.0"
paths:
  /a:
    get:
      operationId: a
      responses:
        "200":
          description: OK
components:
  schemas:
    Tup:
      type: array
      prefixItems:
        - type: string
        - type: integer
      items:
        type: boolean
`

	parsed, err := parser.New().ParseBytes([]byte(from31))
	require.NoError(t, err)
	result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.0.3"))
	require.NoError(t, err)

	var messages string
	for _, issue := range result.Issues {
		messages += issue.Message + "\n"
	}
	assert.Contains(t, messages, "'prefixItems'", "the tuple was written as prefixItems")
	assert.NotContains(t, messages, "additionalItems", "the source never used additionalItems")

	// The counterpart: a draft 4 source must still be told about the keywords it
	// did use, so the fix cannot be to stop naming additionalItems at all.
	const from20 = `swagger: "2.0"
info:
  title: t
  version: "1.0.0"
paths: {}
definitions:
  Tup:
    type: array
    items:
      - type: string
      - type: integer
    additionalItems:
      type: boolean
`

	parsed2, err := parser.New().ParseBytes([]byte(from20))
	require.NoError(t, err)
	result2, err := ConvertWithOptions(WithParsed(*parsed2), WithTargetVersion("3.0.3"))
	require.NoError(t, err)

	var messages2 string
	for _, issue := range result2.Issues {
		messages2 += issue.Message + "\n"
	}
	assert.Contains(t, messages2, "additionalItems")
	assert.NotContains(t, messages2, "'prefixItems'")
}

// TestExclusiveBoundAcceptsEveryDecodedKind pins the Go kinds the decode paths
// actually produce for an exclusive bound. The YAML path yields uint64 for a
// value above math.MaxInt64 and int for a small one, while the JSON path yields
// float64, so a conversion keyed on float64 alone drops bounds silently.
func TestExclusiveBoundAcceptsEveryDecodedKind(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
	}{
		{"int", 3},
		{"int64", int64(3)},
		{"uint", uint(3)},
		{"uint64, above math.MaxInt64", uint64(18446744073709551615)},
		{"float64", 3.0},
		{"float32", float32(3)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schema := &parser.Schema{Type: "integer", ExclusiveMinimum: tc.value}
			c := &Converter{}
			c.fixSchemaExclusiveMinMaxForOAS30(schema, &ConversionResult{}, docpath.RouteOf(""))

			assert.Equal(t, true, schema.ExclusiveMinimum, "the bound should become draft 4's boolean")
			require.NotNil(t, schema.Minimum, "the value should move into minimum rather than being dropped")
		})
	}
}

// TestExclusiveBoundFromYAMLIsNotDropped is the same property through the parser,
// so the test cannot pass on a kind the decode paths never produce.
func TestExclusiveBoundFromYAMLIsNotDropped(t *testing.T) {
	const source = `openapi: 3.1.0
info:
  title: t
  version: "1.0.0"
paths:
  /a:
    get:
      operationId: a
      responses:
        "200":
          description: OK
components:
  schemas:
    Big:
      type: integer
      exclusiveMinimum: 18446744073709551615
`

	_, doc := convertOAS3(t, source, "3.0.3")

	big := doc.Components.Schemas["Big"]
	require.NotNil(t, big)
	assert.Equal(t, true, big.ExclusiveMinimum)
	require.NotNil(t, big.Minimum, "the bound was dropped, so OAS 3.0 output lost the constraint")
}

// TestInexactExclusiveBoundIsReported covers a bound the target's number model
// cannot hold. float64(math.MaxUint64) is one greater than math.MaxUint64, so
// the converted schema states a different boundary from the source and the
// difference has to be reported rather than rounded away.
func TestInexactExclusiveBoundIsReported(t *testing.T) {
	const source = `openapi: 3.1.0
info:
  title: t
  version: "1.0.0"
paths:
  /a:
    get:
      operationId: a
      responses:
        "200":
          description: OK
components:
  schemas:
    Huge:
      type: integer
      exclusiveMinimum: 18446744073709551615
    Representable:
      type: integer
      exclusiveMinimum: 1152921504606846976
`

	parsed, err := parser.New().ParseBytes([]byte(source))
	require.NoError(t, err)
	result, err := ConvertWithOptions(WithParsed(*parsed), WithTargetVersion("3.0.3"))
	require.NoError(t, err)

	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)

	// The bound still comes across, because leaving a numeric one behind would
	// emit a keyword OAS 3.0 does not define.
	huge := doc.Components.Schemas["Huge"]
	require.NotNil(t, huge)
	require.NotNil(t, huge.Minimum)
	assert.Equal(t, true, huge.ExclusiveMinimum)

	var messages string
	for _, issue := range result.Issues {
		messages += issue.Message + "\n"
	}
	assert.Contains(t, messages, "cannot hold exactly")
	// The message has to name the bound the author wrote, not the boolean the
	// conversion has just put in its place.
	assert.Contains(t, messages, "18446744073709551615", "the report should quote the source bound")
	assert.Contains(t, messages, "18446744073709551616", "and the bound actually recorded")

	// The counterpart: 2^60 is above 2^53 and float64 holds it exactly, so a
	// check written as "large means lossy" would report it and should not.
	assert.NotContains(t, messages, "1152921504606846976",
		"a bound the model holds exactly must not be reported as a loss")
}

// OAS 3.0 has no const, so each one is written as an enum of its value, which
// accepts what the const and any enum beside it accepted together.
func TestConstWrittenAsAnEnumForOAS30(t *testing.T) {
	const (
		kept    = "info||'const' replaced by an 'allOf' member with an 'enum' of its value, beside an 'enum' that does not allow it"
		dropped = "info||'const' dropped, where it had no effect"
		draft04 = "$schema: 'http://json-schema.org/draft-04/schema#', "
		draft07 = "$schema: 'http://json-schema.org/draft-07/schema#', "
		owner   = "$ref: '#/components/schemas/Owner'"
	)
	moved := func(version string) string {
		return "info||$ref #/components/schemas/Owner moved into 'allOf' with the keywords beside it, which OAS " + version +
			" applies and OAS 3.0.3 ignores beside a $ref"
	}
	tests := []struct {
		name, body, want string
		issues           func(version string) []string
	}{
		{"beside a type", `{type: string, const: pet}`, `{type: string, enum: [pet]}`, nil},
		{"alone", `{const: pet}`, `{enum: [pet]}`, nil},
		{"false", `{const: false}`, `{enum: [false]}`, nil},
		{"zero", `{const: 0}`, `{enum: [0]}`, nil},
		{"an empty string", `{const: ""}`, `{enum: [""]}`, nil},
		{"an array", `{const: [1, null]}`, `{enum: [[1, null]]}`, nil},
		{"an object", `{const: {a: {b: null}}}`, `{enum: [{a: {b: null}}]}`, nil},
		{"an enum that allows it", `{const: a, enum: [a, b, null]}`, `{enum: [a]}`, nil},
		{"an enum that allows an object", `{const: {a: 1, b: 2}, enum: [{b: 2, a: 1}, x]}`, `{enum: [{a: 1, b: 2}]}`, nil},
		{"an enum that writes the number otherwise", `{const: 1, enum: [1.0, 2]}`, `{enum: [1]}`, nil},
		{"an enum that does not allow it", `{const: c, enum: [a, b]}`, `{enum: [a, b], allOf: [{enum: [c]}]}`,
			func(string) []string { return []string{kept} }},
		{"an enum of a string for a number", `{const: 1, enum: ["1"]}`, `{enum: ["1"], allOf: [{enum: [1]}]}`,
			func(string) []string { return []string{kept} }},
		{"an enum that allows nothing", `{const: a, enum: []}`, `{enum: [], allOf: [{enum: [a]}]}`,
			func(string) []string { return []string{kept} }},
		{"an enum that does not allow it, and an allOf", `{const: c, enum: [a], allOf: [{minLength: 1}]}`,
			`{enum: [a], allOf: [{minLength: 1}, {enum: [c]}]}`, func(string) []string { return []string{kept} }},
		{"under not", `{not: {const: a}}`, `{not: {enum: [a]}}`, nil},
		{"on members of a oneOf", `{oneOf: [{const: a, title: A}, {const: b, title: B}]}`, `{oneOf: [{enum: [a], title: A}, {enum: [b], title: B}]}`, nil},
		{"beside a $ref", `{` + owner + `, const: {id: 1}}`, `{enum: [{id: 1}], allOf: [{` + owner + `}]}`,
			func(version string) []string { return []string{moved(version)} }},
		{"beside a $ref in a dialect that ignores it there", `{` + draft07 + owner + `, const: a}`, `{` + draft07 + owner + `, enum: [a]}`, nil},
		{"in a dialect without const", `{` + draft04 + `const: a, enum: [b]}`, `{` + draft04 + `enum: [b]}`,
			func(string) []string { return []string{dropped} }},
		{"below a dialect without const", `{` + draft04 + `properties: {p: {const: a}}}`, `{` + draft04 + `properties: {p: {}}}`,
			func(string) []string { return []string{"info|.properties.p|'const' dropped, where it had no effect"} }},
	}
	for _, version := range []string{"3.1.0", "3.2.0"} {
		for _, tt := range tests {
			t.Run(version+" "+tt.name, func(t *testing.T) {
				result := convertSpecText(t, typesSpec(version, tt.body), "3.0.3")
				want, err := parser.ParseWithOptions(parser.WithBytes([]byte(typesSpec("3.0.3", tt.want))))
				require.NoError(t, err)
				wantDoc, _ := want.OAS3Document()
				gotDoc, _ := result.Document.(*parser.OAS3Document)
				assert.Equal(t, documentText(t, wantDoc.Components.Schemas["S"]), documentText(t, gotDoc.Components.Schemas["S"]))
				var issues []string
				if tt.issues != nil {
					issues = tt.issues(version)
				}
				assert.Equal(t, issues, issuesBelow(result, "components.schemas.S"))
			})
		}
	}
}

// What the output accepts, to a reader that knows only the keywords of OAS 3.0,
// is what the const accepted.
func TestConstForOAS30AcceptsTheSameValues(t *testing.T) {
	for body, want := range map[string][]string{
		`{const: a}`:                               {"string(a)"},
		`{const: a, enum: [a, abcdef]}`:            {"string(a)"},
		`{const: a, enum: [abcdef]}`:               nil,
		`{type: [string, "null"], const: a}`:       {"string(a)"},
		`{type: "null", const: a}`:                 nil,
		`{anyOf: [{const: a}, {type: "null"}]}`:    {"<nil>(<nil>)", "string(a)"},
		`{const: a, anyOf: [{}, {type: "null"}]}`:  {"string(a)"},
		`{type: [string, number], const: 7}`:       {"float64(7)"},
		`{type: string, nullable: true, const: a}`: {"string(a)"},
	} {
		t.Run(body, func(t *testing.T) {
			result := convertSpecText(t, typesSpec("3.1.0", body), "3.0.3")
			requireValidOutput(t, result)
			assert.Equal(t, want, accepted(schemaS(t, result.Document)))
		})
	}
}

func TestConstWrittenForOAS30AtEveryPosition(t *testing.T) {
	const list = `type: [string, "null"]`
	source := strings.ReplaceAll(typePositions, list, "const: a")
	outcomes := make(map[string]bool)
	for range 50 {
		result := convertSpecText(t, source, "3.0.3")
		text := documentText(t, result.Document)
		assert.NotContains(t, text, `"const"`)
		// The two positions of the tuple become one schema, and additionalItems
		// without a tuple is dropped.
		assert.Equal(t, strings.Count(typePositions, list)-2, strings.Count(text, `"enum":["a"]`))
		outcomes[issueText(result)+text] = true
	}
	assert.Len(t, outcomes, 1)

	// Each is reported where the source wrote it, though the types move the items.
	result := convertSpecText(t, typesSpec("3.1.0", `{type: [string, array], items: {const: a, enum: [b]}}`), "3.0.3")
	assert.Contains(t, issuesBelow(result, "components.schemas.S.items"),
		"info||'const' replaced by an 'allOf' member with an 'enum' of its value, beside an 'enum' that does not allow it")
}

// A schema held at two positions, which only Go code can build, and one that
// refers to itself each have their const written once.
func TestSharedAndRecursiveConstForOAS30(t *testing.T) {
	shared := &parser.Schema{Const: "a", Enum: []any{"b"}}
	node := &parser.Schema{
		Const: "n",
		Properties: map[string]*parser.Schema{
			"next": {Ref: "#/components/schemas/Node"}, "x": shared, "y": shared,
		},
	}
	source := &parser.OAS3Document{
		OpenAPI: "3.1.0", OASVersion: parser.OASVersion310,
		Info: &parser.Info{Title: "t", Version: "1"}, Paths: parser.Paths{},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{"Node": node, "Shared": shared}},
	}
	result, err := ConvertWithOptions(WithParsed(parser.ParseResult{
		Document: source, Version: "3.1.0", OASVersion: parser.OASVersion310,
	}), WithTargetVersion("3.0.3"))
	require.NoError(t, err)

	doc, _ := result.Document.(*parser.OAS3Document)
	want := &parser.Schema{Enum: []any{"b"}, AllOf: []*parser.Schema{{Enum: []any{"a"}}}}
	got := doc.Components.Schemas["Node"]
	assert.Equal(t, []any{"n"}, got.Enum)
	assert.Nil(t, got.Const)
	assert.Equal(t, "#/components/schemas/Node", got.Properties["next"].Ref)
	assert.Equal(t, want, got.Properties["x"])
	assert.Equal(t, want, got.Properties["y"])
	assert.Equal(t, want, doc.Components.Schemas["Shared"])
	assert.Equal(t, &parser.Schema{Const: "a", Enum: []any{"b"}}, shared, "the source is unchanged")
}

// A const says nothing in an OAS 3.0 source, and needs no rewrite where the
// target has it.
func TestConstLeftAsWrittenBetweenOtherVersions(t *testing.T) {
	for _, versions := range [][2]string{{"3.0.0", "3.0.4"}, {"3.0.3", "3.1.0"}, {"3.1.0", "3.2.0"}, {"3.2.0", "3.1.0"}} {
		t.Run(versions[0]+" to "+versions[1], func(t *testing.T) {
			result := convertSpecText(t, typesSpec(versions[0], `{type: string, const: a, enum: [a, b]}`), versions[1])
			doc, _ := result.Document.(*parser.OAS3Document)
			assert.Equal(t, "a", doc.Components.Schemas["S"].Const)
			assert.Equal(t, []any{"a", "b"}, doc.Components.Schemas["S"].Enum)
			assert.Empty(t, issuesBelow(result, "components.schemas.S"))
		})
	}
}
