package parser

import (
	"fmt"
	"math"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// allocatedParsing returns the parse result and the bytes allocated making it.
func allocatedParsing(t *testing.T, spec []byte) (*ParseResult, uint64) {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	result, err := ParseWithOptions(WithBytes(spec))
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	return result, after.TotalAlloc - before.TotalAlloc
}

// A fault names its path, and an author chooses both how long that is and how
// many faults share it, so neither may be copied whole into every message.
func TestManyFaultsUnderALongPathStayBounded(t *testing.T) {
	long := strings.Repeat("n", 100_000)
	for name, spec := range map[string]string{
		"values": `{"openapi":"3.1.0","info":{"title":"t","version":"1"},"paths":{},"components":{"schemas":{"` +
			long + `":{"required":[` + strings.Repeat("1,", 9_999) + `1]}}}}`,
		"dates": "openapi: 3.1.0\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n    ? " +
			long + "\n    : {required: [" + strings.Repeat("2024-01-01,", 9_999) + "2024-01-01]}\n",
	} {
		t.Run(name, func(t *testing.T) {
			result, allocated := allocatedParsing(t, []byte(spec))

			assert.Less(t, allocated, uint64(200<<20))
			for _, err := range result.Errors {
				assert.Less(t, len(err.Error()), 10_000)
			}
		})
	}
}

func TestFaultsPastTheLimitAreCounted(t *testing.T) {
	var spec strings.Builder
	spec.WriteString("openapi: 3.1.0\ninfo: {title: t, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n")
	for i := range maxTypeFaults + 50 {
		fmt.Fprintf(&spec, "    S%05d: {title: %d}\n", i, i)
	}
	messages := func() []string {
		result, err := ParseWithOptions(WithBytes([]byte(spec.String())))
		require.NoError(t, err)
		found := make([]string, 0, len(result.Errors))
		for _, err := range result.Errors {
			require.ErrorIs(t, err, ErrInvalidType)
			found = append(found, err.Error())
		}
		return found
	}

	first := messages()

	require.Len(t, first, maxTypeFaults+1)
	assert.Contains(t, first[0], "components.schemas.S00000.title")
	assert.Contains(t, first[maxTypeFaults], "50 more")
	for range 5 {
		require.Equal(t, first, messages(), "which faults are kept must not depend on map order")
	}
}

// An integer the platform's int cannot hold is a fault, in the check and in the
// map decoder alike. On a 32-bit build that includes values an int64 carries.
func TestIntegerBeyondIntIsAFault(t *testing.T) {
	var over any = int64(math.MaxInt32) + 1
	fits := strconv.IntSize == 64

	f := faults{}
	faultInt(map[string]any{"k": over}, "k", &f)

	assert.Equal(t, fits, len(f.errs) == 0)
	assert.Equal(t, fits, mapGetIntPtr(map[string]any{"k": over}, "k") != nil)
}

func TestNullInABooleanMapKeepsItsKey(t *testing.T) {
	assert.Equal(t, map[string]bool{"v": false}, mapGetBoolMap(map[string]any{"k": map[string]any{"v": nil}}, "k"))
}

// A `<<` merge can name a value the decoder never builds, nesting aliases so that
// following every one of them again is exponential in the size of the document.
func TestDateRetagDoesNotExpandUnusedAliases(t *testing.T) {
	var spec strings.Builder
	spec.WriteString("openapi: 3.1.0\ninfo:\n  title: t\n  version: 2024-01-01\n  <<:\n    title:\n      - &a0 [x,x,x,x,x,x,x,x,x,x]\n")
	for i := 1; i <= 7; i++ {
		fmt.Fprintf(&spec, "      - &a%d [%s*a%d]\n", i, strings.Repeat(fmt.Sprintf("*a%d,", i-1), 9), i-1)
	}
	spec.WriteString("paths: {}\n")

	result, allocated := allocatedParsing(t, []byte(spec.String()))

	assert.Less(t, allocated, uint64(20<<20))
	assert.Empty(t, result.Errors)
}

// A path is made for every wrong value, listed or not, so its length has to be
// bounded as a whole: many long names deep add up like one very long name.
func TestFaultsUnderADeepPathStayBounded(t *testing.T) {
	name := strings.Repeat("n", maxSegmentBytes)
	spec := `{"openapi":"3.1.0","info":{"title":"t","version":"1"},"paths":{},"components":{"schemas":{"A":` +
		strings.Repeat(`{"properties":{"`+name+`":`, 40) +
		`{"required":[` + strings.Repeat("1,", 49_999) + `1]}` +
		strings.Repeat(`}}`, 40) + `}}}`

	result, allocated := allocatedParsing(t, []byte(spec))

	// About 270 MiB with the paths shortened (400 under -race) and 3 GiB without.
	assert.Less(t, allocated, uint64(1<<30))
	require.NotEmpty(t, result.Errors)
	for _, err := range result.Errors {
		assert.Less(t, len(err.Error()), 2*maxPathBytes)
	}
}
