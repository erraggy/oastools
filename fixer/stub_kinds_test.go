package fixer

import (
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// missingKinds names a component of every kind and defines none of them. Each
// kind is named from every place the document has for it.
const missingKinds = `openapi: VERSION
info: {title: t, version: "1"}
paths:
  /a:
    post:
      parameters:
        - $ref: "#/components/parameters/P"
        - name: q
          in: query
          schema: {type: string}
          examples:
            p: {$ref: "#/components/examples/OfParameter"}
      requestBody: {$ref: "#/components/requestBodies/Body"}
      callbacks:
        called: {$ref: "#/components/callbacks/Called"}
      responses:
        "200":
          description: ok
          headers:
            X-Limit: {$ref: "#/components/headers/Limit"}
            X-Own:
              schema: {type: string}
              examples:
                h: {$ref: "#/components/examples/OfHeader"}
          links:
            next: {$ref: "#/components/links/Next"}
          content:
            application/json:
              schema: {type: object}
              examples:
                e: {$ref: "#/components/examples/OfMedia"}
    put:
      requestBody:
        content:
          multipart/form-data:
            schema: {type: object, properties: {part: {type: string}}}
            encoding:
              part:
                headers:
                  X-Part: {$ref: "#/components/headers/Part"}
      responses:
        "200": {$ref: "#/components/responses/Done"}
`

// writtenAs is the document as YAML writes it.
func writtenAs(t *testing.T, result *FixResult) string {
	t.Helper()
	text, err := result.ToParseResult().MarshalOrderedYAML()
	require.NoError(t, err)
	return string(text)
}

// errorPaths lists where the validator finds fault with a document, read again
// from the text it is written as.
func errorPaths(t *testing.T, text string) []string {
	t.Helper()
	result, err := validator.New().ValidateParsed(parseText(t, text))
	require.NoError(t, err)
	paths := make([]string, 0, len(result.Errors))
	for _, issue := range result.Errors {
		paths = append(paths, issue.Path)
	}
	return paths
}

// A stub is added for each kind whose Object needs no field the fixer would have
// to make up. A parameter needs a name and a place, and a link an operation, so a
// reference to one of those stands and is still reported.
func TestAStubIsAddedForEachKindThatNeedsNothingMadeUp(t *testing.T) {
	tests := []struct {
		version string
		more    string
		want    []string
		left    []string
	}{
		{
			version: "3.0.3",
			// OAS 3.0 has no components.pathItems for a stub to go to.
			more: "  /b: {$ref: \"#/components/pathItems/Shared\"}\n",
			left: []string{"paths./a.post.parameters[0]", "paths./a.post.responses.200.links.next", "paths./b"},
		},
		{
			version: "3.1.0",
			more: "  /b: {$ref: \"#/components/pathItems/Shared\"}\n" +
				"webhooks:\n  hook: {$ref: \"#/components/pathItems/Hook\"}\n",
			want: []string{"components.pathItems.Hook", "components.pathItems.Shared"},
			left: []string{"paths./a.post.parameters[0]", "paths./a.post.responses.200.links.next"},
		},
		{
			version: "3.2.0",
			more:    "  /b: {$ref: \"#/components/pathItems/Shared\"}\n",
			want:    []string{"components.pathItems.Shared"},
			left:    []string{"paths./a.post.parameters[0]", "paths./a.post.responses.200.links.next"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.version, func(t *testing.T) {
			source := strings.Replace(missingKinds, "VERSION", tt.version, 1) + tt.more
			result := fixWith(t, source, WithEnabledFixes(FixTypeStubMissingRef))

			want := append([]string{
				"components.responses.Done",
				"components.requestBodies.Body",
				"components.headers.Limit",
				"components.headers.Part",
				"components.examples.OfHeader",
				"components.examples.OfMedia",
				"components.examples.OfParameter",
				"components.callbacks.Called",
			}, tt.want...)
			assert.Equal(t, want, fixPaths(result))

			components := result.Document.(*parser.OAS3Document).Components
			require.NotNil(t, components)
			assert.Equal(t, &parser.RequestBody{Content: map[string]*parser.MediaType{"*/*": {}}}, components.RequestBodies["Body"])
			assert.Equal(t, &parser.Header{Schema: &parser.Schema{}}, components.Headers["Limit"])
			assert.Equal(t, &parser.Example{}, components.Examples["OfMedia"])
			assert.Equal(t, &parser.Callback{}, components.Callbacks["Called"])
			assert.Empty(t, components.Parameters)
			assert.Empty(t, components.Links)
			assert.Len(t, components.PathItems, len(tt.want))

			text := writtenAs(t, result)
			assert.Equal(t, tt.left, errorPaths(t, text))

			again := fixWith(t, text, WithEnabledFixes(FixTypeStubMissingRef))
			assert.Zero(t, again.FixCount, "a second run finds every stub")
		})
	}
}

func TestAStubSaysWhichReferenceItIsFor(t *testing.T) {
	source := strings.Replace(missingKinds, "VERSION", "3.1.0", 1) +
		"  /b: {$ref: \"#/components/pathItems/Shared\"}\n"
	result := fixWith(t, source, WithEnabledFixes(FixTypeStubMissingRef))

	said := map[string]string{}
	for _, fix := range result.Fixes {
		assert.Equal(t, FixTypeStubMissingRef, fix.Type)
		assert.Nil(t, fix.Before)
		assert.NotNil(t, fix.After)
		said[fix.Path] = fix.Description
	}
	for path, want := range map[string]string{
		"components.responses.Done":     "Created stub response for missing reference #/components/responses/Done",
		"components.requestBodies.Body": "Created stub request body for missing reference #/components/requestBodies/Body",
		"components.headers.Limit":      "Created stub header for missing reference #/components/headers/Limit",
		"components.examples.OfMedia":   "Created stub example for missing reference #/components/examples/OfMedia",
		"components.callbacks.Called":   "Created stub callback for missing reference #/components/callbacks/Called",
		"components.pathItems.Shared":   "Created stub path item for missing reference #/components/pathItems/Shared",
	} {
		assert.Equal(t, want, said[path])
	}
}

// The entries a document has are left alone, a callback written as a reference
// to another one among them, and an entry written with no value is filled.
func TestAStubIsAddedOnlyForWhatIsMissing(t *testing.T) {
	result := fixWith(t, `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      requestBody: {$ref: "#/components/requestBodies/Body"}
      callbacks:
        direct: {$ref: "#/components/callbacks/Direct"}
        alias: {$ref: "#/components/callbacks/Alias"}
        encoded: {$ref: "#%2Fcomponents%2Fcallbacks%2FAlias"}
      responses:
        "200":
          description: ok
          headers:
            X-A: {$ref: "#/components/headers/Blank"}
            X-B: {$ref: "#/components/headers/Chained"}
            X-C: {$ref: "#/components/headers/L%69mit"}
components:
  requestBodies:
    Body: {content: {text/plain: {schema: {type: string}}}}
  callbacks:
    Direct: {"http://h": {post: {responses: {"200": {description: d}}}}}
    Alias: {$ref: "#/components/callbacks/Gone"}
  headers:
    Blank:
    Chained: {$ref: "#/components/headers/End"}
    Limit: {schema: {type: integer}}
`, WithEnabledFixes(FixTypeStubMissingRef))

	assert.Equal(t, []string{
		"components.headers.Blank",
		"components.headers.End",
		"components.callbacks.Gone",
	}, fixPaths(result))
	assert.Empty(t, errorPaths(t, writtenAs(t, result)))
}

// A document built in Go may hold a callback's name with no reference under it.
// A stub beside it would be a second entry of that name, which no document can be
// written with.
func TestNoStubIsAddedBesideACallbackReferenceOfThatName(t *testing.T) {
	doc := &parser.OAS3Document{
		OpenAPI: "3.1.0", OASVersion: parser.OASVersion310, Info: &parser.Info{Title: "t", Version: "1"},
		Paths: parser.Paths{"/a": {Post: &parser.Operation{
			CallbackRefs: map[string]*parser.Reference{"c": {Ref: "#/components/callbacks/Called"}},
			Responses:    &parser.Responses{Codes: map[string]*parser.Response{"200": {Description: "ok"}}},
		}}},
		Components: &parser.Components{CallbackRefs: map[string]*parser.Reference{"Called": nil}},
	}
	result, err := FixWithOptions(WithEnabledFixes(FixTypeStubMissingRef),
		WithParsed(parser.ParseResult{Document: doc, OASVersion: parser.OASVersion310, Version: "3.1.0"}))
	require.NoError(t, err)
	assert.Empty(t, result.Fixes)
}

// A component name OAS 3.x does not allow is one no stub can go under: the
// document would trade an error for another, or keep both, since a "/" ends the
// name of the component a reference leads to.
func TestNoStubIsAddedUnderANameNoComponentMayHave(t *testing.T) {
	source := `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          headers:
            X-A: {$ref: "#/components/headers/Rate Limit"}
            X-B: {$ref: "#/components/headers/gone/schema"}
            X-C: {$ref: "#/components/headers/a~1b"}
            X-D: {$ref: "#/components/headers/"}
            X-E: {$ref: "#/components/examples/OtherKind"}
            X-F: {$ref: "other.yaml#/components/headers/There"}
`
	result := fixWith(t, source, WithEnabledFixes(FixTypeStubMissingRef))
	assert.Empty(t, result.Fixes)
	assert.Nil(t, result.Document.(*parser.OAS3Document).Components)
}

// A reference may percent-encode a name OAS 3.x allows. The stub goes where the
// validator follows the reference to, once for every spelling of it, and not under
// a name that is reached only by decoding twice.
func TestAStubGoesWhereAnEncodedReferenceLeads(t *testing.T) {
	result := fixWith(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          headers:
            X-A: {$ref: "#/components/headers/Rate%2DLimit"}
            X-B: {$ref: "#/components/headers/Rate-Limit"}
            X-F: {$ref: "#/components/headers/Only%2DEncoded"}
            X-C: {$ref: "#%2Fcomponents%2Fheaders%2FR%61te-Limit"}
            X-D: {$ref: "#%2Fcomponents%2Fheaders%2FTwice%252DEncoded"}
            X-E: {$ref: "#/components/headers/Also%252DTwice"}
`, WithEnabledFixes(FixTypeStubMissingRef))

	assert.Equal(t, []string{"components.headers.Rate-Limit", "components.headers.Only-Encoded"}, fixPaths(result))
	assert.Equal(t, []string{
		"paths./a.get.responses.200.headers.X-D",
		"paths./a.get.responses.200.headers.X-E",
	}, errorPaths(t, writtenAs(t, result)))
}

// An entry under the name as a reference writes it is what the reference leads to,
// though OAS 3.x does not allow the name and the entry has no value of its own.
func TestNoStubIsAddedBesideAnEntryOfTheNameAsWritten(t *testing.T) {
	result := fixWith(t, `openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    post:
      callbacks:
        written: {$ref: "#/components/callbacks/As%2DWritten"}
        decoded: {$ref: "#/components/callbacks/De%63oded"}
      responses:
        "200":
          description: ok
          headers: {X-A: {$ref: "#/components/headers/Bl%61nk"}}
components:
  callbacks:
    As%2DWritten: {$ref: "#/components/callbacks/End"}
    Decoded: {$ref: "#/components/callbacks/End"}
    End: {}
  headers:
    Bl%61nk:
`, WithEnabledFixes(FixTypeStubMissingRef))
	assert.Empty(t, result.Fixes)
}

// OAS 2.0 shares parameters besides definitions and responses, and a parameter
// is not stubbed there either.
func TestNoStubIsAddedForAnOAS2Parameter(t *testing.T) {
	source := `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{$ref: "#/parameters/Gone"}]
      responses: {"200": {description: ok}}
`
	result := fixWith(t, source, WithEnabledFixes(FixTypeStubMissingRef))
	assert.Empty(t, result.Fixes)
	assert.Equal(t, []string{"paths./a.get.parameters[0]"}, errorPaths(t, source))
}

// The stub for a request body takes any body, as the stub for a schema takes
// any value.
func TestAStubOfOneKindIsNotSharedBetweenNames(t *testing.T) {
	result := fixWith(t, `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    put:
      requestBody: {$ref: "#/components/requestBodies/A"}
      responses: {"200": {description: ok}}
    post:
      requestBody: {$ref: "#/components/requestBodies/B"}
      responses: {"200": {description: ok}}
`, WithEnabledFixes(FixTypeStubMissingRef))

	bodies := result.Document.(*parser.OAS3Document).Components.RequestBodies
	require.Len(t, bodies, 2)
	bodies["A"].Content["application/json"] = &parser.MediaType{}
	assert.Len(t, bodies["B"].Content, 1)
}

// A stub for a name that holds a "/" says the reference that reaches it, and a
// document that needs no stub of a kind gets no map for that kind, which would be
// written as an empty object.
func TestAStubAddsOnlyTheMapItGoesInto(t *testing.T) {
	result := fixWith(t, `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses: {"200": {$ref: "#/responses/a~1b"}}
`, WithEnabledFixes(FixTypeStubMissingRef))

	require.Len(t, result.Fixes, 1)
	assert.Equal(t, "Created stub response for missing reference #/responses/a~1b", result.Fixes[0].Description)
	doc := result.Document.(*parser.OAS2Document)
	assert.Contains(t, doc.Responses, "a/b")
	assert.Nil(t, doc.Definitions)
}
