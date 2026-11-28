package generator

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeneratedClientBoundsErrorBodies(t *testing.T) {
	result := generateAll(t, injectionSpec(""), "stdlib")
	require.NotNil(t, result)
	client := result.GetFile("client.go")
	require.NotNil(t, client)

	assert.Contains(t, string(client.Content), "io.ReadAll(io.LimitReader(resp.Body, 1<<20))")
	assert.NotContains(t, string(client.Content), "io.ReadAll(resp.Body)", "an error body must never be read without a bound")
}
