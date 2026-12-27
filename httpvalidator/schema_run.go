package httpvalidator

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// reporting says which of the errors a schemaRun finds it writes. The errors of
// an anyOf or oneOf branch decide only whether the branch matches, so they are
// found and never written.
type reporting int

const (
	// reportNone writes nothing.
	reportNone reporting = iota
	// reportUnapplied writes the keywords that could not be applied and no
	// other error.
	reportUnapplied
	// reportAll writes every error.
	reportAll
)

// schemaRun is one validation of a value against a schema. Whoever sends a
// request chooses how many values fail, and the document how many errors each
// one gives, so an error is written out only when the result may keep it: a
// passing value costs no path, and neither does a branch that only has to be
// told from one that matches.
//
// It has no pointer to the SchemaValidator, whose cache is on the heap: what a
// run points to would be put there with it, for a value that passes as well.
type schemaRun struct {
	// kept decides which errors go to list.
	kept *keptIssues
	list *[]ValidationError

	report reporting
	// failed is set once an error was found that says the value does not match.
	failed bool
	// unapplied is set once a keyword could not be applied (see unreadBound). A
	// composition reaches its verdict without it and passes it on.
	unapplied bool

	// reported holds a hash of each keyword reported as not applied, which is
	// said once however many schemas reach it at one path.
	reported map[[sha256.Size]byte]struct{}

	// paths writes the paths of the errors. It is a pointer for the same reason: an
	// error keeps the text, and what is held beside the text goes to the heap too.
	paths *pathWriter
}

// fails notes that the value at a path does not match, and reports whether the
// error is to be written. An error that is counted and not kept is one no
// message is built for.
func (r *schemaRun) fails(at *valuePath) (write bool) {
	r.failed = true
	return r.report == reportAll && !r.pastLast(at)
}

// pastLast reports whether an error at a path comes after every error still
// kept, whatever its message, and counts it when it does.
func (r *schemaRun) pastLast(at *valuePath) bool {
	if r.kept.keeper == nil {
		return false
	}
	last, cut := r.kept.keeper.Last()
	if !cut {
		return false
	}
	if docpath.Compare(r.paths.bytes(at), last.Path) <= 0 {
		return false
	}
	r.kept.keeper.Omit()
	return true
}

// add writes an error fails has just asked for.
func (r *schemaRun) add(at *valuePath, severity Severity, message string) {
	r.kept.offer(r.list, ValidationError{Path: r.paths.text(at), Message: message, Severity: severity})
}

// addUnapplied writes a keyword that could not be applied. It goes past fails,
// since it does not say that the value fails.
func (r *schemaRun) addUnapplied(at *valuePath, message string) {
	r.unapplied = true
	if r.report == reportNone {
		return
	}
	path := r.paths.text(at)
	key := sha256.Sum256([]byte(strconv.Itoa(len(path)) + ":" + path + message))
	if _, done := r.reported[key]; done {
		return
	}
	if r.reported == nil {
		r.reported = make(map[[sha256.Size]byte]struct{})
	}
	r.reported[key] = struct{}{}
	r.kept.offer(r.list, ValidationError{Path: path, Message: message, Severity: SeverityCritical})
}

// branch validates data against one member of a composition, writing no more
// than report, and says what it found. What the run found before is left as it
// was: the composition decides what a branch means for the value.
func (v *SchemaValidator) branch(r *schemaRun, data any, schema *parser.Schema, at *valuePath, report reporting) (failed, unapplied bool) {
	outer := *r
	r.report, r.failed, r.unapplied = report, false, false
	v.validate(r, data, schema, at)
	failed, unapplied = r.failed, r.unapplied
	r.report, r.failed, r.unapplied = outer.report, outer.failed, outer.unapplied
	return failed, unapplied
}

// valuePath is the way to a value, one step for each value above it, written
// out only for an error. A docpath.Path joins every step with a dot, and here an
// index follows what it is in: requestBody[0].tags[1].
type valuePath struct {
	// parent is nil for the path a validation starts at.
	parent *valuePath
	// depth is how many steps lead here.
	depth int
	// name is a property of the parent, or index an item of it when isItem.
	name   string
	index  int
	isItem bool
}

// pathWriter writes paths out, the text of one value's path once however many
// errors the value has.
type pathWriter struct {
	// base is the path the validation starts at.
	base string
	// written holds the text of the paths that errors on the way to where the run
	// stands were written with, by depth. A path that held its own text would be
	// moved to the heap for the error that keeps it, one for each list and object
	// read.
	written []string
	// buf is what a path is written in.
	buf []byte
}

// toItem moves a path on to an item of the list it is a step into.
func (w *pathWriter) toItem(step *valuePath, index int) {
	step.index = index
	w.forget(step.depth)
}

// toProperty moves a path on to a property of the object it is a step into.
func (w *pathWriter) toProperty(step *valuePath, name string) {
	step.name = name
	w.forget(step.depth)
}

// forget drops the text of the path that stood at depth before.
func (w *pathWriter) forget(depth int) {
	if depth < len(w.written) {
		w.written[depth] = ""
	}
}

// text returns a path as text.
func (w *pathWriter) text(at *valuePath) string {
	if at.depth == 0 {
		return w.base
	}
	for len(w.written) <= at.depth {
		w.written = append(w.written, "")
	}
	if w.written[at.depth] == "" {
		w.written[at.depth] = string(w.bytes(at))
	}
	return w.written[at.depth]
}

// bytes returns a path as text that the next call overwrites.
func (w *pathWriter) bytes(at *valuePath) []byte {
	w.buf = w.append(w.buf[:0], at)
	return w.buf
}

func (w *pathWriter) append(buf []byte, at *valuePath) []byte {
	if at.depth == 0 {
		return append(buf, w.base...)
	}
	if at.depth < len(w.written) && w.written[at.depth] != "" {
		return append(buf, w.written[at.depth]...)
	}
	buf = w.append(buf, at.parent)
	if at.isItem {
		return append(strconv.AppendInt(append(buf, '['), int64(at.index), 10), ']')
	}
	return append(append(buf, '.'), at.name...)
}

// shown is a value as a message quotes it: what fmt prints for it, in part where
// that is long, without printing the rest.
func shown(value any) any {
	switch value := value.(type) {
	case string:
		if len(value) <= stringutil.MaxQuoted {
			break // the value itself, which fmt prints as it is
		}
		return stringutil.Quoted(value)
	case json.Number:
		return shown(string(value))
	case []any, map[string]any:
		return stringutil.Quoted(string(appendShown(nil, value)))
	}
	return value
}

// appendShown writes value as fmt prints it, and stops once buf holds more than
// a message quotes.
func appendShown(buf []byte, value any) []byte {
	switch value := value.(type) {
	case string:
		return append(buf, value[:min(len(value), stringutil.MaxQuoted+1)]...)
	case json.Number:
		return appendShown(buf, string(value))
	case []string:
		return appendList(buf, value)
	case []any:
		return appendList(buf, value)
	case map[string]any:
		buf = append(buf, "map["...)
		for i, key := range maputil.SortedKeys(value) {
			if len(buf) > stringutil.MaxQuoted {
				return buf
			}
			if i > 0 {
				buf = append(buf, ' ')
			}
			buf = append(appendShown(buf, key), ':')
			buf = appendShown(buf, value[key])
		}
		return append(buf, ']')
	}
	return fmt.Append(buf, value)
}

func appendList[T any](buf []byte, list []T) []byte {
	buf = append(buf, '[')
	for i, item := range list {
		if len(buf) > stringutil.MaxQuoted {
			return buf
		}
		if i > 0 {
			buf = append(buf, ' ')
		}
		buf = appendShown(buf, item)
	}
	return append(buf, ']')
}

// typeNames writes the types a schema lists, as many of them as a message
// quotes.
func typeNames(types []string) string {
	if len(types) == 1 {
		return stringutil.Quoted(types[0])
	}
	var buf []byte
	for i, name := range types {
		if i > 0 {
			buf = append(buf, " or "...)
		}
		if buf = appendShown(buf, name); len(buf) > stringutil.MaxQuoted {
			break
		}
	}
	return stringutil.Quoted(string(buf))
}

// check validates data against schema, adding what it finds to list as kept
// allows, and reports whether it found nothing.
func (v *SchemaValidator) check(data any, schema *parser.Schema, path string, kept *keptIssues, list *[]ValidationError) (valid bool) {
	if schema == nil {
		return true
	}
	if n, at, found := equalutil.UnreadNumber(data); found {
		// A key of the data is a value too, so redaction leaves where out.
		if !v.redactValues {
			where := []byte(path)
			for _, step := range at {
				if index, ok := step.(int); ok {
					where = append(strconv.AppendInt(append(where, '['), int64(index), 10), ']')
				} else {
					where = append(append(where, '.'), step.(string)...)
				}
			}
			path = string(where)
		}
		kept.offer(list, ValidationError{Path: path, Message: v.unreadNumberMessage(n), Severity: SeverityError})
		return false
	}
	run := schemaRun{kept: kept, list: list, report: reportAll, paths: &pathWriter{base: path}}
	v.validate(&run, data, schema, &valuePath{})
	return !run.failed && !run.unapplied
}
