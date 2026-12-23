// ignored.go tracks whether the walk is inside a part of the document that has no
// effect: what stands beside a $ref in a Reference Object, a header the
// specification says SHALL be ignored, or a keyword the version does not have.
//
// The rules for `type` and for an object's own fields do not apply there. The
// older rules for schemas and header names still do.

package validator

import "github.com/erraggy/oastools/parser"

// enterIgnored marks what is walked from here on as ignored if ignored is true,
// and returns the earlier state for leaveIgnored:
//
//	defer v.leaveIgnored(v.enterIgnored(param.Ref != ""))
func (v *Validator) enterIgnored(ignored bool) (outer bool) {
	outer = v.ignored
	v.ignored = outer || ignored
	return outer
}

func (v *Validator) leaveIgnored(outer bool) { v.ignored = outer }

// mediaTypeIsRef reports whether mt is a Reference Object, which OAS 3.2 allows
// in place of a Media Type Object. The parser's type has no field for the $ref.
func (v *Validator) mediaTypeIsRef(mt *parser.MediaType) bool {
	if v.oasVersion < parser.OASVersion320 {
		return false
	}
	_, isRef := mt.Extra["$ref"].(string)
	return isRef
}
