package corpus

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/erraggy/oastools/fixer"
	"github.com/erraggy/oastools/internal/issues"
	"github.com/erraggy/oastools/internal/severity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// issueMessage spells a validator, converter or generator issue. The context
// is part of the text; the field, value, operation and specification reference
// are its detail, so they do not split a message kind.
func issueMessage(is issues.Issue) message {
	text := is.Message
	if is.Context != "" {
		text += " (context: " + is.Context + ")"
	}
	var d strings.Builder
	if is.Field != "" {
		d.WriteString(" [field " + is.Field + "]")
	}
	if is.Value != nil {
		d.WriteString(" [value " + formatValue(is.Value) + "]")
	}
	if c := is.OperationContext; c != nil && !c.IsEmpty() {
		d.WriteString(" [op " + strings.TrimSuffix(strings.TrimPrefix(c.String(), "("), ")") + "]")
	}
	if is.SpecRef != "" {
		d.WriteString(" [spec " + is.SpecRef + "]")
	}
	return message{head: is.Severity.String(), path: is.Path, text: text, detail: d.String()}
}

func issueMessages(list []issues.Issue) []message {
	msgs := make([]message, len(list))
	for i, is := range list {
		msgs[i] = issueMessage(is)
	}
	return msgs
}

// formatValue quotes a string, so an empty one shows, and prints anything
// else as fmt does.
func formatValue(v any) string {
	if s, ok := v.(string); ok {
		return strconv.Quote(s)
	}
	return fmt.Sprint(v)
}

// convertVersions are the versions every document is converted to, except the
// one sharing its own major and minor version.
var convertVersions = []string{"2.0", "3.0.3", "3.1.0", "3.2.0"}

func convertTargets(version string) []string {
	targets := make([]string, 0, len(convertVersions))
	for _, v := range convertVersions {
		if minorVersion(v) != minorVersion(version) {
			targets = append(targets, v)
		}
	}
	return targets
}

// minorVersion is the major and minor part of an OAS version.
func minorVersion(v string) string {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		return v
	}
	return parts[0] + "." + parts[1]
}

// allFixTypes is every fixer.FixType; TestAllFixTypes fails when the fixer
// package declares a FixType constant (typed, or a FixType conversion) this
// list lacks.
var allFixTypes = []fixer.FixType{
	fixer.FixTypeMissingPathParameter,
	fixer.FixTypePathParameterNotRequired,
	fixer.FixTypePrunedEmptyPath,
	fixer.FixTypePrunedUnusedSchema,
	fixer.FixTypeRenamedGenericSchema,
	fixer.FixTypeEnumCSVExpanded,
	fixer.FixTypeDuplicateOperationId,
	fixer.FixTypeStubMissingRef,
	fixer.FixTypeNullableReplaced,
}

// checkFullDir refuses a -corpus.full directory that is relative, since go
// test runs in the package directory, or inside the repository at root. A root
// that is not absolute cannot be compared with, so it is refused too.
//
// Comparing the paths misses a spelling that differs only in case on a
// case-insensitive volume, and a symbolic link into the repository, so when
// root exists, the nearest part of dir that exists has its symbolic links
// resolved, and it and each directory above it is compared with root as a
// file. A dir that holds the repository is refused the same two ways.
func checkFullDir(dir, root string) error {
	if !filepath.IsAbs(root) {
		return fmt.Errorf("-corpus.full=%s: cannot locate the repository: its path %q is not absolute, as when the tests are built with -trimpath; run them without -trimpath", dir, root)
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("-corpus.full=%s: give an absolute path; go test runs in the package directory, so a relative one would land inside the repository", dir)
	}
	if rel, err := filepath.Rel(root, filepath.Clean(dir)); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return fmt.Errorf("-corpus.full=%s: is inside the repository %s; choose a directory outside it", dir, root)
	}
	if rel, err := filepath.Rel(filepath.Clean(dir), root); err == nil && filepath.IsLocal(rel) {
		return fmt.Errorf("-corpus.full=%s: holds the repository %s; choose a directory beside it or elsewhere", dir, root)
	}
	// Without root on disk, the comparison of the paths is all there is.
	if rootInfo, err := os.Stat(root); err == nil {
		if err := checkNotRoot(dir, root, rootInfo); err != nil {
			return err
		}
		return checkNotAboveRoot(dir, root)
	}
	return nil
}

// checkNotAboveRoot refuses a dir that exists and is, as a file, a directory
// above root once root's symbolic links are resolved: a run removes entries of
// dir by name, and one of them would hold the repository.
func checkNotAboveRoot(dir, root string) error {
	dirInfo, statErr := os.Stat(dir)
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		resolved = root
	}
	for p := filepath.Dir(resolved); statErr == nil; p = filepath.Dir(p) {
		if info, err := os.Stat(p); err == nil && os.SameFile(info, dirInfo) {
			return fmt.Errorf("-corpus.full=%s: holds the repository %s; choose a directory beside it or elsewhere", dir, root)
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return nil
}

// checkNotRoot refuses dir when the nearest part of it that exists, with its
// symbolic links resolved, or any directory above that, is the file rootInfo
// describes.
func checkNotRoot(dir, root string, rootInfo os.FileInfo) error {
	existing := filepath.Clean(dir)
	for {
		if _, err := os.Stat(existing); err == nil {
			break
		}
		if filepath.Dir(existing) == existing {
			return nil
		}
		existing = filepath.Dir(existing)
	}
	resolved, err := filepath.EvalSymlinks(existing)
	if err != nil {
		resolved = existing
	}
	for p := resolved; ; p = filepath.Dir(p) {
		if info, err := os.Stat(p); err == nil && os.SameFile(info, rootInfo) {
			return fmt.Errorf("-corpus.full=%s: is inside the repository %s, through %s; choose a directory outside it", dir, root, existing)
		}
		if filepath.Dir(p) == p {
			return nil
		}
	}
}

// fullDirMarker is the file adoptFullDir writes in a -corpus.full directory it
// adopts. A run replaces every record and output directory it names, so a
// directory holding other files is refused unless this file is there.
const fullDirMarker = ".oastools-corpus-full"

// adoptFullDir cleans dir, checks it with checkFullDir, then accepts it when it
// does not exist, is empty, or holds fullDirMarker, creating it and writing the
// marker as needed, and returns the cleaned dir for every later use. A directory
// holding anything else is refused untouched.
func adoptFullDir(dir, root string) (string, error) {
	dir = filepath.Clean(dir)
	if err := checkFullDir(dir, root); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return "", fmt.Errorf("-corpus.full=%s: %w", dir, err)
		}
	case err != nil:
		return "", fmt.Errorf("-corpus.full=%s: %w", dir, err)
	case len(entries) > 0:
		_, err := os.Stat(filepath.Join(dir, fullDirMarker))
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("-corpus.full=%s: %w", dir, err)
		}
		return "", fmt.Errorf("-corpus.full=%s: holds files and no %s, the file an earlier run writes; a run replaces <Name>.txt and <Name>/ for every corpus document there, so give a new or empty directory", dir, fullDirMarker)
	}
	if err := os.WriteFile(filepath.Join(dir, fullDirMarker), nil, 0o600); err != nil {
		return "", fmt.Errorf("-corpus.full=%s: %w", dir, err)
	}
	return dir, nil
}

func TestIssueMessage(t *testing.T) {
	tests := []struct {
		name string
		in   issues.Issue
		want string
	}{
		{
			name: "message only",
			in:   issues.Issue{Severity: severity.SeverityWarning, Path: "info", Message: "no description"},
			want: "warning info: no description",
		},
		{
			name: "every detail",
			in: issues.Issue{
				Severity: severity.SeverityError, Path: "paths./a.get", Message: "bad",
				Field: "operationId", Value: "", Context: "why",
				OperationContext: &issues.OperationContext{Method: "GET", Path: "/a"},
				SpecRef:          "https://spec.openapis.org/oas/v3.0.0.html#operation-object",
			},
			want: `error paths./a.get: bad (context: why) [field operationId] [value ""] [op GET /a] [spec https://spec.openapis.org/oas/v3.0.0.html#operation-object]`,
		},
		{
			name: "non-string value, component context",
			in: issues.Issue{
				Severity: severity.SeverityInfo, Path: "components.schemas.P", Message: "m", Value: 3,
				OperationContext: &issues.OperationContext{OperationID: "list", IsReusableComponent: true, AdditionalRefs: 2},
			},
			want: "info components.schemas.P: m [value 3] [op operationId: list, +2 operations]",
		},
		{
			name: "empty operation context is left out",
			in:   issues.Issue{Severity: severity.SeverityError, Path: "x", Message: "m", OperationContext: &issues.OperationContext{}},
			want: "error x: m",
		},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, issueMessage(tt.in).line(), tt.name)
	}
	assert.Equal(t, "error paths: bad (context: why)", issueMessage(tests[1].in).kind())
}

func TestConvertTargets(t *testing.T) {
	assert.Equal(t, []string{"3.0.3", "3.1.0", "3.2.0"}, convertTargets("2.0"))
	assert.Equal(t, []string{"2.0", "3.1.0", "3.2.0"}, convertTargets("3.0.4"))
	assert.Equal(t, []string{"2.0", "3.0.3", "3.2.0"}, convertTargets("3.1.1"))
	assert.Equal(t, []string{"2.0", "3.0.3", "3.1.0"}, convertTargets("3.2.0"))
}

// clearFullOutputs removes what an earlier run wrote for one document in a
// -corpus.full directory: its record and its output directory.
func clearFullOutputs(dir, name string) error {
	if err := os.Remove(filepath.Join(dir, name+".txt")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.RemoveAll(filepath.Join(dir, name))
}

func TestClearFullOutputs(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, clearFullOutputs(dir, "Absent"))

	require.NoError(t, os.WriteFile(filepath.Join(dir, "Doc.txt"), []byte("old"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "Doc", "generate"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Doc", "generate", "a.go"), []byte("old"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "Other.txt"), []byte("kept"), 0o600))

	require.NoError(t, clearFullOutputs(dir, "Doc"))
	assert.NoFileExists(t, filepath.Join(dir, "Doc.txt"))
	assert.NoDirExists(t, filepath.Join(dir, "Doc"))
	assert.FileExists(t, filepath.Join(dir, "Other.txt"))
}

func TestCheckFullDir(t *testing.T) {
	root := filepath.Join(t.TempDir(), "oastools")
	outside := filepath.Join(t.TempDir(), "full")
	require.NoError(t, checkFullDir(outside, root))
	require.NoError(t, checkFullDir(root+"-full", root))
	assert.Error(t, checkFullDir("full", root))
	assert.Error(t, checkFullDir(root, root))
	assert.Error(t, checkFullDir(filepath.Join(root, "out"), root))
	assert.ErrorContains(t, checkFullDir(outside, "github.com/erraggy/oastools"), "-trimpath")

	t.Run("a symbolic link into the repository", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "oastools")
		require.NoError(t, os.MkdirAll(filepath.Join(root, "testdata"), 0o750))
		links := t.TempDir()
		toRoot := filepath.Join(links, "repo")
		toInside := filepath.Join(links, "testdata")
		if err := os.Symlink(root, toRoot); err != nil {
			t.Skipf("cannot create a symbolic link: %v", err)
		}
		require.NoError(t, os.Symlink(filepath.Join(root, "testdata"), toInside))

		assert.ErrorContains(t, checkFullDir(toRoot, root), "through "+toRoot+";")
		assert.ErrorContains(t, checkFullDir(filepath.Join(toRoot, "out", "full"), root), "through "+toRoot+";")
		assert.ErrorContains(t, checkFullDir(filepath.Join(toInside, "full"), root), "through "+toInside+";")
		require.NoError(t, checkFullDir(filepath.Join(links, "full"), root))
	})

	t.Run("a directory that holds the repository", func(t *testing.T) {
		above := t.TempDir()
		root := filepath.Join(above, "Checkout")
		require.NoError(t, os.Mkdir(root, 0o750))
		assert.ErrorContains(t, checkFullDir(above, root), "holds the repository")
		assert.ErrorContains(t, checkFullDir(filepath.Dir(above), root), "holds the repository")
		require.NoError(t, checkFullDir(filepath.Join(above, "full"), root))

		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(above, link); err != nil {
			t.Skipf("no symbolic links here: %v", err)
		}
		assert.ErrorContains(t, checkFullDir(link, root), "holds the repository")
	})

	t.Run("the repository spelled in another case", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "oastools")
		require.NoError(t, os.Mkdir(root, 0o750))
		upper := filepath.Join(filepath.Dir(root), "OASTOOLS")
		if _, err := os.Stat(upper); err != nil {
			t.Skip("the temporary directory is on a case-sensitive volume")
		}
		assert.ErrorContains(t, checkFullDir(filepath.Join(upper, "out"), root), "is inside the repository "+root)
	})
}

func TestAdoptFullDir(t *testing.T) {
	root := filepath.Join(t.TempDir(), "oastools")
	marker := func(dir string) string { return filepath.Join(dir, fullDirMarker) }

	t.Run("missing directory is created and marked", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "a", "full")
		got, err := adoptFullDir(dir, root)
		require.NoError(t, err)
		assert.Equal(t, dir, got)
		assert.FileExists(t, marker(dir))
	})

	t.Run("empty directory is marked", func(t *testing.T) {
		dir := t.TempDir()
		_, err := adoptFullDir(dir, root)
		require.NoError(t, err)
		assert.FileExists(t, marker(dir))
	})

	t.Run("directory an earlier run marked is adopted", func(t *testing.T) {
		dir := t.TempDir()
		_, err := adoptFullDir(dir, root)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "Petstore.txt"), []byte("old"), 0o600))
		_, err = adoptFullDir(dir, root)
		require.NoError(t, err)
		assert.FileExists(t, marker(dir))
	})

	t.Run("non-empty directory without the marker is refused and left alone", func(t *testing.T) {
		dir := t.TempDir()
		keep := filepath.Join(dir, "GitHub")
		require.NoError(t, os.Mkdir(keep, 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(keep, "notes.txt"), []byte("mine"), 0o600))
		_, err := adoptFullDir(dir, root)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "holds files and no "+fullDirMarker)
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, "GitHub", entries[0].Name())
		data, err := os.ReadFile(filepath.Join(keep, "notes.txt"))
		require.NoError(t, err)
		assert.Equal(t, "mine", string(data))
	})

	t.Run("a path that is a file is refused", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
		_, err := adoptFullDir(p, root)
		assert.Error(t, err)
	})

	t.Run("relative or inside the repository is refused", func(t *testing.T) {
		_, err := adoptFullDir("full", root)
		assert.Error(t, err)
		_, err = adoptFullDir(filepath.Join(root, "out"), root)
		assert.Error(t, err)
	})

	t.Run("a .. after a symbolic link names the directory that was checked", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "oastools")
		require.NoError(t, os.MkdirAll(filepath.Join(root, "a", "b"), 0o750))
		base := t.TempDir()
		outside := filepath.Join(base, "outside", "deeper")
		require.NoError(t, os.MkdirAll(outside, 0o750))
		link := filepath.Join(outside, "link")
		if err := os.Symlink(filepath.Join(root, "a", "b"), link); err != nil {
			t.Skipf("cannot create a symbolic link: %v", err)
		}
		// Resolved by the file system, link/../.. is root; read lexically, it
		// is outside.
		raw := link + string(filepath.Separator) + filepath.Join("..", "..", "newfull")

		got, err := adoptFullDir(raw, root)
		require.NoError(t, err)
		want := filepath.Join(base, "outside", "newfull")
		assert.Equal(t, want, got)
		assert.FileExists(t, marker(want))
		assert.NoDirExists(t, filepath.Join(root, "newfull"))
	})
}

// fixTypeConstants returns the value of each constant in f declared with type
// FixType (`X FixType = "x"`) or as a conversion to it (`X = FixType("x")`).
// It refuses such a constant whose value is not a string literal.
func fixTypeConstants(f *ast.File) ([]fixer.FixType, error) {
	var declared []fixer.FixType
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			typed := isFixTypeIdent(vs.Type)
			for _, v := range vs.Values {
				if call, ok := v.(*ast.CallExpr); ok && isFixTypeIdent(call.Fun) && len(call.Args) == 1 {
					v = call.Args[0]
				} else if !typed {
					continue
				}
				lit, ok := v.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return nil, fmt.Errorf("a FixType constant among %v is not a string literal", vs.Names)
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					return nil, err
				}
				declared = append(declared, fixer.FixType(s))
			}
		}
	}
	return declared, nil
}

func isFixTypeIdent(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "FixType"
}

func TestFixTypeConstants(t *testing.T) {
	src := `package fixer

type FixType string

const (
	FixTypeA FixType = "a"
	FixTypeB = FixType("b")
	other = "c"
	count = 3
)

const FixTypeD FixType = "d"
`
	f, err := parser.ParseFile(token.NewFileSet(), "fixer.go", src, 0)
	require.NoError(t, err)
	got, err := fixTypeConstants(f)
	require.NoError(t, err)
	assert.Equal(t, []fixer.FixType{"a", "b", "d"}, got)

	f, err = parser.ParseFile(token.NewFileSet(), "fixer.go", `package fixer

const FixTypeE FixType = prefix + "e"
`, 0)
	require.NoError(t, err)
	_, err = fixTypeConstants(f)
	assert.Error(t, err)
}

// TestAllFixTypes reads the fixer package's source for every FixType constant,
// as fixTypeConstants finds them, and checks allFixTypes names each one.
func TestAllFixTypes(t *testing.T) {
	fset := token.NewFileSet()
	files, err := filepath.Glob(filepath.Join("..", "..", "fixer", "*.go"))
	require.NoError(t, err)
	var declared []fixer.FixType
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		found, err := fixTypeConstants(f)
		require.NoError(t, err, name)
		declared = append(declared, found...)
	}
	require.NotEmpty(t, declared, "no FixType constants found in ../../fixer")
	slices.Sort(declared)
	listed := slices.Clone(allFixTypes)
	slices.Sort(listed)
	assert.Equal(t, declared, listed, "allFixTypes must name every fixer.FixType")
}
