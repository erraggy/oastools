// Package issuecap bounds what a run keeps of the issues it finds.
//
// The author of a document chooses how many issues it has and how long each one
// is to write, so a list of every issue is as large as the author likes: a path
// of 200 KB under which a thousand things are wrong is 200 MB of issues from a
// document a quarter of a megabyte long. A Keeper holds the first issues of a
// run, up to a count and up to a size, and counts the rest.
package issuecap

import "slices"

const (
	// DefaultMax is how many issues of one kind a run keeps when its caller set
	// no limit.
	DefaultMax = 100_000
	// DefaultMaxBytes is about how much text the kept issues of one kind may
	// hold when the caller set no limit.
	DefaultMaxBytes = 64 << 20
)

// Limit reads a limit a caller set: zero is the default and a negative number
// is no limit, which Keeper spells as zero.
func Limit(set, byDefault int) int {
	switch {
	case set == 0:
		return byDefault
	case set < 0:
		return 0
	}
	return set
}

// Keeper keeps the first issues added to a list and counts the others. The list
// is the caller's own slice, which every method is given, so that the caller
// can hold it where it always did.
//
// Which issues are first is decided by Compare when it is set, and otherwise by
// the order they were added in. Either way Finish leaves what a Keeper with no
// limit would leave, cut off after Max issues or after the issue that brings
// their size to MaxBytes, whichever comes first. With Compare set that holds
// whatever order the issues were added in, so a run that finds its issues in
// the order a map was ranged in still keeps the same ones every time.
//
// The zero value keeps everything in the order added. A Keeper serves one list.
type Keeper[T any] struct {
	// Max is the most issues kept. Zero or less is no limit.
	Max int
	// MaxBytes is the size at which no further issue is kept, by Size. The issue
	// that reaches it is kept, so one issue is kept whatever its size. Zero or
	// less is no limit.
	MaxBytes int
	// Size is about how much text an issue is. Nil counts every issue as nothing,
	// which leaves MaxBytes without effect.
	Size func(T) int
	// Compare orders the issues, as slices.SortStableFunc reads it. Nil keeps
	// the order they were added in.
	Compare func(a, b T) int

	// bytes is the size of the issues added since the latest cut, or of all of
	// them when Compare is nil, which cuts nothing.
	bytes   int
	omitted int
	// last is the last issue of the latest cut, set once something was cut:
	// nothing that sorts at or after it can be among the first again.
	last   T
	hasCut bool
}

// Wants reports whether an issue may still be among the first, and counts it as
// omitted when it may not. A caller asks before doing for an issue what only a
// kept one needs, and adds the issue only when the answer is yes.
func (k *Keeper[T]) Wants(issue T) bool {
	if k.hasCut && (k.Compare == nil || k.Compare(issue, k.last) >= 0) {
		k.omitted++
		return false
	}
	return true
}

// Last returns the last issue of the latest cut, and false while nothing was
// cut. With Compare set, an issue that sorts after it cannot be among the
// first, so a caller that can tell as much from a part of an issue calls Omit
// and never builds the rest of it.
func (k *Keeper[T]) Last() (last T, cut bool) { return k.last, k.hasCut }

// Omit counts an issue that was found and is not added.
func (k *Keeper[T]) Omit() { k.omitted++ }

// Offer adds an issue to list if it may still be among the first.
func (k *Keeper[T]) Offer(list *[]T, issue T) {
	if k.Wants(issue) {
		k.Add(list, issue)
	}
}

// Add adds to list an issue Wants has just accepted.
func (k *Keeper[T]) Add(list *[]T, issue T) {
	*list = append(*list, issue)
	if k.Size != nil {
		k.bytes += k.Size(issue)
	}
	if k.Compare == nil {
		// In the order added the first ones are known at once.
		if k.over(len(*list), k.bytes) {
			k.hasCut = true
		}
		return
	}
	// Sorted in batches: as much as the limit is added before a cut, so that a
	// cut costs each issue a share of one sort. The size is that of what was
	// added and not of the list, which one long issue keeps over the limit
	// however often it is cut.
	if (k.Max > 0 && len(*list) >= 2*k.Max) || (k.MaxBytes > 0 && k.bytes >= k.MaxBytes) {
		k.cut(list)
	}
}

// over reports whether a list of count issues holding bytes is full.
func (k *Keeper[T]) over(count, bytes int) bool {
	return (k.Max > 0 && count >= k.Max) || (k.MaxBytes > 0 && bytes >= k.MaxBytes)
}

// cut sorts the list and drops the issues past the limits.
func (k *Keeper[T]) cut(list *[]T) {
	if k.Compare == nil {
		return
	}
	kept := *list
	slices.SortStableFunc(kept, k.Compare)
	k.bytes = 0
	keep, bytes := 0, 0
	for keep < len(kept) {
		if k.Size != nil {
			bytes += k.Size(kept[keep])
		}
		keep++
		if k.over(keep, bytes) {
			break
		}
	}
	if keep == len(kept) {
		return
	}
	k.omitted += len(kept) - keep
	clear(kept[keep:])
	*list = kept[:keep]
	k.last, k.hasCut = kept[keep-1], true
}

// Finish leaves in list the issues kept, in order, and returns how many were
// offered and not kept.
func (k *Keeper[T]) Finish(list *[]T) (omitted int) {
	k.cut(list)
	return k.omitted
}
