// oas32_carry.go carries the OAS 3.2 fields a document uses through a
// conversion to an OAS 3.x version that lacks them, and reads them back.
// https://spec.openapis.org/oas/v3.2.0.html
//
// From a 3.2 source each field moves to the extension internal/carrier lists for
// it, on the object that held it, last thing in the conversion. For a 3.2 target
// the extensions move back into their fields before anything else runs. So every
// step in between finds a value in its own field, and what an extension holds is
// spelled for the version the output declares, with the 3.2 fields inside it
// carried in the same way.
//
// Between two versions below 3.2 the extensions are left as they are written.

package converter

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/carrier"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// carrying is one object a field can be carried on.
type carrying struct {
	object any
	// schema is the schema an XML Object is written on.
	schema *parser.Schema
}

// eachCarrying calls visit for every object of doc a 3.2 field can be carried
// on, and for every one [leftInPlace] reads, each before those inside it, with v
// standing at the object. track says whether v keeps the path. It reports whether
// doc holds a cycle, or shares path items without bound.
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
			visit(v, carrying{object: x})
			servers(x.Servers)
		case *parser.Operation:
			servers(x.Servers)
		case *parser.Link:
			if x.Server != nil {
				in("server", carrying{object: x.Server})
			}
		case *parser.Response, *parser.MediaType, *parser.Encoding, *parser.Example, *parser.Parameter:
			visit(v, carrying{object: x})
		case *parser.SecurityScheme:
			visit(v, carrying{object: x})
			if x.Flows == nil {
				return
			}
			in("flows", carrying{object: x.Flows})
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
	if doc.Components != nil {
		in("components", carrying{object: doc.Components})
	}
	v.root(doc)
	return v.endless
}

// holdsAny reports whether is holds for any object of doc. The document is walked
// without its paths, so one holding none costs no allocation for each object.
func holdsAny(doc *parser.OAS3Document, is func(at carrying) bool) (found, endless bool) {
	endless = eachCarrying(doc, false, func(_ *refVisitor, at carrying) { found = found || is(at) })
	return found, endless
}

// carriesValue reports whether at.object holds the extension of a field and not
// the field itself.
func carriesValue(at carrying) bool {
	for _, f := range carrier.FieldsOf(at.object) {
		if carriedValue(f, at.object) {
			return true
		}
	}
	return false
}

func carriedValue(f carrier.Field, object any) bool {
	_, held := f.Carried(object)
	return held && !f.IsSet(object)
}

// holdsCarried reports whether at.object holds a field to carry.
func holdsCarried(at carrying) bool {
	for _, f := range carrier.FieldsOf(at.object) {
		if f.IsSet(at.object) {
			return true
		}
	}
	return false
}

// leftInPlace names the OAS 3.2 features of object that no extension carries. A
// conversion to an earlier OAS 3.x version leaves each where it is, which makes
// the output invalid.
func leftInPlace(object any) []string {
	var left []string
	switch x := object.(type) {
	case *parser.PathItem:
		if x.Query != nil {
			left = append(left, "query")
		}
		if len(x.AdditionalOperations) > 0 {
			left = append(left, "additionalOperations")
		}
	case *parser.Parameter:
		if x.In == parser.ParamInQueryString {
			left = append(left, oas32QueryString)
		}
	case *parser.Components:
		if len(x.MediaTypes) > 0 {
			left = append(left, "mediaTypes")
		}
	}
	return left
}

// holdsDeepRef reports whether doc has a local $ref to a place inside a
// component or path, which is the only kind a move can leave behind. It reads
// fields, so it is asked while every carried value is in its own.
func holdsDeepRef(doc *parser.OAS3Document) bool {
	found := false
	v := &refVisitor{visit: func(_ []string, n refNode) {
		found = found || n.ref != nil && deepLocalRef(*n.ref)
	}}
	v.root(doc)
	return found
}

// liftedField is one field that a value was read into.
type liftedField struct {
	object any
	name   string
}

// liftOAS32Fields moves the 3.2 fields a source below 3.2 carries back into
// their fields, in a copy of its document. A document carrying none is left
// alone, and so is one that cannot be copied, which markDeepRefs refuses. An
// extension that is no value of its field stays, and so does one OAS 3.2 does not
// allow beside what the object holds, and each is reported.
func (c *Converter) liftOAS32Fields(parsed *parser.ParseResult, result *ConversionResult) {
	source, ok := parsed.OAS3Document()
	if !ok || parsed.OASVersion >= parser.OASVersion320 {
		return
	}
	if found, endless := holdsAny(source, carriesValue); !found || endless {
		return
	}

	doc := source.DeepCopy()
	parsed.Document = doc
	reader := newCarriedReader(doc)
	var lifted []liftedField
	var nesting outerMoves
	eachCarrying(doc, true, func(v *refVisitor, at carrying) {
		if !carriesValue(at) {
			return
		}
		fields := carrier.FieldsOf(at.object)
		nesting.enter(v, fields)
		reported := nesting.reported()
		for _, f := range fields {
			if !carriedValue(f, at.object) {
				continue
			}
			read, why := reader.read(f, at)
			if read && leadsToRefs(f) {
				lifted = append(lifted, liftedField{at.object, f.Name})
			}
			switch {
			case !reported:
			case read:
				c.addIssue(result, childPath(v.issuePath(), f.Extension), fmt.Sprintf("Read '%s' as %s", f.Extension, f.Name), SeverityInfo)
			case why != "":
				c.addIssueWithContext(result, childPath(v.issuePath(), f.Extension),
					fmt.Sprintf("The %s extension cannot be read as %s; it is left as an extension", f.Extension, f.Name),
					fmt.Sprintf("A conversion from OAS 3.2 keeps %s under this name, and %s", f.Name, why))
			}
		}
	})
	// Asked once every value is in its field, since a $ref inside an extension is
	// out of reach.
	if len(lifted) == 0 || !holdsDeepRef(doc) {
		return
	}
	wasLifted := make(map[liftedField]bool, len(lifted))
	for _, l := range lifted {
		wasLifted[l] = true
	}
	moves := movesIn(doc, func(f carrier.Field, object any) (string, string, bool) {
		return f.Extension, f.Name, wasLifted[liftedField{object, f.Name}]
	})
	moves.respell(doc, newDocReader(source))
}

// leadsToRefs reports whether a $ref can lead through a value of f, or be inside
// one that it leads to.
func leadsToRefs(f carrier.Field) bool {
	return f.Holds == carrier.Schema || f.Holds == carrier.Encodings
}

// carryOAS32Fields moves each 3.2 field of doc to the extension carrying it, and
// reports it, for a document converted from source to an OAS 3.x version below
// 3.2. It runs once every deep $ref is written out, since a mark or a
// placeholder inside an extension would not be found.
//
// Of a 3.2 source it reports too what no extension carries, and an extension its
// author wrote that a conversion to 3.2 will take for a carried field. A source
// that declares 3.0 or 3.1 keeps a 3.2 field it holds, which detectOAS32Features
// reports, and an OAS 2.0 source has it carried, since every other field of such
// a source is converted.
func (c *Converter) carryOAS32Fields(doc *parser.OAS3Document, source parser.OASVersion, result *ConversionResult) error {
	from32 := source >= parser.OASVersion320
	if !from32 && source != parser.OASVersion20 {
		return nil
	}
	if found, _ := holdsAny(doc, func(at carrying) bool {
		return holdsCarried(at) || len(leftInPlace(at.object)) > 0 || from32 && carriesValue(at)
	}); !found {
		return nil
	}

	type held struct {
		carrying
		// path is "" for an object too deep to be reported.
		path   string
		fields []carrier.Field
		// refused says, by name, why a conversion to 3.2 will leave a field in its
		// extension. The others are read back.
		refused map[string]error
		// inside says the object is part of another carried value.
		inside, reported bool
	}
	var found []held
	var outer outerMoves
	reader := newCarriedReader(doc)
	eachCarrying(doc, true, func(v *refVisitor, at carrying) {
		for _, field := range leftInPlace(at.object) {
			path := v.issuePath()
			if field == "mediaTypes" {
				path = childPath(path, field)
			}
			c.reportOAS32Kept(result, path, field)
		}
		if !holdsCarried(at) && (!from32 || !carriesValue(at)) {
			return
		}
		var fields []carrier.Field
		var refused map[string]error
		after := reader.afterwards(at)
		for i, f := range carrier.FieldsOf(at.object) {
			if f.IsSet(at.object) {
				fields = append(fields, f)
				if after != nil && after[i].refused != nil {
					if refused == nil {
						refused = make(map[string]error)
					}
					refused[f.Name] = after[i].refused
				}
			} else if from32 && after != nil && after[i].read {
				c.reportAuthorExtension(f, childPath(v.issuePath(), f.Extension), result)
			}
		}
		if len(fields) > 0 {
			at := held{carrying: at, fields: fields, refused: refused, inside: outer.enter(v, fields), reported: outer.reported()}
			if at.reported {
				at.path = v.issuePath()
			}
			found = append(found, at)
		}
	})
	// Before anything moves, since a $ref inside an extension is out of reach.
	if holdsDeepRef(doc) {
		moves := movesIn(doc, func(f carrier.Field, object any) (string, string, bool) {
			return f.Name, f.Extension, f.IsSet(object)
		})
		moves.respell(doc, newDocReader(doc))
	}

	for _, at := range found {
		for _, f := range at.fields {
			// The XML Object is written to here, so this runs for one not reported.
			severity, effect := carriedLoss(f, at.carrying)
			if at.reported {
				c.reportCarried(f, at.object, at.path, severity, effect, at.refused[f.Name], result)
			}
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

// reportCarried reports that f of object, at path, is about to move to its
// extension, and what that replaces.
func (c *Converter) reportCarried(f carrier.Field, object any, path string, severity Severity, effect string, refused error, result *ConversionResult) {
	if old, written := f.Carried(object); written {
		c.addIssueWithContext(result, childPath(path, f.Extension),
			fmt.Sprintf("The %s extension (%s) is replaced by %s", f.Extension, quoteValue(old), f.Name),
			fmt.Sprintf("OAS %s has no %s on %s, and the output holds the one of the source under this name",
				result.TargetVersion, f.Name, withArticle(f.Object)))
	}
	later := "a conversion to 3.2 reads it back"
	if refused != nil {
		later = notAllowed(refused)
	}
	issue := ConversionIssue{
		// The document has no path of its own.
		Path:     cmp.Or(path, f.Name),
		Message:  fmt.Sprintf("'%s' is OAS 3.2+ only; carried as '%s'", f.Name, f.Extension),
		Severity: severity,
		Context: fmt.Sprintf("OAS %s has no %s on %s, so %s; %s",
			result.TargetVersion, f.Name, withArticle(f.Object), effect, later),
	}
	c.populateIssueLocation(&issue, issue.Path)
	result.Issues = append(result.Issues, issue)
}

// reportAuthorExtension reports an extension of a 3.2 source that has the name
// of a carrier and no field beside it, so it is its author's and is left as it
// is.
func (c *Converter) reportAuthorExtension(f carrier.Field, path string, result *ConversionResult) {
	c.addIssueWithContext(result, path,
		fmt.Sprintf("The %s extension is left as it is; a later conversion to 3.2 will read it as %s", f.Extension, f.Name),
		fmt.Sprintf("OAS %s has no %s on %s, and this is the name a conversion from 3.2 carries it under; rename the extension to keep it one",
			result.TargetVersion, f.Name, withArticle(f.Object)))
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
	depth  int
	fields []carrier.Field
	inside bool
}

// enter records the object the visit v is at, which it comes to after those the
// object is in, and reports whether it is part of the value of a field to move.
func (o *outerMoves) enter(v *refVisitor, fields []carrier.Field) bool {
	held := *o
	// The visit has left an object once it has been higher than it.
	for len(held) > 0 && v.lowest < held[len(held)-1].depth {
		held = held[:len(held)-1]
	}
	v.lowest = v.depth
	inside := false
	if len(held) > 0 {
		last := held[len(held)-1]
		inside = last.inside || slices.ContainsFunc(last.fields, func(f carrier.Field) bool {
			return f.Name == v.path[last.depth]
		})
	}
	*o = append(held, outerMove{v.depth, fields, inside})
	return inside
}

// reported reports whether the object entered last is reported on its own. One
// inside more than maxEncodingNestingDepth others is covered by the issue on the
// outermost, since the paths of a chain of them grow with the square of its
// length.
func (o outerMoves) reported() bool { return len(o) <= maxEncodingNestingDepth }

// pointerMoves holds the objects a pass moves to another key of the object
// holding them, as a tree of pointer tokens. A path is held once however many moves
// go through it, so the tree of a chain of nested objects is as long as the chain.
type pointerMoves struct {
	// steps gives, for a place and the token below it, where that leads. Place 0
	// is the document. A moved object is found under the key it had, and what is
	// below it under both.
	steps map[pointerStep]pointerPlace
	// places counts the places, and line is those the path of the last move goes
	// through.
	places int
	line   []int
}

type pointerStep struct {
	from  int
	token string
}

type pointerPlace struct {
	place int
	// to is the key the object goes to, or "" for one that stays.
	to string
}

// movesIn returns the moves of doc's carried fields. moved says whether a field of
// an object moves, and the key it had and the one it goes to. The document has the
// fields themselves set.
func movesIn(doc *parser.OAS3Document, moved func(f carrier.Field, object any) (from, to string, ok bool)) *pointerMoves {
	m := &pointerMoves{steps: make(map[pointerStep]pointerPlace)}
	eachCarrying(doc, true, func(v *refVisitor, at carrying) {
		for _, f := range carrier.FieldsOf(at.object) {
			if !leadsToRefs(f) {
				continue
			}
			if from, to, ok := moved(f, at.object); ok {
				m.add(v, f.Name, from, to)
			}
		}
	})
	return m
}

// add records that what the object v is at holds in the field called name was
// under the key from and goes under to.
func (m *pointerMoves) add(v *refVisitor, name, from, to string) {
	// What the visit has not left since the last move is the same line.
	m.line = m.line[:min(len(m.line), v.lowest)]
	v.lowest = v.depth
	at := 0
	if len(m.line) > 0 {
		at = m.line[len(m.line)-1]
	}
	for _, token := range v.path[len(m.line):] {
		at = m.below(at, token)
		m.line = append(m.line, at)
	}
	m.steps[pointerStep{at, from}] = pointerPlace{m.below(at, name), to}
}

// below returns the place under token, a new one where there is none.
func (m *pointerMoves) below(from int, token string) int {
	step := pointerStep{from, token}
	if known, ok := m.steps[step]; ok {
		return known.place
	}
	m.places++
	m.steps[step] = pointerPlace{place: m.places}
	return m.places
}

// respell writes every deep local $ref of doc that leads through a moved object
// to where the object goes. before reads the document as the $refs were written
// for it, with nothing moved.
func (m *pointerMoves) respell(doc *parser.OAS3Document, before *docReader) {
	if len(m.steps) == 0 {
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
	at := 0
	for i, token := range tokens {
		step, ok := m.steps[pointerStep{at, token}]
		if !ok {
			break
		}
		if step.to != "" {
			if moved == nil {
				moved = slices.Clone(tokens)
			}
			moved[i] = step.to
		}
		at = step.place
	}
	return moved, moved != nil
}
