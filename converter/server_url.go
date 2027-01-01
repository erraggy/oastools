// server_url.go maps where an API is served between the two spellings: the OAS
// 3.x servers list and OAS 2.0's host, basePath and schemes.
//
// OAS 2.0 names one host and one basePath for the whole document, with a list
// of schemes, so a 3.x list says more than it can. What it can say is written,
// what it cannot is reported, and the list itself is kept under x-servers, which
// a conversion back to OAS 3.x reads as the servers.

package converter

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/serverurl"
	"github.com/erraggy/oastools/internal/uriref"
	"github.com/erraggy/oastools/parser"
)

// extServers is the extension an OAS 2.0 document keeps a servers list under.
const extServers = serverurl.Extension

// oas2Schemes are the transfer protocols OAS 2.0 defines.
var oas2Schemes = []string{"http", schemeHTTPS, "ws", "wss"}

// oas2Address is where an OAS 2.0 document says its API is served.
type oas2Address struct {
	host     string
	basePath string
	schemes  []string
}

// same reports whether two addresses name the same place. An absent basePath is
// the root, and a host name means the same in any case.
func (a oas2Address) same(b oas2Address) bool {
	return strings.EqualFold(a.host, b.host) && cmp.Or(a.basePath, "/") == cmp.Or(b.basePath, "/") && serverurl.SameSchemes(a.schemes, b.schemes)
}

// lossMessages joins what each loss says.
func lossMessages(lost []serverLoss) string {
	messages := make([]string, len(lost))
	for i, loss := range lost {
		messages[i] = loss.message
	}
	return strings.Join(messages, "; ")
}

// overridingReason says what about a path item's or an operation's servers
// OAS 2.0 cannot say: what each one loses, and how those elsewhere differ from
// the first as their URLs write them. Each reason is given once.
func overridingReason(servers []*parser.Server, first int, elsewhere []int) string {
	var reasons []string
	add := func(reason string) {
		if !slices.Contains(reasons, reason) {
			reasons = append(reasons, reason)
		}
	}
	addLosses := func(index int) {
		if _, _, _, lost := oas2ServerParts(servers[index]); len(lost) > 0 {
			add("servers[" + strconv.Itoa(index) + "]: " + lossMessages(lost))
		}
	}

	// Each server is compared with the first one that can be read.
	var base serverurl.Prefix
	haveBase := false
	for _, index := range append([]int{first}, elsewhere...) {
		addLosses(index)
		prefix, read := readServerURL(servers[index])
		switch {
		case !read:
		case !haveBase:
			base, haveBase = prefix, true
		default:
			if !strings.EqualFold(prefix.Host, base.Host) || cmp.Or(prefix.Path, "/") != cmp.Or(base.Path, "/") {
				add("The servers name more than one address")
			}
			if (prefix.Scheme == "") != (base.Scheme == "") {
				add("The servers name a scheme in one entry and none in another, which a list of schemes cannot say")
			}
		}
	}
	return cutList(reasons, func(reason string) string { return reason }, "; ")
}

// readServerURL returns what a server's URL writes, with its variables at their
// defaults. ok is false for a URL that cannot be read, which one naming a
// variable with no default cannot, since the name is left in it.
func readServerURL(server *parser.Server) (prefix serverurl.Prefix, ok bool) {
	expanded, _ := serverurl.Expand(server)
	prefix, err := serverurl.Split(expanded)
	return prefix, err == nil
}

// serverLoss is something about one server that OAS 2.0 cannot say.
type serverLoss struct {
	message, context string
}

// oas2ServerParts returns the host, basePath and scheme one server amounts to,
// with its variables at their defaults. A part that cannot be written is empty,
// and lost says why.
func oas2ServerParts(server *parser.Server) (host, basePath, scheme string, lost []serverLoss) {
	const unwritten = "host, basePath and schemes are not written for it"

	expanded, missing := serverurl.Expand(server)
	if len(missing) > 0 {
		return "", "", "", []serverLoss{{
			fmt.Sprintf("Server URL names a variable with no default ({%s})", quotedNames(missing, "}, {")),
			"OAS 2.0 has no server variables, and there is no value to write in its place; " + unwritten,
		}}
	}
	prefix, err := serverurl.Split(expanded)
	if err != nil {
		// The reason quotes the URL, which may hold a credential, so only the
		// component is named.
		message := "Server URL cannot be read"
		var syntax *uriref.SyntaxError
		if errors.As(err, &syntax) {
			message += ": its " + syntax.Component + " is not valid"
		}
		return "", "", "", []serverLoss{{message, unwritten}}
	}

	host, basePath = prefix.Host, prefix.Path
	if host == "" && strings.HasPrefix(basePath, "/.//") {
		// The dot segment keeps the two slashes after it from naming a host, and
		// is no part of the path.
		basePath = basePath[len("/."):]
	}
	if strings.HasPrefix(host, ":") {
		lost = append(lost, serverLoss{
			"Server URL names a port and no host",
			"An OAS 2.0 host is a name or an address, so host is not written",
		})
		host = ""
	}
	if prefix.Other {
		lost = append(lost, serverLoss{
			"Server URL holds userinfo, a query or a fragment",
			"OAS 2.0 names only a host, a basePath and schemes, so the userinfo, query and fragment are not written",
		})
	}
	switch {
	case basePath == "":
		basePath = "/"
	case !strings.HasPrefix(basePath, "/"):
		lost = append(lost, serverLoss{
			"Server URL is relative to where the document is served",
			"An OAS 2.0 basePath starts at the root of the host, so basePath is not written",
		})
		basePath = ""
	}
	if prefix.Scheme != "" {
		scheme = strings.ToLower(prefix.Scheme)
		if !slices.Contains(oas2Schemes, scheme) {
			lost = append(lost, serverLoss{
				fmt.Sprintf("Server URL uses the scheme '%s', which OAS 2.0 does not define", quoted(prefix.Scheme)),
				"OAS 2.0 schemes are http, https, ws and wss, so the scheme is not written",
			})
			scheme = ""
		}
	}
	return host, basePath, scheme, lost
}

// oas2AddressOf returns the address a servers list amounts to in OAS 2.0: the
// host and basePath of its first server, and the scheme of each server at that
// host and basePath.
//
// first is the index of the server the address is read from, or -1 for a list
// holding none. lost is what OAS 2.0 cannot say about that server, written
// reports whether it gives any of host, basePath and scheme, and elsewhere lists
// the servers the address does not cover.
func oas2AddressOf(servers []*parser.Server) (addr oas2Address, first int, lost []serverLoss, written bool, elsewhere []int) {
	first = slices.IndexFunc(servers, func(s *parser.Server) bool { return s != nil })
	if first < 0 {
		return oas2Address{}, first, nil, false, nil
	}
	host, basePath, scheme, lost := oas2ServerParts(servers[first])
	// A URL naming a host has a path that starts at its root, so a host is
	// never written alone.
	written = basePath != "" || scheme != ""
	if scheme != "" {
		addr.schemes = []string{scheme}
	}
	addr.host, addr.basePath = host, basePath

	for i := first + 1; i < len(servers); i++ {
		if servers[i] == nil {
			continue
		}
		h, b, s, l := oas2ServerParts(servers[i])
		// A server that loses anything is not at the address, and one that gives
		// none always loses something, so nothing shares the address of a first
		// server that lost a part. A server with no scheme takes the one the
		// document was fetched with, which a list of schemes cannot say beside
		// one that names its own.
		if len(lost) > 0 || len(l) > 0 || !strings.EqualFold(h, host) || b != basePath || (s == "") != (scheme == "") {
			elsewhere = append(elsewhere, i)
			continue
		}
		if s != "" && !slices.Contains(addr.schemes, s) {
			addr.schemes = append(addr.schemes, s)
		}
	}
	return addr, first, lost, written, elsewhere
}

// convertServersToHostBasePath writes the host, basePath and schemes the
// document's servers amount to, reports what they cannot say, and keeps the
// list. A document with no servers is served where it is found in both versions,
// so nothing is written for it.
func (c *Converter) convertServersToHostBasePath(src *parser.OAS3Document, dst *parser.OAS2Document, result *ConversionResult) {
	addr, first, lost, written, elsewhere := oas2AddressOf(src.Servers)
	if first < 0 {
		c.reportUnkeptServers(dst.Extra, result, docpath.RouteOf(extServers))
		return
	}
	c.keepServersReporting(&dst.Extra, src.Servers, result, docpath.RouteOf(extServers))
	dst.Host, dst.BasePath, dst.Schemes = addr.host, addr.basePath, addr.schemes

	at := docpath.Route{}.At("servers", first)
	firstPath := at.String()
	for _, loss := range lost {
		c.addIssueWithContext(result, at, loss.message, loss.context)
	}
	if written {
		c.reportWrittenVariables(src.Servers, elsewhere, result, docpath.RouteOf("servers"))
	}

	if len(elsewhere) > 0 {
		names := make([]string, len(elsewhere))
		for i, index := range elsewhere {
			names[i] = "servers[" + strconv.Itoa(index) + "]"
		}
		context := "OAS 2.0 names one host and one basePath, with a list of schemes, and these are taken from " + firstPath
		if !written {
			context = "OAS 2.0 names one host and one basePath, with a list of schemes, and " + firstPath + ", which they are taken from, gives none"
		}
		c.addIssueWithContext(result, docpath.RouteOf("servers"),
			fmt.Sprintf("Multiple servers defined; %s cannot be said in OAS 2.0", quotedList(names, ", ")),
			context+". The whole list is kept under "+extServers)
	}
}

// reportWrittenVariables reports the variables of each server the address was
// read from, which is every server of the list but those elsewhere. path is that
// of the list.
func (c *Converter) reportWrittenVariables(servers []*parser.Server, elsewhere []int, result *ConversionResult, path docpath.Route) {
	for i, server := range servers {
		if server != nil && len(server.Variables) > 0 && !slices.Contains(elsewhere, i) {
			c.reportServerVariables(server, result, path.Index(i))
		}
	}
}

// reportUnkeptServers reports an x-servers extension a conversion back would
// read as the servers, on an object that has no servers to keep under that name.
// path is that of the extension.
func (c *Converter) reportUnkeptServers(extra map[string]any, result *ConversionResult, path docpath.Route) {
	if _, readable := serverurl.FromExtension(extra[extServers]); readable {
		c.addIssueWithContext(result, path,
			"The "+extServers+" extension is carried as written, and a conversion back to OAS 3.x reads it as the servers",
			"An OAS 2.0 document keeps the servers of its OAS 3.x source under this name")
	}
}

// reportServerVariables reports each variable the URL of a written server uses,
// which is read with its default in the variable's place. A variable may supply
// a credential in the userinfo, the query or the fragment, so the default is
// left out for a URL holding one of them, and the other values are when a value
// could begin or end one.
func (c *Converter) reportServerVariables(server *parser.Server, result *ConversionResult, path docpath.Route) {
	prefix, _ := readServerURL(server)
	for _, name := range maputil.SortedKeys(server.Variables) {
		variable := server.Variables[name]
		if !strings.Contains(server.URL, "{"+name+"}") {
			continue
		}
		message := fmt.Sprintf("Server variable '%s' is replaced by its default", quotedName(name))
		context := "OAS 2.0 has no server variables, so no other value can be chosen"
		others := slices.DeleteFunc(slices.Clone(variable.Enum), func(v string) bool { return v == variable.Default })
		if len(others) > 0 {
			context = "OAS 2.0 has no server variables, so the other values are no longer offered"
		}
		if !prefix.Other {
			message += " '" + quotedRef(variable.Default) + "'"
			holdsDelimiter := func(value string) bool { return strings.ContainsAny(value, "@?#") }
			if list := quotedList(others, ", "); list != "" && !slices.ContainsFunc(others, holdsDelimiter) {
				context += ": " + list
			}
		}
		c.addIssueWithContext(result, path.Child("variables", name), message, context)
	}
}

// convertOverridingServers handles the servers of a path item or an operation,
// which OAS 2.0 has no field for. The list is kept, and reported unless it names
// the document's address, either with the document's schemes or, for an
// operation, with schemes of its own, the one part of the address an operation
// may set. schemes is nil for a path item, which may set none. parent is the
// path of the object the servers are written on.
func (c *Converter) convertOverridingServers(servers []*parser.Server, doc *parser.OAS2Document, schemes *[]string, extra *map[string]any, result *ConversionResult, parent docpath.Route, subject string) {
	addr, first, lost, _, elsewhere := oas2AddressOf(servers)
	if first < 0 {
		if len(*extra) > 0 {
			c.reportUnkeptServers(*extra, result, parent.Field(extServers))
		}
		return
	}
	c.keepServersReporting(extra, servers, result, parent.Field(extServers))

	root := oas2Address{host: doc.Host, basePath: doc.BasePath}
	addr, wanted := oas2Address{host: addr.host, basePath: addr.basePath}, addr.schemes
	if len(lost) == 0 && len(elsewhere) == 0 && addr.same(root) {
		// An operation with no scheme of its own would take the document's.
		inherits := serverurl.SameSchemes(wanted, doc.Schemes)
		if inherits || (schemes != nil && len(wanted) > 0) {
			if !inherits {
				*schemes = wanted
			}
			c.reportWrittenVariables(servers, nil, result, parent.Field("servers"))
			return
		}
	}

	var reason string
	switch {
	case len(lost) > 0 || len(elsewhere) > 0:
		reason = overridingReason(servers, first, elsewhere)
	case !addr.same(root):
		reason = "The servers name another host or basePath than the document's"
	case schemes == nil:
		reason = "The servers differ from the document's by scheme, and a path item has no schemes of its own"
	default:
		reason = "The servers name no scheme, which an operation's schemes cannot say"
	}
	c.addIssueWithContext(result, parent.Field("servers"),
		subject+" servers have no OAS 2.0 equivalent; kept under "+extServers,
		reason+". OAS 2.0 names one host and one basePath for the whole document, so the "+strings.ToLower(subject)+" is described at the document's")
}

// keepServersReporting keeps servers under x-servers in extra, and reports an
// extension of that name the source wrote for itself, which gives way.
func (c *Converter) keepServersReporting(extra *map[string]any, servers []*parser.Server, result *ConversionResult, path docpath.Route) {
	if _, own := (*extra)[extServers]; own {
		c.addIssueWithContext(result, path,
			"The "+extServers+" extension is replaced by the servers list",
			"An OAS 2.0 document keeps the servers of its OAS 3.x source under this name")
	}
	keepServers(extra, servers)
}

// keepServers writes servers under x-servers in extra, as the plain values a
// parsed extension holds. Null entries are left out.
func keepServers(extra *map[string]any, servers []*parser.Server) {
	kept := make([]any, 0, len(servers))
	for _, server := range servers {
		if server == nil {
			continue
		}
		entry := make(map[string]any, 1+len(server.Extra))
		for key, value := range server.Extra {
			entry[key] = deepCopyValue(value)
		}
		entry["url"] = server.URL
		if server.Description != "" {
			entry["description"] = server.Description
		}
		if server.Name != "" {
			entry["name"] = server.Name
		}
		if len(server.Variables) > 0 {
			variables := make(map[string]any, len(server.Variables))
			for name, variable := range server.Variables {
				v := make(map[string]any, 1+len(variable.Extra))
				for key, value := range variable.Extra {
					v[key] = deepCopyValue(value)
				}
				if variable.HasDefault() {
					v["default"] = variable.Default
				}
				if variable.Enum != nil {
					enum := make([]any, len(variable.Enum))
					for i, value := range variable.Enum {
						enum[i] = value
					}
					v["enum"] = enum
				}
				if variable.Description != "" {
					v["description"] = variable.Description
				}
				variables[name] = v
			}
			entry["variables"] = variables
		}
		kept = append(kept, entry)
	}
	if *extra == nil {
		*extra = make(map[string]any, 1)
	}
	(*extra)[extServers] = kept
}

// restoreServers returns the servers list kept under x-servers in extra and
// removes the extension, so the list is the only holder of its values. A value
// that is no servers list is left where it is, and reported unless it is an
// empty list. parent is where the object holding the extension is, the zero
// Route for the document.
func (c *Converter) restoreServers(extra map[string]any, result *ConversionResult, parent docpath.Route) []*parser.Server {
	value, present := extra[extServers]
	if !present {
		return nil
	}
	path := parent.Field(extServers)
	servers, ok := serverurl.FromExtension(value)
	if !ok {
		if list, isList := value.([]any); !isList || len(list) > 0 {
			c.addIssueWithContext(result, path,
				"The "+extServers+" extension is not a list of Server Objects; it is not read as the servers",
				"A conversion to OAS 2.0 keeps a servers list under this name, and one back reads it")
		}
		return nil
	}
	delete(extra, extServers)

	if result.TargetOASVersion < parser.OASVersion320 {
		for i, server := range servers {
			if server.Name != "" {
				server.Name = ""
				c.addIssueWithContext(result, path.Index(i).Field("name"),
					"Server 'name' is an OAS 3.2 field; dropped",
					fmt.Sprintf("OAS %s does not define it on a Server Object", result.TargetVersion))
			}
		}
	}
	return servers
}

// convertServers returns the servers of an OAS 2.0 document: the list kept
// under x-servers in extra, the converted document's extensions, or else what
// host, basePath and schemes say.
func (c *Converter) convertServers(src *parser.OAS2Document, extra map[string]any, result *ConversionResult) []*parser.Server {
	if kept := c.restoreServers(extra, result, docpath.Route{}); kept != nil {
		const message = "Servers are read from " + extServers
		addr, _, _, _, _ := oas2AddressOf(kept)
		written := oas2Address{host: src.Host, basePath: src.BasePath, schemes: src.Schemes}
		if addr.same(written) {
			c.addInfoWithContext(result, docpath.RouteOf(extServers), message, "host, basePath and schemes say the same as its first entry")
		} else {
			c.addIssueWithContext(result, docpath.RouteOf(extServers), message+", which differ from the address host, basePath and schemes give",
				fmt.Sprintf("The list amounts to host %q, basePath %q and schemes %v; the document says host %q, basePath %q and schemes [%s], which are not read",
					quotedRef(addr.host), quotedRef(addr.basePath), addr.schemes,
					quotedRef(src.Host), quotedRef(src.BasePath), quotedList(src.Schemes, " ")))
		}
		return kept
	}

	// With no host the API is served where the document is, which a path alone says.
	if src.Host == "" {
		if len(src.Schemes) > 0 {
			c.addIssueWithContext(result, docpath.RouteOf("servers"),
				fmt.Sprintf("The schemes (%s) cannot be said without a host; dropped", quotedList(src.Schemes, ", ")),
				"An OAS 3.x server URL names a scheme only together with a host")
		}
		c.addIssue(result, docpath.RouteOf("servers"), "No host specified in OAS 2.0 document, using default server", SeverityInfo)
		if src.BasePath == "" {
			// The root of where the document is, which is what a document with no
			// servers says too. A server written here would come back as a basePath
			// and an x-servers list the source never had (#833).
			return nil
		}
		url := src.BasePath
		if strings.HasPrefix(url, "//") {
			// A reference that begins with two slashes names a host, so the path
			// follows a dot segment, which resolving the reference removes.
			url = "/." + url
		}
		return []*parser.Server{{URL: url, Description: "Default server"}}
	}
	schemes := src.Schemes
	if len(schemes) == 0 {
		c.addInfoWithContext(result, docpath.RouteOf("servers"), "No schemes specified in OAS 2.0 document, using "+schemeHTTPS,
			"OAS 2.0 with no schemes is served under the scheme the document was fetched with")
		schemes = []string{schemeHTTPS}
	}
	return c.schemeServers(src, schemes)
}

// serverText is what a server made from a scheme says.
type serverText struct{ url, description string }

// schemeServers returns one server at the document's host and basePath for each
// scheme. The texts of a server are written once for each scheme and shared by
// every operation that names it, since a host may be long. Each place the output
// writes one still writes it whole.
func (c *Converter) schemeServers(doc *parser.OAS2Document, schemes []string) []*parser.Server {
	servers := make([]*parser.Server, 0, len(schemes))
	for _, scheme := range schemes {
		// The address, and a description naming the scheme.
		c.output.add(1, serverBytes+valueBytes+int64(2*len(scheme)+len(doc.Host)+len(doc.BasePath)))
		text, written := c.schemeTexts[scheme]
		if !written {
			text = serverText{
				url:         scheme + "://" + doc.Host + cmp.Or(doc.BasePath, "/"),
				description: fmt.Sprintf("Server with %s scheme", scheme),
			}
			if c.schemeTexts == nil {
				c.schemeTexts = make(map[string]serverText)
			}
			c.schemeTexts[scheme] = text
		}
		servers = append(servers, &parser.Server{URL: text.url, Description: text.description})
	}
	return servers
}

// convertOperationServers returns the servers of an OAS 2.0 operation: the list
// kept under x-servers in extra, the converted operation's extensions, or else
// what its own schemes say. Schemes that say something else than a kept list
// are reported.
func (c *Converter) convertOperationServers(op *parser.Operation, extra map[string]any, doc *parser.OAS2Document, result *ConversionResult, opPath docpath.Route) []*parser.Server {
	kept := c.restoreServers(extra, result, opPath)
	if kept == nil {
		return c.convertOperationSchemes(op, doc, result, opPath)
	}
	if len(op.Schemes) > 0 {
		addr, _, _, _, _ := oas2AddressOf(kept)
		if !addr.same(oas2Address{host: doc.Host, basePath: doc.BasePath, schemes: op.Schemes}) {
			c.addIssueWithContext(result, opPath.Field(extServers),
				"Servers are read from "+extServers+", which differ from the address the operation's schemes give at the document's host and basePath",
				fmt.Sprintf("The list amounts to host %q, basePath %q and schemes %v; the operation says schemes [%s] at the document's host %q and basePath %q, which are not read",
					quotedRef(addr.host), quotedRef(addr.basePath), addr.schemes, quotedList(op.Schemes, " "),
					quotedRef(doc.Host), quotedRef(doc.BasePath)))
		}
	}
	return kept
}

// convertOperationSchemes returns the servers an OAS 2.0 operation's own schemes
// amount to, which need the document's host to be said.
func (c *Converter) convertOperationSchemes(op *parser.Operation, doc *parser.OAS2Document, result *ConversionResult, opPath docpath.Route) []*parser.Server {
	if len(op.Schemes) == 0 {
		return nil
	}
	if doc.Host == "" {
		c.addIssueWithContext(result, opPath.Field("schemes"),
			fmt.Sprintf("The operation's schemes (%s) cannot be said without a host; dropped", quotedList(op.Schemes, ", ")),
			"An OAS 3.x server URL names a scheme only together with a host")
		return nil
	}
	return c.schemeServers(doc, op.Schemes)
}
