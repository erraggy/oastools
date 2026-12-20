package overlay

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/erraggy/oastools/internal/fileutil"
	"github.com/erraggy/oastools/internal/yamlutil"
	"go.yaml.in/yaml/v4"
)

// ParseOverlay parses an overlay document from YAML or JSON bytes.
//
// The function automatically detects the format (JSON or YAML) and parses
// accordingly. Returns the parsed Overlay or an error if parsing fails.
//
// An object in an update has each key as the text the overlay wrote, as the
// parser reads an OpenAPI document, so an unquoted `404:` is the key "404" and
// `0x1F` is "0x1F". A `!!binary` key is the text it encodes. An update holding
// a null key is refused.
func ParseOverlay(data []byte) (*Overlay, error) {
	var o Overlay

	// YAML decoding handles both YAML and JSON
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, &ParseError{Cause: err}
	}
	// The keys are compared as the text they are read as, since two `!!binary`
	// keys spelled differently can encode one text.
	updateKeysAsText(&root)
	if err := yamlutil.UniqueKeys(&root); err != nil {
		return nil, &ParseError{Cause: err}
	}
	if err := root.Decode(&o); err != nil {
		return nil, &ParseError{Cause: err}
	}
	for i, action := range o.Actions {
		if !keysAreText(action.Update) {
			return nil, &ParseError{Cause: fmt.Errorf("actions[%d]: update holds an object with a key that is not text, such as a null key", i)}
		}
	}

	return &o, nil
}

// updateKeysAsText marks as a string each scalar key of each mapping under n,
// so that every object an update holds decodes as a map[string]any, including
// one that an alias inside the update names. A `!!binary` key becomes the text
// it encodes, which is what the YAML library reads it as, so in one of the
// overlay's own objects it still names a field, and is a repeat of a plain key
// of that name. A null key is left as it is, and so is a `!!binary` key that is
// not base64, which the library refuses when it reads the key.
//
// A key written as an alias of a scalar becomes a scalar of its own first,
// whatever its tag. The library compares two alias keys by the anchor's name,
// and a name may be given to one scalar after another, so it would call keys of
// different text one key, and build an error for each pair of them.
func updateKeysAsText(n *yaml.Node) {
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := unaliased(n.Content[i])
			n.Content[i] = key
			if key.ShortTag() != "!!binary" {
				n.Content[i], _ = yamlutil.TextKey(key)
			} else if text, ok := binaryKeyText(key); ok {
				n.Content[i] = text
			}
		}
	}
	for _, c := range n.Content {
		updateKeysAsText(c)
	}
}

// unaliased returns key, or when key is an alias of a scalar a copy of that
// scalar, placed where key is written. An alias of a list or an object stays an
// alias: no such key is accepted, and a copy would be walked once for each key
// that names it, without end when it names the object that holds the key.
func unaliased(key *yaml.Node) *yaml.Node {
	if key.Kind != yaml.AliasNode || key.Alias.Kind != yaml.ScalarNode {
		return key
	}
	named := *key.Alias
	named.Line, named.Column = key.Line, key.Column
	if named.ShortTag() == "!!merge" {
		// The library merges only at a key written as `<<`, and reads an alias
		// of one as the text.
		named.Tag = "!!str"
	}
	return &named
}

// binaryKeyText returns a string key holding the text that key, a `!!binary`
// key, encodes.
func binaryKeyText(key *yaml.Node) (*yaml.Node, bool) {
	if key.Kind != yaml.ScalarNode {
		return nil, false
	}
	text, err := base64.StdEncoding.DecodeString(key.Value)
	if err != nil {
		return nil, false
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: string(text), Line: key.Line, Column: key.Column}, true
}

// keysAreText reports whether every object in v, at any depth, is a
// map[string]any, which is what a merge and the JSON form of a document take.
func keysAreText(v any) bool {
	switch v := v.(type) {
	case map[string]any:
		for _, member := range v {
			if !keysAreText(member) {
				return false
			}
		}
	case []any:
		for _, element := range v {
			if !keysAreText(element) {
				return false
			}
		}
	case map[any]any:
		return false
	}
	return true
}

// ParseOverlayFile parses an overlay document from a file path.
//
// The function reads the file and parses it as an overlay document. The path
// must name a regular file or a pipe holding at most 100 MiB.
// Supports both YAML (.yaml, .yml) and JSON (.json) files.
func ParseOverlayFile(path string) (*Overlay, error) {
	data, err := fileutil.Read(path, fileutil.DefaultMaxReadSize)
	if err != nil {
		return nil, &ParseError{Path: path, Cause: err}
	}

	o, err := ParseOverlay(data)
	if err != nil {
		var pe *ParseError
		if errors.As(err, &pe) {
			pe.Path = path
			return nil, pe
		}
		return nil, &ParseError{Path: path, Cause: err}
	}

	return o, nil
}

// IsOverlayDocument checks if the given bytes appear to be an overlay document.
//
// This is a heuristic check that looks for the "overlay" version field.
// Returns true if the document looks like an overlay, false otherwise.
func IsOverlayDocument(data []byte) bool {
	// Quick check for the overlay version field
	// This handles both YAML and JSON formats
	return bytes.Contains(data, []byte("overlay:")) ||
		bytes.Contains(data, []byte(`"overlay":`))
}

// MarshalOverlay serializes an overlay to YAML bytes.
func MarshalOverlay(o *Overlay) ([]byte, error) {
	data, err := yaml.Marshal(o)
	if err != nil {
		return nil, fmt.Errorf("overlay: failed to marshal: %w", err)
	}
	return data, nil
}
