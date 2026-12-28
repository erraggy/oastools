// ref_targets.go keeps a local $ref that points past a component naming the
// same object after a conversion.
//
// A conversion moves, renames and removes the objects inside components and
// paths: a tuple position, a response's schema, an entry of a parameter list.
// Rather than restate each of those moves, the object such a $ref names is
// marked with an extension before the conversion, which carries extensions along
// with what holds them, and the $ref is written to wherever the mark ends up.

package converter

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

const (
	// refMarkPrefix begins the extension marking a referenced object.
	refMarkPrefix = "x-oastools-ref-target-"
	// refPlaceholderPrefix begins the $ref standing in for a referenced one
	// while the document is converted. No $ref rewriting recognizes it.
	refPlaceholderPrefix = "#/x-oastools-ref/"
)

// movedRefs is the deep $refs of one conversion. Its mark keys and placeholders
// are chosen so that the document wrote none of them.
type movedRefs struct {
	// markPrefix begins each mark key, and marks numbers the exact keys made.
	markPrefix string
	// placeholderPrefix begins each placeholder.
	placeholderPrefix string
	marks             map[string]int
	// copied holds the mark keys on copies, which a $ref goes to only where the
	// object itself is not in the output.
	copied map[string]bool
	// placeholders numbers the exact placeholders made, and the rest hold, by
	// that number, the $ref as written, its mark, and where it was written.
	placeholders map[string]int
	originals    []string
	targets      []int
	writtenAt    []refSites
	// booleans holds, for a placeholder whose target is a boolean schema, where
	// it is to be found. A boolean holds no mark, so the placeholder's target is
	// the mark of the schema holding it.
	booleans map[int]booleanSlot
	// booleansIn holds, for the mark of a schema, the numbers of the placeholders
	// whose target is or was a boolean schema in it.
	booleansIn map[int][]int
	// quoter replaces each placeholder in a text, once quoteOriginals has met
	// one.
	quoter *strings.Replacer
}

// refSites is where the source wrote a $ref: the path of the first place, and
// how many places there are, since only a $ref with one place is reported there.
// The path shares its keys with the document, which a written one would copy for
// each $ref below them.
type refSites struct {
	first []string
	count int
}

// add records one more place.
func (s *refSites) add(path []string) {
	if s.count == 0 {
		s.first = slices.Clone(path)
	}
	s.count++
}

// booleanSlot is the keyword of a schema that a boolean schema is under once
// converted, the keyword the source wrote it under, and its value.
type booleanSlot struct {
	keyword string
	written string
	value   bool
}

// booleansUnder returns the numbers of the placeholders whose target is the
// boolean schema the source wrote under keyword of s, in no particular order. It
// reads the marks on s alone, since a document may hold as many such $refs as
// schemas to ask it of.
func (m *movedRefs) booleansUnder(s *parser.Schema, keyword string) []int {
	if m == nil {
		return nil
	}
	var numbers []int
	for key := range s.Extra {
		id, mark := m.marks[key]
		if !mark {
			continue
		}
		for _, number := range m.booleansIn[id] {
			// One that followBooleanItems moved has another target.
			if m.targets[number] == id && m.booleans[number].written == keyword {
				numbers = append(numbers, number)
			}
		}
	}
	return numbers
}

// namesBoolean reports whether a deep $ref names the boolean schema the source
// wrote under keyword of s.
func (m *movedRefs) namesBoolean(s *parser.Schema, keyword string) bool {
	return len(m.booleansUnder(s, keyword)) > 0
}

// followBooleanItems has each deep $ref to a boolean schema under items in from,
// which is being moved to to, name the one there. A boolean holds no mark of its
// own, so to is given one.
func (m *movedRefs) followBooleanItems(from, to *parser.Schema) {
	numbers := m.booleansUnder(from, fieldItems)
	if len(numbers) == 0 {
		return
	}
	id := len(m.marks)
	mark := m.markPrefix + strconv.Itoa(id)
	m.marks[mark], m.booleansIn[id] = id, numbers
	for _, number := range numbers {
		m.targets[number] = id
	}
	if to.Extra == nil {
		to.Extra = make(map[string]any, 1)
	}
	to.Extra[mark] = true
}

// standsIn reports whether ref is a placeholder for a deep $ref, which
// restoreDeepRefs writes out or reports once the conversion is done.
func (m *movedRefs) standsIn(ref string) bool {
	if m == nil {
		return false
	}
	_, ok := m.placeholders[ref]
	return ok
}

// deepLocalRef reports whether ref is a local pointer past a component, such as
// "#/definitions/Pet/properties/id" or any pointer into paths. A pointer to a
// whole component is rewritten by its prefix and is not one.
func deepLocalRef(ref string) bool {
	rest, ok := pathutil.CutRefPrefix(ref, "#/")
	if !ok {
		return false
	}
	component := isComponentPointer(rest)
	// RFC 6901 decodes a fragment before splitting it, so only an encoded
	// separator or an encoded prefix can change what shape a pointer has. The
	// test for it keeps every other "%" from costing a decode.
	if strings.Contains(rest, "%2F") || strings.Contains(rest, "%2f") {
		if decoded, err := url.PathUnescape(rest); err == nil {
			return !isComponentPointer(decoded)
		}
	}
	return !component
}

// isComponentPointer reports whether what follows "#/" names a whole component.
func isComponentPointer(rest string) bool {
	root, below, ok := strings.Cut(rest, "/")
	if !ok {
		return false
	}
	switch root {
	case "definitions", "parameters", "responses", "securityDefinitions":
		return !strings.Contains(below, "/")
	case "components":
		return strings.Count(below, "/") == 1
	}
	return false
}

// surveyRefs reports whether any $ref of doc is a deep one, and whether doc, as
// only one built in Go can, holds a cycle or shares path items without bound.
func surveyRefs(doc any) (deep, endless bool) {
	found := false
	v := &refVisitor{visit: func(_ []string, n refNode) {
		if !found && n.ref != nil && deepLocalRef(*n.ref) {
			found = true
		}
	}}
	v.root(doc)
	return found, v.endless
}

// pointerSpellingsOf returns the token lists a $ref may name: as written and,
// where that differs and names nothing as written, percent-decoded.
func pointerSpellingsOf(ref string, source *docReader) [][]string {
	pointer, ok := pathutil.CutRefPrefix(ref, "#/")
	if !ok {
		return nil
	}
	tokens := func(pointer string) []string {
		out := strings.Split(pointer, "/")
		for i, token := range out {
			out[i] = pathutil.UnescapeRefToken(token)
		}
		return out
	}
	// readable returns the tokens of a pointer, or nothing for one holding a "~"
	// that begins no escape, which is not a pointer.
	readable := func(pointer string) [][]string {
		if !pathutil.ValidTildes(pointer) {
			return nil
		}
		return [][]string{tokens(pointer)}
	}
	// As [pathutil.ResolvePointer] reads it: a fragment is taken as written only
	// when its leading slash is, and otherwise only decoded whole.
	if !strings.HasPrefix(ref, "#/") {
		fragment, err := url.PathUnescape(ref[1:])
		if err != nil {
			return nil
		}
		return readable(strings.TrimPrefix(fragment, "/"))
	}
	written := tokens(pointer)
	decoded, err := url.PathUnescape(pointer)
	if err != nil || decoded == pointer {
		return readable(pointer)
	}
	// What the spelling as written names may hold no extensions, and the $ref
	// must not then be taken to mean its decoded neighbor.
	if pathutil.ValidTildes(pointer) && source.has(written) {
		return [][]string{written}
	}
	return append(readable(pointer), readable(decoded)...)
}

// findValue returns what tokens lead to in a decoded document, and whether they
// lead to a value, null included.
func findValue(current any, tokens []string) (any, bool) {
	for _, token := range tokens {
		switch node := current.(type) {
		case map[string]any:
			next, ok := node[token]
			if !ok {
				return nil, false
			}
			current = next
		case []any:
			i, ok := pathutil.ArrayIndex(token)
			if !ok || i >= len(node) {
				return nil, false
			}
			current = node[i]
		default:
			return nil, false
		}
	}
	return current, true
}

// pointerTokens splits a pointer that begins with "/" into its tokens.
func pointerTokens(pointer string) []string {
	tokens := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
	for i, token := range tokens {
		tokens[i] = pathutil.UnescapeRefToken(token)
	}
	return tokens
}

// pointerKey joins tokens so that no token can be mistaken for two.
func pointerKey(tokens []string) string {
	return string(appendPointerKey(nil, tokens))
}

// appendPointerKey appends the pointer key of tokens to dst.
func appendPointerKey(dst []byte, tokens []string) []byte {
	for _, token := range tokens {
		dst = append(dst, '/')
		dst = pathutil.AppendEscapedRefToken(dst, token)
	}
	return dst
}

// markDeepRefs returns the document to convert in place of the parsed one, with
// each deep $ref replaced by a placeholder and its target marked. What it writes
// to is a copy, and every entry it does not write to is shared (#707). It
// returns nil when the document holds no deep $ref, which leaves the source to
// be converted as it is.
//
// endless reports a document that cannot be copied, which no conversion of it
// would survive.
func markDeepRefs(parsed *parser.ParseResult, target parser.OASVersion) (marked *movedRefs, endless bool) {
	// A document of another type is left for the conversion to refuse.
	switch parsed.Document.(type) {
	case *parser.OAS2Document, *parser.OAS3Document:
	default:
		return nil, false
	}
	deep, endless := surveyRefs(parsed.Document)
	if !deep || endless {
		return nil, endless
	}

	// Neither prefix may be anywhere in the document: an issue can quote any of
	// its text, and a placeholder found there is replaced.
	prefixes := unusedPrefixes(parsed.Document,
		[2]string{refMarkPrefix, refPlaceholderPrefix}, [2]string{"-", "/"})
	moved := &movedRefs{
		markPrefix:   prefixes[0],
		marks:        make(map[string]int),
		copied:       make(map[string]bool),
		placeholders: make(map[string]int),
		booleans:     make(map[int]booleanSlot),
		booleansIn:   make(map[int][]int),
	}
	placeholderPrefix := prefixes[1]
	moved.placeholderPrefix = placeholderPrefix

	// The marks and placeholders are written to a copy of each entry holding a
	// deep $ref or what one names, which leaves the source as it was.
	doc := parsed.Document
	source := newDocReader(doc)
	spellings := make(map[string][][]string)
	// wanted holds the pointer keys to mark, and lasts their last tokens, so
	// that a key is built only for a node that may be one.
	wanted := make(map[string]bool)
	lasts := make(map[string]bool)
	want := func(tokens []string) {
		wanted[pointerKey(tokens)] = true
		lasts[tokens[len(tokens)-1]] = true
	}
	// Every object the visit reaches, so every one a $ref is written on or a
	// mark is written to, is inside an entry.
	copies := make(map[docEntry]bool)
	enter := func(tokens []string) {
		if entry, _, ok := entryOf(doc, tokens); ok {
			copies[entry] = true
		}
	}
	survey := &refVisitor{track: true, visit: func(path []string, n refNode) {
		if n.ref == nil || !deepLocalRef(*n.ref) {
			return
		}
		enter(path)
		if _, done := spellings[*n.ref]; done {
			return
		}
		spellings[*n.ref] = pointerSpellingsOf(*n.ref, source)
		for _, tokens := range spellings[*n.ref] {
			want(tokens)
			enter(tokens)
			// For a boolean, the schema holding it is what gets marked.
			if _, boolean := source.at(tokens).(bool); boolean && len(tokens) > 1 {
				want(tokens[:len(tokens)-1])
			}
		}
	}}
	survey.root(doc)
	// Past its budget a visit walks a shared node at one place only, so the
	// entries it reports are not every one a mark can be written through, and
	// the whole document is copied.
	switch doc := doc.(type) {
	case *parser.OAS2Document:
		if survey.visits > refVisitBudget {
			parsed.Document = doc.DeepCopy()
		} else {
			parsed.Document = copyOAS2Entries(doc, copies)
		}
	case *parser.OAS3Document:
		if survey.visits > refVisitBudget {
			parsed.Document = doc.DeepCopy()
		} else {
			parsed.Document = copyOAS3Entries(doc, copies)
		}
	}

	// A $ref naming nothing, or naming what holds no extensions, is left to the
	// prefix rewriting.
	targets := make(map[string]int)
	var buf []byte
	visitRefNodes(parsed.Document, func(path []string, n refNode) {
		// A document's every node lies under a field and a key, so path is never
		// empty.
		if n.extra == nil {
			return
		}
		if !lasts[path[len(path)-1]] {
			return
		}
		buf = appendPointerKey(buf[:0], path)
		if !wanted[string(buf)] {
			return
		}
		key := string(buf)
		if *n.extra == nil {
			*n.extra = make(map[string]any, 1)
		}
		id := len(targets)
		targets[key] = id
		mark := moved.markPrefix + strconv.Itoa(id)
		moved.marks[mark] = id
		(*n.extra)[mark] = true
	})

	standIns := make(map[string]string)
	visitRefNodes(parsed.Document, func(path []string, n refNode) {
		if n.ref == nil || !deepLocalRef(*n.ref) {
			return
		}
		placeholder, ok := standIns[*n.ref]
		if !ok {
			for _, tokens := range spellings[*n.ref] {
				id, found := targets[pointerKey(tokens)]
				var slot booleanSlot
				if !found {
					if id, slot, found = booleanTarget(source, tokens, targets, target); !found {
						continue
					}
				}
				number := len(moved.originals)
				placeholder = placeholderPrefix + strconv.Itoa(number)
				moved.placeholders[placeholder] = number
				moved.originals = append(moved.originals, *n.ref)
				moved.writtenAt = append(moved.writtenAt, refSites{})
				if slot.keyword != "" {
					moved.booleans[number] = slot
					moved.booleansIn[id] = append(moved.booleansIn[id], number)
				}
				moved.targets = append(moved.targets, id)
				break
			}
			standIns[*n.ref] = placeholder
		}
		if placeholder != "" {
			number := moved.placeholders[placeholder]
			moved.writtenAt[number].add(path)
			*n.ref = placeholder
		}
	})
	return moved, false
}

// booleanTarget returns the mark of the schema holding the boolean schema tokens
// name, and where under it the boolean will be.
//
// The tuple rewrite is the one that moves a boolean to another keyword: what
// follows the positions is `+"`items`"+` beside `+"`prefixItems`"+`, and
// `+"`additionalItems`"+` beside a list in `+"`items`"+`.
func booleanTarget(source *docReader, tokens []string, targets map[string]int, target parser.OASVersion) (int, booleanSlot, bool) {
	value, boolean := source.at(tokens).(bool)
	if !boolean || len(tokens) < 2 {
		return 0, booleanSlot{}, false
	}
	parent, written := tokens[:len(tokens)-1], tokens[len(tokens)-1]
	keyword := written
	switch keyword {
	case fieldItems, fieldAdditionalItems, fieldAdditionalProperties, fieldUnevaluatedItems, fieldUnevaluatedProperties:
	default:
		// No other keyword holds a boolean schema.
		return 0, booleanSlot{}, false
	}
	id, marked := targets[pointerKey(parent)]
	if !marked {
		return 0, booleanSlot{}, false
	}
	schema, _ := source.at(parent).(map[string]any)
	switch {
	case keyword == fieldItems && schema[fieldPrefixItems] != nil && target == parser.OASVersion20:
		keyword = fieldAdditionalItems
	case keyword == fieldAdditionalItems:
		if _, tuple := schema[fieldItems].([]any); tuple {
			keyword = fieldItems
		}
	}
	return id, booleanSlot{keyword: keyword, written: written, value: value}, true
}

// markedAt is a mark found in the converted document on one sort of object.
type markedAt struct {
	id   int
	kind refKind
}

// goneRef is a placeholder whose target is not there for one sort of referrer.
type goneRef struct {
	ref  string
	kind refKind
}

// restoreDeepRefs writes each placeholder of the converted document as a pointer
// to where its target now is, and removes the marks. A target the conversion did
// not keep, or kept as another sort of object, is reported.
func (c *Converter) restoreDeepRefs(moved *movedRefs, result *ConversionResult) {
	report := func(path []string, original string, writtenAt refSites) {
		issue := ConversionIssue{
			Message:  fmt.Sprintf("$ref %q names something that is not in the converted document", quotedRef(original)),
			Severity: SeverityCritical,
		}
		// Removals move entries, so the position as written is the one a source
		// line can be found for. A $ref written in several places has no one.
		inSource := writtenAt.count == 1
		if inSource {
			path = writtenAt.first
		}
		c.addIssueAt(result, docpath.RouteOfKeys(path), issue, inSource)
	}

	removeGoneRefs(result.Document, goneRefs(moved, result.Document, report))

	// Of several copies, the first by pointer, so the choice does not follow
	// map order.
	found := make(map[markedAt]string)
	copies := make(map[markedAt]string)
	visitRefNodes(result.Document, func(path []string, n refNode) {
		if n.extra == nil {
			return
		}
		for key := range *n.extra {
			id, ok := moved.marks[key]
			if !ok {
				continue
			}
			pointer := pointerKey(path)
			at := markedAt{id, n.kind}
			into := found
			if moved.copied[key] {
				into = copies
			}
			if first, ok := into[at]; !ok || pointer < first {
				into[at] = pointer
			}
			delete(*n.extra, key)
		}
		if *n.extra != nil && len(*n.extra) == 0 {
			*n.extra = nil
		}
	})

	for at, pointer := range copies {
		if _, held := found[at]; !held {
			found[at] = pointer
		}
	}

	output := newDocReader(result.Document)
	spell := refSpeller(output)
	visitRefNodes(result.Document, func(path []string, n refNode) {
		if n.ref == nil {
			return
		}
		number, ok := moved.placeholders[*n.ref]
		if !ok {
			return
		}
		target, ok := found[markedAt{moved.targets[number], n.kind}]
		if slot, boolean := moved.booleans[number]; boolean && ok {
			target += "/" + slot.keyword
			value, held := output.at(pointerTokens(target)).(bool)
			ok = held && value == slot.value
		}
		if ok {
			*n.ref = c.oneText(movedRef, target, spell)
			return
		}
		report(path, moved.originals[number], moved.writtenAt[number])
		*n.ref = ""
	})
}

// refSpeller writes a pointer key as a $ref into doc, percent-encoded where a
// URI fragment requires it.
//
// A reader takes a fragment as written before it decodes it, so an encoded
// spelling that also names something as written would be read as that. The first
// letter of the root token is then encoded too, which leaves only the decoded
// reading.
func refSpeller(doc *docReader) func(key string) string {
	return func(key string) string {
		escaped := (&url.URL{Fragment: key}).EscapedFragment()
		if escaped == key {
			return "#" + key
		}
		if !doc.has(pointerTokens(escaped)) {
			return "#" + escaped
		}
		return fmt.Sprintf("#/%%%02X%s", escaped[1], escaped[2:])
	}
}

// goneRefs returns the parameter and response references whose target the
// converted document does not hold, reporting each. A parameter is removed, and
// can itself be a target, marked or named as a component, so removals are
// followed through.
func goneRefs(moved *movedRefs, doc any, report func(path []string, original string, writtenAt refSites)) map[goneRef]bool {
	type referrer struct {
		path      []string
		at        goneRef
		original  string
		writtenAt refSites
		// marks numbers the targets this referrer is, which go with it.
		marks []int
	}
	marksOf := func(n refNode, count map[markedAt]int) []int {
		var marks []int
		if n.extra != nil {
			for key := range *n.extra {
				if id, ok := moved.marks[key]; ok {
					marks = append(marks, id)
					if count != nil {
						count[markedAt{id, n.kind}]++
					}
				}
			}
		}
		return marks
	}
	holders := make(map[markedAt]int)
	waiting := make(map[markedAt][]*referrer)
	var queue []*referrer
	visitRefNodes(doc, func(path []string, n refNode) {
		marks := marksOf(n, holders)
		if n.ref == nil || *n.ref == "" || (n.kind != refKindParameter && n.kind != refKindResponse) {
			return
		}
		if number, ok := moved.placeholders[*n.ref]; ok {
			r := &referrer{at: goneRef{*n.ref, n.kind}, marks: marks, path: slices.Clone(path)}
			r.original, r.writtenAt = moved.originals[number], moved.writtenAt[number]
			target := markedAt{moved.targets[number], n.kind}
			waiting[target] = append(waiting[target], r)
		}
	})
	// gatherNaming returns the parameter references to each component
	// parameter. Most conversions remove none, so it runs only once one is
	// removed. It returns the map rather than filling one the closure holds,
	// which would move that variable to the heap on every call of goneRefs.
	gatherNaming := func() map[string][]*referrer {
		naming := make(map[string][]*referrer)
		visitRefNodes(doc, func(path []string, n refNode) {
			// A parameter node always carries its $ref, and a placeholder never
			// names a component parameter.
			if n.kind != refKindParameter {
				return
			}
			if name, ok := componentParameterName(*n.ref); ok {
				at := slices.Clone(path)
				naming[name] = append(naming[name], &referrer{
					at:        goneRef{*n.ref, n.kind},
					original:  *n.ref,
					marks:     marksOf(n, nil),
					path:      at,
					writtenAt: refSites{first: at, count: 1},
				})
			}
		})
		return naming
	}
	var naming map[string][]*referrer
	for target, referrers := range waiting {
		if holders[target] == 0 {
			queue = append(queue, referrers...)
		}
	}

	gone := make(map[goneRef]bool)
	for i := 0; i < len(queue); i++ {
		r := queue[i]
		gone[r.at] = true
		report(r.path, r.original, r.writtenAt)
		// Only a parameter is removed, so only a parameter target can go with
		// the referrer: a response is kept, with a description.
		for _, id := range r.marks {
			target := markedAt{id, refKindParameter}
			if holders[target]--; holders[target] == 0 {
				queue = append(queue, waiting[target]...)
			}
		}
		// A removed component parameter is no longer there to be named.
		if r.at.kind == refKindParameter && isComponentParameterPath(r.path) {
			if naming == nil {
				naming = gatherNaming()
			}
			name := r.path[len(r.path)-1]
			queue = append(queue, naming[name]...)
			delete(naming, name)
		}
	}
	return gone
}

// componentParameterName returns the component parameter a $ref names.
func componentParameterName(ref string) (string, bool) {
	for _, prefix := range [...]string{pathutil.RefPrefixParameters3, pathutil.RefPrefixParameters} {
		if token, ok := pathutil.CutRefPrefix(ref, prefix); ok && !strings.Contains(token, "/") {
			return pathutil.DecodeRefToken(token), true
		}
	}
	return "", false
}

func isComponentParameterPath(path []string) bool {
	switch len(path) {
	case 2:
		return path[0] == "parameters"
	case 3:
		return path[0] == "components" && path[1] == "parameters"
	}
	return false
}

// quoteOriginals returns text, written for an issue, with each placeholder
// replaced by the $ref it stands in for, as a message quotes one.
func (m *movedRefs) quoteOriginals(text string) string {
	// Making a replacer costs one entry for each placeholder, and few issues
	// quote one.
	if m == nil || !strings.Contains(text, m.placeholderPrefix) {
		return text
	}
	if m.quoter == nil {
		// Longest first, so that a placeholder numbered 1 does not match inside 10.
		ordered := slices.Collect(maps.Keys(m.placeholders))
		slices.SortFunc(ordered, func(a, b string) int { return len(b) - len(a) })
		pairs := make([]string, 0, 2*len(ordered))
		for _, placeholder := range ordered {
			pairs = append(pairs, placeholder, quotedRef(m.originals[m.placeholders[placeholder]]))
		}
		m.quoter = strings.NewReplacer(pairs...)
	}
	return m.quoter.Replace(text)
}

// removeGoneRefs finishes the references an empty $ref would leave invalid: a
// parameter whose target is gone is removed, and a response is given the
// description it must have.
func removeGoneRefs(doc any, gone map[goneRef]bool) {
	isGone := func(param *parser.Parameter) bool {
		return param != nil && gone[goneRef{param.Ref, refKindParameter}]
	}
	describe := func(response *parser.Response) {
		if response != nil && gone[goneRef{response.Ref, refKindResponse}] {
			response.Ref, response.Description = "", "The referenced response was not converted"
		}
	}
	var prune func(*parser.PathItem)
	// Pruning an item once is enough, and a document built in Go may reach one
	// by many routes, or from within itself.
	var pruned map[*parser.PathItem]bool
	callback := func(callback *parser.Callback) {
		if callback != nil {
			for _, item := range *callback {
				prune(item)
			}
		}
	}
	operation := func(op *parser.Operation) {
		if op == nil {
			return
		}
		op.Parameters = slices.DeleteFunc(op.Parameters, isGone)
		for _, c := range op.Callbacks {
			callback(c)
		}
		if op.Responses != nil {
			describe(op.Responses.Default)
			for _, response := range op.Responses.Codes {
				describe(response)
			}
		}
	}
	prune = func(item *parser.PathItem) {
		if item == nil || pruned[item] {
			return
		}
		if pruned == nil {
			pruned = make(map[*parser.PathItem]bool)
		}
		pruned[item] = true
		item.Parameters = slices.DeleteFunc(item.Parameters, isGone)
		for _, entry := range oas32PathItemOperations {
			operation(entry.get(item))
		}
		for _, op := range item.AdditionalOperations {
			operation(op)
		}
	}

	var parameters map[string]*parser.Parameter
	var responses map[string]*parser.Response
	switch d := doc.(type) {
	case *parser.OAS2Document:
		parameters, responses = d.Parameters, d.Responses
		for _, item := range d.Paths {
			prune(item)
		}
	case *parser.OAS3Document:
		for _, item := range d.Paths {
			prune(item)
		}
		for _, item := range d.Webhooks {
			prune(item)
		}
		if d.Components != nil {
			parameters, responses = d.Components.Parameters, d.Components.Responses
			for _, item := range d.Components.PathItems {
				prune(item)
			}
			for _, c := range d.Components.Callbacks {
				callback(c)
			}
		}
	}
	for name, param := range parameters {
		if isGone(param) {
			delete(parameters, name)
		}
	}
	for _, response := range responses {
		describe(response)
	}
}

// equal is [parser.Schema.Equals] taking no account of this conversion's marks.
// It is Equals itself on a nil receiver, which marks nothing.
func (m *movedRefs) equal(a, b *parser.Schema) bool {
	if a.Equals(b) {
		return true
	}
	if m == nil {
		return false
	}
	return m.unmarked(a).Equals(m.unmarked(b))
}

func (m *movedRefs) unmarked(schema *parser.Schema) *parser.Schema {
	clone := schema.DeepCopy()
	visitRefNodes(clone, func(_ []string, n refNode) {
		if n.extra == nil || *n.extra == nil {
			return
		}
		maps.DeleteFunc(*n.extra, func(key string, _ any) bool {
			_, mark := m.marks[key]
			return mark
		})
		if len(*n.extra) == 0 {
			*n.extra = nil
		}
	})
	return clone
}

// demote turns the marks on a copy into ones a $ref follows only where the
// object the copy was made from is not in the output.
func (m *movedRefs) demote(root any) {
	if m == nil {
		return
	}
	var held []string
	visitRefNodes(root, func(_ []string, n refNode) {
		if n.extra == nil {
			return
		}
		held = held[:0]
		for key := range *n.extra {
			if _, mark := m.marks[key]; mark && !m.copied[key] {
				held = append(held, key)
			}
		}
		for _, key := range held {
			second := key + "-copy"
			m.marks[second], m.copied[second] = m.marks[key], true
			delete(*n.extra, key)
			(*n.extra)[second] = true
		}
	})
}

// carry gives each object of to the marks of the object at the same place in
// from, for a schema that stands in for an equal one.
func (m *movedRefs) carry(from, to *parser.Schema) {
	if m == nil {
		return
	}
	held := make(map[string][]string)
	visitRefNodes(from, func(path []string, n refNode) {
		if n.extra == nil {
			return
		}
		for key := range *n.extra {
			if _, mark := m.marks[key]; mark {
				at := pointerKey(path)
				held[at] = append(held[at], key)
			}
		}
	})
	if len(held) == 0 {
		return
	}
	visitRefNodes(to, func(path []string, n refNode) {
		if n.extra == nil {
			return
		}
		for _, key := range held[pointerKey(path)] {
			if *n.extra == nil {
				*n.extra = make(map[string]any)
			}
			(*n.extra)[key] = true
		}
	})
}
