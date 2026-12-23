package parser

import (
	"fmt"

	"github.com/erraggy/oastools/internal/decodehook"
)

func init() { decodehook.Object = decodeObject }

// decodeObject reads object, the plain maps and slices a parse decodes an object
// into, into out, a pointer to an empty object of one of the types below. A key
// the type has no field for goes to Extra, as in a parse, and a value of the
// wrong type is an error, which a parse reports while it returns the rest.
//
// The error matches [ErrInvalidType] and names the first such value by its path
// under object. Two values a parse reads again from the text are errors here,
// since object no longer has the text: a date where a string belongs, and an
// integer of 2^53 or more held as a float64, as a JSON number is. So is a number
// as the version of an Info Object, which a parse reads as text with a warning.
//
// out shares with object the values of Extra and of the fields that hold any
// value, such as example.
func decodeObject(out any, object map[string]any) error {
	f := faults{datesRead: true}
	var decode func(map[string]any)
	switch x := out.(type) {
	case *OAS3Document:
		checkOAS3Document(object, &f)
		decode = x.decodeFromMap
	case *Server:
		checkServer(object, &f)
		decode = x.decodeFromMap
	case *Tag:
		checkTag(object, &f)
		decode = x.decodeFromMap
	case *Response:
		checkResponse(object, &f)
		decode = x.decodeFromMap
	case *MediaType:
		checkMediaType(object, &f)
		decode = x.decodeFromMap
	case *Encoding:
		checkEncoding(object, &f)
		decode = x.decodeFromMap
	case *Example:
		checkExample(object, &f)
		decode = x.decodeFromMap
	case *SecurityScheme:
		checkSecurityScheme(object, &f)
		decode = x.decodeFromMap
	case *OAuthFlows:
		checkOAuthFlows(object, &f)
		decode = x.decodeFromMap
	case *OAuthFlow:
		checkOAuthFlow(object, &f)
		decode = x.decodeFromMap
	case *Discriminator:
		checkDiscriminator(object, &f)
		decode = x.decodeFromMap
	case *XML:
		checkXML(object, &f)
		decode = x.decodeFromMap
	default:
		return fmt.Errorf("parser: no decoder for %T", out)
	}
	if errs := f.listed(); len(errs) > 0 {
		return errs[0]
	}
	if f.rounded != nil {
		return fmt.Errorf("%w: an integer of 2^53 or more is held as a float64, which cannot say which integer was written", ErrInvalidType)
	}
	decode(object)
	return nil
}
