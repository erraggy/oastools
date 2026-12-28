// ignored.go tracks whether the walk is inside a part of the document that has no
// effect: what stands beside a $ref in a Reference Object, a header the
// specification says SHALL be ignored, the headers of an encoding that does not
// apply, the requestBody of a method that has none at OAS 3.0, or a field the
// version does not have.
//
// The rules for `type` and for an object's own fields do not apply there, but for
// one: a path parameter of a path item under components.pathItems must have
// `required: true` at OAS 3.0 as well. The older rules for schemas and header names
// still apply, except in the schema of an OAS 2.0 response or body parameter, in
// the requestBody of a callback's operation, and under the keywords OAS 3.1
// brought: none of these is walked where it is ignored.

package validator

import (
	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/parser"
)

// enterIgnored marks what is walked from here on as ignored if ignored is true,
// and returns the earlier state for leaveIgnored:
//
//	defer v.leaveIgnored(v.enterIgnored(v.isReference(param.Ref, path)))
func (v *Validator) enterIgnored(ignored bool) (outer bool) {
	outer = v.ignored
	v.ignored = outer || ignored
	return outer
}

func (v *Validator) leaveIgnored(outer bool) { v.ignored = outer }

// skipsIgnored reports whether the walk is inside what is ignored, in a place
// where no rule for a schema or a header reads that.
func (v *Validator) skipsIgnored() bool { return v.skipIgnored && v.ignored }

// withIgnoredSkipped runs walk with skipIgnored set.
func (v *Validator) withIgnoredSkipped(walk func()) {
	outer := v.skipIgnored
	v.skipIgnored = true
	walk()
	v.skipIgnored = outer
}

// isReference reports whether the object at path is a Reference Object, given its
// $ref. The parser leaves out a $ref of the wrong type and reports it, and the
// object is one all the same.
func (v *Validator) isReference(ref string, path docpath.Route) bool {
	return ref != "" || v.hasTypeFault(path, "$ref")
}

// ignoresRequestBody reports whether a requestBody has no effect on an operation
// of method, as a Path Item spells it. At OAS 3.0 it "is only supported in HTTP
// methods where the HTTP 1.1 specification has explicitly defined semantics for
// request bodies", and otherwise "SHALL be ignored". From 3.1 it is permitted.
func (v *Validator) ignoresRequestBody(method string) bool {
	if !isOAS30x(v.oasVersion) {
		return false
	}
	switch method {
	case httputil.MethodPost, httputil.MethodPut, httputil.MethodPatch:
		return false
	}
	return true
}

// mediaTypeIsRef reports whether mt is a Reference Object, which OAS 3.2 allows
// in place of a Media Type Object. The parser's type has no field for the $ref.
func (v *Validator) mediaTypeIsRef(mt *parser.MediaType) bool {
	if v.oasVersion < parser.OASVersion320 {
		return false
	}
	_, isRef := mt.Extra["$ref"].(string)
	return isRef
}

// encodingUse is how much of an Encoding Object applies where it stands, least
// first.
type encodingUse int

const (
	// encodingIgnored is for a media type that is not encoded by property.
	encodingIgnored encodingUse = iota
	// encodingWithoutHeaders is for application/x-www-form-urlencoded, which has
	// no place for a header: "This field SHALL be ignored if the media type is not
	// a multipart".
	encodingWithoutHeaders
	// encodingInFormData is for multipart/form-data, where an encoding that writes
	// `style`, `explode` or `allowReserved` has its contentType ignored.
	encodingInFormData
	// encodingApplies is for any other multipart, where it is those three that are
	// ignored.
	encodingApplies
)

// encodingUseIn returns how much of the encoding of mt applies, where mediaType is
// its key in a content map. Before OAS 3.2 "the encoding field SHALL only apply to
// Request Body Objects".
//
// An entry of an encoding map that names no property is taken to apply, though
// OAS 3.2 says it SHALL be ignored (#454).
func (v *Validator) encodingUseIn(mt *parser.MediaType, mediaType string, inRequestBody bool) encodingUse {
	if mt == nil || (mt.Encoding == nil && mt.ItemEncoding == nil && mt.PrefixEncoding == nil) {
		return encodingIgnored // spares reading the media type
	}
	if !inRequestBody && !v.encodesAnyContent() {
		return encodingIgnored
	}
	return encodingUseOf(mediaType)
}

func encodingUseOf(mediaType string) encodingUse {
	switch httputil.MediaTypeEssence(mediaType) {
	case "application/x-www-form-urlencoded":
		return encodingWithoutHeaders
	case "multipart/form-data":
		return encodingInFormData
	}
	if httputil.IsMultipart(mediaType) {
		return encodingApplies
	}
	return encodingIgnored
}

// nestedEncodingUse returns how much of the encodings that enc nests applies, where
// use is how much of enc, at path, does. The media type they encode is the
// contentType of enc, a list of which one entry is enough. Where it is not written
// its default is never a multipart or a form, and where it is ignored they are too.
func (v *Validator) nestedEncodingUse(enc *parser.Encoding, path docpath.Route, use encodingUse) encodingUse {
	if use == encodingIgnored || !v.encodesAnyContent() {
		return encodingIgnored
	}
	if use != encodingApplies && v.serializesByStyle(enc, path) {
		return encodingIgnored
	}
	nested := encodingIgnored
	for mediaType := range httputil.SplitMediaTypes(enc.ContentType) {
		nested = max(nested, encodingUseOf(mediaType))
	}
	return nested
}

// serializesByStyle reports whether enc, at path, writes `style`, `explode` or
// `allowReserved`, of each of which OAS 3.2 says: "If a value is explicitly defined,
// then the value of contentType (implicit or explicit) SHALL be ignored." One the
// parser left out for the type of its value is written.
//
// The parser's type does not tell `style: ""` from a field that is not there, so it
// does not count.
func (v *Validator) serializesByStyle(enc *parser.Encoding, path docpath.Route) bool {
	return enc.Style != "" || enc.Explode != nil || enc.HasAllowReserved() ||
		v.hasTypeFault(path, "style") || v.hasTypeFault(path, "explode") || v.hasTypeFault(path, "allowReserved")
}

// positionalUse returns how much of an itemEncoding or a prefixEncoding applies,
// which are for a multipart alone, given how much of an encoding there would.
func (v *Validator) positionalUse(use encodingUse) encodingUse {
	if use >= encodingInFormData && v.encodesAnyContent() {
		return use
	}
	return encodingIgnored
}

// encodesAnyContent reports whether an encoding applies outside a request body
// and can nest, or be given by position. All of that came with OAS 3.2.
func (v *Validator) encodesAnyContent() bool {
	return !v.oasVersion.IsValid() || v.oasVersion >= parser.OASVersion320
}
