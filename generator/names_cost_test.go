package generator

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// checkNames is what checking the names of a document says, and allocates.
func checkNames(t *testing.T, doc string) (allocated uint64, refused error) {
	t.Helper()
	result, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	err = rejectUnrepresentableNames(result, true)
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc, err
}

// Five of the refused names are shown, so only those have their path written,
// whatever the others are and in whatever order the check meets them.
func TestCheckingNamesUnderALongPathWritesOnlyWhatItShows(t *testing.T) {
	const length, names = 100_000, 1_000
	head := "openapi: 3.1.0\ninfo: {title: t, version: '1'}\npaths:\n  /" + strings.Repeat("a", length) + ":\n"
	response := "    get: {responses: {'200': {description: d, content: {a: {schema: %s}}}}}\n"
	each := func(format string) string {
		var b strings.Builder
		for i := range names {
			fmt.Fprintf(&b, format, i)
		}
		return b.String()
	}
	documents := map[string]struct {
		body    string
		refused bool
	}{
		"refused properties": {fmt.Sprintf(response, "{properties: {"+each("'a,%d': {type: string}, ")+"}}"), true},
		"one name refused everywhere": {
			fmt.Sprintf(response, "{anyOf: ["+each("{title: t%d, properties: {'a,b': {type: string}}}, ")+"]}"), true},
		"refused path parameters": {"    parameters: [" + each("{name: 'a,%d', in: query, schema: {type: string}}, ") + "]\n", true},
		"callbacks under the path": {
			"    get: {responses: {'200': {description: d}}, callbacks: {" + each("c%d: {'{$url}': {summary: s}}, ") + "}}\n", false},
		"accepted path parameters": {"    parameters: [" + each("{name: X-%d, in: header, schema: {type: string}}, ") + "]\n", false},
	}
	for name, doc := range documents {
		t.Run(name, func(t *testing.T) {
			allocated, err := checkNames(t, head+doc.body)
			// The text of every path would be 100 MB.
			assert.Less(t, allocated, uint64(5_000_000))
			if !doc.refused {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), "(and 995 more)")
			assert.Less(t, len(err.Error()), 5_000)
		})
	}
}

// The path items of a callback under components are in no other object, as those
// of paths and webhooks are, but share the name of their callback.
func TestCheckingTheExpressionsOfALongCallbackWritesNoPath(t *testing.T) {
	const length, expressions = 100_000, 500
	var items strings.Builder
	for i := range expressions {
		fmt.Fprintf(&items, "      '{$url}%d': {summary: s}\n", i)
	}
	allocated, err := checkNames(t, `openapi: 3.1.0
info: {title: t, version: '1'}
paths: {}
components:
  callbacks:
    ? `+strings.Repeat("a", length)+`
    :
`+items.String())
	require.NoError(t, err)
	// The text of every path would be 50 MB.
	assert.Less(t, allocated, uint64(1_000_000))
}

func TestCheckingALongNameUsedAtManyPlacesQuotesItsStart(t *testing.T) {
	const length, uses = 100_000, 500
	property := func(end string) string {
		return "{properties: {? 'a," + strings.Repeat("b", length) + end + "' : {type: string}}}"
	}
	allocated, err := checkNames(t, `openapi: 3.1.0
info: {title: t, version: '1'}
paths: {}
components:
  schemas:
    A: &a `+property("1")+`
    B: &b `+property("2")+`
    C: {anyOf: [`+strings.Repeat("*a, *b, ", uses)+`]}
`)
	require.Error(t, err)
	assert.Less(t, len(err.Error()), 5_000)
	assert.Contains(t, err.Error(), `property "a,bbb`)
	assert.Contains(t, err.Error(), `bbb..." at $.components.schemas['A']; `)
	assert.Less(t, allocated, uint64(5_000_000))
}

// The names shown are the first of all of them written out in full and sorted,
// which is how they were once chosen.
func TestTheNamesShownAreTheFirstOfAllOfThem(t *testing.T) {
	names := []string{"a,b", "a,", ",", "", "-", "a`", `a"b,`, `a\b`, "a\nb", "é,", "é\u200b", "\u200b", "a,b,c", "\U0001F600", "'", "a'", "ok"}
	places := []string{"200", "201", "default"}
	random := rand.New(rand.NewPCG(1, 2))
	for range 300 {
		var want []string
		paths := parser.Paths{}
		for i := range 1 + random.IntN(12) {
			template := fmt.Sprintf("/%d", i)
			at := "$.paths['" + template + "']"
			item := &parser.PathItem{Get: &parser.Operation{Responses: &parser.Responses{Codes: map[string]*parser.Response{}}}}
			paths[template] = item
			note := func(kind, name, at string) {
				if name != "ok" {
					want = append(want, fmt.Sprintf("%s %q at %s", kind, name, at))
				}
			}
			for p := range random.IntN(3) {
				name := names[random.IntN(len(names))]
				item.Parameters = append(item.Parameters, &parser.Parameter{Name: name, In: "query", Schema: &parser.Schema{}})
				note("query parameter", name, fmt.Sprintf("%s.parameters[%d]", at, p))
			}
			code := places[random.IntN(len(places))]
			schema := &parser.Schema{Properties: map[string]*parser.Schema{}}
			item.Get.Responses.Codes[code] = &parser.Response{Content: map[string]*parser.MediaType{"a": {Schema: schema}}}
			at += ".get.responses['" + code + "'].content['a'].schema"
			for range random.IntN(4) {
				name := names[random.IntN(len(names))]
				if _, dup := schema.Properties[name]; !dup {
					schema.Properties[name] = &parser.Schema{}
					note("property", name, at)
				}
			}
			if random.IntN(3) == 0 {
				name := names[random.IntN(len(names))]
				schema.Discriminator = &parser.Discriminator{PropertyName: name}
				note("discriminator property", name, at)
			}
		}
		err := rejectUnrepresentableNames(&parser.ParseResult{Document: &parser.OAS3Document{OpenAPI: "3.1.0", Paths: paths}}, true)
		if len(want) == 0 {
			require.NoError(t, err)
			continue
		}
		sort.Strings(want)
		more := ""
		if len(want) > 5 {
			more = fmt.Sprintf(" (and %d more)", len(want)-5)
			want = want[:5]
		}
		require.EqualError(t, err, "generator: a name that becomes a Go struct tag may use only letters, digits, spaces and !#$%&()*+-./:;<=>?@[]^_{|}~, "+
			"because encoding/json would send the field under its Go name instead (a backtick is refused for the same reason, and so is the name - on its own, which omits a field): "+
			strings.Join(want, "; ")+more)
	}
}

// One name refused at many places is shown at the first of them by the text of
// their paths, which is not the order they are met in.
func TestTheSameNameRefusedAtManyPlaces(t *testing.T) {
	_, err := checkNames(t, `openapi: 3.0.3
info: {title: t, version: '1'}
paths:
  /p:
    parameters: [`+strings.Repeat("{name: 'a,b', in: query, schema: {type: string}}, ", 12)+`]
`)
	require.Error(t, err)
	at := func(i int) string { return fmt.Sprintf(`query parameter "a,b" at $.paths['/p'].parameters[%d]`, i) }
	assert.Contains(t, err.Error(), ": "+strings.Join([]string{at(0), at(10), at(11), at(1), at(2)}, "; ")+" (and 7 more)")
}
