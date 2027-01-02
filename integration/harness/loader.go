//go:build integration

package harness

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/fixer"
	"github.com/erraggy/oastools/joiner"
)

// LoadScenario loads a single scenario from a YAML file.
func LoadScenario(path string) (*Scenario, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("harness: failed to read scenario file %s: %w", path, err)
	}

	// An unknown key is an error: ignoring a misspelled one would drop a check
	var scenario Scenario
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&scenario); err != nil {
		return nil, fmt.Errorf("harness: failed to parse scenario file %s: %w", path, err)
	}

	if err := decoder.Decode(new(Scenario)); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("harness: scenario file %s must hold one document", path)
	}

	scenario.filePath = path

	// Validate the scenario
	if err := ValidateScenario(&scenario); err != nil {
		return nil, fmt.Errorf("harness: invalid scenario %s: %w", path, err)
	}

	return &scenario, nil
}

// LoadAllScenarios loads all scenarios from a directory recursively.
func LoadAllScenarios(dir string) ([]*Scenario, error) {
	var scenarios []*Scenario

	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		// Skip directories
		if info.IsDir() {
			return nil
		}

		// Only process .yaml and .yml files
		ext := strings.ToLower(filepath.Ext(path))
		if ext != ".yaml" && ext != ".yml" {
			// Everything under scenarios/ is a scenario, so a misnamed one is not passed over
			return fmt.Errorf("%s is not a .yaml or .yml scenario", path)
		}

		scenario, err := LoadScenario(path)
		if err != nil {
			return err
		}

		scenarios = append(scenarios, scenario)
		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("harness: failed to load scenarios from %s: %w", dir, err)
	}

	return scenarios, nil
}

// ValidateScenario validates a scenario's structure and required fields.
func ValidateScenario(s *Scenario) error {
	if s.Name == "" {
		return fmt.Errorf("scenario must have a name")
	}

	if len(s.Pipeline) == 0 {
		return fmt.Errorf("scenario '%s' must have at least one pipeline step", s.Name)
	}

	// Validate that either base or inputs is specified (unless all steps are special)
	hasParseStep := false
	for _, step := range s.Pipeline {
		if step.Name == stepParse || step.Name == stepParseAll {
			hasParseStep = true
			break
		}
	}

	if hasParseStep {
		if s.Base == "" && len(s.Inputs) == 0 {
			return fmt.Errorf("scenario '%s' has a parse step but no base document or inputs specified", s.Name)
		}
	}

	// Each of these is read by one step only, and ignored without it
	has := func(name string) bool {
		return slices.ContainsFunc(s.Pipeline, func(step Step) bool { return step.Name == name })
	}
	if s.Base != "" && !has(stepParse) {
		return fmt.Errorf("scenario '%s': base is only read by a parse step", s.Name)
	}
	if hasProblems(&s.Problems) && !has(stepParse) {
		return fmt.Errorf("scenario '%s': problems are only injected by a parse step", s.Name)
	}
	if len(s.Inputs) > 0 && !has(stepParseAll) {
		return fmt.Errorf("scenario '%s': inputs are only read by a parse-all step", s.Name)
	}

	// Validate each step
	for i, step := range s.Pipeline {
		// A failed step leaves the pipeline's state stale or partial, so nothing may read it
		if step.Expect == expectError && i != len(s.Pipeline)-1 {
			return fmt.Errorf("scenario '%s': step %d (%s): 'expect: error' is only for the last step", s.Name, i+1, step.Name)
		}

		if err := validateStep(&step, i); err != nil {
			return fmt.Errorf("scenario '%s': %w", s.Name, err)
		}
	}

	return nil
}

const (
	stepParse       = "parse"
	stepParseAll    = "parse-all"
	stepValidate    = "validate"
	stepValidateAll = "validate-all"
	stepFix         = "fix"
	stepFixAll      = "fix-all"
	stepJoin        = "join"
	stepConvert     = "convert"
	stepConvertAll  = "convert-all"
	stepDiff        = "diff"
	stepGenerate    = "generate"
	stepBuild       = "build"
	stepOverlay     = "overlay"

	expectValid   = "valid"
	expectInvalid = "invalid"
	expectError   = "error"
	expectSuccess = "success"

	targetVersionKey = "target-version"
)

// stepConfigKeys lists every step type, the config keys it reads, and which
// values each key accepts. A step ignores any other value, so it is refused.
var stepConfigKeys = map[string]map[string]func(any) bool{
	stepParse:       nil,
	stepParseAll:    nil,
	stepValidate:    nil,
	stepValidateAll: nil,
	stepFix:         {"enabled": isEnabledFixes},
	stepFixAll:      {"enabled": isEnabledFixes},
	stepJoin: {
		"strategy": isStrategy, "path-strategy": isStrategy, "schema-strategy": isStrategy,
		"component-strategy": isStrategy, "extension-strategy": isExtensionStrategy,
		"equivalence-mode": isEquivalenceMode, "semantic-deduplication": isBool, "collision-report": isBool,
	},
	stepConvert:    {targetVersionKey: isString, "strict": isBool, "include-info": isBool},
	stepConvertAll: {targetVersionKey: isString, "strict": isBool, "include-info": isBool},
	stepDiff:       {"source": isDocumentSource, "target": isDocumentIndex, "include-info": isBool},
	stepGenerate: {
		"package": isString, "output-dir": isString,
		"client": isBool, "server": isBool, "types": isBool,
	},
	stepBuild:   nil,
	stepOverlay: {"overlay-file": isString, "strict-targets": isBool},
}

func isString(v any) bool {
	_, ok := v.(string)
	return ok
}

// The joiner reads these only on a collision, so they are checked here.
func isStrategy(v any) bool {
	s, ok := v.(string)
	return ok && joiner.IsValidStrategy(s)
}

// isExtensionStrategy accepts the strategies the extension strategy takes,
// which are fewer than the other sections take.
func isExtensionStrategy(v any) bool {
	s, ok := v.(string)
	return ok && joiner.IsValidExtensionStrategy(s)
}

func isEquivalenceMode(v any) bool {
	s, ok := v.(string)
	return ok && joiner.IsValidEquivalenceMode(s)
}

func isBool(v any) bool {
	_, ok := v.(bool)
	return ok
}

func isDocumentIndex(v any) bool {
	i, ok := v.(int)
	return ok && i >= 0
}

func isDocumentSource(v any) bool {
	return v == "current" || isDocumentIndex(v)
}

// isEnabledFixes accepts "all" or a list of fix type names. The fixer reads an
// empty list as every fix, so only "all" may say that.
func isEnabledFixes(v any) bool {
	if v == "all" {
		return true
	}
	list, ok := v.([]any)
	return ok && len(list) > 0 && !slices.ContainsFunc(list, func(item any) bool {
		name, isName := item.(string)
		return !isName || !isFixTypeName(name)
	})
}

// validateStep rejects a step that would run without checking what it says.
func validateStep(step *Step, index int) error {
	if step.Name == "" {
		return fmt.Errorf("step %d must have a name", index+1)
	}

	keys, known := stepConfigKeys[step.Name]
	if !known {
		return fmt.Errorf("step %d: unknown step type '%s'", index+1, step.Name)
	}

	fail := func(format string, args ...any) error {
		return fmt.Errorf("step %d (%s): "+format, append([]any{index + 1, step.Name}, args...)...)
	}

	switch step.Expect {
	case "", expectValid, expectInvalid, expectError, expectSuccess:
	default:
		return fail("invalid expect value '%s' (must be valid, invalid, error, or success)", step.Expect)
	}

	if step.ErrorContains != "" && step.Expect != expectError {
		return fail("error-contains is only read with 'expect: error'")
	}

	if step.Expect == expectError {
		// Without it, any failure passes, including a step that could not run
		if step.ErrorContains == "" {
			return fail("'expect: error' needs error-contains")
		}
		if len(step.Assertions) > 0 {
			return fail("assertions are never checked with 'expect: error'")
		}
	}

	if (step.Expect == expectValid || step.Expect == expectInvalid) && step.Name != stepValidate && step.Name != stepValidateAll {
		return fail("'expect: %s' is only read by validate", step.Expect)
	}

	if step.Name == stepValidateAll {
		if len(step.Assertions) > 0 || step.Expect == expectInvalid {
			return fail("only checks that every document is valid: no assertions or 'expect: invalid'")
		}
	}

	for key, value := range step.Config {
		accepts, ok := keys[key]
		if !ok {
			return fail("unknown config key '%s'", key)
		}
		if !accepts(value) {
			return fail("config '%s' does not accept %#v", key, value)
		}
	}

	for i := range step.Assertions {
		assertion := &step.Assertions[i]
		if n := countSet(assertion); n != 1 {
			return fail("assertion %d must set exactly one check, got %d", i+1, n)
		}
		names := slices.Clone(assertion.NoFixesApplied)
		for name := range assertion.FixesApplied {
			names = append(names, name)
		}
		for _, name := range names {
			if !isFixTypeName(name) {
				return fail("assertion %d: unknown fix type '%s'", i+1, name)
			}
		}
	}

	return nil
}

// countSet counts the fields set in the struct v points to. An empty list or map
// sets nothing.
func countSet(v any) int {
	count := 0
	fields := reflect.ValueOf(v).Elem()
	for i := range fields.NumField() {
		field := fields.Field(i)
		switch field.Kind() {
		case reflect.Slice, reflect.Map:
			if field.Len() > 0 {
				count++
			}
		default:
			if !field.IsZero() {
				count++
			}
		}
	}
	return count
}

// isFixTypeName reports whether a scenario's fix type name selects a fixer fix type.
func isFixTypeName(name string) bool {
	switch mapFixTypeName(name) {
	case fixer.FixTypeMissingPathParameter,
		fixer.FixTypePathParameterNotRequired,
		fixer.FixTypeRenamedGenericSchema,
		fixer.FixTypeDuplicateOperationId,
		fixer.FixTypeEnumCSVExpanded,
		fixer.FixTypePrunedUnusedSchema,
		fixer.FixTypePrunedEmptyPath,
		fixer.FixTypeStubMissingRef,
		fixer.FixTypeNullableReplaced:
		return true
	default:
		return false
	}
}

// ScenarioPath returns the relative path of the scenario file for display.
func ScenarioPath(s *Scenario, baseDir string) string {
	if s.filePath == "" {
		return s.Name
	}
	rel, err := filepath.Rel(baseDir, s.filePath)
	if err != nil {
		return s.filePath
	}
	return rel
}

// ScenarioTestName returns a test-friendly name for the scenario.
func ScenarioTestName(s *Scenario, baseDir string) string {
	// Use the relative path without extension as the test name
	path := ScenarioPath(s, baseDir)
	// Remove .yaml/.yml extension
	path = strings.TrimSuffix(path, ".yaml")
	path = strings.TrimSuffix(path, ".yml")
	// Replace path separators with /
	path = strings.ReplaceAll(path, string(filepath.Separator), "/")
	return path
}
