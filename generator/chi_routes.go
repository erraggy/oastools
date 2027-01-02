package generator

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/stringutil"
)

// chiReadsOtherwise says what in a path chi reads otherwise than the document
// does, or "" for a path it reads alike. To the document a parameter is the text
// from a "{" to the next "}" and everything else is text. Chi also reads a "*"
// outside a parameter as a wildcard for the rest of the path, the text after a
// ":" in a parameter as a pattern its value has to match, and a "{" in a
// parameter as part of the name, up to the "}" that closes both. It has no way
// to write any of them as text, and it panics for a parameter that is not
// closed.
func chiReadsOtherwise(path string) string {
	for {
		text, rest, found := strings.Cut(path, "{")
		if strings.Contains(text, "*") {
			return `a "*" outside a parameter, which chi reads as a wildcard`
		}
		if !found {
			return ""
		}
		name, after, closed := strings.Cut(rest, "}")
		switch {
		case !closed:
			return "a parameter that is not closed"
		case strings.Contains(name, "{"):
			return `a "{" in a parameter, which chi reads as part of its name`
		case strings.Contains(name, ":"):
			return `a ":" in a parameter, which chi reads as the beginning of a pattern`
		}
		path = after
	}
}

// refusedChiRoutes is how many paths the refusal of a document names.
const refusedChiRoutes = 5

// rejectChiRoutes refuses a document with a path that chi reads otherwise than
// the document does. Such a path cannot be left out with a warning, as a base
// path is: its requests would run whatever other route fits them, /{a}/{b} for
// a path /files/*, which is another operation than the one the document names
// and the one a request is validated against.
func (ctx *serverRouterContext) rejectChiRoutes() error {
	// A path is named once however many operations it has.
	faults := make(map[string]string)
	for o := range ctx.operations.named() {
		faults[o.path] = chiReadsOtherwise(o.path)
	}
	var found []string
	count := 0
	for _, path := range maputil.SortedKeys(faults) {
		why := faults[path]
		if why == "" {
			continue
		}
		if count++; count <= refusedChiRoutes {
			found = append(found, stringutil.QuotedPath(path)+" holds "+why)
		}
	}
	if count == 0 {
		return nil
	}
	more := ""
	if count > refusedChiRoutes {
		more = " (and " + strconv.Itoa(count-refusedChiRoutes) + " more)"
	}
	return fmt.Errorf("a chi router reads a path otherwise than the document does, so it cannot serve it: %s%s",
		strings.Join(found, "; "), more)
}
