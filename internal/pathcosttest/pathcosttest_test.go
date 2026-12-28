package pathcosttest

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDocumentRepeatsMarkedLinesAndNamesTheLongOne(t *testing.T) {
	doc := Document(`paths:
  /LONG:
    parameters:
      - name: pEACH
    get: {}
`, "pets", 3)
	assert.Equal(t, `paths:
  /pets:
    parameters:
      - name: p0
      - name: p1
      - name: p2
    get: {}
`, string(doc))
}

var kept []string

func TestCheckFailsForANameCopiedAtEveryNode(t *testing.T) {
	template := `LONG
EACH
`
	perNode := func(doc []byte) func() {
		lines := strings.Split(string(doc), "\n")
		return func() {
			kept = kept[:0]
			for _, line := range lines[1:] {
				kept = append(kept, lines[0]+"."+line)
			}
		}
	}
	once := func(doc []byte) func() {
		lines := strings.Split(string(doc), "\n")
		return func() {
			kept = append(kept[:0], lines[0]+"."+lines[1])
		}
	}
	var failing recorded
	check(&failing, template, Copies, false, perNode)
	assert.Equal(t, recorded{errors: 1}, failing, "a copy of the name for each node passed the check")
	Check(t, template, 0, once)
}

func TestCheckRunsOnceAndMeasuresNothingInARaceBuild(t *testing.T) {
	var docs []string
	runs := 0
	var got recorded
	check(&got, `LONG EACH
`, 0, true, func(doc []byte) func() {
		docs = append(docs, string(doc))
		return func() {
			runs++
			kept = append(kept[:0], strings.Repeat("a", Count*NameLen))
		}
	})
	assert.Equal(t, recorded{}, got)
	assert.Equal(t, []string{string(Document(`LONG EACH
`, "s", Count))}, docs)
	assert.Equal(t, 1, runs)
}

// recorded counts what a check reports.
type recorded struct{ errors, stops int }

func (r *recorded) Errorf(string, ...any) { r.errors++ }
func (r *recorded) FailNow()              { r.stops++ }
