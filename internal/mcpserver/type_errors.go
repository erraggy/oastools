package mcpserver

import (
	"errors"

	"github.com/erraggy/oastools/parser"
)

// maxReportedTypeErrors caps the messages echoed back, as for the fix tool.
const maxReportedTypeErrors = 20

// typeErrors lists the values of the wrong type in result, up to
// maxReportedTypeErrors. They are not in its document, so a tool showing that
// document reports them beside it.
func typeErrors(result *parser.ParseResult) []string {
	var found []string
	for _, err := range result.Errors {
		if len(found) < maxReportedTypeErrors && errors.Is(err, parser.ErrInvalidType) {
			found = append(found, err.Error())
		}
	}
	return found
}
