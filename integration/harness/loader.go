//go:build integration

package harness

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/fixer"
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
			return nil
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
		if step.Name == "parse" || step.Name == "parse-all" {
			hasParseStep = true
			break
		}
	}

	if hasParseStep {
		if s.Base == "" && len(s.Inputs) == 0 {
			return fmt.Errorf("scenario '%s' has a parse step but no base document or inputs specified", s.Name)
		}
	}

	// Validate each step
	for i, step := range s.Pipeline {
		if err := validateStep(&step, i); err != nil {
			return fmt.Errorf("scenario '%s': %w", s.Name, err)
		}
	}

	return nil
}

// stepConfigKeys lists every step type and the config keys it reads.
var stepConfigKeys = map[string][]string{
	"parse":        nil,
	"parse-all":    nil,
	"validate":     nil,
	"validate-all": nil,
	"fix":          {"enabled"},
	"fix-all":      {"enabled"},
	"join": {
		"strategy", "path-strategy", "schema-strategy", "component-strategy",
		"semantic-deduplication", "collision-report", "equivalence-mode",
	},
	"convert":     {"target-version", "strict", "include-info"},
	"convert-all": {"target-version", "strict", "include-info"},
	"diff":        {"source", "target", "include-info"},
	"generate":    {"package", "client", "server", "types", "output-dir"},
	"build":       nil,
	"overlay":     {"overlay-file", "strict-targets"},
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
	case "", "valid", "invalid", "error", "success":
	default:
		return fail("invalid expect value '%s' (must be valid, invalid, error, or success)", step.Expect)
	}

	if step.ErrorContains != "" && step.Expect != "error" {
		return fail("error-contains is only read with 'expect: error'")
	}

	if step.Name == "validate-all" {
		if len(step.Assertions) > 0 || (step.Expect != "" && step.Expect != "valid") {
			return fail("only checks that every document is valid")
		}
	}

	for key := range step.Config {
		if !slices.Contains(keys, key) {
			return fail("unknown config key '%s'", key)
		}
	}

	if enabled, ok := step.Config["enabled"]; ok && enabled != "all" {
		list, isList := enabled.([]any)
		if !isList {
			return fail("enabled must be 'all' or a list of fix types")
		}
		for _, item := range list {
			if name, ok := item.(string); !ok || !isFixTypeName(name) {
				return fail("enabled: unknown fix type '%v'", item)
			}
		}
	}

	for i := range step.Assertions {
		assertion := &step.Assertions[i]
		if n := countChecks(assertion); n != 1 {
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

// countChecks counts the fields an assertion sets. An empty list or map sets nothing.
func countChecks(assertion *Assertion) int {
	count := 0
	fields := reflect.ValueOf(assertion).Elem()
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
		fixer.FixTypeStubMissingRef:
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
