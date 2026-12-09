package refpositiontest

import "github.com/erraggy/oastools/parser"

// NilEntries returns an OAS 3.2 document with a nil entry in each map and list
// that [Document] fills, as a YAML null or a document built in Go can leave. It
// also declares the schema "Pet+v1" and references it once, so that a rename has
// a reason to read the whole document.
func NilEntries() *parser.OAS3Document {
	holes := func() *parser.MediaType {
		return &parser.MediaType{
			Examples: map[string]*parser.Example{"e": nil},
			Encoding: map[string]*parser.Encoding{"n": nil, "h": {
				Headers:        map[string]*parser.Header{"X": nil},
				Encoding:       map[string]*parser.Encoding{"n": nil},
				PrefixEncoding: []*parser.Encoding{nil},
			}},
			PrefixEncoding: []*parser.Encoding{nil},
		}
	}
	content := func() map[string]*parser.MediaType {
		return map[string]*parser.MediaType{"a/nil": nil, "a/holes": holes()}
	}
	callbacks := func() map[string]*parser.Callback {
		return map[string]*parser.Callback{"nil": nil, "item": {"{$url}": nil}}
	}
	operation := &parser.Operation{
		Parameters:   []*parser.Parameter{nil, {Name: "q", In: parser.ParamInQuery, Content: content()}},
		RequestBody:  &parser.RequestBody{Content: content()},
		Callbacks:    callbacks(),
		CallbackRefs: map[string]*parser.Reference{"r": nil},
		Responses: &parser.Responses{Codes: map[string]*parser.Response{
			"200": nil,
			"201": {
				Description: "d",
				Content:     content(),
				Headers:     map[string]*parser.Header{"nil": nil, "content": {Content: content()}},
				Links:       map[string]*parser.Link{"l": nil},
			},
		}},
	}
	return &parser.OAS3Document{
		OpenAPI:    "3.2.0",
		OASVersion: parser.OASVersion320,
		Info:       &parser.Info{Title: "nils", Version: "1"},
		Paths: parser.Paths{
			"/nil": nil,
			"/a": {
				Parameters:           []*parser.Parameter{nil},
				Post:                 operation,
				AdditionalOperations: map[string]*parser.Operation{"PURGE": nil},
			},
		},
		Webhooks: map[string]*parser.PathItem{"nil": nil},
		Components: &parser.Components{
			Schemas:         map[string]*parser.Schema{"n": nil, "Pet+v1": {Type: "string"}, "Holder": {Ref: "#/components/schemas/Pet+v1"}},
			Responses:       map[string]*parser.Response{"n": nil},
			Parameters:      map[string]*parser.Parameter{"n": nil},
			Examples:        map[string]*parser.Example{"n": nil},
			RequestBodies:   map[string]*parser.RequestBody{"n": nil},
			Headers:         map[string]*parser.Header{"n": nil},
			SecuritySchemes: map[string]*parser.SecurityScheme{"n": nil},
			Links:           map[string]*parser.Link{"n": nil},
			Callbacks:       callbacks(),
			CallbackRefs:    map[string]*parser.Reference{"n": nil},
			PathItems:       map[string]*parser.PathItem{"n": nil},
			MediaTypes:      map[string]*parser.MediaType{"nil": nil, "holes": holes()},
		},
	}
}
