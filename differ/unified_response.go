package differ

import (
	"fmt"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// diffLinkUnified compares individual Link objects
func (d *Differ) diffLinkUnified(source, target *parser.Link, path string, result *DiffResult) {
	source, target = orEmpty(source), orEmpty(target)
	if source.Ref != target.Ref && !diffRefs(d, d.linkRefs(), source, target, path, result, d.diffLinkUnified) {
		return
	}

	if source.OperationRef != target.OperationRef {
		d.addChange(result, path+".operationRef", ChangeTypeModified, CategoryResponse,
			SeverityWarning, source.OperationRef, target.OperationRef, "operationRef changed")
	}

	if source.OperationID != target.OperationID {
		d.addChange(result, path+".operationId", ChangeTypeModified, CategoryResponse,
			SeverityWarning, source.OperationID, target.OperationID, "operationId changed")
	}

	if source.Description != target.Description {
		d.addChange(result, path+".description", ChangeTypeModified, CategoryResponse,
			SeverityInfo, source.Description, target.Description, "description changed")
	}

	// Compare Link extensions
	d.diffExtrasUnified(source.Extra, target.Extra, path, result)
}

// diffResponseLinksUnified compares response link maps
func (d *Differ) diffResponseLinksUnified(source, target map[string]*parser.Link, path string, result *DiffResult) {
	if len(source) == 0 && len(target) == 0 {
		return
	}

	// Find removed links
	for name, sourceLink := range source {
		if _, exists := target[name]; !exists {
			d.addChange(result, fmt.Sprintf("%s.links.%s", path, name), ChangeTypeRemoved, CategoryResponse,
				SeverityWarning, sourceLink, nil, fmt.Sprintf("response link %q removed", name))
		}
	}

	// Find added or modified links
	for name, targetLink := range target {
		sourceLink, exists := source[name]
		if !exists {
			d.addChange(result, fmt.Sprintf("%s.links.%s", path, name), ChangeTypeAdded, CategoryResponse,
				SeverityInfo, nil, targetLink, fmt.Sprintf("response link %q added", name))
			continue
		}

		// Compare link details
		d.diffLinkUnified(sourceLink, targetLink, fmt.Sprintf("%s.links.%s", path, name), result)
	}
}

// diffResponseExamplesUnified compares response example maps
func (d *Differ) diffResponseExamplesUnified(source, target map[string]any, path string, result *DiffResult) {
	if len(source) == 0 && len(target) == 0 {
		return
	}

	// Find removed examples
	for name, sourceExample := range source {
		if _, exists := target[name]; !exists {
			d.addChange(result, fmt.Sprintf("%s.examples.%s", path, name), ChangeTypeRemoved, CategoryResponse,
				SeverityInfo, sourceExample, nil, fmt.Sprintf("response example %q removed", name))
		}
	}

	// Find added examples (we don't deep-compare example values)
	for name, targetExample := range target {
		if _, exists := source[name]; !exists {
			d.addChange(result, fmt.Sprintf("%s.examples.%s", path, name), ChangeTypeAdded, CategoryResponse,
				SeverityInfo, nil, targetExample, fmt.Sprintf("response example %q added", name))
		}
	}
}

// diffHeaderUnified compares individual Header objects
func (d *Differ) diffHeaderUnified(source, target *parser.Header, path string, result *DiffResult) {
	source, target = orEmpty(source), orEmpty(target)
	if source.Ref != target.Ref && !diffRefs(d, d.headerRefs(), source, target, path, result, d.diffHeaderUnified) {
		return
	}

	// Description change (simple only reports it always, breaking only if source had one)
	if source.Description != target.Description {
		if d.Mode == ModeSimple || source.Description != "" {
			d.addChange(result, path+".description", ChangeTypeModified, CategoryResponse,
				SeverityInfo, source.Description, target.Description, "header description changed")
		}
	}

	// Required changed
	if source.Required != target.Required {
		d.addChange(result, path+".required", ChangeTypeModified, CategoryResponse,
			d.grade(requiredEffect(target.Required), SeverityError, SeverityInfo),
			source.Required, target.Required, fmt.Sprintf("required changed from %v to %v", source.Required, target.Required))
	}

	// Deprecated changed (simple mode only)
	if d.Mode == ModeSimple && source.Deprecated != target.Deprecated {
		d.addChange(result, path+".deprecated", ChangeTypeModified, CategoryResponse,
			SeverityInfo, source.Deprecated, target.Deprecated, fmt.Sprintf("deprecated changed from %v to %v", source.Deprecated, target.Deprecated))
	}

	// Type changed
	if source.Type != target.Type {
		// The empty name of a side without a type, which has a schema or content
		// instead, relates to no other.
		d.addChange(result, path+".type", ChangeTypeModified, CategoryResponse,
			d.grade(typeEffect(source.Type, target.Type), SeverityError, SeverityWarning), source.Type, target.Type, fmt.Sprintf("type changed from %q to %q", source.Type, target.Type))
	}

	// Style changed (simple mode only)
	if d.Mode == ModeSimple && source.Style != target.Style {
		d.addChange(result, path+".style", ChangeTypeModified, CategoryResponse,
			SeverityInfo, source.Style, target.Style, fmt.Sprintf("style changed from %q to %q", source.Style, target.Style))
	}

	// Schema comparison (OAS 3.x)
	switch {
	case source.Schema != nil && target.Schema != nil:
		d.diffValueSchemaUnified(source.Schema, target.Schema, path+".schema", result)
	case source.Schema == nil && target.Schema != nil:
		d.addChange(result, path+".schema", ChangeTypeAdded, CategoryResponse,
			d.grade(schemaBesideEffect(nil, target.Schema, source.Content != nil), SeverityError, SeverityInfo), nil, target.Schema, "header schema added")
	case source.Schema != nil:
		d.addChange(result, path+".schema", ChangeTypeRemoved, CategoryResponse,
			d.grade(schemaBesideEffect(source.Schema, nil, target.Content != nil), SeverityError, SeverityWarning), source.Schema, nil, "header schema removed")
	}
	d.diffValueContentUnified(source.Content, target.Content, CategoryResponse, path, result)

	// Compare Header extensions
	d.diffExtrasUnified(source.Extra, target.Extra, path, result)
}

// headerRequired reports whether a header is required, reading a $ref through the
// document's reusable headers. One that cannot be followed is not known to be.
func headerRequired(headers map[string]*parser.Header, header *parser.Header) bool {
	if header == nil {
		return false
	}
	_, target, _, ok := follow(headers, pathutil.RefPrefixHeaders, header, headerRef, nil)
	return ok && target.Required
}

// diffResponseHeadersUnified compares header maps
func (d *Differ) diffResponseHeadersUnified(source, target map[string]*parser.Header, path string, result *DiffResult) {
	if len(source) == 0 && len(target) == 0 {
		return
	}

	sourceFolded := foldMap(source, httputil.HeaderKey)
	targetFolded := foldMap(target, httputil.HeaderKey)

	// Find removed headers
	for key, entry := range sourceFolded {
		if _, exists := targetFolded[key]; !exists {
			// An optional one too: a client that read it no longer finds it, and
			// one that sent it in answer to a webhook is no longer heard. A
			// Content-Type entry, which OAS 3 says is ignored, described nothing.
			severity := d.grade(unknown, SeverityError, SeverityWarning)
			if ignoredHeader(d.sourceVersion, entry.name) {
				severity = SeverityWarning
			}
			d.addChange(result, fmt.Sprintf("%s.headers.%s", path, entry.name), ChangeTypeRemoved, CategoryResponse,
				severity, entry.value, nil, fmt.Sprintf("response header %q removed", entry.name))
		}
	}

	// Find added or modified headers
	for key, targetEntry := range targetFolded {
		sourceEntry, exists := sourceFolded[key]
		if !exists {
			severity := SeverityInfo
			if headerRequired(d.targetRefs.headers, targetEntry.value) && !ignoredHeader(d.targetVersion, targetEntry.name) {
				severity = d.grade(narrowed, SeverityError, SeverityInfo)
			}
			d.addChange(result, fmt.Sprintf("%s.headers.%s", path, targetEntry.name), ChangeTypeAdded, CategoryResponse,
				severity, nil, targetEntry.value, fmt.Sprintf("response header %q added", targetEntry.name))
			continue
		}

		// Compare header details
		at := d.at
		d.at.ignored = ignoredHeader(d.sourceVersion, sourceEntry.name) && ignoredHeader(d.targetVersion, targetEntry.name)
		d.diffHeaderUnified(sourceEntry.value, targetEntry.value, fmt.Sprintf("%s.headers.%s", path, sourceEntry.name), result)
		d.at = at
	}
}

// ignoredHeader reports whether a response header of the given name describes
// nothing in a document of the given version: OAS 3 says that a Content-Type entry
// is ignored. OAS 2.0 has no such rule.
func ignoredHeader(version parser.OASVersion, name string) bool {
	return version != parser.OASVersion20 && httputil.IsIgnoredHeaderField(name)
}

// diffResponseSchemaUnified compares the schema of a response body: a media
// type's, or in OAS 2.0 the response's own.
func (d *Differ) diffResponseSchemaUnified(source, target *parser.Schema, path string, result *DiffResult) {
	d.diffWholeSchemaUnified(source, target, CategoryResponse, path, result)
}

// diffWholeSchemaUnified compares the schema of a whole value, which either side may
// lack. The category is that of what holds the schema.
func (d *Differ) diffWholeSchemaUnified(source, target *parser.Schema, category ChangeCategory, path string, result *DiffResult) {
	switch {
	case source != nil && target != nil:
		d.diffValueSchemaUnified(source, target, path, result)
	case source != nil:
		d.addChange(result, path, ChangeTypeRemoved, category,
			d.grade(acceptedEffect(source, nil), SeverityError, SeverityWarning), source, nil, "schema removed")
	case target != nil:
		d.addChange(result, path, ChangeTypeAdded, category,
			d.grade(acceptedEffect(nil, target), SeverityError, SeverityInfo), nil, target, "schema added")
	}
}

// diffMediaTypeUnified compares individual MediaType objects
func (d *Differ) diffMediaTypeUnified(source, target *parser.MediaType, path string, result *DiffResult) {
	d.diffMediaTypeInUnified(source, target, CategoryResponse, path, result)
}

// diffMediaTypeInUnified compares MediaType objects held by something of the given
// category.
func (d *Differ) diffMediaTypeInUnified(source, target *parser.MediaType, category ChangeCategory, path string, result *DiffResult) {
	source, target = orEmpty(source), orEmpty(target)
	// A Media Type $ref has nothing beside it to compare.
	if mediaTypeRef(source) != mediaTypeRef(target) {
		diffRefs(d, d.mediaTypeRefs("media type", category), source, target, path, result, func(source, target *parser.MediaType, path string, result *DiffResult) {
			d.diffMediaTypeInUnified(source, target, category, path, result)
		})
		return
	}

	// Compare schemas if present
	d.diffWholeSchemaUnified(source.Schema, target.Schema, category, path+".schema", result)

	// OAS 3.2+ sequential media type fields
	d.diffMediaTypeItemSchemaUnified(source.ItemSchema, target.ItemSchema, category, path+".itemSchema", SeverityInfo, result)
	d.diffEncodingPointerUnified(source.ItemEncoding, target.ItemEncoding, category, path+".itemEncoding", result)
	d.diffPrefixEncodingsUnified(source.PrefixEncoding, target.PrefixEncoding, category, path+".prefixEncoding", result)

	// Compare MediaType extensions
	d.diffExtrasUnified(source.Extra, target.Extra, path, result)
}

// diffValueContentUnified compares the content of a parameter or a header, which holds
// the one media type its value is written in. A value written in another one is not read
// as it was. Content that takes the place of a schema is graded with the schema.
func (d *Differ) diffValueContentUnified(source, target map[string]*parser.MediaType, category ChangeCategory, path string, result *DiffResult) {
	if len(source) == 0 || len(target) == 0 {
		return
	}
	sourceFolded := foldMap(source, httputil.MediaTypeKey)
	targetFolded := foldMap(target, httputil.MediaTypeKey)
	for key, entry := range sourceFolded {
		at := fmt.Sprintf("%s.content.%s", path, entry.name)
		if other, exists := targetFolded[key]; exists {
			d.diffMediaTypeInUnified(entry.value, other.value, category, at, result)
			continue
		}
		d.addChange(result, at, ChangeTypeRemoved, category,
			d.grade(unknown, SeverityError, SeverityWarning), entry.value, nil, fmt.Sprintf("media type %q removed", entry.name))
	}
	for key, entry := range targetFolded {
		if _, exists := sourceFolded[key]; !exists {
			d.addChange(result, fmt.Sprintf("%s.content.%s", path, entry.name), ChangeTypeAdded, category,
				SeverityInfo, nil, entry.value, fmt.Sprintf("media type %q added", entry.name))
		}
	}
}

// diffResponseContentUnified compares response content maps
func (d *Differ) diffResponseContentUnified(source, target map[string]*parser.MediaType, path string, result *DiffResult) {
	if len(source) == 0 && len(target) == 0 {
		return
	}

	sourceFolded := foldMap(source, httputil.MediaTypeKey)
	targetFolded := foldMap(target, httputil.MediaTypeKey)

	// Find removed media types
	for key, entry := range sourceFolded {
		if _, exists := targetFolded[key]; !exists {
			// A client that asks for it by an Accept header is refused, and one that
			// answers a webhook can no longer send it.
			d.addChange(result, fmt.Sprintf("%s.content.%s", path, entry.name), ChangeTypeRemoved, CategoryResponse,
				d.grade(unknown, SeverityError, SeverityWarning), entry.value, nil, fmt.Sprintf("response media type %q removed", entry.name))
		}
	}

	// Find added or modified media types
	for key, targetEntry := range targetFolded {
		sourceEntry, exists := sourceFolded[key]
		if !exists {
			var change effect
			if covering, ok := coveringMediaType(sourceFolded, key); ok {
				change = d.mediaTypeReplaced(covering, targetEntry.value)
			}
			d.addChange(result, fmt.Sprintf("%s.content.%s", path, targetEntry.name), ChangeTypeAdded, CategoryResponse,
				d.grade(change, SeverityError, SeverityInfo), nil, targetEntry.value, fmt.Sprintf("response media type %q added", targetEntry.name))
			continue
		}

		// Compare media type details
		d.diffMediaTypeUnified(sourceEntry.value, targetEntry.value, fmt.Sprintf("%s.content.%s", path, sourceEntry.name), result)
	}
}

// diffResponseUnified compares individual Response objects
func (d *Differ) diffResponseUnified(source, target *parser.Response, path string, result *DiffResult) {
	source, target = orEmpty(source), orEmpty(target)
	if source.Ref != target.Ref && !diffRefs(d, d.responseRefs(), source, target, path, result, d.diffResponseUnified) {
		return
	}

	// Description change (simple mode always reports, breaking only if source had one)
	if source.Description != target.Description {
		if d.Mode == ModeSimple || source.Description != "" {
			d.addChange(result, path+".description", ChangeTypeModified, CategoryResponse,
				SeverityInfo, source.Description, target.Description, "response description changed")
		}
	}

	// Compare the OAS 2.0 body schema. Against OAS 3.x it is not compared, since
	// there the schema is under content.
	if d.bothOAS2 {
		d.diffResponseSchemaUnified(source.Schema, target.Schema, path+".schema", result)
	}

	// Compare Response headers
	d.diffResponseHeadersUnified(source.Headers, target.Headers, path, result)

	// Compare Response content
	d.diffResponseContentUnified(source.Content, target.Content, path, result)

	// Compare Response links
	d.diffResponseLinksUnified(source.Links, target.Links, path, result)

	// Compare Response examples
	d.diffResponseExamplesUnified(source.Examples, target.Examples, path, result)

	// Compare Response extensions
	d.diffExtrasUnified(source.Extra, target.Extra, path, result)
}

// diffResponsesUnified compares Responses objects
func (d *Differ) diffResponsesUnified(source, target *parser.Responses, path string, result *DiffResult) {
	if source == nil && target == nil {
		return
	}

	if source == nil {
		d.addChange(result, path, ChangeTypeAdded, CategoryResponse,
			SeverityInfo, nil, target, "responses added")
		return
	}

	if target == nil {
		d.addChange(result, path, ChangeTypeRemoved, CategoryResponse,
			SeverityError, source, nil, "responses removed")
		return
	}

	// Compare the default response, which covers every code not listed
	// individually. It has its own field rather than a Codes entry, so the
	// loops below cannot see it.
	switch {
	case source.Default != nil && target.Default != nil:
		d.diffResponseUnified(source.Default, target.Default, path+"[default]", result)
	case source.Default != nil:
		// Removing the default takes the documented behavior of every code not
		// listed individually with it, including the success case when no 2XX
		// is declared, so it is graded like a removed success code. The
		// severity applies in ModeBreaking; addChange discards it otherwise.
		d.addChange(result, path+"[default]", ChangeTypeRemoved, CategoryResponse,
			SeverityError, source.Default, nil, "default response removed")
	case target.Default != nil:
		d.addChange(result, path+"[default]", ChangeTypeAdded, CategoryResponse,
			SeverityInfo, nil, target.Default, "default response added")
	}

	// Compare Responses Object extensions
	d.diffExtrasUnified(source.Extra, target.Extra, path, result)

	// Compare individual response codes
	for code, sourceResp := range source.Codes {
		targetResp, exists := target.Codes[code]
		if !exists {
			// A client that answers a webhook can no longer send it. One that receives
			// it may wait for a success code, or get what the range or the default that
			// covers it now says of it. Without one, nothing is said of it any more.
			change, message := narrowed, fmt.Sprintf("response code %s removed", code)
			if key, covering := coveringResponse(target, code); covering != nil {
				if taken := d.responseReplaced(sourceResp, covering); taken != 0 {
					change |= taken
					message += fmt.Sprintf("; %q covers it now, and may say something else of it", key)
				}
			}
			severity := d.grade(change, SeverityError, SeverityWarning)
			if d.Mode == ModeBreaking && isSuccessCode(code) {
				severity = SeverityError
			}
			d.addChange(result, fmt.Sprintf("%s[%s]", path, code), ChangeTypeRemoved, CategoryResponse,
				severity, sourceResp, nil, message)
			continue
		}

		// Compare response details
		d.diffResponseUnified(sourceResp, targetResp, fmt.Sprintf("%s[%s]", path, code), result)
	}

	// Find added response codes
	for code, targetResp := range target.Codes {
		if _, exists := source.Codes[code]; !exists {
			// New error codes might indicate new failure modes
			harmless := SeverityInfo
			if d.Mode == ModeBreaking && isErrorCode(code) {
				harmless = SeverityWarning
			}
			var change effect
			message := fmt.Sprintf("response code %s added", code)
			if key, covering := coveringResponse(source, code); covering != nil {
				if change = d.responseReplaced(covering, targetResp); change != 0 {
					message += fmt.Sprintf("; %q covered it before, and may have said something else of it", key)
				}
			}
			d.addChange(result, fmt.Sprintf("%s[%s]", path, code), ChangeTypeAdded, CategoryResponse,
				d.grade(change, SeverityError, harmless), nil, targetResp, message)
		}
	}
}
