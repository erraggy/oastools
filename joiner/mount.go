package joiner

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/serverurl"
	"github.com/erraggy/oastools/internal/severity"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// mount.go keeps every operation of a join at the URL its own document serves
// it at. A path key is only the end of that URL: the start is the basePath, host
// and schemes of an OAS 2.0 document and the servers of an OAS 3.x one. Where
// the documents disagree about the start, each source is replaced, before the
// merge, by a view of itself that says where its own paths are served, so the
// merge and its collision strategies compare whole paths.

const foldReason = "since the documents are served under different prefixes"

// newPrefixFoldedWarning reports that field, written as prefix in sourceFile,
// became part of that document's path keys.
func newPrefixFoldedWarning(sourceFile, field, prefix string) *JoinWarning {
	return &JoinWarning{
		Category:   WarnPathPrefixFolded,
		Path:       "paths",
		Message:    fmt.Sprintf("%s: %s '%s' is part of its path keys in the joined document, %s", sourceFile, field, stringutil.QuotedPath(prefix), foldReason),
		SourceFile: sourceFile,
		Severity:   severity.SeverityWarning,
		Context:    map[string]any{"field": field, "prefix": prefix},
	}
}

// trimPrefix returns a basePath or a server's path as the text put before a
// path key: nothing for the root, and no trailing slash.
func trimPrefix(path string) string {
	return strings.TrimRight(path, "/")
}

// foldPaths returns paths with prefix before each key that place accepts, and
// each item as place returns it. renames maps each key that changed to its new
// one, and is nil when none did. made is nil, or what an earlier call returned
// as renames for the same keys, whose strings are used again. It stops when size,
// which counts what it adds and place may add to, is over its limit, and the
// caller asks size whether it did.
func foldPaths(paths parser.Paths, prefix string, made map[string]string, size *mountSize, place func(key string, item *parser.PathItem) (*parser.PathItem, bool)) (folded parser.Paths, renames map[string]string) {
	folded = make(parser.Paths, len(paths))
	for key, item := range paths {
		placed, fold := place(key, item)
		if size.over() {
			return nil, nil
		}
		if !fold || prefix == "" {
			folded[key] = placed
			continue
		}
		if renames == nil {
			renames = make(map[string]string, len(paths))
		}
		if !size.add(1, len(prefix)) {
			return nil, nil
		}
		foldedKey, known := made[key]
		if !known {
			foldedKey = prefix + key
		}
		renames[key] = foldedKey
		folded[foldedKey] = placed
	}
	return folded, renames
}

// recordFolded remembers, for the document at docIndex, the key each folded
// path was written under, which is the one its source locations know.
func (r *JoinResult) recordFolded(docIndex, docCount int, renames map[string]string) {
	if r.writtenKeys == nil {
		r.writtenKeys = make([]map[string]string, docCount)
	}
	written := make(map[string]string, len(renames))
	for from, to := range renames {
		written[to] = from
	}
	r.writtenKeys[docIndex] = written
}

// writtenKey returns the key the document at docIndex wrote for the path now
// joined under key.
func (r *JoinResult) writtenKey(docIndex int, key string) string {
	if docIndex < len(r.writtenKeys) {
		if written, ok := r.writtenKeys[docIndex][key]; ok {
			return written
		}
	}
	return key
}

// basePathPrefix returns an OAS 2.0 basePath as the text put before a path key.
func basePathPrefix(basePath string) string {
	prefix := trimPrefix(basePath)
	if prefix != "" && prefix[0] != '/' {
		// A key has to begin with a slash, and so does a basePath.
		prefix = "/" + prefix
	}
	return prefix
}

// hostMismatch is the refusal of two OAS 2.0 documents served at different
// hosts, which one document cannot say. A document naming no host is served
// wherever it was read from, which is no host another document names.
func hostMismatch(first, second parser.ParseResult, firstHost, secondHost string) error {
	firstHost, secondHost = stringutil.QuotedPath(firstHost), stringutil.QuotedPath(secondHost)
	describe := func(path, host string, opens bool) string {
		switch {
		case host == "":
			return path + " names no host"
		case opens:
			return fmt.Sprintf("%s is served at host '%s'", path, host)
		default:
			return fmt.Sprintf("%s at host '%s'", path, host)
		}
	}
	return fmt.Errorf("joiner: %s and %s: OAS 2.0 has one host for every path, so the two cannot be joined",
		describe(first.SourcePath, firstHost, true), describe(second.SourcePath, secondHost, firstHost == ""))
}

// servedDocs lists the documents that have paths. Only those say where a path
// is served, so only those are compared and mounted.
func servedDocs(count int, paths func(i int) parser.Paths) []int {
	served := make([]int, 0, count)
	for i := range count {
		if len(paths(i)) > 0 {
			served = append(served, i)
		}
	}
	return served
}

// newUnservedBaseWarning reports that the first document has no paths, so what
// it says about where paths are served was replaced by what the documents with
// paths say.
func newUnservedBaseWarning(sourceFile string, fields ...string) *JoinWarning {
	return &JoinWarning{
		Category: WarnMetadataOverride,
		Message: fmt.Sprintf("%s has no paths, so what it says about where paths are served is not kept (%s): the joined document is served where the documents with paths are",
			sourceFile, strings.Join(fields, ", ")),
		SourceFile: sourceFile,
		Severity:   severity.SeverityWarning,
		Context:    map[string]any{"fields": fields},
	}
}

// mountOAS2 replaces each source that the joined document's one host, basePath
// and schemes would misstate. A host cannot be stated twice, so documents that
// differ in it are refused. A basePath that differs becomes part of each path
// key, and schemes that differ go onto each operation. The first document's
// view carries what the joined document then states. moved reports that a
// basePath became part of the path keys or that an operation lost its
// document's schemes from the root: it was given them, or its path item is a
// $ref to one outside the document's paths, which holds operations the join
// cannot state them on. Schemes that differ while every operation states its
// own move nothing.
func (j *Joiner) mountOAS2(sources []*parser.OAS2Document, docs []parser.ParseResult, result *JoinResult) (moved bool, err error) {
	served := servedDocs(len(sources), func(i int) parser.Paths { return sources[i].Paths })
	if len(served) == 0 {
		return false, nil
	}
	lead := sources[served[0]]
	fold, schemesDiffer := false, false
	for _, i := range served[1:] {
		source := sources[i]
		if !strings.EqualFold(lead.Host, source.Host) {
			return false, hostMismatch(docs[served[0]], docs[i], lead.Host, source.Host)
		}
		fold = fold || basePathPrefix(source.BasePath) != basePathPrefix(lead.BasePath)
		schemesDiffer = schemesDiffer || !serverurl.SameSchemes(lead.Schemes, source.Schemes)
	}

	host, basePath, schemes := lead.Host, lead.BasePath, lead.Schemes
	if fold {
		basePath = ""
	}
	if schemesDiffer {
		schemes = nil
	}

	// schemesMoved reports that an operation was given its document's schemes,
	// which it did not state itself, or was left without them because its path
	// item references it from outside the document's paths.
	schemesMoved := false
	if fold || schemesDiffer {
		size := newMountSize(docs)
		for _, i := range served {
			source := sources[i]
			prefix := ""
			if fold {
				prefix = basePathPrefix(source.BasePath)
			}
			var stated []string
			if schemesDiffer {
				stated = source.Schemes
			}
			if prefix == "" && len(stated) == 0 {
				continue
			}
			if len(stated) > 0 {
				if unstated := pathsReferencedAway(source.Paths); len(unstated) > 0 {
					schemesMoved = true
					result.AddWarning(newSchemesNotStatedWarning(sourceName(docs[i].SourcePath, i), stated, unstated))
				}
			}

			size.next()
			schemesSize := 0
			if len(stated) > 0 {
				schemesSize = sizeOf(stated)
			}
			// unfollowed names each x-servers list the fold leaves out.
			var unfollowed []serversObject
			place := func(key string, item *parser.PathItem) (*parser.PathItem, bool) {
				// The servers follow the fold first, so an operation given the
				// path item's list below is given the list as it now reads.
				placed := item
				if prefix != "" {
					placed, unfollowed = withServersFolded(placed, key, prefix, size, unfollowed)
				}
				if placed == nil || len(stated) == 0 {
					return placed, true
				}
				inherited := inheritedServers(placed)
				if !size.addSchemes(placed, schemesSize, inherited) {
					return placed, true
				}
				schemed := withSchemes(placed, stated, inherited)
				schemesMoved = schemesMoved || schemed != placed
				return schemed, true
			}
			mounted := *source
			paths, renames := foldPaths(source.Paths, prefix, nil, size, place)
			if len(renames) > 0 && namesFoldedPath(source, source.Paths, renames) {
				// The references are rewritten in a copy, whose own path items are
				// the ones placed, so the two stay one document.
				mounted = *source.DeepCopy()
				unfollowed = unfollowed[:0]
				size.restart()
				paths, _ = foldPaths(mounted.Paths, prefix, renames, size, place)
				mounted.Paths = paths
				followFoldedPaths(&mounted, source.Paths, renames, size)
			} else {
				mounted.Paths = paths
			}
			if size.over() {
				return false, size.refusal(sourceName(docs[i].SourcePath, i))
			}
			sources[i] = &mounted
			if len(unfollowed) > 0 {
				result.AddWarning(newPathServersDroppedWarning(sourceName(docs[i].SourcePath, i), prefix, sortedServersObjects(unfollowed)))
			}

			result.recordFolded(i, len(sources), renames)
			if len(renames) > 0 {
				result.AddWarning(newPrefixFoldedWarning(sourceName(docs[i].SourcePath, i), "basePath", source.BasePath))
			}
		}
	}
	if schemesDiffer {
		result.AddWarning(&JoinWarning{
			Category: WarnSchemesPerOperation,
			Path:     "schemes",
			Message:  "the documents name different schemes, so each document's schemes are stated on its own operations and the joined document has none of its own",
			Severity: severity.SeverityWarning,
		})
	}

	// An operation naming no schemes takes these, which are none when the
	// documents differ and each operation was given its own.
	result.root.schemes = schemes

	base := sources[0]
	moved = fold || schemesMoved
	if base.Host == host && base.BasePath == basePath && slices.Equal(base.Schemes, schemes) {
		return moved, nil
	}
	// lead is the first document that has paths. Only a first document with
	// none can name what lead does not.
	var lost []string
	if base.Host != "" && !strings.EqualFold(base.Host, lead.Host) {
		lost = append(lost, "host")
	}
	if base.BasePath != "" && basePathPrefix(base.BasePath) != basePathPrefix(lead.BasePath) {
		lost = append(lost, "basePath")
	}
	if len(base.Schemes) > 0 && !serverurl.SameSchemes(base.Schemes, lead.Schemes) {
		lost = append(lost, "schemes")
	}
	if len(lost) > 0 {
		result.AddWarning(newUnservedBaseWarning(sourceName(docs[0].SourcePath, 0), lost...))
	}
	stated := *base
	stated.Host, stated.BasePath, stated.Schemes = host, basePath, schemes
	sources[0] = &stated
	return moved, nil
}

// pathsReferencedAway returns, in sorted order, the keys of paths whose path
// item is a $ref that, followed through the other paths it names, reaches a path
// item outside paths: in another document or elsewhere in this one. Its
// operations are not in paths, so withSchemes cannot reach them. A chain that
// ends at a path item of paths is served by that item's operations, and a cycle
// holds none.
func pathsReferencedAway(paths parser.Paths) []string {
	var keys []string
	for key, item := range paths {
		if referencesAway(paths, item) {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

func referencesAway(paths parser.Paths, item *parser.PathItem) bool {
	// A chain longer than paths has repeated an item, so it is a cycle.
	for range len(paths) + 1 {
		if item == nil || item.Ref == "" {
			return false
		}
		_, target, ok := pathutil.LookupComponent(paths, item.Ref, pathsRefPrefix)
		if !ok {
			return true
		}
		item = target
	}
	return false
}

// operationFields lists where a Path Item holds its fixed-field operations, in
// the order of httputil.FixedFieldMethods.
func operationFields(item *parser.PathItem) [9]**parser.Operation {
	return [9]**parser.Operation{
		&item.Get, &item.Put, &item.Post, &item.Delete, &item.Options,
		&item.Head, &item.Patch, &item.Trace, &item.Query,
	}
}

// withSchemes returns item with schemes on each operation that takes them, as a
// copy that shares everything else, or item itself when none does. inherited is
// what inheritedServers returns for item.
//
// An operation's schemes are read back into OAS 3.x as its own servers, which
// would hide the servers its path item keeps under x-servers. So an operation
// given schemes that has no x-servers of its own is also given a copy of the
// path item's list: it states what the operation inherited, and a conversion
// back reads an operation's x-servers before its schemes.
func withSchemes(item *parser.PathItem, schemes []string, inherited any) *parser.PathItem {
	stated := *item
	changed := false
	for _, field := range operationFields(&stated) {
		if op := *field; takesSchemes(op) {
			own := *op
			own.Schemes = slices.Clone(schemes)
			if takesServers(op, inherited) {
				own.Extra = maps.Clone(op.Extra)
				if own.Extra == nil {
					own.Extra = make(map[string]any, 1)
				}
				own.Extra[serversExtension] = parser.DeepCopyExtensionValue(inherited)
			}
			*field = &own
			changed = true
		}
	}
	if !changed {
		return item
	}
	return &stated
}

// inheritedServers returns the x-servers list the operations of item inherit
// from it, or nil when it has none that serverurl.FromExtension reads.
func inheritedServers(item *parser.PathItem) any {
	list := item.Extra[serversExtension]
	if _, readable := serverurl.FromExtension(list); !readable {
		return nil
	}
	return list
}

// takesSchemes reports whether op is given its document's schemes, which it is
// when it names none.
func takesSchemes(op *parser.Operation) bool { return op != nil && op.Schemes == nil }

// takesServers reports whether op, which takes schemes, is also given a copy of
// inherited, which it is when there is such a list and it has none of its own.
func takesServers(op *parser.Operation, inherited any) bool {
	_, own := op.Extra[serversExtension]
	return inherited != nil && !own
}

// serversObject is a path item, or one of its operations, holding an x-servers
// list.
type serversObject struct {
	// key is the path key the document wrote.
	key string
	// operation is the index of the operation in operationFields, or -1 for the
	// path item itself.
	operation int
}

// operationNames names the operations operationFields lists, in its order.
var operationNames = httputil.FixedFieldMethods()

// sortedServersObjects returns the dot-joined path of each object, by key. The
// objects of one key keep the order withServersFolded found them in: the path
// item, then its operations in operationFields order.
func sortedServersObjects(objects []serversObject) []string {
	slices.SortStableFunc(objects, func(a, b serversObject) int {
		return strings.Compare(a.key, b.key)
	})
	paths := make([]string, len(objects))
	for i, object := range objects {
		paths[i] = "paths." + object.key
		if object.operation >= 0 {
			paths[i] += "." + operationNames[object.operation]
		}
	}
	return paths
}

// withServersFolded returns item, written under key, with each x-servers list
// on it and on its operations made to follow prefix into the key: prefix comes
// off the end of the path of every url in a list, so that each url followed by
// the folded key is the URL it named before. A list that cannot follow is left
// out and appended to unfollowed. An item or operation that changes is a copy,
// and so is a list, so the source is not changed. With no list to change it is
// item itself.
func withServersFolded(item *parser.PathItem, key, prefix string, size *mountSize, unfollowed []serversObject) (*parser.PathItem, []serversObject) {
	if item == nil {
		return item, unfollowed
	}
	var stated *parser.PathItem
	if value, held := item.Extra[serversExtension]; held {
		stated = new(*item)
		stated.Extra = withServersValue(item.Extra, value, prefix, size)
		if _, kept := stated.Extra[serversExtension]; !kept {
			unfollowed = append(unfollowed, serversObject{key: key, operation: -1})
		}
	}
	for i, field := range operationFields(item) {
		op := *field
		if op == nil {
			continue
		}
		value, held := op.Extra[serversExtension]
		if !held {
			continue
		}
		if stated == nil {
			stated = new(*item)
		}
		own := new(*op)
		own.Extra = withServersValue(op.Extra, value, prefix, size)
		if _, kept := own.Extra[serversExtension]; !kept {
			unfollowed = append(unfollowed, serversObject{key: key, operation: i})
		}
		*operationFields(stated)[i] = own
	}
	if stated == nil {
		return item, unfollowed
	}
	return stated, unfollowed
}

// withServersValue returns a copy of extra whose x-servers, value, follows
// prefix into the path key, or is left out when it cannot.
func withServersValue(extra map[string]any, value any, prefix string, size *mountSize) map[string]any {
	copied := maps.Clone(extra)
	if followed, ok := serversFolded(value, prefix, size); ok {
		copied[serversExtension] = followed
	} else {
		delete(copied, serversExtension)
	}
	return copied
}

// serversFolded returns a copy of an x-servers value with prefix taken off the
// end of the path of each url. ok is false when the value is not a servers list
// serverurl.FromExtension reads, or a url's path is not fixed text ending with
// prefix on a segment boundary (a trailing slash is the same place). An empty
// list names no server, so it is returned as it is. The copy is counted in size,
// and none is made over its limit, which the caller asks about.
func serversFolded(value any, prefix string, size *mountSize) (folded any, ok bool) {
	servers, readable := serverurl.FromExtension(value)
	if !readable {
		if list, isList := value.([]any); isList && len(list) == 0 {
			return parser.DeepCopyExtensionValue(value), true
		}
		return nil, false
	}
	urls := make([]string, len(servers))
	listSize := sizeOf(value)
	for i, server := range servers {
		base, path, cut := serverurl.CutPath(server)
		if !cut {
			return nil, false
		}
		rest, found := strings.CutSuffix(trimPrefix(path), prefix)
		if !found {
			return nil, false
		}
		// rest is the start of path, so the url is the start of the one written
		// and shares its text.
		urls[i] = server.URL[:len(base)+len(rest)]
		if urls[i] == "" {
			// A relative url that was the prefix alone is the root.
			urls[i] = "/"
		}
		listSize += len(urls[i]) - len(server.URL)
	}
	if !size.add(1, listSize) {
		return nil, false
	}
	list := parser.DeepCopyExtensionValue(value).([]any)
	for i, url := range urls {
		list[i].(map[string]any)["url"] = url
	}
	return list, true
}

// rootServers is what a document with no servers is served at.
var rootServers = []*parser.Server{{URL: "/"}}

// sameServers reports whether two servers lists name the same locations, in
// any order. A description or an extension locates nothing, on a server or on
// a variable, a trailing slash is the same place, and no servers is one server
// at the root.
func sameServers(a, b []*parser.Server) bool {
	if len(a) == 0 {
		a = rootServers
	}
	if len(b) == 0 {
		b = rootServers
	}
	return holdsServers(a, b) && holdsServers(b, a)
}

// holdsServers reports whether list holds the location of each of servers.
func holdsServers(list, servers []*parser.Server) bool {
	for _, server := range servers {
		if !slices.ContainsFunc(list, func(s *parser.Server) bool { return sameServer(s, server) }) {
			return false
		}
	}
	return true
}

func sameServer(a, b *parser.Server) bool {
	if a == nil || b == nil {
		return a == b
	}
	if strings.TrimRight(a.URL, "/") != strings.TrimRight(b.URL, "/") || len(a.Variables) != len(b.Variables) {
		return false
	}
	for name, variable := range a.Variables {
		other, held := b.Variables[name]
		if !held || variable.Default != other.Default || variable.HasDefault() != other.HasDefault() || !slices.Equal(variable.Enum, other.Enum) {
			return false
		}
	}
	return true
}

// serverMount is where the servers of a document mount its paths, when every
// server shares one path that no variable reaches. It is the zero value for
// servers that do not, which mount at no prefix a key can take.
type serverMount struct {
	// prefix is that path, as the text put before a path key.
	prefix string
	// bases holds each server's url up to its path.
	bases []string
}

func readServerMount(servers []*parser.Server) serverMount {
	mount := serverMount{bases: make([]string, 0, len(servers))}
	for i, server := range servers {
		if server == nil {
			return serverMount{}
		}
		base, path, ok := serverurl.CutPath(server)
		if !ok {
			return serverMount{}
		}
		prefix := trimPrefix(path)
		if i > 0 && prefix != mount.prefix {
			return serverMount{}
		}
		mount.prefix = prefix
		mount.bases = append(mount.bases, base)
	}
	return mount
}

// statesOwnServers reports whether item, or an operation of it, names its own
// servers. Such an item is not served only under its document's servers, so its
// key cannot take their path.
func statesOwnServers(item *parser.PathItem) (itemLevel, operationLevel bool) {
	if len(item.Servers) > 0 {
		return true, false
	}
	for _, field := range operationFields(item) {
		if op := *field; op != nil && len(op.Servers) > 0 {
			return false, true
		}
	}
	for _, op := range item.AdditionalOperations {
		if op != nil && len(op.Servers) > 0 {
			return false, true
		}
	}
	return false, false
}

// mountCopies holds the copies placeUnderServers makes for the path items of
// one document, allocated together rather than one by one. Each path item still
// gets its own PathItem and its own Server objects: the arrays are only where
// they live. An array that grows leaves the copies already handed out where
// they are, in the array it grew from. One copy held by the joined document
// keeps the arrays alive, so a document whose other copies the join drops (a
// path collision resolved by accept-left or accept-right) still holds every
// copy in them and the operations each one shares with its source.
type mountCopies struct {
	items   []parser.PathItem
	servers []parser.Server
	lists   []*parser.Server
}

func newMountCopies(items, servers int) mountCopies {
	return mountCopies{
		items:   make([]parser.PathItem, 0, items),
		servers: make([]parser.Server, 0, items*servers),
		lists:   make([]*parser.Server, 0, items*servers),
	}
}

// pathItem returns a copy of item that shares everything it holds.
func (c *mountCopies) pathItem(item *parser.PathItem) *parser.PathItem {
	c.items = append(c.items, *item)
	return &c.items[len(c.items)-1]
}

// serverList returns a document's servers as a path item states them: whole, or
// cut to each server's base when the path went into the key. The list and each
// server are a deep copy, and the list's capacity is its length, so appending
// to it cannot write into the list of another path item.
func (c *mountCopies) serverList(servers []*parser.Server, bases []string) []*parser.Server {
	start := len(c.lists)
	for _, server := range servers {
		if server == nil {
			c.lists = append(c.lists, nil)
			continue
		}
		c.servers = append(c.servers, parser.Server{})
		copied := &c.servers[len(c.servers)-1]
		server.DeepCopyInto(copied)
		c.lists = append(c.lists, copied)
	}
	stated := c.lists[start:len(c.lists):len(c.lists)]
	cutToBases(stated, bases)
	return stated
}

// cutToBases sets the url of each of servers to its base, the url up to the path
// that went into the keys. With no bases the servers are left whole.
func cutToBases(servers []*parser.Server, bases []string) {
	for i, base := range bases {
		servers[i].URL = statedBase(base)
	}
}

// statedBase returns the url that states a base. A relative url that was the
// path alone has an empty one, which is the root.
func statedBase(base string) string { return cmp.Or(base, "/") }

// mountOAS3 replaces every source that has paths when those documents name
// different servers, which the joined document's one list would apply to every
// path. Each path item then states its own document's servers. A document whose
// servers share one fixed path has that path folded into its keys when the
// documents differ in it, so equal keys under different prefixes stay apart.
// The first document's view carries the servers the joined document states,
// and serversFrom is the index of the document that wrote them: 0 when they
// are the first document's own, or when the joined document states none
// because the documents name different servers. It refuses a join that would
// come to too much (mount_limit.go).
func (j *Joiner) mountOAS3(sources []*parser.OAS3Document, docs []parser.ParseResult, result *JoinResult) (serversFrom int, err error) {
	served := servedDocs(len(sources), func(i int) parser.Paths { return sources[i].Paths })
	if len(served) == 0 {
		return 0, nil
	}
	lead := sources[served[0]]
	same := true
	for _, i := range served[1:] {
		same = same && sameServers(lead.Servers, sources[i].Servers)
	}
	if same {
		base := sources[0]
		if sameServers(base.Servers, lead.Servers) {
			return 0, nil
		}
		if len(base.Servers) > 0 {
			result.AddWarning(newUnservedBaseWarning(sourceName(docs[0].SourcePath, 0), "servers"))
		}
		stated := *base
		stated.Servers = lead.Servers
		sources[0] = &stated
		return served[0], nil
	}

	mounts := make([]serverMount, len(sources))
	onePrefix := true
	for _, i := range served {
		mounts[i] = readServerMount(sources[i].Servers)
		onePrefix = onePrefix && mounts[i].prefix == mounts[served[0]].prefix
	}

	size := newMountSize(docs)
	for _, i := range served {
		source, mount := sources[i], mounts[i]
		// The servers are stated on path items, so what the joined document's
		// version does not define is left out of them first.
		if servers, copied := j.serversCopiedInVersion(source.Servers, documentContext{filePath: docs[i].SourcePath, docIndex: i}, result); copied {
			view := *source
			view.Servers = servers
			source = &view
		}
		prefix := ""
		if !onePrefix {
			prefix = mount.prefix
		}

		mounted := *source
		size.next()
		paths, renames := foldPaths(source.Paths, prefix, nil, size, placeUnderServers(source, prefix, mount.bases, size))
		if len(renames) > 0 && namesFoldedPath(source, source.Paths, renames) {
			// The references are rewritten in a copy, whose own path items are the
			// ones placed, so the two stay one document.
			mounted = *source.DeepCopy()
			size.restart()
			paths, _ = foldPaths(mounted.Paths, prefix, renames, size, placeUnderServers(&mounted, prefix, mount.bases, size))
			mounted.Paths = paths
			followFoldedPaths(&mounted, source.Paths, renames, size)
		} else {
			mounted.Paths = paths
		}
		if size.over() {
			return 0, size.refusal(sourceName(docs[i].SourcePath, i))
		}
		sources[i] = &mounted

		result.recordFolded(i, len(sources), renames)
		if len(renames) > 0 {
			result.AddWarning(newPrefixFoldedWarning(sourceName(docs[i].SourcePath, i), "server path", prefix))
		}
	}
	if base := sources[0]; len(base.Servers) > 0 {
		// The joined document states no servers: the path items of a first
		// document with paths state them, and those of one without serve nothing.
		if served[0] != 0 {
			result.AddWarning(newUnservedBaseWarning(sourceName(docs[0].SourcePath, 0), "servers"))
		}
		stated := *base
		stated.Servers = nil
		sources[0] = &stated
	}

	result.AddWarning(&JoinWarning{
		Category: WarnServersPerPath,
		Path:     "servers",
		Message:  "the documents name different servers, so each document's servers are stated on its own path items and the joined document has none of its own",
		Severity: severity.SeverityWarning,
	})
	return 0, nil
}

// placement is where a path item of a document whose servers go onto its path
// items is put.
type placement uint8

const (
	// placeUnknown marks a key not decided yet.
	placeUnknown placement = iota
	// placeDeciding marks a key whose decision is under way, which a cycle of
	// references reaches again.
	placeDeciding
	// placeAsWritten leaves the item and its key alone: it names its own
	// servers, itself or through the path item it references.
	placeAsWritten
	// placeWhole keeps the key and states the document's servers whole.
	placeWhole
	// placeFolded puts the servers' path before the key and states each
	// server up to that path.
	placeFolded
)

// placements decides, for each path of one document, how it is placed. A
// decision follows a path item's $ref, and a folded key must not be a key the
// document keeps, so one decision may need another: each is made once.
type placements struct {
	doc     *parser.OAS3Document
	prefix  string
	decided map[string]placement
	// under holds each key of the document that begins with prefix, by what
	// follows it, once keptUnder was asked. Building the folded key of each path
	// to look for it would copy prefix once more a path.
	under map[string]string
	asked bool
}

func newPlacements(doc *parser.OAS3Document, prefix string) *placements {
	return &placements{doc: doc, prefix: prefix, decided: make(map[string]placement, len(doc.Paths))}
}

// keptUnder returns the key of the document that is prefix followed by key, the
// one the path under key would take if it is folded.
func (p *placements) keptUnder(key string) (string, bool) {
	if !p.asked {
		p.asked = true
		for written := range p.doc.Paths {
			if rest, found := strings.CutPrefix(written, p.prefix); found {
				if p.under == nil {
					p.under = make(map[string]string)
				}
				p.under[rest] = written
			}
		}
	}
	written, ok := p.under[key]
	return written, ok
}

// of returns the placement of the path item under key.
func (p *placements) of(key string) placement {
	switch known := p.decided[key]; known {
	case placeUnknown:
	case placeDeciding:
		// A cycle has no end to ask, and whole servers under the written key
		// are right for any item that names none.
		return placeWhole
	default:
		return known
	}
	p.decided[key] = placeDeciding
	placed := p.item(p.doc.Paths[key], 0)
	if placed == placeFolded {
		// The folded key may be one the document keeps for another path, which
		// it would replace.
		if p.prefix == "" {
			placed = placeWhole
		} else if folded, taken := p.keptUnder(key); taken && p.of(folded) != placeFolded {
			placed = placeWhole
		}
	}
	p.decided[key] = placed
	return placed
}

// copied returns how many path items of the document take a copy: each one
// that is present and does not state its own servers, itself or through the
// path item it references. folded is how many of them are put under a folded
// key. It decides every key that holds a path item, and
// no decision depends on the order keys are asked in, since a cycle that
// reaches a key under way places each key on it whole whichever key it was
// entered at.
func (p *placements) copied() (count, folded int) {
	for key, item := range p.doc.Paths {
		if item == nil {
			continue
		}
		switch p.of(key) {
		case placeAsWritten:
		case placeFolded:
			folded++
			count++
		default:
			count++
		}
	}
	return count, folded
}

// newCopies returns room for the copies of every path item that takes one, or
// the zero value when the servers they state, whole being the size of one list of
// them and cut that of one under a folded key, are over the limit of size, which
// ends foldPaths after the first of them.
func (p *placements) newCopies(whole, cut int, size *mountSize) mountCopies {
	copied, folded := p.copied()
	if !size.add(folded, cut) || !size.add(copied-folded, whole) {
		return mountCopies{}
	}
	return newMountCopies(copied, len(p.doc.Servers))
}

// item returns the placement an item asks for, before its folded key is looked
// at. depth counts the component path items a chain of references has passed.
func (p *placements) item(item *parser.PathItem, depth int) placement {
	if item == nil {
		return placeFolded
	}
	itemLevel, operationLevel := statesOwnServers(item)
	if itemLevel {
		return placeAsWritten
	}
	placed := placeFolded
	if operationLevel {
		placed = placeWhole
	}
	if item.Ref == "" {
		return placed
	}
	// The item is served as what it references is, unless it asks for more.
	referenced := placeFolded
	if key, _, ok := pathutil.LookupComponent(p.doc.Paths, item.Ref, pathsRefPrefix); ok {
		referenced = p.of(key)
	} else if p.doc.Components != nil && depth <= len(p.doc.Components.PathItems) {
		if _, target, ok := pathutil.LookupComponent(p.doc.Components.PathItems, item.Ref, pathutil.RefPrefixPathItems); ok {
			referenced = p.item(target, depth+1)
		}
	}
	return min(placed, referenced)
}

// placeUnderServers returns how foldPaths places each path item of doc: as its
// placement says. bases cuts each server to what comes before prefix. An item
// that references another path of the document has the same placement as that
// path, and so states the same servers, since a reader may take either side's.
// size counts the servers before the first of them is copied.
func placeUnderServers(doc *parser.OAS3Document, prefix string, bases []string, size *mountSize) func(string, *parser.PathItem) (*parser.PathItem, bool) {
	decide := newPlacements(doc, prefix)
	var copies mountCopies
	return func(key string, item *parser.PathItem) (*parser.PathItem, bool) {
		placed := decide.of(key)
		if item == nil || placed == placeAsWritten || len(doc.Servers) == 0 {
			return item, placed == placeFolded
		}
		if copies.items == nil {
			// Under a folded key each server is stated as its base.
			whole := sizeOf(&doc.Servers)
			cut := whole
			for i, base := range bases {
				cut += len(statedBase(base)) - len(doc.Servers[i].URL)
			}
			copies = decide.newCopies(whole, cut, size)
		}
		var cut []string
		if placed == placeFolded {
			cut = bases
		}
		under := copies.pathItem(item)
		under.Servers = copies.serverList(doc.Servers, cut)
		return under, placed == placeFolded
	}
}
