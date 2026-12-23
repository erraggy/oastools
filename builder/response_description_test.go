package builder

import (
	"maps"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
)

// A response given an empty description is written with it, by every function
// that builds one, and the document is valid at each version.
func TestEmptyResponseDescriptionIsWritten(t *testing.T) {
	empty := WithResponseDescription("")
	for _, version := range []parser.OASVersion{
		parser.OASVersion20, parser.OASVersion303, parser.OASVersion310, parser.OASVersion320,
	} {
		t.Run(version.String(), func(t *testing.T) {
			b := New(version).SetTitle("t").SetVersion("1").AddResponse("R", "", "")
			b.AddOperation(http.MethodGet, "/a",
				WithResponse(200, "", empty),
				WithResponseRawSchema(201, "text/plain", &parser.Schema{Type: "string"}, empty),
				WithResponseContentTypes(202, []string{"text/plain", "text/csv"}, "", empty),
				WithResponseRef(203, b.ResponseRef("R")),
				WithDefaultResponse("", empty),
				WithResponse(400, ""),
			)
			for name, marshal := range map[string]func() ([]byte, error){"json": b.MarshalJSON, "yaml": b.MarshalYAML} {
				written, err := marshal()
				require.NoError(t, err)
				parsed, err := parser.New().ParseBytes(written)
				require.NoError(t, err)

				responses := map[string]*parser.Response{}
				if doc, ok := parsed.OAS2Document(); ok {
					responses = maps.Clone(doc.Paths["/a"].Get.Responses.Codes)
					responses["default"] = doc.Paths["/a"].Get.Responses.Default
					responses["R"] = doc.Responses["R"]
				} else if doc, ok := parsed.OAS3Document(); ok {
					responses = maps.Clone(doc.Paths["/a"].Get.Responses.Codes)
					responses["default"] = doc.Paths["/a"].Get.Responses.Default
					responses["R"] = doc.Components.Responses["R"]
				}
				for _, code := range []string{"200", "201", "202", "default", "R"} {
					require.Contains(t, responses, code)
					assert.True(t, responses[code].EmptyDescription, "%s: %s", name, code)
				}
				assert.Equal(t, "400 response", responses["400"].Description)
				assert.False(t, responses["203"].EmptyDescription, "a reference has no description of its own")

				result, err := validator.New().ValidateParsed(*parsed)
				require.NoError(t, err)
				assert.Empty(t, result.Errors)
			}
		})
	}
}
