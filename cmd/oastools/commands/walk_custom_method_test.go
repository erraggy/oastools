package commands

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// customMethodSpec holds one custom method, written in mixed case so that a
// command changing its capitalization shows.
const customMethodSpec = `openapi: "3.2.0"
info:
  title: Cache
  version: "1.0"
paths:
  /cache:
    additionalOperations:
      Purge:
        operationId: purgeCache
        parameters:
          - name: scope
            in: query
            schema:
              type: string
        responses:
          "204":
            description: Purged
`

func TestWalkCommandsKeepACustomMethodsCapitalization(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cache.yaml")
	require.NoError(t, os.WriteFile(file, []byte(customMethodSpec), 0o600))

	commands := []struct {
		name string
		run  func(args []string) error
	}{
		{name: "operations", run: handleWalkOperations},
		{name: "parameters", run: handleWalkParameters},
		{name: "responses", run: handleWalkResponses},
	}
	for _, cmd := range commands {
		for _, args := range [][]string{
			{"--format", "json", file},
			{"--format", "json", "--detail", file},
		} {
			t.Run(cmd.name+" "+args[len(args)-2], func(t *testing.T) {
				output := captureStdout(t, func() {
					require.NoError(t, cmd.run(args))
				})
				assert.Contains(t, output, `"Purge"`)
				assert.NotContains(t, output, "PURGE")
			})
		}
	}
}
