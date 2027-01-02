// ref_request_bodies.go converts the request bodies and parameters a document
// reaches by $ref.
//
// A $ref carries no 'in', so it has to be read before it can be classified. OAS
// 2.0 keeps a reusable body among the root parameters, where OAS 3.x keeps it in
// components.requestBodies, and each direction moves it across.

package converter

import (
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// oas2Refs is what an OAS 2.0 to 3.x conversion needs to follow a parameter $ref.
// The zero value follows none.
type oas2Refs struct {
	params paramutil.Resolver
	ends   chainEnds[parser.Parameter]
	// deep reads what the deep $refs name, nil when there are none.
	deep *deepTargets
	// copies holds the parameter each copy made for a deep $ref was made from.
	copies map[*parser.Parameter]*parser.Parameter
	// refExtra holds, for a parameter standing in for a reference, the
	// extensions written beside that reference.
	refExtra map[*parser.Parameter]map[string]any
	// bodies names the components.requestBodies entry of each definition a $ref
	// to a body parameter resolves to.
	bodies map[*parser.Parameter]string
	// formUsed records the formData definitions some request body took.
	formUsed map[*parser.Parameter]bool
}

// follow returns the definition param's chain of references ends at. Otherwise
// def is nil and unfollowed is the reference naming no definition, or "" when
// the chain is a cycle.
func (r *oas2Refs) follow(param *parser.Parameter) (def *parser.Parameter, unfollowed string) {
	end := followParam(r.ends, r.params, r.deep, param)
	return end.target, end.unfollowed
}

// followParam returns where a parameter's chain of references ends, through
// definitions and deep $refs alike.
func followParam(ends chainEnds[parser.Parameter], params paramutil.Resolver, deep *deepTargets, param *parser.Parameter) chainEnd[parser.Parameter] {
	return ends.follow(param, parameterLink, func(ref string) (*parser.Parameter, bool) {
		if target, ok := params.Target(ref); ok {
			return target, true
		}
		target := deep.param(ref)
		return target, target != nil
	})
}

func parameterLink(param *parser.Parameter) (ref, description string) {
	return param.Ref, param.Description
}

func newOAS2Refs(src *parser.OAS2Document, params paramutil.Resolver, ends chainEnds[parser.Parameter], deep *deepTargets, renames *componentRenames) oas2Refs {
	// A document with no definitions and no deep $ref has nothing a parameter
	// reference could name.
	if len(params) == 0 && deep == nil {
		return oas2Refs{}
	}
	r := oas2Refs{
		params:   params,
		ends:     ends,
		deep:     deep,
		copies:   make(map[*parser.Parameter]*parser.Parameter),
		refExtra: make(map[*parser.Parameter]map[string]any),
		bodies:   make(map[*parser.Parameter]string),
		formUsed: make(map[*parser.Parameter]bool),
	}
	// Sorted, and the first name kept, for a parameter held under several.
	for _, name := range maputil.SortedKeys(src.Parameters) {
		param := src.Parameters[name]
		def, _ := r.follow(param)
		if def == nil || def.In != parser.ParamInBody {
			continue
		}
		// An alias is keyed by itself, which no reference resolves to.
		if _, named := r.bodies[param]; !named {
			r.bodies[param] = renames.paramName(name)
		}
	}
	return r
}

// requestBodyMediaTypes lists the media types a request body takes from a
// consumes list.
func requestBodyMediaTypes(consumes []string) []string {
	if len(consumes) == 0 {
		return []string{getDefaultMediaType()}
	}
	return consumes
}

// takesRootMediaTypes reports whether op consumes the media types the document
// lists.
func (c *Converter) takesRootMediaTypes(op *parser.Operation, doc *parser.OAS2Document) bool {
	if op.Consumes == nil {
		return true
	}
	if c.rootBodyTypes == nil {
		c.rootBodyTypes = mediaTypeSet(requestBodyMediaTypes(doc.Consumes))
	}
	return slices.Equal(mediaTypeSet(requestBodyMediaTypes(op.Consumes)), c.rootBodyTypes)
}

// mediaTypeSet returns the distinct media types a list names, in a form that
// compares equal however they were spelled and ordered.
func mediaTypeSet(mediaTypes []string) []string {
	out := make([]string, len(mediaTypes))
	for i, mediaType := range mediaTypes {
		out[i] = httputil.MediaTypeKey(mediaType)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// resolveBodyParams returns params with each $ref to a body or formData
// definition replaced by the definition, so that it is classified, overridden
// and converted as what it is. The positions are unchanged. When there is
// nothing to replace, it returns params itself and false.
func (c *Converter) resolveBodyParams(params []*parser.Parameter) ([]*parser.Parameter, bool) {
	resolved := params
	cloned := false
	for i, param := range params {
		if param == nil || param.Ref == "" {
			continue
		}
		def, _ := c.refs2.follow(param)
		if def == nil || !isRequestBodyParam(def) {
			continue
		}
		reached := def
		if c.deep.holds(def) {
			def = c.copyDeepParam(def)
		} else if def.In == paramInFormData {
			// Written into the request body of the operation, or of the first of a
			// path item's. One in the body has a component to refer to.
			c.addBodyParam(def)
		}
		beside := param.Extra
		// An alias the reference names is replaced along with it.
		if named, ok := c.refs2.params.Target(param.Ref); ok && named.Ref != "" {
			if len(named.Extra) > 0 {
				c.output.addCopy(named)
			}
			mergeRefExtensions(&beside, named.Extra)
		}
		if len(beside) > 0 {
			// The stand-in carries them, so it cannot be the definition itself.
			if def == reached {
				own := *def
				def = &own
				c.refs2.copies[def] = reached
			}
			c.refs2.refExtra[def] = beside
		}
		if !cloned {
			resolved, cloned = slices.Clone(params), true
		}
		resolved[i] = def
	}
	return resolved, cloned
}

// addBodyParam counts one more copy of a body or formData parameter, which is
// written as a schema.
func (c *Converter) addBodyParam(param *parser.Parameter) {
	c.output.addCopy(param)
	c.output.add(1, schemaBytes)
}

// original returns the parameter param stands for, which is itself unless it is
// a copy.
func (r *oas2Refs) original(param *parser.Parameter) *parser.Parameter {
	if original, ok := r.copies[param]; ok {
		return original
	}
	return param
}

// mergeRefExtensions adds to dst the extensions written beside a reference that
// something else now stands in the place of. Those dst already holds stay.
func mergeRefExtensions(dst *map[string]any, ref map[string]any) {
	if len(ref) == 0 {
		return
	}
	extra := parser.DeepCopyExtensions(ref)
	maps.Copy(extra, *dst)
	*dst = extra
}

// copyDeepParam returns a copy of another operation's parameter, which the
// marks of deep $refs do not name.
func (c *Converter) copyDeepParam(param *parser.Parameter) *parser.Parameter {
	c.addBodyParam(param)
	clone := param.DeepCopy()
	c.moved.demote(&parser.OAS2Document{Parameters: map[string]*parser.Parameter{"": clone}})
	c.refs2.copies[clone] = param
	return clone
}

// reportUnreadParamRef reports a parameter $ref that names no definition in the
// document, since it may stand for a body or formData parameter.
func (c *Converter) reportUnreadParamRef(param *parser.Parameter, result *ConversionResult, path docpath.Route) {
	// An inline parameter is its own definition.
	def, unfollowed := c.refs2.follow(param)
	if def != nil || c.moved.standsIn(unfollowed) {
		return
	}
	c.addIssueWithContext(result, path,
		fmt.Sprintf("Parameter $ref %q cannot be followed; kept as a parameter reference", quotedRef(param.Ref)),
		"A body or formData parameter belongs in the request body, which a reference that is not a definition of this document cannot be checked for")
}

// convertOAS2ParameterDefinitions writes each body parameter definition into
// components.requestBodies and every other one into components.parameters. OAS
// 3.x has no component for a formData parameter.
func (c *Converter) convertOAS2ParameterDefinitions(src *parser.OAS2Document, dst *parser.OAS3Document, result *ConversionResult) {
	for _, name := range maputil.SortedKeys(src.Parameters) {
		param := src.Parameters[name]
		path := docpath.Route{}.Child("parameters", name)
		def, _ := c.refs2.follow(param)
		switch {
		case def != nil && def.In == parser.ParamInBody:
			if dst.Components.RequestBodies == nil {
				dst.Components.RequestBodies = make(map[string]*parser.RequestBody)
			}
			// A body component names the root list's media types, so it takes the list.
			c.rootConsumesUsed = true
			if param.Ref != "" {
				c.output.addCopy(def)
			}
			body := c.oas2RequestBodyFromParameter(def, requestBodyMediaTypes(src.Consumes), result, path.Field("schema"))
			if param.Ref != "" {
				mergeRefExtensions(&body.Extra, param.Extra)
				// An alias is written as a copy, which a deep $ref does not name.
				c.moved.demote(&parser.OAS3Document{Components: &parser.Components{
					RequestBodies: map[string]*parser.RequestBody{name: body},
				}})
			}
			dst.Components.RequestBodies[c.renames.paramName(name)] = body
		case def != nil && def.In == paramInFormData:
			// Written into the request bodies of the operations that use it.
		default:
			if param != nil {
				c.reportUnreadParamRef(param, result, path)
			}
			dst.Components.Parameters[c.renames.paramName(name)] = c.convertOAS2ParameterToOAS3(param, result, path)
		}
	}
}

// reportOAS2FormDataDefinitions says what became of each formData parameter
// definition, once the operations have been converted.
func (c *Converter) reportOAS2FormDataDefinitions(src *parser.OAS2Document, result *ConversionResult) {
	for _, name := range maputil.SortedKeys(src.Parameters) {
		def, _ := c.refs2.follow(src.Parameters[name])
		if def == nil || def.In != paramInFormData {
			continue
		}
		path := docpath.Route{}.Child("parameters", name)
		if c.refs2.formUsed[def] {
			c.addInfoWithContext(result, path,
				"formData parameter definition has no OAS 3.x component; it is written into each request body that uses it",
				"OAS 3.x describes form fields as properties of a request body schema")
			continue
		}
		c.addIssueWithContext(result, path,
			"formData parameter definition is dropped: no converted request body uses it",
			"OAS 3.x has no component for a single form field")
	}
}

// convertOAS2RequestBody returns the request body for an operation's body parameter: a
// reference to its component when the operation takes the media types that
// component was written with, and a copy of its own otherwise.
func (c *Converter) convertOAS2RequestBody(bodyParam *parser.Parameter, src *parser.Operation, doc *parser.OAS2Document, result *ConversionResult, opPath docpath.Route) *parser.RequestBody {
	mediaTypes := requestBodyMediaTypes(c.getConsumes(src, doc))
	var body *parser.RequestBody
	if name, ok := c.refs2.bodies[c.refs2.original(bodyParam)]; ok {
		if c.takesRootMediaTypes(src, doc) {
			body = &parser.RequestBody{Ref: c.oneText(requestBodyRef, name, pathutil.RequestBodyRef)}
		} else {
			c.addInfoWithContext(result, opPath.Field("requestBody"),
				fmt.Sprintf("Request body %q is written inline: the operation consumes other media types than the component", quotedName(name)),
				"An OAS 3.x request body names its media types, where an OAS 2.0 body parameter takes them from each operation")
			c.output.addCopy(c.refs2.original(bodyParam))
		}
	}
	if body == nil {
		body = c.oas2RequestBodyFromParameter(bodyParam, mediaTypes, result, opPath.Field("requestBody"))
	}
	mergeRefExtensions(&body.Extra, c.refs2.refExtra[bodyParam])
	return body
}

// requestBodyDef is a converted components.requestBodies entry: the OAS 2.0 body
// parameter definition standing for it and the media types it takes.
type requestBodyDef struct {
	name     string
	consumes []string
	// used records that an operation took the consumes list.
	used bool
}

// convertOAS3ParameterDefinitions writes components.parameters into the OAS 2.0
// root parameters. A definition that is a reference is written out in full,
// since OAS 2.0 admits only a Parameter Object there, and dropped when it cannot
// be.
func (c *Converter) convertOAS3ParameterDefinitions(src *parser.OAS3Document, dst *parser.OAS2Document, result *ConversionResult) {
	for _, name := range maputil.SortedKeys(src.Components.Parameters) {
		param := src.Components.Parameters[name]
		if param == nil {
			if dst.Parameters == nil {
				dst.Parameters = make(map[string]*parser.Parameter)
			}
			dst.Parameters[name] = nil
			continue
		}
		path := docpath.Route{}.Child("components.parameters", name)
		// aliased is the definition an alias writes a copy of.
		var aliased *parser.Parameter
		var beside map[string]any
		var description string
		if param.Ref != "" {
			beside = param.Extra
			end := followParam(c.paramEnds, c.params3, c.deep, param)
			def := end.target
			aliased = def
			if def == nil {
				c.addIssueWithContext(result, path,
					fmt.Sprintf("Parameter definition $ref %q does not lead to a parameter definition; dropped", quotedRef(param.Ref)),
					"An OAS 2.0 parameter definition must be a Parameter Object")
				continue
			}
			param, description = def, end.description
		}
		used := c.output.used
		if converted := c.convertOAS3ParameterToOAS2(param, result, path); converted != nil {
			if aliased != nil {
				c.addDescribedCopy(aliased, converted, used, &converted.Description, description, result)
				c.moved.demote(&parser.OAS2Document{Parameters: map[string]*parser.Parameter{name: converted}})
				mergeRefExtensions(&converted.Extra, beside)
			}
			if dst.Parameters == nil {
				dst.Parameters = make(map[string]*parser.Parameter)
			}
			dst.Parameters[name] = converted
		}
	}
}

// convertOAS3ParameterRefToOAS2 converts a parameter that is a reference. It
// carries nothing but the reference, and is dropped when the parameter it names
// has no OAS 2.0 form.
func (c *Converter) convertOAS3ParameterRefToOAS2(param *parser.Parameter, result *ConversionResult, path docpath.Route) *parser.Parameter {
	// A deep $ref is written again once the conversion is done, or reported.
	if c.moved.standsIn(param.Ref) {
		// A parameter written where nothing is kept is converted here instead.
		if target := c.deep.param(param.Ref); c.deep.isDropped(target) {
			end := followParam(c.paramEnds, c.params3, c.deep, param)
			if end.target != nil {
				return c.inlineDroppedParam(param, end, result, path)
			}
			// A chain leaving the document is written as where it leaves.
			if end.unfollowed != "" && !c.moved.standsIn(end.unfollowed) {
				outside := &parser.Parameter{Ref: end.unfollowed, Description: end.description, Extra: param.Extra}
				return c.convertOAS3ParameterRefToOAS2(outside, result, path)
			}
		}
		c.reportDroppedRefDescription("parameter", param.Description, result, path)
		return &parser.Parameter{Ref: param.Ref, Extra: parser.DeepCopyExtensions(param.Extra)}
	}
	end := followParam(c.paramEnds, c.params3, c.deep, param)
	def, unfollowed := end.target, end.unfollowed
	if def == nil {
		// OAS 2.0 has no components, and a reference into them left behind could
		// come to name a request body definition written under the same name.
		_, intoComponents := pathutil.CutRefPrefix(unfollowed, "#/components/")
		if unfollowed == "" || intoComponents {
			c.addIssue(result, path,
				fmt.Sprintf("Parameter $ref %q never reaches a parameter; dropped", quotedRef(param.Ref)), SeverityCritical)
			return nil
		}
		if c.moved.standsIn(unfollowed) {
			return &parser.Parameter{Ref: unfollowed, Extra: parser.DeepCopyExtensions(param.Extra)}
		}
		c.addIssueWithContext(result, path,
			fmt.Sprintf("Parameter $ref %q cannot be followed; written as %q", quotedRef(param.Ref), quotedRef(unfollowed)),
			"The parameter it names is not converted to OAS 2.0. A reference by position in a list may name another entry where the conversion removes one")
		return &parser.Parameter{Ref: unfollowed, Extra: parser.DeepCopyExtensions(param.Extra)}
	}
	if def.In == parser.ParamInCookie {
		c.addIssue(result, path,
			fmt.Sprintf("Parameter $ref %q names a cookie parameter, which OAS 2.0 does not support", quotedRef(param.Ref)), SeverityCritical)
		return nil
	}
	c.reportDroppedRefDescription("parameter", param.Description, result, path)
	// A reference that resolved names a definition.
	name, _ := c.params3.Name(param.Ref)
	return &parser.Parameter{Ref: c.oas2ParameterRef(name), Extra: parser.DeepCopyExtensions(param.Extra)}
}

// inlineDroppedParam converts the parameter a reference ends at in the
// reference's place. It takes the description in force along the chain and keeps
// the reference's extensions, which a $ref to the reference is followed by.
func (c *Converter) inlineDroppedParam(ref *parser.Parameter, end chainEnd[parser.Parameter], result *ConversionResult, path docpath.Route) *parser.Parameter {
	used := c.output.used
	converted := c.convertOAS3ParameterToOAS2(end.target, result, path)
	if converted == nil {
		return nil
	}
	c.addDescribedCopy(end.target, converted, used, &converted.Description, end.description, result)
	c.moved.demote(&parser.OAS2Document{Parameters: map[string]*parser.Parameter{"": converted}})
	mergeRefExtensions(&converted.Extra, ref.Extra)
	return converted
}

// addDescribedCopy counts written, a copy of object written in the place of a
// reference, once description, which is the one written holds, is the one in
// force along the chain, override, or "" for its own. Only OAS 3.1 and later let
// a reference have one.
func (c *Converter) addDescribedCopy(object, written any, used int64, description *string, override string, result *ConversionResult) {
	if override != "" && c.isOAS31OrLater(result.SourceOASVersion) {
		*description = override
	}
	c.output.addWrittenApart(object, written, used, description)
}

// convertOAS3RequestBodyDefinitions writes each components.requestBodies entry
// as a body parameter among the OAS 2.0 root parameters, under its own name
// unless a parameter holds it.
func (c *Converter) convertOAS3RequestBodyDefinitions(src *parser.OAS3Document, dst *parser.OAS2Document, result *ConversionResult) {
	if len(src.Components.RequestBodies) == 0 {
		return
	}
	c.bodyDefs = make(map[string]requestBodyDef, len(src.Components.RequestBodies))
	names := maputil.SortedKeys(src.Components.RequestBodies)

	// Every request body name is reserved with the parameter names, so a suffixed
	// name cannot take one that a later definition keeps. Suffixed names of two
	// different bodies cannot meet.
	taken := make(map[string]bool, len(src.Components.Parameters)+len(names))
	for name := range src.Components.Parameters {
		taken[name] = true
	}
	for _, name := range names {
		taken[name] = true
	}

	bodyEnds := chainEnds[parser.RequestBody]{}
	for _, name := range names {
		path := docpath.Route{}.Child("components.requestBodies", name)
		end := followRequestBody(bodyEnds, src.Components.RequestBodies, c.deep, src.Components.RequestBodies[name])
		body, override := end.target, end.description
		if body == nil {
			c.addIssue(result, path, "Request body reference cannot be followed; dropped", SeverityCritical)
			continue
		}
		param, consumes := c.convertOAS3RequestBodyToOAS2(body, body != src.Components.RequestBodies[name], override, result, path)
		if param == nil {
			continue
		}
		if alias := src.Components.RequestBodies[name]; alias.Ref != "" {
			// An alias is written as a copy.
			c.moved.demote(&parser.OAS2Document{Parameters: map[string]*parser.Parameter{name: param}})
			mergeRefExtensions(&param.Extra, alias.Extra)
			c.leaveOutBodyParameterFields(param, result, path)
		}

		defName := name
		if _, clash := src.Components.Parameters[name]; clash {
			defName = name + "_body"
			for n := 2; taken[defName]; n++ {
				defName = name + "_body_" + strconv.Itoa(n)
			}
			c.addInfoWithContext(result, path,
				fmt.Sprintf("Written as parameter definition %q, since a parameter is named %q", quotedName(defName), quotedName(name)),
				"OAS 2.0 keeps body and other parameter definitions in one map")
		}
		c.bodyDefs[name] = requestBodyDef{name: defName, consumes: consumes}

		if dst.Parameters == nil {
			dst.Parameters = make(map[string]*parser.Parameter)
		}
		dst.Parameters[defName] = param
	}
}

// followRequestBody returns where a chain of request body references ends,
// through components and deep $refs alike.
func followRequestBody(ends chainEnds[parser.RequestBody], bodies map[string]*parser.RequestBody, deep *deepTargets, body *parser.RequestBody) chainEnd[parser.RequestBody] {
	return ends.follow(body, requestBodyLink, func(ref string) (*parser.RequestBody, bool) {
		if _, next, found := pathutil.LookupComponent(bodies, ref, pathutil.RefPrefixRequestBodies); found {
			return next, true
		}
		next := deep.body(ref)
		return next, next != nil
	})
}

func requestBodyLink(body *parser.RequestBody) (ref, description string) {
	return body.Ref, body.Description
}

// reportDroppedRefDescription reports a description beside a $ref that stays a
// reference. Only OAS 3.1 and later let it override its target's.
func (c *Converter) reportDroppedRefDescription(subject, description string, result *ConversionResult, path docpath.Route) {
	if description == "" || !c.isOAS31OrLater(result.SourceOASVersion) {
		return
	}
	c.addIssueWithContext(result, path,
		"The description beside the "+subject+" $ref is dropped",
		"An OAS 2.0 parameter reference takes no other field")
}

// addOAS3RequestBody gives dst the body parameter and consumes an operation's
// request body stands for.
func (c *Converter) addOAS3RequestBody(src *parser.RequestBody, dst *parser.Operation, result *ConversionResult, bodyPath docpath.Route) {
	var param *parser.Parameter
	var consumes []string

	// A $ref to another operation's request body is converted as that body, into
	// a copy the marks do not name. One ending at a component refers to it.
	var refExtra map[string]any
	if src.Ref != "" {
		refExtra = src.Extra
	}
	var copied *parser.RequestBody
	override := ""
	if c.moved.standsIn(src.Ref) {
		switch end := c.deep.followBodies(src); {
		case end.target != nil:
			src, copied, override = end.target, end.target, end.description
		case end.unfollowed != "":
			src = &parser.RequestBody{Ref: end.unfollowed, Description: end.description}
		}
	}

	if src.Ref == "" {
		param, consumes = c.convertOAS3RequestBodyToOAS2(src, copied != nil, override, result, bodyPath)
		if copied != nil && param != nil {
			c.moved.demote(&parser.OAS2Document{Parameters: map[string]*parser.Parameter{"": param}})
		}
	} else {
		var def requestBodyDef
		name, _, found := pathutil.LookupComponent(c.sourceRequestBodies, src.Ref, pathutil.RefPrefixRequestBodies)
		if found {
			def, found = c.bodyDefs[name]
		}
		if found {
			def.used = true
			c.bodyDefs[name] = def
		}
		if !found {
			c.addIssue(result, bodyPath,
				fmt.Sprintf("Request body $ref %q names no request body that could be converted; the operation has none", quotedRef(src.Ref)), SeverityCritical)
			return
		}
		c.reportDroppedRefDescription("request body", src.Description, result, bodyPath)
		c.output.addNames(def.consumes, valueBytes)
		param, consumes = &parser.Parameter{Ref: c.oas2ParameterRef(def.name)}, slices.Clone(def.consumes)
	}

	if param != nil {
		mergeRefExtensions(&param.Extra, refExtra)
		c.leaveOutBodyParameterFields(param, result, bodyPath)
		dst.Parameters = append(dst.Parameters, param)
	}
	if len(consumes) > 0 {
		dst.Consumes = consumes
		c.rootConsumes.add(consumes)
	}
}

// reportUnusedRequestBodyMediaTypes reports the media types of each request body
// no operation took, once the operations are converted. An OAS 2.0 definition
// names none of its own and is read with the document's consumes.
func (c *Converter) reportUnusedRequestBodyMediaTypes(doc *parser.OAS2Document, result *ConversionResult) {
	root := mediaTypeSet(requestBodyMediaTypes(doc.Consumes))
	for _, name := range maputil.SortedKeys(c.bodyDefs) {
		def := c.bodyDefs[name]
		if def.used || slices.Equal(mediaTypeSet(def.consumes), root) {
			continue
		}
		c.addIssueWithContext(result, docpath.Route{}.Child("components.requestBodies", name),
			fmt.Sprintf("No operation uses this request body, so its media types (%s) are not kept", quotedList(def.consumes, ", ")),
			"An OAS 2.0 parameter definition names no media type; each operation using it lists them under 'consumes'")
	}
}
