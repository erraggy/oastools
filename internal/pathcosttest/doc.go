// Package pathcosttest checks that what a run costs does not grow with the
// length of a name times the number of things below it.
//
// The author of a document chooses how long a name is (a path template, a
// component name, a property name) and how many nodes sit below it. Code that
// builds the text of a path at every node it visits, whether or not anything
// reads it, copies the name once for each of them, so a run can cost thousands of
// times the document. A path is handed down as its steps instead (a docpath.Route
// or a docpath.Path) and written only where something keeps it.
//
// [Document] writes a document from a template: the same one with a long name
// and with a short one. [Check] runs a function over both and requires that the
// long name costs no more than a fixed number of copies of itself, however many
// nodes are below it.
package pathcosttest
