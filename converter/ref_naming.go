// ref_naming.go says which schemas a $ref of the document in conversion can name,
// for a report on a schema that is read only where one does.

package converter

import (
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// refNaming is whether the converter knows what every $ref of a document names.
type refNaming int

const (
	// refNamingUnread is a document not yet read for it.
	refNamingUnread refNaming = iota
	refNamingKnown
	refNamingUnknown
)

// canBeNamed reports whether a deep $ref names s, or s has an identifier of its
// own that a $ref may name it by.
func canBeNamed(s *parser.Schema) bool {
	return s.ID != "" || s.Anchor != "" || s.DynamicAnchor != "" || hasRefMark(s.Extra)
}

// everyRefKnown reports whether canBeNamed is true of every schema that the
// document in conversion reads through a $ref and that is not a component. It
// reads the document the first time a conversion asks.
func (c *Converter) everyRefKnown() bool {
	if c.refNaming == refNamingUnread {
		c.refNaming = refNamingUnknown
		if c.readsOnlyKnownRefs() {
			c.refNaming = refNamingKnown
		}
	}
	return c.refNaming == refNamingKnown
}

// readsOnlyKnownRefs reports whether every reference of the document is a $ref
// that refVisitor reaches and whose target the converter knows. A $dynamicRef is
// not one, and neither is a reference in what the parser keeps undecoded, such as
// an extension or a draft-07 `definitions`.
func (c *Converter) readsOnlyKnownRefs() bool {
	known := true
	// The parser decodes a reference keyword into a field, so its name is a
	// string of the document only as a key of what is not decoded.
	complete := eachString(c.source, func(text string) {
		switch text {
		case "$ref", "$dynamicRef", "$recursiveRef":
			known = false
		}
	})
	if !known || !complete {
		return false
	}
	v := &refVisitor{visit: func(_ []string, n refNode) {
		schema, _ := n.object.(*parser.Schema)
		if schema != nil && schema.DynamicRef != "" || n.ref != nil && *n.ref != "" && !c.knowsTarget(n) {
			known = false
		}
	}}
	v.root(c.source)
	return known
}

// knowsTarget reports whether the $ref of n names a whole component, or a place
// that markDeepRefs marked. Any other may name a schema by a URI or an anchor,
// or lead to another document that names one here.
func (c *Converter) knowsTarget(n refNode) bool {
	ref := *n.ref
	if c.moved.standsIn(ref) {
		return true
	}
	if _, local := pathutil.CutRefPrefix(ref, "#/"); local {
		return !deepLocalRef(ref)
	}
	// Only a discriminator mapping has no extensions, and it may hold the name of
	// a component in place of a $ref.
	_, component := c.sourceSchemas[ref]
	return n.kind == refKindSchema && n.extra == nil && component
}
