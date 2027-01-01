package converter

import (
	"fmt"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// An OAS 2.0 response holds one example for each media type, keyed by it, and an
// OAS 3.x response holds them in its Media Type Objects. Examples constrain
// nothing, so one that is lost is only noted.

// responseExamplesToContent writes each of examples, the field of the OAS 2.0
// response at path, as the example of its media type in content. It reports each
// whose media type content does not have.
func (c *Converter) responseExamplesToContent(examples map[string]any, content map[string]*parser.MediaType, result *ConversionResult, path docpath.Route) {
	for _, name := range maputil.SortedKeys(examples) {
		at := path.Child("examples", name)
		media := mediaTypeNamed(content, name)
		switch {
		case examples[name] == nil:
			c.addInfoWithContext(result, at, "Response example is dropped: it is null", "An example written as null cannot be told from none")
		case media == nil || media.Example != nil:
			c.addInfoWithContext(result, at, "Response example is dropped: the response has no such media type",
				"OAS 2.0 requires the media type of an example to be one the operation produces. Add it to 'produces' to keep the example")
		default:
			media.Example = parser.DeepCopyExtensionValue(examples[name])
		}
	}
}

// mediaTypeNamed returns the entry of content for the media type name, which is
// written in any case, or nil.
func mediaTypeNamed(content map[string]*parser.MediaType, name string) *parser.MediaType {
	if media := content[name]; media != nil {
		return media
	}
	key := httputil.MediaTypeKey(name)
	for _, mediaType := range maputil.SortedKeys(content) {
		if httputil.MediaTypeKey(mediaType) == key {
			return content[mediaType]
		}
	}
	return nil
}

// contentToResponseExamples returns the examples field of an OAS 2.0 response for
// the content of the OAS 3.x response at path, whose media types order lists. Of
// several named examples the first by name that holds a value is kept, as OAS 2.0
// has room for one, and the rest are reported.
func (c *Converter) contentToResponseExamples(content map[string]*parser.MediaType, order []string, result *ConversionResult, path docpath.Route) map[string]any {
	var examples map[string]any
	for _, mediaType := range order {
		media := content[mediaType]
		if media == nil || media.Example == nil && len(media.Examples) == 0 {
			continue
		}
		value, kept := media.Example, ""
		if value == nil {
			for _, name := range maputil.SortedKeys(media.Examples) {
				if v, ok := exampleValue(media.Examples[name]); ok {
					value, kept = v, name
					break
				}
			}
		}
		if value != nil {
			if examples == nil {
				examples = make(map[string]any, len(order))
			}
			examples[mediaType] = parser.DeepCopyExtensionValue(value)
		}
		c.reportNamedResponseExamples(media, kept, value != nil, result, path.Child("content", mediaType).Field("examples"))
	}
	return examples
}

// reportNamedResponseExamples notes what an OAS 2.0 response leaves out of the named
// examples of media. kept is the one written as the example of its media type, empty
// where hasValue says another value was, or none.
func (c *Converter) reportNamedResponseExamples(media *parser.MediaType, kept string, hasValue bool, result *ConversionResult, at docpath.Route) {
	if len(media.Examples) == 0 {
		return
	}
	const context = "An OAS 2.0 response has one example for each media type, without a name"
	example, named := media.Examples[kept]
	switch {
	case !hasValue:
		c.addInfoWithContext(result, at, "Response examples are dropped: none holds its value in the document", context)
	case !named:
		c.addInfoWithContext(result, at, "Response examples are dropped: 'example' is kept", context)
	case len(media.Examples) > 1:
		c.addInfoWithContext(result, at,
			fmt.Sprintf("Response has %d named examples, keeping the value of '%s'", len(media.Examples), quotedName(kept)), context)
	case example.Summary != "" || example.Description != "":
		c.addInfoWithContext(result, at,
			fmt.Sprintf("The one named example '%s' is kept without its summary and description", quotedName(kept)), context)
	}
}
