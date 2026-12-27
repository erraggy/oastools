package validator

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// The result a validation hands on has to stay refusable: its document is still
// the one missing the value.
func TestToParseResultKeepsTypeErrors(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    A: {type: object, required: name}
`)))
	require.NoError(t, err)
	result, err := ValidateWithOptions(WithParsed(*parsed))
	require.NoError(t, err)

	handedOn := result.ToParseResult()

	require.ErrorIs(t, handedOn.InvalidTypeError(), parser.ErrInvalidType)
	assert.Len(t, handedOn.Errors, 1)
}

// With a value of the wrong type anywhere, the rules ask of every object whether a
// field of it was one. Building the path of each such field would cost the length
// of the keys above it, which the author chooses, times the number of objects.
func TestOneTypeFaultDoesNotCostAPathForEachObject(t *testing.T) {
	const (
		objects = 200
		keySize = 100_000
	)
	key := strings.Repeat("a", keySize)
	repeated := func(format string) string {
		entries := make([]string, 0, objects)
		for i := range objects {
			entries = append(entries, fmt.Sprintf(format, 100+i))
		}
		return strings.Join(entries, ", ")
	}
	const ok = `"responses": {"200": {"description": "ok"}}`
	for name, tt := range map[string]struct{ version, rest string }{
		"parameters": {`"openapi": "3.0.3"`, `"paths": {"/` + key + `": {"parameters": [` +
			repeated(`{"name": "n%d", "in": "query", "schema": {}}`) + `]}}`},
		"parameters with content": {`"openapi": "3.0.3"`, `"paths": {"/` + key + `": {"parameters": [` +
			repeated(`{"name": "n%d", "in": "query", "content": {"a/b": {}}}`) + `]}}`},
		"parameters at 2.0": {`"swagger": "2.0"`, `"paths": {"/` + key + `": {"parameters": [` +
			repeated(`{"name": "n%d", "in": "query", "type": "string"}`) + `]}}`},
		"headers": {`"openapi": "3.0.3"`, `"paths": {"/` + key + `": {"get": {"responses": {"200": {"description": "ok", "headers": {` +
			repeated(`"X-%d": {"content": {"a/b": {}}}`) + `}}}}}}`},
		"responses": {`"openapi": "3.0.3"`, `"paths": {"/` + key + `": {"get": {"responses": {` +
			repeated(`"%d": {"description": "ok"}`) + `}}}}`},
		"request bodies": {`"openapi": "3.0.3"`, `"paths": {"/` + key + `": {"post": {` + ok + `, "callbacks": {` +
			repeated(`"c%d": {"https://h": {"post": {"requestBody": {"content": {"a/b": {}}}, `+ok+`}}}`) + `}}}}`},
		"schemas": {`"openapi": "3.0.3"`, `"paths": {}, "components": {"schemas": {"` + key + `": {"properties": {` +
			repeated(`"p%d": {"type": "string"}`) + `}}}}`},
	} {
		t.Run(name, func(t *testing.T) {
			allocated := func(title string) uint64 {
				parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(
					`{` + tt.version + `, "info": {"title": ` + title + `, "version": "1"}, ` + tt.rest + `}`)))
				require.NoError(t, err)
				fewest := ^uint64(0)
				for range 3 {
					var before, after runtime.MemStats
					runtime.ReadMemStats(&before)
					_, err = ValidateWithOptions(WithParsed(*parsed))
					runtime.ReadMemStats(&after)
					require.NoError(t, err)
					fewest = min(fewest, after.TotalAlloc-before.TotalAlloc)
				}
				return fewest
			}
			assert.Less(t, allocated("5"), allocated(`"t"`)+objects*keySize/4)
		})
	}
}
