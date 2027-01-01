package generator

import (
	"fmt"
	"iter"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// documentOperation is one operation under the document's paths.
type documentOperation struct {
	operationKey
	op *parser.Operation

	// methodName is the Go method name generated for the operation.
	methodName string

	// fromPath is true when methodName is made from the path and method and not
	// from the operationId.
	fromPath bool

	// asked is the name the operation would have if askedOwner, the location of
	// another operation, did not have it.
	asked, askedOwner string

	// segment is the path segment that names the operation in the document, which
	// differs from method for an OAS 3.2 custom method.
	segment string

	// behindRef is true for an operation that a path item $ref brings to the path.
	behindRef bool

	// custom is true for an entry of additionalOperations, which no code is
	// generated for.
	custom bool

	// misplaced is true for a custom entry named after a method that has a field
	// of its own on the path item, compared ignoring case, which the
	// specification does not allow.
	misplaced bool

	// duplicate is true when the operationId of an operation written under a path
	// before this one comes to the same methodName. One Go method cannot stand
	// for both, so the first keeps it.
	duplicate bool
}

// operationKey says where an operation is served.
type operationKey struct {
	path, method string
}

// location is the operation's path in the document, as issues report it.
func (o *documentOperation) location() string {
	return "paths." + o.path + "." + o.segment
}

// operationList is what documentOperations returns.
type operationList []documentOperation

// supported yields the operations that have a method code can be generated for.
func (l operationList) supported() iter.Seq[*documentOperation] {
	return func(yield func(*documentOperation) bool) {
		for i := range l {
			if !l[i].custom && !yield(&l[i]) {
				return
			}
		}
	}
}

// named yields the supported operations without the duplicates: one for each
// method name.
func (l operationList) named() iter.Seq[*documentOperation] {
	return func(yield func(*documentOperation) bool) {
		for o := range l.supported() {
			if !o.duplicate && !yield(o) {
				return
			}
		}
	}
}

// fillPaths reports whether the path of a named operation holds the {name} of
// one of the operation's path parameters.
func (l operationList) fillPaths() bool {
	for o := range l.named() {
		for _, param := range o.op.Parameters {
			if param != nil && param.In == parser.ParamInPath && strings.Contains(o.path, "{"+param.Name+"}") {
				return true
			}
		}
	}
	return false
}

// count returns the number of operations seq yields.
func count(seq iter.Seq[*documentOperation]) int {
	n := 0
	for range seq {
		n++
	}
	return n
}

// oas3Version returns the version whose methods an OAS 3 document has. One built
// in Go may carry no version, and every OAS 3 version has the methods of 3.0.
func oas3Version(version parser.OASVersion) parser.OASVersion {
	return max(version, parser.OASVersion300)
}

// documentOperations lists the operations of paths that the version defines,
// ordered by path and then by method in the order of httpMethods. The entries of
// a path item's additionalOperations come after its other operations. behindRef
// holds the operations that withPathItemRefs has put into paths.
func documentOperations(paths parser.Paths, version parser.OASVersion, behindRef map[operationKey]bool) operationList {
	var list operationList
	for _, path := range maputil.SortedKeys(paths) {
		item := paths[path]
		if item == nil {
			continue
		}
		operations := parser.GetOperations(item, version)
		add := func(method string, op *parser.Operation, custom, misplaced bool) {
			if op == nil {
				return
			}
			key := operationKey{path, method}
			list = append(list, documentOperation{
				operationKey: key,
				op:           op,
				segment:      parser.OperationPathSegment(item, method, op),
				behindRef:    behindRef[key],
				custom:       custom,
				misplaced:    misplaced,
			})
		}
		for _, method := range httpMethods {
			add(method, operations[method], false, false)
		}
		if version < parser.OASVersion320 || len(item.AdditionalOperations) == 0 {
			continue
		}
		for _, method := range maputil.SortedKeys(item.AdditionalOperations) {
			_, misplaced := httputil.FixedFieldMethod(method)
			add(method, item.AdditionalOperations[method], true, misplaced)
		}
	}
	list.assignMethodNames()
	return list
}

// assignMethodNames gives each operation its method name. The operations written
// under paths are named first, so that one a $ref brings in changes none of their
// names.
//
// A name an operationId comes to belongs to the first operation with it. Another
// one written under paths is a duplicate, and one behind a $ref is named after
// its path. A name made from a path gives way to those, and to the same name made
// from an earlier path, by a number: GetA, GetA2, GetA3.
func (l operationList) assignMethodNames() {
	// The location of the operation that has each name.
	owners := make(map[string]string, len(l))
	// The method names of long operationIds: path item $refs can bring one
	// operation to any number of paths, and each would make the name again.
	const long = 256
	var longNames map[string]string
	nameOf := func(o *documentOperation) string {
		id := o.op.OperationID
		if len(id) <= long {
			return operationToMethodName(o.op, o.path, o.method)
		}
		name, made := longNames[id]
		if !made {
			name = toTypeName(id)
			if longNames == nil {
				longNames = make(map[string]string)
			}
			longNames[id] = name
		}
		return name
	}
	for _, behindRef := range []bool{false, true} {
		var fromPath []*documentOperation
		for i := range l {
			o := &l[i]
			if o.behindRef != behindRef {
				continue
			}
			o.methodName = nameOf(o)
			o.fromPath = o.op.OperationID == ""
			if o.custom {
				continue
			}
			owner := owners[o.methodName]
			switch {
			case o.fromPath:
				fromPath = append(fromPath, o)
			case owner == "":
				owners[o.methodName] = o.location()
			case behindRef:
				o.asked, o.askedOwner = o.methodName, owner
				o.methodName, o.fromPath = generateMethodNameFromPathMethod(o.path, o.method), true
				fromPath = append(fromPath, o)
			default:
				o.duplicate = true
			}
		}

		numbered := func(i, number int) string {
			if number == 0 {
				return fromPath[i].methodName
			}
			return fromPath[i].methodName + strconv.Itoa(number)
		}
		numbers := distinctNumbers(len(fromPath), numbered, func(name string) bool { return owners[name] == "" })
		for i, number := range numbers {
			o := fromPath[i]
			if number != 0 && o.asked == "" {
				o.asked, o.askedOwner = o.methodName, owners[o.methodName]
			}
			o.methodName = numbered(i, number)
			owners[o.methodName] = o.location()
		}
	}
}

// reportOperations adds a warning for each operation no code is generated for,
// and an info message for each that gave a method name up to another one.
func (b *baseCodeGenerator) reportOperations() {
	for i := range b.operations {
		switch o := &b.operations[i]; {
		case o.misplaced:
			b.addIssue(o.location(), fmt.Sprintf("additionalOperations cannot hold %s, which is a field of the path item: no code is generated for the operation", o.method), SeverityWarning)
		case o.custom:
			b.addIssue(o.location(), fmt.Sprintf("custom method %s is not supported: no code is generated for the operation", stringutil.Quoted(o.method)), SeverityWarning)
		case o.duplicate:
			b.addIssue(o.location(), fmt.Sprintf("duplicate method name %s - skipping", stringutil.Quoted(o.methodName)), SeverityWarning)
		case o.asked != "":
			b.addIssue(o.location(), fmt.Sprintf("%s has the method name %s: this one is named %s",
				stringutil.QuotedPath(o.askedOwner), stringutil.Quoted(o.asked), stringutil.Quoted(o.methodName)), SeverityInfo)
		}
	}
}

// checkClientOperations returns an error when the client does not hold every
// operation that has a method name to itself, less those reported as failed.
func (b *baseCodeGenerator) checkClientOperations() error {
	return checkOperationCount("client method", b.result.GeneratedOperations, count(b.operations.named())-b.failedOperations)
}

// checkOperationCount returns an error when the number of generated items of a
// kind is not the number of operations they are generated for.
func checkOperationCount(kind string, got, want int) error {
	if got != want {
		return fmt.Errorf("generated %d %s(s) for %d operation(s)", got, kind, want)
	}
	return nil
}

// checkFileNames returns an error when two files have one name, compared
// ignoring case, since writing them keeps only the last.
func checkFileNames(files []GeneratedFile) error {
	seen := make(map[string]string, len(files))
	for i := range files {
		key := strings.ToLower(files[i].Name)
		if first, ok := seen[key]; ok {
			return fmt.Errorf("two generated files would be written as one: %s and %s", first, files[i].Name)
		}
		seen[key] = files[i].Name
	}
	return nil
}
