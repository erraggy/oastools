package yamlutil

import (
	"encoding/base64"

	"go.yaml.in/yaml/v4"
)

// binaryTag is the YAML tag of a scalar that holds bytes as base64.
const binaryTag = "!!binary"

// decodedTag marks a scalar whose base64 is decoded. The library reads a scalar
// of a tag it does not know as its text, and as a key it is not `!!str`, so an
// object holding it as a key is a map[any]any, as with a `!!binary` key.
const decodedTag = "!binary"

// ShareBinary replaces the text of each `!!binary` scalar under root by the bytes
// it encodes, so that every alias that leads to the scalar is read as that one
// string. The library decodes the base64 again each time it comes to the scalar,
// and each result is a copy of its own: 260 KB with 20,000 aliases of one scalar
// allocated 6 GB, and half of it stayed in the result.
//
// A string or an `any` receives what the library would have given it. A []byte no
// longer takes the value. A scalar that is not base64 is left as it is, for the
// library to refuse if it reads it. Call it when the keys are as they are to be
// read, since a key may be the scalar an alias names, and on a tree that is not
// written back.
//
// The keys of a mapping are decoded as well when keys is set. A caller that has
// made each key a node of its own leaves it out: many of them may be copies of one
// long scalar that is not base64, and each would be tried again.
func ShareBinary(root *yaml.Node, keys bool) {
	walk := binaryWalk{keys: keys}
	walk.visit(root)
}

type binaryWalk struct {
	keys bool
	// visited holds the nodes with an anchor that were visited. Only a document
	// with an anchor pays for it.
	visited map[*yaml.Node]bool
}

func (w *binaryWalk) visit(n *yaml.Node) {
	if n.Kind == yaml.AliasNode {
		// What the alias names may no longer be in the tree, when its key was
		// replaced or its entry left out.
		n = n.Alias
	}
	if n.Anchor != "" {
		if w.visited[n] {
			return
		}
		if w.visited == nil {
			w.visited = map[*yaml.Node]bool{}
		}
		w.visited[n] = true
	}
	if n.Kind == yaml.ScalarNode && n.Tag == binaryTag {
		if decoded, err := base64.StdEncoding.DecodeString(n.Value); err == nil {
			n.Value, n.Tag = string(decoded), decodedTag
		}
	}
	for i, c := range n.Content {
		if w.keys || n.Kind != yaml.MappingNode || i%2 == 1 {
			w.visit(c)
		}
	}
}
