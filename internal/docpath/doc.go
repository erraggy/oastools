// Package docpath holds the way from a starting point in a document to where a
// walk stands, as its parts, and writes it out as text only when something
// reads it.
//
// A walk pushes a segment on the way into a value and pops it on the way out,
// so the [Path] it carries always describes the node being visited. Most walks
// report at few of the nodes they visit, and building a string at every node
// costs an allocation each time, so the segments are kept apart until
// [Path.String] or [Path.Under] writes them, in one allocation.
//
// A segment keeps its parts apart: a fixed field name ([Path.Field]), a key
// the document's author chose, exactly as written ([Path.Key]), the two
// together ([Path.Child]), and a position in a list ([Path.At]). Written out,
// segments are joined by dots, a key follows its field after a dot, and a
// position follows its field in brackets:
//
//	paths./pets.get.parameters[0]
//	properties.name.allOf[2]
//
// The zero value is an empty path ready to use, and every method of a nil
// *Path does nothing, so a walk that reports nothing can pass nil and pay for
// nothing. A Path describes the visit in progress: a caller that needs it
// afterwards keeps the string, or a [Route] ([Path.RouteUnder]), and not the Path.
//
// [Compare] orders paths written this way with list positions in index
// order, so parameters[2] comes before parameters[10].
package docpath
