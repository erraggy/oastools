package validator

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// validateOnce returns every error and warning message, in the order the result
// holds them, with the structure check off so only the validator speaks.
func validateOnce(t *testing.T, spec string) []string {
	t.Helper()
	p := parser.New()
	p.ValidateStructure = false
	parseResult, err := p.ParseBytes([]byte(spec))
	require.NoError(t, err)
	v := New()
	v.IncludeWarnings = true
	result, err := v.ValidateParsed(*parseResult)
	require.NoError(t, err)
	out := make([]string, 0, len(result.Errors)+len(result.Warnings))
	for _, e := range result.Errors {
		out = append(out, e.Path+": "+e.Message)
	}
	for _, w := range result.Warnings {
		out = append(out, w.Path+": "+w.Message)
	}
	return out
}

// The first operation a duplicate operationId names is the lowest by path, then
// by method name, with paths before webhooks before component path items, so the
// message is the same on every run.
func TestDuplicateOperationIDNamesTheLowestOperation(t *testing.T) {
	tests := []struct {
		name string
		spec string
		want []string
	}{
		{
			name: "3.0 paths and methods",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /c:
    get: {operationId: dup, description: d, responses: {"200": {description: ok}}}
  /b:
    post: {operationId: dup, description: d, responses: {"200": {description: ok}}}
    get: {operationId: dup, description: d, responses: {"200": {description: ok}}}
  /a:
    put: {operationId: dup, description: d, responses: {"200": {description: ok}}}
    get: {operationId: dup, description: d, responses: {"200": {description: ok}}}
`,
			want: []string{
				"paths./a.put: Duplicate operationId 'dup' (first seen at paths./a.get)",
				"paths./b.get: Duplicate operationId 'dup' (first seen at paths./a.get)",
				"paths./b.post: Duplicate operationId 'dup' (first seen at paths./a.get)",
				"paths./c.get: Duplicate operationId 'dup' (first seen at paths./a.get)",
			},
		},
		{
			name: "2.0 paths",
			spec: `
swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /b:
    get: {operationId: dup, description: d, responses: {"200": {description: ok}}}
  /a:
    post: {operationId: dup, description: d, responses: {"200": {description: ok}}}
    get: {operationId: dup, description: d, responses: {"200": {description: ok}}}
`,
			want: []string{
				"paths./a.post: Duplicate operationId 'dup' (first seen at paths./a.get)",
				"paths./b.get: Duplicate operationId 'dup' (first seen at paths./a.get)",
			},
		},
		{
			name: "3.1 paths before webhooks before component path items",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /z:
    get: {operationId: dup, description: d, responses: {"200": {description: ok}}}
webhooks:
  hook:
    post: {operationId: dup, description: d, responses: {"200": {description: ok}}}
components:
  pathItems:
    Shared:
      get: {operationId: dup, description: d, responses: {"200": {description: ok}}}
`,
			want: []string{
				"webhooks.hook.post: Duplicate operationId 'dup' (first seen at paths./z.get)",
				"components.pathItems.Shared.get: Duplicate operationId 'dup' (first seen at paths./z.get)",
			},
		},
		{
			name: "3.1 several webhooks",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
webhooks:
  zeta:
    post: {operationId: dup, description: d, responses: {"200": {description: ok}}}
  alpha:
    post: {operationId: dup, description: d, responses: {"200": {description: ok}}}
    get: {operationId: dup, description: d, responses: {"200": {description: ok}}}
  mid:
    post: {operationId: dup, description: d, responses: {"200": {description: ok}}}
`,
			want: []string{
				"webhooks.alpha.post: Duplicate operationId 'dup' (first seen at webhooks.alpha.get)",
				"webhooks.mid.post: Duplicate operationId 'dup' (first seen at webhooks.alpha.get)",
				"webhooks.zeta.post: Duplicate operationId 'dup' (first seen at webhooks.alpha.get)",
			},
		},
		{
			name: "3.1 several component path items",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  pathItems:
    C:
      get: {operationId: dup, description: d, responses: {"200": {description: ok}}}
    A:
      put: {operationId: dup, description: d, responses: {"200": {description: ok}}}
      get: {operationId: dup, description: d, responses: {"200": {description: ok}}}
    B:
      get: {operationId: dup, description: d, responses: {"200": {description: ok}}}
`,
			want: []string{
				"components.pathItems.A.put: Duplicate operationId 'dup' (first seen at components.pathItems.A.get)",
				"components.pathItems.B.get: Duplicate operationId 'dup' (first seen at components.pathItems.A.get)",
				"components.pathItems.C.get: Duplicate operationId 'dup' (first seen at components.pathItems.A.get)",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := validateOnce(t, tt.spec)
			joined := strings.Join(first, "\n")
			for _, want := range tt.want {
				assert.Contains(t, joined, want)
			}
			for i := 0; i < 100; i++ {
				require.Equal(t, first, validateOnce(t, tt.spec), "run %d differs from the first", i)
			}
		})
	}
}
