package parser

// Declares reports whether T has a field for key. A parse puts such a key's
// value in that field and keeps every other key of the object in Extra, so an
// Extra map moved to a T must not hold a key T declares: the YAML writer panics
// on it and the JSON writer lets it replace the field.
func Declares[T OAS2Document | OAS3Document | Parameter | Schema](key string) bool {
	switch any((*T)(nil)).(type) {
	case *OAS2Document:
		return declaresOAS2Document(key)
	case *OAS3Document:
		return declaresOAS3Document(key)
	case *Parameter:
		return declaresParameter(key)
	case *Schema:
		return declaresSchema(key)
	}
	return false
}
