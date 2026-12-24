// ignored.go tracks whether the walk is inside a part of the document that has no
// effect: what stands beside a $ref in a Reference Object, a header the
// specification says SHALL be ignored, the headers of an encoding that does not
// apply, or a keyword the version does not have.
//
// The rules for `type` and for an object's own fields do not apply there. The
// older rules for schemas and header names still do, except in the schema of an
// OAS 2.0 response or body parameter.

package validator

import (
	"strings"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/parser"
)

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
	// encodingApplies is for a multipart.
	encodingApplies
)

// encodingUseIn returns how much of the encoding of mt applies, where mediaType is
// its key in a content map. Before OAS 3.2 "the encoding field SHALL only apply to
// Request Body Objects".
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
	switch {
	case httputil.IsMultipart(mediaType):
		return encodingApplies
	case httputil.MediaTypeEssence(mediaType) == "application/x-www-form-urlencoded":
		return encodingWithoutHeaders
	}
	return encodingIgnored
}

// nestedEncodingUse returns how much of the encodings that enc nests applies. The
// media type they encode is the contentType of enc, a list of which one entry is
// enough. Where it is not written its default is never a multipart or a form.
func (v *Validator) nestedEncodingUse(enc *parser.Encoding, use encodingUse) encodingUse {
	if use == encodingIgnored || !v.encodesAnyContent() {
		return encodingIgnored
	}
	nested := encodingIgnored
	for mediaType := range strings.SplitSeq(enc.ContentType, ",") {
		nested = max(nested, encodingUseOf(mediaType))
	}
	return nested
}

// positionalUse returns how much of an itemEncoding or a prefixEncoding applies,
// which are for a multipart alone, given how much of an encoding there would.
func (v *Validator) positionalUse(use encodingUse) encodingUse {
	if use == encodingApplies && v.encodesAnyContent() {
		return encodingApplies
	}
	return encodingIgnored
}

// encodesAnyContent reports whether an encoding applies outside a request body
// and can nest, or be given by position. All of that came with OAS 3.2.
func (v *Validator) encodesAnyContent() bool {
	return !v.oasVersion.IsValid() || v.oasVersion >= parser.OASVersion320
}
