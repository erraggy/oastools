package commands

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/erraggy/oastools/differ"
	"github.com/erraggy/oastools/internal/issues"
)

// escapeControl writes each control character of s as its Go escape (\n, \x1b),
// so text from a document cannot start a line of its own or drive the terminal.
func escapeControl(s string) string {
	if strings.IndexFunc(s, unicode.IsControl) < 0 {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) {
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// issueText returns an issue as the CLI prints it. With sourceMap, an issue
// with a location is written in the IDE-friendly form: file:line:column: path: message.
func issueText(issue issues.Issue, sourceMap bool) string {
	// Escaped field by field: String puts line breaks of its own before Spec and Context.
	issue.Path = escapeControl(issue.Path)
	issue.Message = escapeControl(issue.Message)
	issue.Context = escapeControl(issue.Context)
	issue.File = escapeControl(issue.File)
	if issue.OperationContext != nil {
		operation := *issue.OperationContext
		operation.Method = escapeControl(operation.Method)
		operation.Path = escapeControl(operation.Path)
		operation.OperationID = escapeControl(operation.OperationID)
		issue.OperationContext = &operation
	}
	if sourceMap && issue.HasLocation() {
		return fmt.Sprintf("%s: %s: %s", issue.Location(), issue.Path, issue.Message)
	}
	return issue.String()
}

// changeText is issueText for a change the differ found.
func changeText(change differ.Change, sourceMap bool) string {
	if sourceMap && change.HasLocation() {
		return escapeControl(fmt.Sprintf("%s: %s: %s", change.Location(), change.Path, change.Message))
	}
	return escapeControl(change.String())
}
