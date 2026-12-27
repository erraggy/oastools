package converter

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/internal/stringutil"
)

// issues.go is the one way an issue gets into a result. Each one is written in
// full, counted, and offered to the run's keeper, which holds the first of them
// in the order of compareIssues within the run's limits.
//
// Two things about an issue are settled out of the order they used to be, so
// that the keeper can compare it when it is added:
//
//   - A $ref past a component stands as a placeholder while the document is
//     converted. It is put back as the issue is added, not at the end, since the
//     message is part of the order.
//   - The source location is looked up for the issues kept, at the end, though it
//     is the last part of the order. It follows from the path, so two issues that
//     tie in everything else tie in it as well, unless the path of one is not
//     where the source wrote it (see addIssueAt). That one has no location, and
//     noSourceLocation sorts it first, as an unknown location sorts.

// noSourceLocation is the Line of an issue whose path is not one to look up in
// the source, until finishIssues sets it to zero.
const noSourceLocation = -1

// addIssue is a helper to add a conversion issue to the result
func (c *Converter) addIssue(result *ConversionResult, path, message string, severity Severity) {
	c.addIssueAt(result, ConversionIssue{Path: path, Message: message, Severity: severity}, true)
}

// addIssueWithContext is a helper to add a conversion issue with context
func (c *Converter) addIssueWithContext(result *ConversionResult, path, message, context string) {
	c.addIssueAt(result, ConversionIssue{Path: path, Message: message, Severity: SeverityWarning, Context: context}, true)
}

// addInfoWithContext is a helper to add an informational conversion issue with context
func (c *Converter) addInfoWithContext(result *ConversionResult, path, message, context string) {
	c.addIssueAt(result, ConversionIssue{Path: path, Message: message, Severity: SeverityInfo, Context: context}, true)
}

// addIssueAt counts an issue and adds it to the result unless the run's limits
// already rule it out (see Converter.MaxIssues). inSource is false for a path
// that says where something is in the output alone, which has no source line.
func (c *Converter) addIssueAt(result *ConversionResult, issue ConversionIssue, inSource bool) {
	if c.unreported != nil {
		delete(c.unreported, inlineReport{issue.Path, issue.Message})
	}
	switch issue.Severity {
	case SeverityInfo:
		if c.leaveOutInfo {
			return
		}
		result.InfoCount++
	case SeverityWarning:
		result.WarningCount++
	case SeverityCritical:
		result.CriticalCount++
	}
	issue.Message, issue.Context = c.moved.quoteOriginals(issue.Message), c.moved.quoteOriginals(issue.Context)
	if !inSource {
		issue.Line = noSourceLocation
	}
	c.issues.Offer(&result.Issues, issue)
}

// finishIssues leaves in the result the issues kept, in order and with their
// source locations, and counts the others.
func (c *Converter) finishIssues(result *ConversionResult) {
	result.OmittedIssues = c.issues.Finish(&result.Issues)
	for i := range result.Issues {
		issue := &result.Issues[i]
		if issue.Line == noSourceLocation {
			issue.Line = 0
			continue
		}
		c.populateIssueLocation(issue, issue.Path)
	}
}

// populateIssueLocation fills in Line/Column/File from the SourceMap if available.
// The path parameter is the JSON path in the source document.
func (c *Converter) populateIssueLocation(issue *ConversionIssue, path string) {
	if c.SourceMap == nil {
		return
	}
	loc := c.SourceMap.GetPath(path)
	if loc.IsKnown() {
		issue.Line = loc.Line
		issue.Column = loc.Column
		issue.File = loc.File
	}
}

// compareIssues is the order of a result's issues: by path, then message,
// severity, context and source location. Paths and messages compare through
// docpath.Compare, so list entries come in index order: parameters[2] before
// parameters[10]. A path is compared as text, not key by key, so a key is
// ordered by what follows it too: with paths /pets (get and post), /pets-x and
// /pets.json, the issues under paths./pets-x come before those under
// paths./pets.get, and paths./pets.json.get falls between paths./pets.get and
// paths./pets.post. The passes range maps, so the order they add in varies from
// run to run. The fields compared are every field the converter sets, so only
// equal issues tie. While issues are being added, Line says only whether there
// is a location to look up.
func compareIssues(a, b ConversionIssue) int {
	return cmp.Or(
		docpath.Compare(a.Path, b.Path),
		docpath.Compare(a.Message, b.Message),
		cmp.Compare(a.Severity, b.Severity),
		strings.Compare(a.Context, b.Context),
		strings.Compare(a.File, b.File),
		cmp.Compare(a.Line, b.Line),
		cmp.Compare(a.Column, b.Column),
	)
}

// issueOverhead stands for what an issue holds beside its path, message and
// context, so that issues with next to no text are limited by size as well.
const issueOverhead = 64

// issueSize is about how much memory an issue holds.
func issueSize(issue ConversionIssue) int {
	return len(issue.Path) + len(issue.Message) + len(issue.Context) + issueOverhead
}

// newKeeper returns what keeps the issues of one run within its limits.
func (c *Converter) newKeeper() issuecap.Keeper[ConversionIssue] {
	return issuecap.Keeper[ConversionIssue]{
		Max:      issuecap.Limit(c.MaxIssues, issuecap.DefaultMax),
		MaxBytes: issuecap.Limit(c.MaxIssueBytes, issuecap.DefaultMaxBytes),
		Size:     issueSize,
		Compare:  compareIssues,
	}
}

// omittedSummary describes the issues found and not listed, as ToParseResult
// writes an issue, with the highest severity among them.
func (r *ConversionResult) omittedSummary() string {
	critical, warnings, info := r.CriticalCount, r.WarningCount, r.InfoCount
	for _, issue := range r.Issues {
		switch issue.Severity {
		case SeverityCritical:
			critical--
		case SeverityWarning:
			warnings--
		case SeverityInfo:
			info--
		}
	}
	highest := SeverityInfo
	switch {
	case critical > 0:
		highest = SeverityCritical
	case warnings > 0:
		highest = SeverityWarning
	}
	return fmt.Sprintf("[%s] %d more conversion issue(s) are not listed (%d critical, %d warning(s), %d info)",
		highest, r.OmittedIssues, critical, warnings, info)
}

// The author of a document chooses how long a name or a value is and how many
// messages quote it, so a message quotes a long one in part. An issue's Path is
// what it is matched by and stays whole.

// quoted is a name or a value from the document as a message quotes it.
func quoted(text string) string { return stringutil.Quoted(text) }

// quotedRef is a $ref, a URL or a path from the document as a message quotes it.
func quotedRef(ref string) string { return stringutil.QuotedPath(ref) }

// maxQuotedList is about how much of a list from the document a message quotes.
const maxQuotedList = 2048

// quotedList joins names from the document with sep as a message quotes them:
// each as quoted has it, and a long list as cutList does.
func quotedList(names []string, sep string) string {
	for i, name := range names {
		if len(name) > stringutil.MaxQuoted {
			names = slices.Clone(names)
			for ; i < len(names); i++ {
				names[i] = quoted(names[i])
			}
			break
		}
	}
	return cutList(names, sep)
}

// cutList joins parts with sep, and stops after the one that brings the text
// past maxQuotedList bytes, saying then how many parts there are.
func cutList(parts []string, sep string) string {
	size := 0
	for i, part := range parts {
		size += len(part) + len(sep)
		if size > maxQuotedList && i+1 < len(parts) {
			return fmt.Sprintf("%s... (cut from a list of %d)", strings.Join(parts[:i+1], sep)+sep, len(parts))
		}
	}
	return strings.Join(parts, sep)
}
