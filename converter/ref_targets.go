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

// movedRefs is the deep $refs of one conversion.
type movedRefs struct {
	// originals holds each rewritten $ref as written, and targets the mark of
	// the object it names, both indexed by placeholder number.
	originals []string
	targets   []int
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

// hasDeepRef reports whether any $ref of doc is a deep one. It allocates nothing
// per node.
func hasDeepRef(doc any) bool {
	found := false
	v := &refVisitor{visit: func(_ []string, n refNode) {
		if !found && n.ref != nil && deepLocalRef(*n.ref) {
			found = true
		}
	}}
	v.root(doc)
	return found
}

// pointerKeys returns the keys a $ref may be found under: its tokens as written
// and, where that differs, percent-decoded, in the order to try them.
func pointerKeys(ref string) []string {
	rest, ok := pathutil.CutRefPrefix(ref, "#/")
	if !ok {
		return nil
	}
	key := func(pointer string) string {
		tokens := strings.Split(pointer, "/")
		for i, token := range tokens {
			tokens[i] = pathutil.UnescapeRefToken(token)
		}
		return strings.Join(tokens, "\x00")
	}
	keys := []string{key(rest)}
	if decoded, err := url.PathUnescape(rest); err == nil && decoded != rest {
		keys = append(keys, key(decoded))
	}
	return keys
}

// markDeepRefs returns the document to convert in place of the parsed one: a
// copy with each deep $ref replaced by a placeholder and its target marked. It
// returns nil when the document holds no deep $ref, which leaves the source to
// be converted as it is.
func markDeepRefs(parsed *parser.ParseResult) *movedRefs {
	if !hasDeepRef(parsed.Document) {
		return nil
	}
	switch doc := parsed.Document.(type) {
	case *parser.OAS2Document:
		parsed.Document = doc.DeepCopy()
	case *parser.OAS3Document:
		parsed.Document = doc.DeepCopy()
	}

	wanted := make(map[string]bool)
	visitRefNodes(parsed.Document, func(_ []string, n refNode) {
		if n.ref != nil && deepLocalRef(*n.ref) {
			for _, key := range pointerKeys(*n.ref) {
				wanted[key] = true
			}
		}
	})

	// A $ref naming nothing, or naming what holds no extensions, is left to the
	// prefix rewriting.
	marks := make(map[string]int)
	visitRefNodes(parsed.Document, func(path []string, n refNode) {
		if n.extra == nil || len(path) == 0 {
			return
		}
		key := strings.Join(path, "\x00")
		if !wanted[key] {
			return
		}
		if *n.extra == nil {
			*n.extra = make(map[string]any, 1)
		}
		id := len(marks)
		marks[key] = id
		(*n.extra)[refMarkPrefix+strconv.Itoa(id)] = true
	})

	moved := &movedRefs{}
	placeholders := make(map[string]string)
	visitRefNodes(parsed.Document, func(_ []string, n refNode) {
		if n.ref == nil || !deepLocalRef(*n.ref) {
			return
		}
		placeholder, ok := placeholders[*n.ref]
		if !ok {
			for _, key := range pointerKeys(*n.ref) {
				if id, found := marks[key]; found {
					placeholder = refPlaceholderPrefix + strconv.Itoa(len(moved.originals))
					moved.originals = append(moved.originals, *n.ref)
					moved.targets = append(moved.targets, id)
					break
				}
			}
			placeholders[*n.ref] = placeholder
		}
		if placeholder != "" {
			*n.ref = placeholder
		}
	})
	return moved
}

// markedAt is a mark found in the converted document on one sort of object.
type markedAt struct {
	id   string
	kind refKind
}

// restoreDeepRefs writes each placeholder of the converted document as a pointer
// to where its target now is, and removes the marks. A target the conversion did
// not keep, or kept as another sort of object, is reported.
func (c *Converter) restoreDeepRefs(moved *movedRefs, result *ConversionResult) {
	// Of several copies, the first by pointer, so the choice does not follow
	// map order.
	found := make(map[markedAt]string)
	visitRefNodes(result.Document, func(path []string, n refNode) {
		if n.extra == nil {
			return
		}
		for key := range *n.extra {
			id, marked := strings.CutPrefix(key, refMarkPrefix)
			if !marked {
				continue
			}
			var pointer strings.Builder
			pointer.WriteString("#")
			for _, token := range path {
				pointer.WriteString("/" + pathutil.EscapeRefToken(token))
			}
			at := markedAt{id, n.kind}
			if first, ok := found[at]; !ok || pointer.String() < first {
				found[at] = pointer.String()
			}
			delete(*n.extra, key)
		}
		if *n.extra != nil && len(*n.extra) == 0 {
			*n.extra = nil
		}
	})

	var lost []ConversionIssue
	gone := make(map[string]bool)
	visitRefNodes(result.Document, func(path []string, n refNode) {
		if n.ref == nil {
			return
		}
		number, ok := strings.CutPrefix(*n.ref, refPlaceholderPrefix)
		if !ok {
			return
		}
		i, err := strconv.Atoi(number)
		if err != nil || i < 0 || i >= len(moved.originals) {
			return
		}
		if target, ok := found[markedAt{strconv.Itoa(moved.targets[i]), n.kind}]; ok {
			*n.ref = target
			return
		}
		lost = append(lost, ConversionIssue{
			Path:     strings.Join(path, "."),
			Message:  fmt.Sprintf("$ref %q names something that is not in the converted document", moved.originals[i]),
			Severity: SeverityCritical,
		})
		switch n.kind {
		case refKindParameter, refKindResponse:
			// Left in place for removeGoneRefs.
			gone[*n.ref] = true
		default:
			*n.ref = ""
		}
	})

	removeGoneRefs(result.Document, gone)
	moved.quoteOriginals(result.Issues)

	slices.SortFunc(lost, func(a, b ConversionIssue) int {
		if n := strings.Compare(a.Path, b.Path); n != 0 {
			return n
		}
		return strings.Compare(a.Message, b.Message)
	})
	for _, issue := range lost {
		c.addIssue(result, issue.Path, issue.Message, issue.Severity)
	}
}

// quoteOriginals puts back, in issues written during the conversion, each $ref a
// placeholder stood in for.
func (m *movedRefs) quoteOriginals(issues []ConversionIssue) {
	var replacer *strings.Replacer
	restore := func(text string) string {
		if !strings.Contains(text, refPlaceholderPrefix) {
			return text
		}
		if replacer == nil {
			// Highest number first, so that "1" does not match inside "10".
			pairs := make([]string, 0, 2*len(m.originals))
			for i := len(m.originals) - 1; i >= 0; i-- {
				pairs = append(pairs, refPlaceholderPrefix+strconv.Itoa(i), m.originals[i])
			}
			replacer = strings.NewReplacer(pairs...)
		}
		return replacer.Replace(text)
	}
	for i := range issues {
		issues[i].Message = restore(issues[i].Message)
		issues[i].Context = restore(issues[i].Context)
	}
}

// removeGoneRefs finishes the references an empty $ref would leave invalid: a
// parameter whose target is gone is removed, and a response is given the
// description it must have.
func removeGoneRefs(doc any, gone map[string]bool) {
	isGone := func(param *parser.Parameter) bool { return param != nil && gone[param.Ref] }
	describe := func(response *parser.Response) {
		if response != nil && gone[response.Ref] {
			response.Ref, response.Description = "", "The referenced response was not converted"
		}
	}
	var prune func(*parser.PathItem)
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
		if item == nil {
			return
		}
		item.Parameters = slices.DeleteFunc(item.Parameters, isGone)
		for _, entry := range oas32PathItemOperations {
			operation(entry.get(item))
		}
		for _, op := range item.AdditionalOperations {
			operation(op)
		}
	}
	if len(gone) == 0 {
		return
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

// equalSchemas is [parser.Schema.Equals] taking no account of reference marks.
func equalSchemas(a, b *parser.Schema) bool {
	if a.Equals(b) {
		return true
	}
	if !hasRefMarks(a) && !hasRefMarks(b) {
		return false
	}
	return withoutRefMarks(a).Equals(withoutRefMarks(b))
}

func hasRefMarks(schema *parser.Schema) bool {
	found := false
	v := &refVisitor{visit: func(_ []string, n refNode) {
		if n.extra == nil {
			return
		}
		for key := range *n.extra {
			found = found || strings.HasPrefix(key, refMarkPrefix)
		}
	}}
	v.root(schema)
	return found
}

func withoutRefMarks(schema *parser.Schema) *parser.Schema {
	clone := schema.DeepCopy()
	visitRefNodes(clone, func(_ []string, n refNode) {
		if n.extra == nil || *n.extra == nil {
			return
		}
		maps.DeleteFunc(*n.extra, func(key string, _ any) bool { return strings.HasPrefix(key, refMarkPrefix) })
		if len(*n.extra) == 0 {
			*n.extra = nil
		}
	})
	return clone
}

// moveRefMarks gives to the marks of a schema it stands in for.
func moveRefMarks(from, to *parser.Schema) {
	if from == nil || to == nil {
		return
	}
	for key, value := range from.Extra {
		if strings.HasPrefix(key, refMarkPrefix) {
			if to.Extra == nil {
				to.Extra = make(map[string]any)
			}
			to.Extra[key] = value
		}
	}
}
