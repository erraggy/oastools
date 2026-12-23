package parser

import "fmt"

// DecodeObject reads a T from the plain maps and slices a parse decodes an
// object into, the way the parse itself does: a key T has no field for goes to
// Extra, and a value of the wrong type is an error rather than a value coerced
// or dropped. Such a map is the value of a specification extension, for one.
//
// The error matches [ErrInvalidType] and names the first such value by its path
// under object. A date where a string belongs is one, since the text it was
// written as is not kept. So is an integer of 2^53 or more held as a float64,
// as a JSON number is, since a float64 cannot say which integer was written.
//
// The T shares with object the values of Extra and of the fields that hold any
// value, such as example.
func DecodeObject[T OAS3Document | Server | Tag | Response | MediaType | Encoding | Example |
	SecurityScheme | OAuthFlows | OAuthFlow | Discriminator | XML](object map[string]any) (*T, error) {
	f := faults{datesRead: true}
	out := new(T)
	var decode func(map[string]any)
	switch x := any(out).(type) {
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
	}
	if errs := f.listed(); len(errs) > 0 {
		return nil, errs[0]
	}
	if f.rounded != nil {
		return nil, fmt.Errorf("%w: an integer of 2^53 or more is held as a float64, which cannot say which integer was written", ErrInvalidType)
	}
	decode(object)
	return out, nil
}
