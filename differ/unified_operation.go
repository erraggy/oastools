package differ

import (
	"fmt"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// diffParameterUnified compares individual Parameter objects
func (d *Differ) diffParameterUnified(source, target *parser.Parameter, path string, result *DiffResult) {
	// Required changed
	if source.Required != target.Required {
		d.addChange(result, path+".required", ChangeTypeModified, CategoryParameter,
			d.grade(requiredEffect(target.Required), SeverityError, SeverityInfo),
			source.Required, target.Required, fmt.Sprintf("required changed from %v to %v", source.Required, target.Required))
	}

	// Type changed
	if source.Type != target.Type {
		// Check for compatible type changes
		severity := SeverityWarning
		if d.Mode == ModeBreaking && !isCompatibleTypeChange(source.Type, target.Type) {
			severity = SeverityError
		}
		d.addChange(result, path+".type", ChangeTypeModified, CategoryParameter,
			severity, source.Type, target.Type, fmt.Sprintf("type changed from %q to %q", source.Type, target.Type))
	}

	// Format changed
	if source.Format != target.Format {
		d.addChange(result, path+".format", ChangeTypeModified, CategoryParameter,
			d.grade(formatEffect(source.Format, target.Format), SeverityError, SeverityWarning), source.Format, target.Format, fmt.Sprintf("format changed from %q to %q", source.Format, target.Format))
	}

	// Schema comparison (OAS 3.x)
	if source.Schema != nil || target.Schema != nil {
		if source.Schema != nil && target.Schema != nil {
			d.diffValueSchemaUnified(source.Schema, target.Schema, path+".schema", result)
		} else if source.Schema == nil {
			d.addChange(result, path+".schema", ChangeTypeAdded, CategoryParameter,
				d.grade(schemaBesideEffect(nil, target.Schema, source.Content != nil), SeverityError, SeverityInfo), nil, target.Schema, "parameter schema added")
		} else {
			d.addChange(result, path+".schema", ChangeTypeRemoved, CategoryParameter,
				d.grade(schemaBesideEffect(source.Schema, nil, target.Content != nil), SeverityError, SeverityWarning), source.Schema, nil, "parameter schema removed")
		}
	}
	d.diffValueContentUnified(source.Content, target.Content, CategoryParameter, path, result)

	// Compare Parameter extensions
	d.diffExtrasUnified(source.Extra, target.Extra, path, result)
}

// inheritedParams are the parameters a path item declares for each document. An
// operation takes them along with its own, and its own override one with the
// same name and location.
type inheritedParams struct {
	source, target []*parser.Parameter
}

// parameterLabel is how a parameter is named in a change's path.
func parameterLabel(param *parser.Parameter) string {
	if param.Ref != "" && param.Name == "" && param.In == "" {
		return "$ref:" + param.Ref
	}
	return param.Name + ":" + param.In
}

// parameterKey is what matches a parameter of one document with one of the other:
// its name and location, except that a body parameter's name has no effect.
func parameterKey(param *parser.Parameter) string {
	if param.In == parser.ParamInBody {
		return parser.ParamInBody
	}
	return paramutil.Key(param)
}

// diffParametersUnified compares the parameter lists two operations effectively take.
func (d *Differ) diffParametersUnified(source, target []*parser.Parameter, path string, result *DiffResult) {
	// Build maps by name+in for easier comparison
	sourceMap := make(map[string]*parser.Parameter)
	for _, param := range source {
		sourceMap[parameterKey(param)] = param
	}

	targetMap := make(map[string]*parser.Parameter)
	for _, param := range target {
		targetMap[parameterKey(param)] = param
	}

	// Find removed parameters
	for key, sourceParam := range sourceMap {
		if _, exists := targetMap[key]; !exists {
			// An optional one too: a client that sent it gets another result, and
			// one that read it in a webhook request no longer finds it. A header
			// that OAS 3 says is ignored as a parameter was never either.
			severity := d.grade(unknown, SeverityError, SeverityWarning)
			if ignoredParameter(d.sourceVersion, sourceParam) {
				severity = SeverityWarning
			}
			d.addChange(result, fmt.Sprintf("%s[%s]", path, parameterLabel(sourceParam)), ChangeTypeRemoved, CategoryParameter,
				severity, sourceParam, nil, fmt.Sprintf("parameter %q in %s removed", sourceParam.Name, sourceParam.In))
		}
	}

	// Find added or modified parameters
	for key, targetParam := range targetMap {
		sourceParam, exists := sourceMap[key]
		if !exists {
			severity := SeverityInfo
			if targetParam.Required && !ignoredParameter(d.targetVersion, targetParam) {
				severity = d.grade(narrowed, SeverityError, SeverityInfo)
			}
			d.addChange(result, fmt.Sprintf("%s[%s]", path, parameterLabel(targetParam)), ChangeTypeAdded, CategoryParameter,
				severity, nil, targetParam, fmt.Sprintf("parameter %q in %s added", targetParam.Name, targetParam.In))
			continue
		}

		if d.sharedParams[parameterPair{sourceParam, targetParam}] {
			continue
		}

		// Compare parameter details
		at := d.at
		d.at.ignored = ignoredParameter(d.sourceVersion, sourceParam) && ignoredParameter(d.targetVersion, targetParam)
		d.diffParameterUnified(sourceParam, targetParam, fmt.Sprintf("%s[%s]", path, parameterLabel(sourceParam)), result)
		d.at = at
	}
}

// ignoredParameter reports whether a parameter describes nothing in a document of
// the given version: OAS 3 says that a header parameter named Accept, Content-Type
// or Authorization is ignored. OAS 2.0 has no such rule.
func ignoredParameter(version parser.OASVersion, param *parser.Parameter) bool {
	return version != parser.OASVersion20 && param.In == parser.ParamInHeader && httputil.IsIgnoredHeaderParam(param.Name)
}

// requestBodyRequired reports whether a request body is required, reading a $ref
// through the document's reusable request bodies however long the chain is. One
// that cannot be followed, or that loops, is not known to be required.
func requestBodyRequired(bodies map[string]*parser.RequestBody, body *parser.RequestBody) bool {
	var seen map[string]bool
	for body != nil {
		if body.Ref == "" {
			return body.Required
		}
		if seen[body.Ref] {
			break
		}
		if seen == nil {
			seen = make(map[string]bool)
		}
		seen[body.Ref] = true
		var ok bool
		if _, body, ok = pathutil.LookupComponent(bodies, body.Ref, pathutil.RefPrefixRequestBodies); !ok {
			break
		}
	}
	return false
}

// diffRequestBodyUnified compares RequestBody objects (OAS 3.x)
func (d *Differ) diffRequestBodyUnified(source, target *parser.RequestBody, path string, result *DiffResult) {
	if source == nil && target == nil {
		return
	}

	if source == nil {
		severity := SeverityInfo
		if requestBodyRequired(d.targetRefs.requestBodies, target) {
			severity = d.grade(narrowed, SeverityError, SeverityInfo)
		}
		d.addChange(result, path, ChangeTypeAdded, CategoryRequestBody,
			severity, nil, target, "request body added")
		return
	}

	if target == nil {
		// An optional one too: what a client sent in it is no longer read.
		d.addChange(result, path, ChangeTypeRemoved, CategoryRequestBody,
			d.grade(unknown, SeverityError, SeverityWarning), source, nil, "request body removed")
		return
	}

	if source.Ref != target.Ref && !diffRefs(d, d.requestBodyRefs(), source, target, path, result, d.diffRequestBodyUnified) {
		return
	}

	// Required changed
	if source.Required != target.Required {
		d.addChange(result, path+".required", ChangeTypeModified, CategoryRequestBody,
			d.grade(requiredEffect(target.Required), SeverityError, SeverityInfo),
			source.Required, target.Required, fmt.Sprintf("required changed from %v to %v", source.Required, target.Required))
	}

	// Compare content media types
	d.diffRequestBodyContentUnified(source.Content, target.Content, path, result)

	// Compare RequestBody extensions
	d.diffExtrasUnified(source.Extra, target.Extra, path, result)
}

// diffRequestBodyContentUnified compares request body content maps
func (d *Differ) diffRequestBodyContentUnified(source, target map[string]*parser.MediaType, path string, result *DiffResult) {
	if len(source) == 0 && len(target) == 0 {
		return
	}

	sourceFolded := foldMap(source, httputil.MediaTypeKey)
	targetFolded := foldMap(target, httputil.MediaTypeKey)

	// Find removed media types
	for key, entry := range sourceFolded {
		if _, exists := targetFolded[key]; !exists {
			change := narrowed
			if covering, ok := coveringMediaType(targetFolded, key); ok {
				change |= d.mediaTypeReplaced(entry.value, covering)
			}
			d.addChange(result, fmt.Sprintf("%s.content.%s", path, entry.name), ChangeTypeRemoved, CategoryRequestBody,
				d.grade(change, SeverityError, SeverityInfo), entry.value, nil, fmt.Sprintf("request body media type %q removed", entry.name))
		}
	}

	// Find added or modified media types
	for key, targetEntry := range targetFolded {
		sourceEntry, exists := sourceFolded[key]
		if !exists {
			change := widened
			if covering, ok := coveringMediaType(sourceFolded, key); ok {
				change |= d.mediaTypeReplaced(covering, targetEntry.value)
			}
			d.addChange(result, fmt.Sprintf("%s.content.%s", path, targetEntry.name), ChangeTypeAdded, CategoryRequestBody,
				d.grade(change, SeverityError, SeverityInfo), nil, targetEntry.value, fmt.Sprintf("request body media type %q added", targetEntry.name))
			continue
		}

		// Compare media type details
		d.diffRequestBodyMediaTypeUnified(sourceEntry.value, targetEntry.value, fmt.Sprintf("%s.content.%s", path, sourceEntry.name), result)
	}
}

// diffRequestBodyMediaTypeUnified compares request body MediaType objects
func (d *Differ) diffRequestBodyMediaTypeUnified(source, target *parser.MediaType, path string, result *DiffResult) {
	source, target = orEmpty(source), orEmpty(target)
	// A Media Type $ref has nothing beside it to compare.
	if mediaTypeRef(source) != mediaTypeRef(target) {
		diffRefs(d, d.mediaTypeRefs("request media type", CategoryRequestBody), source, target, path, result, d.diffRequestBodyMediaTypeUnified)
		return
	}

	// Compare schemas if present
	if source.Schema != nil && target.Schema != nil {
		d.diffValueSchemaUnified(source.Schema, target.Schema, path+".schema", result)
	} else if source.Schema != nil && target.Schema == nil {
		d.addChange(result, path+".schema", ChangeTypeRemoved, CategoryRequestBody,
			d.grade(acceptedEffect(source.Schema, nil), SeverityError, SeverityWarning), source.Schema, nil, "request body schema removed")
	} else if source.Schema == nil && target.Schema != nil {
		d.addChange(result, path+".schema", ChangeTypeAdded, CategoryRequestBody,
			d.grade(acceptedEffect(nil, target.Schema), SeverityError, SeverityWarning), nil, target.Schema, "request body schema added")
	}

	// OAS 3.2+ sequential media type fields
	d.diffMediaTypeItemSchemaUnified(source.ItemSchema, target.ItemSchema, CategoryRequestBody, path+".itemSchema", SeverityWarning, result)
	d.diffEncodingPointerUnified(source.ItemEncoding, target.ItemEncoding, CategoryRequestBody, path+".itemEncoding", result)
	d.diffPrefixEncodingsUnified(source.PrefixEncoding, target.PrefixEncoding, CategoryRequestBody, path+".prefixEncoding", result)

	// Compare MediaType extensions
	d.diffExtrasUnified(source.Extra, target.Extra, path, result)
}

// diffOperationUnified compares Operation objects
func (d *Differ) diffOperationUnified(source, target *parser.Operation, inherited inheritedParams, path string, result *DiffResult) {
	// Compare operationId - important for code generation, considered a breaking change when modified
	if source.OperationID != target.OperationID {
		d.addChangeWithKey(result, path+".operationId", ChangeTypeModified, CategoryOperation,
			SeverityWarning, source.OperationID, target.OperationID,
			fmt.Sprintf("operationId changed from %q to %q", source.OperationID, target.OperationID),
			"operationId")
	}

	// Compare deprecated flag
	if source.Deprecated != target.Deprecated {
		severity := SeverityInfo
		if d.Mode == ModeBreaking && !source.Deprecated && target.Deprecated {
			severity = SeverityWarning
		}
		d.addChange(result, path+".deprecated", ChangeTypeModified, CategoryOperation,
			severity, source.Deprecated, target.Deprecated, fmt.Sprintf("deprecated changed from %v to %v", source.Deprecated, target.Deprecated))
	}

	// Compare parameters
	d.diffParametersUnified(
		d.sourceParams.Effective(inherited.source, source.Parameters),
		d.targetParams.Effective(inherited.target, target.Parameters),
		path+".parameters", result)

	// Compare responses, which travel the other way
	request := d.at
	d.at = request.reverse()
	d.diffResponsesUnified(source.Responses, target.Responses, path+".responses", result)
	d.at = request

	// Compare request body (OAS 3.x)
	if source.RequestBody != nil || target.RequestBody != nil {
		d.diffRequestBodyUnified(source.RequestBody, target.RequestBody, path+".requestBody", result)
	}

	// Compare Operation extensions
	d.diffExtrasUnified(source.Extra, target.Extra, path, result)
}

// operationsOf returns the operations a path item holds in a document of the
// given version, keyed by method. A document built in Go may name no version, and
// every operation it holds then counts.
func operationsOf(item *parser.PathItem, version parser.OASVersion) map[string]*parser.Operation {
	if version == parser.Unknown {
		version = parser.OASVersion320
	}
	return parser.GetOperations(item, version)
}

// diffPathItemUnified compares PathItem objects
func (d *Differ) diffPathItemUnified(source, target *parser.PathItem, path string, result *DiffResult) {
	source, target = orEmpty(source), orEmpty(target)
	if source.Ref != target.Ref && !diffRefs(d, d.pathItemRefs(), source, target, path, result, d.diffPathItemUnified) {
		return
	}
	sourceOps := operationsOf(source, d.sourceVersion)
	targetOps := operationsOf(target, d.targetVersion)
	inherited := inheritedParams{source.Parameters, target.Parameters}

	for method, sourceOp := range sourceOps {
		targetOp := targetOps[method]
		switch {
		case sourceOp == nil:
			// Reported below, if the target has it.
		case targetOp == nil:
			d.addChange(result, path+"."+parser.OperationPathSegment(source, method, sourceOp), ChangeTypeRemoved, CategoryOperation,
				SeverityError, sourceOp, nil, fmt.Sprintf("operation %s removed", method))
		default:
			d.diffOperationUnified(sourceOp, targetOp, inherited, path+"."+parser.OperationPathSegment(source, method, sourceOp), result)
		}
	}

	for method, targetOp := range targetOps {
		if targetOp != nil && sourceOps[method] == nil {
			d.addChange(result, path+"."+parser.OperationPathSegment(target, method, targetOp), ChangeTypeAdded, CategoryOperation,
				SeverityInfo, nil, targetOp, fmt.Sprintf("operation %s added", method))
		}
	}

	// Compare PathItem extensions
	d.diffExtrasUnified(source.Extra, target.Extra, path, result)
}

// diffPathsUnified compares Paths objects
func (d *Differ) diffPathsUnified(source, target parser.Paths, path string, result *DiffResult) {
	d.at = position{fixed: sent}

	// Find removed paths
	for pathName, sourceItem := range source {
		targetItem, exists := target[pathName]
		if !exists {
			d.addChange(result, fmt.Sprintf("%s.%s", path, pathName), ChangeTypeRemoved, CategoryEndpoint,
				SeverityCritical, sourceItem, nil, fmt.Sprintf("endpoint %q removed", pathName))
			continue
		}

		// Compare path items
		d.diffPathItemUnified(sourceItem, targetItem, fmt.Sprintf("%s.%s", path, pathName), result)
	}

	// Find added paths
	for pathName, targetItem := range target {
		if _, exists := source[pathName]; !exists {
			d.addChange(result, fmt.Sprintf("%s.%s", path, pathName), ChangeTypeAdded, CategoryEndpoint,
				SeverityInfo, nil, targetItem, fmt.Sprintf("endpoint %q added", pathName))
		}
	}
}

// diffComponentsUnified compares Components objects (OAS 3.x)
func (d *Differ) diffComponentsUnified(source, target *parser.Components, path string, result *DiffResult) {
	// A document without the Components Object defines nothing.
	source, target = orEmpty(source), orEmpty(target)

	// Compare schemas
	d.diffSchemasUnified(source.Schemas, target.Schemas, path+".schemas", result)

	// Compare security schemes
	d.diffSecuritySchemesUnified(source.SecuritySchemes, target.SecuritySchemes, path+".securitySchemes", result)

	// Compare the other reusable definitions
	diffDefinitionsUnified(d, source.Parameters, target.Parameters, path+".parameters", "parameter", parameterComponent, CategoryParameter, d.diffParameterDefinitionUnified, result)
	diffDefinitionsUnified(d, source.RequestBodies, target.RequestBodies, path+".requestBodies", "request body", requestBodyComponent, CategoryRequestBody, d.diffRequestBodyUnified, result)
	diffDefinitionsUnified(d, source.Responses, target.Responses, path+".responses", "response", responseComponent, CategoryResponse, d.diffResponseUnified, result)
	diffDefinitionsUnified(d, source.Headers, target.Headers, path+".headers", "header", headerComponent, CategoryResponse, d.diffHeaderUnified, result)
	diffDefinitionsUnified(d, source.Links, target.Links, path+".links", "link", linkComponent, CategoryResponse, d.diffLinkUnified, result)
	diffDefinitionsUnified(d, source.PathItems, target.PathItems, path+".pathItems", "path item", pathItemComponent, CategoryEndpoint, d.diffPathItemUnified, result)

	// Compare mediaTypes (OAS 3.2+)
	d.diffMediaTypesUnified(source.MediaTypes, target.MediaTypes, path+".mediaTypes", result)

	// Compare Components extensions
	d.diffExtrasUnified(source.Extra, target.Extra, path, result)
}

// diffDefinitionsUnified compares a map of reusable definitions by name. Adding
// or removing one changes nothing a client sends or receives until something
// refers to it, so neither is breaking. compare is given an entry written with no
// value as an empty definition.
func diffDefinitionsUnified[V any](d *Differ, source, target map[string]*V, path, label string, kind componentKind, category ChangeCategory,
	compare func(source, target *V, path string, result *DiffResult), result *DiffResult) {
	for name, sourceValue := range source {
		targetValue, exists := target[name]
		if !exists {
			d.addChange(result, path+"."+name, ChangeTypeRemoved, category,
				SeverityWarning, sourceValue, nil, fmt.Sprintf("%s %q removed", label, name))
			continue
		}
		d.at = position{component: componentKey{kind, name}}
		before, after := orEmpty(sourceValue), orEmpty(targetValue)
		compare(before, after, path+"."+name, result)
	}

	for name, targetValue := range target {
		if _, exists := source[name]; !exists {
			d.addChange(result, path+"."+name, ChangeTypeAdded, category,
				SeverityInfo, nil, targetValue, fmt.Sprintf("%s %q added", label, name))
		}
	}
}

// diffParameterDefinitionUnified compares a reusable parameter. An operation's
// parameters are matched by name and location, but a definition is matched by
// the name it is declared under, so either can differ here.
func (d *Differ) diffParameterDefinitionUnified(source, target *parser.Parameter, path string, result *DiffResult) {
	// A $ref declares nothing of its own. Compared with a definition written out,
	// each field would read as removed or added, and the operations that take
	// either one compare what it stands for.
	if (source.Ref == "") != (target.Ref == "") {
		return
	}
	if source.Ref == "" {
		if source.In != target.In {
			d.addChange(result, path+".in", ChangeTypeModified, CategoryParameter,
				SeverityError, source.In, target.In, fmt.Sprintf("location changed from %q to %q", source.In, target.In))
		}
		if parameterKey(source) != parameterKey(&parser.Parameter{Name: target.Name, In: source.In}) {
			d.addChange(result, path+".name", ChangeTypeModified, CategoryParameter,
				SeverityError, source.Name, target.Name, fmt.Sprintf("name changed from %q to %q", source.Name, target.Name))
		}
	}
	d.at.ignored = ignoredParameter(d.sourceVersion, source) && ignoredParameter(d.targetVersion, target)
	d.diffParameterUnified(source, target, path, result)
}

// diffMediaTypesUnified compares reusable MediaType definitions (OAS 3.2+)
func (d *Differ) diffMediaTypesUnified(source, target map[string]*parser.MediaType, path string, result *DiffResult) {
	diffDefinitionsUnified(d, source, target, path, "mediaType", mediaTypeComponent, CategorySchema, d.diffMediaTypeUnified, result)
}
