package walker

import (
	"fmt"

	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
)

// DefaultMaxPathBytes is how much path text a collector keeps when its caller
// set no limit: 64 MiB.
const DefaultMaxPathBytes = 64 << 20

// CollectOption configures [CollectSchemas], [CollectOperations],
// [CollectParameters], [CollectResponses] and [CollectSecuritySchemes].
type CollectOption func(*collectConfig)

type collectConfig struct {
	maxPathBytes int
}

// WithMaxPathBytes sets how much text the JSONPath fields of the items a
// collector returns may hold together. A collector whose items pass it stops
// its walk and returns an [oaserrors.ResourceLimitError] and no items.
//
// Default: 0, which is [DefaultMaxPathBytes]. A negative number is no limit.
//
// The limit is there because the author of a document chooses how long a name
// is and how many items are under it, and the path of each item holds the name:
// without it a document of 115 KB made [CollectSchemas] keep 533 MB.
func WithMaxPathBytes(bytes int) CollectOption {
	return func(cfg *collectConfig) {
		cfg.maxPathBytes = bytes
	}
}

// pathBudget counts the path text a collector keeps against its limit.
type pathBudget struct {
	items string // what is collected, for the error
	limit int64  // zero is no limit
	held  int64
	count int
	over  bool
}

func newPathBudget(items string, opts []CollectOption) *pathBudget {
	var cfg collectConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	budget := &pathBudget{items: items}
	switch {
	case cfg.maxPathBytes == 0:
		budget.limit = DefaultMaxPathBytes
	case cfg.maxPathBytes > 0:
		budget.limit = int64(cfg.maxPathBytes)
	}
	return budget
}

// keep counts the path of one more item and writes its text, or reports that
// the item may not be kept. The path is measured before it is written, so one
// longer than the limit costs nothing. After the first no, the walk is to stop.
func (b *pathBudget) keep(wc *WalkContext) (path string, ok bool) {
	place := wc.Path()
	b.held += place.size()
	if b.limit > 0 && b.held > b.limit {
		b.over = true
		return "", false
	}
	b.count++
	return place.String(), true
}

// err is the refusal of a collector whose paths passed the limit, or nil.
func (b *pathBudget) err() error {
	if !b.over {
		return nil
	}
	return fmt.Errorf("walker: collecting %s: %w", b.items, &oaserrors.ResourceLimitError{
		ResourceType: "collected_path_bytes",
		Limit:        b.limit,
		Actual:       b.held,
		Message: fmt.Sprintf("the paths of the first %d %s hold more text than the limit;"+
			" raise it with WithMaxPathBytes, or use a handler with WithLazyPaths, which keeps no text", b.count+1, b.items),
	})
}

// SchemaInfo contains information about a collected schema.
type SchemaInfo struct {
	// Schema is the collected schema.
	Schema *parser.Schema

	// Name is the component name for component schemas.
	// Empty for inline schemas.
	Name string

	// JSONPath is the full JSON path to the schema.
	JSONPath string

	// IsComponent is true when the schema is defined in components/definitions.
	IsComponent bool
}

// SchemaCollector holds schemas collected during a walk.
type SchemaCollector struct {
	// All contains all schemas in traversal order.
	All []*SchemaInfo

	// Components contains only component schemas.
	Components []*SchemaInfo

	// Inline contains only inline schemas (not in components).
	Inline []*SchemaInfo

	// ByPath provides lookup by JSON path.
	ByPath map[string]*SchemaInfo

	// ByName provides lookup by name for schemas in the components section.
	// For top-level component schemas, this is the schema name (e.g., "Pet").
	// For nested property schemas within components, this is the property name.
	// Note: If multiple schemas have the same name, only the last one is stored.
	ByName map[string]*SchemaInfo
}

// CollectSchemas walks the document and collects all schemas.
// It returns a SchemaCollector containing all schemas organized by various criteria.
//
// The text of every schema's path is kept, so one very long name above many
// schemas costs its length for each of them. Once the paths hold more than
// [DefaultMaxPathBytes], or what [WithMaxPathBytes] set, the walk stops and an
// [oaserrors.ResourceLimitError] is returned with no schemas. A handler with
// [WithLazyPaths] and [WalkContext.Path] keeps the places without the text.
func CollectSchemas(result *parser.ParseResult, opts ...CollectOption) (*SchemaCollector, error) {
	collector := &SchemaCollector{
		All:        make([]*SchemaInfo, 0),
		Components: make([]*SchemaInfo, 0),
		Inline:     make([]*SchemaInfo, 0),
		ByPath:     make(map[string]*SchemaInfo),
		ByName:     make(map[string]*SchemaInfo),
	}

	budget := newPathBudget("schemas", opts)
	err := Walk(result, WithLazyPaths(),
		WithSchemaHandler(func(wc *WalkContext, schema *parser.Schema) Action {
			path, ok := budget.keep(wc)
			if !ok {
				return Stop
			}
			info := &SchemaInfo{
				Schema:      schema,
				Name:        wc.Name,
				JSONPath:    path,
				IsComponent: wc.IsComponent,
			}

			collector.All = append(collector.All, info)
			collector.ByPath[path] = info

			if wc.IsComponent {
				collector.Components = append(collector.Components, info)
				if wc.Name != "" {
					collector.ByName[wc.Name] = info
				}
			} else {
				collector.Inline = append(collector.Inline, info)
			}

			return Continue
		}),
	)

	if err == nil {
		err = budget.err()
	}
	if err != nil {
		return nil, err
	}

	return collector, nil
}

// OperationInfo contains information about a collected operation.
type OperationInfo struct {
	// Operation is the collected operation.
	Operation *parser.Operation

	// PathTemplate is the URL path template (e.g., "/pets/{petId}").
	PathTemplate string

	// Method is the HTTP method (e.g., "get", "post").
	Method string

	// JSONPath is the full JSON path to the operation.
	JSONPath string
}

// OperationCollector holds operations collected during a walk.
type OperationCollector struct {
	// All contains all operations in traversal order.
	All []*OperationInfo

	// ByPath groups operations by path template.
	ByPath map[string][]*OperationInfo

	// ByMethod groups operations by HTTP method.
	ByMethod map[string][]*OperationInfo

	// ByTag groups operations by tag name.
	// Operations with multiple tags appear in multiple groups.
	// Operations without tags are not included in this map.
	ByTag map[string][]*OperationInfo
}

// CollectOperations walks the document and collects all operations.
// It returns an OperationCollector containing all operations organized by various criteria.
//
// It returns an [oaserrors.ResourceLimitError] and nothing else once the paths
// it keeps hold more text than [WithMaxPathBytes] allows.
func CollectOperations(result *parser.ParseResult, opts ...CollectOption) (*OperationCollector, error) {
	collector := &OperationCollector{
		All:      make([]*OperationInfo, 0),
		ByPath:   make(map[string][]*OperationInfo),
		ByMethod: make(map[string][]*OperationInfo),
		ByTag:    make(map[string][]*OperationInfo),
	}

	budget := newPathBudget("operations", opts)
	err := Walk(result, WithLazyPaths(),
		WithOperationHandler(func(wc *WalkContext, op *parser.Operation) Action {
			path, ok := budget.keep(wc)
			if !ok {
				return Stop
			}
			info := &OperationInfo{
				Operation:    op,
				PathTemplate: wc.PathTemplate,
				Method:       wc.Method,
				JSONPath:     path,
			}

			collector.All = append(collector.All, info)
			collector.ByPath[wc.PathTemplate] = append(collector.ByPath[wc.PathTemplate], info)
			collector.ByMethod[wc.Method] = append(collector.ByMethod[wc.Method], info)

			for _, tag := range op.Tags {
				collector.ByTag[tag] = append(collector.ByTag[tag], info)
			}

			return Continue
		}),
	)

	if err == nil {
		err = budget.err()
	}
	if err != nil {
		return nil, err
	}

	return collector, nil
}

// ParameterInfo contains information about a collected parameter.
type ParameterInfo struct {
	// Parameter is the collected parameter.
	Parameter *parser.Parameter

	// Name is the parameter name.
	Name string

	// In is the parameter location: query, header, path, cookie.
	In string

	// JSONPath is the full JSON path to the parameter.
	JSONPath string

	// PathTemplate is the owning path template.
	PathTemplate string

	// Method is the owning operation method (empty if path-level).
	Method string

	// IsComponent is true when the parameter is defined in components/definitions.
	IsComponent bool
}

// ParameterCollector holds parameters collected during a walk.
type ParameterCollector struct {
	// All contains all parameters in traversal order.
	All []*ParameterInfo

	// ByName groups parameters by name.
	ByName map[string][]*ParameterInfo

	// ByLocation groups parameters by location: "query", "header", "path", "cookie".
	ByLocation map[string][]*ParameterInfo

	// ByPath groups parameters by path template.
	ByPath map[string][]*ParameterInfo
}

// CollectParameters walks the document and collects all parameters.
// It returns a ParameterCollector containing all parameters organized by various criteria.
//
// It returns an [oaserrors.ResourceLimitError] and nothing else once the paths
// it keeps hold more text than [WithMaxPathBytes] allows.
func CollectParameters(result *parser.ParseResult, opts ...CollectOption) (*ParameterCollector, error) {
	collector := &ParameterCollector{
		All:        make([]*ParameterInfo, 0),
		ByName:     make(map[string][]*ParameterInfo),
		ByLocation: make(map[string][]*ParameterInfo),
		ByPath:     make(map[string][]*ParameterInfo),
	}

	budget := newPathBudget("parameters", opts)
	err := Walk(result, WithLazyPaths(),
		WithParameterHandler(func(wc *WalkContext, param *parser.Parameter) Action {
			path, ok := budget.keep(wc)
			if !ok {
				return Stop
			}
			info := &ParameterInfo{
				Parameter:    param,
				Name:         param.Name,
				In:           param.In,
				JSONPath:     path,
				PathTemplate: wc.PathTemplate,
				Method:       wc.Method,
				IsComponent:  wc.IsComponent,
			}

			collector.All = append(collector.All, info)
			collector.ByName[param.Name] = append(collector.ByName[param.Name], info)
			collector.ByLocation[param.In] = append(collector.ByLocation[param.In], info)
			if wc.PathTemplate != "" {
				collector.ByPath[wc.PathTemplate] = append(collector.ByPath[wc.PathTemplate], info)
			}

			return Continue
		}),
	)

	if err == nil {
		err = budget.err()
	}
	if err != nil {
		return nil, err
	}

	return collector, nil
}

// ResponseInfo contains information about a collected response.
type ResponseInfo struct {
	// Response is the collected response.
	Response *parser.Response

	// StatusCode is the HTTP status code (e.g., "200", "404", "default").
	StatusCode string

	// JSONPath is the full JSON path to the response.
	JSONPath string

	// PathTemplate is the owning path template.
	PathTemplate string

	// Method is the owning operation method.
	Method string

	// IsComponent is true when the response is defined in components/responses.
	IsComponent bool
}

// ResponseCollector holds responses collected during a walk.
type ResponseCollector struct {
	// All contains all responses in traversal order.
	All []*ResponseInfo

	// ByStatusCode groups responses by HTTP status code.
	ByStatusCode map[string][]*ResponseInfo

	// ByPath groups responses by path template.
	ByPath map[string][]*ResponseInfo
}

// CollectResponses walks the document and collects all responses.
// It returns a ResponseCollector containing all responses organized by various criteria.
//
// It returns an [oaserrors.ResourceLimitError] and nothing else once the paths
// it keeps hold more text than [WithMaxPathBytes] allows.
func CollectResponses(result *parser.ParseResult, opts ...CollectOption) (*ResponseCollector, error) {
	collector := &ResponseCollector{
		All:          make([]*ResponseInfo, 0),
		ByStatusCode: make(map[string][]*ResponseInfo),
		ByPath:       make(map[string][]*ResponseInfo),
	}

	budget := newPathBudget("responses", opts)
	err := Walk(result, WithLazyPaths(),
		WithResponseHandler(func(wc *WalkContext, resp *parser.Response) Action {
			path, ok := budget.keep(wc)
			if !ok {
				return Stop
			}
			info := &ResponseInfo{
				Response:     resp,
				StatusCode:   wc.StatusCode,
				JSONPath:     path,
				PathTemplate: wc.PathTemplate,
				Method:       wc.Method,
				IsComponent:  wc.IsComponent,
			}

			collector.All = append(collector.All, info)
			if wc.StatusCode != "" {
				collector.ByStatusCode[wc.StatusCode] = append(collector.ByStatusCode[wc.StatusCode], info)
			}
			if wc.PathTemplate != "" {
				collector.ByPath[wc.PathTemplate] = append(collector.ByPath[wc.PathTemplate], info)
			}

			return Continue
		}),
	)

	if err == nil {
		err = budget.err()
	}
	if err != nil {
		return nil, err
	}

	return collector, nil
}

// SecuritySchemeInfo contains information about a collected security scheme.
type SecuritySchemeInfo struct {
	// SecurityScheme is the collected security scheme.
	SecurityScheme *parser.SecurityScheme

	// Name is the security scheme name from the components map key.
	Name string

	// JSONPath is the full JSON path to the security scheme.
	JSONPath string
}

// SecuritySchemeCollector holds security schemes collected during a walk.
type SecuritySchemeCollector struct {
	// All contains all security schemes in traversal order.
	All []*SecuritySchemeInfo

	// ByName provides lookup by name.
	ByName map[string]*SecuritySchemeInfo
}

// CollectSecuritySchemes walks the document and collects all security schemes.
// It returns a SecuritySchemeCollector containing all security schemes organized by various criteria.
//
// It returns an [oaserrors.ResourceLimitError] and nothing else once the paths
// it keeps hold more text than [WithMaxPathBytes] allows.
func CollectSecuritySchemes(result *parser.ParseResult, opts ...CollectOption) (*SecuritySchemeCollector, error) {
	collector := &SecuritySchemeCollector{
		All:    make([]*SecuritySchemeInfo, 0),
		ByName: make(map[string]*SecuritySchemeInfo),
	}

	budget := newPathBudget("security schemes", opts)
	err := Walk(result, WithLazyPaths(),
		WithSecuritySchemeHandler(func(wc *WalkContext, scheme *parser.SecurityScheme) Action {
			path, ok := budget.keep(wc)
			if !ok {
				return Stop
			}
			info := &SecuritySchemeInfo{
				SecurityScheme: scheme,
				Name:           wc.Name,
				JSONPath:       path,
			}

			collector.All = append(collector.All, info)
			if wc.Name != "" {
				collector.ByName[wc.Name] = info
			}

			return Continue
		}),
	)

	if err == nil {
		err = budget.err()
	}
	if err != nil {
		return nil, err
	}

	return collector, nil
}
