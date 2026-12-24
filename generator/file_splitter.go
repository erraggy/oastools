package generator

import (
	"slices"
	"sort"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
)

// FileSplitter analyzes OpenAPI documents and determines how to split generated
// code across multiple files for large APIs.
type FileSplitter struct {
	// MaxLinesPerFile is the number of lines a document's code may be estimated
	// at, 30 for each operation and 15 for each schema, before it is split.
	// Default: 2000, 0 = no limit
	MaxLinesPerFile int

	// MaxTypesPerFile is the number of schemas a document may have before it is
	// split.
	// Default: 200, 0 = no limit
	MaxTypesPerFile int

	// MaxOperationsPerFile is the number of operations a document may have before
	// it is split, and the most in a group made by operation ID.
	// Default: 100, 0 = no limit
	MaxOperationsPerFile int

	// SplitByTag enables splitting by operation tags.
	// Default: true
	SplitByTag bool

	// SplitByPathPrefix enables splitting by path prefix as a fallback.
	// Default: true
	SplitByPathPrefix bool
}

// NewFileSplitter creates a new FileSplitter with default settings.
//
// Deprecated: NewFileSplitter is not used by generator and will be removed in a future release.
func NewFileSplitter() *FileSplitter {
	return &FileSplitter{
		MaxLinesPerFile:      2000,
		MaxTypesPerFile:      200,
		MaxOperationsPerFile: 100,
		SplitByTag:           true,
		SplitByPathPrefix:    true,
	}
}

// SplitPlan represents the plan for splitting generated files.
type SplitPlan struct {
	// NeedsSplit is true if the document should be split into multiple files.
	NeedsSplit bool

	// Groups contains the file groups to generate.
	Groups []FileGroup

	// SharedTypes contains type names that are used across multiple groups
	// and should be placed in the main types.go file.
	SharedTypes []string

	// TotalOperations is the total number of operations in the document.
	TotalOperations int

	// TotalTypes is the total number of types/schemas in the document.
	TotalTypes int

	// EstimatedLines is the estimated total lines of generated code.
	EstimatedLines int

	// strategy says how the operations were split into Groups, as the end of the
	// sentence "Files were split ...".
	strategy string
}

// The strategies of a SplitPlan.
const (
	splitByTag        = "by tag"
	splitByPathPrefix = "by path prefix"
	splitIntoChunks   = "into chunks of operations ordered by operationId"
)

// FileGroup represents a group of operations and types that will be
// generated into a single file.
type FileGroup struct {
	// Name is the group name (e.g., "users", "mail"), different for each group.
	// Used for file naming: client_users.go, types_mail.go, etc.
	Name string

	// DisplayName is the human-readable name for documentation.
	DisplayName string

	// Operations contains the names of the operations in this group: those of
	// their Go methods, or in a plan that needs no split their operation IDs.
	Operations []string

	// Types contains the type names specific to this group.
	Types []string

	// IsShared is true if this group represents shared types (types.go).
	IsShared bool

	// EstimatedLines is the estimated lines of code for this group.
	EstimatedLines int

	// Tag is the original tag name (if grouped by tag).
	Tag string

	// PathPrefix is the path prefix (if grouped by path).
	//
	// Deprecated: PathPrefix is not used by generator and will be removed in a future release.
	PathPrefix string
}

// OperationInfo contains information about an operation for grouping purposes.
type OperationInfo struct {
	// OperationID is the unique operation identifier.
	OperationID string

	// Path is the URL path for the operation.
	Path string

	// Method is the HTTP method (GET, POST, etc.).
	Method string

	// Tags are the tags associated with this operation.
	Tags []string

	// ReferencedTypes contains the type names referenced by this operation.
	//
	// Deprecated: ReferencedTypes is not used by generator and will be removed in a future release.
	ReferencedTypes []string

	// EstimatedLines is the estimated lines of generated code.
	EstimatedLines int
}

// splitOperation is an operation to put into a group.
type splitOperation struct {
	OperationInfo

	// operation is the operation as the document holds it.
	operation *documentOperation
}

// TypeInfo contains information about a type/schema for grouping purposes.
//
// Deprecated: TypeInfo is not used by generator and will be removed in a future release.
type TypeInfo struct {
	// Name is the type name.
	Name string

	// ReferencedBy contains operation IDs that reference this type.
	ReferencedBy []string

	// References contains type names this type references.
	References []string

	// EstimatedLines is the estimated lines of generated code.
	EstimatedLines int
}

// AnalyzeOAS3 analyzes an OAS 3.x document and returns a split plan.
func (fs *FileSplitter) AnalyzeOAS3(doc *parser.OAS3Document) *SplitPlan {
	return fs.analyzeOAS3(doc, documentOperations(doc.Paths, oas3Version(doc.OASVersion), nil), nil)
}

// analyzeOAS3 is AnalyzeOAS3 for the document's operations. No group gets a name
// in reserved.
func (fs *FileSplitter) analyzeOAS3(doc *parser.OAS3Document, documentOps operationList, reserved map[string]bool) *SplitPlan {
	plan := &SplitPlan{
		Groups:      make([]FileGroup, 0),
		SharedTypes: make([]string, 0),
	}

	// Count operations
	operations := extractOperations(documentOps)
	plan.TotalOperations = len(operations)

	// Count types
	if doc.Components != nil && doc.Components.Schemas != nil {
		plan.TotalTypes = len(doc.Components.Schemas)
	}

	// Check if splitting is needed; if not, create single group and return
	if fs.finalizePlanIfNoSplit(plan, operations, func() []string { return fs.getSchemaNames(doc) }) {
		return plan
	}

	// Group operations and build file groups using shared helpers
	groups, strategy := fs.groupOperations(operations, reserved)
	plan.strategy = strategy
	typeUsage := fs.analyzeTypeUsage(doc, groups)
	fs.buildFileGroupsFromGroups(groups, typeUsage, plan)

	return plan
}

// AnalyzeOAS2 analyzes an OAS 2.0 document and returns a split plan.
func (fs *FileSplitter) AnalyzeOAS2(doc *parser.OAS2Document) *SplitPlan {
	return fs.analyzeOAS2(doc, documentOperations(doc.Paths, parser.OASVersion20, nil), nil)
}

// analyzeOAS2 is AnalyzeOAS2 for the document's operations. No group gets a name
// in reserved.
func (fs *FileSplitter) analyzeOAS2(doc *parser.OAS2Document, documentOps operationList, reserved map[string]bool) *SplitPlan {
	plan := &SplitPlan{
		Groups:      make([]FileGroup, 0),
		SharedTypes: make([]string, 0),
	}

	// Count operations
	operations := extractOperations(documentOps)
	plan.TotalOperations = len(operations)

	// Count types
	if doc.Definitions != nil {
		plan.TotalTypes = len(doc.Definitions)
	}

	// Check if splitting is needed; if not, create single group and return
	if fs.finalizePlanIfNoSplit(plan, operations, func() []string { return fs.getOAS2SchemaNames(doc) }) {
		return plan
	}

	// Group operations and build file groups using shared helpers
	groups, strategy := fs.groupOperations(operations, reserved)
	plan.strategy = strategy
	typeUsage := fs.analyzeOAS2TypeUsage(doc, groups)
	fs.buildFileGroupsFromGroups(groups, typeUsage, plan)

	return plan
}

// needsSplit determines if the document should be split based on thresholds.
func (fs *FileSplitter) needsSplit(operations, types, lines int) bool {
	if fs.MaxOperationsPerFile > 0 && operations > fs.MaxOperationsPerFile {
		return true
	}
	if fs.MaxTypesPerFile > 0 && types > fs.MaxTypesPerFile {
		return true
	}
	if fs.MaxLinesPerFile > 0 && lines > fs.MaxLinesPerFile {
		return true
	}
	return false
}

// finalizePlanIfNoSplit estimates lines, checks if splitting is needed, and creates
// a single group if not. Returns true if no split is needed (plan is complete).
// This is shared between OAS 2.0 and OAS 3.x analysis.
func (fs *FileSplitter) finalizePlanIfNoSplit(plan *SplitPlan, operations []*splitOperation, getSchemaNames func() []string) bool {
	// Estimate lines (rough heuristic: 30 lines per operation, 15 lines per type)
	plan.EstimatedLines = plan.TotalOperations*30 + plan.TotalTypes*15

	// Determine if splitting is needed
	plan.NeedsSplit = fs.needsSplit(plan.TotalOperations, plan.TotalTypes, plan.EstimatedLines)

	if !plan.NeedsSplit {
		// No splitting needed - create single group
		plan.Groups = []FileGroup{{
			Name:           "",
			DisplayName:    "All",
			Operations:     fs.getOperationIDs(operations),
			Types:          getSchemaNames(),
			IsShared:       false,
			EstimatedLines: plan.EstimatedLines,
		}}
		return true
	}
	return false
}

// groupOperations groups operations using the configured strategies (tag, path prefix,
// alphabetical) and names each group. The groups are ordered by name, and the
// strategy that made them is returned with them.
// This is shared between OAS 2.0 and OAS 3.x analysis.
func (fs *FileSplitter) groupOperations(operations []*splitOperation, reserved map[string]bool) ([]operationGroup, string) {
	var byName map[string][]*splitOperation
	strategy := splitByTag
	if fs.SplitByTag {
		byName = fs.groupByTag(operations)
	}

	// Fall back to path prefix if no tags or not enabled
	if len(byName) <= 1 && fs.SplitByPathPrefix {
		byName = fs.groupByPathPrefix(operations)
		strategy = splitByPathPrefix
	}

	var groups []operationGroup
	if len(byName) <= 1 {
		// If still only one group, fall back to alphabetical chunking
		groups = fs.groupAlphabetically(operations, fs.MaxOperationsPerFile)
		strategy = splitIntoChunks
	} else {
		groups = make([]operationGroup, 0, len(byName))
		for _, name := range maputil.SortedKeys(byName) {
			groups = append(groups, operationGroup{name: name, ops: byName[name]})
		}
	}

	names := make([]string, len(groups))
	for i := range groups {
		names[i] = fs.sanitizeGroupName(groups[i].name)
	}
	for i, name := range assignFileNames(names, reserved) {
		groups[i].fileName = name
	}
	return groups, strategy
}

// buildFileGroupsFromGroups builds file groups from grouped operations and type usage info.
// This is shared between OAS 2.0 and OAS 3.x analysis.
func (fs *FileSplitter) buildFileGroupsFromGroups(groups []operationGroup, typeUsage map[string]*typeUsageInfo, plan *SplitPlan) {
	displayed := make(map[string]bool, len(groups))
	for i, g := range groups {
		group := FileGroup{
			Name:        g.fileName,
			DisplayName: g.name,
			Operations:  make([]string, 0, len(g.ops)),
			Types:       make([]string, 0),
			Tag:         g.name,
		}
		if displayed[g.name] {
			group.DisplayName = g.fileName
		}
		displayed[group.DisplayName] = true

		for _, op := range g.ops {
			// Another operation has this one's method name, and the method.
			if op.operation.duplicate {
				continue
			}
			// Store the transformed Go method name to match code generator expectations
			group.Operations = append(group.Operations, op.operation.methodName)
		}

		// Add group-specific types
		for typeName, usage := range typeUsage {
			if len(usage.groups) == 1 && usage.groups[0] == i {
				group.Types = append(group.Types, typeName)
			}
		}
		sort.Strings(group.Types)

		group.EstimatedLines = len(group.Operations)*30 + len(group.Types)*15
		plan.Groups = append(plan.Groups, group)
	}

	// Collect shared types (used by multiple groups)
	for typeName, usage := range typeUsage {
		if len(usage.groups) > 1 || len(usage.groups) == 0 {
			plan.SharedTypes = append(plan.SharedTypes, typeName)
		}
	}
	sort.Strings(plan.SharedTypes)
}

// extractOperations returns the operations code is generated for, ordered by
// operation ID. Two with one ID keep the order of documentOperations.
func extractOperations(documentOps operationList) []*splitOperation {
	operations := make([]*splitOperation, 0, len(documentOps))
	for o := range documentOps.supported() {
		opID := o.op.OperationID
		if o.fromPath {
			opID = o.methodName
		}
		operations = append(operations, &splitOperation{
			OperationInfo: OperationInfo{
				OperationID:    opID,
				Path:           o.path,
				Method:         o.method,
				Tags:           o.op.Tags,
				EstimatedLines: 30,
			},
			operation: o,
		})
	}

	sort.SliceStable(operations, func(i, j int) bool {
		return operations[i].OperationID < operations[j].OperationID
	})

	return operations
}

// groupByTag groups operations by their first tag.
func (fs *FileSplitter) groupByTag(operations []*splitOperation) map[string][]*splitOperation {
	groups := make(map[string][]*splitOperation)

	for _, op := range operations {
		tag := defaultName
		if len(op.Tags) > 0 {
			tag = op.Tags[0]
		}

		groups[tag] = append(groups[tag], op)
	}

	return groups
}

// groupByPathPrefix groups operations by their first path segment.
func (fs *FileSplitter) groupByPathPrefix(operations []*splitOperation) map[string][]*splitOperation {
	groups := make(map[string][]*splitOperation)

	for _, op := range operations {
		prefix := fs.extractPathPrefix(op.Path)
		groups[prefix] = append(groups[prefix], op)
	}

	return groups
}

// extractPathPrefix extracts the first path segment for grouping.
func (fs *FileSplitter) extractPathPrefix(path string) string {
	// Remove leading slash
	path = strings.TrimPrefix(path, "/")

	// Get first segment
	parts := strings.SplitN(path, "/", 2)
	if len(parts) > 0 && parts[0] != "" {
		// Remove any path parameters
		segment := parts[0]
		if strings.HasPrefix(segment, "{") {
			return defaultName
		}
		return segment
	}

	return defaultName
}

// groupAlphabetically groups operations, already ordered by operation ID, into
// chunks of maxPerGroup. The chunks are ordered by name, and two with one name
// keep the order of their operations.
func (fs *FileSplitter) groupAlphabetically(operations []*splitOperation, maxPerGroup int) []operationGroup {
	if maxPerGroup <= 0 {
		maxPerGroup = 100
	}

	groups := make([]operationGroup, 0, len(operations)/maxPerGroup+1)
	for chunk := range slices.Chunk(operations, maxPerGroup) {
		groups = append(groups, operationGroup{name: fs.getGroupNameFromOps(chunk), ops: chunk})
	}
	slices.SortStableFunc(groups, func(a, b operationGroup) int {
		return strings.Compare(a.name, b.name)
	})

	return groups
}

// getGroupNameFromOps generates a group name from the first and last operation.
func (fs *FileSplitter) getGroupNameFromOps(ops []*splitOperation) string {
	if len(ops) == 0 {
		return "misc"
	}
	if len(ops) == 1 {
		return ops[0].OperationID
	}

	// Use first letter range (e.g., "a_m" for operations starting with a-m)
	first := strings.ToLower(firstCharacter(ops[0].OperationID))
	last := strings.ToLower(firstCharacter(ops[len(ops)-1].OperationID))

	if first == last {
		return first
	}
	return first + "_" + last
}

// typeUsageInfo tracks which groups use a type, by index.
type typeUsageInfo struct {
	groups []int
}

// operationTypeCollector is a callback for collecting type references from an operation.
type operationTypeCollector func(op *parser.Operation, usedTypes map[string]bool)

// collectGroupTypeUsage iterates over operation groups and tracks which types each group uses.
// This is shared between OAS 2.0 and OAS 3.x analysis.
func (fs *FileSplitter) collectGroupTypeUsage(groups []operationGroup, usage map[string]*typeUsageInfo, collector operationTypeCollector) {
	for i, group := range groups {
		usedTypes := make(map[string]bool)
		for _, op := range group.ops {
			collector(op.operation.op, usedTypes)
		}

		for typeName := range usedTypes {
			if info, ok := usage[typeName]; ok {
				info.groups = append(info.groups, i)
			}
		}
	}
}

// analyzeTypeUsage analyzes which groups use which types.
func (fs *FileSplitter) analyzeTypeUsage(doc *parser.OAS3Document, groups []operationGroup) map[string]*typeUsageInfo {
	usage := make(map[string]*typeUsageInfo)

	if doc.Components == nil || doc.Components.Schemas == nil {
		return usage
	}

	// Initialize all types
	for typeName := range doc.Components.Schemas {
		usage[typeName] = &typeUsageInfo{}
	}

	// Collect type usage per group using shared helper
	fs.collectGroupTypeUsage(groups, usage, fs.collectOAS3OperationTypes)

	return usage
}

// collectOAS3OperationTypes collects type references from an operation.
func (fs *FileSplitter) collectOAS3OperationTypes(op *parser.Operation, usedTypes map[string]bool) {
	// Request body
	if op.RequestBody != nil {
		if op.RequestBody.Content != nil {
			for _, mediaType := range op.RequestBody.Content {
				if mediaType != nil && mediaType.Schema != nil {
					fs.collectSchemaRefs(mediaType.Schema, usedTypes)
				}
			}
		}
	}

	// Responses
	if op.Responses != nil {
		// Check default response
		if op.Responses.Default != nil && op.Responses.Default.Content != nil {
			for _, mediaType := range op.Responses.Default.Content {
				if mediaType != nil && mediaType.Schema != nil {
					fs.collectSchemaRefs(mediaType.Schema, usedTypes)
				}
			}
		}
		// Check status code responses
		for _, resp := range op.Responses.Codes {
			if resp != nil && resp.Content != nil {
				for _, mediaType := range resp.Content {
					if mediaType != nil && mediaType.Schema != nil {
						fs.collectSchemaRefs(mediaType.Schema, usedTypes)
					}
				}
			}
		}
	}

	// Parameters
	for _, param := range op.Parameters {
		if param != nil && param.Schema != nil {
			fs.collectSchemaRefs(param.Schema, usedTypes)
		}
	}
}

// collectSchemaRefs collects schema references from a schema.
func (fs *FileSplitter) collectSchemaRefs(schema *parser.Schema, usedTypes map[string]bool) {
	if schema == nil {
		return
	}

	if schema.Ref != "" {
		typeName := fs.extractRefName(schema.Ref)
		if typeName != "" {
			usedTypes[typeName] = true
		}
	}

	// Array items
	for _, itemsSchema := range schemautil.SchemaOrBoolSchemas(schema.Items) {
		fs.collectSchemaRefs(itemsSchema, usedTypes)
	}

	// Object properties
	for _, prop := range schema.Properties {
		fs.collectSchemaRefs(prop, usedTypes)
	}

	// AllOf, OneOf, AnyOf
	for _, s := range schema.AllOf {
		fs.collectSchemaRefs(s, usedTypes)
	}
	for _, s := range schema.OneOf {
		fs.collectSchemaRefs(s, usedTypes)
	}
	for _, s := range schema.AnyOf {
		fs.collectSchemaRefs(s, usedTypes)
	}

	// AdditionalProperties
	for _, additionalSchema := range schemautil.SchemaOrBoolSchemas(schema.AdditionalProperties) {
		fs.collectSchemaRefs(additionalSchema, usedTypes)
	}
}

// extractRefName extracts the type name from a $ref string.
func (fs *FileSplitter) extractRefName(ref string) string {
	// Handle OAS 3.x refs: #/components/schemas/TypeName
	if name, ok := strings.CutPrefix(ref, "#/components/schemas/"); ok {
		return name
	}
	// Handle OAS 2.0 refs: #/definitions/TypeName
	if name, ok := strings.CutPrefix(ref, "#/definitions/"); ok {
		return name
	}
	return ""
}

// analyzeOAS2TypeUsage analyzes type usage for OAS 2.0 documents.
func (fs *FileSplitter) analyzeOAS2TypeUsage(doc *parser.OAS2Document, groups []operationGroup) map[string]*typeUsageInfo {
	usage := make(map[string]*typeUsageInfo)

	if doc.Definitions == nil {
		return usage
	}

	// Initialize all types
	for typeName := range doc.Definitions {
		usage[typeName] = &typeUsageInfo{}
	}

	// Collect type usage per group using shared helper
	fs.collectGroupTypeUsage(groups, usage, fs.collectOAS2OperationTypes)

	return usage
}

// collectOAS2OperationTypes collects type references from an OAS 2.0 operation.
func (fs *FileSplitter) collectOAS2OperationTypes(op *parser.Operation, usedTypes map[string]bool) {
	// Parameters (including body)
	for _, param := range op.Parameters {
		if param != nil {
			if param.Schema != nil {
				fs.collectSchemaRefs(param.Schema, usedTypes)
			}
		}
	}

	// Responses (OAS 2.0 uses Schema directly, not Content)
	if op.Responses != nil {
		// Check default response
		if op.Responses.Default != nil && op.Responses.Default.Schema != nil {
			fs.collectSchemaRefs(op.Responses.Default.Schema, usedTypes)
		}
		// Check status code responses
		for _, resp := range op.Responses.Codes {
			if resp != nil && resp.Schema != nil {
				fs.collectSchemaRefs(resp.Schema, usedTypes)
			}
		}
	}
}

// getOperationIDs extracts operation IDs from a list of operations.
func (fs *FileSplitter) getOperationIDs(operations []*splitOperation) []string {
	ids := make([]string, len(operations))
	for i, op := range operations {
		ids[i] = op.OperationID
	}
	return ids
}

// getSchemaNames extracts schema names from an OAS 3.x document.
func (fs *FileSplitter) getSchemaNames(doc *parser.OAS3Document) []string {
	if doc.Components == nil || doc.Components.Schemas == nil {
		return nil
	}

	names := maputil.SortedKeys(doc.Components.Schemas)
	return names
}

// getOAS2SchemaNames extracts schema names from an OAS 2.0 document.
func (fs *FileSplitter) getOAS2SchemaNames(doc *parser.OAS2Document) []string {
	if doc.Definitions == nil {
		return nil
	}

	names := maputil.SortedKeys(doc.Definitions)
	return names
}

// sanitizeGroupName converts a group name to a valid Go filename suffix.
func (fs *FileSplitter) sanitizeGroupName(name string) string {
	// Convert to lowercase snake_case
	name = strings.ToLower(name)

	// Replace spaces and hyphens with underscores
	name = strings.ReplaceAll(name, " ", "_")
	name = strings.ReplaceAll(name, "-", "_")

	// Remove any non-alphanumeric characters except underscores
	var result strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			result.WriteRune(r)
		}
	}

	name = result.String()

	// Collapse multiple underscores
	for strings.Contains(name, "__") {
		name = strings.ReplaceAll(name, "__", "_")
	}

	// Trim leading/trailing underscores
	name = strings.Trim(name, "_")

	if name == "" {
		return "misc"
	}

	return name
}

// GroupNameToTypeName converts a group name to a PascalCase type prefix.
//
// Deprecated: GroupNameToTypeName is not used by generator and will be removed in a future release.
func GroupNameToTypeName(name string) string {
	return toTypeName(name)
}
