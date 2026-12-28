package docpath

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAPlaceIsWrittenAsThePathWasWhenItWasKept(t *testing.T) {
	var p Path
	in := PlacesUnder("base")
	var want []string
	var kept []Place
	keep := func() {
		want = append(want, p.Under("base"))
		kept = append(kept, in.Keep(&p))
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
	// The same segment again, at the same depth.
	p.Child("properties", "b")
	p.At("allOf", 2)
	keep()
	p.Pop()
	p.Pop()
	p.Pop()
	keep()

	for i, place := range kept {
		assert.Equal(t, want[i], place.String(), "place %d", i)
	}
	assert.Equal(t, "base.properties.a.allOf[2]", kept[1].String())
	assert.Equal(t, "base", in.Keep(nil).String(), "a nil path is the base")
}

func TestManyPlacesUnderOneLongKeyHoldItOnce(t *testing.T) {
	const places = 5000
	long := strings.Repeat("k", 100_000)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	var p Path
	in := PlacesUnder("base")
	p.Key(strings.Clone(long))
	kept := make([]Place, 0, places)
	for i := range places {
		p.At("items", i)
		kept = append(kept, in.Keep(&p))
		p.Pop()
	}

	runtime.GC()
	runtime.ReadMemStats(&after)
	assert.Less(t, int64(after.HeapAlloc)-int64(before.HeapAlloc), int64(4<<20), "as text they hold 500 MB")
	require.Equal(t, fmt.Sprintf("base.%s.items[%d]", long, places-1), kept[places-1].String())
}
