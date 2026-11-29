package paramutil

import "github.com/erraggy/oastools/internal/httputil"

// Identity is what two parameters must share to be the same parameter: a
// parameter is unique by its name and location. A header parameter's name is
// compared as HTTP compares it, so `X-Trace` and `x-trace` are one parameter in
// every version; the names of the other locations are case-sensitive.
func Identity(name, in string) string {
	if in == "header" {
		name = httputil.HeaderKey(name)
	}
	return in + ":" + name
}
