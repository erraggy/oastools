package fixer

import (
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/pathutil"
)

// templateParameterNames returns the parameter names of a path template, each
// once, in sorted order.
// e.g., "/pets/{petId}/owners/{ownerId}" -> ["ownerId", "petId"]
func templateParameterNames(pathPattern string) []string {
	matches := pathutil.PathParamRegex.FindAllStringSubmatchIndex(pathPattern, -1)
	if len(matches) == 0 {
		return nil
	}
	names := make([]string, 0, len(matches))
	for _, match := range matches {
		names = append(names, pathPattern[match[2]:match[3]])
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// inferParameterType returns the inferred type and format for a parameter name.
// Returns (type, format) where format may be empty.
//
// Inference rules:
//   - Names ending in "id", "Id", or "ID" -> ("integer", "")
//   - Names containing "uuid" or "guid" (case-insensitive) -> ("string", "uuid")
//   - All other names -> ("string", "")
func inferParameterType(paramName string) (string, string) {
	nameLower := strings.ToLower(paramName)

	// Check for UUID/GUID pattern
	if strings.Contains(nameLower, "uuid") || strings.Contains(nameLower, "guid") {
		return "string", "uuid"
	}

	// Check for ID suffix (case-sensitive patterns)
	if strings.HasSuffix(paramName, "id") ||
		strings.HasSuffix(paramName, "Id") ||
		strings.HasSuffix(paramName, "ID") {
		return "integer", ""
	}

	// Default to string
	return "string", ""
}
