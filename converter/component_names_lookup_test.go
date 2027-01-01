package converter

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/pathcosttest"
	"github.com/erraggy/oastools/internal/pathutil"
)

// lookupTokenByPrefix is the plain statement of what lookupToken answers: the
// longest prefix of rest that names a renamed component in any spelling. It
// spells every prefix anew, so it is the reference and not the implementation.
func lookupTokenByPrefix(renames map[string]string, rest string) (newName, suffix string, found bool) {
	end := len(rest)
	for {
		for _, name := range pathutil.TokenSpellings(rest[:end]) {
			if n, ok := renames[name]; ok {
				return n, rest[end:], true
			}
		}
		end = strings.LastIndexByte(rest[:end], '/')
		if end < 0 {
			return "", "", false
		}
	}
}

func TestLookupTokenReadsEverySpelling(t *testing.T) {
	tests := []struct {
		name    string
		renames map[string]string
		rest    string
		want    string
		suffix  string
		missing bool
	}{
		{name: "whole", renames: map[string]string{"a b": "N"}, rest: "a b", want: "N"},
		{name: "as written before a pointer", renames: map[string]string{"a b": "N"}, rest: "a b/x/y", want: "N", suffix: "/x/y"},
		{name: "escaped", renames: map[string]string{"a/~b": "N"}, rest: "a~1~0b/x~1y", want: "N", suffix: "/x~1y"},
		{name: "percent encoded", renames: map[string]string{"a b/c": "N"}, rest: "a%20b%2Fc/x%20y", want: "N", suffix: "/x%20y"},
		{name: "percent encoded escape", renames: map[string]string{"a/b": "N"}, rest: "a%7E1b/x", want: "N", suffix: "/x"},
		{name: "bad percent after the name", renames: map[string]string{"a b": "N"}, rest: "a%20b/x%zz", want: "N", suffix: "/x%zz"},
		{name: "bad percent in the name", renames: map[string]string{"a b%": "N"}, rest: "a%20b%/x", missing: true},
		{name: "bad percent and an escape", renames: map[string]string{"a/%": "N"}, rest: "a~1%/x", want: "N", suffix: "/x"},
		{name: "raw slash inside the name", renames: map[string]string{"a/b c": "N", "a": "M"}, rest: "a/b%20c/x", want: "N", suffix: "/x"},
		{name: "written name with an escape", renames: map[string]string{"a~1b": "N"}, rest: "a~1b/x", want: "N", suffix: "/x"},
		{name: "escape wins over as written", renames: map[string]string{"a~1b": "N", "a/b": "M"}, rest: "a~1b/x", want: "M", suffix: "/x"},
		{name: "written wins over decoded", renames: map[string]string{"a%20b": "N", "a b": "M"}, rest: "a%20b/x", want: "N", suffix: "/x"},
		{name: "empty name", renames: map[string]string{"": "N"}, rest: "/x", want: "N", suffix: "/x"},
		{name: "empty reference", renames: map[string]string{"": "N"}, rest: "", want: "N"},
		{name: "trailing slash", renames: map[string]string{"a b/": "N"}, rest: "a b/", want: "N"},
		{name: "same length, other name", renames: map[string]string{"a b": "N"}, rest: "a c/x", missing: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newName, suffix, found := lookupIn(tt.renames, tt.rest)
			assert.Equal(t, !tt.missing, found)
			assert.Equal(t, tt.want, newName)
			assert.Equal(t, tt.suffix, suffix)
		})
	}
}

// The answer is the one the plain reading gives, for references made of the
// pieces that mean something to one spelling and not to another.
func TestLookupTokenAgreesWithThePlainReading(t *testing.T) {
	pieces := []string{"/", "/", "/", "a", "b", "~", "~0", "~1", "0", "1", "%", "%2F", "%7E", "%7e1", "%31", "%25", "%zz", "é", " "}
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // repeatable test input, no secret
	text := func(n int) string {
		var b strings.Builder
		for range rng.IntN(n) {
			b.WriteString(pieces[rng.IntN(len(pieces))])
		}
		return b.String()
	}

	hits := 0
	for range 100_000 {
		rest := text(9)
		renames := map[string]string{text(5): "random"}
		// A name is a spelling of some prefix most of the time, so that
		// references do meet names, and often more than one.
		for i := range rng.IntN(3) {
			end := rng.IntN(len(rest) + 1)
			renames[pathutil.TokenSpellings(rest[:end])[rng.IntN(3)]] = string(rune('A' + i))
		}

		wantName, wantSuffix, wantFound := lookupTokenByPrefix(renames, rest)
		newName, suffix, found := lookupIn(renames, rest)
		require.Equal(t, wantFound, found, "%q in %q", rest, renames)
		require.Equal(t, wantName, newName, "%q in %q", rest, renames)
		require.Equal(t, wantSuffix, suffix, "%q in %q", rest, renames)
		if found {
			hits++
		}
	}
	require.Greater(t, hits, 30_000, "too few references met a renamed name")
}

// lookupIn answers lookupToken from renames, as rewriteRef does for one kind.
func lookupIn(renames map[string]string, rest string) (newName, suffix string, found bool) {
	r := &componentRenames{}
	return lookupToken(rest, r.nameLengthsOf(kindSchemas, renames), func(name string) (string, bool) {
		n, ok := renames[name]
		return n, ok
	})
}

// What a lookup reads grows with the reference and not with its square: a name
// is looked up only where a renamed one is as long, and no prefix is spelled
// anew.
func TestLookupTokenCostFollowsTheReference(t *testing.T) {
	const segments = 2_000
	tests := map[string]string{
		"as written":      "x/",
		"escaped":         "x~1y/",
		"percent encoded": "x%20y/",
		"both":            "x~1%20y/",
	}
	for name, segment := range tests {
		t.Run(name, func(t *testing.T) {
			rest := strings.Repeat(segment, segments)

			read := 0
			_, _, found := lookupToken(rest, map[int]bool{3: true, 7: true}, func(name string) (string, bool) {
				read += len(name)
				return "", false
			})
			assert.False(t, found)
			assert.LessOrEqual(t, read, 30, "a prefix no renamed name is as long as was looked up")

			renames := map[string]string{"a b": "a_b"}
			allocated := pathcosttest.Allocated(func() { lookupIn(renames, rest) })
			// Spelling every prefix costs a thousand times the reference.
			assert.Less(t, allocated, uint64(30*len(rest)))
		})
	}
}

// The lengths are gathered once for each kind: a reference to a component that
// keeps its name costs nothing after the first.
func TestComponentRenamesKeepsTheLengthsOfEachKind(t *testing.T) {
	r := &componentRenames{
		schemas:  map[string]string{"a b": "S"},
		security: map[string]string{"api key": "K"},
	}
	for range 2 {
		assert.Equal(t, "#/components/schemas/S/x", r.rewriteRef("#/components/schemas/a b/x"))
		assert.Equal(t, "#/components/securitySchemes/K", r.rewriteRef("#/components/securitySchemes/api key"))
	}
	assert.Equal(t, map[string]map[int]bool{
		kindSchemas.refPrefix:  {3: true},
		kindSecurity.refPrefix: {7: true},
	}, r.nameLengths)
	assert.Zero(t, testing.AllocsPerRun(10, func() { r.rewriteRef("#/components/schemas/Other/items") }))
}
