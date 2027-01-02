package joiner

import (
	"fmt"

	"github.com/erraggy/oastools/internal/parseerrors"
)

// parseErrorsError refuses a document that was parsed with errors. It wraps each
// of them, so errors.Is finds parser.ErrInvalidType wherever it is in the list.
type parseErrorsError struct {
	message string
	errs    []error
}

func (e *parseErrorsError) Error() string   { return e.message }
func (e *parseErrorsError) Unwrap() []error { return e.errs }

// refuseParseErrors refuses the document called name for errs, its parse errors,
// of which there is at least one. The message quotes the first.
func refuseParseErrors(name string, errs []error) error {
	return &parseErrorsError{
		message: fmt.Sprintf("joiner: %s has %d parse error(s), the first: %v", name, parseerrors.Count(errs), errs[0]),
		errs:    errs,
	}
}
