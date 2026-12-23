package fieldrules

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// TestExclusionTablesAreWellFormed guards the tables themselves: a rule that
// names the same field twice, or carries no anchor, would report a message that
// reads as nonsense rather than failing loudly.
func TestExclusionTablesAreWellFormed(t *testing.T) {
	for _, object := range []any{&parser.Example{}, &parser.MediaType{}, &parser.Encoding{}, &parser.Parameter{}, &parser.Header{}} {
		t.Run(fmt.Sprintf("%T", object), func(t *testing.T) {
			table := exclusionsOf(object)
			require.NotEmpty(t, table)
			seen := make(map[string]bool, len(table))
			for _, rule := range table {
				assert.NotEmpty(t, rule.Object, "object label")
				assert.NotEmpty(t, rule.First, "first field")
				assert.NotEmpty(t, rule.Second, "second field")
				assert.NotEqual(t, rule.First, rule.Second, "a rule must name two distinct fields")
				assert.True(t, rule.Since.IsValid(), "since must be a version this build knows")
				assert.Contains(t, rule.Anchor, "#", "anchor must be a fragment")

				// Ordered, so that a rule stated in reverse counts as the same
				// pair: the two would report the same exclusion twice.
				a, b := rule.First, rule.Second
				if a > b {
					a, b = b, a
				}
				pair := a + "/" + b
				assert.False(t, seen[pair], "duplicate rule for %s", pair)
				seen[pair] = true
			}
		})
	}
}

// Each field a table names is one [present] reads on that object, from an empty
// value too where the parser keeps one apart from an absent field.
func TestPresentReadsEveryFieldATableNames(t *testing.T) {
	encodings := map[string]*parser.Encoding{}
	full := []any{
		&parser.Example{Value: false, ExternalValue: "a", DataValue: 0, SerializedValue: "a"},
		&parser.MediaType{Example: "", Examples: map[string]*parser.Example{}, Encoding: encodings, PrefixEncoding: []*parser.Encoding{}, ItemEncoding: &parser.Encoding{}},
		&parser.Encoding{Encoding: encodings, PrefixEncoding: []*parser.Encoding{}, ItemEncoding: &parser.Encoding{}},
		&parser.Parameter{Example: 0, Examples: map[string]*parser.Example{}},
		&parser.Header{Example: 0, Examples: map[string]*parser.Example{}},
	}
	for _, object := range full {
		empty := reflect.New(reflect.TypeOf(object).Elem()).Interface()
		for _, rule := range exclusionsOf(object) {
			for _, field := range []string{rule.First, rule.Second} {
				assert.True(t, present(object, field), "%s of %T", field, object)
				assert.False(t, present(empty, field), "%s of %T", field, object)
			}
		}
		assert.False(t, present(object, "description"))
		assert.Equal(t, exclusionsOf(object), Broken(object, parser.OASVersion320))
		assert.Zero(t, testing.AllocsPerRun(10, func() { Broken(empty, parser.OASVersion320) }))
	}
	assert.Nil(t, Broken(&parser.Info{}, parser.OASVersion320))
	assert.False(t, present(&parser.Info{}, "title"))
	assert.Len(t, Broken(full[0], parser.OASVersion310), 1, "3.1 excludes value and externalValue alone")
	assert.Len(t, Broken(full[0], parser.Unknown), 4, "a version not known is held to every rule")
}

func TestSelfFault(t *testing.T) {
	for _, self := range []string{"https://example.com/a", "/a", "a.yaml"} {
		assert.Empty(t, SelfFault(self))
	}
	assert.Equal(t, `$self must be a URI reference (RFC 3986), but "a b" is not one`, SelfFault("a b"))
	assert.Equal(t, `$self must not contain a fragment, but "/a#b" does: it is the document's base URI`, SelfFault("/a#b"))
}
