package docpath

import (
	"hash/maphash"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/stringutil"
)

func TestRouteWritesWhatAPathWrites(t *testing.T) {
	var path Path
	route := Route{}
	assert.Empty(t, route.String())
	assert.True(t, route.IsZero())

	path.Field("paths")
	route = route.Field("paths")
	assert.Equal(t, path.String(), route.String())

	path.Key("/pets.json")
	route = route.Key("/pets.json")
	assert.Equal(t, path.String(), route.String())

	path.Child("responses", "200")
	route = route.Child("responses", "200")
	assert.Equal(t, path.String(), route.String())

	path.At("parameters", 12)
	route = route.At("parameters", 12)
	assert.Equal(t, path.String(), route.String())

	path.At("items", -1)
	route = route.At("items", -1)
	assert.Equal(t, path.String(), route.String())

	path.Child("properties", "")
	route = route.Child("properties", "")
	assert.Equal(t, path.String(), route.String())
	assert.Equal(t, "paths./pets.json.responses.200.parameters[12].items.properties.", route.String())
	assert.Equal(t, len(route.String()), route.Len())
	assert.False(t, route.IsZero())
}

func TestRouteOfBeginsWithTextAsWritten(t *testing.T) {
	assert.Empty(t, RouteOf("").String())
	assert.True(t, RouteOf("").IsZero())
	assert.Equal(t, "schema", RouteOf("").Field("schema").String())
	assert.Equal(t, "components.schemas.Pet", RouteOf("components.schemas.Pet").String())
	assert.Equal(t, "components.schemas.Pet.items", RouteOf("components.schemas.Pet").Field("items").String())
}

func TestRouteStepsWrittenWithoutADot(t *testing.T) {
	route := RouteOf("paths").Key("/pets").Text("[get]").Field("responses")
	assert.Equal(t, "paths./pets[get].responses", route.String())
	assert.Equal(t, "[0]", Route{}.Index(0).String())
	assert.Equal(t, "allOf[3][1]", Route{}.At("allOf", 3).Index(1).String())
	assert.Equal(t, "a", Route{}.Text("a").String())
	// Text that is empty writes nothing and changes nothing.
	assert.Equal(t, "a.b", Route{}.Field("a").Text("").Field("b").String())
}

func TestRouteLeavesTheRouteItWasMadeFromAsItWas(t *testing.T) {
	base := RouteOf("paths").Key("/pets")
	get := base.Field("get")
	post := base.Field("post")
	base = base.Field("parameters")
	assert.Equal(t, "paths./pets.get", get.String())
	assert.Equal(t, "paths./pets.post", post.String())
	assert.Equal(t, "paths./pets.parameters", base.String())
}

func TestRouteComparesAsItsTextDoes(t *testing.T) {
	routes := []Route{
		{},
		RouteOf("paths"),
		RouteOf("paths").Key("/pets"),
		RouteOf("paths").Key("/pets").At("parameters", 2),
		RouteOf("paths").Key("/pets").At("parameters", 10),
		RouteOf("paths").Key("/pets").At("parameters", 10).Field("schema"),
		RouteOf("paths./pets").At("parameters", 10).Field("schema"),
		RouteOf("paths").Key("/pets-x").Field("get"),
		RouteOf("paths").Key("/pets.json").Field("get"),
		RouteOf("paths").Key("/pets").Text("[2]"),
		RouteOf("paths").Key("/pets[").Text("12]"),
		RouteOf("paths").Key("/pets[1").Text("2]x"),
		RouteOf("components").Child("schemas", "Pet").Index(7),
		RouteOf("components").Child("schemas", "Pet[0").Text("7]"),
		Route{}.Index(3),
		Route{}.Index(20),
	}
	texts := []string{"", "paths", "paths./pets.parameters[2]", "paths./pets.parameters[9]", "paths./pets.parameters[10]",
		"paths./pets.parameters[10].schema", "paths./pets.parameters[10].schemas", "paths./pets[12]", "paths./pets[2]",
		"paths./pets[12]x", "paths./pets[1", "components.schemas.Pet[7]", "components.schemas.Pet[07]", "[3]", "[20]", "[", "z"}
	for _, route := range routes {
		for _, text := range texts {
			assert.Equal(t, Compare(route.String(), text), route.Compare(text), "%q against %q", route.String(), text)
		}
		for _, other := range routes {
			assert.Equal(t, Compare(route.String(), other.String()), route.Compare(other.String()))
			assert.Equal(t, strings.Compare(route.String(), other.String()), route.CompareText(other), "%q against %q", route.String(), other.String())
		}
	}
}

func TestRouteQuotedIsItsTextQuoted(t *testing.T) {
	long := strings.Repeat("ab", stringutil.MaxQuotedPath)
	accented := strings.Repeat("é", stringutil.MaxQuotedPath)
	routes := []Route{
		{},
		RouteOf("paths").Key("/pets").At("parameters", 2),
		RouteOf("paths").Key("/" + long).Field("get"),
		RouteOf("paths").Key("/"+long).Field("get").At("parameters", 123).Field("schema"),
		RouteOf(long).Key(long).Child(long, long),
		RouteOf("x").Key(accented).Field("get"),
		RouteOf("xy").Key(accented).Field("get"),
		RouteOf("paths").Key("/" + accented).Text("é").Key(accented),
		RouteOf(strings.Repeat("a", stringutil.MaxQuotedPath)),
		RouteOf(strings.Repeat("a", stringutil.MaxQuotedPath+1)),
		RouteOf(strings.Repeat("a", stringutil.MaxQuotedPath/2)).Key(strings.Repeat("b", stringutil.MaxQuotedPath/2-1)),
		RouteOf(strings.Repeat("a", stringutil.MaxQuotedPath/2)).Key(strings.Repeat("b", stringutil.MaxQuotedPath/2)),
	}
	for _, route := range routes {
		assert.Equal(t, stringutil.QuotedPath(route.String()), route.Quoted())
	}
}

func TestRouteUnderALongKeyCostsNoTextUntilItIsWritten(t *testing.T) {
	long := strings.Repeat("a", 1<<20)
	base := RouteOf("paths").Key(long)
	last := "paths." + long + ".get.parameters[5]"
	var kept Route
	allocated := testing.AllocsPerRun(10, func() {
		for i := range 100 {
			route := base.Field("get").At("parameters", i).Field("schema")
			if route.Compare(last) < 0 && route.Len() > 0 {
				kept = route
			}
		}
	})
	// A step is a small allocation at most, and the megabyte above it is never
	// copied: 300 steps a run.
	assert.LessOrEqual(t, allocated, 300.0)
	require.Equal(t, "paths."+long+".get.parameters[4].schema", kept.String())
	bytes := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			for i := range 100 {
				kept = base.Field("get").At("parameters", i).Field("schema")
				_ = kept.Compare(last)
				_ = kept.Quoted()
			}
		}
	})
	assert.Less(t, bytes.AllocedBytesPerOp(), int64(1<<20), "the long key is copied")
}

// Paths made of the few bytes Compare reads in a way of their own, cut into
// steps at every place, compare as their texts do.
// Routes that share some of their steps, or none, are ordered as their texts.
func TestRoutesOrderedByTextAreOrderedAsTheirTexts(t *testing.T) {
	routes := []Route{{}, RouteOf("a"), RouteOf("ab")}
	for from, round := 0, 0; round < 3; round++ {
		made := routes[from:]
		from = len(routes)
		for _, r := range made {
			routes = append(routes, r.Key("a"), r.Key(""), r.Field("b.a"), r.Text("a"), r.Index(1))
		}
	}
	routes = append(routes, deepRoute(40), deepRoute(40).Key("z"), deepRoute(41))
	for _, a := range routes {
		for _, b := range routes {
			if got, want := a.CompareText(b), strings.Compare(a.String(), b.String()); got != want {
				require.Equal(t, want, got, "%q against %q", a, b)
			}
		}
	}
}

// deepRoute has more steps than are held at once.
func deepRoute(steps int) Route {
	r := RouteOf("a")
	for range steps {
		r = r.Key("a")
	}
	return r
}

func TestRouteComparesAsItsTextDoesForEveryCut(t *testing.T) {
	if testing.Short() {
		t.Skip("compares over 250,000 pairs")
	}
	alphabet := []string{"[", "]", "0", "1", "9", ".", "a", "-"}
	var texts []string
	var build func(prefix string, left int)
	build = func(prefix string, left int) {
		texts = append(texts, prefix)
		if left == 0 {
			return
		}
		for _, c := range alphabet {
			build(prefix+c, left-1)
		}
	}
	build("", 4)
	// Longer ones around an index, where the digits before a difference matter.
	texts = append(texts, "a[0012]", "a[012]", "a[12]", "a[12", "a[120]", "a[0]", "a[00]", "a[000]x", "a[00012]b", "a[0001]",
		"a[1]", "a[1].b", "a[1]-b", "a[10].b", "a[9].b", "[007]", "[07]", "[7]", "[70]", "[7", "[7]]", "a.[3]", "a.[12]")
	routesOf := func(text string) []Route {
		routes := []Route{RouteOf(text)}
		for cut := 1; cut < len(text); cut++ {
			routes = append(routes, RouteOf(text[:cut]).Text(text[cut:]))
			if text[cut] == '.' {
				routes = append(routes, RouteOf(text[:cut]).Key(text[cut+1:]))
			}
		}
		return routes
	}
	checked := 0
	for i, a := range texts {
		if len(a) > 4 || i%29 == 0 {
			for _, b := range texts {
				want := Compare(a, b)
				for _, route := range routesOf(a) {
					require.Equal(t, want, route.Compare(b), "%q against %q", a, b)
					checked++
				}
			}
		}
	}
	assert.Greater(t, checked, 250_000)
}

func TestRouteDeeperThanUsualIsWrittenWhole(t *testing.T) {
	var path Path
	route := Route{}
	for i := range 3 * usualRouteDepth {
		path.At("allOf", i)
		route = route.At("allOf", i)
	}
	assert.Equal(t, path.String(), route.String())
	assert.Equal(t, 0, route.Compare(path.String()))
	assert.Equal(t, stringutil.QuotedPath(path.String()), route.Quoted())
	seed := maphash.MakeSeed()
	var h maphash.Hash
	h.SetSeed(seed)
	route.WriteHash(&h)
	assert.Equal(t, maphash.String(seed, path.String()), h.Sum64())
}

func TestRouteWritesTheSameOnEitherSideOfTheUsualDepth(t *testing.T) {
	seed := maphash.MakeSeed()
	var path Path
	route := Route{}
	for i := range 2*usualRouteDepth + 2 {
		path.At("items", i)
		route = route.At("items", i)
		text := path.String()
		var h maphash.Hash
		h.SetSeed(seed)
		route.WriteHash(&h)
		assert.Equal(t, maphash.String(seed, text), h.Sum64(), "%d steps", i+1)
		assert.Equal(t, text, route.String())
		assert.Equal(t, 0, route.Compare(text))
	}
}

func TestADeepRouteIsHashedWithoutItsText(t *testing.T) {
	const nameLen = 1 << 20
	route := RouteOf(strings.Repeat("a", nameLen))
	for range 2 * usualRouteDepth {
		route = route.Field("not")
	}
	var h maphash.Hash
	allocated := allocatedBytes(func() {
		for range 50 {
			route.WriteHash(&h)
		}
	})
	assert.Less(t, allocated, uint64(nameLen/2))
}

// The text of a Route is allocated once, whatever the number of its steps.
func TestRouteStringAllocatesItsTextOnce(t *testing.T) {
	const nameLen = 1 << 20
	for _, depth := range []int{1, usualRouteDepth - 1, usualRouteDepth, usualRouteDepth + 8, 5 * usualRouteDepth} {
		route := RouteOf(strings.Repeat("a", nameLen))
		for range depth {
			route = route.Field("not")
		}
		var text string
		allocated := allocatedBytes(func() { text = route.String() })
		assert.Len(t, text, route.Len(), "%d steps", depth)
		assert.Less(t, allocated, uint64(len(text)*3/2), "%d steps", depth)
	}
}

// allocatedBytes returns how many bytes run allocates.
func allocatedBytes(run func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	run()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// The dot before a step is read as part of the path where the difference is in
// the step before it: a[12.3] holds no index.
func TestRouteComparesAcrossTheDotOfAStep(t *testing.T) {
	route := RouteOf("a[12").Key("3]")
	for _, text := range []string{"a[950000]", "a[13]", "a[123]", "a[12]", "a[1", "a[12.3]", "a[12.4]"} {
		assert.Equal(t, Compare(route.String(), text), route.Compare(text), text)
	}
}

func TestAPathGivesTheRouteOfWhereItIs(t *testing.T) {
	var path Path
	assert.True(t, path.Route().IsZero())
	path.Field("paths")
	path.Key("/pets")
	path.At("parameters", 2)
	path.Child("examples", "a.b")
	route := path.Route()
	assert.Equal(t, "paths./pets.parameters[2].examples.a.b", route.String())
	path.Pop()
	path.Field("schema")
	assert.Equal(t, "paths./pets.parameters[2].examples.a.b", route.String(), "the route moved with the path")
	assert.True(t, (*Path)(nil).Route().IsZero())
}

// The steps of a walk that keeps none of them stay on the stack, whatever it asks
// a Route along the way.
func TestRouteStepsThatAreNotKeptCostNothing(t *testing.T) {
	const last = "paths./pets.get.parameters[7].schema.type"
	var h maphash.Hash
	order, size := 0, 0
	allocated := testing.AllocsPerRun(100, func() {
		operation := Route{}.Child("paths", "/pets").Key("get")
		for i := range 10 {
			schema := operation.At("parameters", i).Field("schema")
			order += schema.Compare(last)
			size += schema.Len()
			schema.WriteHash(&h)
		}
	})
	assert.Zero(t, allocated)
	assert.NotZero(t, size+order)
}

func TestRouteWriteHashIsTheHashOfItsText(t *testing.T) {
	seed := maphash.MakeSeed()
	for _, route := range []Route{
		{},
		RouteOf("paths"),
		RouteOf("paths").Key("/pets").At("parameters", 120).Field("name"),
		RouteOf("components").Child("schemas", "Pet").Text("[x]").Index(4),
	} {
		var h maphash.Hash
		h.SetSeed(seed)
		route.WriteHash(&h)
		assert.Equal(t, maphash.String(seed, route.String()), h.Sum64(), route.String())
	}
}
