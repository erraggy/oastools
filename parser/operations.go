package parser

import "github.com/erraggy/oastools/internal/httputil"

// GetOperations extracts a map of all operations from a PathItem based on the OAS version.
// Returns a map with keys for HTTP methods and values pointing to the corresponding Operation (or nil if not defined).
// The returned map includes methods supported by the specified OAS version:
//   - OAS 2.0: get, put, post, delete, options, head, patch
//   - OAS 3.0-3.1: get, put, post, delete, options, head, patch, trace
//   - OAS 3.2+: get, put, post, delete, options, head, patch, trace, query, plus any additionalOperations entry not keyed by a fixed-field method's name
//
// A nil Path Item has no operations, and the map returned for it is nil. A
// Path Item written with no value is held as nil: an entry of paths, of
// webhooks, of a Callback or of components.pathItems.
//
// The body is shaped to stay within the compiler's inlining budget (cost 80,
// read with go build -gcflags=-m=2 ./parser): once inlined, the map stays off
// the heap in a caller that only ranges it. BenchmarkValidateParsed shows the
// allocations when it is not.
func GetOperations(pathItem *PathItem, version OASVersion) (ops map[string]*Operation) {
	if pathItem != nil {
		ops = map[string]*Operation{
			httputil.MethodGet:     pathItem.Get,
			httputil.MethodPut:     pathItem.Put,
			httputil.MethodPost:    pathItem.Post,
			httputil.MethodDelete:  pathItem.Delete,
			httputil.MethodOptions: pathItem.Options,
			httputil.MethodHead:    pathItem.Head,
			httputil.MethodPatch:   pathItem.Patch,
		}

		// TRACE method is OAS 3.0+
		if version >= OASVersion300 {
			ops[httputil.MethodTrace] = pathItem.Trace
		}

		// QUERY method and additionalOperations are OAS 3.2+
		if version >= OASVersion320 {
			ops[httputil.MethodQuery] = pathItem.Query

			// Include any custom methods from additionalOperations.
			for method, op := range pathItem.AdditionalOperations {
				if _, fixed := ops[method]; fixed {
					// A key that names a method with a fixed field never
					// takes that field's place, which the specification
					// forbids an entry to do anyway.
				} else {
					ops[method] = op
				}
			}
		}
	}
	return
}

// OperationPathSegment returns the path segment that names one operation of a
// path item, given the key and operation GetOperations returned for it.
// GetOperations flattens the custom methods OAS 3.2 allows into the same map as
// the standard ones, but a document holds them under additionalOperations, so a
// path built from the key alone leads nowhere in the document. A caller that
// reports a path from a GetOperations key builds its segment here.
//
// The operation is compared, not just the key, because the key cannot say which
// one GetOperations returned: below 3.2 it ignores additionalOperations, so an
// entry there is not the operation a standard key names. The segment is
// "additionalOperations.<method>" only when the operation returned is the
// additional one, and the key otherwise.
func OperationPathSegment(pathItem *PathItem, method string, op *Operation) string {
	if pathItem != nil && op != nil && pathItem.AdditionalOperations[method] == op {
		return "additionalOperations." + method
	}
	return method
}
