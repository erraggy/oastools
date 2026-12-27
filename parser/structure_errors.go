package parser

import (
	"fmt"

	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/internal/stringutil"
)

// An author chooses how many structure errors a document has and how long the
// path to each is, so what the check keeps is bounded in both, as it is for
// values of the wrong type (maxTypeFaults).
const (
	// maxStructureErrors is how many structure errors are listed. The rest are
	// only counted.
	maxStructureErrors = issuecap.DefaultMax
	// maxStructureErrorBytes is about how much the listed errors may hold.
	maxStructureErrorBytes = issuecap.DefaultMaxBytes
)

// structureErrorList collects what the structure check finds. The check visits a
// document in one order on every run, so the errors kept are the first found.
type structureErrorList struct {
	list   []error
	keeper issuecap.Keeper[error]
}

// add reports an error.
func (e *structureErrorList) add(err error) {
	if e.keeper.Size == nil {
		e.keeper = issuecap.Keeper[error]{Max: maxStructureErrors, MaxBytes: maxStructureErrorBytes, Size: structureErrorSize}
	}
	e.keeper.Offer(&e.list, err)
}

// listed returns the errors to report, with a last one counting any dropped.
func (e *structureErrorList) listed() []error {
	if e.list == nil {
		// Callers are given a list, never nil, as they always were.
		e.list = make([]error, 0)
	}
	if omitted := e.keeper.Finish(&e.list); omitted > 0 {
		e.list = append(e.list, fmt.Errorf("parser: %d more structure errors are not listed", omitted))
	}
	return e.list
}

// structureErrorSize is about how much memory a structure error holds: its
// message, and the path it keeps whole beside it to be matched by.
func structureErrorSize(err error) int {
	const overhead = 64
	// The check builds each error itself, so its own type says what it holds:
	// nothing here is wrapped by a caller.
	if field, ok := err.(*fieldError); ok { //nolint:errorlint // the check's own error, never wrapped
		return len(field.field) + len(field.emptyIn) + structureErrorSize(field.error)
	}
	if structure, ok := err.(*StructureError); ok { //nolint:errorlint // as above
		return len(structure.Path) + len(structure.Message) + overhead
	}
	return len(err.Error()) + overhead
}

// qp is a path as a structure error's message quotes it. A message names the
// place, and the error keeps the whole path beside it where something reads it
// (StructureError.Path, fieldError.field).
func qp(path string) string { return stringutil.QuotedPath(path) }

// qv is a value from the document as a structure error's message quotes it.
func qv(value string) string { return stringutil.Quoted(value) }
