package joiner

import (
	"testing"

	"github.com/erraggy/oastools/internal/severity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJoinWarning_String(t *testing.T) {
	w := &JoinWarning{
		Category: WarnPathCollision,
		Message:  "path '/users' overwritten",
	}

	got := w.String()
	want := "path '/users' overwritten"

	assert.Equal(t, want, got)
}

func TestJoinWarning_HasLocation(t *testing.T) {
	tests := []struct {
		name string
		line int
		want bool
	}{
		{"with line", 10, true},
		{"zero line", 0, false},
		{"negative line", -1, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := &JoinWarning{Line: tt.line}
			assert.Equal(t, tt.want, w.HasLocation())
		})
	}
}

func TestJoinWarning_Location(t *testing.T) {
	tests := []struct {
		name       string
		sourceFile string
		path       string
		line       int
		column     int
		want       string
	}{
		{
			name:       "file with line and column",
			sourceFile: "api.yaml",
			line:       42,
			column:     5,
			want:       "api.yaml:42:5",
		},
		{
			name:       "file with line only",
			sourceFile: "api.yaml",
			line:       42,
			want:       "api.yaml:42",
		},
		{
			name:   "line and column only",
			line:   42,
			column: 5,
			want:   "42:5",
		},
		{
			name: "line only",
			line: 42,
			want: "42",
		},
		{
			name: "path fallback",
			path: "paths./users.get",
			want: "paths./users.get",
		},
		{
			name:       "file fallback",
			sourceFile: "api.yaml",
			want:       "api.yaml",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := &JoinWarning{
				SourceFile: tt.sourceFile,
				Path:       tt.path,
				Line:       tt.line,
				Column:     tt.column,
			}
			assert.Equal(t, tt.want, w.Location())
		})
	}
}

func TestNewPathCollisionWarning(t *testing.T) {
	w := NewPathCollisionWarning("/users", "overwritten", "base.yaml", "second.yaml", 15, 3)

	assert.Equal(t, WarnPathCollision, w.Category)
	assert.Equal(t, "paths./users", w.Path)
	assert.Equal(t, "second.yaml", w.SourceFile)
	assert.Equal(t, 15, w.Line)
	assert.Equal(t, 3, w.Column)
	assert.Equal(t, severity.SeverityWarning, w.Severity)
	assert.Equal(t, "overwritten", w.Context["resolution"])
}

func TestNewWebhookCollisionWarning(t *testing.T) {
	w := NewWebhookCollisionWarning("orderCreated", "kept from first", "base.yaml", "webhooks.yaml", 25, 0)

	assert.Equal(t, WarnWebhookCollision, w.Category)
	assert.Equal(t, "webhooks.orderCreated", w.Path)
	assert.True(t, w.HasLocation())
}

func TestNewSchemaCollisionWarning(t *testing.T) {
	w := NewSchemaCollisionWarning("Pet", "overwritten", "components.schemas", "base.yaml", "pets.yaml", 100, 10)

	assert.Equal(t, WarnSchemaCollision, w.Category)
	assert.Equal(t, "components.schemas.Pet", w.Path)
	assert.Equal(t, "components.schemas", w.Context["section"])
}

func TestNewSchemaRenamedWarning(t *testing.T) {
	tests := []struct {
		name         string
		keptOriginal bool
		wantContains string
	}{
		{
			name:         "kept original",
			keptOriginal: true,
			wantContains: "incoming document takes the original name",
		},
		{
			name:         "renamed source",
			keptOriginal: false,
			wantContains: "renamed to",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := NewSchemaRenamedWarning("Pet", "PetV2", "schemas", "pets.yaml", 50, 0, tt.keptOriginal)

			assert.Equal(t, WarnSchemaRenamed, w.Category)
			assert.Equal(t, severity.SeverityInfo, w.Severity)
			assert.Equal(t, tt.keptOriginal, w.Context["kept_original"])
			assert.Contains(t, w.Message, tt.wantContains)
		})
	}
}

func TestNewSchemaDedupWarning(t *testing.T) {
	w := NewSchemaDedupWarning("User", "definitions", "users.yaml", 30, 5)

	assert.Equal(t, WarnSchemaDeduplicated, w.Category)
	assert.Equal(t, severity.SeverityInfo, w.Severity)
	assert.Equal(t, "users.yaml:30:5", w.Location())
}

func TestNewNamespacePrefixWarning(t *testing.T) {
	w := NewNamespacePrefixWarning("Pet", "Auth_Pet", "schemas", "auth.yaml", 0, 0)

	assert.Equal(t, WarnNamespacePrefixed, w.Category)
	assert.Equal(t, "Pet", w.Context["original_name"])
	assert.Equal(t, "Auth_Pet", w.Context["new_name"])
}

func TestNewVersionMismatchWarning(t *testing.T) {
	w := NewVersionMismatchWarning("v1.yaml", "3.0.0", "v2.yaml", "3.0.3", "3.0.3")

	assert.Equal(t, WarnVersionMismatch, w.Category)
	assert.Equal(t, severity.SeverityWarning, w.Severity)
	assert.Equal(t, "3.0.3", w.Context["target_version"])
}

func TestNewSemanticDedupSummaryWarning(t *testing.T) {
	w := NewSemanticDedupSummaryWarning(5, "schema")

	assert.Equal(t, WarnSemanticDedup, w.Category)
	assert.Equal(t, 5, w.Context["count"])
	assert.Equal(t, "schema", w.Context["section"])
}

func TestJoinWarnings_Strings(t *testing.T) {
	warnings := JoinWarnings{
		{Message: "warning 1"},
		{Message: "warning 2"},
		{Message: "warning 3"},
	}

	got := warnings.Strings()

	require.Len(t, got, 3)
	assert.Equal(t, "warning 1", got[0])
	assert.Equal(t, "warning 2", got[1])
	assert.Equal(t, "warning 3", got[2])
}

func TestJoinWarnings_ByCategory(t *testing.T) {
	warnings := JoinWarnings{
		{Category: WarnPathCollision, Message: "path 1"},
		{Category: WarnSchemaCollision, Message: "schema 1"},
		{Category: WarnPathCollision, Message: "path 2"},
	}

	pathWarnings := warnings.ByCategory(WarnPathCollision)

	require.Len(t, pathWarnings, 2)
	for _, w := range pathWarnings {
		assert.Equal(t, WarnPathCollision, w.Category, "unexpected category in filtered results")
	}
}

func TestJoinWarnings_BySeverity(t *testing.T) {
	warnings := JoinWarnings{
		{Severity: severity.SeverityWarning, Message: "warning 1"},
		{Severity: severity.SeverityInfo, Message: "info 1"},
		{Severity: severity.SeverityWarning, Message: "warning 2"},
	}

	infoWarnings := warnings.BySeverity(severity.SeverityInfo)

	require.Len(t, infoWarnings, 1)
	assert.Equal(t, "info 1", infoWarnings[0].Message)
}

func TestJoinWarnings_Summary(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		var warnings JoinWarnings
		assert.Equal(t, "", warnings.Summary())
	})

	t.Run("with warnings", func(t *testing.T) {
		warnings := JoinWarnings{
			{Message: "first warning"},
			{Message: "second warning"},
		}

		got := warnings.Summary()

		assert.NotEqual(t, "", got, "Summary() returned empty string for non-empty warnings")
		// Check it contains expected parts
		assert.Contains(t, got, "2 warning(s)")
		assert.Contains(t, got, "first warning")
		assert.Contains(t, got, "second warning")
	})
}

func TestJoinResult_WarningStrings(t *testing.T) {
	t.Run("uses StructuredWarnings when present", func(t *testing.T) {
		result := &JoinResult{
			StructuredWarnings: JoinWarnings{
				{Message: "structured warning 1"},
				{Message: "structured warning 2"},
			},
			Warnings: []string{"legacy warning"},
		}

		got := result.WarningStrings()

		require.Len(t, got, 2)
		assert.Equal(t, "structured warning 1", got[0])
	})

	t.Run("falls back to Warnings when StructuredWarnings empty", func(t *testing.T) {
		result := &JoinResult{
			Warnings: []string{"legacy warning 1", "legacy warning 2"},
		}

		got := result.WarningStrings()

		require.Len(t, got, 2)
		assert.Equal(t, "legacy warning 1", got[0])
	})
}

func TestJoinWarnings_Strings_WithNil(t *testing.T) {
	warnings := JoinWarnings{
		{Message: "first"},
		nil,
		{Message: "third"},
	}

	got := warnings.Strings()

	require.Len(t, got, 3)
	assert.Equal(t, "first", got[0])
	assert.Equal(t, "", got[1], "Expected empty string for nil")
	assert.Equal(t, "third", got[2])
}

func TestIsGenericSourceName(t *testing.T) {
	tests := []struct {
		name       string
		sourcePath string
		want       bool
	}{
		// Generic names (should return true)
		{"empty string", "", true},
		{"ParseBytes.yaml", "ParseBytes.yaml", true},
		{"ParseBytes.json", "ParseBytes.json", true},
		{"ParseReader.yaml", "ParseReader.yaml", true},
		{"ParseReader.json", "ParseReader.json", true},

		// Meaningful names (should return false)
		{"real file path", "api.yaml", false},
		{"service name", "users-api", false},
		{"path with directory", "/path/to/spec.yaml", false},
		{"URL-like", "https://example.com/api.yaml", false},
		{"service identifier", "billing-service-v2", false},
		{"contains ParseBytes but not prefix", "my-ParseBytes.yaml", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsGenericSourceName(tt.sourcePath))
		})
	}
}

func TestNewGenericSourceNameWarning(t *testing.T) {
	t.Run("empty source path", func(t *testing.T) {
		w := NewGenericSourceNameWarning("", 0)

		assert.Equal(t, WarnGenericSourceName, w.Category)
		assert.Equal(t, severity.SeverityInfo, w.Severity)
		assert.Contains(t, w.Message, "empty source name")
		assert.Contains(t, w.Message, "ParseResult.SourcePath")
		assert.Equal(t, 0, w.Context["doc_index"])
	})

	t.Run("generic source path", func(t *testing.T) {
		w := NewGenericSourceNameWarning("ParseBytes.yaml", 5)

		assert.Equal(t, WarnGenericSourceName, w.Category)
		assert.Contains(t, w.Message, "generic source name")
		assert.Contains(t, w.Message, "ParseBytes.yaml")
		assert.Equal(t, 5, w.Context["doc_index"])
		assert.Equal(t, "ParseBytes.yaml", w.Context["source_path"])
		assert.Equal(t, "ParseBytes.yaml", w.SourceFile)
	})
}

func TestHandlerWarningCategories(t *testing.T) {
	// Test WarnHandlerError
	assert.Equal(t, WarningCategory("handler_error"), WarnHandlerError)

	// Test WarnHandlerResolution
	assert.Equal(t, WarningCategory("handler_resolution"), WarnHandlerResolution)
}

func TestNewHandlerErrorWarning(t *testing.T) {
	warn := NewHandlerErrorWarning("$.components.schemas.User", "handler failed: timeout", "overlay.yaml", 42, 5)

	assert.Equal(t, WarnHandlerError, warn.Category)
	assert.Equal(t, "$.components.schemas.User", warn.Path)
	assert.Equal(t, "handler failed: timeout", warn.Message)
	assert.Equal(t, "overlay.yaml", warn.SourceFile)
	assert.Equal(t, 42, warn.Line)
	assert.Equal(t, 5, warn.Column)
	assert.Equal(t, severity.SeverityWarning, warn.Severity)
}

func TestNewHandlerResolutionWarning(t *testing.T) {
	warn := NewHandlerResolutionWarning("$.components.schemas.User", "custom merge applied", "overlay.yaml", 42, 5)

	assert.Equal(t, WarnHandlerResolution, warn.Category)
	assert.Equal(t, "$.components.schemas.User", warn.Path)
	assert.Equal(t, "custom merge applied", warn.Message)
	assert.Equal(t, "overlay.yaml", warn.SourceFile)
	assert.Equal(t, 42, warn.Line)
	assert.Equal(t, 5, warn.Column)
	assert.Equal(t, severity.SeverityInfo, warn.Severity)
}

func TestNewExtensionCollisionWarning(t *testing.T) {
	w := NewExtensionCollisionWarning("x-owner", "components", "components.x-owner", "overwritten", "base.yaml", "second.yaml", 12, 3)

	assert.Equal(t, WarnExtensionCollision, w.Category)
	assert.Equal(t, "components.x-owner", w.Path)
	assert.Equal(t, "extension 'x-owner' on components overwritten: base.yaml -> second.yaml", w.Message)
	assert.Equal(t, "second.yaml", w.SourceFile)
	assert.Equal(t, 12, w.Line)
	assert.Equal(t, 3, w.Column)
	assert.Equal(t, severity.SeverityWarning, w.Severity)
	assert.Equal(t, map[string]any{
		"object":      "components",
		"key":         "x-owner",
		"first_file":  "base.yaml",
		"second_file": "second.yaml",
		"resolution":  "overwritten",
	}, w.Context)

}

func TestNewSelfDroppedWarning(t *testing.T) {
	w := NewSelfDroppedWarning("https://b.example.com/api", "https://a.example.com/api", "base.yaml", "second.yaml", 2, 1)

	assert.Equal(t, WarnSelfDropped, w.Category)
	assert.Equal(t, "$self", w.Path)
	assert.Equal(t, "$self 'https://b.example.com/api' of second.yaml dropped: the joined document keeps "+
		"'https://a.example.com/api' from base.yaml, and relative references in second.yaml were written against the one dropped", w.Message)
	assert.Equal(t, "second.yaml", w.SourceFile)
	assert.Equal(t, 2, w.Line)
	assert.Equal(t, 1, w.Column)
	assert.Equal(t, severity.SeverityWarning, w.Severity)
	assert.Equal(t, map[string]any{
		"dropped":     "https://b.example.com/api",
		"kept":        "https://a.example.com/api",
		"first_file":  "base.yaml",
		"second_file": "second.yaml",
	}, w.Context)
}

func TestNewRelativeRefsRebasedWarning(t *testing.T) {
	tests := []struct {
		name        string
		count       int
		wantMessage string
	}{
		{
			name:  "one reference",
			count: 1,
			wantMessage: "second.yaml has no $self of its own, so its relative reference './shared.yaml#/Pet' " +
				"now resolves against the $self 'https://a.example.com/api' the joined document keeps from base.yaml: " +
				"resolve or rebase it before joining",
		},
		{
			name:  "several references",
			count: 3,
			wantMessage: "second.yaml has no $self of its own, so its 3 relative references (the first is './shared.yaml#/Pet') " +
				"now resolve against the $self 'https://a.example.com/api' the joined document keeps from base.yaml: " +
				"resolve or rebase them before joining",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := NewRelativeRefsRebasedWarning("./shared.yaml#/Pet", tt.count, "https://a.example.com/api", "base.yaml", "second.yaml")

			assert.Equal(t, WarnRelativeRefsRebased, w.Category)
			assert.Equal(t, "$self", w.Path)
			assert.Equal(t, tt.wantMessage, w.Message)
			assert.Equal(t, "second.yaml", w.SourceFile)
			assert.Zero(t, w.Line)
			assert.Equal(t, severity.SeverityWarning, w.Severity)
			assert.Equal(t, map[string]any{
				"example":     "./shared.yaml#/Pet",
				"count":       tt.count,
				"kept":        "https://a.example.com/api",
				"first_file":  "base.yaml",
				"second_file": "second.yaml",
			}, w.Context)
		})
	}
}

func TestNewSameRelativeSelfWarning(t *testing.T) {
	tests := []struct {
		name        string
		count       int
		wantMessage string
	}{
		{
			name:  "one reference",
			count: 1,
			wantMessage: "second.yaml states the same relative $self 'base.yaml' as base1.yaml, which names a base only with " +
				"where each document was fetched from, so its relative reference './shared.yaml#/Ok' may resolve elsewhere " +
				"in the joined document: resolve or rebase it before joining",
		},
		{
			name:  "several references",
			count: 2,
			wantMessage: "second.yaml states the same relative $self 'base.yaml' as base1.yaml, which names a base only with " +
				"where each document was fetched from, so its 2 relative references (the first is './shared.yaml#/Ok') may " +
				"resolve elsewhere in the joined document: resolve or rebase them before joining",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := NewSameRelativeSelfWarning("./shared.yaml#/Ok", tt.count, "base.yaml", "base1.yaml", "second.yaml")

			assert.Equal(t, WarnRelativeRefsRebased, w.Category)
			assert.Equal(t, "$self", w.Path)
			assert.Equal(t, tt.wantMessage, w.Message)
			assert.Equal(t, "second.yaml", w.SourceFile)
			assert.Equal(t, severity.SeverityWarning, w.Severity)
			assert.Equal(t, map[string]any{
				"example":     "./shared.yaml#/Ok",
				"count":       tt.count,
				"kept":        "base.yaml",
				"first_file":  "base1.yaml",
				"second_file": "second.yaml",
			}, w.Context)
		})
	}
}

func TestNewUnrecognizedKeysDroppedWarning(t *testing.T) {
	tests := []struct {
		name        string
		keys        []string
		object      string
		wantPath    string
		wantMessage string
	}{
		{
			name:     "one key on the root",
			keys:     []string{"foo"},
			object:   "the document root",
			wantPath: "foo",
			wantMessage: "unrecognized key 'foo' on the document root of second.yaml is not kept: " +
				"the joined document carries only specification extensions (keys beginning x-)",
		},
		{
			name:     "several keys on components",
			keys:     []string{"alpha", "beta"},
			object:   "components",
			wantPath: "components.alpha",
			wantMessage: "unrecognized keys 'alpha', 'beta' on components of second.yaml are not kept: " +
				"the joined document carries only specification extensions (keys beginning x-)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := NewUnrecognizedKeysDroppedWarning(tt.keys, tt.object, tt.wantPath, "second.yaml", 4, 1)

			assert.Equal(t, WarnUnrecognizedKeysDropped, w.Category)
			assert.Equal(t, tt.wantPath, w.Path)
			assert.Equal(t, tt.wantMessage, w.Message)
			assert.Equal(t, "second.yaml", w.SourceFile)
			assert.Equal(t, 4, w.Line)
			assert.Equal(t, 1, w.Column)
			assert.Equal(t, severity.SeverityWarning, w.Severity)
			assert.Equal(t, map[string]any{
				"keys":   tt.keys,
				"object": tt.object,
			}, w.Context)
		})
	}
}

func TestNewSchemesNotStatedWarning(t *testing.T) {
	tests := []struct {
		name        string
		keys        []string
		wantMessage string
	}{
		{
			name: "one path",
			keys: []string{"/b"},
			wantMessage: "the schemes of second.yaml (http, ws) are not stated on the operations of path '/b', since it is a $ref to " +
				"a path item outside the document's paths: those operations are served over the scheme the joined document is fetched with",
		},
		{
			name: "several paths",
			keys: []string{"/a", "/b"},
			wantMessage: "the schemes of second.yaml (http, ws) are not stated on the operations of paths '/a', '/b', since each is a $ref to " +
				"a path item outside the document's paths: those operations are served over the scheme the joined document is fetched with",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newSchemesNotStatedWarning("second.yaml", []string{"http", "ws"}, tt.keys)

			assert.Equal(t, WarnSchemesPerOperation, w.Category)
			assert.Equal(t, "schemes", w.Path)
			assert.Equal(t, tt.wantMessage, w.Message)
			assert.Equal(t, "second.yaml", w.SourceFile)
			assert.Equal(t, severity.SeverityWarning, w.Severity)
			assert.Equal(t, map[string]any{"schemes": []string{"http", "ws"}, "paths": tt.keys}, w.Context)
		})
	}
}

func TestNewPathServersDroppedWarning(t *testing.T) {
	tests := []struct {
		name        string
		objects     []string
		wantMessage string
	}{
		{
			name:    "one object",
			objects: []string{"paths./p"},
			wantMessage: "x-servers on paths./p of one.yaml is not kept: /v1 is now part of the path key, " +
				"and the list cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url",
		},
		{
			name:    "several objects",
			objects: []string{"paths./p", "paths./p.get"},
			wantMessage: "x-servers on paths./p, paths./p.get of one.yaml are not kept: /v1 is now part of the path keys, " +
				"and the lists cannot follow it, which takes a list of Server Objects where /v1 can be taken off the end of the path of every url",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newPathServersDroppedWarning("one.yaml", "/v1", tt.objects)

			assert.Equal(t, WarnPathServersDropped, w.Category)
			assert.Equal(t, "paths./p", w.Path)
			assert.Equal(t, tt.wantMessage, w.Message)
			assert.Equal(t, "one.yaml", w.SourceFile)
			assert.Zero(t, w.Line)
			assert.Equal(t, severity.SeverityWarning, w.Severity)
			assert.Equal(t, map[string]any{"prefix": "/v1", "objects": tt.objects}, w.Context)
		})
	}
}

func TestNewServersExtensionDroppedWarning(t *testing.T) {
	w := newServersExtensionDroppedWarning([]string{"first.yaml", "second.yaml"})

	assert.Equal(t, WarnServersExtensionDropped, w.Category)
	assert.Equal(t, "x-servers", w.Path)
	assert.Equal(t, "x-servers on the document root of first.yaml, second.yaml is not kept: "+
		"the joined document keeps x-servers only from the documents with paths, and only when every one of them "+
		"states the same list and the join leaves where they are served as written", w.Message)
	assert.Equal(t, "first.yaml", w.SourceFile)
	assert.Equal(t, severity.SeverityWarning, w.Severity)
	assert.Equal(t, map[string]any{"documents": []string{"first.yaml", "second.yaml"}}, w.Context)
}
