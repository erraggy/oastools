package walker

// nodeSet is a set of the things a handler can be called for. The walker uses
// it to leave out a part of the document in which no registered handler could
// be called.
type nodeSet uint16

const (
	kindPath nodeSet = 1 << iota
	kindPathItem
	kindOperation
	kindParameter
	kindRequestBody
	kindResponse
	kindHeader
	kindMediaType
	kindSchema
	kindLink
	kindCallback
	kindExample
	kindExternalDocs
	kindSecurityScheme
	kindRef
)

// Each reach set holds everything a handler can be called for while walking
// one object of that kind, the object itself included. A walker that gains a
// child position must add the child's reach set to its parent's here.
const (
	reachSchema         = kindSchema | kindRef
	reachExample        = kindExample | kindRef
	reachLink           = kindLink | kindRef
	reachSecurityScheme = kindSecurityScheme | kindRef
	// Media types and headers contain one another, through content and through
	// an encoding's headers, so they share one set.
	reachMediaType   = kindMediaType | kindHeader | reachSchema | reachExample
	reachHeader      = reachMediaType
	reachParameter   = kindParameter | kindRef | reachSchema | reachMediaType | reachExample
	reachRequestBody = kindRequestBody | kindRef | reachMediaType
	// An OAS 2.0 response holds a schema directly; a 3.x one through its content.
	reachResponse = kindResponse | kindRef | reachHeader | reachMediaType | reachSchema | reachLink
	// Path items, operations and callbacks contain one another, so they share
	// one set.
	reachPathItem = kindPathItem | kindOperation | kindCallback | kindExternalDocs | kindRef |
		reachParameter | reachRequestBody | reachResponse
)

// listening returns what the registered handlers can be called for. Handlers
// for the document root, info, servers and tags are left out, as nothing is
// pruned above them.
func (w *Walker) listening() nodeSet {
	var set nodeSet
	add := func(registered bool, kind nodeSet) {
		if registered {
			set |= kind
		}
	}
	add(w.onPath != nil, kindPath)
	add(w.onPathItem != nil || w.onPathItemPost != nil, kindPathItem)
	add(w.onOperation != nil || w.onOperationPost != nil, kindOperation)
	add(w.onParameter != nil, kindParameter)
	add(w.onRequestBody != nil || w.onRequestBodyPost != nil, kindRequestBody)
	add(w.onResponse != nil || w.onResponsePost != nil, kindResponse)
	add(w.onHeader != nil, kindHeader)
	add(w.onMediaType != nil, kindMediaType)
	add(w.onSchema != nil || w.onSchemaPost != nil || w.onSchemaSkipped != nil, kindSchema)
	add(w.onLink != nil, kindLink)
	add(w.onCallback != nil || w.onCallbackPost != nil, kindCallback)
	add(w.onExample != nil, kindExample)
	add(w.onExternalDocs != nil, kindExternalDocs)
	add(w.onSecurityScheme != nil, kindSecurityScheme)
	add(w.onRef != nil, kindRef)
	return set
}

// reaches reports whether a handler could be called inside something with the
// given reach set.
func (w *Walker) reaches(set nodeSet) bool {
	return w.want&set != 0
}
