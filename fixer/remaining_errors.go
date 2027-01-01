package fixer

import (
	"errors"
	"slices"

	"github.com/erraggy/oastools/parser"
)

// dropResolvedErrors leaves in result.ParseErrors the errors that are still true
// of doc, the document the fixes were written to. A fix can resolve an error of
// the parser's structure check, and renaming or removing one thing can change
// which others the check reports, so the check is run again instead of guessing
// from the fixes. Any other error is one the caller added, and stays.
func (f *Fixer) dropResolvedErrors(doc any, result *FixResult) {
	if !result.HasFixes() || !slices.ContainsFunc(result.ParseErrors, isStructureError) {
		return
	}
	fixed := parser.ParseResult{Document: doc, Version: result.SourceVersion, OASVersion: versionOf(doc)}
	if !fixed.OASVersion.IsValid() {
		// The check has no rules to read the document by.
		return
	}
	source := result.ParseErrors
	found := fixed.StructureErrors()

	// The errors the check has about the document as a whole are of no type of
	// their own, so those are known by their text, each standing for one entry of
	// the source: a second one with that text is the caller's.
	rootErrors := make(map[string]int)
	for _, err := range found {
		if !isStructureError(err) {
			rootErrors[err.Error()]++
		}
	}
	// What the check finds now takes the place of what it found then, and an
	// error of the caller's stays before or after that as it was.
	remaining := make([]error, 0, len(found))
	replaced := false
	for _, err := range source {
		if !isStructureError(err) {
			if rootErrors[err.Error()] == 0 {
				remaining = append(remaining, err)
				continue
			}
			rootErrors[err.Error()]--
		}
		if !replaced {
			remaining = append(remaining, found...)
			replaced = true
		}
	}
	result.ParseErrors = remaining
	if f.DryRun {
		// The document handed on is the one given, which has them all.
		result.sourceErrors = source
	}
}

// versionOf is the OAS version the passes read doc by, which a parse result built
// in Go may leave out, or [parser.Unknown] when doc states one it cannot be.
func versionOf(doc any) parser.OASVersion {
	switch doc := doc.(type) {
	case *parser.OAS2Document:
		return parser.OASVersion20
	case *parser.OAS3Document:
		if doc.OASVersion == parser.OASVersion20 {
			return parser.Unknown
		}
		return doc.OASVersion
	}
	return parser.Unknown
}

// isStructureError reports whether err is an error of the structure check about
// something under paths or webhooks, or the one that counts those not listed.
// The check's other errors are about the root and the Info Object, which no fix
// writes to. An error the caller wrapped one in says more than that one, and is
// the caller's.
func isStructureError(err error) bool {
	var found error
	if structure, ok := errors.AsType[*parser.StructureError](err); ok {
		found = structure
	} else if omitted, ok := errors.AsType[*parser.OmittedStructureErrors](err); ok {
		found = omitted
	}
	return found != nil && err.Error() == found.Error()
}
