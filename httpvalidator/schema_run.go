package httpvalidator

import (
	"crypto/sha256"
	"encoding/binary"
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
	schemaIssues

	report reporting
	// failed is set once an error was found that says the value does not match.
	failed bool
	// unapplied is set once a keyword could not be applied (see unreadBound). A
	// composition reaches its verdict without it and passes it on.
	unapplied bool

	// reported holds a hash of each keyword reported as not applied, which is
	// said once however many schemas reach it at one path.
	reported map[[sha256.Size]byte]struct{}

	// applied holds the schemas that apply where the run stands (see scope). It is
	// a pointer for the reason paths is.
	applied *appliedSchemas

	// paths writes the paths of the errors. It is a pointer for the same reason: an
	// error keeps the text, and what is held beside the text goes to the heap too.
	paths *pathWriter
}

// schemaIssues is where a value comes from and where what is found in it goes.
type schemaIssues struct {
	// in is the message the value belongs to.
	in message
	// kept decides which errors go to list.
	kept *keptIssues
	list *[]ValidationError
	// warns does so for warnings, and is nil where none are wanted.
	warns    *keptIssues
	warnings *[]ValidationError
}

// fails notes that the value at a path does not match, and reports whether the
// error is to be written. An error that is counted and not kept is one no
// message is built for.
func (r *schemaRun) fails(at *valuePath) (write bool) {
	r.failed = true
	return r.report == reportAll && !r.pastLast(r.kept, at)
}

// pastLast reports whether an issue at a path comes after every issue kept
// still holds, whatever its message, and counts it when it does.
func (r *schemaRun) pastLast(kept *keptIssues, at *valuePath) bool {
	if kept.keeper == nil {
		return false
	}
	last, cut := kept.keeper.Last()
	if !cut {
		return false
	}
	if !r.paths.after(at, last.Path) {
		return false
	}
	kept.keeper.Omit()
	return true
}

// add writes an error fails has just asked for.
func (r *schemaRun) add(at *valuePath, severity Severity, message string) {
	r.kept.offer(r.list, ValidationError{Path: r.paths.text(at), Message: message, Severity: severity})
}

// addUnapplied writes a keyword that could not be applied. It goes past fails,
// since it does not say that the value fails.
//
// Past the limits it costs time for the length of its path, and a key of 32 bytes
// in reported, since the count of what is omitted has to be exact: another member
// of a composition can reach the same path after all the other values, so nothing
// can be forgotten before the run ends. That is one entry for each value and
// keyword, of a schema that only Go code can build.
func (r *schemaRun) addUnapplied(at *valuePath, message string) {
	r.unapplied = true
	if r.report == reportNone {
		return
	}
	key := r.paths.hash(at, message)
	if _, done := r.reported[key]; done {
		return
	}
	if r.reported == nil {
		r.reported = make(map[[sha256.Size]byte]struct{})
	}
	r.reported[key] = struct{}{}
	if !r.pastLast(r.kept, at) {
		r.add(at, SeverityCritical, message)
	}
}

// branch validates data against one member of a composition, writing no more
// than report, and says what it found. What the run found before is left as it
// was: the composition decides what a branch means for the value.
func (v *SchemaValidator) branch(r *schemaRun, data any, schema *parser.Schema, at *valuePath, within scope, report reporting) (failed, unapplied bool) {
	outer := *r
	r.report, r.failed, r.unapplied = report, false, false
	v.validate(r, data, schema, at, within)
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
	// end is where the path ends in the buffer of the pathWriter, while that
	// holds it.
	end int
}

// pathWriter writes paths out, the text of one value's path once however many
// errors the value has, and the path above a value once however many values below
// it have errors.
type pathWriter struct {
	// base is the path the validation starts at.
	base string
	// texts holds, by depth, the text of the paths on the way to where the run
	// stands that an error keeps. A path that held its own text would be moved to
	// the heap for the error that keeps it, one for each list and object read.
	texts []string

	// buf holds the path last written, and written is how many steps of the way to
	// where the run stands, the base among them, it still begins with. Each of those
	// knows its end in buf.
	buf     []byte
	written int

	// last is the path that buf was last compared with, and same how many bytes
	// the two are known to begin with alike.
	last string
	same int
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
	if depth < len(w.texts) {
		w.texts[depth] = ""
	}
	w.written = min(w.written, depth)
}

// text returns a path as text.
func (w *pathWriter) text(at *valuePath) string {
	if at.depth == 0 {
		return w.base
	}
	for len(w.texts) <= at.depth {
		w.texts = append(w.texts, "")
	}
	if w.texts[at.depth] == "" {
		w.texts[at.depth] = string(w.bytes(at))
	}
	return w.texts[at.depth]
}

// bytes returns a path as text that the next call overwrites.
func (w *pathWriter) bytes(at *valuePath) []byte {
	w.write(at)
	w.written = at.depth + 1
	w.keep(at.end)
	return w.buf
}

// after reports whether a path sorts after last. What the path above it was found
// to share with last is not compared again, so an error costs the last step of its
// path and not all of it.
func (w *pathWriter) after(at *valuePath, last string) bool {
	path := w.bytes(at)
	if last != w.last { // which reads no text while it is the same string
		w.last, w.same = last, 0
	}
	w.same = docpath.Same(path, last, w.same)
	return docpath.CompareFrom(path, last, w.same) > 0
}

// hash identifies an error by its path and message.
func (w *pathWriter) hash(at *valuePath, message string) [sha256.Size]byte {
	path := w.bytes(at)
	// The length of the path says where the message begins.
	text := binary.BigEndian.AppendUint64(append(path, message...), uint64(len(path)))
	w.buf = text[:len(path)]
	return sha256.Sum256(text)
}

// write leaves buf beginning with a path.
func (w *pathWriter) write(at *valuePath) {
	switch {
	case at.depth < w.written:
		return
	case at.depth == 0:
		w.buf = append(w.buf, w.base...)
	default:
		w.write(at.parent)
		w.keep(at.parent.end)
		if at.isItem {
			w.buf = append(strconv.AppendInt(append(w.buf, '['), int64(at.index), 10), ']')
		} else {
			w.buf = append(append(w.buf, '.'), at.name...)
		}
	}
	at.end = len(w.buf)
	w.written = at.depth + 1
}

// keep cuts buf off after its first length bytes.
func (w *pathWriter) keep(length int) {
	w.buf = w.buf[:length]
	w.same = min(w.same, length)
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

// check validates data against schema, adding what it finds to the lists of to as
// their limits allow, and reports whether it found nothing.
func (v *SchemaValidator) check(data any, schema *parser.Schema, path string, to schemaIssues) (valid bool) {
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
		to.kept.offer(to.list, ValidationError{Path: path, Message: v.unreadNumberMessage(n), Severity: SeverityError})
		return false
	}
	run := schemaRun{schemaIssues: to, report: reportAll, paths: &pathWriter{base: path}, applied: &appliedSchemas{}}
	v.validate(&run, data, schema, &valuePath{}, run.applied.value(scope{}, schema))
	return !run.failed && !run.unapplied
}
