package commands

import (
	"io"
	"os"
	"path/filepath"
	"testing"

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
}
