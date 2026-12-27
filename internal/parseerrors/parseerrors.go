// Package parseerrors reads the list of errors a parse returns.
package parseerrors

import (
	"errors"

	"github.com/erraggy/oastools/parser"
)

// Count returns how many errors errs, a [parser.ParseResult]'s Errors, speaks
// of: those listed, and those its last entry only counts.
func Count(errs []error) int {
	count := len(errs)
	for _, err := range errs {
		if omitted, ok := errors.AsType[*parser.OmittedStructureErrors](err); ok {
			// The entry itself is no error of the document.
			count += omitted.Total - 1
		}
	}
	return count
}
