package parser

import (
	"errors"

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
	// faulted holds the positions of the values of the wrong type, or is nil
	// when there are none.
	faulted *InvalidTypePositions
	// omitted counts the errors not kept, or is nil when there are none.
	omitted *OmittedStructureErrors
}

func newStructureErrorList(faulted *InvalidTypePositions) *structureErrorList {
	return &structureErrorList{
		// Callers are given a list, never nil, as they always were.
		list:    make([]error, 0),
		keeper:  issuecap.Keeper[error]{Max: maxStructureErrors, MaxBytes: maxStructureErrorBytes, Size: structureErrorSize},
		faulted: faulted,
	}
}

// add reports an error. One that a value of the wrong type explains is dropped
// here and not from the finished list, where it would have taken the place of
// another error and been counted as one.
func (e *structureErrorList) add(err error) {
	if e.faulted != nil && e.faulted.explain(err) {
		return
	}
	if e.keeper.Wants(err) {
		e.keeper.Add(&e.list, err)
		return
	}
	if e.omitted == nil {
		e.omitted = &OmittedStructureErrors{Kinds: map[StructureErrorKind]int{}}
	}
	e.omitted.Total++
	if structure, ok := errors.AsType[*StructureError](err); ok {
		e.omitted.Kinds[structure.Kind]++
	}
}

// listed returns the errors to report, with a last one counting any not kept.
func (e *structureErrorList) listed() []error {
	if e.omitted != nil {
		e.list = append(e.list, e.omitted)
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
		size := len(field.emptyIn) + structureErrorSize(field.error)
		if structure, ok := field.error.(*StructureError); ok && structure.Path == field.field { //nolint:errorlint // likewise
			// The two are one string.
			return size
		}
		return size + len(field.field)
	}
	if structure, ok := err.(*StructureError); ok { //nolint:errorlint // likewise
		return len(structure.Path) + len(structure.Message) + overhead
	}
	return len(err.Error()) + overhead
}

// qp is a path as a structure error's message quotes it. A message names the
// place, and the error keeps the whole path beside it where something reads it
// (StructureError.Path, fieldError.field). Two long paths that differ only in the
// middle have one message, so whatever quotes a path belongs in an error that
// holds it whole.
func qp(path string) string { return stringutil.QuotedPath(path) }

// qv is a value from the document as a structure error's message quotes it.
func qv(value string) string { return stringutil.Quoted(value) }
