package validator

import (
	"fmt"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/inforules"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/operationid"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// validateInfoObject reports the internal/inforules problems for info, which
// the builder checks too.
func (v *Validator) validateInfoObject(info *parser.Info, version parser.OASVersion, result *ValidationResult, baseURL string) {
	for _, p := range inforules.Check(info, version) {
		opts := []func(*ValidationError){
			withSpecRef(fmt.Sprintf("%s#%s", baseURL, p.Object)),
			withField(p.Field),
		}
		if p.Value != "" {
			opts = append(opts, withValue(p.Value))
		}
		v.addError(result, docpath.RouteOf(p.Path), p.Message, opts...)
	}
}

// validateTags validates the document's Tag Objects. `name` is REQUIRED in the
// Tag Object of OAS 2.0 and every 3.x version.
func (v *Validator) validateTags(tags []*parser.Tag, result *ValidationResult) {
	for i, tag := range tags {
		if tag == nil || tag.Name != "" {
			continue // a null entry holds nothing to check
		}
		v.addStructureError(result, docpath.Route{}.At("tags", i), "Tag object must have a name", "#tag-object", "name", nil)
	}
}

// wildcardResponseRangesPermitted reports whether the document version defines
// wildcard response ranges (1XX through 5XX) as Responses Object keys.
//
// OAS 3.0 introduced them. The 2.0 Responses Object admits one property per HTTP
// status code and says nothing about ranges, so a 2.0 document writing "2XX"
// names a key its own version does not define. An unrecognized version permits
// them, matching the other version gates.
func wildcardResponseRangesPermitted(version parser.OASVersion) bool {
	return !version.IsValid() || version >= parser.OASVersion300
}

// statusCodeKeyProblem returns the diagnostic for a Responses Object key that is
// no status code, or "" when the key is one. Pass the answer of
// [wildcardResponseRangesPermitted] as allowWildcards.
//
// A numeric code is legal in every version, so only the wildcard range needs the
// version, and it gets its own message: "2XX" is a key most tooling accepts, and
// naming the version that introduced it says more than calling it malformed.
func statusCodeKeyProblem(code string, allowWildcards bool) string {
	switch {
	case httputil.IsNumericStatusCode(code):
		return ""
	case httputil.IsWildcardStatusCode(code):
		if allowWildcards {
			return ""
		}
		return fmt.Sprintf("Invalid HTTP status code: %s (wildcard ranges were introduced in OAS 3.0; OAS 2.0 defines one property per HTTP status code)", stringutil.Quoted(code))
	default:
		return fmt.Sprintf("Invalid HTTP status code: %s", stringutil.Quoted(code))
	}
}

// validateResponsesNotEmpty reports a Responses Object that holds no response.
// Every version says it MUST contain at least one response code. An absent
// object is not this rule's concern: 2.0 and 3.0.x report it as a missing field,
// and 3.1 and later make the field optional.
//
// It is called from the walks that reach every operation, so the position of the
// operation (paths, webhooks, callbacks, component path items, additional
// operations) does not decide whether it is checked.
func (v *Validator) validateResponsesNotEmpty(responses *parser.Responses, path docpath.Route, result *ValidationResult) {
	if !responses.IsEmpty() || v.faultEntries(path, "responses") > 0 {
		return // a response of the wrong type is one, which the parser reported
	}
	v.addError(result, path.Field("responses"),
		"Responses Object must contain at least one response code (a status code, a range such as 2XX, or default)",
		withSpecRef(v.specRef("#responses-object")),
		withField("responses"),
	)
}

// validateResponseStatusCodes validates HTTP status codes in an operation's responses.
// This helper is shared by both OAS 2.0 and OAS 3.x operation validators, so it
// reads the version off the Validator rather than taking it as an argument.
func (v *Validator) validateResponseStatusCodes(responses *parser.Responses, path docpath.Route, result *ValidationResult, baseURL string) {
	if responses == nil {
		return
	}

	// A document declaring only `default` covers every code, so it satisfies
	// the success check below. The decoders route that key to Responses.Default
	// rather than into Codes, so it is not observable from the loop.
	hasSuccess := responses.Default != nil

	allowWildcards := wildcardResponseRangesPermitted(v.oasVersion)

	for code := range responses.Codes {
		// Validate the HTTP status code format, which the document's version
		// scopes: a numeric code is legal everywhere, a wildcard only from 3.0.
		if problem := statusCodeKeyProblem(code, allowWildcards); problem != "" {
			v.addError(result, path.Child("responses", code), problem,
				withSpecRef(fmt.Sprintf("%s#responses-object", baseURL)),
				withValue(code),
			)
			// A key already reported as malformed says nothing about which
			// responses the operation defines, so it cannot answer the success
			// question below either.
			continue
		}

		// In strict mode, warn about non-standard status codes. The question is
		// whether the code is one the HTTP RFCs register, which only a numeric
		// code can be: a wildcard range names a class of codes, so the registry
		// has nothing to say about it and a permitted range is not irregular.
		if v.StrictMode && httputil.IsNumericStatusCode(code) && !httputil.IsStandardStatusCode(code) {
			v.addWarning(result, path.Child("responses", code),
				fmt.Sprintf("Non-standard HTTP status code: %s (not defined in HTTP RFCs)", stringutil.Quoted(code)),
				withSpecRef(fmt.Sprintf("%s#responses-object", baseURL)),
				withValue(code),
			)
		}

		if httputil.IsSuccessStatusCode(code) {
			hasSuccess = true
		}
	}
	// An empty object is already an error, which says more than this would.
	if !hasSuccess && v.StrictMode && !responses.IsEmpty() {
		v.addWarning(result, path.Field("responses"),
			"Operation should define at least one successful response (2XX or default)",
			withSpecRef(fmt.Sprintf("%s#responses-object", baseURL)),
		)
	}
}

// operationSite is where an operation is: under method in item, the path item
// name of the map pathType.
type operationSite struct {
	pathType, name string
	item           *parser.PathItem
	method         string
	op             *parser.Operation
}

func (s operationSite) route() docpath.Route {
	return docpath.OperationAt(docpath.Route{}.Child(s.pathType, s.name), s.item.AdditionalOperations, s.method, s.op)
}

// checkDuplicateOperationIds checks for duplicate operationIds in a set of operations
// and reports errors when found. Adds the operations to seen as it processes them.
// ref is the reference to the path item.
func (v *Validator) checkDuplicateOperationIds(
	pathItem *parser.PathItem,
	operations map[string]*parser.Operation,
	pathType string,
	pathPattern string,
	ref string,
	seen *operationid.Seen[operationSite],
	result *ValidationResult,
	baseURL string,
) {
	// Sorted by method name, so the operation a duplicate names as the first is
	// the same on every run.
	for _, method := range maputil.SortedKeys(operations) {
		op := operations[method]
		if op == nil || op.OperationID == "" {
			continue
		}

		site := operationSite{pathType: pathType, name: pathPattern, item: pathItem, method: method, op: op}

		if firstSeenAt, duplicate := seen.Add(operationid.Of(ref, op.ResolvedFrom, method, op.OperationID), site); duplicate {
			v.addError(result, site.route(),
				fmt.Sprintf("Duplicate operationId '%s' (first seen at %s)", stringutil.Quoted(op.OperationID), firstSeenAt.route().Quoted()),
				withSpecRef(fmt.Sprintf("%s#operation-object", baseURL)),
				withField("operationId"),
				withValue(op.OperationID),
			)
		}
	}
}
