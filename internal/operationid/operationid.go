// Package operationid finds the operationIds that more than one operation of a
// document has.
package operationid

import "cmp"

// Operation is an operation as a document writes it. A resolved document holds
// copies of one operation, and two that are equal are such copies.
type Operation struct {
	// PathItem is the reference to the path item the operation is written in.
	PathItem string
	// Method is its key in the path item.
	Method string
	// ID is its operationId. It tells apart two copies that were given
	// different ids after the document was resolved.
	ID string
}

// Of returns the operation with the given ID that stands under method in the path
// item pathItem refers to, where resolvedFrom is its parser.Operation.ResolvedFrom.
func Of(pathItem, resolvedFrom, method, id string) Operation {
	return Operation{PathItem: cmp.Or(resolvedFrom, pathItem), Method: method, ID: id}
}

// Seen holds the operations met so far. S is how a caller says where one is. The
// zero value is ready to use.
type Seen[S any] struct {
	ids map[string]*sighting[S]
	// pathItems numbers the path items, and last is the one Add was given last.
	// A path item's name may be long and its operations many, so the name is
	// read once for all of them.
	pathItems map[string]int
	last      string
	lastAt    int
}

// sighting is what is known of one operationId.
type sighting[S any] struct {
	// first is the first operation that has it, met at site.
	first place
	site  S
	// duplicates holds the others.
	duplicates map[place]struct{}
}

type place struct {
	pathItem int
	method   string
}

// Add records op, met at site, and reports whether an earlier operation has its
// ID, and where the first one was met. A copy of an operation added before is
// not reported, so each operation is a duplicate at most once. An operation
// with no ID is ignored.
func (s *Seen[S]) Add(op Operation, site S) (first S, duplicate bool) {
	if op.ID == "" {
		return first, false
	}
	at := place{s.number(op.PathItem), op.Method}
	id, used := s.ids[op.ID]
	if !used {
		if s.ids == nil {
			s.ids = make(map[string]*sighting[S])
		}
		s.ids[op.ID] = &sighting[S]{first: at, site: site}
		return first, false
	}
	if id.first == at {
		return first, false
	}
	if _, reported := id.duplicates[at]; reported {
		return first, false
	}
	if id.duplicates == nil {
		id.duplicates = make(map[place]struct{})
	}
	id.duplicates[at] = struct{}{}
	return id.site, true
}

// number returns the number of the path item ref refers to.
func (s *Seen[S]) number(ref string) int {
	// The operations of a path item share the text of ref, so == does not read it.
	if s.pathItems != nil && ref == s.last {
		return s.lastAt
	}
	at, known := s.pathItems[ref]
	if !known {
		if s.pathItems == nil {
			s.pathItems = make(map[string]int)
		}
		at = len(s.pathItems)
		s.pathItems[ref] = at
	}
	s.last, s.lastAt = ref, at
	return at
}
