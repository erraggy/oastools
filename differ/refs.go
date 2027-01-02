package differ

import (
	"cmp"
	"fmt"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// A $ref is a way of writing, so it is never reported for its own sake. Where
// both documents name one component, the component is compared where it is
// declared, and only what is written beside the two $refs is compared here.
// Anywhere else (the name differs, or a reference stands on one side only) what
// stands there in each document is compared, each such pair once for each
// direction it is used in.

const (
	// maxRefDepth bounds both the $refs read one after another and the pairs
	// compared one inside another. Without it, two small rings of components
	// make a report that grows with the square of their sizes.
	maxRefDepth = 32
	// maxRefChanges bounds what comparing pairs may add (changes, and places
	// found inside pairs) before the remaining pairs are left uncompared.
	maxRefChanges = 100_000
)

// refDoc holds what the references of one document can name.
type refDoc struct {
	// besideSchemaRef reports that the keywords beside a schema's $ref apply
	// along with it (OAS 3.1+). Before that they are ignored.
	besideSchemaRef bool
	// readOnlyUnsent reports that a readOnly property is no part of a request (OAS 2.0
	// and 3.0). From OAS 3.1 readOnly is an annotation, so such a property is sent as
	// any other is and its required entry holds for a request too.
	readOnlyUnsent bool
	schemas        map[string]*parser.Schema
	responses      map[string]*parser.Response
	requestBodies  map[string]*parser.RequestBody
	headers        map[string]*parser.Header
	links          map[string]*parser.Link
	pathItems      map[string]*parser.PathItem
	mediaTypes     map[string]*parser.MediaType
	// The rest is read only to tell which ways a component is used.
	parameters   map[string]*parser.Parameter
	callbacks    map[string]*parser.Callback
	callbackRefs map[string]*parser.Reference
	paths        parser.Paths
	webhooks     map[string]*parser.PathItem
	// The prefix a reference to each kind begins with in this document's version.
	schemaPrefix, responsePrefix, parameterPrefix string
	// shapes holds what [refDoc.shapeOf] was asked for.
	shapes map[*parser.Schema]*shape
	// marks holds what [refDoc.leftoverMarks] worked out.
	marks map[*parser.Schema]direction
	// roots holds the name of each component schema, by its address.
	roots map[*parser.Schema]string
	// unsent holds what [refDoc.unsentRequired] found, and unreceived what
	// [refDoc.unreceivedRequired] did.
	unsent, unreceived *unsentEntries
	// everything is what [walkEverything] found, once either was asked for, and pairs the
	// pairs of schemas that apply to one value there.
	everything *useWalk
	pairs      *appliedWalk
	// requiredBy holds what [refDoc.requiredUnused] worked out.
	requiredBy map[*parser.Schema]bothWays
	// annotatedBy holds, for each annotation, what [refDoc.annotated] worked out.
	annotatedBy [annotations]map[*parser.Schema]answer
	// alone holds what [refDoc.refAlone] or [refDoc.withoutRepeats] returned for a schema
	// compared with another, and written the schema it did so for.
	alone   map[[2]*parser.Schema]*parser.Schema
	written map[*parser.Schema]*parser.Schema
	// named holds what [refDoc.byName] returned.
	named map[*parser.Schema]*parser.Schema
	// targets holds what [refDoc.readTarget] found, askedAt the place of each thing asked
	// there, and asked, for each set, what [refDoc.readAsked] found each schema to ask.
	targets map[*parser.Schema]*refTarget
	askedAt map[asked]askedAt
	asked   []map[*parser.Schema]askedSet
}

// rootName returns the name of the component a schema is, if it is one.
func (r *refDoc) rootName(schema *parser.Schema) (string, bool) {
	if r.roots == nil {
		r.roots = make(map[*parser.Schema]string, len(r.schemas))
		for _, name := range maputil.SortedKeys(r.schemas) {
			if root := r.schemas[name]; root != nil {
				r.roots[root] = name
			}
		}
	}
	name, ok := r.roots[schema]
	return name, ok
}

func newRefDoc(pr parser.ParseResult) refDoc {
	if doc, ok := pr.OAS2Document(); ok && doc != nil {
		return refDoc{schemas: doc.Definitions, responses: doc.Responses, parameters: doc.Parameters, paths: doc.Paths, readOnlyUnsent: true,
			schemaPrefix: pathutil.RefPrefixDefinitions, responsePrefix: pathutil.RefPrefixResponses, parameterPrefix: pathutil.RefPrefixParameters}
	}
	// A document built in Go may name no version, and is read as the newest.
	newest := pr.OASVersion == parser.Unknown || pr.OASVersion >= parser.OASVersion310
	refs := refDoc{schemaPrefix: pathutil.RefPrefixSchemas, responsePrefix: pathutil.RefPrefixResponses3, parameterPrefix: pathutil.RefPrefixParameters3,
		besideSchemaRef: newest, readOnlyUnsent: !newest}
	doc, ok := pr.OAS3Document()
	if !ok || doc == nil {
		return refs
	}
	refs.paths, refs.webhooks = doc.Paths, doc.Webhooks
	if c := doc.Components; c != nil {
		refs.schemas, refs.responses, refs.requestBodies = c.Schemas, c.Responses, c.RequestBodies
		refs.headers, refs.links, refs.pathItems, refs.mediaTypes = c.Headers, c.Links, c.PathItems, c.MediaTypes
		refs.parameters, refs.callbacks, refs.callbackRefs = c.Parameters, c.Callbacks, c.CallbackRefs
	}
	return refs
}

// byName returns a view of a schema in which each $ref, at any depth, is what [refName] returns
// for it. A schema that several hold, or that holds itself, has one view.
func (r *refDoc) byName(schema *parser.Schema) *parser.Schema {
	if schema == nil {
		return nil
	}
	if view, ok := r.named[schema]; ok {
		return view
	}
	if r.named == nil {
		r.named = make(map[*parser.Schema]*parser.Schema)
	}
	view := *schema
	r.named[schema] = &view
	view.Ref = refName(schema, r.schemas, r.schemaPrefix)
	for _, field := range [...]*map[string]*parser.Schema{&view.Properties, &view.PatternProperties, &view.DependentSchemas, &view.Defs} {
		entries := maps.Clone(*field)
		for name, entry := range entries {
			entries[name] = r.byName(entry)
		}
		*field = entries
	}
	list := func(entries []*parser.Schema) []*parser.Schema {
		entries = slices.Clone(entries)
		for i, entry := range entries {
			entries[i] = r.byName(entry)
		}
		return entries
	}
	for _, field := range [...]*[]*parser.Schema{&view.AllOf, &view.AnyOf, &view.OneOf, &view.PrefixItems} {
		*field = list(*field)
	}
	for _, field := range [...]*any{&view.Items, &view.AdditionalItems, &view.UnevaluatedItems, &view.AdditionalProperties, &view.UnevaluatedProperties} {
		switch value := (*field).(type) {
		case *parser.Schema:
			*field = r.byName(value)
		case []*parser.Schema:
			*field = list(value)
		}
	}
	for _, field := range [...]**parser.Schema{&view.Not, &view.If, &view.Then, &view.Else, &view.Contains, &view.PropertyNames, &view.ContentSchema} {
		*field = r.byName(*field)
	}
	return &view
}

// refKind is one kind of object a $ref can stand for, as each document of a run
// holds it.
type refKind[T any] struct {
	label                      string
	category                   ChangeCategory
	source, target             map[string]*T
	sourcePrefix, targetPrefix string
	ref                        func(*T) string
	// describes reports that the kind says something about what is sent or received.
	describes bool
	// sourceApplies and targetApplies report that an object writes beside its
	// $ref something that applies with what it names. Nil, nothing there does.
	sourceApplies, targetApplies func(*T) bool
	// annotate returns what a $ref names with the annotations written beside the
	// $refs that led to it. Nil, the kind has none worth carrying.
	annotate func(target *T, layers []*T) *T
}

// refsOf returns what the references of one document can name.
func (d *Differ) refsOf(s side) *refDoc {
	if s == inSource {
		return &d.sourceRefs
	}
	return &d.targetRefs
}

func (d *Differ) schemaRefs() refKind[parser.Schema] {
	kind := refKind[parser.Schema]{label: "schema", category: CategorySchema,
		source: d.sourceRefs.schemas, target: d.targetRefs.schemas,
		sourcePrefix: d.sourceRefs.schemaPrefix, targetPrefix: d.targetRefs.schemaPrefix,
		ref: schemaRef, describes: true, annotate: annotatedSchema}
	if d.sourceRefs.besideSchemaRef {
		kind.sourceApplies = constrainsBesideRef
	}
	if d.targetRefs.besideSchemaRef {
		kind.targetApplies = constrainsBesideRef
	}
	return kind
}

// constrainsBesideRef reports whether a schema writes beside its $ref anything
// but annotations and extensions.
func constrainsBesideRef(schema *parser.Schema) bool {
	rest := withoutAnnotations(schema)
	rest.Ref, rest.Extra = "", nil
	return !reflect.ValueOf(rest).IsZero()
}

// withoutAnnotations returns a shallow copy of a schema without the keywords that
// say nothing about which values it accepts. Extensions stay, since x-nullable does.
func withoutAnnotations(schema *parser.Schema) parser.Schema {
	rest := *schema
	rest.Title, rest.Description, rest.Comment = "", "", ""
	rest.Default, rest.Example, rest.Examples = nil, nil, nil
	rest.Deprecated, rest.ReadOnly, rest.WriteOnly = false, false, false
	rest.ExternalDocs, rest.XML = nil, nil
	return rest
}

// annotatedSchema returns target with the annotations and extensions of layers,
// outermost first, or target itself when they write none.
func annotatedSchema(target *parser.Schema, layers []*parser.Schema) *parser.Schema {
	view, annotated := *target, false
	for _, layer := range slices.Backward(layers) {
		if layer.Title == "" && layer.Description == "" && !layer.Deprecated && !layer.ReadOnly && !layer.WriteOnly && len(layer.Extra) == 0 {
			continue
		}
		annotated = true
		view.Title = cmp.Or(layer.Title, view.Title)
		view.Description = cmp.Or(layer.Description, view.Description)
		view.Deprecated = view.Deprecated || layer.Deprecated
		view.ReadOnly = view.ReadOnly || layer.ReadOnly
		view.WriteOnly = view.WriteOnly || layer.WriteOnly
		if len(layer.Extra) > 0 {
			extra := make(map[string]any, len(view.Extra)+len(layer.Extra))
			maps.Copy(extra, view.Extra)
			maps.Copy(extra, layer.Extra)
			view.Extra = extra
		}
	}
	if !annotated {
		return target
	}
	return &view
}

func schemaRef(s *parser.Schema) string { return s.Ref }

func (d *Differ) responseRefs() refKind[parser.Response] {
	return refKind[parser.Response]{label: "response", category: CategoryResponse,
		source: d.sourceRefs.responses, target: d.targetRefs.responses,
		sourcePrefix: d.sourceRefs.responsePrefix, targetPrefix: d.targetRefs.responsePrefix,
		ref: func(r *parser.Response) string { return r.Ref }, describes: true}
}

func (d *Differ) requestBodyRefs() refKind[parser.RequestBody] {
	return refKind[parser.RequestBody]{label: "request body", category: CategoryRequestBody,
		source: d.sourceRefs.requestBodies, target: d.targetRefs.requestBodies,
		sourcePrefix: pathutil.RefPrefixRequestBodies, targetPrefix: pathutil.RefPrefixRequestBodies,
		ref: func(b *parser.RequestBody) string { return b.Ref }, describes: true}
}

func (d *Differ) headerRefs() refKind[parser.Header] {
	return refKind[parser.Header]{label: "header", category: CategoryResponse,
		source: d.sourceRefs.headers, target: d.targetRefs.headers,
		sourcePrefix: pathutil.RefPrefixHeaders, targetPrefix: pathutil.RefPrefixHeaders,
		ref: headerRef, describes: true}
}

func headerRef(h *parser.Header) string { return h.Ref }

func (d *Differ) linkRefs() refKind[parser.Link] {
	return refKind[parser.Link]{label: "link", category: CategoryResponse,
		source: d.sourceRefs.links, target: d.targetRefs.links,
		sourcePrefix: pathutil.RefPrefixLinks, targetPrefix: pathutil.RefPrefixLinks,
		ref: func(l *parser.Link) string { return l.Ref }}
}

// The specification leaves the fields beside a Path Item $ref undefined.
func (d *Differ) pathItemRefs() refKind[parser.PathItem] {
	return refKind[parser.PathItem]{label: "path item", category: CategoryEndpoint,
		source: d.sourceRefs.pathItems, target: d.targetRefs.pathItems,
		sourcePrefix: pathutil.RefPrefixPathItems, targetPrefix: pathutil.RefPrefixPathItems,
		ref: func(p *parser.PathItem) string { return p.Ref }, describes: true, sourceApplies: besidePathItemRef, targetApplies: besidePathItemRef}
}

// besidePathItemRef reports whether a Path Item writes beside its $ref anything
// but a summary, a description and extensions.
func besidePathItemRef(item *parser.PathItem) bool {
	rest := *item
	rest.Ref, rest.Summary, rest.Description, rest.Extra = "", "", "", nil
	return !reflect.ValueOf(rest).IsZero()
}

func (d *Differ) mediaTypeRefs(label string, category ChangeCategory) refKind[parser.MediaType] {
	return refKind[parser.MediaType]{label: label, category: category,
		source: d.sourceRefs.mediaTypes, target: d.targetRefs.mediaTypes,
		sourcePrefix: pathutil.RefPrefixMediaTypes, targetPrefix: pathutil.RefPrefixMediaTypes,
		ref: mediaTypeRef, describes: true}
}

// mediaTypeRef reads the $ref of a Media Type Object. The parser's type has no
// field for it, so it lands with the extensions.
func mediaTypeRef(m *parser.MediaType) string {
	if m == nil {
		return ""
	}
	ref, _ := m.Extra["$ref"].(string)
	return ref
}

// follow reads the $ref at holds, and those it leads to through components that
// are only another name for the next. It stops at one that applies something
// beside its own $ref, which is a definition in its own right. layers are at and
// the components passed through. It reports false for a reference that names no
// component of this kind (another document, a place inside a component, an
// anchor, a name that is not defined), or that leads through more than
// maxRefDepth of them, as one that names itself does.
func follow[T any](components map[string]*T, prefix string, at *T, ref func(*T) string, applies func(*T) bool) (name string, target *T, layers []*T, ok bool) {
	target = at
	for hops := 0; ; hops++ {
		next := ref(target)
		if next == "" || (hops > 0 && applies != nil && applies(target)) {
			return name, target, layers, true
		}
		layers = append(layers, target)
		name, target, ok = pathutil.LookupComponent(components, next, prefix)
		if !ok || target == nil || hops >= maxRefDepth {
			return "", nil, nil, false
		}
	}
}

// refPair is what stands at one place in the source document and what stands
// there in the target, at least one of them reached through a $ref.
type refPair struct {
	source, target any
	// label keeps apart pairs graded by different rules: a request body's media
	// type is not graded as a response's is.
	label string
	// direction, ignored, closed and stated keep apart places where one difference is
	// graded differently.
	direction direction
	ignored   bool
	closed    [documents][leftoverKinds]direction
	stated    [documents][leftoverKinds]bool
	// whole is the outermost schema applied where each side stands, which can say
	// something of a property by its name (see [Differ.namedBeside]). It is left out
	// where it is the schema that holds the reference and writes nothing beside it
	// but annotations, so that a reference written alone in many places is compared
	// once.
	whole [documents]*parser.Schema
	// component is the component schema the place is in, and rooted whether it stands
	// at its root, where a schema applied with a use of that component names a
	// property (see [Differ.usesNameProperties]). It is left out anywhere else, so that
	// a reference written alone in many components is compared once.
	component componentKey
	rooted    bool
}

// refChange is one place where a $ref was changed, added or removed.
type refChange struct {
	path     docpath.Route
	from, to string
	label    string
	category ChangeCategory
	pair     refPair
	// within is the pair whose comparison found this place, nil for a place the
	// documents hold.
	within  *pairResult
	at      position
	compare func(path docpath.Route)
}

// pairResult is what comparing a pair found.
type pairResult struct {
	// at is the first place, in path order, the pair stands. Its differences are
	// reported there.
	at docpath.Route
	// differs reports a difference in the pair or in a pair it leads to, and
	// worst is the gravest of them.
	differs bool
	worst   Severity
	// skipped reports that a bound was reached before the pair was compared.
	skipped bool
}

// raise records a difference of the given severity.
func (p *pairResult) raise(severity Severity) {
	p.differs = true
	if severityRank(severity) > severityRank(p.worst) {
		p.worst = severity
	}
}

// diffRefs is called where source and target hold a $ref that is not spelled
// alike, or only one holds one. What they stand for is queued to be compared by
// [Differ.diffRefChanges], unless both name one component, which is compared
// where it is declared. It reports whether source and target are also to be
// compared as written, which is when both are references: what is written beside
// each applies with its target, and is compared apart from it.
func diffRefs[T any](d *Differ, kind refKind[T], source, target *T, path docpath.Route, result *DiffResult, compare func(source, target *T, path docpath.Route, result *DiffResult)) bool {
	from, to := kind.ref(source), kind.ref(target)
	both := from != "" && to != ""
	if both {
		sourceRest, sourceCut := pathutil.CutRefPrefix(from, kind.sourcePrefix)
		targetRest, targetCut := pathutil.CutRefPrefix(to, kind.targetPrefix)
		if sourceCut && targetCut && sourceRest == targetRest {
			return true
		}
	}

	beforeName, before, beforeLayers, beforeOK := follow(kind.source, kind.sourcePrefix, source, kind.ref, kind.sourceApplies)
	afterName, after, afterLayers, afterOK := follow(kind.target, kind.targetPrefix, target, kind.ref, kind.targetApplies)
	notCompared := func(severity Severity, why string) {
		d.addChange(result, path.Field("$ref"), refChangeType(from, to), kind.category, severity, orNil(from), orNil(to),
			refChangeMessage(kind.label, from, to)+"; not compared, because "+why)
	}
	switch {
	case !beforeOK || !afterOK:
		severity := SeverityWarning
		if kind.describes {
			severity = d.grade(unknown, SeverityError, SeverityWarning)
		}
		notCompared(severity, "only a $ref to a "+kind.label+" this document defines is followed")
		return both
	case both && sameDirectComponent(kind, from, to):
		return true
	}

	// A $ref on one side only is compared with what is written out on the other.
	// A constraint beside it, or beside one it leads to, cannot be matched so.
	if !both {
		applies, place, found := kind.sourceApplies, source, before
		if from == "" {
			applies, place, found = kind.targetApplies, target, after
		}
		if applies != nil && (applies(place) || kind.ref(found) != "") {
			notCompared(SeverityError, "what is written beside a $ref applies along with its target")
			return false
		}
	}

	// With references on both sides, what is written beside the two is compared as
	// written, so only the annotations of the components passed through are carried.
	if both {
		beforeLayers, afterLayers = beforeLayers[1:], afterLayers[1:]
	}
	sourceView, targetView := before, after
	if kind.annotate != nil && kind.sourceApplies != nil {
		sourceView = kind.annotate(before, beforeLayers)
	}
	if kind.annotate != nil && kind.targetApplies != nil {
		targetView = kind.annotate(after, afterLayers)
	}
	if both && beforeName == afterName && sourceView == before && targetView == after {
		return true
	}

	// Inside what both documents ignore, what the references name is not read.
	if d.besideRef.set {
		d.addChange(result, path.Field("$ref"), refChangeType(from, to), kind.category, SeverityInfo, orNil(from), orNil(to),
			refChangeMessage(kind.label, from, to))
		return both
	}

	// A side with annotations of its own is keyed by its place, and one without by
	// its component, so that a pair of components is compared once.
	pair := refPair{source: pairKey(source, before, sourceView), target: pairKey(target, after, targetView), label: kind.label}
	at := d.at
	if d.Mode == ModeBreaking {
		pair.direction, pair.ignored = d.direction(), d.at.ignored
		for s, holder := range [documents]*T{source, target} {
			if whole := d.at.whole[s]; any(whole) != any(holder) || whole != nil && constrainsBesideRef(whole) {
				pair.whole[s] = whole
			}
		}
		if d.usesNameProperties(inSource) || d.usesNameProperties(inTarget) {
			pair.component, pair.rooted = d.at.component, d.at.rooted
		}
		for s := range documents {
			for kind := range leftoverKinds {
				pair.closed[s][kind] = d.closedWays(s, kind)
				pair.stated[s][kind] = d.stated(s, kind)
				// A pair is compared once for all the schemas that stand around it.
				at.scopes[s][kind].by = nil
			}
		}
	}
	d.refChanges = append(d.refChanges, refChange{path: path, from: from, to: to, label: kind.label, category: kind.category,
		pair: pair, within: d.comparing, at: at,
		compare: func(path docpath.Route) { compare(sourceView, targetView, path, result) }})
	return both
}

// sameDirectComponent reports whether two $refs name one component, which is
// then compared where it is declared.
func sameDirectComponent[T any](kind refKind[T], from, to string) bool {
	sourceName, _, sourceOK := pathutil.LookupComponent(kind.source, from, kind.sourcePrefix)
	targetName, _, targetOK := pathutil.LookupComponent(kind.target, to, kind.targetPrefix)
	return sourceOK && targetOK && sourceName == targetName
}

// pairKey identifies what is compared for one side of a pair.
func pairKey[T any](place, found, view *T) any {
	if view == found {
		return found
	}
	return place
}

func orNil(ref string) any {
	if ref == "" {
		return nil
	}
	return ref
}

func refChangeType(from, to string) ChangeType {
	switch {
	case from == "":
		return ChangeTypeAdded
	case to == "":
		return ChangeTypeRemoved
	}
	return ChangeTypeModified
}

func refChangeMessage(label, from, to string) string {
	switch {
	case from == "":
		return fmt.Sprintf("%s written in place replaced by $ref %q", label, to)
	case to == "":
		return fmt.Sprintf("$ref %q replaced by a %s written in place", from, label)
	}
	return fmt.Sprintf("$ref changed from %q to %q", from, to)
}

// severityRank orders severities from least to gravest.
func severityRank(s Severity) int {
	switch s {
	case SeverityInfo:
		return 0
	case SeverityWarning:
		return 1
	case SeverityError:
		return 2
	default:
		return 3
	}
}

// diffRefChanges compares each pair a changed $ref brought together, once, and
// reports the change at every place it was made, with the gravest severity the
// pair leads to. A pair that is alike is not reported.
//
// The places are taken a level at a time, in path order within each: those the
// documents hold, then those found while comparing the pairs of the level
// before. That makes the place a pair is compared at the same on every run,
// whatever order the maps were ranged in, and makes every pair cost one
// comparison, however the components refer to each other.
func (d *Differ) diffRefChanges(result *DiffResult) {
	if len(d.refChanges) == 0 {
		return
	}
	pairs := make(map[refPair]*pairResult)
	var all []refChange
	first, inside := len(result.Changes), 0
	for depth := 0; len(d.refChanges) > 0; depth++ {
		level := d.refChanges
		d.refChanges = nil
		slices.SortFunc(level, func(a, b refChange) int {
			return cmp.Or(a.path.CompareText(b.path), strings.Compare(a.from, b.from), strings.Compare(a.to, b.to))
		})
		for _, site := range level {
			if pairs[site.pair] != nil {
				continue
			}
			found := &pairResult{at: site.path, worst: SeverityInfo}
			pairs[site.pair] = found
			if depth >= maxRefDepth || len(result.Changes)-first+inside+len(d.refChanges) > maxRefChanges {
				found.skipped = true
				found.raise(SeverityError)
				continue
			}
			start := len(result.Changes)
			d.comparing, d.at = found, site.at
			site.compare(site.path)
			d.comparing, d.at = nil, position{}
			for _, change := range result.Changes[start:] {
				found.raise(change.Severity)
			}
		}
		all = append(all, level...)
		if depth > 0 {
			inside += len(level)
		}
	}

	raisePairs(pairs, all)

	for _, site := range all {
		found := pairs[site.pair]
		if !found.differs {
			continue
		}
		message := refChangeMessage(site.label, site.from, site.to)
		switch {
		case found.skipped:
			message += "; not compared, because the references lead further than diff follows them"
		case found.at.CompareText(site.path) != 0:
			message += "; the differences are listed at " + found.at.String()
		}
		d.addChange(result, site.path.Field("$ref"), refChangeType(site.from, site.to), site.category, found.worst, orNil(site.from), orNil(site.to), message)
	}
}

// raisePairs makes every pair as grave as the gravest pair it leads to. A pair is
// taken up again only when it grows graver, so this is linear in the places.
func raisePairs(pairs map[refPair]*pairResult, places []refChange) {
	leading := make(map[*pairResult][]*pairResult)
	var raised []*pairResult
	for _, site := range places {
		if site.within == nil {
			continue
		}
		inner := pairs[site.pair]
		if leading[inner] == nil && inner.differs {
			raised = append(raised, inner)
		}
		leading[inner] = append(leading[inner], site.within)
	}
	for len(raised) > 0 {
		inner := raised[len(raised)-1]
		raised = raised[:len(raised)-1]
		for _, outer := range leading[inner] {
			if !outer.differs || severityRank(inner.worst) > severityRank(outer.worst) {
				outer.raise(inner.worst)
				raised = append(raised, outer)
			}
		}
	}
}

// schemaAt returns the schema a $ref names: a component, or a schema written inside
// one under a keyword that holds schemas. It reports false for any other reference,
// and for one that leads to no schema. An entry written with no value is nil.
func (r *refDoc) schemaAt(ref string) (*parser.Schema, bool) {
	if _, target, ok := pathutil.LookupComponent(r.schemas, ref, r.schemaPrefix); ok {
		return target, true
	}
	rest, ok := pathutil.CutRefPrefix(ref, r.schemaPrefix)
	if !ok {
		return nil, false
	}
	if !strings.Contains(rest, "/") {
		// A pointer can be written with its slashes percent-encoded.
		if decoded, err := url.PathUnescape(rest); err == nil {
			rest = decoded
		}
	}
	tokens := strings.Split(rest, "/")
	_, at, ok := pathutil.LookupComponent(r.schemas, r.schemaPrefix+tokens[0], r.schemaPrefix)
	for tokens = tokens[1:]; ok && len(tokens) > 0; {
		if at == nil {
			return nil, false
		}
		at, tokens, ok = schemaUnder(at, tokens)
	}
	return at, ok
}

// schemaUnder takes one step of a JSON Pointer from a schema: the keyword tokens
// begins with, and the name or index after it where the keyword holds several
// schemas. It returns the schema there with the tokens left.
func schemaUnder(schema *parser.Schema, tokens []string) (*parser.Schema, []string, bool) {
	keyword, rest := tokens[0], tokens[1:]
	named := func(schemas map[string]*parser.Schema) (*parser.Schema, []string, bool) {
		if len(rest) == 0 {
			return nil, nil, false
		}
		for _, name := range pathutil.TokenSpellings(rest[0]) {
			if found, ok := schemas[name]; ok {
				return found, rest[1:], true
			}
		}
		return nil, nil, false
	}
	listed := func(schemas []*parser.Schema) (*parser.Schema, []string, bool) {
		if len(rest) == 0 {
			return nil, nil, false
		}
		if i, ok := pathutil.ArrayIndex(rest[0]); ok && i < len(schemas) {
			return schemas[i], rest[1:], true
		}
		return nil, nil, false
	}
	orBool := func(value any) (*parser.Schema, []string, bool) {
		switch v := value.(type) {
		case *parser.Schema:
			return v, rest, true
		case []*parser.Schema:
			return listed(v)
		}
		return nil, nil, false
	}
	switch keyword {
	case "properties":
		return named(schema.Properties)
	case "patternProperties":
		return named(schema.PatternProperties)
	case "dependentSchemas":
		return named(schema.DependentSchemas)
	case "$defs":
		return named(schema.Defs)
	case "allOf":
		return listed(schema.AllOf)
	case "anyOf":
		return listed(schema.AnyOf)
	case "oneOf":
		return listed(schema.OneOf)
	case "prefixItems":
		return listed(schema.PrefixItems)
	case "items":
		return orBool(schema.Items)
	case "additionalItems":
		return orBool(schema.AdditionalItems)
	case "additionalProperties":
		return orBool(schema.AdditionalProperties)
	case "unevaluatedItems":
		return orBool(schema.UnevaluatedItems)
	case "unevaluatedProperties":
		return orBool(schema.UnevaluatedProperties)
	case "not":
		return schema.Not, rest, schema.Not != nil
	case "if":
		return schema.If, rest, schema.If != nil
	case "then":
		return schema.Then, rest, schema.Then != nil
	case "else":
		return schema.Else, rest, schema.Else != nil
	case "contains":
		return schema.Contains, rest, schema.Contains != nil
	case "propertyNames":
		return schema.PropertyNames, rest, schema.PropertyNames != nil
	case "contentSchema":
		return schema.ContentSchema, rest, schema.ContentSchema != nil
	}
	return nil, nil, false
}
