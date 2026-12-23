package generator

import (
	"fmt"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// documentOperation is one operation under the document's paths.
type documentOperation struct {
	path   string
	method string
	op     *parser.Operation

	// methodName is the Go method name generated for the operation.
	methodName string

	// segment is the path segment that names the operation in the document, which
	// differs from method for an OAS 3.2 custom method.
	segment string

	// custom is true for an entry of additionalOperations, which no code is
	// generated for.
	custom bool

	// duplicate is true when an operation before this one has the same
	// methodName. One Go method cannot stand for both, so the first keeps it.
	duplicate bool
}

// location is the operation's path in the document, as issues report it.
func (o *documentOperation) location() string {
	return "paths." + o.path + "." + o.segment
}

// documentOperations lists the operations of paths that the version defines,
// ordered by path and then by method in the order of httpMethods. The custom
// methods of a path item come after its other operations.
func documentOperations(paths parser.Paths, version parser.OASVersion) []documentOperation {
	var list []documentOperation
	seen := make(map[string]bool)
	for _, path := range maputil.SortedKeys(paths) {
		item := paths[path]
		if item == nil {
			continue
		}
		operations := parser.GetOperations(item, version)
		add := func(method string, custom bool) {
			op := operations[method]
			if op == nil {
				return
			}
			o := documentOperation{
				path:       path,
				method:     method,
				op:         op,
				methodName: operationToMethodName(op, path, method),
				segment:    parser.OperationPathSegment(item, method, op),
				custom:     custom,
			}
			if !custom {
				o.duplicate = seen[o.methodName]
				seen[o.methodName] = true
			}
			list = append(list, o)
		}
		for _, method := range httpMethods {
			add(method, false)
		}
		if len(item.AdditionalOperations) == 0 {
			continue
		}
		for _, method := range maputil.SortedKeys(operations) {
			if !slices.Contains(httpMethods, method) {
				add(method, true)
			}
		}
	}
	return list
}

// reportCustomMethods adds a warning for each operation no code is generated
// for because its method is a custom one.
func (b *baseCodeGenerator) reportCustomMethods() {
	for i := range b.operations {
		if o := &b.operations[i]; o.custom {
			b.addIssue(o.location(), fmt.Sprintf("custom method %s is not supported: no code is generated for the operation", o.method), SeverityWarning)
		}
	}
}

// reportSplitClientDuplicates adds a warning for each operation left out of a
// split client because another one has its method name. The server generator
// reports the same operations, so nothing is added when it runs too.
func (b *baseCodeGenerator) reportSplitClientDuplicates() {
	for i := range b.operations {
		o := &b.operations[i]
		if !o.duplicate {
			continue
		}
		b.reportedOperations++
		if !b.g.GenerateServer {
			b.addIssue(o.location(), fmt.Sprintf("duplicate method name %s - skipping", o.methodName), SeverityWarning)
		}
	}
}

// checkClientOperations returns an error when the client holds fewer operations
// than the document and the difference was not reported.
func (b *baseCodeGenerator) checkClientOperations() error {
	total := 0
	for i := range b.operations {
		if !b.operations[i].custom {
			total++
		}
	}
	return checkOperationCount("client method", b.result.GeneratedOperations, total-b.reportedOperations)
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
