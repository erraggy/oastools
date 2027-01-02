package fixer

import (
	"reflect"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// fixNullable writes the `nullable: true` of a schema in an OAS 3.1 or later
// document as "null" in its type. OAS 3.1 removed the keyword, so there it says
// nothing, and a schema whose other keywords refuse null goes on refusing it,
// whatever its author meant.
//
// OAS 3.0 applies the keyword only beside a type in the same Schema Object, and
// every other keyword still has its say over null, so the type is all that
// changes. Two are left as written, and the validator goes on warning about
// them: a nullable with no type beside it, since what the author meant by it
// cannot be told from the schema, and one that [nullableToLeave] finds.
func (f *Fixer) fixNullable(doc *parser.OAS3Document, result *FixResult) {
	if doc.OASVersion < parser.OASVersion310 {
		return
	}
	found := false
	var choices, named []*parser.Schema
	walkSchemas(doc, func(_ *schemaWalk, s *parser.Schema) {
		found = found || s.Nullable
		if (len(s.OneOf) > 1 || s.Not != nil || decides(s)) && !goesOnRefusing(s, doc.OASVersion) {
			choices = append(choices, s)
		}
		if s.Anchor != "" || s.DynamicAnchor != "" || s.ID != "" {
			named = append(named, s)
		}
	})
	if !found {
		return
	}
	leave := nullableToLeave(doc, choices, named)
	var lists widenedLists

	walkDefinedSchemas(doc, func(w *schemaWalk, s *parser.Schema) {
		if !s.Nullable {
			return
		}
		hadNull := schemautil.IsNullable(s)
		if _, left := leave[s]; left && !hadNull {
			return
		}
		before := s.Type
		after, typed := lists.withNull(before)
		if !typed {
			return
		}
		s.Type, s.Nullable = after, false

		f.addFix(result, func() Fix {
			description := "replaced 'nullable: true' by 'null' in 'type'"
			if hadNull {
				description = "removed 'nullable: true' beside a 'type' that has 'null' already"
			}
			switch {
			case refusesWhateverType(s, doc.OASVersion):
				description += "; null is still not accepted, since 'enum' or 'const' leaves it out"
			case schemautil.LeavesNullUnsettled(s, doc.OASVersion):
				description += "; another keyword beside 'type' may still refuse null"
			}
			return Fix{
				Type:        FixTypeNullableReplaced,
				Path:        w.at().String(),
				Description: description,
				Before:      before,
				After:       after,
			}
		})
	})
}

// widenedLists holds the list made from each list of types, by where the one it
// was made from begins and how long that is. Schemas that share a list, as those
// one $ref was resolved to do, then share the one with "null" in it too, where
// the document would otherwise hold the length of the list times its uses.
type widenedLists map[widenedFrom]any

type widenedFrom struct {
	first  any // a *any or a *string
	length int
}

// withNull is [schemautil.WithNullType], and never writes into the room behind
// the list it is given, which another list may use.
func (l *widenedLists) withNull(typ any) (any, bool) {
	var from widenedFrom
	switch t := typ.(type) {
	case []any:
		if len(t) > 0 {
			from, typ = widenedFrom{&t[0], len(t)}, slices.Clip(t)
		}
	case []string:
		if len(t) > 0 {
			from, typ = widenedFrom{&t[0], len(t)}, slices.Clip(t)
		}
	}
	if from.length == 0 {
		return schemautil.WithNullType(typ)
	}
	if made, ok := (*l)[from]; ok {
		return made, true
	}
	made, typed := schemautil.WithNullType(typ)
	switch t := made.(type) {
	case []any:
		made = slices.Clip(t)
	case []string:
		made = slices.Clip(t)
	}
	if *l == nil {
		*l = make(widenedLists)
	}
	(*l)[from] = made
	return made, typed
}

// nullableToLeave returns the schemas that must not come to admit null, because
// one of choices, the schemas with a oneOf, a not or an if, accepts null now and
// might then refuse it. A oneOf refuses a value that two of its members admit,
// so beside {type: "null"} a member that is made to admit null takes null away
// from the oneOf; a not and an if turn on what the schema in them admits.
//
// Where a reference leads out of the document, or to something else this cannot
// read, the schemas beside it are left too, and so are those of named, the ones
// with a name of their own, which the reference may be to.
func nullableToLeave(doc *parser.OAS3Document, choices, named []*parser.Schema) map[*parser.Schema]struct{} {
	r := &nullReader{
		doc:     doc,
		answers: make(map[*parser.Schema]nullAnswer),
		targets: make(map[string][]*parser.Schema),
		named:   named,
		left:    make(map[*parser.Schema]struct{}),
	}
	r.nameResources()
	for _, s := range choices {
		if r.oneOf(s.OneOf) != nullRefused {
			for _, member := range s.OneOf {
				r.leaveUnlessAdmits(member)
			}
		}
		r.leaveUnlessAdmits(s.Not)
		if decides(s) {
			r.leaveUnlessAdmits(s.If)
		}
	}
	return r.left
}

// decides reports whether s has an if that a then or an else turns on.
func decides(s *parser.Schema) bool { return s.If != nil && (s.Then != nil || s.Else != nil) }

// refusesWhateverType reports whether an enum or a const of s refuses null, so
// that it does whatever its type becomes.
func refusesWhateverType(s *parser.Schema, version parser.OASVersion) bool {
	return schemautil.EnumIsEmpty(s) || schemautil.EnumRefusesNull(s) || schemautil.ConstRefusesNull(s, version)
}

// goesOnRefusing reports whether the keywords of s alone refuse null, and will
// once the fix has been at s, so that what its oneOf, not or if says of null is
// of no account.
func goesOnRefusing(s *parser.Schema, version parser.OASVersion) bool {
	return refusesWhateverType(s, version) ||
		!s.Nullable && schemautil.ReadNull(s, version) == schemautil.NullRefused
}

// nameResources adds to the named schemas all that stand below an $id.
func (r *nullReader) nameResources() {
	var below []*parser.Schema
	w := &schemaWalk{visited: make(map[any]struct{}), visit: func(s *parser.Schema) { below = append(below, s) }}
	for _, s := range r.named {
		if s.ID != "" {
			r.ownResource = true
			w.schema(s)
		}
	}
	r.named = append(r.named, below...)
}

// nullAnswer says whether a schema admits null. They are in order, so that of
// several that must all admit it the least is the answer, and of several of
// which one is enough the greatest.
type nullAnswer int

const (
	nullRefused nullAnswer = iota
	nullUnknown
	nullAdmitted
)

// nullReader answers whether a schema of an OAS 3.1 or later document admits
// null as it is written, each schema once.
type nullReader struct {
	doc     *parser.OAS3Document
	answers map[*parser.Schema]nullAnswer
	targets map[string][]*parser.Schema
	named   []*parser.Schema
	// ownResource is true for a document with an $id in it. A reference below one
	// starts from there and not from the document, so where any reference leads
	// is then not certain.
	ownResource bool
	left        map[*parser.Schema]struct{}
	// depth is how many schemas are being read, each for the one before it.
	depth int
}

// maxNullDepth is how deep a schema is read. What lies deeper counts as unknown,
// so that a long chain of references cannot use up the stack.
const maxNullDepth = 1000

func (r *nullReader) read(s *parser.Schema) nullAnswer {
	if s == nil {
		return nullAdmitted
	}
	if answer, known := r.answers[s]; known {
		return answer
	}
	if r.depth >= maxNullDepth {
		return nullUnknown
	}
	r.depth++
	defer func() { r.depth-- }()
	// What a schema that leads back to itself finds there.
	r.answers[s] = nullUnknown
	answer := r.work(s)
	r.answers[s] = answer
	return answer
}

func (r *nullReader) work(s *parser.Schema) nullAnswer {
	if accepts, written := s.IsBool(); written {
		if accepts {
			return nullAdmitted
		}
		return nullRefused
	}
	if refusesWhateverType(s, r.doc.OASVersion) {
		return nullRefused
	}
	switch schemautil.ReadNull(s, r.doc.OASVersion) {
	case schemautil.NullRefused:
		return nullRefused
	case schemautil.NullAdmitted:
		return nullAdmitted
	}
	answer := nullAdmitted
	if s.Ref != "" {
		if target := r.target(s.Ref); target != nil {
			answer = r.read(target)
		} else {
			answer = nullUnknown
		}
	}
	if s.DynamicRef != "" {
		answer = min(answer, nullUnknown)
	}
	for _, member := range s.AllOf {
		answer = min(answer, r.read(member))
	}
	if len(s.AnyOf) > 0 {
		best := nullRefused
		for _, member := range s.AnyOf {
			best = max(best, r.read(member))
		}
		answer = min(answer, best)
	}
	if len(s.OneOf) > 0 {
		answer = min(answer, r.oneOf(s.OneOf))
	}
	if s.Not != nil {
		answer = min(answer, nullAdmitted-r.read(s.Not))
	}
	if s.If != nil {
		then, otherwise := r.read(s.Then), r.read(s.Else)
		switch r.read(s.If) {
		case nullAdmitted:
			answer = min(answer, then)
		case nullRefused:
			answer = min(answer, otherwise)
		default:
			if then != otherwise {
				then = nullUnknown
			}
			answer = min(answer, then)
		}
	}
	return answer
}

// oneOf answers for a oneOf of members: it admits null where just one does.
func (r *nullReader) oneOf(members []*parser.Schema) nullAnswer {
	admitted, unknown := 0, 0
	for _, member := range members {
		switch r.read(member) {
		case nullAdmitted:
			admitted++
		case nullUnknown:
			unknown++
		}
	}
	switch {
	case admitted > 1 || admitted+unknown == 0:
		return nullRefused
	case unknown > 0:
		return nullUnknown
	}
	return nullAdmitted
}

// leaveUnlessAdmits leaves every schema that has a say in whether s admits null,
// unless s admits it already.
func (r *nullReader) leaveUnlessAdmits(s *parser.Schema) {
	if s == nil || r.read(s) == nullAdmitted {
		return
	}
	// A list and not a recursion, which a long chain of references would take
	// past the end of the stack.
	for next := []*parser.Schema{s}; len(next) > 0; {
		s := next[len(next)-1]
		next = next[:len(next)-1]
		if s == nil || refusesWhateverType(s, r.doc.OASVersion) {
			continue
		}
		if _, left := r.left[s]; left {
			continue
		}
		r.left[s] = struct{}{}
		for _, ref := range []string{s.Ref, s.DynamicRef} {
			if ref != "" {
				next = append(next, r.mayName(ref)...)
			}
		}
		next = append(next, s.AllOf...)
		next = append(next, s.AnyOf...)
		next = append(next, s.OneOf...)
		next = append(next, s.Then, s.Else)
	}
}

// mayName returns the schemas ref may lead to. Where that is no place in the
// document, or not for certain, they are also those with a name of their own, an
// $anchor, $dynamicAnchor or $id, all that stands below an $id, and the ones at
// the same place in this document, which the URL or file name in front of the "#"
// may be that of.
func (r *nullReader) mayName(ref string) []*parser.Schema {
	targets := r.targetsOf(ref)
	if len(targets) > 0 && !r.ownResource {
		return targets
	}
	may := append(r.named, targets...)
	r.named = nil // all of them are left now
	if at := strings.IndexByte(ref, '#'); at > 0 {
		may = append(may, r.targetsOf(ref[at:])...)
	}
	return may
}

// target returns the schema of the document that ref leads to, or nil where that
// is not certain.
func (r *nullReader) target(ref string) *parser.Schema {
	if r.ownResource {
		return nil
	}
	if targets := r.targetsOf(ref); len(targets) == 1 {
		return targets[0]
	}
	return nil
}

func (r *nullReader) targetsOf(ref string) []*parser.Schema {
	if known, ok := r.targets[ref]; ok {
		return known
	}
	targets := schemasAt(reflect.ValueOf(r.doc), ref)
	r.targets[ref] = targets
	return targets
}
