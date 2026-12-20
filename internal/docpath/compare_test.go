package docpath

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// awkwardPaths are paths in the order Compare puts them in. An index segment,
// a run of digits between [ and ], compares by its number and comes before any
// character other than one below '0'; any other character compares by its
// byte.
var awkwardPaths = []string{
	"",
	"2]",
	"a2",
	"a[",
	"a[-1]",
	"a[02]",
	"a[2]",
	"a[2].b",
	"a[2]x",
	"a[10][3]",
	"a[10][20]",
	"a[11]",
	"a[1x",
	"a[2",
	"a[]",
	"a[x]",
	"f[a]",
	"x10]",
	"x2]",
}

func TestCompareOrdersIndexesAsNumbers(t *testing.T) {
	seen := map[string]bool{}
	for seed := range uint64(50) {
		shuffled := slices.Clone(awkwardPaths)
		rand.New(rand.NewPCG(seed, 0)).Shuffle(len(shuffled), func(i, j int) {
			shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
		})
		slices.SortFunc(shuffled, Compare)
		seen[strings.Join(shuffled, " ")] = true
	}
	assert.Equal(t, map[string]bool{strings.Join(awkwardPaths, " "): true}, seen)
}

// Compare is a total order: zero only for equal paths, antisymmetric and
// transitive.
func TestCompareIsATotalOrder(t *testing.T) {
	sign := func(a, b string) int { return cmp.Compare(Compare(a, b), 0) }
	for _, a := range awkwardPaths {
		for _, b := range awkwardPaths {
			if a == b {
				assert.Zero(t, sign(a, b), "%q against itself", a)
				continue
			}
			assert.NotZero(t, sign(a, b), "%q against %q", a, b)
			assert.Equal(t, -sign(b, a), sign(a, b), "%q against %q", a, b)
			for _, c := range awkwardPaths {
				if sign(a, b) < 0 && sign(b, c) < 0 {
					assert.Negative(t, sign(a, c), "%q < %q < %q", a, b, c)
				}
			}
		}
	}
}

func TestCompareAllocatesNothing(t *testing.T) {
	allocs := testing.AllocsPerRun(100, func() {
		for _, a := range awkwardPaths {
			for _, b := range awkwardPaths {
				Compare(a, b)
			}
		}
	})
	assert.Zero(t, allocs)
}
