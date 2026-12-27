package walker

import (
	"context"
	"sync"
)

// contextPool provides reusable WalkContext instances to reduce allocations.
var contextPool = sync.Pool{
	New: func() any { return &WalkContext{} },
}

// WalkContext provides contextual information about the current node being visited.
// It follows the http.Request pattern for context access.
//
// IMPORTANT: WalkContext instances are reused via sync.Pool. Handlers must not
// retain references to WalkContext after returning from the handler function.
// If you need to preserve context information, copy the relevant fields to your
// own data structures before the handler returns.
type WalkContext struct {
	// JSONPath is the full JSON path to the current node.
	// Always populated, unless the walk uses [WithLazyPaths].
	// Example: "$.paths['/pets'].get.responses['200']"
	JSONPath string

	// PathTemplate is the URL path template when walking within $.paths scope.
	// Empty when not in paths scope. Example: "/pets/{petId}"
	PathTemplate string

	// Method is the HTTP method when walking within an operation scope.
	// Empty when not in operation scope. Example: "get", "post"
	Method string

	// StatusCode is the HTTP status code when walking within a response scope.
	// Empty when not in response scope. Example: "200", "default"
	StatusCode string

	// Name is the map key for named items like headers, schemas, examples, etc.
	// Empty for array items or root-level objects. Example: "Pet", "X-Rate-Limit"
	Name string

	// IsComponent is true when the current node is within the components section
	// (OAS 3.x) or definitions/parameters/responses at document root (OAS 2.x).
	IsComponent bool

	// CurrentRef is populated when the current node has a $ref.
	// Only available when WithRefTracking() is enabled.
	CurrentRef *RefInfo

	// Parent provides access to the parent node, or nil at root.
	// Only populated when WithParentTracking() option is used.
	// Use helper methods like ParentSchema(), ParentOperation(), etc.
	Parent *ParentInfo

	ctx context.Context

	// Where the node is, in a walk with lazy paths. Not a Path, which would
	// make a WalkContext impossible to compare.
	node *pathNode
}

// Path returns where the current node is. Its text is what JSONPath holds, or
// would hold in a walk with [WithLazyPaths]. In such a walk a Path costs little
// to keep for many nodes; in any other it holds the text JSONPath holds.
//
// The Path may be kept. A copy of the WalkContext gives the Path of the same
// node for as long as the copy is kept, and several goroutines may ask one
// context at once.
func (wc *WalkContext) Path() Path {
	return pathOf(wc.node, wc.JSONPath)
}

// Context returns the context.Context for cancellation and deadline propagation.
// Returns context.Background() if no context was set.
func (wc *WalkContext) Context() context.Context {
	if wc.ctx == nil {
		return context.Background()
	}
	return wc.ctx
}

// WithContext returns a shallow copy of WalkContext with the new context.
func (wc *WalkContext) WithContext(ctx context.Context) *WalkContext {
	wc2 := *wc
	wc2.ctx = ctx
	return &wc2
}

// InPathsScope returns true if currently walking within $.paths.
func (wc *WalkContext) InPathsScope() bool {
	return wc.PathTemplate != ""
}

// InOperationScope returns true if currently walking within an operation.
func (wc *WalkContext) InOperationScope() bool {
	return wc.Method != ""
}

// InResponseScope returns true if currently walking within a response.
func (wc *WalkContext) InResponseScope() bool {
	return wc.StatusCode != ""
}

// walkState tracks context as we descend through the document.
// This is internal to the walker and used to build WalkContext instances.
type walkState struct {
	pathTemplate string
	method       string
	statusCode   string
	name         string
	isComponent  bool
	ctx          context.Context

	// Parent tracking state (only used when trackParent is enabled)
	// Uses a pointer to slice to ensure all cloned states share the same stack.
	walker      *Walker
	parentStack *[]*ParentInfo
}

// buildContext creates a WalkContext from the current walk state.
// The returned WalkContext is obtained from a sync.Pool and must be
// released with releaseContext after use.
func (s *walkState) buildContext(at pathID) *WalkContext {
	wc := contextPool.Get().(*WalkContext)
	if s.walker.lazyPaths {
		wc.node = s.walker.paths.node(at)
	} else {
		wc.JSONPath = s.walker.paths.text(at)
	}
	wc.PathTemplate = s.pathTemplate
	wc.Method = s.method
	wc.StatusCode = s.statusCode
	wc.Name = s.name
	wc.IsComponent = s.isComponent
	wc.Parent = s.currentParent()
	wc.ctx = s.ctx
	return wc
}

// releaseContext returns a WalkContext to the pool for reuse.
// The WalkContext must not be used after this call.
func releaseContext(wc *WalkContext) {
	*wc = WalkContext{} // Clear all fields to prevent data leakage
	contextPool.Put(wc)
}

// pushParent adds a parent to the stack. No-op if parent tracking is disabled.
func (s *walkState) pushParent(node any, at pathID) {
	if s.walker == nil || !s.walker.trackParent || s.parentStack == nil {
		return
	}
	var parent *ParentInfo
	if len(*s.parentStack) > 0 {
		parent = (*s.parentStack)[len(*s.parentStack)-1]
	}
	info := &ParentInfo{Node: node, Parent: parent}
	if s.walker.lazyPaths {
		info.node = s.walker.paths.node(at)
	} else {
		info.JSONPath = s.walker.paths.text(at)
	}
	*s.parentStack = append(*s.parentStack, info)
}

// popParent removes the most recent parent from the stack. No-op if parent tracking is disabled.
func (s *walkState) popParent() {
	if s.walker == nil || !s.walker.trackParent || s.parentStack == nil || len(*s.parentStack) == 0 {
		return
	}
	*s.parentStack = (*s.parentStack)[:len(*s.parentStack)-1]
}

// currentParent returns the current parent, or nil if none.
func (s *walkState) currentParent() *ParentInfo {
	if s.parentStack == nil || len(*s.parentStack) == 0 {
		return nil
	}
	return (*s.parentStack)[len(*s.parentStack)-1]
}

// clone creates a copy of the walk state for child traversal.
// The parentStack is shared (not deep copied) since children push/pop on the same stack.
func (s *walkState) clone() *walkState {
	return &walkState{
		pathTemplate: s.pathTemplate,
		method:       s.method,
		statusCode:   s.statusCode,
		name:         s.name,
		isComponent:  s.isComponent,
		ctx:          s.ctx,
		walker:       s.walker,
		parentStack:  s.parentStack,
	}
}
