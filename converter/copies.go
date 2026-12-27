// copies.go holds what a conversion writes at several places from one thing of
// its source: a schema for each media type, and a long text.

package converter

import "github.com/erraggy/oastools/parser"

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

// longText is the length from which the converter keeps one copy of a text it
// makes for several places. A shorter one costs no more than what names it does.
const longText = 256

// oneText returns text, or the equal text it was given before. A document can
// use one long $ref many times through a YAML alias, and rewriting it would make
// a text of its own for each use.
func (c *Converter) oneText(text string) string {
	if len(text) < longText {
		return text
	}
	if held, ok := c.texts[text]; ok {
		return held
	}
	if c.texts == nil {
		c.texts = make(map[string]string)
	}
	c.texts[text] = text
	return text
}
