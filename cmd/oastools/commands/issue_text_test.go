package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/erraggy/oastools/differ"
	"github.com/erraggy/oastools/internal/issues"
	"github.com/erraggy/oastools/internal/severity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const forgedLine = "\n  ✗ paths./x: forged error line"

func writeTestSpec(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

// commandStderr returns what run writes to stderr. It goes through a file, so
// a long report cannot fill a pipe.
func commandStderr(t *testing.T, run func() error) string {
	t.Helper()
	log, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	require.NoError(t, err)
	saved := os.Stderr
	os.Stderr = log
	defer func() {
		os.Stderr = saved
		_ = log.Close()
	}()
	require.NoError(t, run())
	_, err = log.Seek(0, io.SeekStart)
	require.NoError(t, err)
	out, err := io.ReadAll(log)
	require.NoError(t, err)
	return string(out)
}

func TestIssueLines_EscapeDocumentText(t *testing.T) {
	forgedPath := writeTestSpec(t, "path.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  "/a\n  ✗ paths./x: forged error line\e[2K\r":
    get:
      responses:
        "200": {description: ok}
`)
	forgedFormat := writeTestSpec(t, "format.yaml", `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /a:
    get:
      produces: [text/csv]
      responses:
        "200":
          description: ok
          schema: {type: file, format: "pdf'\n  ✗ paths./x: forged error line"}
`)
	noPaths := writeTestSpec(t, "empty.yaml", "openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\n")

	tests := []struct {
		name   string
		output func(t *testing.T) string
	}{
		{"validate", func(t *testing.T) string {
			return commandStderr(t, func() error { return HandleValidate([]string{forgedPath}) })
		}},
		{"validate with source map", func(t *testing.T) string {
			return commandStderr(t, func() error { return HandleValidate([]string{"-s", forgedPath}) })
		}},
		{"convert", func(t *testing.T) string {
			out := filepath.Join(t.TempDir(), "out.yaml")
			return commandStderr(t, func() error { return HandleConvert([]string{"-t", "3.0.3", "-o", out, forgedFormat}) })
		}},
		{"diff", func(t *testing.T) string {
			return captureStdout(t, func() { require.NoError(t, HandleDiff([]string{noPaths, forgedPath})) })
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := tt.output(t)
			assert.Contains(t, output, `\n  ✗ paths./x: forged error line`)
			assert.NotContains(t, output, forgedLine)
			assert.NotContains(t, output, "\x1b")
			assert.NotContains(t, output, "\r")
		})
	}
}

func TestEscapeControl(t *testing.T) {
	assert.Equal(t, "/päth/{id}", escapeControl("/päth/{id}"))
	assert.Equal(t, `a\nb\r\tc\x1b[2K\x7f\u009b`, escapeControl("a\nb\r\tc\x1b[2K\x7f\u009b"))
	assert.Equal(t, `\x1fa \u0080\x00`, escapeControl("\x1fa \u0080\x00"), "the first and last of each range")
}

// TestEscapeControl_CharactersThatMoveText covers what is no control character
// to Unicode and still changes where a terminal puts the text after it.
func TestEscapeControl_CharactersThatMoveText(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{"line separator", "a\u2028b", `a\u2028b`},
		{"paragraph separator", "a\u2029b", `a\u2029b`},
		{"right-to-left override", "a\u202eb", `a\u202eb`},
		{"left-to-right embedding", "a\u202ab", `a\u202ab`},
		{"pop directional formatting", "a\u202cb", `a\u202cb`},
		{"right-to-left isolate", "a\u2067b", `a\u2067b`},
		{"pop directional isolate", "a\u2069b", `a\u2069b`},
		{"left-to-right isolate", "a\u2066b", `a\u2066b`},
		{"first strong isolate", "a\u2068b", `a\u2068b`},
		{"right-to-left embedding", "a\u202bb", `a\u202bb`},
		{"left-to-right override", "a\u202db", `a\u202db`},
		// A mark opens nothing and ordinary right-to-left text is written with them.
		{"direction marks stay", "\u200fשלום\u200e API \u061c", "\u200fשלום\u200e API \u061c"},
		{"the characters beside each range stay", "\u2027\u202f\u2065\u206a", "\u2027\u202f\u2065\u206a"},
		{"an emoji sequence stays", "👩\u200d💻", "👩\u200d💻"},
		// YAML's !!binary can put any byte into a string, and 0x9b alone is the one byte form of ESC [.
		{"a byte that is no UTF-8", "a\x9b2Kb\xff", `a\x9b2Kb\xff`},
		{"a byte that is no UTF-8 beside a control character", "\x9b\n", `\x9b\n`},
		{"the replacement character itself stays", "a\ufffdb", "a\ufffdb"},
		{"the replacement character stays beside a control character", "a\ufffd\n", "a\ufffd\\n"},
		{"right-to-left text itself stays", "שלום", "שלום"},
		{"a space stays", "a b\u00a0c", "a b\u00a0c"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, escapeControl(tt.text))
		})
	}
}

func TestEscapeControl_TextWithNothingToEscapeIsNotCopied(t *testing.T) {
	text := "paths./päth/{id}.get: שלום, a message of ordinary length with nothing in it to escape"
	var escaped, lines string
	allocations := testing.AllocsPerRun(100, func() {
		escaped = escapeControl(text)
		lines = escapeControlKeepingLines(text)
	})
	assert.Zero(t, allocations)
	assert.Equal(t, text, escaped)
	assert.Equal(t, text, lines)
}

func TestEscapeControlKeepingLines(t *testing.T) {
	assert.Equal(t, "a\nb\\r\\tc\\x1b[2K\\u202e\n", escapeControlKeepingLines("a\nb\r\tc\x1b[2K\u202e\n"))
}

// hostile is text a document can hold that, printed as written, starts a line
// of its own, erases the line it is on, or reverses the text after it.
const (
	hostile     = "\n  ✗ paths./x: forged error line\x1b[2K\r\u202e\u2028\u2029"
	hostileYAML = `\n  ✗ paths./x: forged error line\e[2K\r\u202E\u2028\u2029`
	hostileSeen = `\n  ✗ paths./x: forged error line\x1b[2K\r\u202e\u2028\u2029`
)

// assertHostileEscaped requires output to show the hostile text escaped and to
// hold none of its characters as written.
func assertHostileEscaped(t *testing.T, output string) {
	t.Helper()
	assert.Contains(t, output, hostileSeen)
	assertNothingHostile(t, output)
}

func assertNothingHostile(t *testing.T, output string) {
	t.Helper()
	assert.NotContains(t, output, forgedLine)
	for _, written := range []string{"\x1b", "\r", "\u202e", "\u2028", "\u2029"} {
		assert.NotContains(t, output, written, "%q is printed as written", written)
	}
}

func TestIssueText_EscapesEveryFieldADocumentFills(t *testing.T) {
	// located says whether the one line form of a located issue shows the field.
	fields := []struct {
		name    string
		located bool
		set     func(issue *issues.Issue)
	}{
		{"path", true, func(issue *issues.Issue) { issue.Path = "p" + hostile }},
		{"message", true, func(issue *issues.Issue) { issue.Message = "m" + hostile }},
		{"file", true, func(issue *issues.Issue) { issue.File = "f" + hostile }},
		{"context", false, func(issue *issues.Issue) { issue.Context = "c" + hostile }},
		{"method", false, func(issue *issues.Issue) { issue.OperationContext.Method = "GET" + hostile }},
		{"operation path", false, func(issue *issues.Issue) { issue.OperationContext.Path = "/a" + hostile }},
		{"operationId", false, func(issue *issues.Issue) {
			// An operationId is shown in place of the method and path.
			issue.OperationContext = &issues.OperationContext{OperationID: "op" + hostile}
		}},
	}
	for _, field := range fields {
		for _, sourceMap := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, source map %t", field.name, sourceMap), func(t *testing.T) {
				issue := issues.Issue{
					Path: "paths./a.get", Message: "message", Severity: severity.SeverityError,
					SpecRef: "https://example.com/spec", Context: "context",
					Line: 3, Column: 5,
					OperationContext: &issues.OperationContext{Method: "GET", Path: "/a"},
				}
				field.set(&issue)
				before := *issue.OperationContext

				text := issueText(issue, sourceMap)

				switch {
				case field.name == "file" && !sourceMap:
					assert.NotContains(t, text, "forged") // only the one line form names the file
				case sourceMap && !field.located:
					assert.NotContains(t, text, "forged")
				default:
					assertHostileEscaped(t, text)
				}
				assert.Equal(t, before, *issue.OperationContext, "the caller's operation context is left as it was")
			})
		}
	}
}

func TestChangeText_EscapesDocumentText(t *testing.T) {
	change := differ.Change{
		Path: "paths./a" + hostile, Message: "m" + hostile, Severity: differ.SeverityError,
		Type: differ.ChangeTypeRemoved, Category: differ.CategoryEndpoint,
	}
	assertHostileEscaped(t, changeText(change, false))
	assertHostileEscaped(t, changeText(change, true))

	// No change carries a location yet; one that does names its file.
	change.File, change.Line, change.Column = "f"+hostile, 3, 5
	located := changeText(change, true)
	assert.Equal(t, "f"+hostileSeen+":3:5: paths./a"+hostileSeen+": m"+hostileSeen, located)
}

func TestIssueText_KeepsTheLineBreaksItWritesItself(t *testing.T) {
	issue := issues.Issue{
		Path: "paths./a.get", Message: "message", Severity: severity.SeverityError,
		SpecRef: "https://example.com/spec", Context: "context",
	}
	assert.Equal(t, "✗ paths./a.get: message\n    Spec: https://example.com/spec\n    Context: context", issueText(issue, false))
}

func TestReportLines_EscapeDocumentText(t *testing.T) {
	hostilePath := writeTestSpec(t, "path.yaml", `openapi: 3.0.3
info:
  title: t
  version: "1"
  "x-kept`+hostileYAML+`": {a: 1}
paths:
  "/a`+hostileYAML+`":
    get:
      responses:
        "200": {description: ok}
components:
  schemas:
    "Pet`+hostileYAML+`": {type: string}
`)
	toFix := writeTestSpec(t, "fix.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  "/a/{id`+hostileYAML+`}":
    get:
      responses:
        "200": {description: ok}
`)
	// A file name cannot hold a line break everywhere, so this one holds the rest.
	// Not every file system takes an escape code in a name, and the case is skipped where one does not.
	located := filepath.Join(t.TempDir(), "located\x1b[2K\u202e.yaml")
	locatedErr := os.WriteFile(located, []byte(`openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    "Page[Pet`+hostileYAML+`]": {type: string}
`), 0o600)
	typeFault := writeTestSpec(t, "fault.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  "/a`+hostileYAML+`":
    get:
      summary: [1]
      responses:
        "200": {description: ok}
`)
	missingRef := writeTestSpec(t, "ref.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema: {$ref: "#/components/schemas/Missing`+hostileYAML+`"}
`)
	overlayFile := writeTestSpec(t, "overlay.yaml", `overlay: 1.0.0
info: {title: t, version: "1"}
actions:
  - target: "$.paths['/a`+hostileYAML+`']"
    update: {summary: s}
  - target: "$.info"
    description: "d`+hostileYAML+`"
    update: {description: d}
  - target: "$.info['none`+hostileYAML+`']"
    update: {x: 1}
  - target: "$.info"
    update:
      "x-kept`+hostileYAML+`":
`)
	out := filepath.Join(t.TempDir(), "out.yaml")

	tests := []struct {
		name string
		run  func() error
		want []string
	}{
		{"fix", func() error { return HandleFix([]string{"-o", out, toFix}) },
			[]string{
				`  - [missing-path-parameter] paths./a/{id` + hostileSeen + `}.get.parameters: Added missing path parameter 'id` + hostileSeen + `' (type: string)`,
			}},
		{"fix with source map, report", func() error {
			// The line that names the specification is the user's own argument, as typed.
			return HandleFix([]string{"-s", "--fix-schema-names", "-o", out, located})
		}, []string{
			`located\x1b[2K\u202e.yaml:6:76: [renamed-generic-schema] components.schemas.Page[Pet` + hostileSeen + `]: renamed schema 'Page[Pet` + hostileSeen + `]' to `,
		}},
		{"join", func() error {
			return HandleJoin([]string{"--path-strategy", "accept-left", "--schema-strategy", "accept-left", "-o", out, hostilePath, hostilePath})
		}, []string{
			`  - path '/a` + hostileSeen + `' kept existing value`,
			`  - components.schemas 'Pet` + hostileSeen + `' kept existing value`,
		}},
		{"overlay apply", func() error { return HandleOverlay([]string{"apply", "-s", hostilePath, "-o", out, overlayFile}) },
			[]string{
				`  - action[2] target "$.info['none` + hostileSeen + `']": target matched no nodes`,
				`  [0] update: $.paths['/a` + hostileSeen + `'] (1 match(es))`,
				// The overlay package writes the key as a JSONPath name, with its own escape for an escape code.
				`: update['x-kept\n  ✗ paths./x: forged error line\u001b[2K\r\u202e\u2028\u2029'] is null where the target holds an object, so the target's value is kept`,
			}},
		{"overlay dry run", func() error { return HandleOverlay([]string{"apply", "-s", hostilePath, "--dry-run", overlayFile}) },
			[]string{
				`  [0] update: $.paths['/a` + hostileSeen + `'] (1 match(es))`,
				`  [1] update: d` + hostileSeen + ` (1 match(es))`,
				`  - action[2] target "$.info['none` + hostileSeen + `']": target would match no nodes`,
				// The overlay package writes the key as a JSONPath name, with its own escape for an escape code.
				`: update['x-kept\n  ✗ paths./x: forged error line\u001b[2K\r\u202e\u2028\u2029'] is null where the target holds an object, so the target's value is kept`,
			}},
		{"parse warning", func() error {
			var err error
			captureStdout(t, func() { err = HandleParse([]string{"--resolve-refs", missingRef}) })
			return err
		}, []string{`  - ref resolution warning: failed to resolve $ref #/components/schemas/Missing` + hostileSeen + `: reference not found`}},
		{"walk", func() error {
			var err error
			captureStdout(t, func() { err = HandleWalk([]string{"paths", "-q", typeFault}) })
			return err
		}, []string{`Warning: not shown: parser: invalid type at 'paths./a` + hostileSeen + `.get.summary'`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "fix with source map, report" && locatedErr != nil {
				t.Skipf("no file with an escape code in its name here: %v", locatedErr)
			}
			output := commandStderr(t, tt.run)
			for _, line := range tt.want {
				assert.Contains(t, output, line)
			}
			if tt.name != "fix with source map, report" {
				assertNothingHostile(t, output)
			}
		})
	}
}

// TestReportLines_EscapeDocumentTextBeforeExiting covers the reports a command
// prints before it ends the process itself.
func TestReportLines_EscapeDocumentTextBeforeExiting(t *testing.T) {
	typeFault := writeTestSpec(t, "fault.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  "/a`+hostileYAML+`":
    get:
      summary: [1]
      responses:
        "200": {description: ok}
`)
	notFixed := writeTestSpec(t, "fix.yaml", `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get:
      operationId: "op`+hostileYAML+`"
      responses:
        "200": {description: ok}
    post:
      operationId: "op`+hostileYAML+`"
      responses:
        "200": {description: ok}
`)
	badOverlay := writeTestSpec(t, "overlay.yaml", `overlay: "9`+hostileYAML+`"
info: {title: t, version: "1"}
actions:
  - target: "$.info"
    update: {description: d}
`)
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"parse", []string{"parse", typeFault},
			`  - parser: invalid type at 'paths./a` + hostileSeen + `.get.summary': expected string, got array`},
		{"fix", []string{"fix", "--dry-run", notFixed},
			`  ✗ oas 3.0.3: duplicate operationId 'op` + hostileSeen + `' at 'paths./a.post'`},
		{"overlay validate", []string{"overlay", "validate", "-q", badOverlay}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := exitingCommandStderr(t, tt.args...)
			if tt.want == "" {
				assert.Empty(t, output)
				return
			}
			assert.Contains(t, output, tt.want)
			assertNothingHostile(t, output)
		})
	}
}

const handlerInSubprocess = "OASTOOLS_TEST_HANDLER_ARGS"

// exitingCommandStderr runs a command that ends the process with status 1 in
// a process of its own, and returns what it wrote to stderr.
func exitingCommandStderr(t *testing.T, args ...string) string {
	t.Helper()
	encoded, err := json.Marshal(args)
	require.NoError(t, err)
	cmd := exec.Command(os.Args[0], "-test.run=^TestHandlerInSubprocess$")
	cmd.Env = append(os.Environ(), handlerInSubprocess+"="+string(encoded))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit, "stderr: %s", stderr.String())
	require.Equal(t, 1, exit.ExitCode(), "stderr: %s", stderr.String())
	return stderr.String()
}

// TestHandlerInSubprocess is the process exitingCommandStderr starts. It does
// nothing in an ordinary test run.
func TestHandlerInSubprocess(t *testing.T) {
	encoded := os.Getenv(handlerInSubprocess)
	if encoded == "" {
		return
	}
	var args []string
	require.NoError(t, json.Unmarshal([]byte(encoded), &args))
	var err error
	switch args[0] {
	case "fix":
		err = HandleFix(args[1:])
	case "parse":
		err = HandleParse(args[1:])
	case "overlay":
		err = HandleOverlay(args[1:])
	default:
		err = errors.New("no handler for " + args[0])
	}
	// A handler that returns did not end the process, which the caller expects.
	Writef(os.Stderr, "handler returned: %v\n", err)
	os.Exit(3)
}
