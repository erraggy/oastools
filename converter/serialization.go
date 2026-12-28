// serialization.go maps how an array is joined between the two spellings: OAS
// 2.0's collectionFormat and OAS 3.x's style with explode.
//
// A query parameter and a form field default to different joinings in the two
// versions (2.0 "csv", 3.x one value per element), so the mapping writes the
// fields even where the source wrote none. A path parameter and a header default
// to comma separated in both.

package converter

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/parser"
)

// The OAS 2.0 collectionFormat values with an OAS 3.x equivalent. An empty value
// is "csv".
const (
	collectionCSV   = "csv"
	collectionMulti = "multi"
	collectionSSV   = "ssv"
	collectionPipes = "pipes"
)

// formSerialization returns the style and explode that give a query value or a
// form field the joining collectionFormat names. A nil explode means the OAS 3.x
// default already does. ok is false for a format OAS 3.x cannot express, which
// is written as comma separated.
func formSerialization(format string) (style string, explode *bool, ok bool) {
	switch format {
	case "", collectionCSV:
		return paramutil.StyleForm, new(false), true
	case collectionMulti:
		return "", nil, true
	case collectionSSV:
		return paramutil.StyleSpaceDelimited, new(false), true
	case collectionPipes:
		return paramutil.StylePipeDelimited, new(false), true
	default:
		return paramutil.StyleForm, new(false), false
	}
}

// writeOAS3Serialization gives converted, the OAS 3.x form of the OAS 2.0
// parameter param, the joining param's array has.
func (c *Converter) writeOAS3Serialization(param, converted *parser.Parameter, result *ConversionResult, path docpath.Route) {
	if param.Type != schemaTypeArray {
		return
	}
	switch param.In {
	case parser.ParamInQuery:
		style, explode, ok := formSerialization(param.CollectionFormat)
		converted.Style, converted.Explode = style, explode
		if !ok {
			c.reportCollectionFormat(param.CollectionFormat, "Parameter", result, path)
		}
	case parser.ParamInPath, parser.ParamInHeader:
		c.reportNonCSV(param.CollectionFormat, "Parameter", result, path)
	}
}

// reportNonCSV reports the collectionFormat of a path parameter or a header,
// where OAS 3.x joins an array with commas only.
func (c *Converter) reportNonCSV(format, subject string, result *ConversionResult, path docpath.Route) {
	if format != "" && format != collectionCSV {
		c.reportCollectionFormat(format, subject, result, path)
	}
}

func (c *Converter) reportCollectionFormat(format, subject string, result *ConversionResult, path docpath.Route) {
	c.addIssueWithContext(result, path,
		fmt.Sprintf("%s uses collectionFormat '%s', which OAS 3.x cannot express here", subject, quoted(format)),
		"The array is written as comma separated")
}

// reportNestedArray reports an array of arrays declared by an OAS 2.0 Items
// Object. No OAS 3.x style says how an inner array is joined.
func (c *Converter) reportNestedArray(items *parser.Items, subject string, result *ConversionResult, path docpath.Route) {
	if items == nil || items.Type != schemaTypeArray {
		return
	}
	c.addIssueWithContext(result, path,
		fmt.Sprintf("%s is a nested array, whose elements OAS 3.x has no way to join", subject),
		fmt.Sprintf("OAS 3.x does not define how an array inside a parameter value is serialized; the inner collectionFormat '%s' is dropped",
			quoted(cmp.Or(items.CollectionFormat, collectionCSV))))
}

// takesEncodingStyle reports whether an Encoding Object's style and explode can
// join an array property of mediaType: form-urlencoded below OAS 3.2, and
// multipart/form-data in 3.1. From 3.2 the Encoding Object of an array property
// applies to each item, so it joins nothing.
// https://spec.openapis.org/oas/v3.2.0.html#encoding-by-name
func (c *Converter) takesEncodingStyle(mediaType string, target parser.OASVersion) bool {
	if target >= parser.OASVersion320 {
		return false
	}
	switch httputil.MediaTypeEssence(mediaType) {
	case mediaTypeURLEncoded:
		return true
	case mediaTypeMultipartForm:
		return c.isOAS31OrLater(target)
	default:
		return false
	}
}

// writeFormEncoding spells each array formData parameter's collectionFormat in
// the Encoding Object of every media type that takes one, and reports the
// parameters a media type sends otherwise.
func (c *Converter) writeFormEncoding(params []*parser.Parameter, content map[string]*parser.MediaType, result *ConversionResult, opPath docpath.Route) {
	for _, param := range params {
		if param.Type != schemaTypeArray {
			continue
		}
		const subject = "formData parameter"
		path := opPath.Child("requestBody.properties", param.Name)
		c.reportNestedArray(param.Items, subject, result, path)

		style, explode, ok := formSerialization(param.CollectionFormat)
		if explode == nil {
			continue
		}
		var encoded, split []string
		for _, mediaType := range maputil.SortedKeys(content) {
			if !c.takesEncodingStyle(mediaType, result.TargetOASVersion) {
				split = append(split, mediaType)
				continue
			}
			encoded = append(encoded, mediaType)
			media := content[mediaType]
			if media.Encoding == nil {
				media.Encoding = make(map[string]*parser.Encoding)
			}
			media.Encoding[param.Name] = &parser.Encoding{Style: style, Explode: new(*explode)}
		}

		var effects []string
		if !ok && len(encoded) > 0 {
			effects = append(effects, "written as comma separated in "+quotedList(encoded, ", "))
		}
		if len(split) > 0 {
			effects = append(effects, "sent as one value per element in "+quotedList(split, ", "))
		}
		if len(effects) == 0 {
			continue
		}
		c.addIssueWithContext(result, path,
			fmt.Sprintf("%s uses collectionFormat '%s', which OAS %s cannot express for every media type here",
				subject, quoted(cmp.Or(param.CollectionFormat, collectionCSV)), result.TargetVersion),
			"The array is "+strings.Join(effects, "; "))
	}
}

// writeOAS2Serialization gives converted, the OAS 2.0 form of the OAS 3.x
// parameter param, the collectionFormat its style and explode amount to, and
// reports what OAS 2.0 cannot say about how the value is written.
func (c *Converter) writeOAS2Serialization(param, converted *parser.Parameter, result *ConversionResult, path docpath.Route) {
	defaultStyle := paramutil.DefaultStyle(param.In)
	style := cmp.Or(param.Style, defaultStyle)
	explode := paramutil.DefaultExplode(style)
	if param.Explode != nil {
		explode = *param.Explode
	}
	isArray := converted.Type == schemaTypeArray
	isQueryArray := isArray && param.In == parser.ParamInQuery

	switch {
	case style == defaultStyle:
		// csv, the OAS 2.0 default, is left unwritten.
		if isQueryArray && explode {
			converted.CollectionFormat = collectionMulti
		}
	case isQueryArray && (style == paramutil.StyleSpaceDelimited || style == paramutil.StylePipeDelimited):
		converted.CollectionFormat = collectionSSV
		if style == paramutil.StylePipeDelimited {
			converted.CollectionFormat = collectionPipes
		}
		if explode {
			c.addIssueWithContext(result, path,
				fmt.Sprintf("Parameter uses style '%s' with explode: true, which OAS 3.x defines no serialization for", style),
				fmt.Sprintf("Written as collectionFormat '%s'", converted.CollectionFormat))
		}
	default:
		context := "OAS 2.0 has no equivalent; the value is described without it"
		if isArray {
			context = "OAS 2.0 has no equivalent; the array is written as comma separated"
		}
		c.addIssueWithContext(result, path, fmt.Sprintf("Parameter uses style '%s'", quoted(style)), context)
	}

	if param.AllowReserved {
		c.addIssueWithContext(result, path,
			"Parameter uses 'allowReserved', which OAS 2.0 does not define; dropped",
			"OAS 2.0 cannot say that reserved characters are sent unencoded")
	}
}
