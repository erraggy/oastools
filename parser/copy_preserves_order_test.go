package parser

import (
	"bytes"
	"testing"
)

// A copy of a result parsed with WithPreserveOrder keeps the source key
// order when it is written. See issue #820.
func TestCopyKeepsSourceKeyOrder(t *testing.T) {
	src := "paths: {}\ninfo:\n  version: \"1\"\n  title: t\nopenapi: 3.0.3\n"
	r, err := ParseWithOptions(WithBytes([]byte(src)), WithPreserveOrder(true))
	if err != nil {
		t.Fatal(err)
	}
	cp := r.Copy()
	if !cp.HasPreservedOrder() {
		t.Errorf("copy reports no preserved order")
	}
	for _, w := range []struct {
		name string
		fn   func(*ParseResult) ([]byte, error)
	}{
		{"yaml", (*ParseResult).MarshalOrderedYAML},
		{"json", (*ParseResult).MarshalOrderedJSON},
	} {
		a, err := w.fn(r)
		if err != nil {
			t.Fatal(err)
		}
		b, err := w.fn(cp)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a, b) {
			t.Errorf("%s: copy wrote different order\noriginal:\n%s\ncopy:\n%s", w.name, a, b)
		}
	}
}

func TestCopyOfUnorderedResultStaysUnordered(t *testing.T) {
	r, err := ParseWithOptions(WithBytes([]byte("openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\n")))
	if err != nil {
		t.Fatal(err)
	}
	if r.Copy().HasPreservedOrder() {
		t.Errorf("copy of an unordered result reports preserved order")
	}
	if (*ParseResult)(nil).Copy() != nil {
		t.Errorf("nil copy should be nil")
	}
}
