package fixer

import (
	"errors"

	"github.com/erraggy/oastools/parser"
)

// dropResolvedErrors leaves in result.ParseErrors the errors that are still true
// of doc, the document the fixes were written to. A fix can resolve an error of
// the parser's structure check, and renaming or removing one thing can change
// which others the check reports, so the check is run again instead of guessing
// from the fixes. Any other error is one the caller added, and stays.
func (f *Fixer) dropResolvedErrors(doc any, result *FixResult) {
	if !result.HasFixes() || !hasStructureError(result.ParseErrors) {
		return
	}
	source := result.ParseErrors
	fixed := parser.ParseResult{Document: doc, Version: result.SourceVersion, OASVersion: result.SourceOASVersion}
	found := fixed.StructureErrors()

	// The errors the check has about the document as a whole are of no type of
	// their own, so those are known by their text.
	stillFound := make(map[string]bool, len(found))
	for _, err := range found {
		stillFound[err.Error()] = true
	}
	remaining := make([]error, 0, len(found))
	for _, err := range source {
		if !isStructureError(err) && !stillFound[err.Error()] {
			remaining = append(remaining, err)
		}
	}
	result.ParseErrors = append(remaining, found...)
	if f.DryRun {
		// The document handed on is the one given, which has them all.
		result.sourceErrors = source
	}
}

// hasStructureError reports whether errs holds an error a fix can resolve. None
// does when the document was parsed without the structure check, and then the
// fixer does not run it either.
func hasStructureError(errs []error) bool {
	for _, err := range errs {
		if isStructureError(err) {
			return true
		}
	}
	return false
}

// isStructureError reports whether err is an error of the structure check about
// something under paths or webhooks, or the one that counts those not listed.
// The check's other errors are about the root and the Info Object, which no fix
// writes to.
func isStructureError(err error) bool {
	if _, ok := errors.AsType[*parser.StructureError](err); ok {
		return true
	}
	_, ok := errors.AsType[*parser.OmittedStructureErrors](err)
	return ok
}
