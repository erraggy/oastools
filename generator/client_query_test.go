package generator

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const queryValueSpec3 = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /things:
    get:
      operationId: listThings
      tags: [things]
      parameters:
        - {name: tags, in: query, schema: {type: array, items: {type: string}}}
        - {name: ids, in: query, required: true, explode: false, schema: {type: array, items: {type: integer}}}
        - {name: sp, in: query, style: spaceDelimited, explode: false, schema: {type: array, items: {type: string}}}
        - {name: pp, in: query, style: pipeDelimited, schema: {type: array, items: {type: string}}}
        - {name: since, in: query, schema: {type: string, format: date-time}}
        - {name: day, in: query, schema: {type: string, format: date}}
        - {name: blob, in: query, schema: {type: string, format: byte}}
        - {name: raw, in: query, schema: {type: string, format: binary}}
        - {name: limit, in: query, schema: {type: integer}}
        - {name: ratio, in: query, schema: {type: number}}
        - {name: flag, in: query, schema: {type: boolean}}
        - {name: filter, in: query, schema: {type: object, additionalProperties: true}}
        - {name: deep, in: query, style: deepObject, schema: {type: object, additionalProperties: {type: string}}}
        - {name: labels, in: query, explode: false, schema: {type: object, additionalProperties: {type: string}}}
        - {name: loose, in: query, schema: {}}
        - {name: color, in: query, schema: {$ref: '#/components/schemas/Color'}}
        - {name: colors, in: query, explode: false, schema: {type: array, items: {$ref: '#/components/schemas/Color'}}}
        - {name: when, in: query, schema: {type: array, items: {type: string, format: date-time}}}
        - {name: point, in: query, explode: false, schema: {$ref: '#/components/schemas/Point'}}
        - {name: spot, in: query, schema: {$ref: '#/components/schemas/Point'}}
        - {name: "a b&c", in: query, schema: {type: string}}
        - {name: odd, in: query, style: "mat\"rix", schema: {type: array, items: {type: string}}}
        - {name: deeps, in: query, style: deepObject, schema: {type: array, items: {type: string}}}
        - {name: ref, in: query, schema: {$ref: '#/components/schemas/Id'}}
        - {name: refs, in: query, schema: {type: array, items: {$ref: '#/components/schemas/Id'}}}
        - {name: either, in: query, schema: {$ref: '#/components/schemas/Either'}}
      responses: {"204": {description: ok}}
  /others:
    get:
      operationId: listOthers
      tags: [others]
      parameters:
        - {name: q, in: query, required: true, schema: {type: string}}
      responses:
        "200":
          description: ok
          content: {application/json: {schema: {$ref: '#/components/schemas/Point'}}}
components:
  schemas:
    Color: {type: string, enum: [red, blue]}
    Id: {oneOf: [{type: string}, {type: integer}]}
    Either: {oneOf: [{$ref: '#/components/schemas/Point'}, {type: array, items: {type: string}}]}
    Point:
      type: object
      required: [id]
      properties:
        id: {$ref: '#/components/schemas/Id'}
        x: {type: integer}
        "y z": {type: string}
        at: {type: string, format: date-time}
`

const queryValueSpec2 = `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /things:
    get:
      operationId: listThings
      tags: [things]
      parameters:
        - {name: tags, in: query, type: array, items: {type: string}}
        - {name: csv, in: query, type: array, collectionFormat: csv, items: {type: string}}
        - {name: multi, in: query, type: array, collectionFormat: multi, items: {type: string}}
        - {name: pipes, in: query, type: array, collectionFormat: pipes, items: {type: string}}
        - {name: ssv, in: query, type: array, collectionFormat: ssv, items: {type: string}}
        - {name: tsv, in: query, type: array, collectionFormat: tsv, items: {type: string}}
        - {name: since, in: query, type: string, format: date-time}
        - {name: raw, in: query, type: string, format: binary}
        - {name: blob, in: query, type: string, format: byte}
        - {name: limit, in: query, type: integer, required: true}
      responses: {"204": {description: ok}}
  /others:
    get:
      operationId: listOthers
      tags: [others]
      parameters:
        - {name: q, in: query, required: true, type: string}
      responses: {"204": {description: ok}}
`

// queryValueClientTestHead begins a test file that runs beside a generated
// client. send calls the client against a server that records the query as it
// was sent.
const queryValueClientTestHead = `package testapi

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var _, _ = time.UTC, math.Pi

func ptr[T any](v T) *T { return &v }

func send(t *testing.T, params *ListThingsParams) (query string, sent bool, err error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, sent = r.URL.RawQuery, true
		if strings.HasSuffix(r.RequestURI, "?") {
			query = "?"
		}
	}))
	defer server.Close()
	c, err := NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.ListThings(context.Background(), params)
	if resp != nil {
		_ = resp.Body.Close()
	}
	return query, sent, err
}

func check(t *testing.T, why string, params *ListThingsParams, want string) {
	t.Helper()
	query, sent, err := send(t, params)
	if err != nil {
		t.Errorf("%s: %v", why, err)
	} else if !sent {
		t.Errorf("%s: no request was sent", why)
	} else if query != want {
		t.Errorf("%s:\n got %s\nwant %s", why, query, want)
	}
}

func refuse(t *testing.T, why string, params *ListThingsParams, want string) {
	t.Helper()
	query, sent, err := send(t, params)
	if err == nil || sent {
		t.Errorf("%s: sent %q, error %v", why, query, err)
	} else if !strings.Contains(err.Error(), want) {
		t.Errorf("%s: error %q does not hold %q", why, err, want)
	}
}
`

const queryValueClientTest3 = queryValueClientTestHead + `
func TestQueryValues(t *testing.T) {
	at := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	zoned := time.Date(2024, 1, 2, 3, 4, 5, 500_000_000, time.FixedZone("", 2*60*60))

	check(t, "no params", nil, "")
	check(t, "nothing set", &ListThingsParams{}, "")
	check(t, "form exploded: one pair for each item",
		&ListThingsParams{Tags: ptr([]string{"a", "b c", "d,e&f=g"})}, "tags=a&tags=b+c&tags=d%2Ce%26f%3Dg")
	check(t, "form not exploded: items between commas",
		&ListThingsParams{Ids: []int64{1, -2, 3}}, "ids=1,-2,3")
	check(t, "an empty list is not sent",
		&ListThingsParams{Ids: []int64{}, Tags: ptr([]string{}), Sp: ptr([]string{})}, "")
	check(t, "spaceDelimited",
		&ListThingsParams{Sp: ptr([]string{"a b", "c"})}, "sp=a+b%20c")
	check(t, "pipeDelimited, exploded only when the parameter says so",
		&ListThingsParams{Pp: ptr([]string{"a|b", "c"})}, "pp=a%7Cb%7Cc")
	check(t, "date-time is RFC 3339",
		&ListThingsParams{Since: &at}, "since=2024-01-02T03%3A04%3A05Z")
	check(t, "date-time keeps its fraction and zone",
		&ListThingsParams{Since: &zoned}, "since=2024-01-02T03%3A04%3A05.5%2B02%3A00")
	check(t, "a list of date-time",
		&ListThingsParams{When: ptr([]time.Time{at, at})}, "when=2024-01-02T03%3A04%3A05Z&when=2024-01-02T03%3A04%3A05Z")
	check(t, "text, empty text included",
		&ListThingsParams{Day: ptr("")}, "day=")
	check(t, "format byte is base64",
		&ListThingsParams{Blob: ptr([]byte("hi?"))}, "blob=aGk%2F")
	check(t, "format binary is the bytes",
		&ListThingsParams{Raw: ptr([]byte("a b"))}, "raw=a+b")
	check(t, "numbers and booleans, in the order of the names",
		&ListThingsParams{Flag: ptr(false), Ratio: ptr(0.5), Limit: ptr(int64(0))}, "flag=false&limit=0&ratio=0.5")
	check(t, "a large number",
		&ListThingsParams{Ratio: ptr(1e21)}, "ratio=1e%2B21")
	check(t, "form exploded object: a pair for each property, by name",
		&ListThingsParams{Filter: ptr(map[string]any{"b": 2, "a": "x y", "n": nil, "t": true, "f": 1.5})}, "a=x+y&b=2&f=1.5&t=true")
	check(t, "the values of an object are written as a parameter's own are",
		&ListThingsParams{Filter: ptr(map[string]any{"at": zoned, "raw": []byte("hi?"), "bad": "\xff", "p": ptr(int8(-3)), "u": uint16(7)})},
		"at=2024-01-02T03%3A04%3A05.5%2B02%3A00&bad=%FF&p=-3&raw=aGk%2F&u=7")
	check(t, "an object not exploded, in the order of its names",
		&ListThingsParams{Labels: ptr(map[string]string{"e": "5", "b": "2", "d": "4", "a": "1", "c": "3", "f": "6"})},
		"labels=a,1,b,2,c,3,d,4,e,5,f,6")
	check(t, "a property that holds nothing is left out",
		&ListThingsParams{Filter: ptr(map[string]any{"a": Id{}, "b": 1, "c": (*int)(nil)})}, "b=1")
	check(t, "any value: an object whose names are numbers",
		&ListThingsParams{Loose: ptr(any(map[int]string{2: "b", 1: "a"}))}, "1=a&2=b")
	check(t, "any value: nothing",
		&ListThingsParams{Loose: ptr(any(nil))}, "")
	check(t, "any value: a number in 32 bits",
		&ListThingsParams{Loose: ptr(any(float32(0.1)))}, "loose=0.1")
	check(t, "an empty object is not sent",
		&ListThingsParams{Filter: ptr(map[string]any{}), Deep: ptr(map[string]string{})}, "")
	check(t, "deepObject",
		&ListThingsParams{Deep: ptr(map[string]string{"k 1": "v&1", "a": "b"})}, "deep%5Ba%5D=b&deep%5Bk+1%5D=v%261")
	check(t, "an enum",
		&ListThingsParams{Color: ptr(ColorBlue)}, "color=blue")
	check(t, "a list of an enum",
		&ListThingsParams{Colors: ptr([]Color{ColorRed, ColorBlue})}, "colors=red,blue")
	check(t, "form object not exploded: names and values between commas",
		&ListThingsParams{Point: &Point{X: ptr(int64(1)), YZ: ptr("a,b"), At: &at}}, "point=at,2024-01-02T03%3A04%3A05Z,x,1,y+z,a%2Cb")
	check(t, "a struct exploded, unset properties left out",
		&ListThingsParams{Spot: &Point{YZ: ptr("a")}}, "y+z=a")
	check(t, "a property that is a union, and one that holds nothing left out",
		&ListThingsParams{Spot: &Point{Id: Id{Variant1: 5}}, Point: &Point{}}, "id=5")
	check(t, "a union is written as the value it holds",
		&ListThingsParams{Ref: &Id{Variant0: "a b"}}, "ref=a+b")
	check(t, "a union that holds a boolean",
		&ListThingsParams{Ref: &Id{Variant0: true}}, "ref=true")
	check(t, "a union that holds nothing is not sent",
		&ListThingsParams{Ref: &Id{}}, "")
	check(t, "a list of unions",
		&ListThingsParams{Refs: ptr([]Id{{Variant1: 5}, {Variant0: "x"}})}, "refs=5&refs=x")
	check(t, "a union that holds a list",
		&ListThingsParams{Either: &Either{Variant1: []string{"a", "b"}}}, "either=a&either=b")
	check(t, "a union that holds an object",
		&ListThingsParams{Either: &Either{Point: &Point{X: ptr(int64(1))}}}, "x=1")
	check(t, "a name is encoded",
		&ListThingsParams{ABC: ptr("1")}, "a+b%26c=1")
	check(t, "pairs of several parameters, and a list among them in its own order",
		&ListThingsParams{Tags: ptr([]string{"z", "a"}), Filter: ptr(map[string]any{"u": 1, "s": 2}), Since: &at},
		"s=2&since=2024-01-02T03%3A04%3A05Z&tags=z&tags=a&u=1")
	check(t, "a style the query does not take is read as form",
		&ListThingsParams{Odd: ptr([]string{"a", "b"})}, "odd=a&odd=b")

	refuse(t, "a list in an object has no form",
		&ListThingsParams{Filter: ptr(map[string]any{"a": []int{1}})}, "query parameter \"filter\": property \"a\"")
	refuse(t, "an object in an object has no form",
		&ListThingsParams{Deep: nil, Filter: ptr(map[string]any{"a": map[string]any{"b": 1}}), Limit: ptr(int64(1))}, "\"a\"")
	refuse(t, "deepObject takes no list",
		&ListThingsParams{Deeps: ptr([]string{"a"})}, "deeps")
	refuse(t, "a list in a list has no form",
		&ListThingsParams{Either: &Either{Variant1: []any{[]int{1}}}}, "item 0")
	refuse(t, "an item that is nothing has no form",
		&ListThingsParams{Refs: ptr([]Id{{Variant0: "a"}, {}})}, "item 1")
	refuse(t, "an object in a property has no form",
		&ListThingsParams{Spot: &Point{Id: Id{Variant0: map[string]int{"a": 1}}}}, "property \"id\"")
	refuse(t, "the first value with no form is the one reported",
		&ListThingsParams{Filter: ptr(map[string]any{"a": []int{1}}), Deeps: ptr([]string{"a"})}, "filter")
	refuse(t, "a number that is none",
		&ListThingsParams{Ratio: ptr(math.NaN())}, "ratio")
	refuse(t, "a value JSON cannot hold",
		&ListThingsParams{Filter: ptr(map[string]any{"a": make(chan int)})}, "filter")

	refuse(t, "a time RFC 3339 has no form for",
		&ListThingsParams{Since: ptr(time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC))}, "since")

	type octet uint8
	check(t, "any value: bytes of a named type",
		&ListThingsParams{Loose: ptr(any([]octet("hi")))}, "loose=aGk%3D")
	check(t, "any value: an array of bytes of a named type",
		&ListThingsParams{Loose: ptr(any([2]octet{'h', 'i'}))}, "loose=aGk%3D")
	inItself := map[string]any{}
	inItself["self"] = &inItself
	refuse(t, "an object that holds itself",
		&ListThingsParams{Filter: &inItself}, "property \"self\"")
	listInItself := []any{nil}
	listInItself[0] = listInItself
	refuse(t, "a list that holds itself",
		&ListThingsParams{Loose: ptr(any(listInItself))}, "item 0")
	var pointsAtItself any
	pointsAtItself = &pointsAtItself
	refuse(t, "a pointer that leads to itself",
		&ListThingsParams{Loose: &pointsAtItself}, "query parameter \"loose\": the value holds itself")
}

func TestRequiredQueryValue(t *testing.T) {
	var query string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		_, _ = w.Write([]byte("{}"))
	}))
	defer server.Close()
	c, err := NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListOthers(context.Background(), &ListOthersParams{Q: ""}); err != nil || query != "q=" {
		t.Errorf("a required value is sent when empty: %q, %v", query, err)
	}
	if _, err := c.ListOthers(context.Background(), &ListOthersParams{Q: "a/b?c#d"}); err != nil || query != "q=a%2Fb%3Fc%23d" {
		t.Errorf("a required value: %q, %v", query, err)
	}
}
`

const queryValueClientTest2 = queryValueClientTestHead + `
func TestQueryValues(t *testing.T) {
	at := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	list := ptr([]string{"a", "b,c d|e\tf"})
	const item = "b%2Cc+d%7Ce%09f"

	check(t, "no params", nil, "")
	check(t, "a required number", &ListThingsParams{}, "limit=0")
	check(t, "no collectionFormat is csv", &ListThingsParams{Tags: list, Limit: 1}, "limit=1&tags=a,"+item)
	check(t, "csv", &ListThingsParams{Csv: list}, "csv=a,"+item+"&limit=0")
	check(t, "multi", &ListThingsParams{Multi: list}, "limit=0&multi=a&multi="+item)
	check(t, "pipes", &ListThingsParams{Pipes: list}, "limit=0&pipes=a%7C"+item)
	check(t, "ssv", &ListThingsParams{Ssv: list}, "limit=0&ssv=a%20"+item)
	check(t, "tsv", &ListThingsParams{Tsv: list}, "limit=0&tsv=a%09"+item)
	check(t, "an empty list is not sent", &ListThingsParams{Tsv: ptr([]string{})}, "limit=0")
	check(t, "date-time is RFC 3339", &ListThingsParams{Since: &at}, "limit=0&since=2024-01-02T03%3A04%3A05Z")
	check(t, "format binary is the bytes", &ListThingsParams{Raw: ptr([]byte("a b"))}, "limit=0&raw=a+b")
	check(t, "format byte is base64", &ListThingsParams{Blob: ptr([]byte("hi?"))}, "blob=aGk%2F&limit=0")
}
`

// A generated client writes each query parameter as its style, its explode and
// its type say. Checked by the query a server receives.
func TestGeneratedClientWritesQueryValues(t *testing.T) {
	for name, tc := range map[string]struct {
		spec, test string
		split      bool
	}{
		"2.0":       {queryValueSpec2, queryValueClientTest2, false},
		"2.0 split": {queryValueSpec2, queryValueClientTest2, true},
		"3.0":       {queryValueSpec3, queryValueClientTest3, false},
		"3.0 split": {queryValueSpec3, queryValueClientTest3, true},
		"3.2":       {strings.Replace(queryValueSpec3, "3.0.3", "3.2.0", 1), queryValueClientTest3, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tc.spec)))
			require.NoError(t, err)
			require.Empty(t, parsed.Errors)
			opts := []Option{WithParsed(*parsed), WithPackageName("testapi"), WithClient(true), WithTypes(true)}
			if tc.split {
				opts = append(opts, WithMaxOperationsPerFile(1), WithSplitByTag(true))
			}
			result, err := GenerateWithOptions(opts...)
			require.NoError(t, err)
			require.Equal(t, tc.split, result.GetFile("client_others.go") != nil)

			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(testModuleGoMod), 0o600))
			for file, content := range goFiles(result) {
				require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600))
			}
			require.NoError(t, os.WriteFile(filepath.Join(dir, "query_test.go"), []byte(tc.test), 0o600))
			goInModule(t, dir, "vet", "./...")
			goInModule(t, dir, "test", "./...")
		})
	}
}

// The declarations that write a query are in the client only when a method
// has a query parameter.
func TestQueryHelpersAreWrittenWhereTheyAreCalled(t *testing.T) {
	for want, in := range map[bool]string{true: "query", false: "header"} {
		spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /files:
    get:
      operationId: getFile
      parameters:
        - {name: q, in: ` + in + `, schema: {type: string}}
      responses: {"204": {description: ok}}
`
		client := goFiles(generateFromSpec(t, spec, WithClient(true)))["client.go"]
		assert.Equal(t, want, strings.Contains(client, "query.add("), in)
		assert.Equal(t, want, strings.Contains(client, "type queryString struct"), in)
		assert.Equal(t, want, strings.Contains(client, `"reflect"`), in)
		assert.False(t, strings.Contains(client, "url.Values"), in)
	}
}

func TestWriteQueryStringBuilding(t *testing.T) {
	yes, no := true, false
	params := []*parser.Parameter{
		{Name: "a\"b", In: "query"},
		{Name: "list", In: "query", Required: true, Style: "pipeDelimited", Explode: &no},
		{Name: "bin", In: "query", Style: "spaceDelimited", Explode: &yes},
	}
	serial := map[*parser.Parameter]querySerial{
		params[0]: {style: "form", explode: true},
		params[1]: {style: "pipeDelimited"},
		params[2]: {style: "spaceDelimited", explode: true, binary: true},
	}
	fields := map[*parser.Parameter]string{params[0]: "AB", params[1]: "List", params[2]: "Bin"}
	var buf bytes.Buffer
	writeQueryStringBuilding(&buf, params, fields, func(*parser.Parameter) string { return "string" },
		func(p *parser.Parameter) querySerial { return serial[p] }, "*Pet", nil)
	assert.Equal(t, `	var query queryString
	if params != nil {
		query.add("a\"b", "form", true, params.AB)
		query.add("list", "pipeDelimited", false, params.List)
		query.addBinary("bin", "spaceDelimited", true, params.Bin)
	}
	if err := query.err; err != nil {
		return nil, err
	}
	path += query.String()
`, buf.String())

	buf.Reset()
	writeQueryStringBuilding(&buf, params[:1], fields, func(*parser.Parameter) string { return "string" },
		func(p *parser.Parameter) querySerial { return serial[p] }, "Pet", nil)
	assert.Contains(t, buf.String(), "\t\treturn Pet{}, err\n")

	buf.Reset()
	writeQueryStringBuilding(&buf, nil, nil, nil, nil, "*Pet", nil)
	assert.Empty(t, buf.String())
}

func TestQuerySerial(t *testing.T) {
	yes, no := true, false
	bytesOf := func(format string) *parser.Schema { return &parser.Schema{Type: "string", Format: format} }
	var cg3 oas3CodeGenerator
	cg3.doc = &parser.OAS3Document{}
	for _, tc := range []struct {
		why   string
		param parser.Parameter
		want  querySerial
	}{
		{"the default is form, exploded", parser.Parameter{}, querySerial{"form", true, false}},
		{"form not exploded", parser.Parameter{Explode: &no}, querySerial{"form", false, false}},
		{"spaceDelimited is not exploded", parser.Parameter{Style: "spaceDelimited"}, querySerial{"spaceDelimited", false, false}},
		{"pipeDelimited exploded", parser.Parameter{Style: "pipeDelimited", Explode: &yes}, querySerial{"pipeDelimited", true, false}},
		{"deepObject", parser.Parameter{Style: "deepObject", Explode: &yes}, querySerial{"deepObject", true, false}},
		{"a style of another location is form", parser.Parameter{Style: "simple"}, querySerial{"form", true, false}},
		{"an unknown style keeps a written explode", parser.Parameter{Style: "x", Explode: &no}, querySerial{"form", false, false}},
		{"binary", parser.Parameter{Schema: bytesOf("binary")}, querySerial{"form", true, true}},
		{"byte", parser.Parameter{Schema: bytesOf("byte")}, querySerial{"form", true, false}},
	} {
		tc.param.In = parser.ParamInQuery
		assert.Equal(t, tc.want, cg3.querySerial(&tc.param), tc.why)
	}

	var cg2 oas2CodeGenerator
	for _, tc := range []struct {
		format string
		want   querySerial
	}{
		{"", querySerial{"form", false, false}},
		{"csv", querySerial{"form", false, false}},
		{"unknown", querySerial{"form", false, false}},
		{"multi", querySerial{"form", true, false}},
		{"ssv", querySerial{"spaceDelimited", false, false}},
		{"tsv", querySerial{"tabDelimited", false, false}},
		{"pipes", querySerial{"pipeDelimited", false, false}},
	} {
		param := &parser.Parameter{In: parser.ParamInQuery, Type: "array", CollectionFormat: tc.format}
		assert.Equal(t, tc.want, cg2.querySerial(param), tc.format)
	}
	assert.True(t, cg2.querySerial(&parser.Parameter{Type: "string", Format: "binary"}).binary)
}
