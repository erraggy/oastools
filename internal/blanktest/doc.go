// Package blanktest builds documents that hold a blank entry in every map of
// pointers the parser types have.
//
// A key written with no value, such as `Blank:` under `components.schemas`,
// is kept by every parse with a nil value, so code ranging one of these maps
// meets nil. The documents are filled by reflection over the parser types, so
// a map added to them is covered without a change here.
//
// [OAS3] and [OAS2] build an OAS 3.2 and an OAS 2.0 document with a blank
// entry in every map of pointers. [Count] counts the blank entries a document
// holds per map field, [Fields] names every map field a document can reach,
// and [AsParsed] turns a count of a built document into what a parse of it
// keeps. [CountAt] counts only the fields a version defines: a field a later
// OAS 3 version added is listed in introduced with that version, and a
// conversion to an earlier version is held to CountAt.
//
// The package's tests sweep eight documents: the two above, each built in Go
// and parsed, and two more, one per version, in which every kind of component
// is written blank and used where that kind is used (by a $ref, or for a
// security scheme by a security requirement naming it), each parsed with
// references resolved and not. Over each the sweep runs validate, fix,
// convert to every version, join (with itself and with a document holding no
// blank entry), overlay, diff, generate, walk, httpvalidator, and every
// exported Builder and ServerBuilder method after FromDocument, copying the
// document and owning it. Every join schema strategy runs on the parsed filled
// documents and the unresolved reference documents, and accept-left on the
// rest; every generator layout (one file, split by count, by tag and by path)
// runs on the parsed filled documents, and the split-by-count layout on the
// rest. The documents fix, convert, join, overlay and the builder return, and
// the diff result, are written as JSON and YAML. No call may panic or fail,
// but for a join that refuses a collision. The default fixes, a join with a
// document holding no blank entry, an overlay that does not touch them and a
// builder made from the document have to keep every blank entry, and a
// conversion within OAS 3 or within OAS 2.0 every one in a field the target
// version defines.
//
// A new entry point is added to the sweep, and a new MCP tool to the MCP
// server's sweep in internal/mcpserver/blank_entries_test.go.
package blanktest
