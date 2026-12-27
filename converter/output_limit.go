package converter

import (
	"fmt"
	"math"
	"reflect"

	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
)

// output_limit.go bounds the document a conversion writes. Where the target
// version has no way to refer to something, each use of it is written out: OAS
// 2.0 has no component headers and no schema for a query parameter, and OAS 3.x
// repeats a schema for every media type of an OAS 2.0 produces list. So
// something of L bytes with N uses comes to N times L bytes, and 84 KB of
// document came to 632 MB. A document that comes to too much is refused, before
// the copy that would pass the limit is made.
//
// What is counted is the size of the source, for what is written once, and what
// every copy beyond that takes in memory. A new place that writes something of
// the source once for each use counts it with outputBudget.add before copying it.

const (
	// minDefaultOutputBytes is the default limit for a document of up to
	// minDefaultOutputBytes / defaultOutputRatio bytes, 2 MiB, and for one that
	// does not say how large its source was.
	minDefaultOutputBytes = 64 << 20
	// defaultOutputRatio is how many bytes the default limit allows for each byte
	// of a larger document.
	defaultOutputRatio = 32
	// defaultHeldRatio is how many times the size of the document as it is held
	// the default limit allows. That size can be far more than the source's: a
	// parse that resolves $refs writes the target at each, and the 4 MB of the
	// Kubernetes document come to 139 MB of JSON before they are converted.
	defaultHeldRatio = 8
	// maxHeldSourceRatio is how many bytes the size as held allows for each byte
	// of the source. A Schema Object takes as much memory when its text is "{}",
	// so the size as held can be 300 times the source with no $ref resolved, and
	// 8 times that is far more than the author of a small document should have.
	// Kubernetes with its $refs resolved needs 430 times its source when that is
	// written without spaces.
	maxHeldSourceRatio = 768
	// valueBytes is what a string or a value of any type takes besides its text.
	valueBytes = 16
	// mapSlots is how many entries the smallest table of a map has room for.
	mapSlots = 8
	// mapHeadBytes is what a map takes besides its tables.
	mapHeadBytes = 48
)

// What the objects a conversion makes take besides what they hold. A Schema
// Object takes over 800 bytes however little it says.
var (
	schemaBytes = bytesOf[parser.Schema]()
	itemsBytes  = bytesOf[parser.Items]()
	serverBytes = bytesOf[parser.Server]()
	// mediaTypeBytes counts the entry of the content map too.
	mediaTypeBytes = bytesOf[parser.MediaType]() + 2*valueBytes
)

func bytesOf[T any]() int64 { return typeBytes(reflect.TypeFor[T]()) }

// typeBytes is what a value of type t takes besides what it leads to.
func typeBytes(t reflect.Type) int64 {
	return int64(t.Size()) //nolint:gosec // G115: no type is near the largest an int64 holds
}

// maxOutput reads the MaxOutputBytes a caller set, for a document of sourceSize
// bytes. Zero in the result is no limit.
func maxOutput(set int, sourceSize int64) int64 {
	switch {
	case set > 0:
		return int64(set)
	case set < 0:
		return 0
	}
	return max(minDefaultOutputBytes, times(sourceSize, defaultOutputRatio))
}

// maxHeldOutput is the default limit for a document of sourceSize bytes that
// takes heldSize bytes as it is held, where that is more than maxOutput gives.
func maxHeldOutput(heldSize, sourceSize int64) int64 {
	return min(times(heldSize, defaultHeldRatio), times(sourceSize, maxHeldSourceRatio))
}

// outputBudget counts what one conversion writes and stops it at a limit. The
// zero value has no limit.
//
// It stops by a panic with an outputLimitReached, which ConvertParsed returns as
// an error, since the passes that copy have no error to return.
type outputBudget struct {
	max, used int64
	// held is the document in conversion where max is the default limit, until
	// add has read its size. Only a conversion about to be refused needs that.
	held any
	// source is the size of the source.
	source int64
	// sizes holds the size of each object of the source copied so far, so that
	// one is read once however often it is copied.
	sizes map[any]int64
}

type outputLimitReached struct {
	max int64
	// alone is whether the source came to more before anything was copied.
	alone bool
}

// addSource counts the source, for what is written once.
func (b *outputBudget) addSource() {
	if b.max != 0 && b.source > b.max {
		panic(outputLimitReached{max: b.max, alone: true})
	}
	b.add(1, b.source)
}

// add counts count copies of size bytes, before they are made.
func (b *outputBudget) add(count int, size int64) {
	if b.max == 0 || count <= 0 || size <= 0 {
		return
	}
	// The product may be more than an int64 holds.
	if size > (b.max-b.used)/int64(count) {
		if b.held == nil {
			panic(outputLimitReached{max: b.max})
		}
		b.max, b.held = max(b.max, maxHeldOutput(writtenSize(b.held), b.source)), nil
		b.add(count, size)
		return
	}
	b.used += int64(count) * size
}

// addCopy counts a copy of object, a pointer to an object of the source.
func (b *outputBudget) addCopy(object any) {
	if b.max == 0 {
		return
	}
	size, known := b.sizes[object]
	if !known {
		size = writtenSize(object)
		if b.sizes == nil {
			b.sizes = make(map[any]int64)
		}
		b.sizes[object] = size
	}
	b.add(1, size)
}

// addNames counts a list of names, each holding overhead bytes beside its text.
func (b *outputBudget) addNames(names []string, overhead int64) {
	if b.max == 0 {
		return
	}
	var size int64
	for _, name := range names {
		size += int64(len(name)) + overhead
	}
	b.add(1, size)
}

// writtenSize is about how many bytes a copy of value takes: the memory of each
// object, list and map in it, which for a small one is far more than its text,
// and its texts, which a copy shares but writing it repeats. It reads every field
// by reflection, so a field parser adds is counted too.
func writtenSize(value any) int64 {
	v := reflect.ValueOf(value)
	if !v.IsValid() {
		return 0
	}
	return plus(typeBytes(v.Type()), contentSize(v))
}

// contentSize is what v leads to takes, besides the bytes of v itself.
func contentSize(v reflect.Value) int64 {
	switch v.Kind() {
	case reflect.String:
		return int64(v.Len())
	case reflect.Pointer:
		if v.IsNil() {
			return 0
		}
		return plus(typeBytes(v.Type().Elem()), contentSize(v.Elem()))
	case reflect.Interface:
		if v.IsNil() {
			return 0
		}
		// What an interface holds is kept beside it, except a pointer or a map.
		held := v.Elem()
		size := contentSize(held)
		if kind := held.Kind(); kind != reflect.Pointer && kind != reflect.Map {
			size = plus(size, typeBytes(held.Type()))
		}
		return size
	case reflect.Struct:
		var size int64
		for i := range v.NumField() {
			// A field its type keeps to itself is not written or copied, and may
			// lead to what the whole process shares: a time.Time in the local zone
			// leads to every change of that zone. A struct is read all the same,
			// since one embedded has fields that are written.
			if field := v.Field(i); field.CanInterface() || field.Kind() == reflect.Struct {
				size = plus(size, contentSize(field))
			}
		}
		return size
	case reflect.Slice:
		size := times(int64(v.Len()), typeBytes(v.Type().Elem()))
		for i := range v.Len() {
			size = plus(size, contentSize(v.Index(i)))
		}
		return size
	case reflect.Array:
		var size int64
		for i := range v.Len() {
			size = plus(size, contentSize(v.Index(i)))
		}
		return size
	case reflect.Map:
		if v.IsNil() {
			return 0
		}
		size := mapSize(v.Len(), typeBytes(v.Type().Key())+typeBytes(v.Type().Elem()))
		for iter := v.MapRange(); iter.Next(); {
			size = plus(size, plus(contentSize(iter.Key()), contentSize(iter.Value())))
		}
		return size
	}
	return 0
}

// mapSize is about what a map of count entries of entryBytes each takes. It has
// room for a power of two of them, of which it fills seven in eight.
func mapSize(count int, entryBytes int64) int64 {
	if count == 0 {
		return mapHeadBytes
	}
	slots := int64(mapSlots)
	for count > mapSlots && slots*7/8 < int64(count) {
		slots *= 2
	}
	return mapHeadBytes + slots*(entryBytes+1)
}

// times multiplies a size and stays at the largest an int64 holds.
func times(size, by int64) int64 {
	if by > 0 && size > math.MaxInt64/by {
		return math.MaxInt64
	}
	return size * by
}

// plus adds two sizes and stays at the largest an int64 holds. A document built
// in Go can hold one object at more places than that.
func plus(a, b int64) int64 {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

// outputRefusal returns the error for a value a panic carried when it is an
// outputLimitReached, and panics again with any other.
func outputRefusal(value any) error {
	reached, ok := value.(outputLimitReached)
	if !ok {
		panic(value)
	}
	message := "the target version has no way to refer to something this document uses many times, " +
		"and writing it out at each use comes to more bytes than MaxOutputBytes allows"
	if reached.alone {
		message = "the source document alone is more bytes than MaxOutputBytes allows"
	}
	return fmt.Errorf("converter: %w", &oaserrors.ResourceLimitError{
		ResourceType: "converted_output",
		Limit:        reached.max,
		Message:      message,
	})
}
