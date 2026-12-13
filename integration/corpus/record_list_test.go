package corpus

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// maxListLines is the longest message list a record writes in full, and the
// most message kinds an abridged list names.
const maxListLines = 40

// message is one line of a record's message list.
type message struct {
	head string // severity, fix type or change type
	path string // dot-joined location, empty when the message has none
	text string
}

// line spells the message as `<head> <path>: <text>`, or `<head>: <text>`
// without a path, on one line.
func (m message) line() string {
	return m.spell(m.path, m.text)
}

// kind is the line with every quoted span replaced by '_' and the path cut to
// kindPath.
func (m message) kind() string {
	return m.spell(kindPath(m.path), quotedSpan.ReplaceAllString(m.text, "'_'"))
}

var listIndex = regexp.MustCompile(`\[\d+\]`)

// kindPath is the path's first segment with its list index emptied: the rest
// of a path names the document's own keys.
func kindPath(path string) string {
	return listIndex.ReplaceAllString(firstSegments(path, 1), "[]")
}

func (m message) spell(path, text string) string {
	var b strings.Builder
	b.WriteString(oneLine(m.head))
	if path != "" {
		b.WriteString(" ")
		b.WriteString(oneLine(path))
	}
	b.WriteString(": ")
	b.WriteString(oneLine(text))
	return b.String()
}

// quotedSpan matches a single-quoted or double-quoted span.
var quotedSpan = regexp.MustCompile(`'[^'\n]*'|"[^"\n]*"`)

// oneLine escapes line breaks so a message stays on one record line.
func oneLine(s string) string {
	return strings.NewReplacer("\r", `\r`, "\n", `\n`).Replace(s)
}

// firstSegments returns path up to its n-th dot.
func firstSegments(path string, n int) string {
	at := 0
	for range n {
		i := strings.IndexByte(path[at:], '.')
		if i < 0 {
			return path
		}
		at += i + 1
	}
	return path[:at-1]
}

// listLines returns the sorted message lines when there are at most
// maxListLines of them. A longer list becomes its total, one line per message
// kind with its count (most frequent first, at most maxListLines kinds), and
// the sha256 of the full sorted list.
func listLines(msgs []message) []string {
	lines := messageLines(msgs)
	if len(lines) <= maxListLines {
		return lines
	}

	counts := make(map[string]int)
	for _, m := range msgs {
		counts[m.kind()]++
	}
	type kindCount struct {
		kind  string
		count int
	}
	kinds := make([]kindCount, 0, len(counts))
	for k, c := range counts {
		kinds = append(kinds, kindCount{k, c})
	}
	slices.SortFunc(kinds, func(a, b kindCount) int {
		return cmp.Or(cmp.Compare(b.count, a.count), cmp.Compare(a.kind, b.kind))
	})

	out := make([]string, 0, min(len(kinds), maxListLines)+3)
	out = append(out, fmt.Sprintf("messages %d  kinds %d", len(lines), len(kinds)))
	for _, k := range kinds[:min(len(kinds), maxListLines)] {
		out = append(out, fmt.Sprintf("%d x %s", k.count, k.kind))
	}
	if len(kinds) > maxListLines {
		out = append(out, fmt.Sprintf("... and %d more kinds", len(kinds)-maxListLines))
	}
	return append(out, "sha256 "+linesSHA256(lines))
}

// messageLines returns every message line, sorted.
func messageLines(msgs []message) []string {
	lines := make([]string, len(msgs))
	for i, m := range msgs {
		lines[i] = m.line()
	}
	slices.Sort(lines)
	return lines
}

// linesSHA256 is the hex sha256 of lines, each ended by a newline.
func linesSHA256(lines []string) string {
	h := sha256.New()
	for _, l := range lines {
		h.Write([]byte(l))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestListLines(t *testing.T) {
	numbered := func(n int, head string) []message {
		msgs := make([]message, n)
		for i := range msgs {
			msgs[i] = message{head: head, path: fmt.Sprintf("paths./pets.get.parameters.%02d", i), text: fmt.Sprintf("bad value '%d'", i)}
		}
		return msgs
	}
	distinct := func(n int) []message {
		msgs := make([]message, n)
		for i := range msgs {
			msgs[i] = message{head: "warning", path: "info", text: fmt.Sprintf("problem %02d", i)}
		}
		return msgs
	}
	sortedLines := func(msgs []message) []string {
		lines := make([]string, len(msgs))
		for i, m := range msgs {
			lines[i] = m.line()
		}
		slices.Sort(lines)
		return lines
	}

	tests := []struct {
		name string
		msgs []message
		want []string
	}{
		{
			name: "empty",
			msgs: nil,
			want: []string{},
		},
		{
			name: "sorted, path optional, line breaks escaped",
			msgs: []message{
				{head: "warning", path: "paths./b", text: "second"},
				{head: "error", text: "no path\nsecond line"},
				{head: "warning", path: "paths./a", text: "first"},
			},
			want: []string{
				`error: no path\nsecond line`,
				"warning paths./a: first",
				"warning paths./b: second",
			},
		},
		{
			name: "exactly forty stay whole",
			msgs: numbered(40, "error"),
			want: sortedLines(numbered(40, "error")),
		},
		{
			name: "forty one are abridged, quoted spans and paths folded",
			msgs: numbered(41, "error"),
			want: []string{
				"messages 41  kinds 1",
				"41 x error paths: bad value '_'",
				"sha256 " + linesSHA256(sortedLines(numbered(41, "error"))),
			},
		},
		{
			name: "double quotes folded, count then text order",
			msgs: append(numbered(30, "warning"), append(numbered(11, "error"),
				message{head: "info", path: "components", text: `name "x" and "y"`})...),
			want: []string{
				"messages 42  kinds 3",
				"30 x warning paths: bad value '_'",
				"11 x error paths: bad value '_'",
				"1 x info components: name '_' and '_'",
				"sha256 " + linesSHA256(sortedLines(append(numbered(30, "warning"), append(numbered(11, "error"),
					message{head: "info", path: "components", text: `name "x" and "y"`})...))),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, listLines(tt.msgs))
		})
	}

	t.Run("kinds capped", func(t *testing.T) {
		got := listLines(distinct(45))
		assert.Len(t, got, 1+maxListLines+2)
		assert.Equal(t, "messages 45  kinds 45", got[0])
		assert.Equal(t, "1 x warning info: problem 00", got[1])
		assert.Equal(t, "1 x warning info: problem 39", got[maxListLines])
		assert.Equal(t, "... and 5 more kinds", got[maxListLines+1])
		assert.Equal(t, "sha256 "+linesSHA256(sortedLines(distinct(45))), got[maxListLines+2])
	})
}

func TestFirstSegments(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{"", ""},
		{"info", "info"},
		{"paths./pets", "paths./pets"},
		{"paths./pets.get.responses", "paths./pets"},
		{"paths./v1.0/users.get", "paths./v1"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, firstSegments(tt.path, 2), tt.path)
	}
}

func TestKindPath(t *testing.T) {
	tests := []struct{ path, want string }{
		{"components.schemas.Pet.properties.id", "components"},
		{"paths./pets/{id}.get.responses", "paths"},
		{"webhooks.newPet.post", "webhooks"},
		{"security[3].bearerAuth", "security[]"},
		{"definitions.Pet.properties.id", "definitions"},
		{"tags[12].kind", "tags[]"},
		{"document", "document"},
		{"", ""},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, kindPath(tt.path), tt.path)
	}
}
