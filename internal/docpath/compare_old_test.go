package docpath

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Temporary: the three writers this package replaces, copied verbatim, so the
// new one can be compared with each over the same pushes.

type schemaStep struct {
	keyword string
	name    string
	named   bool
	index   int
}

type schemaTrail []schemaStep

func (t schemaTrail) path(base string) string {
	var b strings.Builder
	b.WriteString(base)
	for _, step := range t {
		b.WriteByte('.')
		b.WriteString(step.keyword)
		if step.named {
			b.WriteByte('.')
			b.WriteString(step.name)
		} else {
			b.WriteString(oldIndexSuffix(step.index))
		}
	}
	return b.String()
}

// oldIndexSuffix is schemautil.IndexSuffix as it was written before it called
// this package.
func oldIndexSuffix(i int) string {
	if i == -1 {
		return ""
	}
	return "[" + strconv.Itoa(i) + "]"
}

type gateSeg struct {
	name  string
	index int
}

func gateString(segs []gateSeg) string {
	var b strings.Builder
	for i, s := range segs {
		if i > 0 {
			b.WriteByte('.')
		}
		b.WriteString(s.name)
		if s.index >= 0 {
			b.WriteByte('[')
			b.WriteString(strconv.Itoa(s.index))
			b.WriteByte(']')
		}
	}
	return b.String()
}

var words = []string{"", "properties", "a.b", "/pets/{id}", "200", "x-y", "$defs", "é", "~1"}

func TestCompareWithOldWriters(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	word := func() string { return words[r.IntN(len(words))] }
	index := func() int {
		switch r.IntN(4) {
		case 0:
			return -1
		case 1:
			return r.IntN(10)
		case 2:
			return r.IntN(100000)
		default:
			return r.IntN(1 << 40)
		}
	}
	for range 20000 {
		n := r.IntN(14)
		var conv schemaTrail
		var gate []gateSeg
		var join []string
		var pc, pg, pj Path
		for range n {
			// converter
			if r.IntN(2) == 0 {
				k, nm := word(), word()
				conv = append(conv, schemaStep{keyword: k, name: nm, named: true})
				pc.Child(k, nm)
			} else {
				k, i := word(), index()
				conv = append(conv, schemaStep{keyword: k, index: i})
				if i < 0 {
					if r.IntN(2) == 0 {
						pc.Field(k)
					} else {
						pc.At(k, i)
					}
				} else {
					pc.At(k, i)
				}
			}
			// validator
			switch r.IntN(3) {
			case 0:
				w := word()
				gate = append(gate, gateSeg{name: w, index: -1})
				pg.Field(w)
			case 1:
				w := word()
				gate = append(gate, gateSeg{name: w, index: -1})
				pg.Key(w)
			default:
				w, i := word(), max(index(), 0)
				gate = append(gate, gateSeg{name: w, index: i})
				pg.At(w, i)
			}
			// joiner
			switch r.IntN(3) {
			case 0:
				w := word()
				join = append(join, w)
				pj.Field(w)
			case 1:
				w := word()
				join = append(join, w)
				pj.Key(w)
			default:
				i := max(index(), 0)
				join = append(join, "["+strconv.Itoa(i)+"]")
				pj.At("", i)
			}
		}
		base := word()
		require.Equal(t, conv.path(base), pc.Under(base))
		require.Equal(t, gateString(gate), pg.String())
		require.Equal(t, strings.Join(join, "."), pj.String())
	}
}
