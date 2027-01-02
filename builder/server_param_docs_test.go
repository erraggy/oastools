package builder

import (
	"os/exec"
	"strings"
	"testing"
)

func TestRequestParameterDocs(t *testing.T) {
	query := []string{"r.URL.Query()", "?f%5Ba%5D=1&n=2&n=3", `QueryParams["f[a]"] == "1"`, `[]string{"2", "3"}`}
	for _, tc := range []struct {
		symbol string
		terms  []string
	}{
		{"WithoutValidation", append(query, "HeaderParams and CookieParams are empty")},
		{"Request.QueryParams", query},
		{"Request.HeaderParams", []string{"empty", "req.HTTPRequest.Header"}},
		{"Request.CookieParams", []string{"empty", "req.HTTPRequest.Cookie(name)"}},
	} {
		t.Run(tc.symbol, func(t *testing.T) {
			out, err := exec.Command("go", "doc", ".", tc.symbol).CombinedOutput()
			if err != nil {
				t.Fatalf("go doc: %v\n%s", err, out)
			}
			doc := strings.Join(strings.Fields(string(out)), " ")
			for _, term := range tc.terms {
				if !strings.Contains(doc, term) {
					t.Errorf("GoDoc for %s is missing %q", tc.symbol, term)
				}
			}
		})
	}
}
