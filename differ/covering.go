package differ

import (
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/parser"
)

// Where a document stops listing a status code or a media type, a more general entry
// can cover it from then on: a range such as 4XX or the default response, or a media
// type range. Where it starts to list one, that entry covered it before. The
// functions here say what the one taking over from the other does to a client.

// coveringResponse returns the entry that describes an answer with a code the document
// does not list, or nil.
func coveringResponse(responses *parser.Responses, code string) (key string, response *parser.Response) {
	if httputil.IsNumericStatusCode(code) {
		codes := code[:1] + "XX"
		if response, ok := responses.Codes[codes]; ok {
			return codes, orEmpty(response)
		}
	}
	return httputil.ResponsesKeyDefault, responses.Default
}

// coveringMediaType returns the entry that describes a body of a media type the
// document does not list. One with parameters covers no other.
func coveringMediaType(content map[string]foldedEntry[*parser.MediaType], mediaType string) (*parser.MediaType, bool) {
	var covering *parser.MediaType
	best := 0
	for key, entry := range content {
		if rank, ok := httputil.MediaTypeMatchRank(key, mediaType); ok && rank > best && key == httputil.MediaTypeEssence(key) {
			covering, best = entry.value, rank
		}
	}
	return covering, best > 0
}

// replaced returns the effect of an object of the target standing where one of the
// source did, as compare says of what the two are or refer to.
func replaced[T any](kind refKind[T], before, after *T, compare func(before, after *T) effect) effect {
	before, after = orEmpty(before), orEmpty(after)
	if ref := kind.ref(before); ref != "" && ref == kind.ref(after) {
		return 0
	}
	beforeName, before, _, beforeOK := follow(kind.source, kind.sourcePrefix, before, kind.ref, nil)
	afterName, after, _, afterOK := follow(kind.target, kind.targetPrefix, after, kind.ref, nil)
	switch {
	case !beforeOK || !afterOK:
		return unknown
	case beforeName != "" && beforeName == afterName:
		return 0 // compared where it is declared
	}
	return compare(before, after)
}

func (d *Differ) responseReplaced(before, after *parser.Response) effect {
	return replaced(d.responseRefs(), before, after, func(before, after *parser.Response) effect {
		return d.schemaReplaced(before.Schema, after.Schema) | d.contentReplaced(before.Content, after.Content) | d.headersReplaced(before.Headers, after.Headers)
	})
}

// headersReplaced takes a header that the entry of the target lacks as one removed:
// a client that read it no longer finds it, and one that sent it is no longer heard.
// A Content-Type entry, which OAS 3 says is ignored, describes nothing in either
// document, so it stands for no header there.
func (d *Differ) headersReplaced(before, after map[string]*parser.Header) effect {
	source, target := foldMap(before, httputil.HeaderKey), foldMap(after, httputil.HeaderKey)
	var change effect
	for key, entry := range source {
		if ignoredHeader(d.sourceVersion, entry.name) {
			continue
		}
		if other, exists := target[key]; exists && !ignoredHeader(d.targetVersion, other.name) {
			change |= replaced(d.headerRefs(), entry.value, other.value, d.headerReplaced)
		} else {
			change |= unknown
		}
	}
	for key, entry := range target {
		if ignoredHeader(d.targetVersion, entry.name) {
			continue
		}
		before, exists := source[key]
		if (!exists || ignoredHeader(d.sourceVersion, before.name)) && headerRequired(d.targetRefs.headers, entry.value) {
			change |= narrowed
		}
	}
	return change
}

func (d *Differ) headerReplaced(before, after *parser.Header) effect {
	if (before.Content == nil) != (after.Content == nil) {
		return unknown
	}
	change := d.schemaReplaced(before.Schema, after.Schema) | d.contentReplaced(before.Content, after.Content)
	if before.Required != after.Required {
		change |= requiredEffect(after.Required)
	}
	if before.Type != after.Type {
		change |= typeEffect(before.Type, after.Type)
	}
	return change
}

// contentReplaced takes a media type added to be harmless, as it is wherever nothing
// covered it.
func (d *Differ) contentReplaced(before, after map[string]*parser.MediaType) effect {
	target := foldMap(after, httputil.MediaTypeKey)
	var change effect
	for key, entry := range foldMap(before, httputil.MediaTypeKey) {
		if other, exists := target[key]; exists {
			change |= d.mediaTypeReplaced(entry.value, other.value)
		} else {
			change |= unknown
		}
	}
	return change
}

func (d *Differ) mediaTypeReplaced(before, after *parser.MediaType) effect {
	return replaced(d.mediaTypeRefs("media type", CategoryResponse), before, after, func(before, after *parser.MediaType) effect {
		return d.schemaReplaced(before.Schema, after.Schema) | d.schemaReplaced(before.ItemSchema, after.ItemSchema)
	})
}

func (d *Differ) schemaReplaced(before, after *parser.Schema) effect {
	var change effect
	if !d.covers(inTarget, after, before) {
		change |= narrowed
	}
	// Another version changes what a request may hold, and widened breaks a response.
	if !coversAll(before, after) {
		change |= widened
	}
	return change
}
