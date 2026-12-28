package fixer

import (
	"fmt"
	"math"
	"unsafe"

	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
)

// output_limit.go bounds the document a run of fixes leaves. Three fixes write
// something once for each use of what the document writes once, and its author
// chooses both the size and the number of uses: a parameter for each name of a
// path template in each operation of the path item, a name of its own for each
// operation that shares an operationId, however long that is, and a value for
// each part of a CSV enum in each schema the enum is written for. So a small
// document came to more than a process has room for. A run that comes to too
// much is refused, before what would pass the limit is kept.
//
// What is counted is the size of the source, for what is written once, and what
// each of those fixes adds: the text, and the memory its objects and lists take.
// A dry run counts the same, so that it is refused where the real run is. A new
// fix that writes something for each use counts it with outputBudget.add before
// keeping it, and gets a document in repeatedTexts (output_limit_test.go).
//
// One thing of the three can itself be far more than the limit: an enum that
// lists one CSV text many times, and a name whose template joins a list of tags
// that are one text. So the expansion is given the room there is and stops when
// it is past it (outputBudget.room), and the joined tags are asked for before
// they are joined (outputBudget.fits).
//
// A fix that writes one thing for each thing the document writes is not counted:
// a stub for a missing reference and a new name for a schema are no more than a
// small multiple of the source.

const (
	// minDefaultOutputBytes is the default limit for a document of up to
	// minDefaultOutputBytes / defaultOutputRatio bytes, 2 MiB, and for one that
	// does not say how large its source was.
	minDefaultOutputBytes = 64 << 20
	// defaultOutputRatio is how many bytes the default limit allows for each byte
	// of a larger document.
	defaultOutputRatio = 32
	// listSlotBytes is what one more entry takes in a list of pointers that grows
	// by appending, which leaves room for as many again.
	listSlotBytes = 2 * int64(unsafe.Sizeof(uintptr(0)))
	// enumValueBytes is what one value of an expanded enum takes: its place in
	// the list and the number itself.
	enumValueBytes = 24
)

var (
	// stringBytes is what a string takes besides its text.
	stringBytes = int64(unsafe.Sizeof(""))
	// parameterBytes is what an added parameter takes besides its name, and
	// schemaBytes what the schema of one takes from OAS 3.0 on: over 800 bytes on a
	// 64-bit system,
	// however little it says.
	parameterBytes = int64(unsafe.Sizeof(parser.Parameter{})) + listSlotBytes
	schemaBytes    = int64(unsafe.Sizeof(parser.Schema{}))
)

// maxOutput reads the MaxOutputBytes a caller set, for a document of sourceSize
// bytes. Zero in the result is no limit.
func maxOutput(set int, sourceSize int64) int64 {
	switch {
	case set > 0:
		return int64(set)
	case set < 0:
		return 0
	}
	if sourceSize > minDefaultOutputBytes/defaultOutputRatio {
		// A source too large to multiply has no limit an int64 holds.
		if sourceSize > math.MaxInt64/defaultOutputRatio {
			return math.MaxInt64
		}
		return sourceSize * defaultOutputRatio
	}
	return minDefaultOutputBytes
}

// outputBudget counts what one run writes and says when it has reached a limit.
// The zero value has no limit.
//
// It does not stop the run itself: add answers false from then on, the fix that
// asked keeps nothing more, and the pipeline returns the refusal after the pass.
type outputBudget struct {
	max, used int64
	// reached is whether the limit was reached, and by is the fix that reached
	// it, or empty where the source alone did.
	reached bool
	by      FixType
}

// newOutputBudget starts a run over a source of sourceSize bytes, which counts
// once, for what is written once.
func newOutputBudget(set int, sourceSize int64) outputBudget {
	b := outputBudget{max: maxOutput(set, sourceSize)}
	b.add("", sourceSize)
	return b
}

// add counts size more bytes that a fix of type by is about to keep, and reports
// whether it may. Once it has answered false it does so for every fix.
func (b *outputBudget) add(by FixType, size int64) bool {
	if b.reached {
		return false
	}
	if b.max == 0 || size <= 0 {
		return true
	}
	if size > b.max-b.used {
		b.reached, b.by = true, by
		return false
	}
	b.used += size
	return true
}

// fits reports whether size more bytes could be kept, without counting them. It
// is asked before something is built whose size is known first, so that what
// would be refused is not made. A size that does not fit ends the run as add does.
func (b *outputBudget) fits(by FixType, size int64) bool {
	if b.reached {
		return false
	}
	if b.max != 0 && size > b.max-b.used {
		b.reached, b.by = true, by
		return false
	}
	return true
}

// room is how many more values of each bytes may be kept, and more than any
// list holds where there is no limit.
func (b *outputBudget) room(each int64) int {
	if b.reached {
		return 0
	}
	if b.max == 0 {
		return math.MaxInt
	}
	return int(min((b.max-b.used)/each, math.MaxInt))
}

// refusal returns the error of a run that reached the limit, and nil for any
// other.
func (b *outputBudget) refusal() error {
	if !b.reached {
		return nil
	}
	message := "the source document alone is more bytes than MaxOutputBytes allows"
	if b.by != "" {
		message = fmt.Sprintf("the %s fix writes something for each use of what this document writes once, "+
			"and that comes to more bytes than MaxOutputBytes allows", b.by)
	}
	return fmt.Errorf("fixer: %w", &oaserrors.ResourceLimitError{
		ResourceType: "fixed_output",
		Limit:        b.max,
		Message:      message,
	})
}

// addedParametersSize is what adding a parameter for each of names to one
// operation takes. From OAS 3.0 on each has a schema of its own.
func addedParametersSize(names []string, isOAS2 bool) int64 {
	each := parameterBytes
	if !isOAS2 {
		each += schemaBytes
	}
	size := int64(len(names)) * each
	for _, name := range names {
		size += int64(len(name))
	}
	return size
}
