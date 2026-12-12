package joiner

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/serverurl"
	"github.com/erraggy/oastools/internal/severity"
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
		Message:    fmt.Sprintf("%s: %s '%s' is now part of each of its path keys, %s", sourceFile, field, prefix, foldReason),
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

// foldPaths returns paths with prefix before each key that fold accepts, and
// each item as place returns it. renames maps each key that changed to its new
// one, and is nil when none did.
func foldPaths(paths parser.Paths, prefix string, place func(key string, item *parser.PathItem) (*parser.PathItem, bool)) (folded parser.Paths, renames map[string]string) {
	folded = make(parser.Paths, len(paths))
	for key, item := range paths {
		placed, fold := place(key, item)
		if !fold || prefix == "" {
			folded[key] = placed
			continue
		}
		if renames == nil {
			renames = make(map[string]string, len(paths))
		}
		renames[key] = prefix + key
		folded[prefix+key] = placed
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
	describe := func(path, host string, lead bool) string {
		switch {
		case host == "":
			return path + " names no host"
		case lead:
			return fmt.Sprintf("%s is served at host %q", path, host)
		default:
			return fmt.Sprintf("%s at host %q", path, host)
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
// view carries what the joined document then states.
func (j *Joiner) mountOAS2(sources []*parser.OAS2Document, docs []parser.ParseResult, result *JoinResult) error {
	served := servedDocs(len(sources), func(i int) parser.Paths { return sources[i].Paths })
	if len(served) == 0 {
		return nil
	}
	lead := sources[served[0]]
	fold, schemesDiffer := false, false
	for _, i := range served[1:] {
		source := sources[i]
		if !strings.EqualFold(lead.Host, source.Host) {
			return hostMismatch(docs[served[0]], docs[i], lead.Host, source.Host)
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

	if fold || schemesDiffer {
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

			place := func(_ string, item *parser.PathItem) (*parser.PathItem, bool) {
				return withSchemes(item, stated), true
			}
			mounted := *source
			paths, renames := foldPaths(source.Paths, prefix, place)
			if len(renames) > 0 && namesFoldedPath(source, source.Paths, renames) {
				// The references are rewritten in a copy, whose own path items are
				// the ones placed, so the two stay one document.
				mounted = *source.DeepCopy()
				paths, _ = foldPaths(mounted.Paths, prefix, place)
				mounted.Paths = paths
				followFoldedPaths(&mounted, source.Paths, renames)
			} else {
				mounted.Paths = paths
			}
			sources[i] = &mounted

			result.recordFolded(i, len(sources), renames)
			if len(renames) > 0 {
				result.AddWarning(newPrefixFoldedWarning(docs[i].SourcePath, "basePath", source.BasePath))
			}
		}
	}
	if schemesDiffer {
		result.AddWarning(&JoinWarning{
			Category: WarnSchemesPerOperation,
			Path:     "schemes",
			Message:  "the documents name different schemes, so each operation states the schemes of its own document and the joined document has no schemes of its own",
			Severity: severity.SeverityWarning,
		})
	}

	base := sources[0]
	if base.Host == host && base.BasePath == basePath && slices.Equal(base.Schemes, schemes) {
		return nil
	}
	// Only a first document with no paths can name what the lead does not.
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
		result.AddWarning(newUnservedBaseWarning(docs[0].SourcePath, lost...))
	}
	stated := *base
	stated.Host, stated.BasePath, stated.Schemes = host, basePath, schemes
	sources[0] = &stated
	return nil
}

// operationFields lists where a Path Item holds its fixed-field operations.
func operationFields(item *parser.PathItem) [9]**parser.Operation {
	return [9]**parser.Operation{
		&item.Get, &item.Put, &item.Post, &item.Delete, &item.Options,
		&item.Head, &item.Patch, &item.Trace, &item.Query,
	}
}

// withSchemes returns item with schemes on each operation that names none, as a
// copy that shares everything else. With no schemes to state it is item itself.
func withSchemes(item *parser.PathItem, schemes []string) *parser.PathItem {
	if item == nil || len(schemes) == 0 {
		return item
	}
	stated := *item
	changed := false
	for _, field := range operationFields(&stated) {
		if op := *field; op != nil && op.Schemes == nil {
			own := *op
			own.Schemes = slices.Clone(schemes)
			*field = &own
			changed = true
		}
	}
	if !changed {
		return item
	}
	return &stated
}

// rootServers is what a document with no servers is served at.
var rootServers = []*parser.Server{{URL: "/"}}

// sameServers reports whether two servers lists name the same locations, in
// any order. A description or an extension locates nothing, a trailing slash
// is the same place, and no servers is one server at the root.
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
	return strings.TrimRight(a.URL, "/") == strings.TrimRight(b.URL, "/") && reflect.DeepEqual(a.Variables, b.Variables)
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

// referencedPathItem returns the path item a local $ref names, or nil.
func referencedPathItem(doc *parser.OAS3Document, ref string) *parser.PathItem {
	if doc.Components != nil {
		if _, item, ok := pathutil.LookupComponent(doc.Components.PathItems, ref, pathutil.RefPrefixPathItems); ok {
			return item
		}
	}
	if _, item, ok := pathutil.LookupComponent(doc.Paths, ref, pathsRefPrefix); ok {
		return item
	}
	return nil
}

// mountedServers returns a document's servers as a path item states them: whole,
// or cut to each server's base when the path went into the key.
func mountedServers(servers []*parser.Server, bases []string) []*parser.Server {
	if len(servers) == 0 {
		return nil
	}
	stated := copyServers(servers)
	for i, base := range bases {
		if base == "" {
			base = "/"
		}
		stated[i].URL = base
	}
	return stated
}

// mountOAS3 replaces every source that has paths when those documents name
// different servers, which the joined document's one list would apply to every
// path. Each path item then states its own document's servers. A document whose
// servers share one fixed path has that path folded into its keys when the
// documents differ in it, so equal keys under different prefixes stay apart.
// The first document's view carries the servers the joined document states.
func (j *Joiner) mountOAS3(sources []*parser.OAS3Document, docs []parser.ParseResult, result *JoinResult) {
	served := servedDocs(len(sources), func(i int) parser.Paths { return sources[i].Paths })
	if len(served) == 0 {
		return
	}
	lead := sources[served[0]]
	same := true
	for _, i := range served[1:] {
		same = same && sameServers(lead.Servers, sources[i].Servers)
	}
	if same {
		base := sources[0]
		if sameServers(base.Servers, lead.Servers) {
			return
		}
		if len(base.Servers) > 0 {
			result.AddWarning(newUnservedBaseWarning(docs[0].SourcePath, "servers"))
		}
		stated := *base
		stated.Servers = lead.Servers
		sources[0] = &stated
		return
	}

	mounts := make([]serverMount, len(sources))
	onePrefix := true
	for _, i := range served {
		mounts[i] = readServerMount(sources[i].Servers)
		onePrefix = onePrefix && mounts[i].prefix == mounts[served[0]].prefix
	}

	for _, i := range served {
		source, mount := sources[i], mounts[i]
		prefix := ""
		if !onePrefix {
			prefix = mount.prefix
		}

		mounted := *source
		paths, renames := foldPaths(source.Paths, prefix, placeUnderServers(source, prefix, mount.bases))
		if len(renames) > 0 && namesFoldedPath(source, source.Paths, renames) {
			// The references are rewritten in a copy, whose own path items are the
			// ones placed, so the two stay one document.
			mounted = *source.DeepCopy()
			paths, _ = foldPaths(mounted.Paths, prefix, placeUnderServers(&mounted, prefix, mount.bases))
			mounted.Paths = paths
			followFoldedPaths(&mounted, source.Paths, renames)
		} else {
			mounted.Paths = paths
		}
		sources[i] = &mounted

		result.recordFolded(i, len(sources), renames)
		if len(renames) > 0 {
			result.AddWarning(newPrefixFoldedWarning(docs[i].SourcePath, "server path", prefix))
		}
	}
	if base := sources[0]; len(base.Servers) > 0 {
		// The joined document states no servers: the path items of a first
		// document with paths state them, and those of one without serve nothing.
		if served[0] != 0 {
			result.AddWarning(newUnservedBaseWarning(docs[0].SourcePath, "servers"))
		}
		stated := *base
		stated.Servers = nil
		sources[0] = &stated
	}

	result.AddWarning(&JoinWarning{
		Category: WarnServersPerPath,
		Path:     "servers",
		Message:  "the documents name different servers, so each path item states the servers of its own document and the joined document has no servers of its own",
		Severity: severity.SeverityWarning,
	})
}

// ownServers reports whether a path item of doc, or the one it references, or
// an operation of either, names its own servers.
func ownServers(doc *parser.OAS3Document, item *parser.PathItem) (itemLevel, operationLevel bool) {
	if item.Ref != "" {
		if target := referencedPathItem(doc, item.Ref); target != nil {
			item = target
		}
	}
	return statesOwnServers(item)
}

// landsOnKeptKey reports whether key, with prefix before it, is a key of doc
// that stays where it is, which the folded key would replace.
func landsOnKeptKey(doc *parser.OAS3Document, prefix, key string) bool {
	target := prefix + key
	item, taken := doc.Paths[target]
	if !taken {
		return false
	}
	if item != nil {
		if itemLevel, operationLevel := ownServers(doc, item); itemLevel || operationLevel {
			return true
		}
	}
	// The item there moves on, unless it lands on a kept key in its turn.
	return landsOnKeptKey(doc, prefix, target)
}

// placeUnderServers returns how foldPaths places each path item of doc: with the
// document's servers stated on it, and under a key that takes prefix unless the
// item, or an operation of it, names servers of its own, or the new key is one
// the document keeps. bases cuts each server to what comes before prefix.
func placeUnderServers(doc *parser.OAS3Document, prefix string, bases []string) func(string, *parser.PathItem) (*parser.PathItem, bool) {
	return func(key string, item *parser.PathItem) (*parser.PathItem, bool) {
		if item == nil {
			return nil, prefix == "" || !landsOnKeptKey(doc, prefix, key)
		}
		itemLevel, operationLevel := ownServers(doc, item)
		if itemLevel {
			return item, false
		}
		fold := prefix != "" && !operationLevel && !landsOnKeptKey(doc, prefix, key)
		var stated []*parser.Server
		if fold {
			stated = mountedServers(doc.Servers, bases)
		} else {
			stated = mountedServers(doc.Servers, nil)
		}
		if stated == nil {
			return item, fold
		}
		placed := *item
		placed.Servers = stated
		return &placed, fold
	}
}
