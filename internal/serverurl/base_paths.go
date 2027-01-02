package serverurl

import (
	"net/url"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

const (
	// maxCombinations is how many combinations of variable values are read for
	// one document, beyond the first one of each server: the values of several
	// variables multiply.
	maxCombinations = 1000
	// maxURL is the longest url, as written and with its variables replaced,
	// whose path is read. Few servers take a longer request line.
	maxURL = 8 << 10
	// maxText is how much text is read for one document, of urls and of the values
	// of their variables. A YAML alias writes one server again in a few bytes, so
	// the size of the document is no limit.
	maxText = 16 << 20
)

// readLimits is what may still be read for one document.
type readLimits struct{ combinations, text int }

// BasePaths is where a document says its paths are served: the prefixes that
// come before a path of the document in the path of a request. Each is spelled
// as a request's decoded path spells it and has no trailing slash, so it is ""
// for a path served at the root.
//
// A list of servers that names no base path that can be known gives "". That is
// an empty list, and one whose every url is relative to where the document is
// served ("v1"), cannot be read, uses a variable with no value, or is past the
// limits above.
type BasePaths struct {
	all        []string
	root       []string
	items      map[string][]string
	operations map[*parser.Operation][]string
	// served holds, for a path with an operation in operations, each list of base
	// paths that one of its operations is served under.
	served map[string][][]string
}

// OAS2BasePaths reads the basePath of an OAS 2.0 document.
func OAS2BasePaths(doc *parser.OAS2Document) *BasePaths {
	root := []string{""}
	if doc != nil {
		if base, ok := cleanBasePath(doc.BasePath); ok {
			root[0] = base
		}
	}
	return &BasePaths{all: root, root: root}
}

// OAS3BasePaths reads the servers of an OAS 3.x document, and those of its path
// items and operations, which replace the ones around them.
func OAS3BasePaths(doc *parser.OAS3Document) *BasePaths {
	if doc == nil {
		return OAS2BasePaths(nil)
	}
	b := &BasePaths{}
	left := &readLimits{maxCombinations, maxText}
	// Many paths can hold one list, as those whose $ref names one path item do
	// in the generator's view of a document.
	type list struct {
		first **parser.Server
		size  int
	}
	done := make(map[list][]string)
	// A YAML alias writes one list many times, so equal ones are kept once.
	kept := make(map[string][]string)
	read := func(servers []*parser.Server) []string {
		var key list
		if len(servers) > 0 {
			key = list{&servers[0], len(servers)}
			if bases, ok := done[key]; ok {
				return bases
			}
		}
		var bases []string
		seen := make(map[string]bool, 1)
		add := func(base string) {
			if !seen[base] {
				seen[base] = true
				bases = append(bases, base)
			}
		}
		for _, server := range servers {
			if server != nil {
				readBasePaths(server, left, add)
			}
		}
		if len(bases) == 0 {
			bases = []string{""}
		}
		text := strings.Join(bases, "\n")
		if same, ok := kept[text]; ok && slices.Equal(same, bases) {
			done[key] = same
			return same
		}
		kept[text] = bases
		b.all = append(b.all, bases...)
		done[key] = bases
		return bases
	}

	b.root = read(doc.Servers)
	// A document built in Go may name no version, and has every field it holds.
	version := doc.OASVersion
	if version == parser.Unknown {
		version = parser.OASVersion320
	}
	// Sorted, since the limit decides which combinations are read.
	for _, template := range maputil.SortedKeys(doc.Paths) {
		item := doc.Paths[template]
		if item == nil {
			continue
		}
		if len(item.Servers) > 0 {
			if b.items == nil {
				b.items = make(map[string][]string)
			}
			b.items[template] = read(item.Servers)
		}
		own := false
		operations := parser.GetOperations(item, version)
		for _, method := range maputil.SortedKeys(operations) {
			op := operations[method]
			if op == nil || len(op.Servers) == 0 {
				continue
			}
			if b.operations == nil {
				b.operations = make(map[*parser.Operation][]string)
			}
			b.operations[op] = read(op.Servers)
			own = true
		}
		if own {
			if b.served == nil {
				b.served = make(map[string][][]string)
			}
			b.served[template] = b.listsOf(template, operations)
		}
	}

	slices.SortFunc(b.all, func(x, y string) int {
		if len(x) != len(y) {
			return len(y) - len(x)
		}
		return strings.Compare(x, y)
	})
	b.all = slices.Compact(b.all)
	return b
}

// All returns each base path of the document once, the longest first. The
// caller must not change it.
func (b *BasePaths) All() []string { return b.all }

// Root returns the base paths of the document's own servers. The caller must not
// change it.
func (b *BasePaths) Root() []string { return b.root }

// Of returns the base paths an operation is served under, or its path item for
// a nil operation: those of its own servers, else of the path item's, else of
// the document's, which own is false for. The caller must not change them.
func (b *BasePaths) Of(template string, op *parser.Operation) (bases []string, own bool) {
	if bases, own = b.operations[op]; own {
		return bases, true
	}
	if bases, own = b.items[template]; own {
		return bases, true
	}
	return b.root, false
}

// ServesAny reports whether an operation with servers of its own, or one beside
// it on the same path, is served under base. own is false for a path none of
// whose operations has servers of its own, which is served where Of says.
func (b *BasePaths) ServesAny(template, base string) (served, own bool) {
	lists, own := b.served[template]
	return slices.ContainsFunc(lists, func(bases []string) bool { return slices.Contains(bases, base) }), own
}

// listsOf returns each list of base paths the operations of a path are served
// under, once however many operations share it.
func (b *BasePaths) listsOf(template string, operations map[string]*parser.Operation) [][]string {
	var lists [][]string
	seen := make(map[*string]bool, 2)
	for _, method := range maputil.SortedKeys(operations) {
		if op := operations[method]; op != nil {
			if bases, _ := b.Of(template, op); !seen[&bases[0]] {
				seen[&bases[0]] = true
				lists = append(lists, bases)
			}
		}
	}
	return lists
}

// cleanBasePath returns the path of a server as a request's decoded path spells
// it, without its trailing slashes. ok is false for a path that cannot be
// decoded, or that is relative to where the document is served.
func cleanBasePath(path string) (base string, ok bool) {
	if path != "" && path[0] != '/' {
		return "", false
	}
	decoded, err := url.PathUnescape(path)
	if err != nil {
		return "", false
	}
	return strings.TrimRight(decoded, "/"), true
}

// choice is a server variable and the values it may take, at being the one now
// read.
type choice struct {
	name   string
	values []string
	at     int
}

// readBasePaths calls found with each base path server has, for the values its
// variables may take: the default, then the rest of each enum. It may find one
// more than once. A variable with no enum is read at its default alone, since any
// value may stand for it. It stops where left is used up: the first combination
// counts for its text alone.
func readBasePaths(server *parser.Server, left *readLimits, found func(base string)) {
	// chosen holds each variable at the value now read.
	chosen := make(map[string]parser.ServerVariable)
	current := &parser.Server{URL: server.URL, Variables: chosen}
	// read reports whether the url has a base path as it now stands.
	read := func() bool {
		expanded, _, ok := expandWithin(current, maxURL)
		left.text -= len(server.URL) + len(expanded)
		if !ok {
			return false
		}
		prefix, err := Split(expanded)
		if err != nil {
			return false
		}
		base, ok := cleanBasePath(prefix.Path)
		if ok {
			found(base)
		}
		return ok
	}
	if len(server.URL) > maxURL || left.text <= 0 {
		return
	}
	if !strings.Contains(server.URL, "{") {
		read()
		return
	}

	left.text -= len(server.URL)

	// location is the url without its query and fragment, and the values of the
	// variables from byte pathFrom of it on can change the path.
	masked := maskVariables(server.URL)
	location := server.URL
	if end := strings.IndexAny(masked, "?#"); end >= 0 {
		location = server.URL[:end]
	}
	pathFrom := min(pathStart(masked), len(location))

	// The variables are looked up by the names the url holds, which is read once:
	// a document can declare any number of others.
	places := namesIn(server.URL, len(location))
	var choices []choice
	for _, name := range maputil.SortedKeys(places) {
		variable, declared := server.Variables[name]
		values := valuesOf(variable, left)
		if !declared || len(values) == 0 {
			return // Split refuses the braces of a name left as written
		}
		chosen[name] = parser.ServerVariable{Default: values[0]}
		if first := places[name].first; first < pathFrom && slices.ContainsFunc(values, reachesPath) {
			pathFrom = first
		}
		if len(values) > 1 {
			choices = append(choices, choice{name: name, values: values})
		}
	}

	var others, inPath []choice
	for _, c := range choices {
		if places[c.name].last >= pathFrom {
			inPath = append(inPath, c)
		} else {
			others = append(others, c)
		}
	}
	// next gives a list its next combination, counted up from the last variable,
	// and reports false when that is the first one again.
	next := func(choices []choice) bool {
		for i := len(choices) - 1; i >= 0; i-- {
			c := &choices[i]
			c.at = (c.at + 1) % len(c.values)
			chosen[c.name] = parser.ServerVariable{Default: c.values[c.at]}
			if c.at > 0 {
				return true
			}
		}
		return false
	}
	otherCombinations := 1
	for _, c := range others {
		otherCombinations = min(otherCombinations*len(c.values), maxCombinations+1)
	}

	// The other variables keep the values they have for as long as those make a
	// url that can be read: a default host may be no more than a hint to the
	// reader.
	for {
		for n := 1; !read() && n < otherCombinations; n++ {
			if !left.another() {
				return
			}
			next(others)
		}
		if !next(inPath) || !left.another() {
			return
		}
	}
}

// another counts one more combination, and reports false when none is left.
func (l *readLimits) another() bool {
	if l.combinations == 0 || l.text <= 0 {
		return false
	}
	l.combinations--
	return true
}

// valuesOf returns each value a server variable may take once, its default
// first. It leaves out one that is too long for a url, which counts for one byte
// of what may be read.
func valuesOf(variable parser.ServerVariable, left *readLimits) []string {
	var values []string
	seen := make(map[string]bool)
	add := func(value string) {
		left.text--
		if len(value) > maxURL {
			return
		}
		left.text -= len(value)
		if !seen[value] {
			seen[value] = true
			values = append(values, value)
		}
	}
	if variable.HasDefault() && left.text > 0 {
		add(variable.Default)
	}
	for _, value := range variable.Enum {
		if left.text <= 0 {
			break
		}
		add(value)
	}
	return values
}

// place is where a url holds a variable's name for the first and the last time.
type place struct{ first, last int }

// namesIn returns the names that url holds in braces. Those it holds from byte end
// on alone have a first place after every byte of it, and a last one before.
func namesIn(url string, end int) map[string]place {
	places := make(map[string]place)
	for at := 0; ; {
		open := strings.IndexByte(url[at:], '{')
		if open < 0 {
			return places
		}
		at += open
		length := strings.IndexByte(url[at:], '}')
		if length < 0 {
			return places
		}
		name := url[at+1 : at+length]
		p, seen := places[name]
		if !seen {
			p = place{first: len(url), last: -1}
		}
		if at < end {
			p = place{first: min(p.first, at), last: at}
		}
		places[name] = p
		at += length + 1
	}
}
