//go:build integration

package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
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
		{
			name: "unknown strategy value",
			yaml: `
name: values
base: petstore-oas30
pipeline:
  - step: parse
  - step: join
    config:
      strategy: accept-lfet
`,
			wantErr: "strategy",
		},
		{
			name: "unknown path-strategy value",
			yaml: `
name: values
base: petstore-oas30
pipeline:
  - step: parse
  - step: join
    config:
      path-strategy: accept-lfet
`,
			wantErr: "path-strategy",
		},
		{
			name: "unknown schema-strategy value",
			yaml: `
name: values
base: petstore-oas30
pipeline:
  - step: parse
  - step: join
    config:
      schema-strategy: accept-lfet
`,
			wantErr: "schema-strategy",
		},
		{
			name: "unknown component-strategy value",
			yaml: `
name: values
base: petstore-oas30
pipeline:
  - step: parse
  - step: join
    config:
      component-strategy: accept-lfet
`,
			wantErr: "component-strategy",
		},
		{
			name: "extension-strategy value valid only for other sections",
			yaml: `
name: values
base: petstore-oas30
pipeline:
  - step: parse
  - step: join
    config:
      extension-strategy: rename-left
`,
			wantErr: "extension-strategy",
		},
		{
			name: "unknown equivalence-mode value",
			yaml: `
name: values
base: petstore-oas30
pipeline:
  - step: parse
  - step: join
    config:
      equivalence-mode: accept-lfet
`,
			wantErr: "equivalence-mode",
		},
		{
			name: "empty enabled list",
			yaml: `
name: values
base: petstore-oas30
pipeline:
  - step: parse
  - step: fix
    config:
      enabled: []
`,
			wantErr: "enabled",
		},
		{
			name: "negative diff source",
			yaml: `
name: values
base: petstore-oas30
pipeline:
  - step: parse
  - step: diff
    config:
      source: -1
`,
			wantErr: "source",
		},
		{
			name: "negative diff target",
			yaml: `
name: values
base: petstore-oas30
pipeline:
  - step: parse
  - step: diff
    config:
      target: -1
`,
			wantErr: "target",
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

// parsedSet is a pipeline just after parse-all of the given bases.
func parsedSet(t *testing.T, bases ...string) *PipelineContext {
	t.Helper()
	scenario := &Scenario{}
	for _, base := range bases {
		scenario.Inputs = append(scenario.Inputs, Input{Base: base})
	}
	pc := &PipelineContext{BasesDir: filepath.Join("..", "bases"), Scenario: scenario, StepData: map[string]any{}}
	result := ExecuteStep(t, pc, &Step{Name: "parse-all"})
	require.True(t, result.Success, "parse-all: %v", result.Error)
	return pc
}

func assertRefused(t *testing.T, pc *PipelineContext, step Step, want string) {
	t.Helper()
	result := ExecuteStep(t, pc, &step)
	require.False(t, result.Success)
	assert.Contains(t, result.Error.Error(), want)
}

// A step that works on one document must not quietly take the first of several.
func TestSingleDocumentStepsNeedOneDocument(t *testing.T) {
	steps := []Step{
		{Name: "fix"},
		{Name: "convert", Config: map[string]any{"target-version": "3.1.0"}},
		{Name: "overlay", Config: map[string]any{"overlay-file": "unused.yaml"}},
		{Name: "generate"},
		{Name: "diff", Config: map[string]any{"source": "current"}},
	}
	for _, step := range steps {
		t.Run(step.Name, func(t *testing.T) {
			assertRefused(t, parsedSet(t, "petstore-oas30", "petstore-oas30"), step, "one document")
		})
	}

	t.Run("fix-all keeps several documents", func(t *testing.T) {
		pc := parsedSet(t, "petstore-oas30", "petstore-oas30")
		require.True(t, ExecuteStep(t, pc, &Step{Name: "fix-all"}).Success)
		assertRefused(t, pc, Step{Name: "validate"}, "validate-all")
	})

	t.Run("assertion about one document", func(t *testing.T) {
		pc := parsedSet(t, "petstore-oas30", "petstore-oas30")
		got := evaluateAssertion(pc, &Assertion{SchemasExist: []string{"Pet"}})
		assert.False(t, got.Passed)
	})

	t.Run("join leaves one document", func(t *testing.T) {
		pc := parsedSet(t, "petstore-oas30", "petstore-oas30")
		join := joinAcceptingLeft()
		require.True(t, ExecuteStep(t, pc, &join).Success)
		result := ExecuteStep(t, pc, &Step{Name: "validate", Expect: "valid"})
		assert.True(t, result.Success, "%v", result.Error)
	})
}

// A step over every document must not reread what an earlier step has replaced.
func TestMultiDocumentStepsNeedTheCurrentSet(t *testing.T) {
	multi := []string{"join", "validate-all", "fix-all", "convert-all"}
	config := map[string]map[string]any{"convert-all": {"target-version": "3.1.0"}}

	for _, name := range multi {
		t.Run(name+" after join", func(t *testing.T) {
			pc := parsedSet(t, "petstore-oas30", "petstore-oas30")
			join := joinAcceptingLeft()
			require.True(t, ExecuteStep(t, pc, &join).Success)
			assertRefused(t, pc, Step{Name: name, Config: config[name]}, "parse-all")
		})
	}

	t.Run("validate-all after fix of the only document", func(t *testing.T) {
		pc := parsedSet(t, "petstore-oas30")
		require.True(t, ExecuteStep(t, pc, &Step{Name: "fix"}).Success)
		assertRefused(t, pc, Step{Name: "validate-all"}, "parse-all")
	})
}

// A problem that changes nothing leaves a scenario testing the unchanged base.
func TestProblemThatInjectsNothingFails(t *testing.T) {
	cases := map[string]Problems{
		"unknown method":       {AddEndpoint: []AddEndpointConfig{{Path: "/health", Method: "gett"}}},
		"absent response code": {RemoveResponseCode: []RemoveResponseCodeConfig{{Path: "/pets", Method: "get", Code: "418"}}},
		"one duplicate":        {DuplicateOperationIDs: []DuplicateOperationID{{ID: "x", Count: 1}}},
		"unread copy-from":     {DuplicateSchemaDifferent: []DuplicateSchema{{Name: "Pet", CopyFrom: "NewPet"}}},
		"no path template":     {MissingPathParams: []MissingPathParam{{Path: "/things", Method: "get"}}},
		"legal schema name":    {GenericSchemas: []string{"PetResponse"}},
		"enum without a comma": {CSVEnums: []CSVEnum{{Schema: "Status", Values: "1"}}},
		"endpoint that exists": {AddEndpoint: []AddEndpointConfig{{Path: "/pets", Method: "get"}}},
		// An injector that adds something new must not replace what the base declares
		"endpoint on a path that exists": {AddEndpoint: []AddEndpointConfig{{Path: "/pets/{petId}", Method: "post"}}},
		"missing params on that path":    {MissingPathParams: []MissingPathParam{{Path: "/pets/{petId}", Method: "post"}}},
		"empty path that exists":         {EmptyPaths: []string{"/pets"}},
		"duplicate ids twice":            {DuplicateOperationIDs: []DuplicateOperationID{{ID: "x", Count: 2}, {ID: "x", Count: 2}}},
		// What the fixer would not repair is not a problem for it
		"unclosed template":   {MissingPathParams: []MissingPathParam{{Path: "/things/{", Method: "get"}}},
		"empty template":      {MissingPathParams: []MissingPathParam{{Path: "/things/{}", Method: "get"}}},
		"enum with no number": {CSVEnums: []CSVEnum{{Schema: "Status", Values: "a,b"}}},
		"header param twice, other case": {AddOptionalParam: []AddOptionalParamConfig{
			{Path: "/pets", Method: "get", ParamName: "x-trace", In: "header"},
			{Path: "/pets", Method: "get", ParamName: "X-Trace", In: "header"},
		}},
		"unused schema that exists":      {UnusedSchemas: []string{"Pet"}},
		"semantic duplicate that exists": {SemanticDuplicate: []SemanticDuplicateConfig{{Original: "Pet", DuplicateName: "NewPet"}}},
		"generic schema twice":           {GenericSchemas: []string{"Response[Pet]", "Response[Pet]"}},
		"csv enum twice":                 {CSVEnums: []CSVEnum{{Schema: "Status", Values: "1,2"}, {Schema: "Status", Values: "3,4"}}},
		"required param that exists":     {AddRequiredParam: []AddRequiredParamConfig{{Path: "/pets", Method: "get", ParamName: "limit", In: "query"}}},
		"optional param that exists":     {AddOptionalParam: []AddOptionalParamConfig{{Path: "/pets", Method: "get", ParamName: "limit", In: "query"}}},
	}
	for name, problems := range cases {
		t.Run(name, func(t *testing.T) {
			pc := &PipelineContext{
				BasePath: filepath.Join("..", "bases", "petstore-oas30.yaml"),
				Scenario: &Scenario{Problems: problems},
			}
			assertRefused(t, pc, Step{Name: "parse"}, "problem injection failed")
		})
	}
}

func joinAcceptingLeft() Step {
	return Step{Name: "join", Config: map[string]any{"schema-strategy": "accept-left", "path-strategy": "accept-left"}}
}

// A result describes the document it came from, so replacing the document drops it.
func TestReplacingTheDocumentDropsStaleResults(t *testing.T) {
	parsed := func(t *testing.T) *PipelineContext {
		pc := &PipelineContext{
			BasePath: filepath.Join("..", "bases", "petstore-oas30.yaml"),
			Scenario: &Scenario{},
			StepData: map[string]any{},
		}
		t.Cleanup(func() {
			for _, dir := range pc.TempDirs {
				assert.NoError(t, os.RemoveAll(dir))
			}
		})
		require.True(t, ExecuteStep(t, pc, &Step{Name: "parse"}).Success)
		return pc
	}
	convert := Step{Name: "convert", Config: map[string]any{"target-version": "3.1.0"}}
	zero := 0

	t.Run("validation", func(t *testing.T) {
		pc := parsed(t)
		require.True(t, ExecuteStep(t, pc, &Step{Name: "validate"}).Success)
		require.True(t, ExecuteStep(t, pc, &convert).Success)
		assert.False(t, evaluateAssertion(pc, &Assertion{ErrorCount: &zero}).Passed)
	})

	t.Run("generated code", func(t *testing.T) {
		pc := parsed(t)
		require.True(t, ExecuteStep(t, pc, &Step{Name: "generate"}).Success)
		require.True(t, ExecuteStep(t, pc, &convert).Success)
		assertRefused(t, pc, Step{Name: "build"}, "prior generate")
	})

	t.Run("parse starts over", func(t *testing.T) {
		pc := parsed(t)
		require.True(t, ExecuteStep(t, pc, &convert).Success)
		require.True(t, ExecuteStep(t, pc, &Step{Name: "parse"}).Success)
		assert.False(t, evaluateAssertion(pc, &Assertion{WarningCount: &zero}).Passed)
	})

	t.Run("validate-all has no single result", func(t *testing.T) {
		pc := parsedSet(t, "petstore-oas30", "petstore-oas30")
		require.True(t, ExecuteStep(t, pc, &Step{Name: "validate-all"}).Success)
		assert.False(t, evaluateAssertion(pc, &Assertion{ErrorCount: &zero}).Passed)
	})
}

// QUERY is an operation like any other to the injectors that look one up.
func TestProblemsReachQueryOperations(t *testing.T) {
	cases := map[string]Problems{
		"add parameter":    {AddOptionalParam: []AddOptionalParamConfig{{Path: "/pets/search", Method: "query", ParamName: "q", In: "query"}}},
		"remove operation": {RemoveOperation: []RemoveOperationConfig{{Path: "/pets/search", Method: "query"}}},
	}
	for name, problems := range cases {
		t.Run(name, func(t *testing.T) {
			pc := &PipelineContext{
				BasePath: filepath.Join("..", "bases", "petstore-oas32.yaml"),
				Scenario: &Scenario{Problems: problems},
			}
			result := ExecuteStep(t, pc, &Step{Name: "parse"})
			assert.True(t, result.Success, "%v", result.Error)
		})
	}
}

// Every scenario the README shows must load, so a new refusal cannot outlaw a
// documented spelling.
func TestReadmeExamplesLoad(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join("..", "README.md"))
	require.NoError(t, err)

	scenarios := 0
	for _, block := range strings.Split(string(readme), "```yaml\n")[1:] {
		body, _, closed := strings.Cut(block, "```")
		require.True(t, closed)
		if strings.HasPrefix(body, "assertions:") {
			body = "name: assertions\nbase: petstore-oas30\npipeline:\n  - step: parse\n    " +
				strings.ReplaceAll(body, "\n", "\n    ")
		}
		path := filepath.Join(t.TempDir(), "scenario.yaml")
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		_, err := LoadScenario(path)
		assert.NoError(t, err, "README example:\n%s", body)
		scenarios++
	}
	assert.Equal(t, 3, scenarios)
}

// A file or document the loader would pass over is a scenario that never runs.
func TestLoaderPassesOverNothing(t *testing.T) {
	const scenario = `
name: one
base: petstore-oas30
pipeline:
  - step: parse
`
	write := func(t *testing.T, name, content string) string {
		path := filepath.Join(t.TempDir(), name)
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		return path
	}

	t.Run("second document", func(t *testing.T) {
		_, err := LoadScenario(write(t, "two.yaml", scenario+"---"+scenario))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "one document")
	})

	t.Run("misnamed file", func(t *testing.T) {
		_, err := LoadAllScenarios(filepath.Dir(write(t, "typo.yamll", scenario)))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "typo.yamll")
	})
}

// A default response is declared apart from the status codes.
func TestRemoveDefaultResponse(t *testing.T) {
	doc := &parser.ParseResult{Version: "3.0.3", OASVersion: parser.OASVersion303, Document: &parser.OAS3Document{
		Paths: parser.Paths{"/a": {Get: &parser.Operation{Responses: &parser.Responses{Default: &parser.Response{}}}}},
	}}
	remove := Problems{RemoveResponseCode: []RemoveResponseCodeConfig{{Path: "/a", Method: "get", Code: "default"}}}

	require.NoError(t, InjectProblems(doc, &remove))
	oas3, ok := doc.OAS3Document()
	require.True(t, ok)
	assert.Nil(t, oas3.Paths["/a"].Get.Responses.Default)
	assert.Error(t, InjectProblems(doc, &remove), "there is no default left to remove")
}

func TestParseDropsTheEarlierDocumentSet(t *testing.T) {
	pc := parsedSet(t, "petstore-oas30", "petstore-oas30")
	pc.BasePath = filepath.Join("..", "bases", "petstore-oas30.yaml")
	require.True(t, ExecuteStep(t, pc, &Step{Name: "parse"}).Success)
	assertRefused(t, pc, Step{Name: "diff"}, "out of range")
}

// Each version's injector keeps its own paths.
func TestDuplicateOperationIDsDoNotReplaceTheirOwnPathsInOAS2(t *testing.T) {
	pc := &PipelineContext{
		BasePath: filepath.Join("..", "bases", "petstore-oas2.yaml"),
		Scenario: &Scenario{Problems: Problems{
			DuplicateOperationIDs: []DuplicateOperationID{{ID: "x", Count: 2}, {ID: "x", Count: 2}},
		}},
	}
	assertRefused(t, pc, Step{Name: "parse"}, "already exists")
}

// Which names the fixer renames depends on the version.
func TestGenericSchemaProblemFollowsTheVersion(t *testing.T) {
	inject := func(t *testing.T, base string) StepResult {
		pc := &PipelineContext{
			BasePath: filepath.Join("..", "bases", base+".yaml"),
			Scenario: &Scenario{Problems: Problems{GenericSchemas: []string{"Pet@v1"}}},
		}
		return ExecuteStep(t, pc, &Step{Name: "parse"})
	}

	assert.True(t, inject(t, "petstore-oas30").Success)
	assert.False(t, inject(t, "petstore-oas2").Success, "2.0 allows the name")
}

func TestUnclosedTemplateIsNoProblemInOAS2(t *testing.T) {
	pc := &PipelineContext{
		BasePath: filepath.Join("..", "bases", "petstore-oas2.yaml"),
		Scenario: &Scenario{Problems: Problems{
			MissingPathParams: []MissingPathParam{{Path: "/things/{", Method: "get"}},
		}},
	}
	assertRefused(t, pc, Step{Name: "parse"}, "finds no missing-path-parameter")
}

// A scenario may expect validate-all to fail, naming the document that does.
func TestLoadScenarioAcceptsAnExpectedValidateAllFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scenario.yaml")
	require.NoError(t, os.WriteFile(path, []byte(`
name: expected
inputs:
  - base: petstore-oas30
pipeline:
  - step: parse-all
  - step: validate-all
    expect: error
    error-contains: "document 0"
`), 0o600))

	_, err := LoadScenario(path)
	assert.NoError(t, err)
}

// The join step hands extension-strategy to the joiner, which refuses a
// strategy the other sections take, and the loader accepts the three it takes.
func TestJoinStepTakesExtensionStrategy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scenario.yaml")
	require.NoError(t, os.WriteFile(path, []byte(`
name: extension strategy
inputs:
  - base: petstore-oas30
  - base: petstore-oas30
pipeline:
  - step: parse-all
  - step: join
    config:
      path-strategy: accept-left
      schema-strategy: accept-left
      extension-strategy: fail
`), 0o600))
	_, err := LoadScenario(path)
	require.NoError(t, err)

	pc := parsedSet(t, "petstore-oas30", "petstore-oas30")
	join := joinAcceptingLeft()
	join.Config["extension-strategy"] = "rename-left"
	assertRefused(t, pc, join, `invalid extension strategy "rename-left"`)
}
