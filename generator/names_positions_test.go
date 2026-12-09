package generator

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/erraggy/oastools/parser"
)

// A name is refused because it would become a struct tag. Nothing is generated
// from these positions, so a name found only there is no reason to refuse.
func TestNamesNotRefusedWhereNothingIsGenerated(t *testing.T) {
	bad := func() *parser.Schema { return &parser.Schema{Properties: map[string]*parser.Schema{"a,b": {}}} }
	mediaType := func() *parser.MediaType {
		return &parser.MediaType{
			ItemSchema:   bad(),
			ItemEncoding: &parser.Encoding{Headers: map[string]*parser.Header{"X-H": {Schema: bad()}}},
		}
	}
	result := &parser.ParseResult{Document: &parser.OAS3Document{
		OpenAPI: "3.2.0",
		Paths: parser.Paths{"/a": {Post: &parser.Operation{
			RequestBody: &parser.RequestBody{Content: map[string]*parser.MediaType{"multipart/mixed": mediaType()}},
		}}},
		Webhooks: map[string]*parser.PathItem{"hook": {Parameters: []*parser.Parameter{
			{Name: "a,b", In: parser.ParamInQuery, Schema: bad()},
		}}},
		Components: &parser.Components{MediaTypes: map[string]*parser.MediaType{"M": {Schema: bad()}}},
	}}

	assert.NoError(t, rejectUnrepresentableNames(result, true))
}

func TestNamesStillRefusedInWebhookOperations(t *testing.T) {
	result := &parser.ParseResult{Document: &parser.OAS3Document{
		OpenAPI: "3.1.0",
		Webhooks: map[string]*parser.PathItem{"hook": {Post: &parser.Operation{Parameters: []*parser.Parameter{
			{Name: "a,b", In: parser.ParamInQuery},
		}}}},
	}}

	assert.Error(t, rejectUnrepresentableNames(result, true))
}
