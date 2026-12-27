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
	"a[1]",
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

// A path in a buffer compares as the same path in a string does.
func TestCompareReadsBytesAsText(t *testing.T) {
	for _, a := range awkwardPaths {
		for _, b := range awkwardPaths {
			want := Compare(a, b)
			assert.Equal(t, want, Compare([]byte(a), b), "%q against %q", a, b)
			assert.Equal(t, want, Compare(a, []byte(b)), "%q against %q", a, b)
		}
	}
}

// A beginning two paths share decides nothing, wherever a block of it ends: in
// an index, before one or after one.
func TestCompareSkipsWhatTwoPathsShare(t *testing.T) {
	// Long enough that a block holds the difference.
	rest := strings.Repeat("s", 100)
	for _, end := range []string{".", "x", "[", "[1", "[12", "[0", "]", "1", "x1", "[1]"} {
		for length := 55; length < 140; length++ {
			shared := strings.Repeat("p", length) + end
			for _, a := range awkwardPaths {
				for _, b := range awkwardPaths {
					// Under 64 bytes nothing is skipped, and only the last two bytes
					// before the difference and what follows it decide.
					want := Compare("pp"+end+a+"s", "pp"+end+b+"s")
					got := Compare(shared+a+rest, shared+b+rest)
					if cmp.Compare(want, 0) != cmp.Compare(got, 0) {
						t.Fatalf("%d bytes and %q: %q against %q is %d, want %d", length, end, a, b, got, want)
					}
				}
			}
		}
	}
}

// What a caller knows two paths to share, however much of it, changes no answer.
func TestCompareFromAKnownBeginning(t *testing.T) {
	for _, shared := range []string{"", strings.Repeat("p", 63), strings.Repeat("p", 70) + "[1", strings.Repeat("p", 70) + "["} {
		for _, a := range awkwardPaths {
			for _, b := range awkwardPaths {
				a, b := shared+a, shared+b
				same := 0
				for same < min(len(a), len(b)) && a[same] == b[same] {
					same++
				}
				for known := range same + 1 {
					assert.Equal(t, same, Same(a, b, known), "%q against %q from %d", a, b, known)
				}
				// Compare reads from the difference, so it is held to the order of
				// awkwardPaths elsewhere, and here to a reading from the start.
				assert.Equal(t, cmp.Compare(CompareFrom(a, b, 0), 0), cmp.Compare(CompareFrom(a, b, same), 0), "%q against %q", a, b)
			}
		}
	}
}

func TestCompareAllocatesNothing(t *testing.T) {
	long := strings.Repeat("p", 200)
	buffer := []byte(long + "b")
	allocs := testing.AllocsPerRun(100, func() {
		Compare(buffer, long+"")
		for _, a := range awkwardPaths {
			for _, b := range awkwardPaths {
				Compare(a, b)
			}
		}
	})
	assert.Zero(t, allocs)
}
