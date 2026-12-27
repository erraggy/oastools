// declared_schema.go copies the schema of a value OAS 2.0 declares inline. A
// parameter or header takes a few keywords from it, and the component a $ref
// names can hold any number of others, which a copy made for each use of the
// component would copy each time only to drop them.

package converter

import (
	"maps"

	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// undeclared returns s without the keywords holding schemas that no inline
// declaration takes anything from. What is left holds the schemas of an array's
// elements, and what the passes of rewriteOAS3SchemaToOAS2 report on s itself.
func undeclared(s *parser.Schema) parser.Schema {
	own := *s
	own.Properties, own.PatternProperties, own.DependentSchemas, own.Defs = nil, nil, nil, nil
	own.AdditionalProperties, own.UnevaluatedProperties, own.UnevaluatedItems = nil, nil, nil
	own.PropertyNames, own.Not, own.Contains, own.ContentSchema = nil, nil, nil, nil
	own.If, own.Then, own.Else = nil, nil, nil
	return own
}

// nothingToReport reports whether rewriteOAS3SchemaToOAS2 has nothing to say
// about the keywords that undeclared takes out of s. The answer is remembered,
// since a component is asked about at each use.
func (c *Converter) nothingToReport(s *parser.Schema) bool {
	if s.Properties == nil && s.PatternProperties == nil && s.DependentSchemas == nil && s.Defs == nil &&
		s.AdditionalProperties == nil && s.UnevaluatedProperties == nil && s.UnevaluatedItems == nil &&
		s.PropertyNames == nil && s.Not == nil && s.Contains == nil && s.ContentSchema == nil &&
		s.If == nil && s.Then == nil && s.Else == nil {
		return true
	}
	quiet, known := c.quietSchemas[s]
	if known {
		return quiet
	}
	holdsList := func(value any) bool {
		_, list := value.([]*parser.Schema)
		return list
	}
	quiet = true
	walkSchemas(s, func(sub *parser.Schema) {
		// What s itself holds under any other keyword stays, and is reported from
		// there.
		quiet = quiet && !holdsList(sub.AdditionalProperties) && !holdsList(sub.UnevaluatedProperties) && !holdsList(sub.UnevaluatedItems) &&
			(sub == s || !holdsRefWithSibling(sub) && sub.Discriminator == nil && len(sub.PrefixItems) == 0 && !holdsList(sub.AdditionalItems))
	})
	if c.quietSchemas == nil {
		c.quietSchemas = make(map[*parser.Schema]bool)
	}
	c.quietSchemas[s] = quiet
	return quiet
}

// copyDeclared returns a copy of s, the schema of an inline declaration, for
// rewriteOAS3SchemaToOAS2 to change. The values s holds (its enum, const and
// default, and those of its extensions) are shared with s: no pass changes one,
// and the declaration is given copies of its own.
func (c *Converter) copyDeclared(s *parser.Schema) *parser.Schema {
	if s == nil {
		return nil
	}
	own := *s
	// Beside a $ref the keywords are part of what a pass reports.
	if s.Ref == "" && c.nothingToReport(s) {
		own = undeclared(s)
	}
	own.Enum, own.Const, own.Default, own.Extra = nil, nil, nil, nil
	own.Example, own.Examples = nil, nil
	own.Items, own.PrefixItems = nil, nil
	copied := own.DeepCopy()
	copied.Enum, copied.Const, copied.Default, copied.Extra = s.Enum, s.Const, s.Default, maps.Clone(s.Extra)
	// The elements are declarations too. An array keeps the first position of a
	// tuple only, and what the others lose is reported from their copies.
	switch items := s.Items.(type) {
	case *parser.Schema:
		copied.Items = c.copyDeclared(items)
	case []*parser.Schema:
		copied.Items = c.copyEachDeclared(items)
	default:
		copied.Items = items
	}
	copied.PrefixItems = c.copyEachDeclared(s.PrefixItems)
	return copied
}

// copyEachDeclared is copyDeclared for each of schemas.
func (c *Converter) copyEachDeclared(schemas []*parser.Schema) []*parser.Schema {
	if schemas == nil {
		return nil
	}
	copied := make([]*parser.Schema, len(schemas))
	for i, s := range schemas {
		copied[i] = c.copyDeclared(s)
	}
	return copied
}

// declaredSize is about how many bytes the declaration s amounts to takes.
func (c *Converter) declaredSize(s *parser.Schema) int64 {
	if c.output.max == 0 {
		return 0
	}
	var size int64
	for s != nil {
		size = plus(size, itemsBytes+plus(writtenSize(s.Extra), plus(writtenSize(s.Default), writtenSize(s.Format)+writtenSize(s.Pattern))))
		if s.Const != nil {
			size = plus(size, writtenSize(s.Const))
		} else {
			size = plus(size, writtenSize(s.Enum))
		}
		s = firstElement(s)
	}
	return size
}

// firstElement returns the schema an Items Object is made from for s, or nil
// where s is no array or gives its elements none.
func firstElement(s *parser.Schema) *parser.Schema {
	if schemautil.GetPrimaryType(s) != schemaTypeArray {
		return nil
	}
	if len(s.PrefixItems) > 0 {
		return s.PrefixItems[0]
	}
	for _, element := range schemautil.SchemaOrBoolSchemas(s.Items) {
		return element
	}
	return nil
}
