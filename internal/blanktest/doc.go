// Package blanktest builds documents that hold a blank entry in every map of
// pointers the parser types have.
//
// A key written with no value, such as `Blank:` under `components.schemas`,
// is kept by every parse with a nil value, so code ranging one of these maps
// meets nil. The documents are filled by reflection over the parser types, so
// a map added to them is covered without a change here.
package blanktest
