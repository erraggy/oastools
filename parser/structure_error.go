package parser

// StructureErrorKind names a kind of structure error, so a caller that runs its
// own check for the same fault can tell the parser already reported it.
type StructureErrorKind string

// The kinds of structure error that carry a [StructureError]. The other errors
// the structure check reports are plain errors.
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
)

// StructureError is a structure error that names the object it concerns. It
// appears in [ParseResult.Errors], and its Error text is the whole message.
type StructureError struct {
	// Kind is the kind of fault.
	Kind StructureErrorKind
	// Path is the dot-joined path of the object, spelled as the validator spells
	// it (for example "paths./pets.get.responses").
	Path string
	// Message is the complete error text.
	Message string
}

// Error returns the message.
func (e *StructureError) Error() string {
	return e.Message
}
