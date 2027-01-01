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
// from the fixes. Any other error stays as it was handed over.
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

	// What the check finds now takes the place of what it found then. Every other
	// error the source lists stays where it was: the check's own about the document
	// as a whole, which no fix resolves and which are of no type of their own, and
	// the caller's, which can have the same text as one of those.
	wasListed := func(err error) bool {
		if !omitsErrors(source) {
			return true
		}
		return slices.ContainsFunc(source, func(listed error) bool { return listed.Error() == err.Error() })
	}
	remaining := make([]error, 0, len(source))
	replaced := false
	for _, err := range source {
		if !isStructureError(err) {
			remaining = append(remaining, err)
			continue
		}
		if replaced {
			continue
		}
		replaced = true
		for _, err := range fixed.StructureErrors() {
			// One about the document as a whole is in the source already, unless
			// the source only counted it and the fixes made room for it.
			if isStructureError(err) || !wasListed(err) {
				remaining = append(remaining, err)
			}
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
// The check's other errors are about the root and the Info Object, and no fix
// resolves one. An error the caller wrapped one in says more than that one, and is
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

// omitsErrors reports whether errs leaves out some of what the structure check
// found, because there was more than it lists.
func omitsErrors(errs []error) bool {
	return slices.ContainsFunc(errs, func(err error) bool {
		_, ok := errors.AsType[*parser.OmittedStructureErrors](err)
		return ok
	})
}
