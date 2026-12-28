package parser

import (
	"errors"
	"fmt"

	"github.com/erraggy/oastools/internal/docpath"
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

// structureFault says what a structure error is about, before any of its text is
// written: most of an error is the path to it, which costs every name above it,
// and an error that a wrong type explains or the list has no room for needs none.
type structureFault struct {
	kind StructureErrorKind
	// path is the object or field the error is about, which StructureError.Path
	// holds.
	path docpath.Route
	// isField is set when a value of the wrong type at one field can explain the
	// error. That field is path itself, or the one named field under it.
	isField bool
	field   string
	// emptyIn is set when the error is that the map at the field has no entry, and
	// in is then the object holding it, which may be a Reference Object.
	emptyIn bool
	in      docpath.Route
}

// objectFault is an error about the whole object at path.
func objectFault(kind StructureErrorKind, path docpath.Route) structureFault {
	return structureFault{kind: kind, path: path}
}

// fieldFault is an error about the field or key at path.
func fieldFault(kind StructureErrorKind, path docpath.Route) structureFault {
	return structureFault{kind: kind, path: path, isField: true}
}

// fieldOf is an error about the object at path that one of its fields, when it
// has the wrong type, explains.
func fieldOf(kind StructureErrorKind, path docpath.Route, field string) structureFault {
	return structureFault{kind: kind, path: path, isField: true, field: field}
}

// emptyFieldOf is an error that the map a field of an object holds has no entry.
func emptyFieldOf(kind StructureErrorKind, object docpath.Route, field string) structureFault {
	return structureFault{kind: kind, path: object.Field(field), isField: true, emptyIn: true, in: object}
}

// error writes the error out.
func (at structureFault) error(format string, args ...any) error {
	path := at.path.String()
	var err error = &StructureError{Kind: at.kind, Path: path, Message: fmt.Sprintf(format, args...)}
	if !at.isField {
		return err
	}
	field := &fieldError{field: path, error: err}
	if at.field != "" {
		field.field = path + "." + at.field
	}
	if at.emptyIn {
		field.emptyIn = at.in.String()
	}
	return field
}

// addAt reports the structure error at a place, with the message that format
// and args write. It does what add does for the error, and writes the error out
// only when the list keeps it.
func (e *structureErrorList) addAt(at structureFault, format string, args ...any) {
	if e.faulted != nil && e.faulted.explainsAt(at) {
		return
	}
	// The list keeps the first errors in the order found, so once it has left
	// one out it keeps no other.
	if _, full := e.keeper.Last(); full {
		e.keeper.Omit()
		e.omit(at.kind)
		return
	}
	e.keeper.Add(&e.list, at.error(format, args...))
}

// omit counts a structure error that is not listed.
func (e *structureErrorList) omit(kind StructureErrorKind) {
	if e.omitted == nil {
		e.omitted = &OmittedStructureErrors{Kinds: map[StructureErrorKind]int{}}
	}
	e.omitted.Total++
	e.omitted.Kinds[kind]++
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
