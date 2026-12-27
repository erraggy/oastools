package commands

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erraggy/oastools/joiner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetupJoinFlags(t *testing.T) {
	fs, flags := SetupJoinFlags()

	t.Run("default values", func(t *testing.T) {
		assert.Equal(t, "", flags.Output)
		assert.Equal(t, "", flags.PathStrategy)
		assert.False(t, flags.NoMergeArrays, "expected NoMergeArrays to be false by default")
		assert.False(t, flags.NoDedupTags, "expected NoDedupTags to be false by default")
		assert.False(t, flags.Quiet, "expected Quiet to be false by default")
		// Operation context flags
		assert.False(t, flags.OperationContext, "expected OperationContext to be false by default")
		assert.Equal(t, "", flags.PrimaryOperationPolicy)
		// Overlay flags
		assert.Empty(t, flags.PreOverlays)
		assert.Equal(t, "", flags.PostOverlay)
	})

	t.Run("parse flags", func(t *testing.T) {
		args := []string{"-o", "output.yaml", "--path-strategy", "accept-left", "--no-merge-arrays", "-q", "file1.yaml", "file2.yaml"}
		require.NoError(t, fs.Parse(args))

		assert.Equal(t, "output.yaml", flags.Output)
		assert.Equal(t, "accept-left", flags.PathStrategy)
		assert.True(t, flags.NoMergeArrays, "expected NoMergeArrays to be true")
		assert.True(t, flags.Quiet, "expected Quiet to be true")
		assert.Equal(t, 2, fs.NArg())
	})
}

func TestSetupJoinFlags_Strategies(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		expected joiner.CollisionStrategy
	}{
		{"accept-left", []string{"--path-strategy", "accept-left", "f1.yaml", "f2.yaml"}, joiner.StrategyAcceptLeft},
		{"accept-right", []string{"--path-strategy", "accept-right", "f1.yaml", "f2.yaml"}, joiner.StrategyAcceptRight},
		{"fail", []string{"--path-strategy", "fail", "f1.yaml", "f2.yaml"}, joiner.StrategyFailOnCollision},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs, flags := SetupJoinFlags()
			require.NoError(t, fs.Parse(tt.args))
			assert.Equal(t, tt.expected, joiner.CollisionStrategy(flags.PathStrategy))
		})
	}
}

func TestHandleJoin_NotEnoughFiles(t *testing.T) {
	err := HandleJoin([]string{"single.yaml"})
	assert.Error(t, err)
}

func TestHandleJoin_Help(t *testing.T) {
	err := HandleJoin([]string{"--help"})
	assert.NoError(t, err)
}

func TestHandleJoin_InvalidStrategy(t *testing.T) {
	err := HandleJoin([]string{"--path-strategy", "invalid", "f1.yaml", "f2.yaml"})
	assert.Error(t, err)
}

func TestSetupJoinFlags_NamespacePrefix(t *testing.T) {
	t.Run("parse single namespace prefix", func(t *testing.T) {
		fs, flags := SetupJoinFlags()
		args := []string{"--namespace-prefix", "api.yaml=Api", "f1.yaml", "f2.yaml"}
		require.NoError(t, fs.Parse(args))
		prefix, ok := flags.NamespacePrefix["api.yaml"]
		require.True(t, ok)
		assert.Equal(t, "Api", prefix)
	})

	t.Run("parse multiple namespace prefixes", func(t *testing.T) {
		fs, flags := SetupJoinFlags()
		args := []string{
			"--namespace-prefix", "users.yaml=Users",
			"--namespace-prefix", "billing.yaml=Billing",
			"f1.yaml", "f2.yaml",
		}
		require.NoError(t, fs.Parse(args))
		assert.Equal(t, "Users", flags.NamespacePrefix["users.yaml"])
		assert.Equal(t, "Billing", flags.NamespacePrefix["billing.yaml"])
	})

	t.Run("parse always-prefix flag", func(t *testing.T) {
		fs, flags := SetupJoinFlags()
		args := []string{"--always-prefix", "f1.yaml", "f2.yaml"}
		require.NoError(t, fs.Parse(args))
		assert.True(t, flags.AlwaysPrefix, "expected AlwaysPrefix to be true")
	})

	t.Run("parse namespace-prefix with always-prefix", func(t *testing.T) {
		fs, flags := SetupJoinFlags()
		args := []string{
			"--namespace-prefix", "api.yaml=Api",
			"--always-prefix",
			"f1.yaml", "f2.yaml",
		}
		require.NoError(t, fs.Parse(args))
		assert.Equal(t, "Api", flags.NamespacePrefix["api.yaml"])
		assert.True(t, flags.AlwaysPrefix, "expected AlwaysPrefix to be true")
	})

	t.Run("invalid namespace prefix format", func(t *testing.T) {
		fs, _ := SetupJoinFlags()
		args := []string{"--namespace-prefix", "invalid", "f1.yaml", "f2.yaml"}
		err := fs.Parse(args)
		assert.Error(t, err)
	})

	t.Run("empty source in namespace prefix", func(t *testing.T) {
		fs, _ := SetupJoinFlags()
		args := []string{"--namespace-prefix", "=Prefix", "f1.yaml", "f2.yaml"}
		err := fs.Parse(args)
		assert.Error(t, err)
	})

	t.Run("empty prefix in namespace prefix", func(t *testing.T) {
		fs, _ := SetupJoinFlags()
		args := []string{"--namespace-prefix", "api.yaml=", "f1.yaml", "f2.yaml"}
		err := fs.Parse(args)
		assert.Error(t, err)
	})
}

func TestNamespacePrefixFlag_String(t *testing.T) {
	npf := make(namespacePrefixFlag)
	npf["a.yaml"] = "A"

	str := npf.String()
	assert.Equal(t, "a.yaml=A", str)
}

func TestNamespacePrefixFlag_Set(t *testing.T) {
	t.Run("valid format", func(t *testing.T) {
		npf := make(namespacePrefixFlag)
		err := npf.Set("users.yaml=Users")
		require.NoError(t, err)
		assert.Equal(t, "Users", npf["users.yaml"])
	})

	t.Run("invalid format - no equals", func(t *testing.T) {
		npf := make(namespacePrefixFlag)
		err := npf.Set("invalid")
		assert.Error(t, err)
	})

	t.Run("handles spaces in value", func(t *testing.T) {
		npf := make(namespacePrefixFlag)
		err := npf.Set("  users.yaml  =  Users  ")
		require.NoError(t, err)
		assert.Equal(t, "Users", npf["users.yaml"])
	})
}

func TestJoinFlags_OperationContext(t *testing.T) {
	fs, flags := SetupJoinFlags()
	err := fs.Parse([]string{"--operation-context", "api1.yaml", "api2.yaml"})
	require.NoError(t, err)
	assert.True(t, flags.OperationContext, "expected OperationContext to be true")
}

func TestJoinFlags_PrimaryOperationPolicy(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		policy string
	}{
		{"first", []string{"--primary-operation-policy", "first", "a.yaml", "b.yaml"}, "first"},
		{"most-specific", []string{"--primary-operation-policy", "most-specific", "a.yaml", "b.yaml"}, "most-specific"},
		{"alphabetical", []string{"--primary-operation-policy", "alphabetical", "a.yaml", "b.yaml"}, "alphabetical"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs, flags := SetupJoinFlags()
			err := fs.Parse(tt.args)
			require.NoError(t, err)
			assert.Equal(t, tt.policy, flags.PrimaryOperationPolicy)
		})
	}
}

func TestJoinFlags_PreOverlay_Repeatable(t *testing.T) {
	fs, flags := SetupJoinFlags()
	err := fs.Parse([]string{
		"--pre-overlay", "overlay1.yaml",
		"--pre-overlay", "overlay2.yaml",
		"api1.yaml", "api2.yaml",
	})
	require.NoError(t, err)
	require.Len(t, flags.PreOverlays, 2)
	assert.Equal(t, "overlay1.yaml", flags.PreOverlays[0])
	assert.Equal(t, "overlay2.yaml", flags.PreOverlays[1])
}

func TestJoinFlags_PostOverlay(t *testing.T) {
	fs, flags := SetupJoinFlags()
	err := fs.Parse([]string{"--post-overlay", "final.yaml", "api1.yaml", "api2.yaml"})
	require.NoError(t, err)
	assert.Equal(t, "final.yaml", flags.PostOverlay)
}

func TestValidatePrimaryOperationPolicy(t *testing.T) {
	tests := []struct {
		policy  string
		wantErr bool
	}{
		{"", false},              // empty is valid (uses default)
		{"first", false},         // valid policy
		{"most-specific", false}, // valid policy
		{"alphabetical", false},  // valid policy
		{"invalid", true},        // invalid value
		{"FIRST", true},          // case sensitive
	}
	for _, tt := range tests {
		t.Run(tt.policy, func(t *testing.T) {
			err := ValidatePrimaryOperationPolicy(tt.policy)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestMapPrimaryOperationPolicy(t *testing.T) {
	tests := []struct {
		policy string
		want   joiner.PrimaryOperationPolicy
	}{
		{"", joiner.PolicyFirstEncountered},      // empty defaults to first
		{"first", joiner.PolicyFirstEncountered}, // explicit first
		{"most-specific", joiner.PolicyMostSpecific},
		{"alphabetical", joiner.PolicyAlphabetical},
		{"unknown", joiner.PolicyFirstEncountered}, // unknown defaults to first
	}
	for _, tt := range tests {
		t.Run(tt.policy, func(t *testing.T) {
			got := MapPrimaryOperationPolicy(tt.policy)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestStringSliceFlag(t *testing.T) {
	t.Run("empty string representation", func(t *testing.T) {
		var flag stringSliceFlag
		assert.Equal(t, "", flag.String())
	})

	t.Run("nil string representation", func(t *testing.T) {
		var flag *stringSliceFlag
		assert.Equal(t, "", flag.String())
	})

	t.Run("set and string", func(t *testing.T) {
		var flag stringSliceFlag
		require.NoError(t, flag.Set("value1"))
		require.NoError(t, flag.Set("value2"))
		assert.Len(t, flag, 2)
		assert.Equal(t, "value1,value2", flag.String())
	})
}

func TestHandleJoin_InvalidPrimaryOperationPolicy(t *testing.T) {
	err := HandleJoin([]string{"--primary-operation-policy", "invalid", "f1.yaml", "f2.yaml"})
	assert.Error(t, err)
}

func TestJoinFlags_CombinedNewFlags(t *testing.T) {
	fs, flags := SetupJoinFlags()
	err := fs.Parse([]string{
		"--operation-context",
		"--primary-operation-policy", "most-specific",
		"--pre-overlay", "pre1.yaml",
		"--pre-overlay", "pre2.yaml",
		"--post-overlay", "post.yaml",
		"api1.yaml", "api2.yaml",
	})
	require.NoError(t, err)
	assert.True(t, flags.OperationContext, "expected OperationContext to be true")
	assert.Equal(t, "most-specific", flags.PrimaryOperationPolicy)
	assert.Len(t, flags.PreOverlays, 2)
	assert.Equal(t, "post.yaml", flags.PostOverlay)
}

func TestHandleJoin_NonexistentPreOverlay(t *testing.T) {
	err := HandleJoin([]string{
		"--pre-overlay", "/nonexistent/path/overlay.yaml",
		"../../testdata/oas3/petstore.yaml",
		"../../testdata/oas3/petstore.yaml",
	})
	assert.Error(t, err)
}

func TestHandleJoin_NonexistentPostOverlay(t *testing.T) {
	err := HandleJoin([]string{
		"--post-overlay", "/nonexistent/path/overlay.yaml",
		"../../testdata/oas3/petstore.yaml",
		"../../testdata/oas3/petstore.yaml",
	})
	assert.Error(t, err)
}

// writeDedupReportSpecs writes two documents that both declare an equivalent
// Inventory and Stock, so semantic deduplication has a consolidation to report.
func writeDedupReportSpecs(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()

	first := filepath.Join(dir, "first.json")
	require.NoError(t, os.WriteFile(first, []byte(`{
  "swagger": "2.0",
  "info": { "title": "first", "version": "1.0.0" },
  "paths": {
    "/inventory": { "get": { "operationId": "getInventory", "responses": { "200": { "description": "ok", "schema": { "$ref": "#/definitions/Inventory" } } } } },
    "/stock": { "get": { "operationId": "getStock", "responses": { "200": { "description": "ok", "schema": { "$ref": "#/definitions/Stock" } } } } }
  },
  "definitions": {
    "Inventory": { "type": "object", "properties": { "sku": { "type": "string" } } },
    "Stock": { "type": "object", "properties": { "sku": { "type": "string" } } }
  }
}`), 0o600))

	second := filepath.Join(dir, "second.json")
	require.NoError(t, os.WriteFile(second, []byte(`{
  "swagger": "2.0",
  "info": { "title": "second", "version": "1.0.0" },
  "paths": {
    "/other": { "get": { "operationId": "getOther", "responses": { "200": { "description": "ok", "schema": { "$ref": "#/definitions/Other" } } } } }
  },
  "definitions": {
    "Other": { "type": "object", "properties": { "id": { "type": "integer" } } }
  }
}`), 0o600))

	return first, second
}

// captureJoinStderr runs a join and returns what it wrote to stderr, which is
// where the diagnostics go so stdout stays pipeable.
func captureJoinStderr(t *testing.T, args []string) string {
	t.Helper()

	oldStderr := os.Stderr
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	os.Stderr = writer

	joinErr := HandleJoin(args)

	_ = writer.Close()
	os.Stderr = oldStderr
	require.NoError(t, joinErr)

	var buf bytes.Buffer
	_, _ = buf.ReadFrom(reader)
	return buf.String()
}

func TestHandleJoin_DedupReport(t *testing.T) {
	first, second := writeDedupReportSpecs(t)
	output := filepath.Join(t.TempDir(), "joined.json")

	stderr := captureJoinStderr(t, []string{
		"--schema-strategy", "deduplicate-or-rename",
		"--equivalence-mode", "deep",
		"--semantic-dedup",
		"--dedup-report",
		"-o", output,
		first, second,
	})

	assert.Contains(t, stderr, "Consolidations (1):")
	assert.Contains(t, stderr, "Inventory (declared)")
	assert.Contains(t, stderr, "<- Stock (declared)")
}

func TestHandleJoin_DedupReportOmittedWhenNotRequested(t *testing.T) {
	first, second := writeDedupReportSpecs(t)
	output := filepath.Join(t.TempDir(), "joined.json")

	stderr := captureJoinStderr(t, []string{
		"--schema-strategy", "deduplicate-or-rename",
		"--equivalence-mode", "deep",
		"--semantic-dedup",
		"-o", output,
		first, second,
	})

	assert.NotContains(t, stderr, "Consolidations",
		"the report costs nothing until it is asked for")
}

func TestHandleJoin_DedupScopeGeneratedOnlyKeepsDeclaredNames(t *testing.T) {
	first, second := writeDedupReportSpecs(t)
	output := filepath.Join(t.TempDir(), "joined.json")

	stderr := captureJoinStderr(t, []string{
		"--schema-strategy", "deduplicate-or-rename",
		"--equivalence-mode", "deep",
		"--semantic-dedup",
		"--dedup-scope", "generated-only",
		"--dedup-report",
		"-o", output,
		first, second,
	})

	assert.NotContains(t, stderr, "Consolidations",
		"nothing folds when both equivalent names were declared")

	joined, err := os.ReadFile(output) //nolint:gosec // path is built by the test
	require.NoError(t, err)
	assert.Contains(t, string(joined), `"Stock"`, "the declared name survives")
}

func TestHandleJoin_InvalidDedupScope(t *testing.T) {
	err := HandleJoin([]string{"--dedup-scope", "generated_only", "f1.yaml", "f2.yaml"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "generated-only", "the error lists the valid scopes")
}

func TestHandleJoin_DedupReportNamesAGeneratedFold(t *testing.T) {
	dir := t.TempDir()

	// first declares Common with one shape, plus an Inventory equal to the
	// shape second uses, so second's Common is renamed and then folds into a
	// declared name.
	first := filepath.Join(dir, "first.json")
	require.NoError(t, os.WriteFile(first, []byte(`{
  "swagger": "2.0",
  "info": { "title": "first", "version": "1.0.0" },
  "paths": {
    "/common": { "get": { "operationId": "getCommon", "responses": { "200": { "description": "ok", "schema": { "$ref": "#/definitions/Common" } } } } },
    "/inventory": { "get": { "operationId": "getInventory", "responses": { "200": { "description": "ok", "schema": { "$ref": "#/definitions/Inventory" } } } } }
  },
  "definitions": {
    "Common": { "type": "object", "properties": { "id": { "type": "integer" } } },
    "Inventory": { "type": "object", "properties": { "sku": { "type": "string" } } }
  }
}`), 0o600))

	second := filepath.Join(dir, "second.json")
	require.NoError(t, os.WriteFile(second, []byte(`{
  "swagger": "2.0",
  "info": { "title": "second", "version": "1.0.0" },
  "paths": {
    "/second/common": { "get": { "operationId": "getCommonToo", "responses": { "200": { "description": "ok", "schema": { "$ref": "#/definitions/Common" } } } } }
  },
  "definitions": {
    "Common": { "type": "object", "properties": { "sku": { "type": "string" } } }
  }
}`), 0o600))

	stderr := captureJoinStderr(t, []string{
		"--schema-strategy", "deduplicate-or-rename",
		"--equivalence-mode", "deep",
		"--semantic-dedup",
		"--dedup-report",
		"-o", filepath.Join(dir, "joined.json"),
		first, second,
	})

	assert.Contains(t, stderr, "Inventory (declared)", "the declared name survives")
	assert.Contains(t, stderr, "(generated)", "and the rename that folded into it is named as generated")
}

// writeExtensionSpecs writes two documents that give one root extension
// different values.
func writeExtensionSpecs(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	first := filepath.Join(dir, "first.yaml")
	require.NoError(t, os.WriteFile(first, []byte(`openapi: 3.1.0
info:
  title: First
  version: 1.0.0
x-audience: internal
paths: {}
`), 0o600))
	second := filepath.Join(dir, "second.yaml")
	require.NoError(t, os.WriteFile(second, []byte(`openapi: 3.1.0
info:
  title: Second
  version: 1.0.0
x-audience: public
paths: {}
`), 0o600))
	return first, second
}

func TestHandleJoin_ExtensionStrategy(t *testing.T) {
	tests := []struct {
		strategy string
		want     string
	}{
		{strategy: "", want: "x-audience: internal"},
		{strategy: "accept-left", want: "x-audience: internal"},
		{strategy: "accept-right", want: "x-audience: public"},
	}
	for _, tt := range tests {
		t.Run(tt.strategy, func(t *testing.T) {
			first, second := writeExtensionSpecs(t)
			output := filepath.Join(t.TempDir(), "joined.yaml")
			args := []string{"-q", "-o", output}
			if tt.strategy != "" {
				args = append(args, "--extension-strategy", tt.strategy)
			}
			require.NoError(t, HandleJoin(append(args, first, second)))

			joined, err := os.ReadFile(output) //nolint:gosec // path is built by the test
			require.NoError(t, err)
			assert.Contains(t, string(joined), tt.want)
		})
	}

	t.Run("fail", func(t *testing.T) {
		first, second := writeExtensionSpecs(t)
		err := HandleJoin([]string{"-q", "--extension-strategy", "fail", "-o", filepath.Join(t.TempDir(), "joined.yaml"), first, second})
		require.EqualError(t, err, "joining specifications: joiner: collision in document root: 'x-audience'\n"+
			"  First defined in:  "+first+" at x-audience\n"+
			"  Also defined in:   "+second+" at x-audience\n"+
			"  Strategy: fail (set --extension-strategy to 'accept-left' or 'accept-right' to resolve)")
	})
}

func TestHandleJoin_InvalidExtensionStrategy(t *testing.T) {
	for _, value := range []string{"rename-left", "deduplicate", "fail-on-paths", "garbage"} {
		t.Run(value, func(t *testing.T) {
			err := HandleJoin([]string{"--extension-strategy", value, "f1.yaml", "f2.yaml"})
			require.EqualError(t, err, "invalid extension-strategy '"+value+"'. Valid strategies: [accept-left accept-right fail]")
		})
	}
}

// writeSpecsWithLongWarnings writes three documents whose join gives more text of
// warnings than a result keeps: the first two hold the same paths under one
// long server path, and each warning is located by a whole path.
func writeSpecsWithLongWarnings(t *testing.T) (paths []string) {
	t.Helper()
	const head = "openapi: 3.0.3\ninfo: {title: t, version: '1'}\n"
	var items strings.Builder
	for i := range 500 {
		fmt.Fprintf(&items, "  /p%d: {get: {responses: {'200': {description: ok}}}}\n", i)
	}
	doc := head + "servers: [{url: /" + strings.Repeat("a", 60_000) + "}]\npaths:\n" + items.String()
	other := head + "paths: {/z: {get: {responses: {'200': {description: ok}}}}}\n"
	dir := t.TempDir()
	for i, text := range []string{doc, doc, other} {
		path := filepath.Join(dir, fmt.Sprintf("doc%d.yaml", i))
		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
		paths = append(paths, path)
	}
	return paths
}

func TestHandleJoin_CountsTheWarningsItDoesNotList(t *testing.T) {
	output := filepath.Join(t.TempDir(), "joined.yaml")
	args := append([]string{"--path-strategy", "accept-left", "-o", output}, writeSpecsWithLongWarnings(t)...)
	oldStderr := os.Stderr
	file, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	require.NoError(t, err)
	os.Stderr = file
	joinErr := HandleJoin(args)
	os.Stderr = oldStderr
	require.NoError(t, joinErr)
	require.NoError(t, file.Close())
	stderr, err := os.ReadFile(file.Name())
	require.NoError(t, err)

	// One warning for each path both hold, and one each for the two folded
	// prefixes and the servers.
	assert.Contains(t, string(stderr), "Warnings (503):")
	assert.Regexp(t, `\n  \.\.\. and \d+ more warnings, which are not listed\n`, string(stderr))
}
