package parser

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/erraggy/oastools/oaserrors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const confinementSecret = "CONFINEMENT-SECRET"

func refSpec(ref string) string {
	return `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Leak:
      $ref: ` + ref + `
`
}

func writeSecret(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte("type: object\ndescription: "+confinementSecret+"\n"), 0o600))
}

func leakDescription(t *testing.T, res *ParseResult) string {
	t.Helper()
	doc, ok := res.Document.(*OAS3Document)
	require.True(t, ok)
	require.NotNil(t, doc.Components)
	leak := doc.Components.Schemas["Leak"]
	require.NotNil(t, leak)
	return leak.Description
}

func TestResolveRefs_URLDocumentNeverReadsLocalFiles(t *testing.T) {
	cwd := t.TempDir()
	writeSecret(t, filepath.Join(cwd, "secret.yaml"))
	t.Chdir(cwd)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(refSpec("./secret.yaml")))
	}))
	defer srv.Close()

	p := New()
	p.ResolveRefs = true
	res, err := p.Parse(srv.URL + "/remote.yaml")
	require.NoError(t, err)
	assert.NotContains(t, leakDescription(t, res), confinementSecret)
}

func TestResolveRefs_BytesAndReaderHaveNoBaseByDefault(t *testing.T) {
	cwd := t.TempDir()
	writeSecret(t, filepath.Join(cwd, "secret.yaml"))
	t.Chdir(cwd)

	spec := refSpec("./secret.yaml")
	for name, parse := range map[string]func(*Parser) (*ParseResult, error){
		"bytes":  func(p *Parser) (*ParseResult, error) { return p.ParseBytes([]byte(spec)) },
		"reader": func(p *Parser) (*ParseResult, error) { return p.ParseReader(strings.NewReader(spec)) },
	} {
		t.Run(name, func(t *testing.T) {
			p := New()
			p.ResolveRefs = true
			res, err := parse(p)
			require.NoError(t, err)
			assert.NotContains(t, leakDescription(t, res), confinementSecret)
			require.NotEmpty(t, res.Warnings)
			assert.Contains(t, res.Warnings[0], "without a base directory")
		})
	}
}

func TestResolveRefs_BaseDirOptIn(t *testing.T) {
	dir := t.TempDir()
	writeSecret(t, filepath.Join(dir, "secret.yaml"))

	res, err := ParseWithOptions(
		WithBytes([]byte(refSpec("./secret.yaml"))),
		WithResolveRefs(true),
		WithBaseDir(dir),
	)
	require.NoError(t, err)
	assert.Contains(t, leakDescription(t, res), confinementSecret)

	// The opt-in directory is still a boundary.
	outside := t.TempDir()
	writeSecret(t, filepath.Join(outside, "secret.yaml"))
	res, err = ParseWithOptions(
		WithBytes([]byte(refSpec(filepath.Join(outside, "secret.yaml")))),
		WithResolveRefs(true),
		WithBaseDir(dir),
	)
	require.NoError(t, err)
	assert.NotContains(t, leakDescription(t, res), confinementSecret)
}

func TestResolveExternal_SymlinkCannotLeaveBaseDir(t *testing.T) {
	outside := t.TempDir()
	writeSecret(t, filepath.Join(outside, "creds.yaml"))
	repo := t.TempDir()
	require.NoError(t, os.Symlink(filepath.Join(outside, "creds.yaml"), filepath.Join(repo, "models.yaml")))
	require.NoError(t, os.WriteFile(filepath.Join(repo, "inside.yaml"), []byte("type: string\n"), 0o600))
	require.NoError(t, os.Symlink("inside.yaml", filepath.Join(repo, "alias.yaml")))
	require.NoError(t, os.Mkdir(filepath.Join(repo, "sub"), 0o700))
	require.NoError(t, os.Symlink(outside, filepath.Join(repo, "sub", "dirlink")))

	r := NewRefResolver(repo, 0, 0, 0)

	_, err := r.ResolveExternal("./models.yaml")
	require.Error(t, err, "a symlink to a file outside the base must be refused")
	assert.NotContains(t, err.Error(), confinementSecret)

	_, err = r.ResolveExternal("./sub/dirlink/creds.yaml")
	require.Error(t, err, "a symlinked directory leading outside the base must be refused")

	got, err := r.ResolveExternal("./alias.yaml")
	require.NoError(t, err, "a symlink that stays inside the base is fine")
	assert.Equal(t, "string", got.(map[string]any)["type"])

	// os.Root treats an absolute link target as leaving the root, even when it
	// points back inside.
	require.NoError(t, os.Symlink(filepath.Join(repo, "inside.yaml"), filepath.Join(repo, "abs.yaml")))
	_, err = r.ResolveExternal("./abs.yaml")
	require.Error(t, err)
}

func TestResolveExternal_MaxFileSizeEnforced(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "big.yaml"), []byte("type: object\ndescription: aaaaaaaaaaaaaaaa\n"), 0o600))

	_, err := NewRefResolver(dir, 0, 0, 16).ResolveExternal("./big.yaml")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "maximum size limit")
}

func TestResolveHTTPRefs_ReadIsCappedAtFileLimit(t *testing.T) {
	var written atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		chunk := make([]byte, 64<<10)
		for i := range chunk {
			chunk[i] = ' '
		}
		for i := 0; i < 1024; i++ { // up to 64 MiB offered
			n, err := w.Write(chunk)
			written.Add(int64(n))
			if err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	p := New()
	p.ResolveRefs = true
	p.ResolveHTTPRefs = true
	p.MaxFileSize = 128 << 10
	res, err := p.ParseBytes([]byte(refSpec(srv.URL + "/big.yaml")))
	require.NoError(t, err)
	require.NotEmpty(t, res.Warnings)
	assert.Contains(t, res.Warnings[0], "exceeds maximum")
	assert.Less(t, written.Load(), int64(8<<20), "the client must stop reading near the file limit")
}

// amplifiedSpec builds a document of a few kilobytes whose fully inlined form
// has fanout^levels leaves.
func amplifiedSpec(levels, fanout int) string {
	var b strings.Builder
	b.WriteString("openapi: 3.0.3\ninfo: {title: amp, version: \"1\"}\npaths: {}\ncomponents:\n  schemas:\n    L0: {type: string}\n")
	for i := 1; i <= levels; i++ {
		b.WriteString("    L" + strconv.Itoa(i) + ":\n      type: object\n      properties:\n")
		for j := 0; j < fanout; j++ {
			b.WriteString("        p" + strconv.Itoa(j) + ": {$ref: '#/components/schemas/L" + strconv.Itoa(i-1) + "'}\n")
		}
	}
	return b.String()
}

func TestResolveRefs_ExponentialExpansionIsBounded(t *testing.T) {
	spec := amplifiedSpec(30, 4) // 4^30 leaves if fully inlined

	res, err := ParseWithOptions(
		WithBytes([]byte(spec)),
		WithResolveRefs(true),
		WithMaxResolvedNodes(100_000),
	)
	require.NoError(t, err)
	require.NotEmpty(t, res.Warnings)
	assert.Contains(t, res.Warnings[0], "resolved_nodes")

	doc, ok := res.Document.(*OAS3Document)
	require.True(t, ok)
	for i := 1; i <= 30; i++ {
		schema := doc.Components.Schemas["L"+strconv.Itoa(i)]
		require.NotNil(t, schema)
		assert.Equal(t, "#/components/schemas/L"+strconv.Itoa(i-1), schema.Properties["p0"].Ref,
			"L%d must keep its refs as written, not be partly inlined", i)
	}
}

func TestResolveRefs_NodeLimitDoesNotAffectNormalDocuments(t *testing.T) {
	res, err := ParseWithOptions(
		WithBytes([]byte(amplifiedSpec(3, 2))),
		WithResolveRefs(true),
		WithMaxResolvedNodes(100_000),
	)
	require.NoError(t, err)
	assert.Empty(t, res.Warnings)
	doc := res.Document.(*OAS3Document)
	assert.Empty(t, doc.Components.Schemas["L3"].Properties["p0"].Ref, "within the limit, refs are inlined")
}

func TestResolveRefs_OneFailedRefDoesNotStopTheOthers(t *testing.T) {
	spec := `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    Target: {type: string, description: resolved}
    Bad: {$ref: ./missing.yaml}
    A: {$ref: '#/components/schemas/Target'}
    B: {$ref: '#/components/schemas/Target'}
    C: {$ref: '#/components/schemas/Target'}
    D: {$ref: '#/components/schemas/Target'}
    E: {$ref: '#/components/schemas/Target'}
`
	// Map order is random, so the failing ref lands before the good ones in
	// some runs and after them in others.
	for i := 0; i < 25; i++ {
		res, err := ParseWithOptions(WithBytes([]byte(spec)), WithResolveRefs(true), WithBaseDir(t.TempDir()))
		require.NoError(t, err)

		doc := res.Document.(*OAS3Document)
		for _, name := range []string{"A", "B", "C", "D", "E"} {
			s := doc.Components.Schemas[name]
			require.NotNil(t, s)
			assert.Empty(t, s.Ref, "%s: a good ref must be resolved whatever happened to Bad", name)
			assert.Equal(t, "resolved", s.Description, name)
		}
		assert.Equal(t, "./missing.yaml", doc.Components.Schemas["Bad"].Ref, "the failed ref stays as written")

		var failures int
		for _, w := range res.Warnings {
			if strings.Contains(w, "missing.yaml") {
				failures++
			}
		}
		assert.Equal(t, 1, failures, "one warning for the one failure: %v", res.Warnings)
	}
}

func TestResolveRefs_EveryFailedRefIsReported(t *testing.T) {
	spec := `openapi: 3.0.3
info: {title: t, version: "1"}
paths: {}
components:
  schemas:
    X: {$ref: ./one.yaml}
    Y: {$ref: ./two.yaml}
`
	res, err := ParseWithOptions(WithBytes([]byte(spec)), WithResolveRefs(true), WithBaseDir(t.TempDir()))
	require.NoError(t, err)
	joined := strings.Join(res.Warnings, "\n")
	assert.Contains(t, joined, "one.yaml")
	assert.Contains(t, joined, "two.yaml")
}

// A document fetched for a $ref is read with the same repeated-key check as a
// file, so the error names a few repeats and no more.
func TestResolveHTTPRefs_RepeatedKeyIsRefusedCheaply(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("Pet:\n" + strings.Repeat("  type: object\n", 500)))
	}))
	defer srv.Close()

	p := New()
	p.ResolveRefs = true
	p.ResolveHTTPRefs = true
	res, err := p.ParseBytes([]byte(refSpec(srv.URL + "/shared.yaml")))
	require.NoError(t, err)
	require.NotEmpty(t, res.Warnings)
	warnings := strings.Join(res.Warnings, "\n")
	assert.Contains(t, warnings, `mapping key "type" already defined at line 2`)
	assert.Less(t, len(warnings), 4000)
}

func TestResolveExternal_DotDotPrefixedFileNameIsInsideBase(t *testing.T) {
	base := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(base, "..dots.yaml"), []byte(`X:
  type: string
`), 0o600))

	r := NewRefResolver(base, 0, 0, 0)
	got, err := r.ResolveExternal("./..dots.yaml#/X")
	require.NoError(t, err, "a file whose name begins with two dots is inside the base")
	assert.Equal(t, "string", got.(map[string]any)["type"])
}

func TestResolveExternal_SymlinkEscapeIsPathTraversal(t *testing.T) {
	outside := t.TempDir()
	writeSecret(t, filepath.Join(outside, "secret.yaml"))
	base := t.TempDir()
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret.yaml"), filepath.Join(base, "link.yaml")))

	r := NewRefResolver(base, 0, 0, 0)
	_, err := r.ResolveExternal("./link.yaml#/X")
	require.Error(t, err)
	assert.ErrorIs(t, err, oaserrors.ErrPathTraversal)
	assert.ErrorIs(t, err, oaserrors.ErrReference)
	var refErr *oaserrors.ReferenceError
	require.ErrorAs(t, err, &refErr)
	assert.True(t, refErr.IsPathTraversal)
	assert.NotContains(t, err.Error(), confinementSecret)
}

// A read that fails for another reason is not an escape, whatever the name of
// the file says: the name is part of the error's text.
func TestResolveExternal_OnlyAnEscapeIsPathTraversal(t *testing.T) {
	outside := t.TempDir()
	writeSecret(t, filepath.Join(outside, "secret.yaml"))
	base := t.TempDir()
	require.NoError(t, os.Symlink(outside, filepath.Join(base, "path escapes from parent")))
	require.NoError(t, os.Mkdir(filepath.Join(base, "dir.yaml"), 0o700))

	tests := []struct {
		name      string
		ref       string
		traversal bool
	}{
		{name: "a missing file named like the escape", ref: "./path escapes from parent.yaml#/X"},
		{name: "a directory", ref: "./dir.yaml#/X"},
		{name: "a symlinked directory that leaves the base", ref: "./path escapes from parent/secret.yaml#/X", traversal: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewRefResolver(base, 0, 0, 0)
			_, err := r.ResolveExternal(tt.ref)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), confinementSecret)
			if !tt.traversal {
				assert.NotErrorIs(t, err, oaserrors.ErrPathTraversal)
				assert.NotErrorIs(t, err, oaserrors.ErrReference)
				return
			}
			var refErr *oaserrors.ReferenceError
			require.ErrorAs(t, err, &refErr)
			assert.True(t, refErr.IsPathTraversal)
			assert.ErrorIs(t, err, oaserrors.ErrPathTraversal)
			var pathErr *fs.PathError
			assert.ErrorAs(t, refErr.Cause, &pathErr, "the refused read is kept as the cause")
		})
	}
}

func TestIsConfinedPathEscape(t *testing.T) {
	escape := errors.New("path escapes from parent")
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "the refusal os.Root returns", err: &fs.PathError{Op: "statat", Path: "link.yaml", Err: escape}, want: true},
		{name: "the refusal, wrapped", err: fmt.Errorf("read: %w", &fs.PathError{Op: "openat", Path: "a/b.yaml", Err: escape}), want: true},
		{name: "another failure of a file named like it", err: &fs.PathError{Op: "statat", Path: "path escapes from parent", Err: fs.ErrNotExist}},
		{name: "the text outside a path error", err: escape},
		{name: "a path error with no cause", err: &fs.PathError{Op: "statat", Path: "a.yaml"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isConfinedPathEscape(tt.err))
		})
	}
}
