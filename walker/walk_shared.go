package walker

import (
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// handleRef processes a $ref if ref tracking is enabled.
// It calls the ref handler if set, and returns Stop if the handler requests it.
func (w *Walker) handleRef(ref string, jsonPath pathID, nodeType RefNodeType, state *walkState) Action {
	if w.stopped {
		return Stop
	}
	if !w.trackRefs || w.onRef == nil || ref == "" {
		return Continue
	}

	wc := state.buildContext(jsonPath)
	refInfo := &RefInfo{
		Ref:        ref,
		SourcePath: wc.JSONPath,
		NodeType:   nodeType,
	}
	wc.CurrentRef = refInfo
	action := w.onRef(wc, refInfo)
	releaseContext(wc)
	if action == Stop {
		w.stopped = true
		return Stop
	}

	return Continue
}

// walkParameter walks a Parameter.
func (w *Walker) walkParameter(param *parser.Parameter, basePath pathID, state *walkState) error {
	if param == nil || w.stopped {
		return nil
	}

	// Check for $ref
	if w.handleRef(param.Ref, basePath, RefNodeParameter, state) == Stop {
		return nil
	}

	continueToChildren := true
	if w.onParameter != nil {
		wc := state.buildContext(basePath)
		continueToChildren = w.handleAction(w.onParameter(wc, param))
		releaseContext(wc)
		if w.stopped {
			return nil
		}
	}

	if !continueToChildren {
		return nil
	}

	// Push parameter as parent for nested nodes
	state.pushParent(param, basePath)
	defer state.popParent()

	// Schema (OAS 3.x)
	if param.Schema != nil && w.reaches(reachSchema) {
		schemaState := state.clone()
		schemaState.name = "" // Clear name for nested schemas
		if err := w.walkSchema(param.Schema, w.paths.Field(basePath, "schema"), 0, schemaState); err != nil {
			return err
		}
	}

	// Content (OAS 3.x)
	if param.Content != nil && w.reaches(reachMediaType) {
		if err := w.walkContent(param.Content, w.paths.Field(basePath, "content"), state); err != nil {
			return err
		}
	}

	// Examples
	if param.Examples != nil && w.reaches(reachExample) {
		w.walkExamples(param.Examples, w.paths.Field(basePath, "examples"), state)
	}

	return nil
}

// walkHeaders walks a map of Headers.
func (w *Walker) walkHeaders(headers map[string]*parser.Header, basePath pathID, state *walkState) error {
	for _, name := range maputil.SortedKeys(headers) {
		if w.stopped {
			return nil
		}
		header := headers[name]
		if header != nil {
			if err := w.walkHeader(name, header, w.paths.Key(basePath, "", name), state); err != nil {
				return err
			}
		}
	}
	return nil
}

// walkHeader walks a single Header.
func (w *Walker) walkHeader(name string, header *parser.Header, basePath pathID, state *walkState) error {
	if w.stopped {
		return nil
	}

	headerState := state.clone()
	headerState.name = name

	// Check for $ref
	if w.handleRef(header.Ref, basePath, RefNodeHeader, headerState) == Stop {
		return nil
	}

	continueToChildren := true
	if w.onHeader != nil {
		wc := headerState.buildContext(basePath)
		continueToChildren = w.handleAction(w.onHeader(wc, header))
		releaseContext(wc)
		if w.stopped {
			return nil
		}
	}

	if !continueToChildren {
		return nil
	}

	// Push header as parent for nested nodes
	headerState.pushParent(header, basePath)
	defer headerState.popParent()

	// Schema
	if header.Schema != nil && w.reaches(reachSchema) {
		schemaState := headerState.clone()
		schemaState.name = "" // Clear name for nested schemas
		if err := w.walkSchema(header.Schema, w.paths.Field(basePath, "schema"), 0, schemaState); err != nil {
			return err
		}
	}

	// Content
	if header.Content != nil && w.reaches(reachMediaType) {
		if err := w.walkContent(header.Content, w.paths.Field(basePath, "content"), headerState); err != nil {
			return err
		}
	}

	// Examples
	if header.Examples != nil && w.reaches(reachExample) {
		w.walkExamples(header.Examples, w.paths.Field(basePath, "examples"), headerState)
	}

	return nil
}

// walkContent walks a map of MediaTypes.
func (w *Walker) walkContent(content map[string]*parser.MediaType, basePath pathID, state *walkState) error {
	for _, mtName := range maputil.SortedKeys(content) {
		if w.stopped {
			return nil
		}
		mt := content[mtName]
		if mt != nil {
			if err := w.walkMediaType(mtName, mt, w.paths.Key(basePath, "", mtName), state); err != nil {
				return err
			}
		}
	}
	return nil
}

// walkMediaType walks a single MediaType.
func (w *Walker) walkMediaType(name string, mt *parser.MediaType, basePath pathID, state *walkState) error {
	if w.stopped {
		return nil
	}

	mtState := state.clone()
	mtState.name = name

	continueToChildren := true
	if w.onMediaType != nil {
		wc := mtState.buildContext(basePath)
		continueToChildren = w.handleAction(w.onMediaType(wc, mt))
		releaseContext(wc)
		if w.stopped {
			return nil
		}
	}

	if !continueToChildren {
		return nil
	}

	// Push media type as parent for nested nodes
	mtState.pushParent(mt, basePath)
	defer mtState.popParent()

	// Schema
	if mt.Schema != nil && w.reaches(reachSchema) {
		schemaState := mtState.clone()
		schemaState.name = "" // Clear name for nested schemas
		if err := w.walkSchema(mt.Schema, w.paths.Field(basePath, "schema"), 0, schemaState); err != nil {
			return err
		}
	}

	// ItemSchema (OAS 3.2+)
	if mt.ItemSchema != nil && w.reaches(reachSchema) {
		schemaState := mtState.clone()
		schemaState.name = "" // Clear name for nested schemas
		if err := w.walkSchema(mt.ItemSchema, w.paths.Field(basePath, "itemSchema"), 0, schemaState); err != nil {
			return err
		}
	}

	// Headers of the Encoding Objects
	if w.reaches(reachHeader) {
		if err := w.walkEncodingHeaders(mt, basePath, mtState); err != nil {
			return err
		}
	}

	// Examples
	if mt.Examples != nil && w.reaches(reachExample) {
		w.walkExamples(mt.Examples, w.paths.Field(basePath, "examples"), mtState)
	}

	return nil
}

// walkEncodingHeaders walks the headers of mt's Encoding Objects. A document
// built in Go can hold mt again in the content of one of those headers, so they
// are not entered a second time on the way down.
func (w *Walker) walkEncodingHeaders(mt *parser.MediaType, basePath pathID, state *walkState) error {
	if w.openMediaTypes[mt] {
		return nil
	}
	opened := false
	defer func() {
		if opened {
			delete(w.openMediaTypes, mt)
		}
	}()

	for headersPath, headers := range schemautil.EncodingHeadersAt(mt, basePath, w.paths) {
		if w.stopped {
			return nil
		}
		if !opened {
			if w.openMediaTypes == nil {
				w.openMediaTypes = make(map[*parser.MediaType]bool)
			}
			w.openMediaTypes[mt], opened = true, true
		}
		if err := w.walkHeaders(headers, headersPath, state); err != nil {
			return err
		}
	}
	return nil
}

// walkExamples walks a map of Examples.
func (w *Walker) walkExamples(examples map[string]*parser.Example, basePath pathID, state *walkState) {
	for _, name := range maputil.SortedKeys(examples) {
		if w.stopped {
			return
		}
		ex := examples[name]
		if ex == nil {
			continue
		}

		exPath := w.paths.Key(basePath, "", name)
		exState := state.clone()
		exState.name = name

		// Check for $ref
		if w.handleRef(ex.Ref, exPath, RefNodeExample, exState) == Stop {
			return
		}

		if w.onExample != nil {
			wc := exState.buildContext(exPath)
			w.handleAction(w.onExample(wc, ex))
			releaseContext(wc)
		}
	}
}

// walkSchema walks a Schema and all its nested schemas.
func (w *Walker) walkSchema(schema *parser.Schema, basePath pathID, depth int, state *walkState) error {
	if schema == nil || w.stopped {
		return nil
	}

	// Check for $ref before anything else
	if w.handleRef(schema.Ref, basePath, RefNodeSchema, state) == Stop {
		return nil
	}

	// Check depth limit
	if depth > w.maxDepth {
		if w.onSchemaSkipped != nil {
			wc := state.buildContext(basePath)
			w.onSchemaSkipped(wc, "depth", schema)
			releaseContext(wc)
		}
		return nil
	}

	// Check for cycle
	if w.visitedSchemas[schema] {
		if w.onSchemaSkipped != nil {
			wc := state.buildContext(basePath)
			w.onSchemaSkipped(wc, "cycle", schema)
			releaseContext(wc)
		}
		return nil
	}

	w.visitedSchemas[schema] = true
	defer delete(w.visitedSchemas, schema)

	// Call pre-visit handler
	if w.onSchema != nil {
		wc := state.buildContext(basePath)
		continueToChildren := w.handleAction(w.onSchema(wc, schema))
		releaseContext(wc)
		if !continueToChildren {
			if w.stopped {
				return nil
			}
			return nil // SkipChildren - don't call post handler
		}
	}

	// Push schema as parent for nested schemas
	state.pushParent(schema, basePath)
	defer state.popParent()

	// Walk nested schemas in groups - clear name for nested schemas
	nestedState := state.clone()
	nestedState.name = ""

	if err := w.walkSchemaProperties(schema, basePath, depth, nestedState); err != nil {
		return err
	}
	if err := w.walkSchemaArrayKeywords(schema, basePath, depth, nestedState); err != nil {
		return err
	}
	if err := w.walkSchemaComposition(schema, basePath, depth, nestedState); err != nil {
		return err
	}
	if err := w.walkSchemaConditionals(schema, basePath, depth, nestedState); err != nil {
		return err
	}
	if err := w.walkSchemaMisc(schema, basePath, depth, nestedState); err != nil {
		return err
	}

	// Call post-visit handler after children (but before popParent)
	if w.onSchemaPost != nil && !w.stopped {
		wc := state.buildContext(basePath)
		w.onSchemaPost(wc, schema)
		releaseContext(wc)
	}

	return nil
}

// walkSchemaProperties walks object-related schema keywords.
func (w *Walker) walkSchemaProperties(schema *parser.Schema, basePath pathID, depth int, state *walkState) error {
	// Properties
	for _, name := range maputil.SortedKeys(schema.Properties) {
		if w.stopped {
			return nil
		}
		if prop := schema.Properties[name]; prop != nil {
			propState := state.clone()
			propState.name = name
			if err := w.walkSchema(prop, w.paths.Key(basePath, "properties", name), depth+1, propState); err != nil {
				return err
			}
		}
	}

	// PatternProperties
	for _, pattern := range maputil.SortedKeys(schema.PatternProperties) {
		if w.stopped {
			return nil
		}
		if prop := schema.PatternProperties[pattern]; prop != nil {
			if err := w.walkSchema(prop, w.paths.Key(basePath, "patternProperties", pattern), depth+1, state); err != nil {
				return err
			}
		}
	}

	// AdditionalProperties
	if err := w.walkSchemaOrBool(schema.AdditionalProperties, w.paths.Field(basePath, "additionalProperties"), depth, state); err != nil {
		return err
	}

	// UnevaluatedProperties
	if err := w.walkSchemaOrBool(schema.UnevaluatedProperties, w.paths.Field(basePath, "unevaluatedProperties"), depth, state); err != nil {
		return err
	}

	// PropertyNames
	if schema.PropertyNames != nil {
		if err := w.walkSchema(schema.PropertyNames, w.paths.Field(basePath, "propertyNames"), depth+1, state); err != nil {
			return err
		}
	}

	// DependentSchemas
	for _, name := range maputil.SortedKeys(schema.DependentSchemas) {
		if w.stopped {
			return nil
		}
		if ds := schema.DependentSchemas[name]; ds != nil {
			if err := w.walkSchema(ds, w.paths.Key(basePath, "dependentSchemas", name), depth+1, state); err != nil {
				return err
			}
		}
	}

	return nil
}

// walkSchemaOrBool walks a schema-or-bool field, plus the raw map form that
// [schemautil.SchemaOrBoolSchemas] does not cover.
func (w *Walker) walkSchemaOrBool(field any, basePath pathID, depth int, state *walkState) error {
	// Checked on entry as well as per element: the caller walks several of these
	// fields in a row, so a handler that stopped during an earlier one must not
	// be reached again through the next.
	if w.stopped {
		return nil
	}

	for i, s := range schemautil.SchemaOrBoolSchemas(field) {
		if w.stopped {
			return nil
		}
		if err := w.walkSchema(s, w.paths.Index(basePath, "", i), depth+1, state); err != nil {
			return err
		}
	}

	if m, ok := field.(map[string]any); ok && w.trackMapRefs {
		if ref, ok := m["$ref"].(string); ok && ref != "" {
			if w.handleRef(ref, basePath, RefNodeSchema, state) == Stop {
				return nil
			}
		}
	}

	return nil
}

// walkSchemaArrayKeywords walks array-related schema keywords.
func (w *Walker) walkSchemaArrayKeywords(schema *parser.Schema, basePath pathID, depth int, state *walkState) error {
	// Items
	if err := w.walkSchemaOrBool(schema.Items, w.paths.Field(basePath, "items"), depth, state); err != nil {
		return err
	}

	// AdditionalItems
	if err := w.walkSchemaOrBool(schema.AdditionalItems, w.paths.Field(basePath, "additionalItems"), depth, state); err != nil {
		return err
	}

	// PrefixItems (OAS 3.1+)
	for i, prefixItem := range schema.PrefixItems {
		if w.stopped {
			return nil
		}
		if prefixItem != nil {
			if err := w.walkSchema(prefixItem, w.paths.Index(basePath, "prefixItems", i), depth+1, state); err != nil {
				return err
			}
		}
	}

	// UnevaluatedItems
	if err := w.walkSchemaOrBool(schema.UnevaluatedItems, w.paths.Field(basePath, "unevaluatedItems"), depth, state); err != nil {
		return err
	}

	// Contains
	if schema.Contains != nil {
		if err := w.walkSchema(schema.Contains, w.paths.Field(basePath, "contains"), depth+1, state); err != nil {
			return err
		}
	}

	return nil
}

// walkSchemaComposition walks allOf/anyOf/oneOf/not keywords.
func (w *Walker) walkSchemaComposition(schema *parser.Schema, basePath pathID, depth int, state *walkState) error {
	// AllOf
	for i, sub := range schema.AllOf {
		if w.stopped {
			return nil
		}
		if sub != nil {
			if err := w.walkSchema(sub, w.paths.Index(basePath, "allOf", i), depth+1, state); err != nil {
				return err
			}
		}
	}

	// AnyOf
	for i, sub := range schema.AnyOf {
		if w.stopped {
			return nil
		}
		if sub != nil {
			if err := w.walkSchema(sub, w.paths.Index(basePath, "anyOf", i), depth+1, state); err != nil {
				return err
			}
		}
	}

	// OneOf
	for i, sub := range schema.OneOf {
		if w.stopped {
			return nil
		}
		if sub != nil {
			if err := w.walkSchema(sub, w.paths.Index(basePath, "oneOf", i), depth+1, state); err != nil {
				return err
			}
		}
	}

	// Not
	if schema.Not != nil {
		if err := w.walkSchema(schema.Not, w.paths.Field(basePath, "not"), depth+1, state); err != nil {
			return err
		}
	}

	return nil
}

// walkSchemaConditionals walks if/then/else keywords.
func (w *Walker) walkSchemaConditionals(schema *parser.Schema, basePath pathID, depth int, state *walkState) error {
	if schema.If != nil {
		if err := w.walkSchema(schema.If, w.paths.Field(basePath, "if"), depth+1, state); err != nil {
			return err
		}
	}
	if schema.Then != nil {
		if err := w.walkSchema(schema.Then, w.paths.Field(basePath, "then"), depth+1, state); err != nil {
			return err
		}
	}
	if schema.Else != nil {
		if err := w.walkSchema(schema.Else, w.paths.Field(basePath, "else"), depth+1, state); err != nil {
			return err
		}
	}
	return nil
}

// walkSchemaMisc walks miscellaneous schema keywords.
func (w *Walker) walkSchemaMisc(schema *parser.Schema, basePath pathID, depth int, state *walkState) error {
	// ContentSchema
	if schema.ContentSchema != nil {
		if err := w.walkSchema(schema.ContentSchema, w.paths.Field(basePath, "contentSchema"), depth+1, state); err != nil {
			return err
		}
	}

	// $defs (Defs)
	for _, name := range maputil.SortedKeys(schema.Defs) {
		if w.stopped {
			return nil
		}
		if def := schema.Defs[name]; def != nil {
			defState := state.clone()
			defState.name = name
			if err := w.walkSchema(def, w.paths.Key(basePath, "$defs", name), depth+1, defState); err != nil {
				return err
			}
		}
	}

	return nil
}
