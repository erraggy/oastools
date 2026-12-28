package pathcosttest

import (
	"runtime"
	"strconv"
	"strings"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// NameLen is the length of the long name.
	NameLen = 32 << 10
	// Count is how many times a line of a template marked EACH is written.
	Count = 400
	// Copies is how many copies of the long name a run may cost by default. A
	// run that writes the name at each of Count nodes costs that many.
	Copies = 24
)

// Document writes a template out. Every LONG in it becomes name, and every line
// that holds EACH is written count times, with EACH replaced by the number of
// the copy, from 0.
func Document(template, name string, count int) []byte {
	var b strings.Builder
	for line := range strings.Lines(template) {
		line = strings.ReplaceAll(line, "LONG", name)
		if !strings.Contains(line, "EACH") {
			b.WriteString(line)
			continue
		}
		for i := range count {
			b.WriteString(strings.ReplaceAll(line, "EACH", strconv.Itoa(i)))
		}
	}
	return []byte(b.String())
}

// LongName returns the long name: NameLen letters.
func LongName() string { return strings.Repeat("a", NameLen) }

// Allocated returns how many bytes run allocates. A test that calls it must
// not run in parallel with another.
func Allocated(run func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	run()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestingT is what Check asks of a test, which a *testing.T is.
type TestingT interface {
	Errorf(format string, args ...any)
	FailNow()
}

// Check writes the template with a short name and with the long one, and has
// prepare make of each document the run to measure. It requires that the run
// over the long name allocates at most copies times that name more than the
// run over the short one; zero copies is [Copies].
//
// In a build with the race detector nothing is measured (see [SkipInRaceBuild]):
// the run is made once, over the short name, for what else it checks.
//
// Whatever is not to be measured, such as the parse a run works on, belongs in
// prepare and not in the function it returns.
func Check(t TestingT, template string, copies int, prepare func(doc []byte) (run func())) {
	if helper, ok := t.(interface{ Helper() }); ok {
		helper.Helper()
	}
	check(t, template, copies, raceBuild, prepare)
}

// SkipInRaceBuild skips a test that measures allocations in a build with the
// race detector. A sync.Pool there drops some of what it is given, at random, so
// what a run allocates is not a measure of what the code does.
func SkipInRaceBuild(t SkippingT) {
	t.Helper()
	if raceBuild {
		t.Skip(raceMessage)
	}
}

// SkippingT is what SkipInRaceBuild asks of a test, which a *testing.T is.
type SkippingT interface {
	Helper()
	Skip(args ...any)
}

const raceMessage = "allocations are not measured in a build with the race detector, where a sync.Pool drops part of what it holds"

func check(t TestingT, template string, copies int, race bool, prepare func(doc []byte) (run func())) {
	if helper, ok := t.(interface{ Helper() }); ok {
		helper.Helper()
	}
	if copies == 0 {
		copies = Copies
	}
	require.Contains(t, template, "LONG", "the template names no place for the long name")
	require.Contains(t, template, "EACH", "the template has no line to repeat")
	if race {
		if logger, ok := t.(interface{ Log(args ...any) }); ok {
			logger.Log(raceMessage)
		}
		prepare(Document(template, "s", Count))()
		return
	}
	measure := func(name string) uint64 {
		run := prepare(Document(template, name, Count))
		// The smaller of two runs, so that what a first run alone pays for
		// (a pool being filled, a table built once) is not counted.
		return min(Allocated(run), Allocated(run))
	}
	short, long := measure("s"), measure(LongName())
	// What the long name costs beyond the short one, in copies of it.
	extra := uint64(0)
	if long > short {
		extra = long - short
	}
	assert.LessOrEqual(t, extra, uint64(copies)*NameLen,
		"a name of %d bytes over %d nodes costs %d bytes more than a short one, %d copies of it",
		NameLen, Count, extra, extra/NameLen)
}
