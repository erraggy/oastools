package parser

// Declares reports whether a reader of T places key in a field. A parse does
// for the field's own name, and encoding/json, which T's UnmarshalJSON reads
// with, does for that name spelled in another letter case too. Every other key
// of the object is kept in Extra.
//
// So an Extra map moved to a T must not hold a key T declares: the YAML writer
// panics on the field's own name, and written as JSON the object holds two
// values for the field, of which a reader that places the key there keeps one.
func Declares[T OAS2Document | OAS3Document | Parameter | Schema](key string) bool {
	switch any((*T)(nil)).(type) {
	case *OAS2Document:
		return declaresOAS2DocumentJSON([]byte(key))
	case *OAS3Document:
		return declaresOAS3DocumentJSON([]byte(key))
	case *Parameter:
		return declaresParameterJSON([]byte(key))
	case *Schema:
		return declaresSchemaJSON([]byte(key))
	}
	return false
}
