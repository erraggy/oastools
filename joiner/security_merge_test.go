package joiner

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The root security list is one of alternatives, so a requirement both documents
// state belongs in it once. #798.
func TestJoinAddsARootSecurityRequirementOnce(t *testing.T) {
	tests := []struct {
		name               string
		left, right, wants string
	}{
		{"the same list", "[{key: []}]", "[{key: []}]", "[{key: []}]"},
		{"the same list with an empty requirement", "[{key: []}, {}]", "[{key: []}, {}]", "[{key: []}, {}]"},
		{"scopes in another order", "[{oauth: [read, write]}]", "[{oauth: [write, read]}]", "[{oauth: [read, write]}]"},
		{"two schemes at once", "[{key: [], oauth: [read]}]", "[{oauth: [read], key: []}]", "[{key: [], oauth: [read]}]"},
		{"one new and one held", "[{key: []}]", "[{oauth: [read]}, {key: []}]", "[{key: []}, {oauth: [read]}]"},
		{"stated twice by the second document", "[]", "[{key: []}, {key: []}]", "[{key: []}]"},
		{"other scopes", "[{oauth: [read]}]", "[{oauth: [read, write]}, {oauth: []}]", "[{oauth: [read]}, {oauth: [read, write]}, {oauth: []}]"},
		{"one scope that reads as two", "[{oauth: [a, b]}]", "[{oauth: ['a b']}, {oauth: ['a\", \"b']}]", "[{oauth: [a, b]}, {oauth: ['a b']}, {oauth: ['a\", \"b']}]"},
		{"one scheme of two", "[{key: [], oauth: [read]}]", "[{key: []}]", "[{key: [], oauth: [read]}, {key: []}]"},
		{"names in another case", "[{key: []}]", "[{Key: []}]", "[{key: []}, {Key: []}]"},
	}
	for _, header := range []string{`swagger: "2.0"`, "openapi: 3.1.0"} {
		parse := func(t *testing.T, security string) parser.ParseResult {
			t.Helper()
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(
				header + "\ninfo: {title: t, version: '1'}\npaths: {}\nsecurity: " + security + "\n")))
			require.NoError(t, err)
			return *parsed
		}
		for _, tt := range tests {
			t.Run(header+" "+tt.name, func(t *testing.T) {
				config := DefaultConfig()
				left, right := parse(t, tt.left), parse(t, tt.right)
				result, err := New(config).JoinParsed([]parser.ParseResult{left, right})
				require.NoError(t, err)

				want := parse(t, tt.wants)
				assert.Equal(t, rootSecurity(t, want.Document), rootSecurity(t, result.Document))
				assert.Equal(t, rootSecurity(t, parse(t, tt.right).Document), rootSecurity(t, right.Document), "the source changed")
			})
		}
	}
}

func rootSecurity(t *testing.T, doc any) []parser.SecurityRequirement {
	t.Helper()
	switch doc := doc.(type) {
	case *parser.OAS2Document:
		return doc.Security
	case *parser.OAS3Document:
		return doc.Security
	}
	require.Failf(t, "no document", "%T", doc)
	return nil
}
