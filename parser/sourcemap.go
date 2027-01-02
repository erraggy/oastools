package parser

import (
	"fmt"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"go.yaml.in/yaml/v4"
)

// SourceLocation represents a position in a source document.
// Line and Column are 1-based (matching editor conventions).
// A zero Line value indicates the location is unknown.
type SourceLocation struct {
	// Line is the 1-based line number (0 if unknown)
	Line int
	// Column is the 1-based column number (0 if unknown)
	Column int
	// File is the source file path (empty for the main document)
	File string
}

// IsKnown returns true if this location has valid line information.
func (s SourceLocation) IsKnown() bool {
	return s.Line > 0
}

// String returns a human-readable location string.
// Format: "file:line:column" or "line:column" if no file, or "<unknown>" if not known.
func (s SourceLocation) String() string {
	if !s.IsKnown() {
		if s.File != "" {
			return s.File
		}
		return "<unknown>"
	}
	if s.File != "" {
		return fmt.Sprintf("%s:%d:%d", s.File, s.Line, s.Column)
	}
	return fmt.Sprintf("%d:%d", s.Line, s.Column)
}

// RefLocation tracks both where a $ref is defined and where it points.
// This enables precise error reporting for reference-related issues.
type RefLocation struct {
	// Origin is where the $ref is written in the source
	Origin SourceLocation
	// Target is where the referenced content is defined
	Target SourceLocation
	// TargetRef is the $ref string value (e.g., "#/components/schemas/Pet")
	TargetRef string
}

// SourceMap provides JSON path to source location mapping.
// It enables looking up the original source position for any element
// in a parsed OpenAPI document.
//
// The SourceMap is built during parsing when WithSourceMap(true) is used.
// It uses JSON path notation for keys (e.g., "$.paths./users.get.responses.200").
type SourceMap struct {
	// locations maps JSON paths to their source locations (value positions)
	locations map[string]SourceLocation
	// keyLocations maps JSON paths to their key positions (for map keys)
	// This is useful for "unknown field" errors that should point at the key
	keyLocations map[string]SourceLocation
	// refs tracks $ref locations: maps from the path containing the $ref
	// to information about both the ref origin and target
	refs map[string]RefLocation
}

// NewSourceMap creates an empty SourceMap.
func NewSourceMap() *SourceMap {
	return &SourceMap{
		locations:    make(map[string]SourceLocation),
		keyLocations: make(map[string]SourceLocation),
		refs:         make(map[string]RefLocation),
	}
}

// Get returns the source location for a JSON path.
// Returns a zero SourceLocation if the path is not found.
func (sm *SourceMap) Get(path string) SourceLocation {
	if sm == nil {
		return SourceLocation{}
	}
	return sm.locations[path]
}

// GetPath returns the source location of the node a dot-joined path names, the
// spelling the validator, fixer, converter, differ, joiner and generator report:
// "paths./pets.get.responses.200" and "components.schemas.Pet.properties.id".
// A leading "$." is accepted. A path already in the map's own notation
// ("$.paths['/v1.0/pets']") is found as written.
//
// A dot-joined path cannot say where one key ends: "/v1.0/pets" and "Dotted.Name"
// are each one key, and a response code such as "200" is spelled in brackets by
// the map. GetPath reads each segment against the keys the map holds, shorter
// keys first, and goes back to a longer one when a shorter key leads nowhere. A
// key "a.b" beside a key "b" under "a" is therefore read as the nested "b", the
// spelling the map holds verbatim. Returns a zero SourceLocation when no node
// answers to the path.
func (sm *SourceMap) GetPath(path string) SourceLocation {
	if sm == nil {
		return SourceLocation{}
	}
	if strings.HasPrefix(path, "$") {
		if loc, ok := sm.locations[path]; ok {
			return loc
		}
	}
	rest, prefixed := strings.CutPrefix(path, "$.")
	if !prefixed {
		rest = path
	}
	if rest == "" {
		return SourceLocation{}
	}
	if loc, ok := sm.locations["$."+rest]; ok {
		return loc
	}
	loc, _ := sm.resolve("$", rest, true)
	return loc
}

// resolve finds the node that rest names below the node at parent, trying each
// way of cutting the first key off rest, shortest first. A key may be followed by
// index groups ("security[0]"), which the map spells without a dot. more is false
// once the path has been read to its end, which is what tells an empty last key
// ("properties.") from a finished path.
func (sm *SourceMap) resolve(parent, rest string, more bool) (SourceLocation, bool) {
	if !more {
		loc, ok := sm.locations[parent]
		return loc, ok
	}
	for i := 0; i <= len(rest); i++ {
		if i < len(rest) && rest[i] != '.' && rest[i] != '[' {
			continue
		}
		next, remainder, hasMore := i, "", false
		if i < len(rest) && rest[i] == '[' {
			next = indexGroupsEnd(rest, i)
			if next < len(rest) {
				// Text after the groups that is no new key means the bracket
				// belongs to this key, which a longer cut reads whole.
				if rest[next] != '.' {
					continue
				}
				remainder, hasMore = rest[next+1:], true
			}
		} else if i < len(rest) {
			remainder, hasMore = rest[i+1:], true
		}
		child := SourceMapChildPath(parent, rest[:i]) + rest[i:next]
		if _, ok := sm.locations[child]; !ok {
			continue
		}
		if loc, ok := sm.resolve(child, remainder, hasMore); ok {
			return loc, true
		}
	}
	return SourceLocation{}, false
}

// indexGroupsEnd returns the offset just past the run of "[digits]" groups that
// starts at s[start], or start when s[start:] does not begin with one.
func indexGroupsEnd(s string, start int) int {
	end := start
	for end < len(s) && s[end] == '[' {
		j := end + 1
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j == end+1 || j >= len(s) || s[j] != ']' {
			break
		}
		end = j + 1
	}
	return end
}

// GetKey returns the source location of a map key at the given path.
// This is useful for errors about the key itself (e.g., "unknown field").
// Returns a zero SourceLocation if the path is not found.
func (sm *SourceMap) GetKey(path string) SourceLocation {
	if sm == nil {
		return SourceLocation{}
	}
	return sm.keyLocations[path]
}

// GetRef returns the reference location information for a path containing a $ref.
// Returns a zero RefLocation if no $ref exists at the path.
func (sm *SourceMap) GetRef(path string) RefLocation {
	if sm == nil {
		return RefLocation{}
	}
	return sm.refs[path]
}

// Has returns true if the path exists in the source map.
func (sm *SourceMap) Has(path string) bool {
	if sm == nil {
		return false
	}
	_, ok := sm.locations[path]
	return ok
}

// Len returns the number of paths in the source map.
func (sm *SourceMap) Len() int {
	if sm == nil {
		return 0
	}
	return len(sm.locations)
}

// Paths returns all JSON paths in the source map, sorted alphabetically.
// Returns nil if the receiver is nil.
func (sm *SourceMap) Paths() []string {
	if sm == nil {
		return nil
	}
	paths := maputil.SortedKeys(sm.locations)
	return paths
}

// Copy creates a deep copy of the SourceMap.
// Returns nil if the receiver is nil.
func (sm *SourceMap) Copy() *SourceMap {
	if sm == nil {
		return nil
	}
	result := NewSourceMap()
	for path, loc := range sm.locations {
		result.locations[path] = loc
	}
	for path, loc := range sm.keyLocations {
		result.keyLocations[path] = loc
	}
	for path, ref := range sm.refs {
		result.refs[path] = ref
	}
	return result
}

// set adds a location to the source map.
func (sm *SourceMap) set(path string, loc SourceLocation) {
	if sm == nil {
		return
	}
	if sm.locations == nil {
		sm.locations = make(map[string]SourceLocation)
	}
	sm.locations[path] = loc
}

// setKey adds a key location to the source map.
func (sm *SourceMap) setKey(path string, loc SourceLocation) {
	if sm == nil {
		return
	}
	if sm.keyLocations == nil {
		sm.keyLocations = make(map[string]SourceLocation)
	}
	sm.keyLocations[path] = loc
}

// setRef adds a reference location to the source map.
func (sm *SourceMap) setRef(path string, ref RefLocation) {
	if sm == nil {
		return
	}
	if sm.refs == nil {
		sm.refs = make(map[string]RefLocation)
	}
	sm.refs[path] = ref
}

// Merge combines another SourceMap into this one.
// Locations from the other map overwrite existing locations with the same path.
// Does nothing if either receiver or other is nil.
func (sm *SourceMap) Merge(other *SourceMap) {
	if sm == nil || other == nil {
		return
	}
	if sm.locations == nil {
		sm.locations = make(map[string]SourceLocation)
	}
	if sm.keyLocations == nil {
		sm.keyLocations = make(map[string]SourceLocation)
	}
	if sm.refs == nil {
		sm.refs = make(map[string]RefLocation)
	}
	for path, loc := range other.locations {
		sm.locations[path] = loc
	}
	for path, loc := range other.keyLocations {
		sm.keyLocations[path] = loc
	}
	for path, ref := range other.refs {
		sm.refs[path] = ref
	}
}

// buildSourceMap walks a yaml.Node tree and builds a SourceMap
// correlating JSON paths to source locations.
func buildSourceMap(root *yaml.Node, sourcePath string) *SourceMap {
	sm := NewSourceMap()
	if root == nil {
		return sm
	}
	walkNode(root, "$", sm, sourcePath)
	return sm
}

// walkNode recursively walks a yaml.Node tree, recording source locations.
func walkNode(node *yaml.Node, path string, sm *SourceMap, file string) {
	if node == nil {
		return
	}

	// Record this node's location
	sm.set(path, SourceLocation{
		Line:   node.Line,
		Column: node.Column,
		File:   file,
	})

	switch node.Kind {
	case yaml.DocumentNode:
		// Document node wraps the root content
		if len(node.Content) > 0 {
			walkNode(node.Content[0], path, sm, file)
		}

	case yaml.MappingNode:
		// Content alternates: key, value, key, value...
		for i := 0; i < len(node.Content); i += 2 {
			if i+1 >= len(node.Content) {
				break
			}
			keyNode := node.Content[i]
			valNode := node.Content[i+1]

			key := keyNode.Value
			childPath := SourceMapChildPath(path, key)

			// Record key location (useful for "unknown field" errors)
			sm.setKey(childPath, SourceLocation{
				Line:   keyNode.Line,
				Column: keyNode.Column,
				File:   file,
			})

			// Track $ref specially
			if key == jsonKeyRef && valNode.Kind == yaml.ScalarNode {
				sm.setRef(path, RefLocation{
					Origin: SourceLocation{
						Line:   valNode.Line,
						Column: valNode.Column,
						File:   file,
					},
					TargetRef: valNode.Value,
					// Target will be populated during reference resolution
				})
			}

			walkNode(valNode, childPath, sm, file)
		}

	case yaml.SequenceNode:
		// Array elements
		for i, child := range node.Content {
			childPath := fmt.Sprintf("%s[%d]", path, i)
			walkNode(child, childPath, sm, file)
		}

	case yaml.ScalarNode, yaml.AliasNode:
		// Already recorded above, nothing more to do
	}
}

// SourceMapChildPath returns the path of the member key under the node at
// parent, both in the source map's own notation. A key that is empty, starts
// with an ASCII digit, or holds a dot, a square bracket, a single or double
// quote, a space, a tab, a newline or a carriage return is spelled in brackets
// with each single quote escaped by a backslash ("$.paths['/v1.0/pets']"), and
// any other is joined with a dot. Get and GetPath find a path spelled this way
// as written, so it names one key even where a dot-joined path could be read
// as several. parent is "$" for the document root.
func SourceMapChildPath(parent, key string) string {
	// Keys containing special characters need bracket notation
	if needsBracketNotation(key) {
		// Escape single quotes in the key
		escaped := strings.ReplaceAll(key, "'", "\\'")
		return fmt.Sprintf("%s['%s']", parent, escaped)
	}
	return parent + "." + key
}

// needsBracketNotation returns true if the key contains characters
// that require bracket notation in JSON paths.
func needsBracketNotation(key string) bool {
	// Keys starting with a digit, containing dots, brackets, quotes,
	// or whitespace need bracket notation
	if len(key) == 0 {
		return true
	}
	for i, r := range key {
		if i == 0 && r >= '0' && r <= '9' {
			return true
		}
		switch r {
		case '.', '[', ']', '\'', '"', ' ', '\t', '\n', '\r':
			return true
		}
	}
	return false
}

// updateSourceMapFilePath updates all file paths in a SourceMap to use the given path.
// This is used when parsing from readers or bytes where the source path is set after parsing.
func updateSourceMapFilePath(sm *SourceMap, newPath string) {
	if sm == nil {
		return
	}

	// Update locations
	for path, loc := range sm.locations {
		loc.File = newPath
		sm.locations[path] = loc
	}

	// Update key locations
	for path, loc := range sm.keyLocations {
		loc.File = newPath
		sm.keyLocations[path] = loc
	}

	// Update ref origins, and the targets found in this document
	for path, ref := range sm.refs {
		ref.Origin.File = newPath
		if ref.Target.IsKnown() {
			ref.Target.File = newPath
		}
		sm.refs[path] = ref
	}
}
