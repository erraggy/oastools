package parser

// ErrorsWithin returns the errors a parse of the same document would list with
// other limits on the structure errors, where zero is no limit. It is for the
// tests of a package that reads the list.
func ErrorsWithin(result *ParseResult, maxErrors, maxBytes int) []error {
	var errs []error
	for _, err := range result.Errors {
		if fault, ok := err.(*typeFault); ok { //nolint:errorlint // the check's own error, never wrapped
			errs = append(errs, fault)
		}
	}
	list := newStructureErrorList(positionsOf(errs))
	list.keeper.Max, list.keeper.MaxBytes = maxErrors, maxBytes
	New().checkStructure(list, result)
	return append(errs, list.listed()...)
}
