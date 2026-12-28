package docpath

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRouteUnderIsThePathAsItStoodThen(t *testing.T) {
	for _, base := range []Route{{}, RouteOf("base"), RouteOf("paths").Key("/a.b").Field("get")} {
		var p Path
		var want []string
		var kept []Route
		keep := func() {
			text := p.String()
			if !base.IsZero() {
				text = p.Under(base.String())
			}
			want = append(want, text)
			kept = append(kept, p.RouteUnder(base))
		}

		keep()
		p.Child("properties", "a")
		p.At("allOf", 2)
		keep()
		keep()
		p.Pop()
		p.At("allOf", 3)
		keep()
		p.Field("items")
		p.Key("k")
		p.Pop()
		keep()
		p.Pop()
		p.Pop()
		keep()
		// The same position again at the same depth, under another key.
		p.Child("properties", "b")
		p.At("allOf", 2)
		keep()
		p.Pop()
		p.Pop()
		p.Pop()
		keep()
		p.At("anyOf", 0)
		keep()

		for i, route := range kept {
			assert.Equal(t, want[i], route.String(), "route %d under %q", i, base)
			assert.Equal(t, len(want[i]), route.Len(), "route %d under %q", i, base)
		}
	}
	var none *Path
	assert.Equal(t, "base", none.RouteUnder(RouteOf("base")).String(), "a nil path is the base")
}

func TestRouteUnderFollowsTheBaseItIsGiven(t *testing.T) {
	var p Path
	p.Child("properties", "a")
	p.Field("items")
	first, second := RouteOf("first"), RouteOf("second")
	assert.Equal(t, "first.properties.a.items", p.RouteUnder(first).String())
	assert.Equal(t, "second.properties.a.items", p.RouteUnder(second).String())
	assert.Equal(t, "properties.a.items", p.RouteUnder(Route{}).String())
	p.Pop()
	assert.Equal(t, "first.properties.a", p.RouteUnder(first).String())
}

func TestRoutesUnderOneLongKeyHoldItOnce(t *testing.T) {
	const places = 5000
	long := strings.Repeat("k", 100_000)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	var p Path
	base := RouteOf("base")
	p.Key(strings.Clone(long))
	kept := make([]Route, 0, places)
	for i := range places {
		p.At("items", i)
		kept = append(kept, p.RouteUnder(base))
		p.Pop()
	}

	runtime.GC()
	runtime.ReadMemStats(&after)
	assert.Less(t, int64(after.HeapAlloc)-int64(before.HeapAlloc), int64(4<<20), "as text they hold 500 MB")
	require.Equal(t, fmt.Sprintf("base.%s.items[%d]", long, places-1), kept[places-1].String())
}

func TestRouteUnderAllocatesOnceForNewSegments(t *testing.T) {
	base := RouteOf("base")
	var p Path
	p.Grow(4)
	p.Field("a")
	p.RouteUnder(base)
	assert.Equal(t, 1.0, testing.AllocsPerRun(100, func() {
		p.Field("b")
		p.Child("c", "d")
		p.At("e", 1)
		p.RouteUnder(base)
		p.RouteUnder(base)
		p.Pop()
		p.Pop()
		p.Pop()
	}))
}

func TestRouteOfKeysWritesThemJoined(t *testing.T) {
	assert.True(t, RouteOfKeys(nil).IsZero())
	keys := []string{"paths", "/a.b", "", "get"}
	route := RouteOfKeys(keys)
	keys[0] = "changed"
	assert.Equal(t, "paths./a.b..get", route.String())
	assert.Equal(t, len("paths./a.b..get"), route.Len())
	assert.Equal(t, "get", RouteOfKeys([]string{"get"}).String())
}

func TestJoinTakesTheStepsOfTheOther(t *testing.T) {
	under := RouteOf("allOf").Index(2).Child("properties", "a.b").At("items", -1).Text("!")
	base := RouteOf("definitions").Key("Pet")
	joined := base.Join(under)
	assert.Equal(t, "definitions.Pet.allOf[2].properties.a.b.items!", joined.String())
	assert.Equal(t, len(joined.String()), joined.Len())
	assert.Equal(t, "definitions.Pet", base.String())
	assert.Equal(t, "allOf[2].properties.a.b.items!", under.String())

	assert.True(t, base.Join(Route{}).Same(base))
	assert.True(t, Route{}.Join(under).Same(under))
	assert.True(t, Route{}.Join(Route{}).IsZero())
}

func TestIsComparesTheTextOfTheParts(t *testing.T) {
	route := RouteOf("paths").Child("content", "a/b").Index(3)
	text := route.String()
	for i := range len(text) + 1 {
		for j := i; j <= len(text); j++ {
			assert.True(t, route.Is(text[:i], text[i:j], text[j:]), "%d, %d", i, j)
		}
	}
	for i := range len(text) {
		assert.False(t, route.Is(text[:i]), "%d", i)
		assert.False(t, route.Is(text[:i], "#", text[i+1:]), "%d", i)
	}
	assert.False(t, route.Is(text, "x"))
	assert.False(t, route.Is())
	assert.True(t, Route{}.Is())
	assert.True(t, Route{}.Is("", ""))
}

func TestAfterIsWhatWasStepped(t *testing.T) {
	base := RouteOf("paths").Key("/a")
	for _, tt := range []struct {
		name  string
		route Route
		base  Route
		rest  string
		ok    bool
	}{
		{"steps after a dot", base.Field("get").At("tags", 1), base, ".get.tags[1]", true},
		{"an index has no dot", base.Index(4), base, "[4]", true},
		{"the base itself", base, base, "", true},
		{"after nothing", base, Route{}, "paths./a", true},
		{"above the base", RouteOf("paths"), base, "", false},
		{"made apart", RouteOf("paths").Key("/a").Field("get"), base, "", false},
	} {
		rest, ok := tt.route.After(tt.base)
		assert.Equal(t, tt.ok, ok, tt.name)
		assert.Equal(t, tt.rest, rest, tt.name)
	}

	deep, want := base, ""
	for i := range 3 * usualRouteDepth {
		deep, want = deep.At("allOf", i), want+fmt.Sprintf(".allOf[%d]", i)
	}
	rest, ok := deep.After(base)
	assert.True(t, ok)
	assert.Equal(t, want, rest)
}

func TestSameIsOneRouteNotOneText(t *testing.T) {
	route := RouteOf("a").Field("b")
	again := route
	assert.True(t, route.Same(again))
	assert.False(t, route.Same(RouteOf("a").Field("b")))
	assert.True(t, Route{}.Same(RouteOf("")))
}
