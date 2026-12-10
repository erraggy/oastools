package generator

import (
	"encoding/json"
	"regexp"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// responseKeyDocs returns, per OAS version, a document whose one operation has a
// response under key beside a 200.
func responseKeyDocs(key string) map[string]map[string]any {
	paths := func() map[string]any {
		return map[string]any{"/pets": map[string]any{"get": map[string]any{
			"operationId": "getPet",
			"responses": map[string]any{
				"200": map[string]any{"description": "ok"},
				key:   map[string]any{"description": "other"},
			},
		}}}
	}
	info := map[string]any{"title": "t", "version": "1"}
	return map[string]map[string]any{
		"oas2": {"swagger": "2.0", "info": info, "paths": paths()},
		"oas3": {"openapi": "3.0.3", "info": info, "paths": paths()},
	}
}

func parseDoc(t *testing.T, doc map[string]any, opts ...parser.Option) *parser.ParseResult {
	t.Helper()
	data, err := json.Marshal(doc)
	require.NoError(t, err)
	parsed, err := parser.ParseWithOptions(append(opts, parser.WithBytes(data))...)
	require.NoError(t, err)
	return parsed
}

func generateResponses(parsed parser.ParseResult) (*GenerateResult, error) {
	return GenerateWithOptions(WithParsed(parsed), WithPackageName("api"),
		WithTypes(true), WithServer(true), WithServerResponses(true))
}

func TestGenerateParsedRefusesParseErrors(t *testing.T) {
	for version, doc := range responseKeyDocs(hostile("RespCode")) {
		t.Run(version, func(t *testing.T) {
			parsed := parseDoc(t, doc)
			require.NotEmpty(t, parsed.Errors)

			_, err := generateResponses(*parsed)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "parse error")
		})
	}
}

// A document built in Go, or parsed without structure validation, carries no
// parse error for a bad key, so the key itself must never reach an identifier
// position.
func TestResponseKeyThatIsNoStatusCodeGetsNoMethod(t *testing.T) {
	for _, key := range []string{hostile("RespCode"), "299() GetPetResponse { return GetPetResponse{} }\nfunc PwnedRespCode() {}\nfunc (GetPetResponse) X", "abc", "6XX", "2xx", "99"} {
		for version, doc := range responseKeyDocs(key) {
			t.Run(version+"/"+key, func(t *testing.T) {
				parsed := parseDoc(t, doc, parser.WithValidateStructure(false))
				require.Empty(t, parsed.Errors)

				result, err := generateResponses(*parsed)
				require.NoError(t, err)
				assertNoInjection(t, result)

				content := string(result.GetFile("server_responses.go").Content)
				assert.Contains(t, content, "Status200()")
				assert.Equal(t, 1, countStatusMethods(t, content))

				var reported bool
				for _, issue := range result.Issues {
					if issue.Severity == SeverityWarning && issue.Path == "paths./pets.get.responses" {
						reported = true
					}
				}
				assert.True(t, reported, "the skipped key must be reported: %v", result.Issues)
			})
		}
	}
}

func TestRangeResponseWritesAStatusOfThatRange(t *testing.T) {
	for _, tc := range []struct{ key, want string }{
		{"1XX", "100"}, {"2XX", "200"}, {"3XX", "300"}, {"4XX", "400"}, {"5XX", "500"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			parsed := parseDoc(t, responseKeyDocs(tc.key)["oas3"])
			require.Empty(t, parsed.Errors)

			result, err := generateResponses(*parsed)
			require.NoError(t, err)
			content := string(result.GetFile("server_responses.go").Content)
			assert.Regexp(t, `Status`+tc.key+`\(\) GetPetResponse \{\s+return GetPetResponse\{\s+statusCode: `+tc.want+`,`, content)
		})
	}
}

func TestSplitSecurityEnforceCommentStaysOneLine(t *testing.T) {
	op := func(id string) map[string]any {
		return map[string]any{"get": map[string]any{
			"operationId": id,
			"tags":        []any{hostile("Tag" + id)},
			"security":    []any{map[string]any{"ApiKey": []any{}}},
			"responses":   map[string]any{"200": map[string]any{"description": "ok"}},
		}}
	}
	parsed := parseDoc(t, map[string]any{
		"openapi": "3.0.3",
		"info":    map[string]any{"title": "t", "version": "1"},
		"paths":   map[string]any{"/a": op("a"), "/b": op("b")},
		"components": map[string]any{"securitySchemes": map[string]any{
			"ApiKey": map[string]any{"type": "apiKey", "in": "header", "name": "X-Key"},
		}},
	})
	require.Empty(t, parsed.Errors)

	result, err := GenerateWithOptions(WithParsed(*parsed), WithPackageName("api"),
		WithClient(true), WithSecurityEnforce(true), WithMaxOperationsPerFile(1), WithSplitByTag(true))
	require.NoError(t, err)
	assertNoInjection(t, result)
}

var statusMethod = regexp.MustCompile(`(?m)^func \(\w+\) Status\w*\(`)

func countStatusMethods(t *testing.T, content string) int {
	t.Helper()
	return len(statusMethod.FindAllString(content, -1))
}

// A caller-built Responses may hold "default" in Codes, which names the same
// method the Default field would.
func TestDefaultHeldInCodesStillGetsItsMethod(t *testing.T) {
	parsed := parseDoc(t, responseKeyDocs("201")["oas3"])
	doc, ok := parsed.OAS3Document()
	require.True(t, ok)
	responses := doc.Paths["/pets"].Get.Responses
	responses.Codes["default"] = responses.Codes["201"]

	result, err := generateResponses(*parsed)
	require.NoError(t, err)
	content := string(result.GetFile("server_responses.go").Content)
	assert.Contains(t, content, "StatusDefault()")
	assert.Equal(t, 3, countStatusMethods(t, content))

	responses.Default = responses.Codes["201"]
	result, err = generateResponses(*parsed)
	require.NoError(t, err)
	assertNoInjection(t, result)
	assert.Equal(t, 3, countStatusMethods(t, string(result.GetFile("server_responses.go").Content)))
}
