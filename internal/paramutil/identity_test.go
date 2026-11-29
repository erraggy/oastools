package paramutil

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIdentity(t *testing.T) {
	assert.Equal(t, Identity("X-Trace", "header"), Identity("x-trace", "header"))
	assert.NotEqual(t, Identity("Limit", "query"), Identity("limit", "query"))
	assert.NotEqual(t, Identity("id", "query"), Identity("id", "path"))
	assert.NotEqual(t, Identity("X-Trace", "header"), Identity("X-Trace", "cookie"))
}
