package commands

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/erraggy/oastools/differ"
	"github.com/erraggy/oastools/internal/issues"
)

// escapeControl writes each character of s that moves what a terminal shows as
// its Go escape (\n, \x1b, \u202e), so text from a document cannot start a line
// of its own, drive the terminal, or reverse the text printed after it.
func escapeControl(s string) string {
	return escapeWhere(s, movesText)
}

// escapeWhere writes each character of s that hidden names as its Go escape.
func escapeWhere(s string, hidden func(rune) bool) string {
	if strings.IndexFunc(s, hidden) < 0 {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if hidden(r) {
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// movesText reports whether r is a control character, a line or paragraph
// separator (U+2028, U+2029), which some terminals break a line at, or a
// bidirectional control such as U+202E, which reorders the text around it.
// None of the three is a control character to Unicode's category Cc alone.
func movesText(r rune) bool {
	if r < utf8.RuneSelf {
		return r < ' ' || r == 0x7f
	}
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Bidi_Control, r)
}

// escapeControlKeepingLines is escapeControl for text that is several lines by
// design: a line break stays, and so text from a document can still start a
// line there.
func escapeControlKeepingLines(s string) string {
	return escapeWhere(s, func(r rune) bool { return r != '\n' && movesText(r) })
}

// ErrorText returns the text of the error a command ended with, as the CLI
// prints it after "Error: ". An error keeps the line breaks it is written
// with, since several are a list (colliding names, the faults of a YAML
// document), and every other character escapeControl escapes is escaped. So a
// line break a document put into the text an error quotes still breaks the line.
func ErrorText(err error) string {
	return escapeControlKeepingLines(err.Error())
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
