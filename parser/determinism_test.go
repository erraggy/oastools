package parser

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// structureErrors parses a document with the structure check on and returns the
// errors it reported, in order.
func structureErrors(t *testing.T, spec string) []string {
	t.Helper()
	p := New()
	p.ValidateStructure = true
	result, err := p.ParseBytes([]byte(spec))
	if result == nil {
		require.Error(t, err)
		return []string{err.Error()}
	}
	out := make([]string, 0, len(result.Errors))
	for _, e := range result.Errors {
		out = append(out, e.Error())
	}
	return out
}

// The same document gives the same errors in the same order on every run, and a
// duplicate operationId names the first operation by path, then method name, so
// the message does not depend on the order a map happens to be ranged in.
func TestStructureErrorsAreDeterministic(t *testing.T) {
	tests := []struct {
		name string
		spec string
		want []string // each must appear in the first run's errors
	}{
		{
			name: "3.0 paths",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /c:
    get: {operationId: dup, responses: {"200": {description: ok}, "9x": {description: bad}, "7x": {description: bad}}}
    put: {operationId: dup, responses: {"200": {description: ok}}}
  /b:
    get: {operationId: dup, responses: {"200": {description: ok}}}
    post: {operationId: dup, responses: {"200": {description: ok}}}
  /a:
    put: {operationId: dup, responses: {"200": {description: ok}}}
    get: {operationId: dup, responses: {"200": {description: ok}}}
  bad2: {}
  bad1: {}
`,
			want: []string{
				"duplicate operationId 'dup' at 'paths./a.put': previously defined at 'paths./a.get'",
				"duplicate operationId 'dup' at 'paths./b.get': previously defined at 'paths./a.get'",
				"duplicate operationId 'dup' at 'paths./c.get': previously defined at 'paths./a.get'",
			},
		},
		{
			name: "2.0 paths",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /c:
    get: {operationId: dup, responses: {"200": {description: ok}, "2XX": {description: bad}, "3XX": {description: bad}, "4XX": {description: bad}}}
  /b:
    get: {operationId: dup, responses: {"200": {description: ok}}}
  /a:
    post: {operationId: dup, responses: {"200": {description: ok}}}
    get: {operationId: dup, responses: {"200": {description: ok}}}
`,
			want: []string{
				"duplicate operationId 'dup' at 'paths./a.post': previously defined at 'paths./a.get'",
				"duplicate operationId 'dup' at 'paths./b.get': previously defined at 'paths./a.get'",
				"duplicate operationId 'dup' at 'paths./c.get': previously defined at 'paths./a.get'",
			},
		},
		{
			name: "3.1 webhooks",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
webhooks:
  zeta:
    post: {operationId: dup, responses: {"200": {description: ok}}}
  alpha:
    post: {operationId: dup, responses: {"200": {description: ok}}}
    get: {operationId: dup, responses: {"200": {description: ok}}}
  mid:
    post: {operationId: dup, responses: {"200": {description: ok}}}
`,
			want: []string{
				"duplicate operationId 'dup' at 'webhooks.alpha.post': previously defined at 'webhooks.alpha.get'",
				"duplicate operationId 'dup' at 'webhooks.mid.post': previously defined at 'webhooks.alpha.get'",
				"duplicate operationId 'dup' at 'webhooks.zeta.post': previously defined at 'webhooks.alpha.get'",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := structureErrors(t, tt.spec)
			joined := strings.Join(first, "\n")
			for _, want := range tt.want {
				assert.Contains(t, joined, want)
			}
			for i := 0; i < 100; i++ {
				require.Equal(t, first, structureErrors(t, tt.spec), "run %d differs from the first", i)
			}
		})
	}
}
