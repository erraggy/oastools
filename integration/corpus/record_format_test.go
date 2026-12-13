package corpus

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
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
// package declares one this list lacks.
var allFixTypes = []fixer.FixType{
	fixer.FixTypeMissingPathParameter,
	fixer.FixTypePathParameterNotRequired,
	fixer.FixTypePrunedEmptyPath,
	fixer.FixTypePrunedUnusedSchema,
	fixer.FixTypeRenamedGenericSchema,
	fixer.FixTypeEnumCSVExpanded,
	fixer.FixTypeDuplicateOperationId,
	fixer.FixTypeStubMissingRef,
}

// checkFullDir refuses a -corpus.full directory that is relative, since go
// test runs in the package directory, or inside the repository at root.
func checkFullDir(dir, root string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("-corpus.full=%s: give an absolute path; go test runs in the package directory, so a relative one would land inside the repository", dir)
	}
	if rel, err := filepath.Rel(root, filepath.Clean(dir)); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return fmt.Errorf("-corpus.full=%s: is inside the repository %s; choose a directory outside it", dir, root)
	}
	return nil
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

func TestCheckFullDir(t *testing.T) {
	root := filepath.FromSlash("/repo/oastools")
	require.NoError(t, checkFullDir(filepath.FromSlash("/tmp/full"), root))
	require.NoError(t, checkFullDir(filepath.FromSlash("/repo/oastools-full"), root))
	assert.Error(t, checkFullDir("full", root))
	assert.Error(t, checkFullDir(root, root))
	assert.Error(t, checkFullDir(filepath.Join(root, "out"), root))
}

// TestAllFixTypes reads the fixer package's source for every constant of type
// FixType and checks allFixTypes names each one.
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
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, spec := range gen.Specs {
				vs := spec.(*ast.ValueSpec)
				if id, ok := vs.Type.(*ast.Ident); !ok || id.Name != "FixType" {
					continue
				}
				for _, v := range vs.Values {
					lit, ok := v.(*ast.BasicLit)
					require.True(t, ok, "a FixType constant in %s is not a string literal", name)
					s, err := strconv.Unquote(lit.Value)
					require.NoError(t, err)
					declared = append(declared, fixer.FixType(s))
				}
			}
		}
	}
	require.NotEmpty(t, declared, "no FixType constants found in ../../fixer")
	slices.Sort(declared)
	listed := slices.Clone(allFixTypes)
	slices.Sort(listed)
	assert.Equal(t, declared, listed, "allFixTypes must name every fixer.FixType")
}
