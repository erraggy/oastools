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

// issues.go is the one way an issue gets into a result. Each one is counted and
// offered to the run's keeper, which holds the first of them in the order of
// compareIssues within the run's limits (see infoLast for the one exception).
//
// The document's author chooses how long the names in a path are and how many
// issues stand under them, so an issue comes with its place as a docpath.Route,
// and the path is written only for one the keeper takes.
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
func (c *Converter) addIssue(result *ConversionResult, at docpath.Route, message string, severity Severity) {
	c.addIssueAt(result, at, ConversionIssue{Message: message, Severity: severity}, true)
}

// addIssueWithContext is a helper to add a conversion issue with context
func (c *Converter) addIssueWithContext(result *ConversionResult, at docpath.Route, message, context string) {
	c.addIssueAt(result, at, ConversionIssue{Message: message, Severity: SeverityWarning, Context: context}, true)
}

// addInfoWithContext is a helper to add an informational conversion issue with context
func (c *Converter) addInfoWithContext(result *ConversionResult, at docpath.Route, message, context string) {
	c.addIssueAt(result, at, ConversionIssue{Message: message, Severity: SeverityInfo, Context: context}, true)
}

// addIssueAt counts an issue and adds it to the result unless the run's limits
// already rule it out (see Converter.MaxIssues). at is where the issue is, which
// becomes its Path. inSource is false for a place in the output alone, which has
// no source line.
//
// While issues are captured, each is handed over as it is, to be added in full at
// every place it is reported for. Every one captured is at a path of the source:
// only spellDeclaration runs then, and only restoreDeepRefs, at the end of a
// conversion, reports at another.
func (c *Converter) addIssueAt(result *ConversionResult, at docpath.Route, issue ConversionIssue, inSource bool) {
	if c.captured != nil {
		c.captured(at, issue)
		return
	}
	c.countIssue(result, at, issue, inSource)
}

// countIssue is addIssueAt for an issue that is not to be captured.
func (c *Converter) countIssue(result *ConversionResult, at docpath.Route, issue ConversionIssue, inSource bool) {
	c.unreported.took(at, issue.Message)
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
	if !inSource {
		issue.Line = noSourceLocation
	}
	c.offerIssue(result, at, issue)
}

// offerIssue offers the keeper an issue that is counted, writing its path unless
// the last issue of the keeper's latest cut already rules it out.
func (c *Converter) offerIssue(result *ConversionResult, at docpath.Route, issue ConversionIssue) {
	last, cut := c.issues.Last()
	order := 0
	if cut {
		order = c.comparePlace(at, issue.Severity, last)
	}
	switch {
	case order > 0:
		c.issues.Omit()
		return
	case order < 0 && c.held.takes(at, issue):
		return
	case cut && order == 0:
		issue.Path = last.Path
	default:
		issue.Path = c.pathOf(at)
	}
	issue.Message, issue.Context = c.moved.quoteOriginals(issue.Message), c.moved.quoteOriginals(issue.Context)
	c.issues.Offer(&result.Issues, issue)
}

// comparePlace orders an issue of severity at at against last by what the
// keeper's order compares first: with infoLast whether each is an info message,
// and then the path. Zero leaves the order to the rest of the issue.
func (c *Converter) comparePlace(at docpath.Route, severity Severity, last ConversionIssue) int {
	if c.infoLast() {
		if order := compareInfo(severity, last.Severity); order != 0 {
			return order
		}
	}
	return at.Compare(last.Path)
}

// pathOf writes at. Several issues in a row are often at one place, and share the
// text.
func (c *Converter) pathOf(at docpath.Route) string {
	if !at.Same(c.latestAt) {
		c.latestAt, c.latestPath = at, at.String()
	}
	return c.latestPath
}

const (
	// heldPathLen is how long a path has to be for its issue to be held.
	heldPathLen = 1 << 10
	// maxHeldBytes is about how much text heldIssues holds, beside paths.
	maxHeldBytes = 4 << 20
)

// heldIssues holds the issues of a pass that goes through a schema backwards. In
// the order such a pass adds them each one sorts before all the earlier ones, so
// each would be kept for a time, and its path written, however few are kept in
// the end. They are offered the other way around once the pass is done.
type heldIssues struct {
	issues []placedIssue
	bytes  int
}

// placedIssue is an issue whose path is not written yet, and where it is.
type placedIssue struct {
	at    docpath.Route
	issue ConversionIssue
}

// takes holds an issue, unless h is nil or the issue is as well offered at once:
// a short path costs little to write.
func (h *heldIssues) takes(at docpath.Route, issue ConversionIssue) bool {
	if h == nil || at.Len() <= heldPathLen {
		return false
	}
	h.issues = append(h.issues, placedIssue{at, issue})
	h.bytes += issueSize(issue)
	return true
}

// eachBackward calls visit with each of found, the last one first, and holds the
// issues it adds until then.
func (c *Converter) eachBackward(found []placedSchema, result *ConversionResult, visit func(placedSchema)) {
	if len(found) == 0 {
		return
	}
	held := &heldIssues{}
	offer := func() {
		c.held = nil
		for _, h := range slices.Backward(held.issues) {
			c.offerIssue(result, h.at, h.issue)
		}
		held.issues, held.bytes = held.issues[:0], 0
	}
	for _, p := range slices.Backward(found) {
		c.held = held
		visit(p)
		if held.bytes >= maxHeldBytes {
			offer()
		}
	}
	offer()
}

// finishIssues leaves in the result the issues kept, in order and with their
// source locations, and counts the others.
func (c *Converter) finishIssues(result *ConversionResult) {
	result.OmittedIssues = c.issues.Finish(&result.Issues)
	if c.infoLast() {
		slices.SortStableFunc(result.Issues, compareIssues)
	}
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

// infoLast reports whether the info messages of a run are kept only in the room
// the other issues leave. A failed strict conversion returns them though the
// caller did not ask for them, and they must not take the place of the issues it
// failed for.
func (c *Converter) infoLast() bool { return c.StrictMode && !c.IncludeInfo }

// compareInfoLast is the order issues are kept in where infoLast says so: that
// of compareIssues, with the info messages after everything else.
func compareInfoLast(a, b ConversionIssue) int {
	if order := compareInfo(a.Severity, b.Severity); order != 0 {
		return order
	}
	return compareIssues(a, b)
}

// compareInfo orders an info message after any other issue.
func compareInfo(a, b Severity) int {
	aInfo, bInfo := a == SeverityInfo, b == SeverityInfo
	switch {
	case aInfo == bInfo:
		return 0
	case aInfo:
		return 1
	}
	return -1
}

// newKeeper returns what keeps the issues of one run within its limits.
func (c *Converter) newKeeper() issuecap.Keeper[ConversionIssue] {
	compare := compareIssues
	if c.infoLast() {
		compare = compareInfoLast
	}
	return issuecap.Keeper[ConversionIssue]{
		Max:      issuecap.Limit(c.MaxIssues, issuecap.DefaultMax),
		MaxBytes: issuecap.Limit(c.MaxIssueBytes, issuecap.DefaultMaxBytes),
		Size:     issueSize,
		Compare:  compare,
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

// quoted is a value from the document as a message quotes it, such as a media
// type, a format or a scheme: its start. A name goes to quotedName.
func quoted(text string) string { return stringutil.Quoted(text) }

// quotedName is a name as a message quotes it: a long one by both its ends. The
// message is there to say which thing it speaks of, and a name the converter
// wrote differs from the one it was made from only at the end. Names over 512
// bytes that differ only between the ends still read the same; the path of the
// issue is whole.
func quotedName(name string) string { return stringutil.QuotedPath(name) }

// quotedRef is a $ref, a URL or a path from the document as a message quotes it.
func quotedRef(ref string) string { return stringutil.QuotedPath(ref) }

// maxQuotedList is about how much of a list from the document a message quotes.
const maxQuotedList = 2048

// quotedList joins values from the document with sep as a message quotes them:
// each as quoted has it, and a long list as cutList does.
func quotedList(values []string, sep string) string { return cutList(values, quoted, sep) }

// quotedNames is quotedList for names, each as quotedName has it.
func quotedNames(names []string, sep string) string { return cutList(names, quotedName, sep) }

// cutList joins what quote makes of each of values with sep, and stops after the
// one that brings the text past maxQuotedList bytes, saying then how many values
// there are. Those after it are not quoted.
func cutList(values []string, quote func(string) string, sep string) string {
	if len(values) == 1 {
		return quote(values[0])
	}
	size, count := 0, 0
	for count < len(values) && size <= maxQuotedList {
		size += len(quote(values[count])) + len(sep)
		count++
	}
	var b strings.Builder
	b.Grow(size)
	for i, value := range values[:count] {
		if i > 0 {
			b.WriteString(sep)
		}
		b.WriteString(quote(value))
	}
	if count < len(values) {
		fmt.Fprintf(&b, "%s... (cut from a list of %d)", sep, len(values))
	}
	return b.String()
}
