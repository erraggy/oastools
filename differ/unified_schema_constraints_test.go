package differ

import (
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDiffSchemaNumericConstraintsUnified tests numeric constraint comparison
func TestDiffSchemaNumericConstraintsUnified(t *testing.T) {
	tests := []struct {
		name          string
		source        *parser.Schema
		target        *parser.Schema
		mode          DiffMode
		expectedCount int
		checkPath     string
		checkSeverity *Severity
	}{
		{
			name: "multipleOf changed to one of its multiples",
			source: &parser.Schema{
				MultipleOf: new(5.0),
			},
			target: &parser.Schema{
				MultipleOf: new(10.0),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.multipleOf",
			checkSeverity: new(SeverityError),
		},
		{
			name: "maximum tightened (lowered) - error",
			source: &parser.Schema{
				Maximum: new(100.0),
			},
			target: &parser.Schema{
				Maximum: new(50.0),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.maximum",
			checkSeverity: new(SeverityError),
		},
		{
			name: "maximum relaxed (raised) - warning",
			source: &parser.Schema{
				Maximum: new(50.0),
			},
			target: &parser.Schema{
				Maximum: new(100.0),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.maximum",
			checkSeverity: new(SeverityWarning),
		},
		{
			name: "maximum added - error",
			source: &parser.Schema{
				Maximum: nil,
			},
			target: &parser.Schema{
				Maximum: new(100.0),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.maximum",
			checkSeverity: new(SeverityError),
		},
		{
			name: "minimum tightened (raised) - error",
			source: &parser.Schema{
				Minimum: new(10.0),
			},
			target: &parser.Schema{
				Minimum: new(20.0),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.minimum",
			checkSeverity: new(SeverityError),
		},
		{
			name: "minimum relaxed (lowered) - warning",
			source: &parser.Schema{
				Minimum: new(20.0),
			},
			target: &parser.Schema{
				Minimum: new(10.0),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.minimum",
			checkSeverity: new(SeverityWarning),
		},
		{
			name: "minimum added - error",
			source: &parser.Schema{
				Minimum: nil,
			},
			target: &parser.Schema{
				Minimum: new(10.0),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.minimum",
			checkSeverity: new(SeverityError),
		},
		{
			name: "no changes",
			source: &parser.Schema{
				Minimum: new(10.0),
				Maximum: new(100.0),
			},
			target: &parser.Schema{
				Minimum: new(10.0),
				Maximum: new(100.0),
			},
			mode:          ModeBreaking,
			expectedCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := New()
			d.Mode = tt.mode
			d.at = position{fixed: sent}
			result := &DiffResult{}

			d.diffSchemaNumericConstraintsUnified(tt.source, tt.target, docpath.RouteOf("test"), result)

			require.Len(t, result.Changes, tt.expectedCount)

			if tt.checkPath != "" && tt.expectedCount > 0 {
				found := false
				for _, c := range result.Changes {
					if c.Path == tt.checkPath {
						found = true
						if tt.checkSeverity != nil {
							assert.Equal(t, *tt.checkSeverity, c.Severity, "unexpected severity for path %s", c.Path)
						}
						break
					}
				}
				assert.True(t, found, "Expected change at path %s not found", tt.checkPath)
			}
		})
	}
}

// TestDiffSchemaStringConstraintsUnified tests string constraint comparison
func TestDiffSchemaStringConstraintsUnified(t *testing.T) {
	tests := []struct {
		name          string
		source        *parser.Schema
		target        *parser.Schema
		mode          DiffMode
		expectedCount int
		checkPath     string
		checkSeverity *Severity
	}{
		{
			name: "maxLength tightened (lowered) - error",
			source: &parser.Schema{
				MaxLength: new(100),
			},
			target: &parser.Schema{
				MaxLength: new(50),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.maxLength",
			checkSeverity: new(SeverityError),
		},
		{
			name: "maxLength relaxed (raised) - warning",
			source: &parser.Schema{
				MaxLength: new(50),
			},
			target: &parser.Schema{
				MaxLength: new(100),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.maxLength",
			checkSeverity: new(SeverityWarning),
		},
		{
			name: "maxLength added - error",
			source: &parser.Schema{
				MaxLength: nil,
			},
			target: &parser.Schema{
				MaxLength: new(100),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.maxLength",
			checkSeverity: new(SeverityError),
		},
		{
			name: "minLength tightened (raised) - error",
			source: &parser.Schema{
				MinLength: new(5),
			},
			target: &parser.Schema{
				MinLength: new(10),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.minLength",
			checkSeverity: new(SeverityError),
		},
		{
			name: "minLength relaxed (lowered) - warning",
			source: &parser.Schema{
				MinLength: new(10),
			},
			target: &parser.Schema{
				MinLength: new(5),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.minLength",
			checkSeverity: new(SeverityWarning),
		},
		{
			name: "minLength added - error",
			source: &parser.Schema{
				MinLength: nil,
			},
			target: &parser.Schema{
				MinLength: new(5),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.minLength",
			checkSeverity: new(SeverityError),
		},
		{
			name: "pattern added - error",
			source: &parser.Schema{
				Pattern: "",
			},
			target: &parser.Schema{
				Pattern: "^[a-z]+$",
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.pattern",
			checkSeverity: new(SeverityError),
		},
		{
			name: "pattern changed - error",
			source: &parser.Schema{
				Pattern: "^[a-z]+$",
			},
			target: &parser.Schema{
				Pattern: "^[a-zA-Z]+$",
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.pattern",
			checkSeverity: new(SeverityError),
		},
		{
			name: "pattern removed",
			source: &parser.Schema{
				Pattern: "^[a-z]+$",
			},
			target: &parser.Schema{
				Pattern: "",
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.pattern",
		},
		{
			name: "no changes",
			source: &parser.Schema{
				MinLength: new(5),
				MaxLength: new(100),
				Pattern:   "^[a-z]+$",
			},
			target: &parser.Schema{
				MinLength: new(5),
				MaxLength: new(100),
				Pattern:   "^[a-z]+$",
			},
			mode:          ModeBreaking,
			expectedCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := New()
			d.Mode = tt.mode
			d.at = position{fixed: sent}
			result := &DiffResult{}

			d.diffSchemaStringConstraintsUnified(tt.source, tt.target, docpath.RouteOf("test"), result)

			require.Len(t, result.Changes, tt.expectedCount)

			if tt.checkPath != "" && tt.expectedCount > 0 {
				found := false
				for _, c := range result.Changes {
					if c.Path == tt.checkPath {
						found = true
						if tt.checkSeverity != nil {
							assert.Equal(t, *tt.checkSeverity, c.Severity, "unexpected severity for path %s", c.Path)
						}
						break
					}
				}
				assert.True(t, found, "Expected change at path %s not found", tt.checkPath)
			}
		})
	}
}

// TestDiffSchemaArrayConstraintsUnified tests array constraint comparison
func TestDiffSchemaArrayConstraintsUnified(t *testing.T) {
	tests := []struct {
		name          string
		source        *parser.Schema
		target        *parser.Schema
		mode          DiffMode
		expectedCount int
		checkPath     string
		checkSeverity *Severity
	}{
		{
			name: "maxItems tightened (lowered) - error",
			source: &parser.Schema{
				MaxItems: new(100),
			},
			target: &parser.Schema{
				MaxItems: new(50),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.maxItems",
			checkSeverity: new(SeverityError),
		},
		{
			name: "maxItems relaxed (raised) - warning",
			source: &parser.Schema{
				MaxItems: new(50),
			},
			target: &parser.Schema{
				MaxItems: new(100),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.maxItems",
			checkSeverity: new(SeverityWarning),
		},
		{
			name: "maxItems added - error",
			source: &parser.Schema{
				MaxItems: nil,
			},
			target: &parser.Schema{
				MaxItems: new(100),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.maxItems",
			checkSeverity: new(SeverityError),
		},
		{
			name: "minItems tightened (raised) - error",
			source: &parser.Schema{
				MinItems: new(5),
			},
			target: &parser.Schema{
				MinItems: new(10),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.minItems",
			checkSeverity: new(SeverityError),
		},
		{
			name: "minItems relaxed (lowered) - warning",
			source: &parser.Schema{
				MinItems: new(10),
			},
			target: &parser.Schema{
				MinItems: new(5),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.minItems",
			checkSeverity: new(SeverityWarning),
		},
		{
			name: "minItems added - error",
			source: &parser.Schema{
				MinItems: nil,
			},
			target: &parser.Schema{
				MinItems: new(5),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.minItems",
			checkSeverity: new(SeverityError),
		},
		{
			name: "uniqueItems enabled - error",
			source: &parser.Schema{
				UniqueItems: false,
			},
			target: &parser.Schema{
				UniqueItems: true,
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.uniqueItems",
			checkSeverity: new(SeverityError),
		},
		{
			name: "uniqueItems disabled - warning",
			source: &parser.Schema{
				UniqueItems: true,
			},
			target: &parser.Schema{
				UniqueItems: false,
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.uniqueItems",
			checkSeverity: new(SeverityWarning),
		},
		{
			name: "no changes",
			source: &parser.Schema{
				MinItems:    new(5),
				MaxItems:    new(100),
				UniqueItems: true,
			},
			target: &parser.Schema{
				MinItems:    new(5),
				MaxItems:    new(100),
				UniqueItems: true,
			},
			mode:          ModeBreaking,
			expectedCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := New()
			d.Mode = tt.mode
			d.at = position{fixed: sent}
			result := &DiffResult{}

			d.diffSchemaArrayConstraintsUnified(tt.source, tt.target, docpath.RouteOf("test"), result)

			require.Len(t, result.Changes, tt.expectedCount)

			if tt.checkPath != "" && tt.expectedCount > 0 {
				found := false
				for _, c := range result.Changes {
					if c.Path == tt.checkPath {
						found = true
						if tt.checkSeverity != nil {
							assert.Equal(t, *tt.checkSeverity, c.Severity, "unexpected severity for path %s", c.Path)
						}
						break
					}
				}
				assert.True(t, found, "Expected change at path %s not found", tt.checkPath)
			}
		})
	}
}

// TestDiffSchemaObjectConstraintsUnified tests object constraint comparison
func TestDiffSchemaObjectConstraintsUnified(t *testing.T) {
	tests := []struct {
		name          string
		source        *parser.Schema
		target        *parser.Schema
		mode          DiffMode
		expectedCount int
		checkPath     string
		checkSeverity *Severity
	}{
		{
			name: "maxProperties tightened (lowered) - error",
			source: &parser.Schema{
				MaxProperties: new(100),
			},
			target: &parser.Schema{
				MaxProperties: new(50),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.maxProperties",
			checkSeverity: new(SeverityError),
		},
		{
			name: "maxProperties relaxed (raised) - warning",
			source: &parser.Schema{
				MaxProperties: new(50),
			},
			target: &parser.Schema{
				MaxProperties: new(100),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.maxProperties",
			checkSeverity: new(SeverityWarning),
		},
		{
			name: "maxProperties added - error",
			source: &parser.Schema{
				MaxProperties: nil,
			},
			target: &parser.Schema{
				MaxProperties: new(100),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.maxProperties",
			checkSeverity: new(SeverityError),
		},
		{
			name: "minProperties tightened (raised) - error",
			source: &parser.Schema{
				MinProperties: new(5),
			},
			target: &parser.Schema{
				MinProperties: new(10),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.minProperties",
			checkSeverity: new(SeverityError),
		},
		{
			name: "minProperties relaxed (lowered) - warning",
			source: &parser.Schema{
				MinProperties: new(10),
			},
			target: &parser.Schema{
				MinProperties: new(5),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.minProperties",
			checkSeverity: new(SeverityWarning),
		},
		{
			name: "minProperties added - error",
			source: &parser.Schema{
				MinProperties: nil,
			},
			target: &parser.Schema{
				MinProperties: new(5),
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.minProperties",
			checkSeverity: new(SeverityError),
		},
		{
			name: "no changes",
			source: &parser.Schema{
				MinProperties: new(5),
				MaxProperties: new(100),
			},
			target: &parser.Schema{
				MinProperties: new(5),
				MaxProperties: new(100),
			},
			mode:          ModeBreaking,
			expectedCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := New()
			d.Mode = tt.mode
			d.at = position{fixed: sent}
			result := &DiffResult{}

			d.diffSchemaObjectConstraintsUnified(tt.source, tt.target, docpath.RouteOf("test"), result)

			require.Len(t, result.Changes, tt.expectedCount)

			if tt.checkPath != "" && tt.expectedCount > 0 {
				found := false
				for _, c := range result.Changes {
					if c.Path == tt.checkPath {
						found = true
						if tt.checkSeverity != nil {
							assert.Equal(t, *tt.checkSeverity, c.Severity, "unexpected severity for path %s", c.Path)
						}
						break
					}
				}
				assert.True(t, found, "Expected change at path %s not found", tt.checkPath)
			}
		})
	}
}

// TestDiffSchemaRequiredFieldsUnified tests required fields comparison
func TestDiffSchemaRequiredFieldsUnified(t *testing.T) {
	tests := []struct {
		name          string
		source        *parser.Schema
		target        *parser.Schema
		mode          DiffMode
		expectedCount int
	}{
		{
			name: "required field added - error",
			source: &parser.Schema{
				Required: []string{},
			},
			target: &parser.Schema{
				Required: []string{"name"},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
		},
		{
			name: "required field removed - info",
			source: &parser.Schema{
				Required: []string{"name"},
			},
			target: &parser.Schema{
				Required: []string{},
			},
			mode:          ModeBreaking,
			expectedCount: 1,
		},
		{
			name: "multiple required changes",
			source: &parser.Schema{
				Required: []string{"name", "age"},
			},
			target: &parser.Schema{
				Required: []string{"name", "email"},
			},
			mode:          ModeBreaking,
			expectedCount: 2, // age removed, email added
		},
		{
			name: "no changes",
			source: &parser.Schema{
				Required: []string{"name", "email"},
			},
			target: &parser.Schema{
				Required: []string{"name", "email"},
			},
			mode:          ModeBreaking,
			expectedCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := New()
			d.Mode = tt.mode
			d.at = position{fixed: sent}
			result := &DiffResult{}

			d.diffSchemaRequiredFieldsUnified(tt.source, tt.target, docpath.RouteOf("test"), result)

			assert.Len(t, result.Changes, tt.expectedCount)
		})
	}
}

// TestDiffSchemaOASFieldsUnified tests OAS-specific field comparison
func TestDiffSchemaOASFieldsUnified(t *testing.T) {
	tests := []struct {
		name          string
		source        *parser.Schema
		target        *parser.Schema
		mode          DiffMode
		expectedCount int
		checkPath     string
		checkSeverity *Severity
	}{
		{
			name: "nullable removed - error",
			source: &parser.Schema{
				Nullable: true,
			},
			target: &parser.Schema{
				Nullable: false,
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.nullable",
			checkSeverity: new(SeverityError),
		},
		{
			name: "nullable added - warning",
			source: &parser.Schema{
				Nullable: false,
			},
			target: &parser.Schema{
				Nullable: true,
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.nullable",
			checkSeverity: new(SeverityWarning),
		},
		{
			name: "readOnly changed",
			source: &parser.Schema{
				ReadOnly: false,
			},
			target: &parser.Schema{
				ReadOnly: true,
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.readOnly",
			checkSeverity: new(SeverityError),
		},
		{
			name: "writeOnly changed",
			source: &parser.Schema{
				WriteOnly: false,
			},
			target: &parser.Schema{
				WriteOnly: true,
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.writeOnly",
			checkSeverity: new(SeverityWarning),
		},
		{
			name: "deprecated enabled - warning",
			source: &parser.Schema{
				Deprecated: false,
			},
			target: &parser.Schema{
				Deprecated: true,
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.deprecated",
			checkSeverity: new(SeverityWarning),
		},
		{
			name: "deprecated disabled - info",
			source: &parser.Schema{
				Deprecated: true,
			},
			target: &parser.Schema{
				Deprecated: false,
			},
			mode:          ModeBreaking,
			expectedCount: 1,
			checkPath:     "test.deprecated",
			checkSeverity: new(SeverityInfo),
		},
		{
			name: "no changes",
			source: &parser.Schema{
				Nullable:   true,
				ReadOnly:   false,
				WriteOnly:  false,
				Deprecated: false,
			},
			target: &parser.Schema{
				Nullable:   true,
				ReadOnly:   false,
				WriteOnly:  false,
				Deprecated: false,
			},
			mode:          ModeBreaking,
			expectedCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := New()
			d.Mode = tt.mode
			d.at = position{fixed: sent}
			result := &DiffResult{}

			d.diffSchemaOASFieldsUnified(tt.source, tt.target, docpath.RouteOf("test"), result)

			require.Len(t, result.Changes, tt.expectedCount)

			if tt.checkPath != "" && tt.expectedCount > 0 {
				found := false
				for _, c := range result.Changes {
					if c.Path == tt.checkPath {
						found = true
						if tt.checkSeverity != nil {
							assert.Equal(t, *tt.checkSeverity, c.Severity, "unexpected severity for path %s", c.Path)
						}
						break
					}
				}
				assert.True(t, found, "Expected change at path %s not found", tt.checkPath)
			}
		})
	}
}
