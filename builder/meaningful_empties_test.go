package builder

import (
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A document with schemas and no operations is how a shared component library
// is written. OAS 3.0 requires `paths` on it; from 3.1 the field is optional.
func TestBuildOAS3_PathsWithNoOperations(t *testing.T) {
	type Pet struct {
		Name string `json:"name"`
	}

	tests := []struct {
		name      string
		version   parser.OASVersion
		wantPaths bool
	}{
		{name: "3.0.3 writes an empty paths object", version: parser.OASVersion303, wantPaths: true},
		{name: "3.0.4 writes an empty paths object", version: parser.OASVersion304, wantPaths: true},
		{name: "3.1.0 leaves paths out", version: parser.OASVersion310, wantPaths: false},
		{name: "3.2.0 leaves paths out", version: parser.OASVersion320, wantPaths: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := New(tt.version).SetTitle("Library").SetVersion("1.0.0")
			b.RegisterType(Pet{})

			asYAML, err := b.MarshalYAML()
			require.NoError(t, err)
			asJSON, err := b.MarshalJSON()
			require.NoError(t, err)

			for format, data := range map[string][]byte{"yaml": asYAML, "json": asJSON} {
				result, err := parser.New().ParseBytes(data)
				require.NoError(t, err, format)
				assert.Empty(t, result.Errors, format)
				doc, ok := result.OAS3Document()
				require.True(t, ok, format)
				if tt.wantPaths {
					assert.NotNil(t, doc.Paths, format)
				} else {
					assert.Nil(t, doc.Paths, format)
				}
				assert.Empty(t, doc.Paths, format)
			}
		})
	}
}

func TestBuildOAS2_PathsWithNoOperations(t *testing.T) {
	type Pet struct {
		Name string `json:"name"`
	}
	b := New(parser.OASVersion20).SetTitle("Library").SetVersion("1.0.0")
	b.RegisterType(Pet{})

	asYAML, err := b.MarshalYAML()
	require.NoError(t, err)
	asJSON, err := b.MarshalJSON()
	require.NoError(t, err)

	for format, data := range map[string][]byte{"yaml": asYAML, "json": asJSON} {
		result, err := parser.New().ParseBytes(data)
		require.NoError(t, err, format)
		assert.Empty(t, result.Errors, format)
		doc, ok := result.OAS2Document()
		require.True(t, ok, format)
		assert.NotNil(t, doc.Paths, format)
		assert.Empty(t, doc.Paths, format)
	}
}
