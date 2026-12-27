package converter

import (
	"fmt"
	"math"
	"reflect"

	"github.com/erraggy/oastools/oaserrors"
)

// output_limit.go bounds the document a conversion writes. Where the target
// version has no way to refer to something, each use of it is written out: OAS
// 2.0 has no component headers and no schema for a query parameter, and OAS 3.x
// repeats a schema for every media type of an OAS 2.0 produces list. So
// something of L bytes with N uses comes to N times L bytes, and 84 KB of
// document came to 632 MB. A document that comes to too much is refused, before
// the copy that would pass the limit is made.
//
// What is counted is the size of the source, for what is written once, and every
// copy beyond that. A new place that writes something of the source once for
// each use counts it with outputBudget.add before copying it.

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
	// valueBytes is what counts for a value besides its text.
	valueBytes = 16
	// objectBytes is what counts for an object of a document besides what it
	// holds. In memory a Schema Object takes 832 bytes however little it says.
	objectBytes = 128
	// mediaTypeBytes is what a media type in a content map counts besides its
	// name and its schema.
	mediaTypeBytes = objectBytes + valueBytes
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
	return max(minDefaultOutputBytes, times(sourceSize, defaultOutputRatio))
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
	// sizes holds the size of each object of the source copied so far, so that
	// one is read once however often it is copied.
	sizes map[any]int64
}

type outputLimitReached struct{ max int64 }

// add counts count copies of size bytes, before they are made.
func (b *outputBudget) add(count int, size int64) {
	if b.max == 0 || count <= 0 || size <= 0 {
		return
	}
	// The product may be more than an int64 holds.
	if size > (b.max-b.used)/int64(count) {
		if b.held == nil {
			panic(outputLimitReached{b.max})
		}
		b.max, b.held = max(b.max, times(writtenSize(b.held), defaultHeldRatio)), nil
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

// writtenSize is about how many bytes writing value takes: its text, and an
// amount for each object and value in it. It reads every field by reflection, so
// a field parser adds is counted too.
func writtenSize(value any) int64 { return reflectedSize(reflect.ValueOf(value)) }

func reflectedSize(v reflect.Value) int64 {
	switch v.Kind() {
	case reflect.Invalid:
		return 0
	case reflect.String:
		return valueBytes + int64(v.Len())
	case reflect.Pointer, reflect.Interface:
		// What is pointed to counts for itself.
		return reflectedSize(v.Elem())
	case reflect.Struct:
		size := int64(objectBytes)
		for i := range v.NumField() {
			if field := v.Field(i); !field.IsZero() {
				size = plus(size, reflectedSize(field))
			}
		}
		return size
	case reflect.Slice, reflect.Array:
		size := int64(valueBytes)
		for i := range v.Len() {
			size = plus(size, valueBytes+reflectedSize(v.Index(i)))
		}
		return size
	case reflect.Map:
		size := int64(objectBytes)
		for iter := v.MapRange(); iter.Next(); {
			size = plus(size, plus(reflectedSize(iter.Key()), reflectedSize(iter.Value())))
		}
		return size
	}
	return valueBytes
}

// times multiplies a size and stays at the largest an int64 holds.
func times(size, by int64) int64 {
	if size > math.MaxInt64/by {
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
	return fmt.Errorf("converter: %w", &oaserrors.ResourceLimitError{
		ResourceType: "converted_output",
		Limit:        reached.max,
		Message: "the target version has no way to refer to something this document uses many times, " +
			"and writing it out at each use comes to more bytes than MaxOutputBytes allows",
	})
}
