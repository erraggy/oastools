package parser

// This file contains helper functions for equality comparison of OAS-typed fields.
// These helpers understand the OAS specification semantics for fields that use
// any types but have well-defined possible types per the spec.
// The functions mirror the patterns in deepcopy_helpers.go.

import (
	"log/slog"
	"maps"
	"reflect"
	"slices"

	"github.com/erraggy/oastools/internal/equalutil"
)

// equalsLogger is used for warnings in equality comparison functions.
// Tests can replace this with a discard logger to suppress expected warnings.
var equalsLogger = slog.Default()

// equalStringSlice compares two string slices for equality.
// Order-sensitive comparison. Nil and empty slices are considered equal.
func equalStringSlice(a, b []string) bool {
	return slices.Equal(a, b)
}

// equalAnySlice compares two []any slices for equality.
// Elements are compared as JSON values. Nil and empty slices are considered equal.
func equalAnySlice(a, b []any) bool {
	return slices.EqualFunc(a, b, equalutil.JSONEqual)
}

// equalMapStringAny compares two map[string]any maps for equality.
// Values are compared as JSON values. Nil and empty maps are considered equal.
func equalMapStringAny(a, b map[string]any) bool {
	return maps.EqualFunc(a, b, equalutil.JSONEqual)
}

// equalMapStringBool compares two map[string]bool maps for equality.
// Used for Schema.Vocabulary field. Nil and empty maps are considered equal.
func equalMapStringBool(a, b map[string]bool) bool {
	return maps.Equal(a, b)
}

// equalMapStringStringSlice compares two map[string][]string maps for equality.
// Used for Schema.DependentRequired field. Nil and empty maps are considered equal.
func equalMapStringStringSlice(a, b map[string][]string) bool {
	return maps.EqualFunc(a, b, slices.Equal)
}

// equalSchemaType handles Schema.Type which can be:
// - string (OAS 2.0, 3.0, 3.1)
// - []string (OAS 3.1+ for type arrays like ["string", "null"])
// - []any (YAML may unmarshal as []any instead of []string)
func equalSchemaType(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	switch ta := a.(type) {
	case string:
		tb, ok := b.(string)
		if !ok {
			return false
		}
		return ta == tb
	case []string:
		tb, ok := b.([]string)
		if !ok {
			return false
		}
		return equalStringSlice(ta, tb)
	case []any:
		tb, ok := b.([]any)
		if !ok {
			return false
		}
		return equalAnySlice(ta, tb)
	default:
		// Unknown type, fall back to reflect.DeepEqual
		return reflect.DeepEqual(a, b)
	}
}

// equalSchemaOrBool handles fields that can be *Schema or bool:
// - Schema.Items (OAS 3.1+: bool for additionalItems semantics)
// - Schema.AdditionalProperties
// - Schema.AdditionalItems
// - Schema.UnevaluatedItems
// - Schema.UnevaluatedProperties
func equalSchemaOrBool(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	// The bare-boolean form first, across both spellings: see boolSchemaValue.
	if av, ok := boolSchemaValue(a); ok {
		bv, ok := boolSchemaValue(b)
		return ok && av == bv
	}
	if _, ok := boolSchemaValue(b); ok {
		return false
	}

	switch ta := a.(type) {
	case *Schema:
		tb, ok := b.(*Schema)
		if !ok {
			return false
		}
		return ta.Equals(tb)
	default:
		// Unknown type, fall back to reflect.DeepEqual
		return reflect.DeepEqual(a, b)
	}
}

// equalJSONValue compares a field that holds any JSON value, such as Default,
// Example and Const, or a bool or a number, as ExclusiveMinimum does. A field
// left out (nil) equals only another left out. Nil and empty slices and maps are
// considered equal at any depth.
func equalJSONValue(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return equalutil.JSONEqualNilAsEmpty(a, b)
}

// =============================================================================
// ParseResult equality methods
// =============================================================================

// Equals compares two ParseResults for semantic equality.
// It returns true if both results represent the same OpenAPI specification,
// ignoring runtime metadata like LoadTime and SourcePath.
//
// Equality is determined by:
//   - Version and OASVersion match
//   - Document contents are structurally equal, with a number equal to the same
//     number whether it was read from YAML or from JSON (an integer above 2^53 in
//     a value such as default or an extension is rounded when read from JSON, and
//     compares as rounded)
//
// Fields explicitly NOT compared (runtime metadata):
//   - SourcePath, SourceFormat (how it was loaded)
//   - LoadTime, SourceSize (runtime metrics)
//   - Errors, Warnings (parse diagnostics)
//   - Data (raw map; Document is the canonical representation)
//   - SourceMap (debugging aid)
//   - Stats (derived from Document)
func (pr *ParseResult) Equals(other *ParseResult) bool {
	if pr == nil && other == nil {
		return true
	}
	if pr == nil || other == nil {
		return false
	}

	// Group 1: Enum fields (cheapest - single value comparison)
	if pr.OASVersion != other.OASVersion {
		return false
	}

	// Group 2: String fields
	if pr.Version != other.Version {
		return false
	}

	// Group 3: Document comparison (type switch + recursive)
	return equalDocument(pr.Document, other.Document)
}

// DocumentEquals compares only the Document field, ignoring version.
// This is useful when comparing documents that may have been converted
// between versions but should have equivalent content.
func (pr *ParseResult) DocumentEquals(other *ParseResult) bool {
	if pr == nil && other == nil {
		return true
	}
	if pr == nil || other == nil {
		return false
	}

	return equalDocument(pr.Document, other.Document)
}

// equalDocument compares two Document fields for equality.
// Handles *OAS3Document and *OAS2Document with full semantic comparison.
//
// WARNING: Unknown document types (e.g., future OAS4Document) will fall back
// to reflect.DeepEqual, which may not provide optimal comparison semantics.
// When adding support for new OAS versions, add a case here with proper Equals() method.
//
// Set equalDocumentDebug = true during development to log unknown type fallbacks.
func equalDocument(a, b any) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}

	switch docA := a.(type) {
	case *OAS3Document:
		docB, ok := b.(*OAS3Document)
		if !ok {
			return false
		}
		return docA.Equals(docB)
	case *OAS2Document:
		docB, ok := b.(*OAS2Document)
		if !ok {
			return false
		}
		return docA.Equals(docB)
	default:
		// Unknown document type - log warning and fall back to reflect.DeepEqual.
		// This should only happen with future OAS versions (e.g., OAS4).
		// When adding support for new versions, add an explicit case above.
		equalsLogger.Warn("equalDocument: unknown document type, using reflect.DeepEqual fallback",
			"type_a", reflect.TypeOf(a).String(),
			"type_b", reflect.TypeOf(b).String())
		return reflect.DeepEqual(a, b)
	}
}
