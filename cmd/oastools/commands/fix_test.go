package commands

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/erraggy/oastools/fixer"
	"github.com/erraggy/oastools/internal/fileutil"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetupFixFlags(t *testing.T) {
	fs, flags := SetupFixFlags()

	t.Run("default values", func(t *testing.T) {
		assert.Equal(t, "", flags.Output)
		assert.False(t, flags.Infer, "expected Infer to be false by default")
		assert.False(t, flags.Quiet, "expected Quiet to be false by default")
	})

	t.Run("parse flags", func(t *testing.T) {
		args := []string{"-o", "fixed.yaml", "--infer", "-q", "input.yaml"}
		require.NoError(t, fs.Parse(args))

		assert.Equal(t, "fixed.yaml", flags.Output)
		assert.True(t, flags.Infer, "expected Infer to be true")
		assert.True(t, flags.Quiet, "expected Quiet to be true")
		assert.Equal(t, "input.yaml", fs.Arg(0))
	})

	t.Run("long flags", func(t *testing.T) {
		fs2, flags2 := SetupFixFlags()
		args := []string{"--output", "out.yaml", "--quiet", "in.yaml"}
		require.NoError(t, fs2.Parse(args))

		assert.Equal(t, "out.yaml", flags2.Output)
		assert.True(t, flags2.Quiet, "expected Quiet to be true")
	})
}

func TestHandleFix_NoArgs(t *testing.T) {
	err := HandleFix([]string{})
	assert.Error(t, err)
}

func TestHandleFix_Help(t *testing.T) {
	err := HandleFix([]string{"--help"})
	assert.NoError(t, err)
}

func TestHandleFix_CountsFixesNotListed(t *testing.T) {
	// Each fix holds the long path, so 200 of them are over the size limit.
	const count = 200
	var doc strings.Builder
	doc.WriteString("openapi: 3.0.0\ninfo: {title: Many, version: '1'}\npaths:\n  /" + strings.Repeat("a", 500_000))
	for i := range count {
		fmt.Fprintf(&doc, "/{v%d}", i)
	}
	doc.WriteString(": {get: {responses: {'200': {description: d}}}}\n")
	dir := t.TempDir()
	input := filepath.Join(dir, "in.yaml")
	require.NoError(t, os.WriteFile(input, []byte(doc.String()), 0o600))

	// A file, since a pipe would fill up before anything reads it.
	stderr, err := os.Create(filepath.Join(dir, "stderr.txt"))
	require.NoError(t, err)
	oldStderr := os.Stderr
	os.Stderr = stderr
	fixErr := HandleFix([]string{"-o", filepath.Join(dir, "out.yaml"), input})
	os.Stderr = oldStderr
	require.NoError(t, stderr.Close())
	require.NoError(t, fixErr)

	written, err := os.ReadFile(stderr.Name())
	require.NoError(t, err)
	// Compared as booleans, since a failure would print all of the output.
	has := func(text string) bool { return strings.Contains(string(written), text) }
	assert.True(t, has("Fixes Applied (200):\n"))
	listed := strings.Count(string(written), "\n  - [")
	require.Positive(t, listed)
	require.Less(t, listed, count)
	assert.True(t, has(fmt.Sprintf("\n  ... and %d more fixes, which are not listed\n", count-listed)), "%d listed", listed)
	assert.True(t, has("Applied 200 fix(es)\n"))
}

// fixSpec is a document whose one operation has the given fields.
func fixSpec(t *testing.T, operation string) string {
	t.Helper()
	return writeTestSpec(t, "spec.yaml", "openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths:\n  /a/{id}:\n    get: "+operation+"\n")
}

const (
	declaredID = `parameters: [{name: id, in: path, required: true, schema: {type: string}}]`
	described  = `responses: {"200": {description: ok}}`
)

// TestHandleFix_ValidOutput covers documents the command leaves valid, for which
// it returns and does not end the process with exit code 1 (#708).
func TestHandleFix_ValidOutput(t *testing.T) {
	duplicates := `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get: {operationId: dup, responses: {"200": {description: ok}}}
  /b:
    get: {operationId: dup, responses: {"200": {description: ok}}}
`
	csvEnum := fixSpec(t, `{parameters: [{name: id, in: path, required: true, schema: {type: integer, enum: ["1,2,3"]}}], `+described+"}")
	nullable := writeTestSpec(t, "nullable.yaml", "openapi: 3.1.0\ninfo: {title: t, version: '1'}\npaths:\n  /a/{id}: {get: {"+described+"}}\ncomponents: {schemas: {S: {type: string, nullable: true}}}\n")
	tests := []struct {
		name, spec string
		flags      []string
		want       string
	}{
		{"nothing to fix", fixSpec(t, "{"+declaredID+", "+described+"}"), nil, "✓ No fixes needed - the output is valid\n"},
		{"everything fixed", writeTestSpec(t, "dup.yaml", duplicates), []string{"--fix-duplicate-operationids"}, "✓ Applied 1 fix(es)\n"},
		{"enum expanded", csvEnum, []string{"--expand-csv-enums"}, "✓ Applied 1 fix(es)\n"},
		{"nullable fixed", nullable, nil, "✓ Applied 2 fix(es)\n"},
		{"nullable left with the flag", nullable, []string{"--no-fix-nullable"}, "✓ Applied 1 fix(es)\n"},
		{"enum left without the flag", csvEnum, nil, "✓ No fixes needed - the output is valid\n"},
	}
	for _, tt := range tests {
		for _, mode := range [][]string{nil, {"-s"}, {"--dry-run"}, {"--dry-run", "-s"}} {
			t.Run(tt.name+strings.Join(mode, ""), func(t *testing.T) {
				out := filepath.Join(t.TempDir(), "out.yaml")
				args := slices.Concat(tt.flags, mode, []string{"-o", out, tt.spec})
				output := commandStderr(t, func() error { return HandleFix(args) })
				assert.NotContains(t, output, "Errors Not Fixed")

				if slices.Contains(mode, "--dry-run") {
					assert.NoFileExists(t, out)
					assert.Contains(t, output, regexp.MustCompile(`✓ Applied (\d) fix\(es\)`).ReplaceAllString(tt.want, "⚡ Would apply $1 fix(es) (dry-run mode)"))
					return
				}
				assert.Contains(t, output, tt.want)
				assert.NoError(t, HandleValidate([]string{"-q", out}))
			})
		}
	}
}

// TestHandleFix_ExpandCSVEnums checks what each way of reading the document
// writes: a file, a file with its source map, and stdin.
func TestHandleFix_ExpandCSVEnums(t *testing.T) {
	const doc = `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters: [{name: size, in: query, type: integer, enum: ["10,20,50"]}]
      responses: {"200": {description: ok}}
definitions:
  Ratio: {type: number, enum: ["0.5, 1.5"]}
  Word: {type: string, enum: ["a,b"]}
`
	spec := writeTestSpec(t, "csv.yaml", doc)
	for name, source := range map[string][]string{"file": {spec}, "source map": {"-s", spec}, "stdin": {StdinFilePath}} {
		t.Run(name, func(t *testing.T) {
			if name == "stdin" {
				in, err := os.Open(spec)
				require.NoError(t, err)
				oldStdin := os.Stdin
				os.Stdin = in
				t.Cleanup(func() { os.Stdin = oldStdin; _ = in.Close() })
			}
			out := filepath.Join(t.TempDir(), "out.yaml")
			require.NoError(t, HandleFix(slices.Concat([]string{"-q", "--expand-csv-enums", "-o", out}, source)))

			parsed, err := parser.ParseWithOptions(parser.WithFilePath(out))
			require.NoError(t, err)
			fixed, ok := parsed.OAS2Document()
			require.True(t, ok)
			assert.Equal(t, []any{10, 20, 50}, fixed.Paths["/a"].Get.Parameters[0].Enum)
			assert.Equal(t, []any{0.5, 1.5}, fixed.Definitions["Ratio"].Enum)
			assert.Equal(t, []any{"a,b"}, fixed.Definitions["Word"].Enum, "a comma in a string value is the author's")
		})
	}
}

// TestHandleFix_InvalidOutput covers documents that still have an error, which
// the command lists before it ends the process with exit code 1.
func TestHandleFix_InvalidOutput(t *testing.T) {
	const noDescription = `responses: {"200": {}}`
	tests := []struct {
		name, operation string
		want            []string
	}{
		{"only validate reports it", "{" + declaredID + ", " + noDescription + "}", []string{
			"Errors Not Fixed (1):\n  ✗ paths./a/{id}.get.responses.200 (GET /a/{id}): Response must have a description",
			"⚠ No fixes applied - the specification still has 1 error(s)\n",
		}},
		{"beside a fix", "{" + noDescription + "}", []string{
			"[missing-path-parameter]",
			"Errors Not Fixed (1):\n  ✗ paths./a/{id}.get.responses.200 (GET /a/{id}): Response must have a description",
			"fix(es)",
		}},
		{"the parser reports it", "{" + declaredID + "}", []string{"Errors Not Fixed (1):\n  ✗ document: oas 3.0.3: missing required field"}},
	}
	for _, tt := range tests {
		for _, mode := range [][]string{nil, {"-s"}, {"--dry-run"}} {
			t.Run(tt.name+strings.Join(mode, ""), func(t *testing.T) {
				out := filepath.Join(t.TempDir(), "out.yaml")
				args := slices.Concat([]string{"fix"}, mode, []string{"-o", out, fixSpec(t, tt.operation)})
				output := exitingCommandStderr(t, args...)
				for _, want := range tt.want {
					assert.Contains(t, output, want)
				}
				assert.NotContains(t, output, "output is valid")
				if slices.Contains(mode, "--dry-run") {
					assert.NoFileExists(t, out)
				} else {
					assert.FileExists(t, out, "the document is written all the same")
				}

				quiet := exitingCommandStderr(t, slices.Insert(slices.Clone(args), 1, "-q")...)
				assert.Empty(t, quiet)
			})
		}
	}
}

func TestHandleFix_ListsAsManyErrorsAsAResultHolds(t *testing.T) {
	remaining := &validator.ValidationResult{
		Errors:        []validator.ValidationError{{Path: "a", Message: "m", Severity: validator.SeverityError}},
		ErrorCount:    3,
		OmittedErrors: 2,
	}
	output := commandStderr(t, func() error { printRemaining(&fixer.FixResult{}, remaining, false); return nil })
	assert.Contains(t, output, "Errors Not Fixed (3):\n  ✗ a: m\n  ... and 2 more errors, which are not listed\n")
}

// A document that cannot be read back is no valid one.
func TestHandleFix_OutputThatCannotBeRead(t *testing.T) {
	remaining, err := validateWritten([]byte("a: [\n"))
	require.Error(t, err)
	assert.ErrorContains(t, fixVerdict(remaining, err), "validating the fixed document")
	output := commandStderr(t, func() error { printRemaining(&fixer.FixResult{}, remaining, false); return nil })
	assert.NotContains(t, output, "valid")
}

// An indented document can be larger than the limit on input its source was
// within, and is read back all the same.
func TestValidateWritten_TakesADocumentOverTheInputLimit(t *testing.T) {
	data := []byte(`{"openapi": "3.0.3", "info": {"title": "t", "version": "1"}, "paths": {}}` + strings.Repeat(" ", int(fileutil.DefaultMaxReadSize)))
	remaining, err := validateWritten(data)
	require.NoError(t, err)
	assert.True(t, remaining.Valid)
}

// JSON has no way to write a NaN, which a source read as YAML can hold.
func TestHandleFix_ReportsBeforeADocumentThatCannotBeWritten(t *testing.T) {
	spec := writeTestSpec(t, "nan.json", `{"openapi": "3.0.3", "info": {"title": "t", "version": "1"}, "x-a": .nan,
  "paths": {"/a/{id}": {"get": {"responses": {"200": {"description": "ok"}}}}}}`)
	for _, mode := range []string{"--dry-run", "--quiet=false"} {
		output := commandStderr(t, func() error {
			assert.ErrorContains(t, HandleFix([]string{"-s", mode, spec}), "marshaling fixed document")
			return nil
		})
		assert.Contains(t, output, "[missing-path-parameter]")
	}
}
