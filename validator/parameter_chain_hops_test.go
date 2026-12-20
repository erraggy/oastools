package validator

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestAChainThroughAReferenceKnownEarlierIsFollowed covers a list whose
// second $ref enters, one step in, a chain of inline references that the
// first $ref taught the resolver only as far as the hop limit. Each $ref is
// judged on its own chain: both are too long to follow, and the webhook's
// entries that reach the parameter within the limit are duplicates of the
// first of them.
func TestAChainThroughAReferenceKnownEarlierIsFollowed(t *testing.T) {
	spec := `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /a:
    get:
      parameters:
        - $ref: '#/webhooks/wh/post/parameters/0'
        - $ref: '#/webhooks/wh/post/parameters/1'
      responses:
        "200": {description: ok}
webhooks:
  wh:
    post:
      parameters:
        - $ref: '#/webhooks/wh/post/parameters/1'
        - $ref: '#/webhooks/wh/post/parameters/2'
        - $ref: '#/webhooks/wh/post/parameters/3'
        - $ref: '#/webhooks/wh/post/parameters/4'
        - $ref: '#/webhooks/wh/post/parameters/5'
        - $ref: '#/webhooks/wh/post/parameters/6'
        - $ref: '#/webhooks/wh/post/parameters/7'
        - $ref: '#/webhooks/wh/post/parameters/8'
        - $ref: '#/webhooks/wh/post/parameters/9'
        - $ref: '#/webhooks/wh/post/parameters/10'
        - $ref: '#/webhooks/wh/post/parameters/11'
        - {name: q, in: query, schema: {type: string}}
      responses:
        "200": {description: ok}
`
	assert.Equal(t, []string{
		"paths./a.get.parameters[0]: $ref '#/webhooks/wh/post/parameters/0' leads to a parameter reference chain too long to follow",
		"paths./a.get.parameters[1]: $ref '#/webhooks/wh/post/parameters/1' leads to a parameter reference chain too long to follow",
		"webhooks.wh.post.parameters[2]: Duplicate parameter 'q' in 'query' (first at parameters[1])",
		"webhooks.wh.post.parameters[3]: Duplicate parameter 'q' in 'query' (first at parameters[1])",
		"webhooks.wh.post.parameters[4]: Duplicate parameter 'q' in 'query' (first at parameters[1])",
		"webhooks.wh.post.parameters[5]: Duplicate parameter 'q' in 'query' (first at parameters[1])",
		"webhooks.wh.post.parameters[6]: Duplicate parameter 'q' in 'query' (first at parameters[1])",
		"webhooks.wh.post.parameters[7]: Duplicate parameter 'q' in 'query' (first at parameters[1])",
		"webhooks.wh.post.parameters[8]: Duplicate parameter 'q' in 'query' (first at parameters[1])",
		"webhooks.wh.post.parameters[9]: Duplicate parameter 'q' in 'query' (first at parameters[1])",
		"webhooks.wh.post.parameters[10]: Duplicate parameter 'q' in 'query' (first at parameters[1])",
		"webhooks.wh.post.parameters[11]: Duplicate parameter 'q' in 'query' (first at parameters[1])",
	}, validationErrors(t, spec))
}
