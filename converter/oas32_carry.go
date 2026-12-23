// oas32_carry.go carries the OAS 3.2 fields a document uses through a
// conversion to an OAS 3.x version that lacks them, and reads them back.
// https://spec.openapis.org/oas/v3.2.0.html
//
// Below 3.2 each field moves to the extension internal/carrier lists for it, on
// the object that held it, last thing in the conversion. A source below 3.2
// has its extensions moved back into their fields before anything else runs. So
// every step in between finds a value in its own field, and what an extension
// holds is spelled for the version the output declares, with the 3.2 fields
// inside it carried in the same way.

package converter

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/carrier"
	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// carrying is one object a field can be carried on.
type carrying struct {
	object any
	// schema is the schema an XML Object is written on, and scheme the security
	// scheme an OAuth Flows Object is.
	schema *parser.Schema
	scheme *parser.SecurityScheme
}

// eachCarrying calls visit for every object of doc a 3.2 field can be carried
// on, each before those inside it, with v standing at the object. track says
// whether v keeps the path. It reports whether doc holds a cycle, or shares path
// items without bound.
//
// An object written as a $ref is left out: beside a $ref, a summary is the
// Reference Object's own, and nothing else is read. A Schema Object is not,
// since OAS 3.1 reads the keywords beside its $ref.
//
// A device flow is left out too. It is carried whole, and the URL only it has
// goes with it.
func eachCarrying(doc *parser.OAS3Document, track bool, visit func(v *refVisitor, at carrying)) (endless bool) {
	v := &refVisitor{track: track}
	// in visits an object held in a field of the one the visit is at.
	in := func(field string, at carrying) {
		v.push(field)
		visit(v, at)
		v.pop()
	}
	servers := func(list []*parser.Server) {
		visitList(v, "servers", list, func(server *parser.Server) {
			if server != nil {
				visit(v, carrying{object: server})
			}
		})
	}
	flow := func(name string, f *parser.OAuthFlow) {
		if f != nil {
			in(name, carrying{object: f})
		}
	}
	v.visit = func(_ []string, n refNode) {
		if n.ref != nil && *n.ref != "" && n.kind != refKindSchema && n.kind != refKindPathItem {
			return
		}
		switch x := n.object.(type) {
		case *parser.PathItem:
			servers(x.Servers)
		case *parser.Operation:
			servers(x.Servers)
		case *parser.Link:
			if x.Server != nil {
				in("server", carrying{object: x.Server})
			}
		case *parser.Response, *parser.MediaType, *parser.Encoding, *parser.Example:
			visit(v, carrying{object: x})
		case *parser.SecurityScheme:
			visit(v, carrying{object: x})
			if x.Flows == nil {
				return
			}
			in("flows", carrying{object: x.Flows, scheme: x})
			v.push("flows")
			flow(oauthFlowImplicit, x.Flows.Implicit)
			flow(oauthFlowPassword, x.Flows.Password)
			flow(oas3FlowClientCredentials, x.Flows.ClientCredentials)
			flow(oas3FlowAuthorizationCode, x.Flows.AuthorizationCode)
			v.pop()
		case *parser.Schema:
			if x.Discriminator != nil {
				in("discriminator", carrying{object: x.Discriminator})
			}
			if x.XML != nil {
				in("xml", carrying{object: x.XML, schema: x})
			}
		}
	}

	visit(v, carrying{object: doc})
	servers(doc.Servers)
	visitList(v, "tags", doc.Tags, func(tag *parser.Tag) {
		if tag != nil {
			visit(v, carrying{object: tag})
		}
	})
	v.root(doc)
	return v.endless
}

// holdsAny reports whether is holds for a carried field of any object of doc.
// The document is walked without its paths, so one holding none costs no
// allocation for each object.
func holdsAny(doc *parser.OAS3Document, is func(f carrier.Field, object any) bool) (found, endless bool) {
	endless = eachCarrying(doc, false, func(_ *refVisitor, at carrying) {
		if found {
			return
		}
		for _, f := range carrier.FieldsOf(at.object) {
			if is(f, at.object) {
				found = true
				return
			}
		}
	})
	return found, endless
}

// carriedValue reports whether object holds f's extension and not f itself.
func carriedValue(f carrier.Field, object any) bool {
	value, held := f.Carried(object)
	return held && value != nil && !f.IsSet(object)
}

// liftOAS32Fields moves the 3.2 fields a source below 3.2 carries back into
// their fields, in a copy of its document. A document carrying none is left
// alone, and so is one that cannot be copied, which markDeepRefs refuses.
func (c *Converter) liftOAS32Fields(parsed *parser.ParseResult, result *ConversionResult) {
	source, ok := parsed.OAS3Document()
	if !ok || parsed.OASVersion >= parser.OASVersion320 {
		return
	}
	if found, endless := holdsAny(source, carriedValue); !found || endless {
		return
	}

	doc := source.DeepCopy()
	parsed.Document = doc
	moves := &pointerMoves{byExtension: true}
	eachCarrying(doc, true, func(v *refVisitor, at carrying) {
		for _, f := range carrier.FieldsOf(at.object) {
			if !carriedValue(f, at.object) {
				continue
			}
			path := childPath(v.issuePath(), f.Extension)
			value, _ := f.Carried(at.object)
			err := liftableNodeType(at, value)
			var lifted bool
			if err == nil {
				lifted, err = f.Lift(at.object)
			}
			if err != nil {
				c.addIssueWithContext(result, path,
					fmt.Sprintf("The %s extension cannot be read as %s; it is left as an extension", f.Extension, f.Name),
					fmt.Sprintf("A conversion from OAS 3.2 keeps %s under this name, and this value is not one: %v", f.Name, err))
				continue
			}
			if !lifted {
				continue
			}
			if xml, isXML := at.object.(*parser.XML); isXML {
				xml.Attribute, xml.Wrapped = false, false
			}
			c.addIssue(result, path, fmt.Sprintf("Read '%s' as %s", f.Extension, f.Name), SeverityInfo)
			if f.Holds == carrier.Schema || f.Holds == carrier.Encodings {
				moves.add(v.path, f.Extension, f.Name)
			}
		}
	})
	moves.respell(doc, newDocReader(source))
}

// carryOAS32Fields moves each 3.2 field of doc to the extension carrying it, and
// reports it. It runs once every deep $ref is written out, since a mark or a
// placeholder inside an extension would not be found.
func (c *Converter) carryOAS32Fields(doc *parser.OAS3Document, result *ConversionResult) error {
	if found, _ := holdsAny(doc, carrier.Field.IsSet); !found {
		return nil
	}

	type held struct {
		carrying
		path   string
		fields []carrier.Field
		// inside says the object is part of another carried value.
		inside bool
	}
	var found []held
	var outer outerMoves
	moves := &pointerMoves{}
	eachCarrying(doc, true, func(v *refVisitor, at carrying) {
		var fields []carrier.Field
		for _, f := range carrier.FieldsOf(at.object) {
			if !f.IsSet(at.object) {
				continue
			}
			fields = append(fields, f)
			if f.Holds == carrier.Schema || f.Holds == carrier.Encodings {
				moves.add(v.path, f.Name, f.Extension)
			}
		}
		if len(fields) > 0 {
			found = append(found, held{at, v.issuePath(), fields, outer.enter(v.path, fields)})
		}
	})
	// Before anything moves, since a $ref inside an extension is out of reach.
	moves.respell(doc, newDocReader(doc))

	for _, at := range found {
		for _, f := range at.fields {
			if old, written := f.Carried(at.object); written {
				c.addIssueWithContext(result, childPath(at.path, f.Extension),
					fmt.Sprintf("The %s extension (%s) is replaced by %s", f.Extension, quoteValue(old), f.Name),
					fmt.Sprintf("An OAS %s document keeps the %s of its OAS 3.2 source under this name", result.TargetVersion, f.Name))
			}
			// The document has no path of its own.
			path := cmp.Or(at.path, f.Name)
			severity, effect := carriedLoss(f, at.carrying)
			issue := ConversionIssue{
				Path:     path,
				Message:  fmt.Sprintf("'%s' is OAS 3.2+ only; carried as '%s'", f.Name, f.Extension),
				Severity: severity,
				Context: fmt.Sprintf("OAS %s has no %s on %s, so %s; a conversion to 3.2 reads it back",
					result.TargetVersion, f.Name, withArticle(f.Object), effect),
			}
			c.populateIssueLocation(&issue, path)
			result.Issues = append(result.Issues, issue)
			f.Move(at.object)
		}
	}
	// Once every field is moved, so that a value is written with those inside it.
	for _, at := range found {
		if at.inside {
			continue
		}
		for _, f := range at.fields {
			if err := f.Flatten(at.object); err != nil {
				return fmt.Errorf("converter: %s: %w", cmp.Or(at.path, f.Name), err)
			}
		}
	}
	return nil
}

// carriedLosses says, for a field whose value a reader needs for more than
// documentation, what a reader of the output does without it.
var carriedLosses = map[string]string{
	"$self":             "a relative reference in the output resolves against the address it is retrieved from",
	"itemSchema":        "a reader of the output has no schema for the items of the body",
	"itemEncoding":      "a reader of the output does not know how the items of the body are encoded",
	"prefixEncoding":    "a reader of the output does not know how the first parts of the body are encoded",
	"encoding":          "a reader of the output does not know how the parts nested in this one are encoded",
	"oauth2MetadataUrl": "a client of the output cannot discover the authorization server's metadata",
	"defaultMapping":    "a reader of the output has no schema for a missing or unmapped value",
}

// carriedLoss returns how severe carrying f on at.object is, and what it means
// to a reader of the output. The XML Object says what it can of a nodeType in
// the older fields, which this writes.
func carriedLoss(f carrier.Field, at carrying) (Severity, string) {
	switch x := at.object.(type) {
	case *parser.XML:
		return carriedNodeType(x, at.schema)
	case *parser.OAuthFlows:
		if x.Implicit == nil && x.Password == nil && x.ClientCredentials == nil && x.AuthorizationCode == nil {
			return SeverityCritical, "a client of the output is given no flow to get a token with, since the scheme has no other"
		}
		return SeverityWarning, "a client of the output cannot use the device flow"
	}
	if effect, ok := carriedLosses[f.Name]; ok {
		return SeverityWarning, effect
	}
	return SeverityWarning, "a reader of the output ignores it"
}

const (
	nodeTypeElement   = "element"
	nodeTypeAttribute = "attribute"
	nodeTypeNone      = "none"
)

// nodeTypes are the values nodeType may have.
var nodeTypes = []string{nodeTypeElement, nodeTypeAttribute, "text", "cdata", nodeTypeNone}

// carriedNodeType writes attribute or wrapped where one says what the nodeType
// of xml does, and returns how severe the loss of the rest is, and what it means.
// https://spec.openapis.org/oas/v3.2.0.html#xml-node-types
func carriedNodeType(xml *parser.XML, schema *parser.Schema) (Severity, string) {
	reference := schema.Ref != "" || schema.DynamicRef != ""
	array := isArraySchema(schema)
	switch {
	case xml.NodeType == nodeTypeAttribute && !reference:
		xml.Attribute = true
		return SeverityInfo, "'attribute: true' is written, which says the same"
	case xml.NodeType == nodeTypeElement && array && !reference:
		xml.Wrapped = true
		return SeverityInfo, "'wrapped: true' is written, which says the same"
	case xml.NodeType == nodeTypeNone && (array || reference),
		xml.NodeType == nodeTypeElement && !reference && !slices.Contains(schemautil.GetSchemaTypes(schema), schemaTypeArray):
		return SeverityInfo, "the schema is read as it is without one, which means the same"
	}
	return SeverityWarning, "a reader of the output writes the value as XML by the rules for a schema without one"
}

// isArraySchema reports whether an array is the one type of schema.
func isArraySchema(schema *parser.Schema) bool {
	types := schemautil.GetSchemaTypes(schema)
	return len(types) == 1 && types[0] == schemaTypeArray
}

// liftableNodeType reports why value is not to be read as the nodeType of
// at.object, for an XML Object. OAS 3.2 refuses attribute and wrapped beside a
// nodeType, so either may be there only to say what the nodeType does.
func liftableNodeType(at carrying, value any) error {
	xml, isXML := at.object.(*parser.XML)
	if !isXML {
		return nil
	}
	nodeType, isString := value.(string)
	if !isString || nodeType == "" {
		// Left to the field's own reader.
		return nil
	}
	if !slices.Contains(nodeTypes, nodeType) {
		return fmt.Errorf("it is none of %s", strings.Join(nodeTypes, ", "))
	}
	if xml.Attribute && nodeType != nodeTypeAttribute {
		return errors.New("'attribute: true' beside it says something else")
	}
	if xml.Wrapped && (nodeType != nodeTypeElement || !isArraySchema(at.schema)) {
		return errors.New("'wrapped: true' beside it says something else")
	}
	return nil
}

func withArticle(object string) string {
	if strings.ContainsAny(object[:1], "AEIOUX") {
		return "an " + object
	}
	return "a " + object
}

// quoteValue writes an extension's value for a message.
func quoteValue(value any) string {
	if data, err := json.Marshal(value); err == nil {
		return string(data)
	}
	// JSON has no spelling of a NaN. fmt sorts the keys of a map.
	return fmt.Sprintf("%v", value)
}

func childPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

// outerMoves holds the objects a visit is inside of that have fields to move,
// outermost first.
type outerMoves []outerMove

type outerMove struct {
	path   []string
	fields []carrier.Field
	inside bool
}

// enter records the object at path, which the visit comes to after those it is
// in, and reports whether it is part of the value of a field to move.
func (o *outerMoves) enter(path []string, fields []carrier.Field) bool {
	held := *o
	for len(held) > 0 {
		last := held[len(held)-1].path
		if len(last) < len(path) && slices.Equal(last, path[:len(last)]) {
			break
		}
		held = held[:len(held)-1]
	}
	inside := false
	if len(held) > 0 {
		last := held[len(held)-1]
		inside = last.inside || slices.ContainsFunc(last.fields, func(f carrier.Field) bool {
			return f.Name == path[len(last.path)]
		})
	}
	*o = append(held, outerMove{slices.Clone(path), fields, inside})
	return inside
}

// pointerMoves holds the objects a pass moves to another key of the object
// holding them. to gives the new key of each by the pointer key it had, where the
// way to it is spelled with the 3.2 field names. byExtension says that a $ref
// written before the moves spells that way with the extensions instead.
type pointerMoves struct {
	to          map[string]string
	byExtension bool
	// depth is how many tokens the longest pointer in to has.
	depth int
}

// add records that what the object at path holds under from goes under to.
func (m *pointerMoves) add(path []string, from, to string) {
	if m.to == nil {
		m.to = make(map[string]string)
	}
	m.to[string(appendPointerKey(appendPointerKey(nil, path), []string{from}))] = to
	m.depth = max(m.depth, len(path)+1)
}

// respell writes every deep local $ref of doc that leads through a moved object
// to where the object goes. before reads the document as the $refs were written
// for it, with nothing moved.
func (m *pointerMoves) respell(doc *parser.OAS3Document, before *docReader) {
	if len(m.to) == 0 {
		return
	}
	visitRefNodes(doc, func(_ []string, n refNode) {
		if n.ref == nil || !deepLocalRef(*n.ref) {
			return
		}
		spellings := pointerSpellingsOf(*n.ref, before)
		if len(spellings) == 0 {
			return
		}
		// The first of two names nothing as written.
		tokens := spellings[len(spellings)-1]
		if moved, ok := m.follow(tokens); ok {
			*n.ref = spellRef(pointerKey(moved), pointerKey(tokens), before)
		}
	})
}

// follow returns tokens with each moved key replaced, and whether there is one.
func (m *pointerMoves) follow(tokens []string) ([]string, bool) {
	var moved []string
	var key []byte
	for i := range min(len(tokens), m.depth) {
		parent := len(key)
		key = appendPointerKey(key, tokens[i:i+1])
		to, ok := m.to[string(key)]
		if !ok {
			continue
		}
		if moved == nil {
			moved = slices.Clone(tokens)
		}
		moved[i] = to
		if m.byExtension {
			key = appendPointerKey(key[:parent], moved[i:i+1])
		}
	}
	return moved, moved != nil
}

// reportOAS32LeftInPlace reports each 3.2 feature a conversion to an earlier
// OAS 3.x version leaves where it is, which makes the output invalid.
func (c *Converter) reportOAS32LeftInPlace(doc *parser.OAS3Document, result *ConversionResult) {
	at := &docpath.Path{}
	at.Grow(oas32PathDepth)
	report := func(field string) { c.reportOAS32Kept(result, at.String(), field) }

	parameters := func(params []*parser.Parameter) {
		for i, param := range params {
			if isQueryStringParameter(param) {
				at.At("parameters", i)
				report(oas32QueryString)
				at.Pop()
			}
		}
	}
	items := func(field string, items map[string]*parser.PathItem) {
		for name, item := range items {
			if item == nil {
				continue
			}
			at.Child(field, name)
			parameters(item.Parameters)
			if item.Query != nil {
				report("query")
			}
			if len(item.AdditionalOperations) > 0 {
				report("additionalOperations")
			}
			for _, entry := range oas32PathItemOperations {
				if op := entry.get(item); op != nil {
					at.Field(entry.method)
					parameters(op.Parameters)
					at.Pop()
				}
			}
			for method, op := range item.AdditionalOperations {
				if op != nil {
					at.Child("additionalOperations", method)
					parameters(op.Parameters)
					at.Pop()
				}
			}
			at.Pop()
		}
	}

	items("paths", doc.Paths)
	items("webhooks", doc.Webhooks)
	if doc.Components == nil {
		return
	}
	at.Field("components")
	items("pathItems", doc.Components.PathItems)
	for name, param := range doc.Components.Parameters {
		if isQueryStringParameter(param) {
			at.Child("parameters", name)
			report(oas32QueryString)
			at.Pop()
		}
	}
	if len(doc.Components.MediaTypes) > 0 {
		at.Field("mediaTypes")
		report("mediaTypes")
		at.Pop()
	}
}
