// Package decodehook lets a package of this module read one object with the
// decoder a parse uses, which parser does not export.
package decodehook

// Object reads object, the plain maps and slices of a parsed document, into out,
// a pointer to an empty value of one of the parser's types. The parser package
// sets it, so it is there for any package that imports parser.
var Object func(out any, object map[string]any) error
