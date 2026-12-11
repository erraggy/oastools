package refpositiontest

import "github.com/erraggy/oastools/parser"

// Document returns an OAS 3.2 document, and the names of the schemas it
// references: one for each position. name turns a position into the name of the
// schema referenced from it, and each such schema is in components.schemas.
func Document(name func(position string) string) (*parser.OAS3Document, []string) {
	b := &builder{name: name, schemas: map[string]*parser.Schema{}}

	paths := parser.Paths{"/a": {
		Parameters: []*parser.Parameter{
			b.parameter("PathParam"),
			b.contentParameter("PathParamContent"),
		},
		Post: &parser.Operation{
			Parameters: []*parser.Parameter{
				b.parameter("OpParam"),
				b.contentParameter("OpParamContent"),
			},
			RequestBody: &parser.RequestBody{Content: b.content("RequestBody")},
			Responses: &parser.Responses{
				Default: b.response("Default"),
				Codes:   map[string]*parser.Response{"200": b.response("Code")},
			},
			Callbacks: map[string]*parser.Callback{"cb": b.callback("Callback")},
		},
		Query: b.operation("QueryOp"),
		AdditionalOperations: map[string]*parser.Operation{
			"PURGE": b.operation("AdditionalOp"),
		},
	}}
	// A path item's $ref may sit beside operations of its own.
	paths["/b"] = &parser.PathItem{
		Ref: "#/components/pathItems/I",
		Get: b.operation("RefSiblingOp"),
	}

	webhooks := map[string]*parser.PathItem{"hook": {
		Parameters: []*parser.Parameter{b.parameter("WebhookParam")},
		Post:       b.operation("Webhook"),
	}}

	components := &parser.Components{
		Parameters: map[string]*parser.Parameter{
			"Schema":  b.parameter("CompParam"),
			"Content": b.contentParameter("CompParamContent"),
		},
		Responses:     map[string]*parser.Response{"R": b.response("CompResponse")},
		RequestBodies: map[string]*parser.RequestBody{"B": {Content: b.content("CompRequestBody")}},
		Headers: map[string]*parser.Header{
			"Schema":  b.header("CompHeader"),
			"Content": {Content: b.content("CompHeaderContent")},
		},
		Callbacks: map[string]*parser.Callback{"C": b.callback("CompCallback")},
		PathItems: map[string]*parser.PathItem{"I": {
			Parameters: []*parser.Parameter{b.parameter("CompPathItemParam")},
			Get:        b.operation("CompPathItemOp"),
		}},
		MediaTypes: map[string]*parser.MediaType{"M": b.mediaType("CompMediaType")},
	}
	components.Schemas = b.schemas

	return &parser.OAS3Document{
		OpenAPI:    "3.2.0",
		OASVersion: parser.OASVersion320,
		Info:       &parser.Info{Title: "positions", Version: "1"},
		Paths:      paths,
		Webhooks:   webhooks,
		Components: components,
	}, b.names
}

type builder struct {
	name    func(string) string
	names   []string
	schemas map[string]*parser.Schema
}

func (b *builder) schema(position string) *parser.Schema {
	name := b.name(position)
	b.names = append(b.names, name)
	b.schemas[name] = &parser.Schema{Type: "string"}
	return &parser.Schema{Ref: "#/components/schemas/" + name}
}

func (b *builder) parameter(position string) *parser.Parameter {
	return &parser.Parameter{Name: position, In: parser.ParamInQuery, Schema: b.schema(position)}
}

func (b *builder) contentParameter(position string) *parser.Parameter {
	return &parser.Parameter{Name: position, In: parser.ParamInQuery, Content: map[string]*parser.MediaType{
		"application/json": {Schema: b.schema(position)},
	}}
}

func (b *builder) header(position string) *parser.Header {
	return &parser.Header{Schema: b.schema(position)}
}

func (b *builder) encoding(position string) *parser.Encoding {
	return &parser.Encoding{Headers: map[string]*parser.Header{"X-H": b.header(position)}}
}

// mediaType fills every position a Media Type Object has.
func (b *builder) mediaType(position string) *parser.MediaType {
	byName := b.encoding(position + "Encoding")
	byName.Headers["X-C"] = &parser.Header{Content: map[string]*parser.MediaType{
		"application/json": {Schema: b.schema(position + "EncodingHeaderContent")},
	}}
	byName.Encoding = map[string]*parser.Encoding{"inner": b.encoding(position + "NestedEncoding")}
	byName.ItemEncoding = b.encoding(position + "NestedItemEncoding")
	byName.PrefixEncoding = []*parser.Encoding{b.encoding(position + "NestedPrefixEncoding")}

	return &parser.MediaType{
		Schema:         b.schema(position + "Schema"),
		ItemSchema:     b.schema(position + "ItemSchema"),
		Encoding:       map[string]*parser.Encoding{"file": byName},
		ItemEncoding:   b.encoding(position + "ItemEncoding"),
		PrefixEncoding: []*parser.Encoding{b.encoding(position + "PrefixEncoding")},
	}
}

func (b *builder) content(position string) map[string]*parser.MediaType {
	return map[string]*parser.MediaType{"multipart/mixed": b.mediaType(position)}
}

func (b *builder) response(position string) *parser.Response {
	return &parser.Response{
		Description: position,
		Content:     b.content(position),
		Headers: map[string]*parser.Header{
			"X-S": b.header(position + "Header"),
			"X-C": {Content: map[string]*parser.MediaType{
				"application/json": {Schema: b.schema(position + "HeaderContent")},
			}},
		},
	}
}

func (b *builder) operation(position string) *parser.Operation {
	return &parser.Operation{
		Responses: &parser.Responses{Codes: map[string]*parser.Response{
			"200": {Description: position, Content: map[string]*parser.MediaType{
				"application/json": {Schema: b.schema(position)},
			}},
		}},
	}
}

// callback fills the positions a callback's path item has, and nests one more
// callback inside its operation.
func (b *builder) callback(position string) *parser.Callback {
	op := b.operation(position)
	op.Parameters = []*parser.Parameter{b.parameter(position + "Param")}
	op.RequestBody = &parser.RequestBody{Content: map[string]*parser.MediaType{
		"application/json": {Schema: b.schema(position + "Body")},
	}}
	op.Callbacks = map[string]*parser.Callback{
		"nested": {"{$request.query.next}": {Post: b.operation(position + "Nested")}},
	}
	return &parser.Callback{"{$request.query.url}": {
		Parameters: []*parser.Parameter{b.parameter(position + "PathParam")},
		Post:       op,
	}}
}
