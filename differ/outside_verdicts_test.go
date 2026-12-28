package differ

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/maputil"
)

// outsideCase is a pair of schemas in testdata/outside/cases.json. Old and New hold
// schemas by name: S is the one compared, and REF stands for the start of a reference
// to another.
type outsideCase struct {
	Name, Kind, Draft string
	// NewDraft is the draft of the new document where that is not Draft. JSON Schema says
	// nothing of a document changing its version, so only a "spec rule" has one.
	NewDraft string `json:"new_draft"`
	// OldVersions are the versions of the old document the case speaks of, where those are
	// not all that go by Draft. Note says why.
	OldVersions []string `json:"old_versions"`
	Old, New    map[string]json.RawMessage
	Values      []json.RawMessage
	// Sentences holds what the specification says of a "spec rule", by its version, and
	// Grades the grade that follows for a schema used in a request, in a response and in
	// both. Note says why a use has no grade there. A "verdict" states grades where no
	// value shows one, since the two schemas accept alike what is sent that way.
	Sentences, Grades map[string]string
	Note              string
}

// outsideVerdict says whether the two schemas of a case accept a value.
type outsideVerdict struct {
	Value    json.RawMessage
	Old, New bool
}

// outsideVersions are the OAS versions whose schemas are read by the rules of a draft.
var outsideVersions = map[string][]string{
	"draft4":  {"2.0", "3.0.3"},
	"2020-12": {"3.1.0", "3.2.0"},
}

var outsideUses = map[string][]string{"request": {"sent"}, "response": {"received"}, "both": {"sent", "received"}}

// doc is a document of the given version whose schemas are the given ones.
func (c outsideCase) doc(t *testing.T, version string, schemas map[string]json.RawMessage, use string) string {
	t.Helper()
	compact := func(name string) string {
		var line bytes.Buffer
		require.NoError(t, json.Compact(&line, schemas[name]))
		return line.String()
	}
	var more strings.Builder
	for _, name := range maputil.SortedKeys(schemas) {
		if name != "S" {
			more.WriteString(name + ": " + compact(name) + "\n")
		}
	}
	return versionDoc(version, compact("S"), more.String(), outsideUses[use]...)
}

// grade returns the gravest grade of the changes the differ reports for the case. Between
// OAS 2.0 and 3.x those under the schemas alone count: a request body and a body parameter
// take each other's place there, which is an error whatever the schemas are.
func (c outsideCase) grade(t *testing.T, from, to, use string) string {
	t.Helper()
	result := diffCaseSpecs(t, c.doc(t, from, c.Old, use), c.doc(t, to, c.New, use))
	gravest, compared := SeverityInfo, false
	for _, change := range result.Changes {
		if (from == "2.0") == (to == "2.0") || strings.HasPrefix(change.Path, schemasPath(from)) {
			gravest, compared = graver(gravest, change.Severity), true
		}
	}
	require.True(t, compared, "nothing is reported for a schema used in %s", use)
	return gravest.String()
}

// The grades are held to the verdicts of a JSON Schema validator that is not part of
// this module, recorded by `make outside-record`. A value only the old schema accepts
// is one a client may send and have refused, and a value only the new one accepts is
// one it may receive and not expect, so either is an error where the schema is used
// that way. Where OpenAPI gives a keyword a meaning JSON Schema does not, a case
// states the grade that follows from the specification.
func TestDiffAgreesWithOutsideVerdicts(t *testing.T) {
	const casesPath, verdictsPath, scriptPath = "testdata/outside/cases.json", "testdata/outside/verdicts.json", "../scripts/outside-verdicts.py"
	digest := func(data []byte) string {
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	decode := func(path string, into any) []byte {
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		require.NoError(t, decoder.Decode(into), path)
		return raw
	}
	var table struct{ Cases []outsideCase }
	var recorded struct {
		CasesSHA256    string `json:"cases_sha256"`
		ScriptSHA256   string `json:"script_sha256"`
		VerdictsSHA256 string `json:"verdicts_sha256"`
		JSONSchema     string `json:"jsonschema"`
		Verdicts       json.RawMessage
	}
	cases := decode(casesPath, &table)
	decode(verdictsPath, &recorded)
	script, err := os.ReadFile(scriptPath)
	require.NoError(t, err)
	const again = "%s has changed since %s was recorded: run make outside-record"
	require.Equal(t, digest(cases), recorded.CasesSHA256, again, casesPath, verdictsPath)
	require.Equal(t, digest(script), recorded.ScriptSHA256, again, scriptPath, verdictsPath)
	require.Contains(t, string(script), `JSONSCHEMA_VERSION = "`+recorded.JSONSchema+`"`, again, scriptPath, verdictsPath)
	var written bytes.Buffer
	require.NoError(t, json.Compact(&written, recorded.Verdicts))
	require.Equal(t, digest(written.Bytes()), recorded.VerdictsSHA256, "%s is not as it was recorded: run make outside-record", verdictsPath)
	var judged map[string]map[string][]outsideVerdict
	require.NoError(t, json.Unmarshal(recorded.Verdicts, &judged))
	require.NotEmpty(t, table.Cases)

	for _, c := range table.Cases {
		require.NotEmpty(t, outsideVersions[c.Draft], "%s: no OAS version uses the draft %q", c.Name, c.Draft)
		olds := outsideVersions[c.Draft]
		if len(c.OldVersions) > 0 {
			require.Subset(t, olds, c.OldVersions, c.Name)
			require.NotEmpty(t, c.Note, "%s: a version is left out and the case does not say why", c.Name)
			olds = c.OldVersions
		}
		var pairs [][2]string
		for _, from := range olds {
			if c.NewDraft == "" {
				pairs = append(pairs, [2]string{from, from})
				continue
			}
			require.Equal(t, "spec rule", c.Kind, c.Name)
			require.NotEmpty(t, outsideVersions[c.NewDraft], "%s: no OAS version uses the draft %q", c.Name, c.NewDraft)
			for _, to := range outsideVersions[c.NewDraft] {
				pairs = append(pairs, [2]string{from, to})
			}
		}
		for _, pair := range pairs {
			from, to := pair[0], pair[1]
			t.Run(c.Kind+" "+c.Name+" from "+from+" to "+to, func(t *testing.T) {
				switch c.Kind {
				case "verdict":
					verdicts := judged[c.Draft][c.Name]
					require.Len(t, verdicts, len(c.Values))
					breaks := make(map[string]string) // by use, the first value that shows it
					for i, v := range verdicts {
						require.JSONEq(t, string(c.Values[i]), string(v.Value))
						if v.Old == v.New {
							continue
						}
						use := "request"
						if v.New {
							use = "response"
						}
						for _, use := range []string{use, "both"} {
							if breaks[use] == "" {
								breaks[use] = string(v.Value)
							}
						}
					}
					if len(c.Grades) == 0 {
						require.NotEmpty(t, breaks, "no value tells the two schemas apart, so the case checks nothing")
					}
					for _, use := range maputil.SortedKeys(breaks) {
						assert.Equal(t, "error", c.grade(t, from, to, use), "used in %s, where %s is judged differently", use, breaks[use])
					}
					for _, use := range maputil.SortedKeys(c.Grades) {
						require.Contains(t, outsideUses, use)
						assert.Equal(t, c.Grades[use], c.grade(t, from, to, use), "used in %s", use)
					}
				case "spec rule":
					for _, version := range pair {
						stated := false
						for in, sentence := range c.Sentences {
							stated = stated || strings.HasPrefix(in, version[:len("3.0")]) && sentence != ""
						}
						require.True(t, stated, "no sentence of the specification at %s", version)
					}
					require.NotEmpty(t, c.Grades)
					if len(c.Grades) < len(outsideUses) {
						require.NotEmpty(t, c.Note, "a use has no grade and the case does not say why")
					}
					for _, use := range maputil.SortedKeys(c.Grades) {
						require.Contains(t, outsideUses, use)
						assert.Equal(t, c.Grades[use], c.grade(t, from, to, use), "used in %s", use)
					}
				default:
					require.Fail(t, "unknown kind of case", c.Kind)
				}
			})
		}
	}
}
