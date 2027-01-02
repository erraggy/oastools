package validator

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// enumFoundMessages validates doc and returns its enum warnings as "path: message".
func enumFoundMessages(t *testing.T, doc string) []string {
	t.Helper()
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(doc)))
	require.NoError(t, err)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)
	var got []string
	for _, w := range result.Warnings {
		if strings.Contains(w.Message, "Enum value must be") {
			got = append(got, w.Path+": "+w.Message)
		}
	}
	return got
}

// An enum member of the wrong type is named by what it is in the document, so
// the warning reads the same whichever format the document was read from. A YAML
// parse holds 1 as an int and a JSON parse as a float64, and the message used to
// name the Go type.
func TestEnumWarningNamesTheValueTheSameFromYAMLAndJSON(t *testing.T) {
	yamlDoc := `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    B: {type: boolean, enum: [1, "true", [x]]}
    I: {type: integer, enum: [a, 1.5, true, {k: v}]}
    N: {type: number, enum: [a, true]}
    S: {type: string, enum: [a, 1, 1.5, true, [x], {k: v}, 1000000, null]}
`
	jsonDoc := `{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "paths": {},
  "components": {"schemas": {
    "B": {"type": "boolean", "enum": [1, "true", ["x"]]},
    "I": {"type": "integer", "enum": ["a", 1.5, true, {"k": "v"}]},
    "N": {"type": "number", "enum": ["a", true]},
    "S": {"type": "string", "enum": ["a", 1, 1.5, true, ["x"], {"k": "v"}, 1000000, null]}
  }}
}`
	want := []string{
		"components.schemas.B.enum[0]: Enum value must be a boolean (found number)",
		"components.schemas.B.enum[1]: Enum value must be a boolean (found string)",
		"components.schemas.B.enum[2]: Enum value must be a boolean (found array)",
		"components.schemas.I.enum[0]: Enum value must be an integer (found string)",
		"components.schemas.I.enum[1]: Enum value must be an integer (found 1.5)",
		"components.schemas.I.enum[2]: Enum value must be an integer (found boolean)",
		"components.schemas.I.enum[3]: Enum value must be an integer (found object)",
		"components.schemas.N.enum[0]: Enum value must be a number (found string)",
		"components.schemas.N.enum[1]: Enum value must be a number (found boolean)",
		"components.schemas.S.enum[1]: Enum value must be a string (found number)",
		"components.schemas.S.enum[2]: Enum value must be a string (found number)",
		"components.schemas.S.enum[3]: Enum value must be a string (found boolean)",
		"components.schemas.S.enum[4]: Enum value must be a string (found array)",
		"components.schemas.S.enum[5]: Enum value must be a string (found object)",
		"components.schemas.S.enum[6]: Enum value must be a string (found number)",
		"components.schemas.S.enum[7]: Enum value must be a string (found null)",
	}
	assert.Equal(t, want, enumFoundMessages(t, yamlDoc), "YAML")
	assert.Equal(t, want, enumFoundMessages(t, jsonDoc), "JSON")
}

// An unquoted YAML date is a string, as OpenAPI's tags have none for a date (#613).
func TestEnumTakesAnUnquotedDateForAString(t *testing.T) {
	doc := `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    S: {type: string, enum: [2024-01-02]}
`
	assert.Empty(t, enumFoundMessages(t, doc))
}

// A document built in Go can hold a time, which the warning names in the
// document's terms and not as a Go type.
func TestEnumMemberKindForATime(t *testing.T) {
	assert.Equal(t, "date", enumMemberKind(time.Time{}))
}

// A non-finite number is no JSON number. YAML can write one (.nan, .inf), and
// the warning names it as written, for an integer enum and a number enum alike.
func TestEnumWarningNamesANonFiniteNumber(t *testing.T) {
	doc := `
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    I: {type: integer, enum: [.nan, .inf, -.inf]}
    N: {type: number, enum: [.nan, .inf, -.inf]}
`
	assert.Equal(t, []string{
		"components.schemas.I.enum[0]: Enum value must be an integer (found .nan)",
		"components.schemas.I.enum[1]: Enum value must be an integer (found .inf)",
		"components.schemas.I.enum[2]: Enum value must be an integer (found -.inf)",
		"components.schemas.N.enum[0]: Enum value must be a number (found .nan)",
		"components.schemas.N.enum[1]: Enum value must be a number (found .inf)",
		"components.schemas.N.enum[2]: Enum value must be a number (found -.inf)",
	}, enumFoundMessages(t, doc))
}

// An object brought in from a YAML file a $ref names can have keys that are not
// text ({200: a}), which that decode holds as a map[any]any. It is an object.
func TestEnumMemberKindForAnObjectWithNonTextKeys(t *testing.T) {
	assert.Equal(t, "object", enumMemberKind(map[any]any{200: "a"}))
}

// A float32, which only a document built in Go holds, and the widest integer a
// parse yields are numbers like any other.
func TestEnumMemberKindForOtherNumberTypes(t *testing.T) {
	assert.Equal(t, ".inf", enumMemberKind(float32(math.Inf(1))))
	assert.Equal(t, "-.inf", enumMemberKind(float32(math.Inf(-1))))
	assert.Equal(t, "number", enumMemberKind(float32(1.5)))
	assert.Equal(t, "number", enumMemberKind(uint64(1)))
}
