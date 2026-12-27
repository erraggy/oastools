package parser

import "fmt"

// StructureErrorKind names a kind of structure error, so a caller that runs its
// own check for the same fault can tell the parser already reported it.
type StructureErrorKind string

// The kinds of structure error that carry a [StructureError], which are all of
// those about something under `paths` or `webhooks`. The other errors the
// structure check reports are about the document as a whole and are plain errors.
const (
	// StructureEmptyResponses is a Responses Object that is present and holds no
	// response.
	StructureEmptyResponses StructureErrorKind = "empty-responses"
	// StructureParameterName is a Parameter Object without a name.
	StructureParameterName StructureErrorKind = "parameter-name"
	// StructureParameterIn is a Parameter Object without an `in`, or with one its
	// version does not define.
	StructureParameterIn StructureErrorKind = "parameter-in"
	// StructureParameterRequired is an `in: path` parameter without
	// `required: true`.
	StructureParameterRequired StructureErrorKind = "parameter-required"
	// StructureDuplicateOperationID is an operation whose operationId an earlier
	// one has. Path is the operation's.
	StructureDuplicateOperationID StructureErrorKind = "duplicate-operation-id"
	// StructureStatusCode is a key of a Responses Object that is no status code
	// its version defines. Path is the object's, and Message quotes the key.
	StructureStatusCode StructureErrorKind = "status-code"
	// StructurePathPattern is a key of `paths` that does not begin with a slash.
	StructurePathPattern StructureErrorKind = "path-pattern"
	// StructureMissingResponses is an operation without the `responses` its
	// version requires. Path is where the field would be.
	StructureMissingResponses StructureErrorKind = "missing-responses"
	// StructureRequestBodyContent is a Request Body Object without a media type.
	// Path is that of its `content`.
	StructureRequestBodyContent StructureErrorKind = "request-body-content"
)

// StructureError is a structure error that names the object or field it concerns. It
// appears in [ParseResult.Errors], and its Error text is the whole message.
type StructureError struct {
	// Kind is the kind of fault.
	Kind StructureErrorKind
	// Path is the dot-joined path of the object or field, spelled as the validator spells
	// it (for example "paths./pets.get.responses"). It is whole, while Message
	// quotes a long one in part.
	Path string
	// Message is the complete error text.
	Message string
}

// Error returns the message.
func (e *StructureError) Error() string {
	return e.Message
}

// OmittedStructureErrors is the last of the structure errors in
// [ParseResult.Errors] when a document has more than are listed: the first
// 100,000 the check finds, and about 64 MiB of text. An error that a value of the
// wrong type explains is neither listed nor counted. Match it with errors.As.
type OmittedStructureErrors struct {
	// Total is how many errors are not listed.
	Total int
	// Kinds is how many of them are of each kind. Those that would have been a
	// plain error are in Total alone.
	Kinds map[StructureErrorKind]int
}

// Error says how many errors are not listed.
func (e *OmittedStructureErrors) Error() string {
	return fmt.Sprintf("parser: %d more structure errors are not listed", e.Total)
}
