package commands

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// twoAlikeSchemas is a document with two schemas of one shape, each named
// with the hostile text.
func twoAlikeSchemas(t *testing.T) string {
	t.Helper()
	return writeTestSpec(t, "alike.yaml", `openapi: 3.1.0
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    "A`+hostileYAML+`": {type: object, properties: {a: {type: string}}}
    "B`+hostileYAML+`": {type: object, properties: {a: {type: string}}}
`)
}

func TestReportHeaders_EscapeTheDeclaredVersion(t *testing.T) {
	// The parser takes any text after a hyphen that follows the numbers of a version.
	spec := writeTestSpec(t, "version.yaml", `openapi: "3.1.0-rc`+hostileYAML+`"
info: {title: t, version: "1"}
paths: {}
`)
	out := filepath.Join(t.TempDir(), "out")
	version := `OAS Version: 3.1.0-rc` + hostileSeen + "\n"

	tests := []struct {
		name   string
		output func(t *testing.T) string
		want   string
	}{
		{"validate", func(t *testing.T) string {
			return commandStderr(t, func() error { return HandleValidate([]string{"--no-warnings", spec}) })
		}, version},
		{"parse", func(t *testing.T) string {
			var stderr string
			captureStdout(t, func() { stderr = commandStderr(t, func() error { return HandleParse([]string{spec}) }) })
			return stderr
		}, version},
		{"convert", func(t *testing.T) string {
			return commandStderr(t, func() error { return HandleConvert([]string{"-t", "3.2.0", "-o", out, spec}) })
		}, `Source Version: 3.1.0-rc` + hostileSeen + "\n"},
		{"fix", func(t *testing.T) string {
			return commandStderr(t, func() error { return HandleFix([]string{"-o", out, spec}) })
		}, version},
		{"join", func(t *testing.T) string {
			return commandStderr(t, func() error {
				return HandleJoin([]string{"--schema-strategy", "accept-left", "-o", out, spec, spec})
			})
		}, version},
		{"generate", func(t *testing.T) string {
			var err error
			stdout := captureStdout(t, func() { err = HandleGenerate([]string{"--types", "-p", "api", "-o", t.TempDir(), spec}) })
			require.NoError(t, err)
			return stdout
		}, version},
		{"diff", func(t *testing.T) string {
			return captureStdout(t, func() { require.NoError(t, HandleDiff([]string{spec, spec})) })
		}, "  " + version},
		{"diff --breaking", func(t *testing.T) string {
			return captureStdout(t, func() { require.NoError(t, HandleDiff([]string{"--breaking", spec, spec})) })
		}, `  OAS Version: 3.1.0-rc` + hostileSeen},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := tt.output(t)
			assert.Contains(t, output, tt.want)
			assertNothingHostile(t, output)
		})
	}
}

// TestDiff_EscapesTheVersionsSideBySide covers the two column header, which
// diff prints only for two short paths.
func TestDiff_EscapesTheVersionsSideBySide(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.yaml", "b.yaml"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(`openapi: "3.1.0-`+name[:1]+hostileYAML+`"
info: {title: t, version: "1"}
paths: {}
`), 0o600))
	}
	t.Chdir(dir)

	output := captureStdout(t, func() { require.NoError(t, HandleDiff([]string{"--breaking", "a.yaml", "b.yaml"})) })

	assert.Contains(t, output, "Source: a.yaml")
	assert.Contains(t, output, `  OAS Version: 3.1.0-a`+hostileSeen+`   OAS Version: 3.1.0-b`+hostileSeen+"\n")
	assertNothingHostile(t, output)
}

func TestParse_EscapesTheInfoItPrints(t *testing.T) {
	tests := []struct {
		name       string
		versionKey string
		version    string
		summary    bool
	}{
		{"OAS 3.x", "openapi", "3.1.0", true},
		{"OAS 2.0", "swagger", "2.0", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := writeTestSpec(t, "info.yaml", tt.versionKey+`: "`+tt.version+`"
info:
  title: "title`+hostileYAML+`"
  summary: "summary`+hostileYAML+`"
  description: "first line\nsecond line`+hostileYAML+`"
  version: "1`+hostileYAML+`"
paths: {}
`)
			var output string
			captureStdout(t, func() { output = commandStderr(t, func() error { return HandleParse([]string{spec}) }) })

			assert.Contains(t, output, "Title: title"+hostileSeen+"\n")
			if tt.summary {
				assert.Contains(t, output, "Summary: summary"+hostileSeen+"\n")
			}
			// A description is often several lines, so it keeps its line breaks.
			withoutBreak := hostileSeen[len(`\n`):]
			assert.Contains(t, output, "Description: first line\nsecond line\n"+withoutBreak+"\n")
			assert.Contains(t, output, "Version: 1"+hostileSeen+"\n")
			for _, written := range []string{"\x1b", "\r", "\u202e", "\u2028", "\u2029"} {
				assert.NotContains(t, output, written, "%q is printed as written", written)
			}
		})
	}
}

func TestOverlayValidate_EscapesTheInfoItPrints(t *testing.T) {
	overlayFile := writeTestSpec(t, "overlay.yaml", `overlay: 1.0.0
info: {title: "title`+hostileYAML+`", version: "1"}
extends: "base`+hostileYAML+`"
actions:
  - target: "$.info"
    update: {description: d}
`)

	output := commandStderr(t, func() error { return HandleOverlay([]string{"validate", overlayFile}) })

	assert.Contains(t, output, "Overlay Title: title"+hostileSeen+"\n")
	assert.Contains(t, output, "Extends: base"+hostileSeen+"\n")
	assertNothingHostile(t, output)
}

func TestOverlayValidate_EscapesTheVersionOfAnOverlayItRefuses(t *testing.T) {
	overlayFile := writeTestSpec(t, "overlay.yaml", `overlay: "9`+hostileYAML+`"
info: {title: t, version: "1"}
actions:
  - target: "$.info"
    update: {description: d}
`)

	output := exitingCommandStderr(t, "overlay", "validate", overlayFile)

	assert.Contains(t, output, "Overlay Version: 9"+hostileSeen+"\n")
	assert.Contains(t, output, `  - unsupported version "9`+hostileSeen+`"; only "1.0.0" is supported`)
	assertNothingHostile(t, output)
}

func TestJoin_EscapesTheNamesOfADeduplicationReport(t *testing.T) {
	spec := twoAlikeSchemas(t)
	out := filepath.Join(t.TempDir(), "out.yaml")

	output := commandStderr(t, func() error {
		return HandleJoin([]string{"--semantic-dedup", "--dedup-report", "--schema-strategy", "accept-left", "-o", out, spec, spec})
	})

	assert.Contains(t, output, "  A"+hostileSeen+" ")
	assert.Contains(t, output, "    <- B"+hostileSeen+" ")
	assertNothingHostile(t, output)
}

func TestRenderSummaryTable_EscapesEachCell(t *testing.T) {
	headers := []string{"PATH", "SUMMARY"}
	rows := [][]string{
		{"/a\n/x\x1b[2K\r\u202e\u2028\u2029", "tab\there"},
		{"/b", "plain"},
	}
	path := `/a\n/x\x1b[2K\r\u202e\u2028\u2029`

	t.Run("table", func(t *testing.T) {
		var buf bytes.Buffer
		RenderSummaryTable(&buf, headers, rows, false)

		// A column is as wide as its longest cell as printed.
		assert.Equal(t,
			"PATH"+pad(len(path)-len("PATH"))+"  SUMMARY  \n"+
				path+"  tab\\there\n"+
				"/b"+pad(len(path)-len("/b"))+"  plain    \n",
			buf.String())
	})
	t.Run("quiet", func(t *testing.T) {
		var buf bytes.Buffer
		RenderSummaryTable(&buf, headers, rows, true)

		// A tab separates two cells, so one inside a cell is escaped.
		assert.Equal(t, path+"\ttab\\there\n/b\tplain\n", buf.String())
		assert.Equal(t, "tab\there", rows[0][1], "the caller's rows are left as they were")
	})
}

func pad(n int) string {
	return string(bytes.Repeat([]byte{' '}, n))
}

func TestWalk_EscapesTheTableItPrints(t *testing.T) {
	spec := writeTestSpec(t, "walk.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  "/a`+hostileYAML+`":
    get:
      summary: "summary`+hostileYAML+`"
      responses:
        "200": {description: ok}
`)
	for _, quiet := range []bool{false, true} {
		args := []string{"operations", spec}
		if quiet {
			args = []string{"operations", "-q", spec}
		}
		output := captureStdout(t, func() { require.NoError(t, HandleWalk(args)) })

		assert.Contains(t, output, "/a"+hostileSeen)
		assert.Contains(t, output, "summary"+hostileSeen)
		assertNothingHostile(t, output)
	}
}
