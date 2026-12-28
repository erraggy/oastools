package fixer

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFreeingANameReadsOnlyItsLastDigits(t *testing.T) {
	// free reads what lastDigits returns once for each digit in it, so the length
	// of that is what the work depends on. A run of zeros of any length is one
	// small number, so its value cannot end the reading.
	for _, digit := range []string{"0", "9", "1"} {
		digits := lastDigits("A" + strings.Repeat(digit, 100_000))
		require.Equal(t, 18, len(digits), "digits read of 100,000")
		assert.Equal(t, strings.Repeat(digit, 18), digits)
	}
	for name, want := range map[string]string{
		"": "", "A": "", "A7": "7", "A007": "007", "A1b20": "20", "12": "12", "A1/": "", "A1:": "",
	} {
		assert.Equal(t, want, lastDigits(name), "%q", name)
	}
}

func TestAFreedNameWithZerosIsFoundAsASearchFromTheStartFindsIt(t *testing.T) {
	zeros := strings.Repeat("0", 25)
	names := make([]string, 0, 107)
	names = append(names, "A", "A"+zeros, "A"+zeros+"2", "A"+zeros+"3", "A1"+zeros, "A2"+zeros, "A"+strings.Repeat("9", 25))
	for _, a := range []string{"", "0", "1", "2", "7"} {
		for _, b := range []string{"", "0", "1", "2", "7"} {
			for _, c := range []string{"0", "2", "3", "7"} {
				names = append(names, "A"+a+b+c)
			}
		}
	}
	bases := []string{"A", "A", "A0", "A00", "A1", "A01", "A10", "A" + zeros}
	r := rand.New(rand.NewPCG(12, 13))
	returned := map[string]int{}
	for run := range 1000 {
		schemas := map[string]*parser.Schema{}
		for _, name := range names {
			if r.IntN(5) > 0 {
				schemas[name] = &parser.Schema{}
			}
		}
		oldNames := maputil.SortedKeys(schemas)
		r.Shuffle(len(oldNames), func(i, j int) { oldNames[i], oldNames[j] = oldNames[j], oldNames[i] })
		wanted := map[string]string{}
		for _, name := range oldNames {
			wanted[name] = bases[r.IntN(len(bases))]
		}
		want, _ := slowSchemaRenames(schemas, oldNames, func(name string) string { return wanted[name] })
		namer := newSchemaNamer(schemas, len(oldNames))
		for _, name := range oldNames {
			passed := namer.nextSuffix[wanted[name]]
			got := namer.rename(name, wanted[name])
			require.Equal(t, want[name], got, "run %d, %q as %q", run, name, wanted[name])
			if got != wanted[name] && namer.nextSuffix[wanted[name]] == passed {
				returned[wanted[name]]++
			}
		}
	}
	for _, base := range bases {
		assert.Greater(t, returned[base], 20, "too few searches for %q had to go back to a freed name", base)
	}
}
