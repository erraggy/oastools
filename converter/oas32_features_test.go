package converter

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
)

// The 3.2 fixed fields now round trip (issue #397), which means they now reach
// conversion targets that have no meaning for them. This package's convention for
// such a field is to report it and leave it in place — detectOAS3SchemaFeatures
// does exactly that for nullable, if, and prefixItems — so these tests assert the
// reporting, not removal.

// oas32FeatureIssues converts the full-field 3.2 fixture to target and returns the
// issue messages mentioning 3.2.
func oas32FeatureIssues(t *testing.T, target string) []string {
	t.Helper()

	result, err := New().Convert("../testdata/oas32-all-fields.yaml", target)
	require.NoError(t, err)

	var messages []string
	for _, issue := range result.Issues {
		if strings.Contains(issue.Message, "OAS 3.2+ only") {
			messages = append(messages, issue.Path+": "+issue.Message)
		}
	}
	return messages
}

// TestDownconvertReportsOAS32Fields covers every fixed field OAS 3.2 added. Before
// this ran, a 3.2 to 3.0 conversion emitted all of them with no warning at all:
// convertOAS3ToOAS3 only bumped the version string.
func TestDownconvertReportsOAS32Fields(t *testing.T) {
	for _, target := range []string{"3.0.3", "3.1.0"} {
		t.Run(target, func(t *testing.T) {
			joined := strings.Join(oas32FeatureIssues(t, target), "\n")

			for _, field := range []string{
				"'$self'",
				"'mediaTypes'",        // Components Object
				"'name'",              // Server Object, including a Link's own
				"'summary'",           // Tag and Response Objects
				"'parent'",            // Tag Object
				"'kind'",              // Tag Object
				"'itemSchema'",        // Media Type Object
				"'itemEncoding'",      // Media Type and Encoding Objects
				"'prefixEncoding'",    // Media Type and Encoding Objects
				"'encoding'",          // nested Encoding Object
				"'dataValue'",         // Example Object
				"'serializedValue'",   // Example Object
				"'deprecated'",        // Security Scheme Object
				"'oauth2MetadataUrl'", // Security Scheme Object
				"'deviceAuthorization'",
				"'deviceAuthorizationUrl'",
				"'defaultMapping'", // Discriminator Object
				"'nodeType'",       // XML Object
				`'in: "querystring"'`,
				"'query'",                // Path Item Object
				"'additionalOperations'", // Path Item Object
			} {
				assert.Contains(t, joined, field,
					"converting to %s should report the 3.2 field %s", target, field)
			}

			assert.Contains(t, joined, "has no equivalent in OAS "+target,
				"the message should name the target version")
		})
	}
}

// TestDownconvertPreservesOAS32Fields pins that the fields are reported rather than
// stripped, matching how detectOAS3SchemaFeatures treats nullable and prefixItems.
// Removing them would make conversion lossy in a way no other field here is.
func TestDownconvertPreservesOAS32Fields(t *testing.T) {
	result, err := New().Convert("../testdata/oas32-all-fields.yaml", "3.1.0")
	require.NoError(t, err)

	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)

	assert.Equal(t, "OtherPet", doc.Components.Schemas["Pet"].Discriminator.DefaultMapping,
		"defaultMapping must survive a 3.x to 3.y conversion, which strips nothing")
	assert.Equal(t, "production", doc.Servers[0].Name,
		"a server name must survive too")
}

// TestDownconvertReportsBare32Methods pins that the 3.2 HTTP methods are reported
// for themselves, not only when something 3.2-only is nested inside them. The walk
// over their contents cannot see the method, so a bare `query` operation converted
// to 3.0 previously produced no warning at all.
func TestDownconvertReportsBare32Methods(t *testing.T) {
	spec := `openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths:
  /pets:
    query:
      operationId: queryPets
      responses:
        "200": {description: OK}
    additionalOperations:
      PURGE:
        operationId: purgePets
        responses:
          "204": {description: No Content}
`
	path := filepath.Join(t.TempDir(), "bare32.yaml")
	require.NoError(t, os.WriteFile(path, []byte(spec), 0o600))

	result, err := New().Convert(path, "3.0.3")
	require.NoError(t, err)

	var joined string
	for _, issue := range result.Issues {
		joined += issue.Path + ": " + issue.Message + "\n"
	}

	assert.Contains(t, joined, "'query' is OAS 3.2+ only",
		"a query operation with no 3.2-only content must still be reported")
	assert.Contains(t, joined, "'additionalOperations' is OAS 3.2+ only",
		"additionalOperations must be reported for itself")
}

// TestConvertToOAS32TargetReportsNothing is the control: the fields are legal at
// 3.2, so converting between 3.2 versions must stay silent about them.
func TestConvertToOAS32TargetReportsNothing(t *testing.T) {
	assert.Empty(t, oas32FeatureIssues(t, "3.2.0"),
		"nothing is lost converting a 3.2 document to 3.2")
}

// TestDownconvertReportsAmbiguousFieldsAtTheirLocation pins where a field is
// reported, not only that its name appears somewhere.
//
// TestDownconvertReportsOAS32Fields checks field names, which is enough for a name
// used once. It is not enough for `name` and `summary`, each of which several
// objects carry: `name` was already reported for the document's own servers, so
// that test passed for the whole time a Link Object's server went unreported.
func TestDownconvertReportsAmbiguousFieldsAtTheirLocation(t *testing.T) {
	for _, target := range []string{"3.0.3", "3.1.0"} {
		t.Run(target, func(t *testing.T) {
			issues := oas32FeatureIssues(t, target)

			for _, want := range []string{
				// name, on each of the two kinds of Server Object
				"servers[0]: 'name'",
				"components.links.petById.server: 'name'",
				"paths./pets.get.responses.200.links.firstPet.server: 'name'",
				// summary, on a Tag and on a Response
				"tags[0]: 'summary'",
				"paths./pets.get.responses.200: 'summary'",
				// the Components section that is itself 3.2-only, and what is inside it:
				// reporting only the container would understate what the target loses
				// nodeType, on a components schema and on an inline one: the schema
				// rules reached components.schemas and the request body alone
				"components.schemas.Pet.properties.tag.xml: 'nodeType'",
				"paths./pets.get.responses.200.content.multipart/form-data.schema.properties.meta.xml: 'nodeType'",
				"components.mediaTypes: 'mediaTypes'",
				"components.mediaTypes.PetStream: 'itemSchema'",
			} {
				// Matched per issue rather than against the joined text: every path here
				// is a prefix of some other path in the document, so a substring search
				// over one blob would let a nested report satisfy its parent's assertion.
				assert.True(t, slices.ContainsFunc(issues, func(issue string) bool {
					return strings.HasPrefix(issue, want+" ")
				}), "converting to %s should report %s at that location; got %v", target, want, issues)
			}
		})
	}
}

// TestDownconvertIssueOrderIsDeterministic pins the ordering.
//
// The section walks range over maps, so the full-field fixture reported these
// issues in four distinct orderings across eight runs. Anything diffing conversion
// output between runs saw changes that were not there.
func TestDownconvertIssueOrderIsDeterministic(t *testing.T) {
	first := oas32FeatureIssues(t, "3.0.3")
	require.NotEmpty(t, first)

	// Repeated rather than compared against a fixed list: the assertion is that the
	// order holds, not that it is any particular order.
	for range 12 {
		assert.Equal(t, first, oas32FeatureIssues(t, "3.0.3"),
			"the same document must report its issues in the same order every run")
	}

	// Asserted on the sort key itself, not the rendered "path: message" line: '.'
	// sorts before ':', so a parent path and its child render out of order while
	// their paths are sorted correctly.
	paths := make([]string, 0, len(first))
	for _, issue := range first {
		path, _, _ := strings.Cut(issue, ": ")
		paths = append(paths, path)
	}
	assert.True(t, slices.IsSortedFunc(paths, docpath.Compare),
		"sorted by path, so the order is predictable and not merely stable: %v", paths)
}

// TestDownconvertWalksInsideTheThreeTwoOnlyOperations pins that a 3.2 field
// nested inside `query` or `additionalOperations` is reported.
//
// detectOAS32PathItemFeatures used to take its operations from
// parser.GetOperations, which is version-aware and omits those two below 3.2.
// This pass runs only when the target is below 3.2, and on a 3.x to 3.x
// conversion the document already carries the target version, so the accessor
// dropped exactly the operations whose contents needed walking: converting to
// 3.1 reported `query` itself but nothing inside it.
//
// The 3.0/3.1 targets are the cases that were broken. 2.0 worked by accident,
// because that path passes the source document, whose version is still 3.2.
func TestDownconvertWalksInsideTheThreeTwoOnlyOperations(t *testing.T) {
	spec := `
openapi: 3.2.0
info: {title: T, version: "1.0.0"}
paths:
  /p:
    get:
      operationId: g
      responses:
        "200": {description: OK, summary: from get}
    query:
      operationId: q
      responses:
        "200": {description: OK, summary: from query}
    additionalOperations:
      PURGE:
        operationId: p
        responses:
          "200": {description: OK, summary: from purge}
`
	dir := t.TempDir()
	path := filepath.Join(dir, "spec.yaml")
	require.NoError(t, os.WriteFile(path, []byte(spec), 0o600))

	for _, target := range []string{"3.0.3", "3.1.0", "2.0"} {
		t.Run(target, func(t *testing.T) {
			result, err := New().Convert(path, target)
			require.NoError(t, err)

			var reported []string
			for _, issue := range result.Issues {
				if strings.Contains(issue.Message, "OAS 3.2+ only") {
					reported = append(reported, issue.Path+": "+issue.Message)
				}
			}
			joined := strings.Join(reported, "\n")

			for _, want := range []string{
				"paths./p.get.responses.200: 'summary'",
				"paths./p.query.responses.200: 'summary'",
				"paths./p.additionalOperations.PURGE.responses.200: 'summary'",
			} {
				assert.Contains(t, joined, want,
					"converting to %s should report the summary nested in that operation", target)
			}
		})
	}
}

// A 3.2 field in a parameter's schema, a header's schema or an encoding's
// header is reported once, at the path the validator names. An OAS 2.0 output
// holds none of the three.
func TestDownconvertReportsParameterAndHeaderSchemas(t *testing.T) {
	const spec = `openapi: 3.2.0
info:
  title: t
  version: "1"
paths:
  /a:
    post:
      parameters:
        - name: q
          in: query
          schema:
            type: string
            xml:
              nodeType: attribute
      requestBody:
        content:
          multipart/form-data:
            schema:
              type: object
            encoding:
              file:
                headers:
                  X-Part:
                    schema:
                      type: string
                      xml:
                        nodeType: attribute
                    examples:
                      e:
                        dataValue: 1
      responses:
        "200":
          description: ok
          headers:
            X-Top:
              schema:
                type: string
                xml:
                  nodeType: attribute
components:
  parameters:
    P:
      name: p
      in: query
      schema:
        properties:
          a:
            xml:
              nodeType: element
  headers:
    H:
      schema:
        xml:
          nodeType: text
`
	all := []string{
		"components.headers.H.schema.xml",
		"components.parameters.P.schema.properties.a.xml",
		"paths./a.post.parameters[0].schema.xml",
		"paths./a.post.requestBody.content.multipart/form-data.encoding.file.headers.X-Part.examples.e",
		"paths./a.post.requestBody.content.multipart/form-data.encoding.file.headers.X-Part.schema.xml",
		"paths./a.post.responses.200.headers.X-Top.schema.xml",
	}
	for target, want := range map[string][]string{"3.1.0": all, "3.0.3": all, "2.0": nil} {
		t.Run(target, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
			require.NoError(t, err)
			result, err := New().ConvertParsed(*parsed, target)
			require.NoError(t, err)

			var got []string
			for _, issue := range result.Issues {
				if strings.Contains(issue.Message, "OAS 3.2+ only") {
					got = append(got, issue.Path)
				}
			}
			slices.Sort(got)
			assert.Equal(t, want, got)
		})
	}
}

// cyclicEncoding returns an Encoding Object whose nested encodings all lead back
// to it, so the graph is a cycle that branches `cycling` ways at every step.
//
// Hand-built because no parsed document can reach the same Encoding Object twice.
// Encoding is not a referenceable component, and the two routes that could share
// a pointer do not: `$ref` resolution and YAML aliases each produce a copy.
// Convert takes the caller's document.
func cyclicEncoding(cycling int) *parser.Encoding {
	enc := &parser.Encoding{}
	nested := make(map[string]*parser.Encoding, cycling)
	for i := range cycling {
		nested[string(rune('a'+i))] = enc
	}
	enc.Encoding = nested
	return enc
}

// TestDetectOAS32EncodingFeaturesTerminatesOnACycle pins the visited set. The
// depth bound alone does not contain a cycle whose encoding nests more than once,
// because the walk branches and goes exponential in depth long before the bound
// is reached; removing the set hangs this rather than failing it.
//
// The validator carries three more Encoding walks with the same shape, pinned by
// TestEncodingWalksTerminateOnACycle. Nothing in the type system connects the
// four.
func TestDetectOAS32EncodingFeaturesTerminatesOnACycle(t *testing.T) {
	for _, cycling := range []int{1, 2, 3} {
		var reported []string
		report := func(at *docpath.Path, field string, _ bool) {
			reported = append(reported, at.String()+": "+field)
		}
		var at docpath.Path
		at.Field("content.x")

		done := make(chan struct{})
		go func() {
			defer close(done)
			New().detectOAS32EncodingFeatures(cyclicEncoding(cycling), &at, parser.OASVersion310, report, nil, 0)
		}()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Fatalf("fan-out %d: the walk did not terminate; the visited set is gone", cycling)
		}

		assert.Equal(t, []string{"content.x: encoding"}, reported,
			"fan-out %d: the encoding should be reported once however many nested keys lead back to it", cycling)
	}
}

// TestDetectOAS32EncodingFeaturesStopsAtTheDepthBound pins the bound, which the
// visited set does not subsume: a chain of distinct encodings repeats nothing, so
// only the counter stops it.
func TestDetectOAS32EncodingFeaturesStopsAtTheDepthBound(t *testing.T) {
	const links = maxEncodingNestingDepth + 150

	head := &parser.Encoding{}
	current := head
	for range links - 1 {
		next := &parser.Encoding{}
		current.Encoding = map[string]*parser.Encoding{"next": next}
		current = next
	}

	var reported int
	report := func(*docpath.Path, string, bool) { reported++ }
	var at docpath.Path
	at.Field("content.x")
	New().detectOAS32EncodingFeatures(head, &at, parser.OASVersion310, report, nil, 0)

	// Every link but the last holds a nested encoding to report, and the head
	// sits at depth 0, so the bound admits one more link than it names.
	assert.Equal(t, maxEncodingNestingDepth+1, reported,
		"the walk should stop at the nesting bound rather than following all %d links", links)
}

// cleanSchemaTree returns a schema holding width properties, each with nested
// schemas in several keywords, none of which uses a 3.2 field, and the number
// of schemas in it.
func cleanSchemaTree(width int) (*parser.Schema, int) {
	root := &parser.Schema{Type: "object", Properties: make(map[string]*parser.Schema, width)}
	for i := range width {
		root.Properties[fmt.Sprintf("p%d.x", i)] = &parser.Schema{
			Type:  "array",
			Items: &parser.Schema{Type: "string"},
			AllOf: []*parser.Schema{{Type: "string"}, {MinLength: new(int)}},
			Not:   &parser.Schema{Type: "null"},
		}
	}
	return root, 1 + 5*width
}

// oas32CleanCounts holds how many of each kind of position cleanOAS32Document
// builds. A schema tree of width w holds 1+5*w schemas.
type oas32CleanCounts struct {
	componentWidth  int
	bodyWidth       int
	pathItemParams  int
	operationParams int
	paramContent    int
	responseHeaders int
	headerContent   int
	responseMedia   int
	bodyMedia       int
	encodings       int
}

// cleanOAS32Document builds a document holding the positions counts names, none
// of which uses a 3.2 field. Each kind sits where no other kind's count changes
// it.
func cleanOAS32Document(counts oas32CleanCounts) *parser.OAS3Document {
	mediaTypes := func(n int) map[string]*parser.MediaType {
		content := make(map[string]*parser.MediaType, n)
		for i := range n {
			content[fmt.Sprintf("text/x-%d", i)] = &parser.MediaType{}
		}
		return content
	}
	parameters := func(n int) []*parser.Parameter {
		params := make([]*parser.Parameter, n)
		for i := range params {
			params[i] = &parser.Parameter{Name: fmt.Sprintf("p%d", i), In: "query"}
		}
		return params
	}

	headers := map[string]*parser.Header{"X-Content": {Content: mediaTypes(counts.headerContent)}}
	for i := range counts.responseHeaders {
		headers[fmt.Sprintf("X-%d", i)] = &parser.Header{}
	}
	encodings := make(map[string]*parser.Encoding, counts.encodings)
	for i := range counts.encodings {
		encodings[fmt.Sprintf("part%d", i)] = &parser.Encoding{ContentType: "text/plain"}
	}
	component, _ := cleanSchemaTree(counts.componentWidth)
	body, _ := cleanSchemaTree(counts.bodyWidth)

	return &parser.OAS3Document{
		Paths: parser.Paths{
			"/items": &parser.PathItem{
				Parameters: parameters(counts.pathItemParams),
				Get: &parser.Operation{
					Parameters: append(parameters(counts.operationParams),
						&parser.Parameter{Name: "c", In: "query", Content: mediaTypes(counts.paramContent)}),
					Responses: &parser.Responses{Codes: map[string]*parser.Response{
						"200": {Description: "ok", Headers: headers, Content: mediaTypes(counts.responseMedia)},
					}},
				},
				Post: &parser.Operation{RequestBody: &parser.RequestBody{Content: mediaTypes(counts.bodyMedia)}},
				Put: &parser.Operation{RequestBody: &parser.RequestBody{Content: map[string]*parser.MediaType{
					"multipart/form-data": {Encoding: encodings},
				}}},
				Patch: &parser.Operation{RequestBody: &parser.RequestBody{Content: map[string]*parser.MediaType{
					"application/json": {Schema: body},
				}}},
			},
		},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{"Clean": component}},
	}
}

// A path is written out only for an issue, so walking schemas, parameters,
// headers, media types and encodings that report nothing costs no allocation
// each. Each case adds positions of one kind alone, so writing a path for that
// kind adds at least one allocation per position added.
func TestDetectOAS32FeaturesWritesNoPathForCleanPositions(t *testing.T) {
	tests := []struct {
		name string
		set  func(*oas32CleanCounts, int)
		// per is the number of positions one unit of the count adds.
		per int
	}{
		{"schemas in a component", func(c *oas32CleanCounts, n int) { c.componentWidth = n }, 5},
		{"schemas in a request body", func(c *oas32CleanCounts, n int) { c.bodyWidth = n }, 5},
		{"path item parameters", func(c *oas32CleanCounts, n int) { c.pathItemParams = n }, 1},
		{"operation parameters", func(c *oas32CleanCounts, n int) { c.operationParams = n }, 1},
		{"parameter content media types", func(c *oas32CleanCounts, n int) { c.paramContent = n }, 1},
		{"response headers", func(c *oas32CleanCounts, n int) { c.responseHeaders = n }, 1},
		{"header content media types", func(c *oas32CleanCounts, n int) { c.headerContent = n }, 1},
		{"response media types", func(c *oas32CleanCounts, n int) { c.responseMedia = n }, 1},
		{"request body media types", func(c *oas32CleanCounts, n int) { c.bodyMedia = n }, 1},
		{"encodings", func(c *oas32CleanCounts, n int) { c.encodings = n }, 1},
	}
	// Each case adds this many positions to a fixture holding 10 units of
	// every kind.
	const small, added = 10, 100
	base := oas32CleanCounts{
		componentWidth: small, bodyWidth: small, pathItemParams: small, operationParams: small,
		paramContent: small, responseHeaders: small, headerContent: small,
		responseMedia: small, bodyMedia: small, encodings: small,
	}
	c := New()
	allocs := func(t *testing.T, counts oas32CleanCounts) float64 {
		t.Helper()
		doc := cleanOAS32Document(counts)
		var issues []ConversionIssue
		n := testing.AllocsPerRun(10, func() {
			result := &ConversionResult{TargetVersion: "3.1.0"}
			c.detectOAS32Features(doc, result)
			issues = result.Issues
		})
		require.Empty(t, issues)
		return n
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			grown := base
			tt.set(&grown, small+added/tt.per)
			// The schema cases grow the walk's visited set a few times as
			// it fills, which the bound leaves room for.
			growth := allocs(t, grown) - allocs(t, base)
			assert.Less(t, growth, float64(added)/10, "%d positions added", added)
		})
	}
}

// The path written for a nested schema spells each keyword the way the rest
// of the converter does: a key after its keyword and a dot however it is
// spelled, a single schema-or-bool schema as the keyword alone, and a tuple
// element and a list element with their position.
func TestDetectOAS32FeaturesSpellsNestedPaths(t *testing.T) {
	tests := []struct {
		name string
		spec string
		want []string
	}{
		{
			name: "empty and dotted keys",
			spec: `openapi: 3.2.0
info:
  title: t
  version: "1"
paths: {}
components:
  schemas:
    a.b:
      properties:
        "":
          xml:
            nodeType: element
        c.d:
          patternProperties:
            "^x\\.":
              xml:
                nodeType: text
`,
			want: []string{
				"components.schemas.a.b.properties..xml",
				`components.schemas.a.b.properties.c.d.patternProperties.^x\..xml`,
			},
		},
		{
			name: "items as one schema and as a tuple",
			spec: `openapi: 3.2.0
info:
  title: t
  version: "1"
paths:
  /p:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                properties:
                  one:
                    items:
                      xml:
                        nodeType: element
                  tuple:
                    items:
                      - type: string
                      - xml:
                          nodeType: attribute
                    prefixItems:
                      - discriminator:
                          propertyName: k
                          defaultMapping: "#/components/schemas/X"
`,
			want: []string{
				"paths./p.get.responses.200.content.application/json.schema.properties.one.items.xml",
				"paths./p.get.responses.200.content.application/json.schema.properties.tuple.items[1].xml",
				"paths./p.get.responses.200.content.application/json.schema.properties.tuple.prefixItems[0].discriminator",
			},
		},
		{
			name: "single subschemas under a webhook",
			spec: `openapi: 3.2.0
info:
  title: t
  version: "1"
webhooks:
  ev.t:
    post:
      requestBody:
        content:
          text/plain:
            schema:
              not:
                xml:
                  nodeType: cdata
              if:
                contentSchema:
                  xml:
                    nodeType: element
`,
			want: []string{
				"webhooks.ev.t.post.requestBody.content.text/plain.schema.if.contentSchema.xml",
				"webhooks.ev.t.post.requestBody.content.text/plain.schema.not.xml",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			result, err := New().ConvertParsed(*parsed, "3.1.0")
			require.NoError(t, err)

			var paths []string
			for _, issue := range result.Issues {
				if strings.Contains(issue.Message, "is OAS 3.2+ only") {
					paths = append(paths, issue.Path)
				}
			}
			assert.Equal(t, tt.want, paths)
		})
	}
}

// TestDownconvertReportsCallbackFields covers inline, nested and component callbacks.
func TestDownconvertReportsCallbackFields(t *testing.T) {
	spec := `openapi: 3.2.0
info: {title: T, version: "1"}
paths:
  /a:
    post:
      callbacks:
        done:
          '{$request.body#/url}':
            post:
              requestBody:
                content:
                  application/json:
                    schema: {type: object, xml: {nodeType: element}}
              callbacks:
                again:
                  '{$request.body#/next}':
                    post:
                      responses:
                        "200": {description: OK, summary: Nested}
              responses:
                "200": {description: OK, summary: Done}
      responses:
        "200": {description: OK, summary: Accepted}
components:
  callbacks:
    C:
      '{$request.body#/url}':
        post:
          responses:
            "200": {description: OK, summary: Done}
`
	path := filepath.Join(t.TempDir(), "callbacks.yaml")
	require.NoError(t, os.WriteFile(path, []byte(spec), 0o600))
	for _, target := range []string{"2.0", "3.0.3", "3.1.0", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			result, err := New().Convert(path, target)
			require.NoError(t, err)
			var found []string
			for _, issue := range result.Issues {
				if strings.Contains(issue.Message, "OAS 3.2+ only") {
					field, _, _ := strings.Cut(issue.Message, " is OAS 3.2+ only")
					found = append(found, issue.Path+": "+field)
				}
			}
			if target == "3.2.0" {
				assert.Empty(t, found)
				return
			}
			if target == "2.0" {
				assert.Equal(t, []string{"paths./a.post.responses.200: 'summary'"}, found)
				return
			}
			assert.ElementsMatch(t, []string{
				"paths./a.post.responses.200: 'summary'",
				"paths./a.post.callbacks.done.{$request.body#/url}.post.requestBody.content.application/json.schema.xml: 'nodeType'",
				"paths./a.post.callbacks.done.{$request.body#/url}.post.responses.200: 'summary'",
				"paths./a.post.callbacks.done.{$request.body#/url}.post.callbacks.again.{$request.body#/next}.post.responses.200: 'summary'",
				"components.callbacks.C.{$request.body#/url}.post.responses.200: 'summary'",
			}, found)
		})
	}
}

// A servers list sits on a Path Item and on an Operation as well as on the root.
func TestDownconvertReportsServerNames(t *testing.T) {
	spec := `openapi: 3.2.0
info: {title: T, version: "1"}
servers:
  - {url: "https://a.example.com", name: root}
paths:
  /p:
    servers:
      - {url: "https://b.example.com"}
      - {url: "https://c.example.com", name: item}
    get:
      servers:
        - {url: "https://d.example.com", name: op}
      callbacks:
        done:
          '{$request.body#/url}':
            servers:
              - {url: "https://e.example.com", name: callback}
            post:
              servers:
                - {url: "https://f.example.com", name: callback op}
              responses: {"200": {description: ok}}
      responses: {"200": {description: ok}}
webhooks:
  w:
    servers:
      - {url: "https://g.example.com", name: hook}
    post:
      responses: {"200": {description: ok}}
components:
  pathItems:
    I:
      servers:
        - {url: "https://h.example.com", name: shared}
      get:
        responses: {"200": {description: ok}}
`
	path := filepath.Join(t.TempDir(), "servers.yaml")
	require.NoError(t, os.WriteFile(path, []byte(spec), 0o600))

	reported := func(t *testing.T, target string) []string {
		t.Helper()
		result, err := New().Convert(path, target)
		require.NoError(t, err)
		var paths []string
		for _, issue := range result.Issues {
			if strings.HasPrefix(issue.Message, "'name' is OAS 3.2+ only") {
				assert.Equal(t, SeverityWarning, issue.Severity)
				paths = append(paths, issue.Path)
			}
		}
		return paths
	}

	for _, target := range []string{"3.0.3", "3.1.0"} {
		t.Run(target, func(t *testing.T) {
			assert.ElementsMatch(t, []string{
				"servers[0]",
				"paths./p.servers[1]",
				"paths./p.get.servers[0]",
				"paths./p.get.callbacks.done.{$request.body#/url}.servers[0]",
				"paths./p.get.callbacks.done.{$request.body#/url}.post.servers[0]",
				"webhooks.w.servers[0]",
				"components.pathItems.I.servers[0]",
			}, reported(t, target))
		})
	}
	for _, target := range []string{"2.0", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			assert.Empty(t, reported(t, target))
		})
	}
}

// Unlike callback recursion, each top-level use of a shared Go path item
// has its own location in the converted document.
func TestDownconvertReportsSharedPathItemLocations(t *testing.T) {
	item := &parser.PathItem{Get: &parser.Operation{Responses: &parser.Responses{
		Codes: map[string]*parser.Response{"200": {Description: "ok", Summary: "S"}},
	}}}
	doc := &parser.OAS3Document{
		OpenAPI: "3.2.0", OASVersion: parser.OASVersion320,
		Info:  &parser.Info{Title: "t", Version: "1"},
		Paths: parser.Paths{"/a": item, "/b": item},
	}
	result, err := New().ConvertParsed(parser.ParseResult{
		Document: doc, Version: "3.2.0", OASVersion: parser.OASVersion320,
	}, "2.0")
	require.NoError(t, err)

	var found []string
	for _, issue := range result.Issues {
		if strings.Contains(issue.Message, "'summary' is OAS 3.2+ only") {
			found = append(found, issue.Path)
		}
	}
	assert.Equal(t, []string{"paths./a.get.responses.200", "paths./b.get.responses.200"}, found)
	converted, ok := result.Document.(*parser.OAS2Document)
	require.True(t, ok)
	assert.Contains(t, converted.Paths, "/a")
	assert.Contains(t, converted.Paths, "/b")
}

// A hand-built callback graph can share path items or point back to itself.
// The same field must be reported once, at the first deterministic location.
func TestDetectOAS32CallbackGraph(t *testing.T) {
	item := &parser.PathItem{Query: &parser.Operation{}}
	loop := parser.Callback{"a": item, "b": item, "nil": nil}
	item.Query.Callbacks = map[string]*parser.Callback{"loop": &loop}
	callback := parser.Callback{"z": item, "a": item}
	callbacks := map[string]*parser.Callback{"z": &callback, "a": &callback, "nil": nil}
	var reported []string
	var at docpath.Path
	done := make(chan struct{})
	go func() {
		defer close(done)
		New().detectOAS32CallbackFeatures(callbacks, &at, parser.OASVersion310,
			func(at *docpath.Path, field string, _ bool) { reported = append(reported, at.String()+": "+field) },
			make(map[*parser.PathItem]bool), 0)
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("callback graph traversal did not terminate")
	}
	assert.Equal(t, []string{"callbacks.a.a: query"}, reported)
	assert.Empty(t, at.String())
}

// Distinct path items need a separate depth guard even with a visited set.
func TestDetectOAS32CallbackDepth(t *testing.T) {
	head := &parser.PathItem{Query: &parser.Operation{}}
	current := head
	for range maxOAS32PathItemNestingDepth + 50 {
		next := &parser.PathItem{Query: &parser.Operation{}}
		callback := parser.Callback{"next": next}
		current.Query.Callbacks = map[string]*parser.Callback{"next": &callback}
		current = next
	}
	var at docpath.Path
	var count int
	New().detectOAS32PathItemFeatures(head, &at, parser.OASVersion310,
		func(_ *docpath.Path, _ string, _ bool) { count++ }, make(map[*parser.PathItem]bool), 0)
	assert.Equal(t, maxOAS32PathItemNestingDepth+1, count)
	assert.Empty(t, at.String())
}
