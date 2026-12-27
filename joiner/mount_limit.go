package joiner

import (
	"fmt"
	"reflect"

	"github.com/erraggy/oastools/internal/issuecap"
	"github.com/erraggy/oastools/internal/serverurl"
	"github.com/erraggy/oastools/oaserrors"
	"github.com/erraggy/oastools/parser"
)

// mount_limit.go bounds what mount.go adds to a document. Where the documents
// are served differently, a server path or basePath is written before each path
// key, and the servers or the schemes on each path item or operation. The
// format has no shorter way to say it, so N paths under a prefix of L bytes come
// to N times L bytes: 400 KB of server path over 4,000 paths is 1.5 GB from a
// document of half a megabyte. A document that would come to too much is
// refused.

const (
	// minMountedBytes is the limit for a document of up to
	// minMountedBytes / mountedRatio bytes, 2 MiB, and for one that does not say
	// how large its source was. A server path of 100 bytes reaches it at over
	// 600,000 paths.
	minMountedBytes = 64 << 20
	// mountedRatio is how many bytes the limit allows for each byte of a larger
	// document.
	mountedRatio = 32
	// valueBytes is what a mountSize counts for a value besides its text.
	valueBytes = 16
)

// mountSize counts what stating where its paths are served adds to one
// document, as text and valueBytes for each value. A nil one has no limit.
type mountSize struct{ added, max int64 }

func newMountSize(sourceSize int64) *mountSize {
	return &mountSize{max: max(minMountedBytes, mountedRatio*sourceSize)}
}

// add counts size bytes, count times, before they are made, and reports whether
// they are within the limit. Once they are not, nothing more is.
func (s *mountSize) add(count, size int) bool {
	if s == nil {
		return true
	}
	if s.over() {
		return false
	}
	// Neither count nor size is more than what is in memory, but their product
	// may be more than an int64 holds.
	if size > 0 && int64(count) > (s.max-s.added)/int64(size) {
		s.added = s.max + 1
		return false
	}
	s.added += int64(count) * int64(size)
	return true
}

// over reports whether the limit was reached.
func (s *mountSize) over() bool { return s != nil && s.added > s.max }

// restart begins the count again, for a document whose paths are placed again
// in place of the first time.
func (s *mountSize) restart() {
	if s != nil {
		s.added = 0
	}
}

// refusal is the error for a document over the limit. sourceFile names it.
func (s *mountSize) refusal(sourceFile string) error {
	return fmt.Errorf("joiner: %s: %w", sourceFile, &oaserrors.ResourceLimitError{
		ResourceType: "mounted_paths",
		Limit:        s.max,
		Message: "the documents are served at different URLs, and stating this document's server path or basePath, " +
			"servers and schemes on each of its paths adds more bytes than that",
	})
}

// schemesAdded returns what withSchemes adds to item: how many operations take
// the schemes, and the size of what each of them takes, given that of the
// schemes.
func schemesAdded(item *parser.PathItem, schemesSize int) (count, size int) {
	if item == nil || schemesSize == 0 {
		return 0, 0
	}
	for _, field := range operationFields(item) {
		if op := *field; op != nil && op.Schemes == nil {
			count++
		}
	}
	size = schemesSize
	if inherited, held := item.Extra[serverurl.Extension]; held && count > 0 {
		size += sizeOf(inherited)
	}
	return count, size
}

// sizeOf returns the size of a value of a document as mountSize counts it. It
// reads every field by reflection, so a field parser adds is counted too.
func sizeOf(value any) int { return reflectedSize(reflect.ValueOf(value)) }

func reflectedSize(v reflect.Value) int {
	size := valueBytes
	switch v.Kind() {
	case reflect.Invalid:
		return 0
	case reflect.String:
		size += v.Len()
	case reflect.Pointer, reflect.Interface:
		// What is pointed to counts for itself.
		return reflectedSize(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			if field := v.Field(i); !field.IsZero() {
				size += reflectedSize(field)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			size += valueBytes + reflectedSize(v.Index(i))
		}
	case reflect.Map:
		for iter := v.MapRange(); iter.Next(); {
			size += reflectedSize(iter.Key()) + reflectedSize(iter.Value())
		}
	}
	return size
}

// defaultMaxWarnings is how many warnings a join keeps when MaxWarnings is not
// set. It is more than issuecap.DefaultMax because a join of real documents
// gives more than that: one of Microsoft Graph's with itself gives 17,240.
const defaultMaxWarnings = 100_000

// newWarningKeeper returns the keeper that holds a join's warnings to the limits
// of the configuration, in the order the join gives them.
func newWarningKeeper(config JoinerConfig) issuecap.Keeper[*JoinWarning] {
	return issuecap.Keeper[*JoinWarning]{
		Max:      issuecap.Limit(config.MaxWarnings, defaultMaxWarnings),
		MaxBytes: issuecap.Limit(config.MaxWarningBytes, issuecap.DefaultMaxBytes),
		Size:     func(w *JoinWarning) int { return len(w.Path) + len(w.Message) },
	}
}
