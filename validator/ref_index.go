package validator

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// refIndex answers whether a local $ref resolves in the document being
// validated.
//
// A reference is a JSON Pointer in a URI fragment (RFC 6901 section 6), so it may
// land on any member, not only a component. Almost every reference names a
// component spelled the way the document spells it, and those are answered from
// a set. Any other spelling (a percent-encoded name, an encoded separator, a
// pointer into a schema, a path or an inline parameter) is followed through the
// document as it is written, which is built the first time one is asked for, so
// a document whose references are all component names never pays for it.
type refIndex struct {
	// components holds the canonical reference of every component.
	components map[string]bool

	// inlineRefs holds the references to inline entries that are themselves
	// Reference Objects, which a parameter chain passes through.
	inlineRefs map[string]bool

	doc      any
	written  any
	hasWrite bool
	tried    bool
}

func newRefIndex(doc any, capacity int) *refIndex {
	return &refIndex{components: make(map[string]bool, capacity), doc: doc}
}

// resolves reports whether ref leads to a value in the document.
func (x *refIndex) resolves(ref string) bool {
	_, ok := x.lookup(ref)
	return ok
}

// lookup returns the value ref leads to. The value is nil for a component found
// through the set, which needs no walk and so has not been read.
func (x *refIndex) lookup(ref string) (target any, ok bool) {
	if x.components[ref] {
		return nil, true
	}
	if !pathutil.IsLocalPointerRef(ref) {
		return nil, false
	}
	root, built := x.root()
	if !built {
		// A document that cannot be written out cannot be walked, so a pointer
		// into it cannot be confirmed, and an unconfirmed pointer is not accepted.
		// A parsed document is always writable; this is a document built in Go
		// around a value neither encoder can carry.
		return nil, false
	}
	return pathutil.ResolvePointer(root, ref)
}

// root returns the document as a generic tree, the form a reader of the written
// file sees and the form the parser resolves against.
func (x *refIndex) root() (any, bool) {
	if x.tried {
		return x.written, x.hasWrite
	}
	x.tried = true
	tree, err := writtenTree(x.doc)
	if err != nil {
		return nil, false
	}
	x.written, x.hasWrite = tree, true
	return tree, true
}

// isParameter reports whether a value found by lookup is a Parameter Object:
// one that names itself and says where it goes, which neither a Schema nor a
// Response does.
func isParameter(target any) bool {
	obj, ok := target.(map[string]any)
	if !ok {
		return false
	}
	_, hasName := obj["name"].(string)
	_, hasIn := obj["in"].(string)
	return hasName && hasIn
}

// writtenTree encodes doc and decodes it again into maps and slices. JSON is the
// form a document is read back in; a value JSON cannot carry (a NaN in a number
// enum, which the validator warns about rather than refuses) is written by the
// YAML encoder instead, so such a document is still walked.
func writtenTree(doc any) (tree any, err error) {
	// The YAML encoder panics on a value it cannot represent (a channel or a
	// function held in an interface field), which JSON reports as an error.
	defer func() {
		if r := recover(); r != nil {
			tree, err = nil, fmt.Errorf("cannot encode document: %v", r)
		}
	}()
	data, err := json.Marshal(doc)
	if err == nil {
		err = json.Unmarshal(data, &tree)
		return tree, err
	}
	// A value that holds itself, as only one built in Go can. JSON ends on it with
	// an error, where the YAML encoder overflows its stack.
	if value, ok := errors.AsType[*json.UnsupportedValueError](err); ok && value.Value.Kind() != reflect.Float32 && value.Value.Kind() != reflect.Float64 {
		return nil, err
	}
	data, err = yaml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	err = yaml.Unmarshal(data, &tree)
	return tree, err
}

// withInlineParameters teaches r the inline Parameter Objects that references in
// params reach, wherever the document holds them. A resolver built from the
// reusable definitions alone cannot follow a pointer such as
// "#/paths/~1pets/parameters/0", and a check that reads the name and location of
// a parameter it cannot follow must stand down. Safe on a nil index.
func (x *refIndex) withInlineParameters(r paramutil.Resolver, params []*parser.Parameter) paramutil.Resolver {
	for _, param := range params {
		if param != nil && param.Ref != "" {
			r = x.addInlineParameter(r, param.Ref)
		}
	}
	return r
}

// resolveParameter follows param's $ref to the parameter it names, teaching the
// validator's resolver first the inline parameter a $ref into another
// operation lands on. The rules share the resolver, so each teaching it what
// it reads keeps every verdict independent of the order the paths are visited
// in.
func (v *Validator) resolveParameter(param *parser.Parameter) (*parser.Parameter, bool) {
	if param != nil && param.Ref != "" {
		v.paramResolver = v.refs.addInlineParameter(v.paramResolver, param.Ref)
	}
	return v.paramResolver.Resolve(param)
}

// addInlineParameter teaches r the Parameter Object ref lands on. A reusable
// definition is a component, answered from the set without a walk, so it adds
// nothing, unless it is itself a Reference Object, which is followed. An entry
// that is a Reference Object is recorded as the reference it is and followed
// too, so a chain reaches its parameter whatever it passes through; the
// resolver reports a cycle or a chain too long to follow.
func (x *refIndex) addInlineParameter(r paramutil.Resolver, ref string) paramutil.Resolver {
	if x == nil {
		return r
	}
	for range maxInlineHops {
		if known, ok := r[ref]; ok {
			if known == nil || known.Ref == "" {
				return r
			}
			ref = known.Ref
			continue
		}
		target, found := x.lookup(ref)
		obj, isObject := target.(map[string]any)
		if !found || !isObject {
			return r
		}
		if r == nil {
			r = make(paramutil.Resolver)
		}
		if next, isRef := obj["$ref"].(string); isRef && next != "" {
			r[ref] = &parser.Parameter{Ref: next}
			if x.inlineRefs == nil {
				x.inlineRefs = make(map[string]bool)
			}
			x.inlineRefs[ref] = true
			ref = next
			continue
		}
		if !isParameter(obj) {
			return r
		}
		name, _ := obj["name"].(string)
		in, _ := obj["in"].(string)
		required, _ := obj["required"].(bool)
		r[ref] = &parser.Parameter{Name: name, In: in, Required: required}
		return r
	}
	return r
}

// maxInlineHops bounds how many references addInlineParameter follows from one.
const maxInlineHops = 10

// namesNonParameter reports whether ref leads to a value that is not a
// parameter, and that no parameter definition answers for. A reference to a
// reusable definition is that definition's business, and so is a break further
// down its own chain. An inline entry that is only a Reference Object has no
// definition to carry it, so the chain is followed through such entries to its
// end. A cycle or a chain too long to follow is reported where the resolver finds
// it, and is not a non-parameter here.
func (x *refIndex) namesNonParameter(r paramutil.Resolver, ref string) bool {
	for hops := 0; hops < maxInlineHops && x.inlineRefs[ref]; hops++ {
		ref = r[ref].Ref
	}
	if r.Defines(ref) {
		return false
	}
	target, found := x.lookup(ref)
	return found && !isParameter(target)
}
