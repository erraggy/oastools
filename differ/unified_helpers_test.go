package differ

import (
	"fmt"
	"testing"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestIsErrorCode_Extended tests additional error code detection scenarios
func TestIsErrorCode_Extended(t *testing.T) {
	tests := []struct {
		code     string
		expected bool
	}{
		// 4xx codes
		{"400", true},
		{"401", true},
		{"403", true},
		{"404", true},
		{"405", true},
		{"429", true},
		{"499", true},

		// 5xx codes
		{"500", true},
		{"501", true},
		{"502", true},
		{"503", true},
		{"504", true},
		{"599", true},

		// 2xx codes are not error codes
		{"200", false},
		{"201", false},
		{"204", false},
		{"299", false},

		// 3xx codes are not error codes
		{"300", false},
		{"301", false},
		{"302", false},
		{"304", false},
		{"399", false},

		// 1xx codes are not error codes
		{"100", false},
		{"101", false},
		{"199", false},

		// String-based prefix matching (e.g., "4xx", "5XX")
		{"4xx", true},
		{"4XX", true},
		{"5xx", true},
		{"5XX", true},

		// Non-numeric codes that don't start with 4 or 5
		{"default", false},
		{"xxx", false},
		{"2XX", false},
		{"3xx", false},
		{"1xx", false},
	}

	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			got := isErrorCode(tt.code)
			assert.Equal(t, tt.expected, got)
		})
	}
}

// TestIsSuccessCode_Extended tests additional success code detection scenarios
func TestIsSuccessCode_Extended(t *testing.T) {
	tests := []struct {
		code     string
		expected bool
	}{
		// 2xx codes are success codes
		{"200", true},
		{"201", true},
		{"202", true},
		{"204", true},
		{"206", true},
		{"299", true},

		// String-based prefix matching
		{"2xx", true},
		{"2XX", true},

		// Non-2xx codes are not success codes
		{"100", false},
		{"199", false},
		{"300", false},
		{"301", false},
		{"400", false},
		{"404", false},
		{"500", false},
		{"default", false},
		{"xxx", false},
	}

	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			got := isSuccessCode(tt.code)
			assert.Equal(t, tt.expected, got)
		})
	}
}

// TestSeverityWithRule_SimpleMode tests that simple mode returns zero severity
func TestSeverityWithRule_SimpleMode(t *testing.T) {
	d := New()
	d.Mode = ModeSimple

	sev, ignore := d.severityWithRule(SeverityError, RuleKey{Category: CategorySchema, ChangeType: ChangeTypeModified})

	assert.Equal(t, Severity(0), sev)
	assert.False(t, ignore, "Expected ignore=false in simple mode")
}

// TestSeverityWithRule_BreakingMode tests that breaking mode returns appropriate severity
func TestSeverityWithRule_BreakingMode(t *testing.T) {
	d := New()
	d.Mode = ModeBreaking

	sev, ignore := d.severityWithRule(SeverityError, RuleKey{Category: CategorySchema, ChangeType: ChangeTypeModified})

	assert.Equal(t, SeverityError, sev)
	assert.False(t, ignore, "Expected ignore=false without ignore rule")
}

// TestAddChange tests the addChange helper method
func TestAddChange(t *testing.T) {
	t.Run("simple mode does not add severity", func(t *testing.T) {
		d := New()
		d.Mode = ModeSimple
		result := &DiffResult{}

		d.addChange(result, docpath.RouteOf("test.path"), ChangeTypeModified, CategorySchema, SeverityError, "old", "new", "test message")

		require.Len(t, result.Changes, 1)
		assert.Equal(t, Severity(0), result.Changes[0].Severity)
	})

	t.Run("breaking mode adds severity", func(t *testing.T) {
		d := New()
		d.Mode = ModeBreaking
		result := &DiffResult{}

		d.addChange(result, docpath.RouteOf("test.path"), ChangeTypeModified, CategorySchema, SeverityError, "old", "new", "test message")

		require.Len(t, result.Changes, 1)
		assert.Equal(t, SeverityError, result.Changes[0].Severity)
	})
}

// TestIsCompatibleTypeChange_Extended tests additional type compatibility cases
func TestIsCompatibleTypeChange_Extended(t *testing.T) {
	tests := []struct {
		oldType  string
		newType  string
		expected bool
	}{
		// integer to number is compatible (widening)
		{"integer", "number", true},

		// All other combinations are not compatible
		{"number", "integer", false},
		{"string", "integer", false},
		{"string", "number", false},
		{"boolean", "string", false},
		{"array", "object", false},
		{"integer", "string", false},
		{"number", "string", false},
		{"", "string", false},
		{"string", "", false},
		{"object", "array", false},
		{"null", "string", false},
	}

	for _, tt := range tests {
		name := fmt.Sprintf("%s_to_%s", tt.oldType, tt.newType)
		if tt.oldType == "" {
			name = fmt.Sprintf("empty_to_%s", tt.newType)
		}
		if tt.newType == "" {
			name = fmt.Sprintf("%s_to_empty", tt.oldType)
		}
		t.Run(name, func(t *testing.T) {
			got := isCompatibleTypeChange(tt.oldType, tt.newType)
			assert.Equal(t, tt.expected, got)
		})
	}
}
