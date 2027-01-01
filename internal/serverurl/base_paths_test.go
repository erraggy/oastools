package serverurl

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/erraggy/oastools/parser"
)

func TestOAS2BasePaths(t *testing.T) {
	for basePath, want := range map[string]string{
		"": "", "/": "", "/v1": "/v1", "/v1/": "/v1", "/my%20api": "/my api",
		// Neither says where the paths are served.
		"v1": "", "/a%zz": "",
	} {
		b := OAS2BasePaths(&parser.OAS2Document{BasePath: basePath})
		assert.Equal(t, []string{want}, b.All(), basePath)
		assert.Equal(t, []string{want}, b.Root(), basePath)
	}
	assert.Equal(t, []string{""}, OAS2BasePaths(nil).All())
	assert.Equal(t, []string{""}, OAS3BasePaths(nil).All())
}

func TestOAS3BasePathsOfAServer(t *testing.T) {
	type variables = map[string]parser.ServerVariable
	tests := []struct {
		name   string
		server *parser.Server
		want   []string
	}{
		{"a path", &parser.Server{URL: "https://h/v1/"}, []string{"/v1"}},
		{"no path", &parser.Server{URL: "https://h"}, []string{""}},
		{"a percent-encoded path", &parser.Server{URL: "/my%20api"}, []string{"/my api"}},
		{"a path outside ASCII", &parser.Server{URL: "/é"}, []string{"/é"}},
		{"a relative path", &parser.Server{URL: "v1"}, []string{""}},
		{"no url", &parser.Server{URL: "https://h:x/v1"}, []string{""}},
		{"nil", nil, []string{""}},
		{"a name nothing declares", &parser.Server{URL: "/{v}"}, []string{""}},
		{"a name with no value", &parser.Server{URL: "/{v}", Variables: variables{"v": {DefaultAbsent: true}}}, []string{""}},
		{"an enum and no default", &parser.Server{URL: "/{v}", Variables: variables{"v": {DefaultAbsent: true, Enum: []string{"a", "b"}}}}, []string{"/a", "/b"}},
		{"the default first", &parser.Server{URL: "/{v}", Variables: variables{"v": {Default: "b", Enum: []string{"a", "b", "c"}}}}, []string{"/b", "/a", "/c"}},
		{
			"two variables, and one used twice",
			&parser.Server{URL: "/{a}/{b}/{a}", Variables: variables{"a": {Default: "1", Enum: []string{"1", "2"}}, "b": {Default: "x", Enum: []string{"x", "y"}}}},
			[]string{"/1/x/1", "/1/y/1", "/2/x/2", "/2/y/2"},
		},
		{"a value of the host", &parser.Server{URL: "https://{h}/v1", Variables: variables{"h": {Default: "a", Enum: []string{"a", "b"}}}}, []string{"/v1"}},
		{"a value that holds the path", &parser.Server{URL: "{h}/v1", Variables: variables{"h": {Default: "https://h", Enum: []string{"https://h", "https://h/x"}}}}, []string{"/v1", "/x/v1"}},
		{"a value of the host that holds the path", &parser.Server{URL: "https://{h}", Variables: variables{"h": {Default: "a", Enum: []string{"a", "b/v2"}}}}, []string{"", "/v2"}},
		{"a name with no value beside one with several", &parser.Server{URL: "/{v}/{w}", Variables: variables{"v": {Default: "a", Enum: []string{"a", "b"}}}}, []string{""}},
		{"a long value before a name with no value", &parser.Server{URL: "/{v}/{w}", Variables: variables{"v": {Default: strings.Repeat("x", maxURL), Enum: []string{"a", "b"}}}}, []string{""}},
		{"a long value and a short one", &parser.Server{URL: "/{v}", Variables: variables{"v": {Default: strings.Repeat("x", maxURL), Enum: []string{"a", "b"}}}}, []string{"/a", "/b"}},
		{"a default that is no host", &parser.Server{URL: "https://{h}/{v}", Variables: variables{"h": {Default: "<your host>", Enum: []string{"<your host>", "a", "b"}}, "v": {Default: "v1", Enum: []string{"v1", "v2"}}}}, []string{"/v1", "/v2"}},
		{"a default that is no query", &parser.Server{URL: "/v1?k={k}", Variables: variables{"k": {Default: "a b", Enum: []string{"a b", "c"}}}}, []string{"/v1"}},
		{"a value after one that holds the path", &parser.Server{URL: "https://{h}{s}", Variables: variables{"h": {Default: "a/"}, "s": {Default: "dev", Enum: []string{"dev", "prod"}}}}, []string{"/dev", "/prod"}},
		{"a value before one that holds the path", &parser.Server{URL: "https://{s}{h}", Variables: variables{"h": {Default: "a/x"}, "s": {Default: "dev", Enum: []string{"dev", "prod"}}}}, []string{"/x"}},
		{"a value between two that hold the path", &parser.Server{URL: "https://{a}{s}{z}", Variables: variables{"a": {Default: "h/"}, "s": {Default: "dev", Enum: []string{"dev", "prod"}}, "z": {Default: "/x"}}}, []string{"/dev/x", "/prod/x"}},
		{"a host that fits some of the values", &parser.Server{URL: "https://{h}{r}", Variables: variables{"h": {Default: "a:80", Enum: []string{"a:80", "a"}}, "r": {Default: "/v1", Enum: []string{"/v1", ":8443/v2"}}}}, []string{"/v1", "/v2"}},
		{"a variable the url does not use", &parser.Server{URL: "/{v}", Variables: variables{"v": {Default: "a"}, "w": {Default: "/b", Enum: []string{"/b", "/c"}}}}, []string{"/a"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := OAS3BasePaths(&parser.OAS3Document{Servers: []*parser.Server{tt.server}})
			assert.Equal(t, tt.want, b.Root())
		})
	}
}

func TestOAS3BasePathsOfADocument(t *testing.T) {
	servers := func(urls ...string) (list []*parser.Server) {
		for _, url := range urls {
			list = append(list, &parser.Server{URL: url})
		}
		return list
	}
	plain, own := &parser.Operation{}, &parser.Operation{Servers: servers("/write")}
	b := OAS3BasePaths(&parser.OAS3Document{
		Servers: servers("/v1", "v0", "/v1/beta", "/v1/", ""),
		Paths: parser.Paths{
			"/blank": nil,
			"/a":     {Get: plain, Post: own},
			"/b":     {Servers: servers("/files"), Get: plain, Post: own},
			"/c":     {Servers: []*parser.Server{}},
			"/d":     {Servers: servers("/v1")},
			"/e":     {Servers: servers("/files"), Post: own, Put: own},
		},
	})
	assert.Equal(t, []string{"/v1/beta", "/files", "/write", "/v1", ""}, b.All())
	assert.Equal(t, []string{"/v1", "/v1/beta", ""}, b.Root())

	for _, tt := range []struct {
		template string
		op       *parser.Operation
		want     []string
		own      bool
	}{
		{"/a", plain, b.Root(), false},
		{"/a", own, []string{"/write"}, true},
		{"/b", plain, []string{"/files"}, true},
		{"/b", own, []string{"/write"}, true},
		{"/c", nil, b.Root(), false},
		{"/d", nil, []string{"/v1"}, true},
	} {
		got, isOwn := b.Of(tt.template, tt.op)
		assert.Equal(t, tt.want, got)
		assert.Equal(t, tt.own, isOwn)
	}

	// Where any operation of a path is served.
	for template, want := range map[string][]string{
		"/a": {"/v1/beta", "/write", "/v1", ""}, "/b": {"/files", "/write"}, "/e": {"/write"}, "/d": nil,
	} {
		var served []string
		for _, base := range b.All() {
			if any, own := b.ServesAny(template, base); any {
				assert.True(t, own)
				served = append(served, base)
			}
		}
		assert.Equal(t, want, served, template)
	}
	assert.Len(t, b.served["/e"], 1, "two operations share one list")
	_, apart := b.ServesAny("/d", "/v1")
	assert.False(t, apart, "no operation has servers of its own")

	// A YAML alias writes a list again, and a field the version lacks holds no
	// operation.
	item := &parser.PathItem{Get: plain, Post: own, Put: &parser.Operation{Servers: servers("/write")}, Query: &parser.Operation{Servers: servers("/q")}}
	item.AdditionalOperations = map[string]*parser.Operation{"PURGE": {Servers: servers("/purge")}}
	for version, want := range map[parser.OASVersion]int{parser.OASVersion303: 2, parser.OASVersion320: 4, parser.Unknown: 4} {
		b := OAS3BasePaths(&parser.OAS3Document{OASVersion: version, Paths: parser.Paths{"/a": item}})
		assert.Len(t, b.served["/a"], want, version)
		q, own := b.ServesAny("/a", "/q")
		assert.Equal(t, want == 4, q)
		assert.True(t, own)
	}
}

// The values of a server's variables multiply, a url may name a long value many
// times, and every operation may have servers of its own.
func TestBasePathsAreLimited(t *testing.T) {
	values := make([]string, 30)
	for i := range values {
		values[i] = fmt.Sprintf("x%02d", i)
	}
	variable := parser.ServerVariable{Default: "x00", Enum: values}
	many := []*parser.Server{{URL: "/{a}/{b}/{c}", Variables: map[string]parser.ServerVariable{"a": variable, "b": variable, "c": variable}}}

	b := OAS3BasePaths(&parser.OAS3Document{Servers: many, Paths: parser.Paths{"/own": {Servers: slices.Clone(many)}}})
	assert.Len(t, b.Root(), maxCombinations+1)
	assert.Equal(t, "/x00/x00/x00", b.Root()[0])
	assert.Equal(t, "/x01/x03/x10", b.Root()[maxCombinations])
	own, _ := b.Of("/own", nil)
	assert.Equal(t, []string{"/x00/x00/x00"}, own, "the limit is for the document")

	// What changes only the query has no part in the limit.
	query := []*parser.Server{{URL: "/v1?{a}{b}{c}", Variables: many[0].Variables}, {URL: "https://h#{a}{b}{c}", Variables: many[0].Variables}, {URL: "/{a}", Variables: many[0].Variables}}
	assert.Len(t, OAS3BasePaths(&parser.OAS3Document{Servers: query}).Root(), len(values)+2)

	// Nor has a server whose variables have one value each.
	single := slices.Repeat([]*parser.Server{{URL: "/v1/{v}", Variables: map[string]parser.ServerVariable{"v": {Default: "a"}}}}, maxCombinations)
	assert.Len(t, OAS3BasePaths(&parser.OAS3Document{Servers: append(single, many...)}).Root(), maxCombinations+2)

	// Nor has a value written again. A host no url can have is passed over once,
	// and not again for each value of the path.
	again := append(slices.Repeat([]string{"b"}, maxCombinations), "c")
	hint := OAS3BasePaths(&parser.OAS3Document{Servers: []*parser.Server{{URL: "https://{h}/{a}{b}{c}", Variables: map[string]parser.ServerVariable{
		"h": {Default: "<your host>", Enum: []string{"h"}}, "a": variable, "b": variable, "c": variable}}}})
	assert.Len(t, hint.Root(), maxCombinations)
	unreadable := make([]string, 2*maxCombinations)
	for i := range unreadable {
		unreadable[i] = fmt.Sprintf("<%d>", i)
	}
	spent := OAS3BasePaths(&parser.OAS3Document{Servers: []*parser.Server{
		{URL: "https://{h}/v1", Variables: map[string]parser.ServerVariable{"h": {Default: "<h>", Enum: unreadable}}},
		{URL: "/{a}", Variables: many[0].Variables}}})
	assert.Equal(t, []string{"/x00"}, spent.Root())
	twice := OAS3BasePaths(&parser.OAS3Document{Servers: []*parser.Server{{URL: "/{v}", Variables: map[string]parser.ServerVariable{"v": {Default: "a", Enum: again}}}}})
	assert.Equal(t, []string{"/a", "/b", "/c"}, twice.Root())

	// A list that several paths hold is read once.
	shared := OAS3BasePaths(&parser.OAS3Document{Paths: parser.Paths{"/a": {Servers: many}, "/b": {Servers: many}}})
	first, _ := shared.Of("/a", nil)
	second, _ := shared.Of("/b", nil)
	assert.Len(t, second, maxCombinations+1)
	assert.Same(t, &first[0], &second[0])

	long := func(url, value string) []string {
		return OAS3BasePaths(&parser.OAS3Document{Servers: []*parser.Server{{URL: url, Variables: map[string]parser.ServerVariable{"v": {Default: value}}}}}).Root()
	}
	segment := strings.Repeat("x", maxURL-1)
	assert.Equal(t, []string{"/" + segment}, long("/"+segment, ""))
	assert.Equal(t, []string{""}, long("/x"+segment, ""))
	assert.Equal(t, []string{"/" + segment}, long("/{v}", segment))
	assert.Equal(t, []string{""}, long("/{v}", segment+"x"))
	assert.Equal(t, []string{""}, long("/{v}x", segment))

	// No combination gives a path when a name has no value, so none is read.
	var undeclared strings.Builder
	for i := range 1500 {
		fmt.Fprintf(&undeclared, "{%d}", i)
	}
	none := []*parser.Server{{URL: "/{a}{b}{c}" + undeclared.String(), Variables: many[0].Variables}}
	assert.Less(t, testing.Benchmark(func(b *testing.B) {
		for b.Loop() {
			OAS3BasePaths(&parser.OAS3Document{Servers: none})
		}
	}).AllocedBytesPerOp(), int64(1<<20))

	// A YAML alias writes one server many times.
	repeated := make([]*parser.Server, 20_000)
	for i := range repeated {
		repeated[i] = &parser.Server{URL: "/v1" + strings.Repeat("{}", 4000), Variables: map[string]parser.ServerVariable{"": {}}}
	}
	repeated = append(repeated, &parser.Server{URL: "/late"})
	assert.Equal(t, []string{"/v1"}, OAS3BasePaths(&parser.OAS3Document{Servers: repeated}).Root())
	assert.Less(t, testing.Benchmark(func(b *testing.B) {
		for b.Loop() {
			OAS3BasePaths(&parser.OAS3Document{Servers: repeated})
		}
	}).AllocedBytesPerOp(), int64(64<<20))
	// So is a server with many variables, which are looked up by the names in the
	// url, whatever the document declares.
	declared := make(map[string]parser.ServerVariable)
	for i := range 20_000 {
		declared[fmt.Sprintf("unused%d", i)] = variable
	}
	declared["v"] = parser.ServerVariable{Default: "a"}
	repeated = slices.Repeat([]*parser.Server{{URL: "/{v}", Variables: declared}}, 1000)
	assert.Equal(t, []string{"/a"}, OAS3BasePaths(&parser.OAS3Document{Servers: repeated}).Root())
	assert.Less(t, testing.Benchmark(func(b *testing.B) {
		for b.Loop() {
			OAS3BasePaths(&parser.OAS3Document{Servers: repeated})
		}
	}).AllocedBytesPerOp(), int64(4<<20))
	values = slices.Repeat([]string{strings.Repeat("x", maxURL)}, 1+maxText/maxURL)
	enums := []*parser.Server{{URL: "/{v}", Variables: map[string]parser.ServerVariable{"v": {Default: "a", Enum: append(values, "b")}}}, {URL: "/late"}}
	assert.Equal(t, []string{"/a"}, OAS3BasePaths(&parser.OAS3Document{Servers: enums}).Root())

	// An enum costs no more than what is read of it, and a value that is too long
	// counts as well.
	tooLong := strings.Repeat("x", maxURL+1)
	variable = parser.ServerVariable{Default: "a", Enum: append(slices.Repeat([]string{tooLong}, 100_000), "b")}
	assert.Equal(t, []string{"a", "b"}, valuesOf(variable, &readLimits{text: maxText}))
	assert.Less(t, testing.Benchmark(func(b *testing.B) {
		for b.Loop() {
			valuesOf(variable, &readLimits{text: maxText})
		}
	}).AllocedBytesPerOp(), int64(1<<10))
	variable.Enum = []string{tooLong, "b", "c"}
	for text, want := range map[int][]string{0: nil, 1: {"a"}, 2: {"a"}, 3: {"a"}, 4: {"a", "b"}, 5: {"a", "b"}, 6: {"a", "b", "c"}} {
		assert.Equal(t, want, valuesOf(variable, &readLimits{text: text}), "%d", text)
	}

	url, value := "/"+strings.Repeat("{v}", 2500), strings.Repeat("x", 1<<20)
	bytes := testing.Benchmark(func(b *testing.B) {
		for b.Loop() {
			long(url, value)
		}
	}).AllocedBytesPerOp()
	assert.Less(t, bytes, int64(100<<10))
}

// Reading a list of servers takes one step for each of them.
func BenchmarkOAS3BasePathsManyServers(b *testing.B) {
	doc := &parser.OAS3Document{}
	for i := range 20_000 {
		doc.Servers = append(doc.Servers, &parser.Server{URL: fmt.Sprintf("/%06d", i)})
	}
	for b.Loop() {
		OAS3BasePaths(doc)
	}
}
