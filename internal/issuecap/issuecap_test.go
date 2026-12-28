package issuecap

import (
	"cmp"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type issue struct {
	text string
	seq  int
}

func size(i issue) int { return len(i.text) }

func byText(a, b issue) int { return strings.Compare(a.text, b.text) }

// firstOf is what a Keeper promises: every issue in order, cut off after max
// issues or after the one that brings the size to maxBytes.
func firstOf(all []issue, compare func(a, b issue) int, max, maxBytes int) (kept []issue, omitted int) {
	all = slices.Clone(all)
	if compare != nil {
		slices.SortStableFunc(all, compare)
	}
	bytes := 0
	for i, one := range all {
		kept = append(kept, one)
		bytes += size(one)
		if (max > 0 && len(kept) >= max) || (maxBytes > 0 && bytes >= maxBytes) {
			return kept, len(all) - i - 1
		}
	}
	return kept, 0
}

func randomIssues(r *rand.Rand, n int) []issue {
	all := make([]issue, n)
	for i := range all {
		// Few distinct texts, so that many issues tie, and a long one now and then.
		text := strings.Repeat(string(rune('a'+r.IntN(6))), 1+r.IntN(4))
		if r.IntN(20) == 0 {
			text += strings.Repeat("z", r.IntN(60))
		}
		if r.IntN(40) == 0 {
			// Over any limit the tests set, alone.
			text += strings.Repeat("y", 1000)
		}
		all[i] = issue{text: text, seq: i}
	}
	return all
}

func TestKeeperKeepsTheFirstIssuesInOrder(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for run := range 3000 {
		all := randomIssues(r, r.IntN(60))
		max, maxBytes := r.IntN(8), 0
		if r.IntN(2) == 0 {
			maxBytes = r.IntN(40)
		}
		var compare func(a, b issue) int
		if r.IntN(3) > 0 {
			compare = byText
		}
		want, wantOmitted := firstOf(all, compare, max, maxBytes)

		k := Keeper[issue]{Max: max, MaxBytes: maxBytes, Size: size, Compare: compare}
		var got []issue
		for _, one := range all {
			k.Offer(&got, one)
		}
		omitted := k.Finish(&got)
		if len(want) == 0 {
			require.Empty(t, got, "run %d", run)
		} else {
			require.Equal(t, want, got, "run %d: max %d, maxBytes %d, sorted %v", run, max, maxBytes, compare != nil)
		}
		require.Equal(t, wantOmitted, omitted, "run %d: max %d, maxBytes %d, sorted %v", run, max, maxBytes, compare != nil)
	}
}

func TestKeeperKeepsTheSameIssuesWhateverOrderTheyAreAddedIn(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	all := randomIssues(r, 500)
	// Ties are told apart by nothing a caller can see, so compare the texts.
	texts := func(list []issue) []string {
		out := make([]string, len(list))
		for i, one := range list {
			out[i] = one.text
		}
		return out
	}
	var first []string
	for run := range 50 {
		r.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
		k := Keeper[issue]{Max: 20, MaxBytes: 300, Size: size, Compare: byText}
		var list []issue
		for _, one := range all {
			k.Offer(&list, one)
		}
		omitted := k.Finish(&list)
		got := texts(list)
		assert.Equal(t, len(all)-len(got), omitted)
		if run == 0 {
			first = got
			require.NotEmpty(t, first)
			continue
		}
		require.Equal(t, first, got, "run %d", run)
	}
}

func TestKeeperHoldsNoMoreThanTwiceItsLimits(t *testing.T) {
	newestFirst := func(a, b issue) int { return cmp.Compare(b.seq, a.seq) }
	for _, sorted := range []bool{false, true} {
		k := Keeper[issue]{Max: 100, Size: size}
		if sorted {
			k.Compare = newestFirst
		}
		var list []issue
		most := 0
		for i := range 100_000 {
			// Each sorts before every one kept, the worst case for a sorted Keeper.
			k.Offer(&list, issue{text: "x", seq: i})
			most = max(most, len(list))
		}
		assert.LessOrEqual(t, most, 200, "sorted %v", sorted)
		assert.Equal(t, 99_900, k.Finish(&list), "sorted %v", sorted)
		assert.Len(t, list, 100, "sorted %v", sorted)
	}

	long := strings.Repeat("p", 1000)
	k := Keeper[issue]{MaxBytes: 10_000, Size: size, Compare: newestFirst}
	var list []issue
	most := 0
	for i := range 10_000 {
		k.Offer(&list, issue{text: long, seq: i})
		most = max(most, len(list))
	}
	assert.LessOrEqual(t, most, 20)
	assert.Equal(t, 9_990, k.Finish(&list))
	assert.Len(t, list, 10)
}

func TestKeeperKeepsOneIssueWhateverItsSize(t *testing.T) {
	for _, compare := range []func(a, b issue) int{nil, byText} {
		k := Keeper[issue]{MaxBytes: 10, Size: size, Compare: compare}
		var list []issue
		k.Offer(&list, issue{text: strings.Repeat("a", 500)})
		k.Offer(&list, issue{text: "b"})
		assert.Equal(t, 1, k.Finish(&list))
		require.Len(t, list, 1)
		assert.Len(t, list[0].text, 500)
	}
}

// TestKeeperSortsInBatchesBesideAnIssueOverTheLimit has one issue that is over
// twice the size limit alone. The size of what is kept stays over it after every
// cut, so a cut has to wait for as much again to be added.
func TestKeeperSortsInBatchesBesideAnIssueOverTheLimit(t *testing.T) {
	const count = 9000
	for _, tt := range []struct{ name, giant string }{
		{"first in order", "a"},
		{"in the middle", "m"},
		{"last in order", "z"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := rand.New(rand.NewPCG(5, 6))
			all := make([]issue, 0, 1+count)
			all = append(all, issue{text: tt.giant + strings.Repeat("g", 200_000)})
			for i := range count {
				all = append(all, issue{text: string(rune('b'+r.IntN(24))) + string(rune('a'+r.IntN(26))), seq: i + 1})
			}
			compares := 0
			k := Keeper[issue]{MaxBytes: 100_000, Size: size, Compare: func(a, b issue) int {
				compares++
				return byText(a, b)
			}}
			var list []issue
			for _, one := range all {
				k.Offer(&list, one)
			}
			omitted := k.Finish(&list)
			// A few times n log n, where n is 9,000 and log n is 13.
			assert.Less(t, compares, 5*count*13)

			want, wantOmitted := firstOf(all, byText, 0, 100_000)
			assert.Equal(t, want, list)
			assert.Equal(t, wantOmitted, omitted)
		})
	}
}

func TestKeeperWithNoLimitKeepsEverything(t *testing.T) {
	var k Keeper[issue]
	var list []issue
	for i := range 50_000 {
		k.Offer(&list, issue{seq: i})
	}
	assert.Zero(t, k.Finish(&list))
	require.Len(t, list, 50_000)
	assert.Equal(t, 49_999, list[49_999].seq)

	sorted := Keeper[issue]{Compare: func(a, b issue) int { return cmp.Compare(b.seq, a.seq) }, Size: size}
	list = nil
	for i := range 1000 {
		sorted.Offer(&list, issue{text: "t", seq: i})
	}
	assert.Zero(t, sorted.Finish(&list))
	require.Len(t, list, 1000)
	assert.Equal(t, 999, list[0].seq)
}

func TestKeeperCanBeAddedToAfterFinish(t *testing.T) {
	k := Keeper[issue]{Max: 2, Compare: byText}
	var list []issue
	k.Offer(&list, issue{text: "c"})
	k.Offer(&list, issue{text: "d"})
	assert.Zero(t, k.Finish(&list))
	require.Len(t, list, 2)
	k.Offer(&list, issue{text: "a"})
	k.Offer(&list, issue{text: "e"})
	assert.Equal(t, 2, k.Finish(&list))
	require.Len(t, list, 2)
	assert.Equal(t, "a", list[0].text)
	assert.Equal(t, "c", list[1].text)
}

func TestWantsCountsWhatItRefuses(t *testing.T) {
	k := Keeper[issue]{Max: 1}
	var list []issue
	require.True(t, k.Wants(issue{text: "a"}))
	k.Add(&list, issue{text: "a"})
	assert.False(t, k.Wants(issue{text: "b"}))
	assert.False(t, k.Wants(issue{text: "c"}))
	assert.Equal(t, 2, k.Finish(&list))
	assert.Len(t, list, 1)
}

func TestLimit(t *testing.T) {
	assert.Equal(t, 7, Limit(0, 7))
	assert.Equal(t, 0, Limit(-1, 7))
	assert.Equal(t, 3, Limit(3, 7))
}

// TestACallerMayOmitWhatSortsAfterTheLast keeps the same issues, and counts the
// same number, for a caller that asks Last and never builds an issue past it.
func TestACallerMayOmitWhatSortsAfterTheLast(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	spared := 0
	for range 1000 {
		all := randomIssues(r, r.IntN(60))
		max := 1 + r.IntN(8)
		want, wantOmitted := firstOf(all, byText, max, 0)

		k := Keeper[issue]{Max: max, Size: size, Compare: byText}
		var kept []issue
		for _, one := range all {
			if last, cut := k.Last(); cut && one.text > last.text {
				k.Omit()
				spared++
				continue
			}
			k.Offer(&kept, one)
		}
		omitted := k.Finish(&kept)
		require.Equal(t, want, kept)
		require.Equal(t, wantOmitted, omitted)
	}
	assert.Positive(t, spared)
}
