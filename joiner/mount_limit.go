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
// document of half a megabyte. The joined document holds what is stated for each
// of the documents, so they share one limit, and a join over it is refused.

const (
	// minMountedBytes is the limit for documents of up to
	// minMountedBytes / mountedRatio bytes together, 2 MiB. A server path of 100
	// bytes reaches it at over 600,000 paths.
	minMountedBytes = 64 << 20
	// mountedRatio is how many bytes the limit allows for each byte of larger
	// documents.
	mountedRatio = 32
	// unsizedMountedBytes is the least limit for a join in which a document does
	// not say how large its source was, such as one built in Go or an overlay's
	// result. It is what the generator allows such a document, and it is for the
	// join and not for each of them, so their number does not multiply it.
	unsizedMountedBytes = 512 << 20
	// valueBytes is what a mountSize counts for a value besides its text.
	valueBytes = 16
	// mapSlots is how many entries a map that holds any has room for at the least.
	mapSlots = 8
)

// mountSize counts what stating where the paths of each document are served adds
// to a join, as text, valueBytes for each value and the room of each map, with
// the copy of each operation that is given schemes. The copies of path items,
// and of the operations and extension maps an x-servers list is changed on, are
// not counted. They take a fixed room for each path item and operation, about what
// the document itself takes for it. A nil mountSize has no limit.
type mountSize struct {
	added, max int64
	// before is what the documents before the one being placed added.
	before int64
}

func newMountSize(docs []parser.ParseResult) *mountSize {
	var sources int64
	least := int64(minMountedBytes)
	for i := range docs {
		if docs[i].SourceSize <= 0 {
			least = unsizedMountedBytes
			continue
		}
		sources += docs[i].SourceSize
	}
	return &mountSize{max: max(least, mountedRatio*sources)}
}

// next begins the count of another document.
func (s *mountSize) next() { s.before = s.added }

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

// restart begins the count of a document again, for one whose paths are placed
// again in place of the first time.
func (s *mountSize) restart() {
	if s != nil {
		s.added = s.before
	}
}

// refusal is the error for a join over the limit. sourceFile names the document
// that was being placed.
func (s *mountSize) refusal(sourceFile string) error {
	return fmt.Errorf("joiner: %s: %w", sourceFile, &oaserrors.ResourceLimitError{
		ResourceType: "mounted_paths",
		Limit:        s.max,
		Message: "the documents are served at different URLs, and stating the server path or basePath, servers and schemes " +
			"of each document up to this one on each of its paths adds more bytes than that",
	})
}

// schemesAdded returns what withSchemes adds to item: how many operations take
// the schemes, and the size of what each of them takes, given that of the
// schemes: the copy of the operation, and the path item's x-servers list with
// the map that holds it.
func schemesAdded(item *parser.PathItem, schemesSize int) (count, size int) {
	if item == nil || schemesSize == 0 {
		return 0, 0
	}
	for _, field := range operationFields(item) {
		if op := *field; op != nil && op.Schemes == nil {
			count++
		}
	}
	size = schemesSize + int(reflect.TypeFor[parser.Operation]().Size())
	if inherited, held := item.Extra[serverurl.Extension]; held && count > 0 {
		size += slotBytes(reflect.TypeFor[map[string]any](), 1) + sizeOf(inherited)
	}
	return count, size
}

// sizeOf returns the size of a value of a document as mountSize counts it. It
// reads every field by reflection, so a field parser adds is counted too, and an
// extension's lists and maps without, which allocates nothing.
func sizeOf(value any) int {
	size := valueBytes
	switch v := value.(type) {
	case string:
		size += len(v)
	case []any:
		for _, item := range v {
			size += valueBytes + sizeOf(item)
		}
	case map[string]any:
		size += slotBytes(reflect.TypeFor[map[string]any](), len(v))
		for name, item := range v {
			size += valueBytes + len(name) + sizeOf(item)
		}
	default:
		return reflectedSize(reflect.ValueOf(value))
	}
	return size
}

// slotBytes returns the room a map of the type takes for entries. One server
// variable takes over a KB, though it can be written in a few bytes.
func slotBytes(mapType reflect.Type, entries int) int {
	if entries == 0 {
		return 0
	}
	return max(entries, mapSlots) * int(mapType.Key().Size()+mapType.Elem().Size())
}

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
		size += slotBytes(v.Type(), v.Len())
		for iter := v.MapRange(); iter.Next(); {
			size += reflectedSize(iter.Key()) + reflectedSize(iter.Value())
		}
	}
	return size
}

// newWarningKeeper returns the keeper that holds a join's warnings to the limits
// of the configuration, in the order the join gives them.
func newWarningKeeper(config JoinerConfig) issuecap.Keeper[*JoinWarning] {
	return issuecap.Keeper[*JoinWarning]{
		Max:      issuecap.Limit(config.MaxWarnings, issuecap.DefaultMax),
		MaxBytes: issuecap.Limit(config.MaxWarningBytes, issuecap.DefaultMaxBytes),
		Size:     func(w *JoinWarning) int { return len(w.Path) + len(w.Message) },
	}
}
