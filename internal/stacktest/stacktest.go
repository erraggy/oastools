// Package stacktest runs a test that a defect could make recurse without end in
// a process of its own. A stack overflow ends a process and cannot be recovered
// from, so in the shared test binary it would take every other test with it and
// name none.
package stacktest

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

// childEnv names the test a child process is started for.
const childEnv = "OASTOOLS_STACKTEST"

// Small is the stack a body gets that has no need of a deep one.
const Small = 1 << 20

const (
	// timeout is how long a child may run, which a branching recursion that
	// stays shallow would otherwise use without end.
	timeout = 20 * time.Second
	// shownOutput is how much of a child's output a failure shows. A stack
	// overflow writes megabytes, and says what it is first.
	shownOutput = 2000
)

// Run runs body in a process of its own, with a stack of at most maxStack bytes,
// and fails t when that process fails, overflows its stack or takes too long. It is the last
// thing a test does: the child runs the test up to this call too.
func Run(t *testing.T, maxStack int, body func(t *testing.T)) {
	t.Helper()
	if os.Getenv(childEnv) == t.Name() {
		debug.SetMaxStack(maxStack)
		body(t)
		return
	}
	if output, err := child(t.Context(), t.Name(), timeout); err != nil {
		t.Fatalf("%v in a process of its own:\n%s", err, output[:min(len(output), shownOutput)])
	}
}

// child runs the test called name in a new process of this test binary.
func child(ctx context.Context, name string, limit time.Duration) (output string, err error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	levels := strings.Split(name, "/")
	for i, level := range levels {
		levels[i] = "^" + regexp.QuoteMeta(level) + "$"
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run="+strings.Join(levels, "/"), "-test.count=1") // #nosec G204 G702 -- this test binary, and a test name it has
	cmd.Env = append(os.Environ(), childEnv+"="+name)
	written, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return string(written), err
}
