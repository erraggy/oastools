package issuecap

const (
	// ValueOverhead stands for what output writes around one entry of a list or
	// an object: its line break, its indentation and its punctuation.
	ValueOverhead = 8
	// MaxValueSize is the most a value counts for. It is as much as the default
	// keeps in all, and it ends the count for a value that holds itself.
	MaxValueSize = DefaultMaxBytes
)

// ValueSize is about how much text output writes for a value out of a document:
// its strings, and an overhead for each entry of a list or an object. Many issues
// can share one value, which then costs nothing to hold, but output writes it
// again for each of them.
//
// It stops at MaxValueSize, which is then the answer whatever order an object was
// read in. A value of any other type, one of the parser's among them, counts as
// nothing.
func ValueSize(value any) int { return addValueSize(0, value, 0) }

// addValueSize adds to size the size of a value that is depth lists and objects
// deep in another. Indentation is counted, since a deep value is mostly that.
func addValueSize(size int, value any, depth int) int {
	switch value := value.(type) {
	case string:
		size += len(value)
	case []any:
		for _, item := range value {
			if size >= MaxValueSize {
				break
			}
			size = addValueSize(size+ValueOverhead+2*depth, item, depth+1)
		}
	case map[string]any:
		for key, item := range value {
			if size >= MaxValueSize {
				break
			}
			size = addValueSize(size+ValueOverhead+2*depth+len(key), item, depth+1)
		}
	}
	return min(size, MaxValueSize)
}
