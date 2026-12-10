package parser

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

// info.version is the one field read from a number or boolean written without
// quotes. It names the API's own version for people and tools to show, and
// nothing in a specification acts on it, so refusing the document over
// `version: 1.0` would cost more than it protects. The text written is kept
// (`1.10` stays "1.10") and a warning says to quote it.

const infoKey = "info"

// readInfoVersionAsText replaces an unquoted info.version in data with the text
// the document wrote, and returns the warning for it. root is the document's
// yaml.Node for YAML; raw is the document's bytes for JSON. It changes nothing,
// and reports false, for a string, a date (read as text elsewhere), a null or a
// value that is no scalar.
func readInfoVersionAsText(data map[string]any, root *yaml.Node, raw []byte) (string, bool) {
	info, ok := data[infoKey].(map[string]any)
	if !ok {
		return "", false
	}
	value := info[jsonKeyVersion]
	switch value.(type) {
	case nil, string, time.Time, map[string]any, []any:
		return "", false
	}
	var text string
	if root != nil {
		node := scalarAt(root, infoKey, jsonKeyVersion)
		if node == nil {
			return "", false
		}
		text = node.Value
	} else if text = jsonTextAt(raw, infoKey, jsonKeyVersion); text == "" {
		return "", false
	}
	info[jsonKeyVersion] = text
	return fmt.Sprintf("parser: info.version is a %s, read as the string %q; quote it", describeValue(value), text), true
}

// quoteJSONScalars returns raw with each number or boolean under outer and inner
// written as a string of its own text, or nil when there is none to quote.
func quoteJSONScalars(raw []byte, outer, inner string) []byte {
	type span struct{ from, to int }
	var spans []span
	dec := json.NewDecoder(bytes.NewReader(raw))
	// members calls each for every key of the object next in dec, which then has
	// to consume that key's value.
	members := func(each func(key string) bool) bool {
		if open, err := dec.Token(); err != nil || open != json.Delim('{') {
			return false
		}
		for dec.More() {
			token, err := dec.Token()
			key, ok := token.(string)
			if err != nil || !ok || !each(key) {
				return false
			}
		}
		_, err := dec.Token()
		return err == nil
	}
	var skipped json.RawMessage
	read := members(func(key string) bool {
		if key != outer {
			return dec.Decode(&skipped) == nil
		}
		return members(func(key string) bool {
			if dec.Decode(&skipped) != nil {
				return false
			}
			if key == inner && len(skipped) > 0 && strings.IndexByte("-0123456789tf", skipped[0]) >= 0 {
				to := int(dec.InputOffset())
				spans = append(spans, span{to - len(skipped), to})
			}
			return true
		})
	})
	if !read || len(spans) == 0 {
		return nil
	}
	out := make([]byte, 0, len(raw)+2*len(spans))
	last := 0
	for _, s := range spans {
		out = append(out, raw[last:s.from]...)
		out = append(out, '"')
		out = append(out, raw[s.from:s.to]...)
		out = append(out, '"')
		last = s.to
	}
	return append(out, raw[last:]...)
}

// jsonTextAt returns the text of the scalar under outer and inner in a JSON
// object, or "".
func jsonTextAt(raw []byte, outer, inner string) string {
	var top, held map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil || json.Unmarshal(top[outer], &held) != nil {
		return ""
	}
	return strings.TrimSpace(string(held[inner]))
}

// keyText is the text of a mapping key. A key written as an alias is the scalar it
// names, where the node's own Value is the anchor's name.
func keyText(key *yaml.Node) string {
	if key.Kind == yaml.AliasNode && key.Alias != nil {
		return key.Alias.Value
	}
	return key.Value
}

// scalarAt returns the scalar node found by following keys from n, through
// aliases and `<<` merges, or nil. A key written in a mapping wins over a merged
// one, and an earlier merged mapping over a later.
func scalarAt(n *yaml.Node, keys ...string) *yaml.Node {
	for n != nil && (n.Kind == yaml.AliasNode || n.Kind == yaml.DocumentNode) {
		if n.Kind == yaml.AliasNode {
			n = n.Alias
		} else if len(n.Content) > 0 {
			n = n.Content[0]
		} else {
			return nil
		}
	}
	if n == nil {
		return nil
	}
	if len(keys) == 0 {
		if n.Kind == yaml.ScalarNode {
			return n
		}
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return nil
	}
	want, rest := keys[0], keys[1:]
	var merged []*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]
		if key.ShortTag() == "!!merge" {
			if value.Kind == yaml.SequenceNode {
				merged = append(merged, value.Content...)
			} else {
				merged = append(merged, value)
			}
			continue
		}
		if keyText(key) == want {
			return scalarAt(value, rest...)
		}
	}
	for _, m := range merged {
		if found := scalarAt(m, keys...); found != nil {
			return found
		}
	}
	return nil
}
