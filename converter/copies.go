// copies.go holds what a conversion writes at several places from one thing of
// its source: a schema for each media type, and a long text.

package converter

import (
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// contentOf returns a content map giving each of mediaTypes schema, or none
// where schema is nil. Each media type has a schema of its own, of which the
// first is schema itself, and a name listed again adds nothing.
func (c *Converter) contentOf(mediaTypes []string, schema *parser.Schema) map[string]*parser.MediaType {
	// Every name counts, since every one is read.
	c.output.addNames(mediaTypes, mediaTypeBytes)
	content := make(map[string]*parser.MediaType)
	for _, mediaType := range mediaTypes {
		if _, listed := content[mediaType]; listed {
			continue
		}
		own := schema
		if schema != nil && len(content) > 0 {
			c.output.addCopy(schema)
			own = schema.DeepCopy()
		}
		content[mediaType] = &parser.MediaType{Schema: own}
	}
	return content
}

// longText is the length from which the converter remembers what it made of a
// text. Making something of a shorter one costs no more than looking it up does.
const longText = 256

// refForm names what oneText makes of a text.
type refForm int

const (
	// rewrittenRef is a $ref as the refRewriter of the conversion spells it.
	rewrittenRef refForm = iota
	// parameterRef is the OAS 2.0 $ref to the parameter of a name.
	parameterRef
	// requestBodyRef is the $ref to the request body of a name.
	requestBodyRef
	// movedRef is the $ref to a pointer into the converted document.
	movedRef
)

// madeText is a text that oneText was given and what it was to make of it.
type madeText struct {
	form refForm
	from string
}

// oneText returns what write makes of from, which is the same for one form and
// one text throughout a conversion. A document can use one long $ref many times
// through a YAML alias, and rewriting it would make a text of its own for each
// use.
func (c *Converter) oneText(form refForm, from string, write func(string) string) string {
	if len(from) < longText {
		return write(from)
	}
	key := madeText{form, from}
	if text, ok := c.texts[key]; ok {
		return text
	}
	if c.texts == nil {
		c.texts = make(map[madeText]string)
	}
	text := write(from)
	c.texts[key] = text
	return text
}

// oas2ParameterRef returns the $ref to the OAS 2.0 parameter called name.
func (c *Converter) oas2ParameterRef(name string) string {
	return c.oneText(parameterRef, name, func(name string) string { return pathutil.ParameterRef(name, true) })
}
