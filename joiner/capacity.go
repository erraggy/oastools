package joiner

import "github.com/erraggy/oastools/parser"

// joinCapacity is the size a join gives its maps before merging: the joined
// paths, the joined schemas (definitions in OAS 2.0) and the origins it
// records. Each is the sum over every document, so the maps do not grow as
// the merge fills them. Names that collide make the sum an overestimate.
type joinCapacity struct {
	paths   int
	schemas int
	origins int
}

// oas2JoinCapacity sizes a join of OAS 2.0 documents.
func oas2JoinCapacity(sources []*parser.OAS2Document) joinCapacity {
	var c joinCapacity
	for _, source := range sources {
		c.paths += len(source.Paths)
		c.schemas += len(source.Definitions)
		c.origins += len(source.Paths) + len(source.Definitions) + len(source.Parameters) +
			len(source.Responses) + len(source.SecurityDefinitions) + len(source.Extra)
	}
	return c
}

// oas3JoinCapacity sizes a join of OAS 3.x documents.
func oas3JoinCapacity(sources []*parser.OAS3Document) joinCapacity {
	var c joinCapacity
	for _, source := range sources {
		c.paths += len(source.Paths)
		c.origins += len(source.Paths) + len(source.Webhooks) + len(source.Extra)
		if source.Components != nil {
			c.schemas += len(source.Components.Schemas)
			c.origins += componentNames(source.Components)
		}
	}
	return c
}

// componentNames counts the names a Components object holds, in every section
// the merge records an origin for.
func componentNames(c *parser.Components) int {
	return len(c.Schemas) + len(c.Responses) + len(c.Parameters) + len(c.Examples) +
		len(c.RequestBodies) + len(c.Headers) + len(c.SecuritySchemes) + len(c.Links) +
		len(c.Callbacks) + len(c.CallbackRefs) + len(c.PathItems) + len(c.MediaTypes) + len(c.Extra)
}
