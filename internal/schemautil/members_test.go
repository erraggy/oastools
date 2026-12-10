package schemautil

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/erraggy/oastools/parser"
)

func TestMembers(t *testing.T) {
	a, b := &parser.Schema{Title: "a"}, &parser.Schema{Title: "b"}

	assert.Empty(t, Members(nil))
	assert.Empty(t, Members([]*parser.Schema{nil, nil}))
	assert.Equal(t, []*parser.Schema{a, b}, Members([]*parser.Schema{nil, a, nil, b}))

	whole := []*parser.Schema{a, b}
	assert.Same(t, &whole[0], &Members(whole)[0], "a list with no nil is returned as it is")
}
