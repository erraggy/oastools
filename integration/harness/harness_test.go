//go:build integration

package harness

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A scenario that is misspelled must not load: it would pass while checking nothing.
func TestLoadScenarioRejectsWhatItWouldIgnore(t *testing.T) {
	cases := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "unknown step key",
			yaml: `
name: typo
base: petstore-oas30
pipeline:
  - step: parse
    assertion:
      - schemas-exist: [Pet]
`,
			wantErr: "assertion",
		},
		{
			name: "unknown assertion",
			yaml: `
name: typo
base: petstore-oas30
pipeline:
  - step: parse
    assertions:
      - schema-exist: [Pet]
`,
			wantErr: "schema-exist",
		},
		{
			name: "empty assertion",
			yaml: `
name: empty
base: petstore-oas30
pipeline:
  - step: parse
    assertions:
      - {}
`,
			wantErr: "exactly one",
		},
		{
			name: "assertion with an empty list",
			yaml: `
name: empty
base: petstore-oas30
pipeline:
  - step: parse
    assertions:
      - schemas-exist: []
`,
			wantErr: "exactly one",
		},
		{
			name: "two checks in one assertion",
			yaml: `
name: two
base: petstore-oas30
pipeline:
  - step: parse
    assertions:
      - schema-count: 2
        schemas-exist: [Pet]
`,
			wantErr: "exactly one",
		},
		{
			name: "unknown config key",
			yaml: `
name: config
base: petstore-oas30
pipeline:
  - step: parse
  - step: convert
    config:
      target-version: "3.1.0"
      stirct: true
`,
			wantErr: "stirct",
		},
		{
			name: "unknown enabled fix",
			yaml: `
name: fix
base: petstore-oas30
pipeline:
  - step: parse
  - step: fix
    config:
      enabled: [csv-enum]
`,
			wantErr: "csv-enum",
		},
		{
			name: "enabled is neither all nor a list",
			yaml: `
name: fix
base: petstore-oas30
pipeline:
  - step: parse
  - step: fix
    config:
      enabled: csv-enums
`,
			wantErr: "enabled",
		},
		{
			name: "unknown fix in no-fixes-applied",
			yaml: `
name: fix
base: petstore-oas30
pipeline:
  - step: parse
  - step: fix
    assertions:
      - no-fixes-applied: [csv-enum]
`,
			wantErr: "csv-enum",
		},
		{
			name: "unknown fix in fixes-applied",
			yaml: `
name: fix
base: petstore-oas30
pipeline:
  - step: parse
  - step: fix
    assertions:
      - fixes-applied:
          csv-enum: 0
`,
			wantErr: "csv-enum",
		},
		{
			name: "error-contains without expect error",
			yaml: `
name: error
base: petstore-oas30
pipeline:
  - step: parse
    error-contains: boom
`,
			wantErr: "error-contains",
		},
		{
			name: "assertion on validate-all",
			yaml: `
name: all
inputs:
  - base: petstore-oas30
pipeline:
  - step: parse-all
  - step: validate-all
    assertions:
      - error-count: 0
`,
			wantErr: "every document",
		},
		{
			name: "validate-all expecting invalid",
			yaml: `
name: all
inputs:
  - base: petstore-oas30
pipeline:
  - step: parse-all
  - step: validate-all
    expect: invalid
`,
			wantErr: "every document",
		},
		{
			name: "assertions beside expect error",
			yaml: `
name: ignored
base: petstore-oas30
pipeline:
  - step: parse
  - step: validate
    expect: error
    error-contains: boom
    assertions:
      - error-count: 0
`,
			wantErr: "never checked",
		},
		{
			name: "expect error without error-contains",
			yaml: `
name: ignored
base: petstore-oas30
pipeline:
  - step: parse
  - step: validate
    expect: error
`,
			wantErr: "needs error-contains",
		},
		{
			name: "expect invalid on a step that does not validate",
			yaml: `
name: ignored
base: petstore-oas30
pipeline:
  - step: parse
  - step: convert
    expect: invalid
    config:
      target-version: 3.1.0
`,
			wantErr: "only read by validate",
		},
		{
			name: "expect valid on a step that does not validate",
			yaml: `
name: ignored
base: petstore-oas30
pipeline:
  - step: parse
  - step: fix
    expect: valid
`,
			wantErr: "only read by validate",
		},
		{
			name: "config bool given a string",
			yaml: `
name: ignored
base: petstore-oas30
pipeline:
  - step: parse
  - step: convert
    config:
      target-version: 3.1.0
      strict: "yes"
`,
			wantErr: "strict",
		},
		{
			name: "config string given a number",
			yaml: `
name: ignored
base: petstore-oas30
pipeline:
  - step: parse
  - step: convert
    config:
      target-version: 3.1
`,
			wantErr: "target-version",
		},
		{
			name: "diff source is not current",
			yaml: `
name: ignored
base: petstore-oas30
pipeline:
  - step: parse
  - step: diff
    config:
      source: curren
`,
			wantErr: "source",
		},
		{
			name: "diff target is not an index",
			yaml: `
name: ignored
base: petstore-oas30
pipeline:
  - step: parse
  - step: diff
    config:
      target: current
`,
			wantErr: "target",
		},
		{
			name: "problems without a parse step",
			yaml: `
name: ignored
inputs:
  - base: petstore-oas30
problems:
  unused-schemas: [Orphan]
pipeline:
  - step: parse-all
`,
			wantErr: "problems",
		},
		{
			name: "base without a parse step",
			yaml: `
name: ignored
inputs:
  - base: petstore-oas30
base: petstore-oas30
pipeline:
  - step: parse-all
`,
			wantErr: "base",
		},
		{
			name: "inputs without a parse-all step",
			yaml: `
name: ignored
base: petstore-oas30
inputs:
  - base: petstore-oas30
pipeline:
  - step: parse
`,
			wantErr: "inputs",
		},
		{
			name: "step after an expected error",
			yaml: `
name: continues
base: petstore-oas30
pipeline:
  - step: parse
  - step: convert
    expect: error
    error-contains: boom
  - step: validate
`,
			wantErr: "last step",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "scenario.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tc.yaml), 0o600))

			_, err := LoadScenario(path)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

// An assertion about a result that no step produced must fail, including the
// ones whose expected value is the zero value.
func TestAssertionWithoutAResultFails(t *testing.T) {
	zero, no := 0, false
	cases := map[string]Assertion{
		"schema-count":          {SchemaCount: &zero},
		"error-count":           {ErrorCount: &zero},
		"error-contains":        {ErrorContains: "x"},
		"schemas-exist":         {SchemasExist: []string{"Pet"}},
		"schemas-not-exist":     {SchemasNotExist: []string{"Pet"}},
		"fixes-applied":         {FixesApplied: map[string]int{"csv-enums": 0}},
		"no-fixes-applied":      {NoFixesApplied: []string{"csv-enums"}},
		"collision-count":       {CollisionCount: &zero},
		"target-version":        {TargetVersion: "3.0.3"},
		"warning-count":         {WarningCount: &zero},
		"warning-contains":      {WarningContains: "x"},
		"breaking-changes":      {BreakingChanges: &no},
		"breaking-change-count": {BreakingChangeCount: &zero},
		"change-count":          {ChangeCount: &zero},
		"actions-applied":       {ActionsApplied: &zero},
		"actions-skipped":       {ActionsSkipped: &zero},
	}

	for name, assertion := range cases {
		t.Run(name, func(t *testing.T) {
			got := evaluateAssertion(&PipelineContext{}, &assertion)
			assert.False(t, got.Passed)
			assert.Contains(t, got.Message, name)
		})
	}
}

// After parse-all there is one document per input, so a validation step has to
// say that it covers all of them.
func TestValidateAfterParseAll(t *testing.T) {
	scenario := &Scenario{Inputs: []Input{
		{Base: "petstore-oas30"},
		{Base: "petstore-oas30", Problems: Problems{
			MissingPathParams: []MissingPathParam{{Path: "/things/{thingId}", Method: "get"}},
		}},
	}}
	parsed := func(t *testing.T) *PipelineContext {
		pc := &PipelineContext{BasesDir: filepath.Join("..", "bases"), Scenario: scenario}
		result := ExecuteStep(t, pc, &Step{Name: "parse-all"})
		require.True(t, result.Success, "parse-all: %v", result.Error)
		return pc
	}

	t.Run("validate refuses several documents", func(t *testing.T) {
		result := ExecuteStep(t, parsed(t), &Step{Name: "validate", Expect: "valid"})
		require.False(t, result.Success)
		assert.Contains(t, result.Error.Error(), "validate-all")
	})

	t.Run("validate accepts the only document", func(t *testing.T) {
		pc := &PipelineContext{
			BasesDir: filepath.Join("..", "bases"),
			Scenario: &Scenario{Inputs: []Input{{Base: "petstore-oas30"}}},
		}
		require.True(t, ExecuteStep(t, pc, &Step{Name: "parse-all"}).Success)

		result := ExecuteStep(t, pc, &Step{Name: "validate", Expect: "valid"})
		assert.True(t, result.Success, "%v", result.Error)
	})

	t.Run("validate-all needs documents", func(t *testing.T) {
		result := ExecuteStep(t, &PipelineContext{}, &Step{Name: "validate-all"})
		require.False(t, result.Success)
		assert.Contains(t, result.Error.Error(), "parse-all")
	})

	t.Run("validate-all reaches the second document", func(t *testing.T) {
		result := ExecuteStep(t, parsed(t), &Step{Name: "validate-all"})
		require.False(t, result.Success)
		assert.Contains(t, result.Error.Error(), "document 1")
	})
}

// success is the default outcome, so spelling it out must load wherever omitting it does.
func TestLoadScenarioAcceptsExplicitSuccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scenario.yaml")
	require.NoError(t, os.WriteFile(path, []byte(`
name: success
inputs:
  - base: petstore-oas30
pipeline:
  - step: parse-all
    expect: success
  - step: validate-all
    expect: success
`), 0o600))

	_, err := LoadScenario(path)
	assert.NoError(t, err)
}
