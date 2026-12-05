package converter

import (
	"strconv"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reportsAt returns the message and context of every issue reported at path.
func reportsAt(result *ConversionResult, path string) []string {
	issues := issuesAt(result, path)
	out := make([]string, 0, len(issues))
	for _, issue := range issues {
		out = append(out, issue.Message+" | "+issue.Context)
	}
	return out
}

func paramsByName(params []*parser.Parameter) map[string]*parser.Parameter {
	out := make(map[string]*parser.Parameter, len(params))
	for _, p := range params {
		out[p.Name] = p
	}
	return out
}

const serializationSource2 = `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a/{pathDefault}/{pathCSV}/{pathPipes}/{pathMulti}:
    get:
      parameters:
        - {name: pathDefault, in: path, required: true, type: array, items: {type: string}}
        - {name: pathCSV, in: path, required: true, type: array, items: {type: string}, collectionFormat: csv}
        - {name: pathPipes, in: path, required: true, type: array, items: {type: string}, collectionFormat: pipes}
        - {name: pathMulti, in: path, required: true, type: array, items: {type: string}, collectionFormat: multi}
        - {name: queryDefault, in: query, type: array, items: {type: string}}
        - {name: queryCSV, in: query, type: array, items: {type: string}, collectionFormat: csv}
        - {name: queryMulti, in: query, type: array, items: {type: string}, collectionFormat: multi}
        - {name: querySSV, in: query, type: array, items: {type: string}, collectionFormat: ssv}
        - {name: queryPipes, in: query, type: array, items: {type: string}, collectionFormat: pipes}
        - {name: queryTSV, in: query, type: array, items: {type: string}, collectionFormat: tsv}
        - {name: queryUnknown, in: query, type: array, items: {type: string}, collectionFormat: semicolons}
        - {name: queryNested, in: query, type: array, items: {type: array, items: {type: string}}}
        - {name: queryScalar, in: query, type: string, collectionFormat: ssv, items: {type: array, items: {type: string}}}
        - {name: X-Default, in: header, type: array, items: {type: string}}
        - {name: X-SSV, in: header, type: array, items: {type: string}, collectionFormat: ssv}
      responses:
        "200":
          description: ok
          headers:
            X-CSV: {type: array, items: {type: string}, collectionFormat: csv}
            X-Scalar: {type: string, collectionFormat: ssv}
            X-Pipes: {type: array, items: {type: string}, collectionFormat: pipes}
            X-Nested: {type: array, items: {type: array, collectionFormat: pipes, items: {type: string}}}
`

func TestUpgradeMapsCollectionFormatToStyle(t *testing.T) {
	explodeFalse := false
	for _, target := range []string{"3.0.0", "3.0.4", "3.1.0", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			result := convertSpec(t, serializationSource2, target)
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			op := doc.Paths["/a/{pathDefault}/{pathCSV}/{pathPipes}/{pathMulti}"].Get
			params := paramsByName(op.Parameters)
			const prefix = "paths./a/{pathDefault}/{pathCSV}/{pathPipes}/{pathMulti}.get."

			for i, tc := range []struct {
				name    string
				style   string
				explode *bool
				// report is text the issue at the parameter must carry, or empty
				// for no issue.
				report string
			}{
				{name: "pathDefault"},
				{name: "pathCSV"},
				{name: "pathPipes", report: "collectionFormat 'pipes'"},
				{name: "pathMulti", report: "collectionFormat 'multi'"},
				{name: "queryDefault", style: "form", explode: &explodeFalse},
				{name: "queryCSV", style: "form", explode: &explodeFalse},
				{name: "queryMulti"},
				{name: "querySSV", style: "spaceDelimited", explode: &explodeFalse},
				{name: "queryPipes", style: "pipeDelimited", explode: &explodeFalse},
				{name: "queryTSV", style: "form", explode: &explodeFalse, report: "collectionFormat 'tsv'"},
				{name: "queryUnknown", style: "form", explode: &explodeFalse, report: "collectionFormat 'semicolons'"},
				{name: "queryNested", style: "form", explode: &explodeFalse, report: "nested array"},
				{name: "queryScalar"},
				{name: "X-Default"},
				{name: "X-SSV", report: "collectionFormat 'ssv'"},
			} {
				p := params[tc.name]
				require.NotNil(t, p, tc.name)
				assert.Equal(t, tc.style, p.Style, "%s style", tc.name)
				assert.Equal(t, tc.explode, p.Explode, "%s explode", tc.name)
				assert.Empty(t, p.CollectionFormat, tc.name)

				issues := reportsAt(result, prefix+"parameters["+strconv.Itoa(i)+"]")
				if tc.report == "" {
					assert.Empty(t, issues, tc.name)
					continue
				}
				require.Len(t, issues, 1, tc.name)
				assert.Contains(t, issues[0], tc.report, tc.name)
			}

			headers := op.Responses.Codes["200"].Headers
			for name, report := range map[string]string{"X-CSV": "", "X-Scalar": "", "X-Pipes": "collectionFormat 'pipes'", "X-Nested": "nested array"} {
				h := headers[name]
				require.NotNil(t, h, name)
				assert.Empty(t, h.Style, "%s: a header takes only the default simple style", name)
				assert.Nil(t, h.Explode, name)
				issues := reportsAt(result, prefix+"responses.200.headers."+name)
				if report == "" {
					assert.Empty(t, issues, name)
					continue
				}
				require.Len(t, issues, 1, name)
				assert.Contains(t, issues[0], report, name)
			}
			requireValidOutput(t, result)
		})
	}
}

const serializationFormSource2 = `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /f:
    post:
      consumes: [application/x-www-form-urlencoded, "multipart/form-data; boundary=x", multipart/mixed]
      parameters:
        - {name: def, in: formData, type: array, items: {type: string}}
        - {name: multi, in: formData, type: array, items: {type: string}, collectionFormat: multi}
        - {name: ssv, in: formData, type: array, items: {type: string}, collectionFormat: ssv}
        - {name: pipes, in: formData, type: array, items: {type: string}, collectionFormat: pipes}
        - {name: tsv, in: formData, type: array, items: {type: string}, collectionFormat: tsv}
        - {name: nested, in: formData, type: array, items: {type: array, items: {type: string}}, collectionFormat: multi}
        - {name: scalar, in: formData, type: string}
      responses: {"200": {description: ok}}
`

func TestUpgradeWritesFormEncoding(t *testing.T) {
	form := func(explode bool, style string) *parser.Encoding {
		return &parser.Encoding{Style: style, Explode: &explode}
	}
	delimited := map[string]*parser.Encoding{
		"def":   form(false, "form"),
		"ssv":   form(false, "spaceDelimited"),
		"pipes": form(false, "pipeDelimited"),
		"tsv":   form(false, "form"),
	}
	const (
		urlencoded = "application/x-www-form-urlencoded"
		multipart  = "multipart/form-data; boundary=x"
		mixed      = "multipart/mixed"
		prefix     = "paths./f.post.requestBody.properties."
	)

	for _, tc := range []struct {
		target string
		// encoded lists the media types that can say how an array is joined.
		encoded []string
		// split names the media types that send one value per element instead.
		split []string
	}{
		{target: "3.0.3", encoded: []string{urlencoded}, split: []string{multipart, mixed}},
		{target: "3.1.0", encoded: []string{urlencoded, multipart}, split: []string{mixed}},
		// 3.2 applies an Encoding Object to each item of an array property, so
		// none of its media types can join one.
		{target: "3.2.0", split: []string{urlencoded, multipart, mixed}},
		{target: "3.2.1", split: []string{urlencoded, multipart, mixed}},
	} {
		t.Run(tc.target, func(t *testing.T) {
			result := convertSpec(t, serializationFormSource2, tc.target)
			doc, ok := result.Document.(*parser.OAS3Document)
			require.True(t, ok)
			content := doc.Paths["/f"].Post.RequestBody.Content

			for _, mediaType := range tc.encoded {
				require.Contains(t, content, mediaType)
				assert.Equal(t, delimited, content[mediaType].Encoding, mediaType)
			}
			for _, mediaType := range tc.split {
				require.Contains(t, content, mediaType)
				assert.Empty(t, content[mediaType].Encoding, mediaType)
			}

			// One report for each property, naming every media type it loses on.
			for _, name := range []string{"def", "ssv", "pipes"} {
				issues := reportsAt(result, prefix+name)
				require.Len(t, issues, 1, name)
				for _, mediaType := range tc.split {
					assert.Contains(t, issues[0], mediaType, name)
				}
				for _, mediaType := range tc.encoded {
					assert.NotContains(t, issues[0], mediaType, name)
				}
			}
			// tsv has no 3.x spelling on any media type.
			tsv := reportsAt(result, prefix+"tsv")
			require.Len(t, tsv, 1)
			assert.Contains(t, tsv[0], "collectionFormat 'tsv'")
			if len(tc.encoded) > 0 {
				assert.Contains(t, tsv[0], "comma separated in "+strings.Join(tc.encoded, ", "))
			} else {
				assert.NotContains(t, tsv[0], "comma separated")
			}
			assert.Empty(t, reportsAt(result, prefix+"multi"))
			assert.Empty(t, reportsAt(result, prefix+"scalar"))
			nested := reportsAt(result, prefix+"nested")
			require.Len(t, nested, 1)
			assert.Contains(t, nested[0], "nested array")
			requireValidOutput(t, result)
		})
	}
}

const serializationSource3 = `openapi: 3.2.0
info: {title: t, version: "1"}
paths:
  /a/{simple}/{label}/{matrix}/{labelScalar}/{pathSSV}:
    get:
      parameters:
        - {name: simple, in: path, required: true, explode: true, style: simple, schema: {type: array, items: {type: string}}}
        - {name: label, in: path, required: true, style: label, schema: {type: array, items: {type: string}}}
        - {name: matrix, in: path, required: true, style: matrix, schema: {type: array, items: {type: string}}}
        - {name: labelScalar, in: path, required: true, style: label, schema: {type: string}}
        - {name: pathSSV, in: path, required: true, style: spaceDelimited, schema: {type: array, items: {type: string}}}
        - {name: queryDefault, in: query, schema: {type: array, items: {type: string}}}
        - {name: queryForm, in: query, style: form, explode: true, schema: {type: array, items: {type: string}}}
        - {name: queryCSV, in: query, explode: false, schema: {type: array, items: {type: string}}}
        - {name: querySSV, in: query, style: spaceDelimited, schema: {type: array, items: {type: string}}}
        - {name: queryPipes, in: query, style: pipeDelimited, explode: false, schema: {type: array, items: {type: string}}}
        - {name: querySSVExploded, in: query, style: spaceDelimited, explode: true, schema: {type: array, items: {type: string}}}
        - {name: queryMatrix, in: query, style: matrix, schema: {type: array, items: {type: string}}}
        - {name: queryScalar, in: query, explode: false, schema: {type: string}}
        - {name: X-Simple, in: header, style: simple, explode: true, allowEmptyValue: true, schema: {type: array, items: {type: string}}}
        - {name: X-Form, in: header, style: form, schema: {type: array, items: {type: string}}}
        - {name: emptyReserved, in: query, allowEmptyValue: true, allowReserved: true, deprecated: true, schema: {type: string}}
        - {name: json, in: query, content: {application/json: {schema: {type: array, items: {type: string}}}}}
      responses:
        "200":
          description: ok
          headers:
            X-Plain: {schema: {type: array, items: {type: string}}}
            X-Simple: {style: simple, explode: true, schema: {type: array, items: {type: string}}}
            X-Form: {style: form, schema: {type: array, items: {type: string}}}
`

func TestDowngradeMapsStyleToCollectionFormat(t *testing.T) {
	result := convertSpec(t, serializationSource3, "2.0")
	doc, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	const path = "/a/{simple}/{label}/{matrix}/{labelScalar}/{pathSSV}"
	op := doc.Paths[path].Get
	params := paramsByName(op.Parameters)
	prefix := "paths." + path + ".get."

	for i, tc := range []struct {
		name   string
		format string
		// reports is the text each issue at the parameter must carry, in order.
		reports []string
	}{
		{name: "simple"},
		{name: "label", reports: []string{"written as comma separated"}},
		{name: "matrix", reports: []string{"style 'matrix'"}},
		{name: "labelScalar", reports: []string{"described without it"}},
		{name: "pathSSV", reports: []string{"style 'spaceDelimited'"}},
		{name: "queryDefault", format: "multi"},
		{name: "queryForm", format: "multi"},
		{name: "queryCSV"},
		{name: "querySSV", format: "ssv"},
		{name: "queryPipes", format: "pipes"},
		{name: "querySSVExploded", format: "ssv", reports: []string{"explode: true"}},
		{name: "queryMatrix", reports: []string{"style 'matrix'"}},
		{name: "queryScalar"},
		{name: "X-Simple"},
		{name: "X-Form", reports: []string{"style 'form'"}},
		{name: "emptyReserved", reports: []string{"'allowReserved'", "'deprecated'"}},
	} {
		p := params[tc.name]
		require.NotNil(t, p, tc.name)
		assert.Equal(t, tc.format, p.CollectionFormat, tc.name)
		assert.Empty(t, p.Style, tc.name)
		assert.Nil(t, p.Explode, tc.name)

		issues := reportsAt(result, prefix+"parameters["+strconv.Itoa(i)+"]")
		require.Len(t, issues, len(tc.reports), "%s: %v", tc.name, issues)
		for j, report := range tc.reports {
			assert.Contains(t, issues[j], report, tc.name)
		}
	}
	assert.True(t, params["emptyReserved"].AllowEmptyValue, "OAS 2.0 defines allowEmptyValue for a query parameter")
	assert.False(t, params["X-Simple"].AllowEmptyValue, "OAS 3.x defines allowEmptyValue for a query parameter only")
	assert.Empty(t, params["json"].CollectionFormat)

	headers := op.Responses.Codes["200"].Headers
	for name, report := range map[string]string{"X-Plain": "", "X-Simple": "", "X-Form": "style 'form'"} {
		h := headers[name]
		require.NotNil(t, h, name)
		assert.Empty(t, h.CollectionFormat, name)
		issues := reportsAt(result, prefix+"responses.200.headers."+name)
		if report == "" {
			assert.Empty(t, issues, name)
			continue
		}
		require.Len(t, issues, 1, name)
		assert.Contains(t, issues[0], report, name)
	}
}

// TestCollectionFormatRoundTrips pins that a format OAS 3.x can express comes
// back as it left, whether the parameter is inline or a root definition.
func TestCollectionFormatRoundTrips(t *testing.T) {
	const source = `swagger: "2.0"
info: {title: t, version: "1"}
parameters:
  Shared: {name: shared, in: query, type: array, items: {type: string}, collectionFormat: pipes}
paths:
  /a:
    parameters:
      - {name: level, in: query, type: array, items: {type: string}}
    get:
      parameters:
        - $ref: "#/parameters/Shared"
        - {name: csv, in: query, type: array, items: {type: string}}
        - {name: multi, in: query, type: array, items: {type: string}, collectionFormat: multi}
        - {name: ssv, in: query, type: array, items: {type: string}, collectionFormat: ssv}
      responses: {"200": {description: ok}}
`
	for _, target := range []string{"3.0.3", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			up := convertSpec(t, source, target)
			down, err := ConvertWithOptions(WithParsed(*up.ToParseResult()), WithTargetVersion("2.0"))
			require.NoError(t, err)
			doc, ok := down.Document.(*parser.OAS2Document)
			require.True(t, ok)

			assert.Equal(t, "pipes", doc.Parameters["Shared"].CollectionFormat)
			assert.Empty(t, doc.Paths["/a"].Parameters[0].CollectionFormat, "csv is the OAS 2.0 default")
			params := paramsByName(doc.Paths["/a"].Get.Parameters[1:])
			assert.Empty(t, params["csv"].CollectionFormat)
			assert.Equal(t, "multi", params["multi"].CollectionFormat)
			assert.Equal(t, "ssv", params["ssv"].CollectionFormat)
			requireValidOutput(t, down)
		})
	}
}
