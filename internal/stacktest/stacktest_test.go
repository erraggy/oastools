package stacktest

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunIsInAProcessOfItsOwn(t *testing.T) {
	parent := os.Getenv(childEnv) == ""
	Run(t, Small, func(t *testing.T) {
		assert.False(t, parent)
	})
}

// descend goes n calls deep, which is deeper than a small stack holds.
func descend(n int) int {
	if n == 0 {
		return 0
	}
	return descend(n-1) + 1
}

// The three ways a child fails. Each runs only in the child that is started for it.
func TestChildFailures(t *testing.T) {
	switch os.Getenv(childEnv) {
	case "":
	case t.Name() + "/overflow":
		t.Run("overflow", func(t *testing.T) { Run(t, Small, func(t *testing.T) { t.Log(descend(1 << 24)) }) })
		return
	case t.Name() + "/assertion":
		t.Run("assertion", func(t *testing.T) { Run(t, Small, func(t *testing.T) { t.Fatal("not so") }) })
		return
	case t.Name() + "/slow":
		t.Run("slow", func(t *testing.T) { Run(t, Small, func(*testing.T) { time.Sleep(time.Minute) }) })
		return
	default:
		return
	}

	output, err := child(t.Context(), t.Name()+"/overflow", timeout)
	require.Error(t, err)
	assert.Contains(t, output, "stack overflow")

	output, err = child(t.Context(), t.Name()+"/assertion", timeout)
	require.Error(t, err)
	assert.Contains(t, output, "not so")

	_, err = child(t.Context(), t.Name()+"/slow", 300*time.Millisecond)
	assert.EqualError(t, err, "context deadline exceeded")
}
