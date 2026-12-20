package joiner

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
)

// The joined document declares the first document's version, and a later
// document may be written for a newer one. What the declared version does not
// define is not written, and a warning names what each document loses, once
// per field (#771). fieldVersions says which version defines what.
//
// Each check reads a length or a version before anything else, so a join with
// nothing to report pays no allocation for it.

// namedInMessage is how many names a message lists before counting the rest.
// The warning's Context holds them all.
const namedInMessage = 10

// boundedList quotes the first namedInMessage names and counts the rest:
// "'a', 'b' and 3 more".
func boundedList(names []string) string {
	if len(names) <= namedInMessage {
		return quotedList(names)
	}
	return fmt.Sprintf("%s and %d more", quotedList(names[:namedInMessage]), len(names)-namedInMessage)
}

// declaredVersion returns the version the joined document declares, as
// written, and the version every check of what that version defines reads.
// Both come from one value, the first document's openapi field as
// statedVersion reads it, so what is written, what a warning names and what is
// left out cannot disagree. A version ParseVersion cannot read leaves the
// checks to the parse result's OASVersion.
func declaredVersion(doc parser.ParseResult) (string, parser.OASVersion) {
	text := statedVersion(doc)
	if version, ok := parser.ParseVersion(text); ok {
		return text, version
	}
	return text, doc.OASVersion
}

// statedVersion returns the version a document declares: its openapi or
// swagger field, else the parse result's version string, else the version the
// parse result names, since a document built in Go may carry only one of them.
func statedVersion(doc parser.ParseResult) string {
	switch d := doc.Document.(type) {
	case *parser.OAS3Document:
		if d != nil && d.OpenAPI != "" {
			return d.OpenAPI
		}
	case *parser.OAS2Document:
		if d != nil && d.Swagger != "" {
			return d.Swagger
		}
	}
	if doc.Version != "" {
		return doc.Version
	}
	return doc.OASVersion.String()
}

// sourceName names a document in a warning or an error message: its source
// path, or when it has none, its position among the documents joined, counted
// from 0 ("document 0" is the first), as the WarnGenericSourceName warning
// names it. Renaming, the namespace prefix, the
// collision handler and the collision report read the source path as given.
func sourceName(path string, index int) string {
	if path != "" {
		return path
	}
	return fmt.Sprintf("document %d", index)
}

// name returns how a warning names the document.
func (c documentContext) name() string { return sourceName(c.filePath, c.docIndex) }

// name returns how a warning names the document the value came from.
func (o schemaOrigin) name() string { return sourceName(o.filePath, o.docIndex) }

// withheldEntries reports that a document's entries in field, a map the joined
// document's version does not define, are not kept. names is sorted, and
// introduced is the version that defines the map.
func (j *Joiner) withheldEntries(field string, names []string, introduced parser.OASVersion, ctx documentContext, result *JoinResult) {
	j.withheld(field, names, fmt.Sprintf("$.%s.%s", field, names[0]), introduced, ctx, result)
}

// withheld reports that names, the values a document wrote in field, are not
// kept, since the joined document's version predates introduced. at is the
// JSON path of the first.
func (j *Joiner) withheld(field string, names []string, at string, introduced parser.OASVersion, ctx documentContext, result *JoinResult) {
	line, col := j.getLocation(ctx.filePath, at)
	result.AddWarning(newFieldNotInVersionWarning(fieldNotInVersion{
		subject:    field + " " + boundedList(names),
		plural:     len(names) != 1,
		missing:    field,
		path:       field,
		names:      names,
		sourceFile: ctx.name(),
		declared:   result.Version,
		introduced: introduced,
		line:       line,
		column:     col,
	}))
}

// keepWebhooks reports whether the joined document can hold a document's
// webhooks, and reports them as not kept when it cannot.
func (j *Joiner) keepWebhooks(webhooks map[string]*parser.PathItem, ctx documentContext, result *JoinResult) bool {
	if len(webhooks) == 0 || result.OASVersion >= webhooksIntroduced {
		return true
	}
	j.withheldEntries("webhooks", maputil.SortedKeys(webhooks), webhooksIntroduced, ctx, result)
	return false
}

// reportWebhookRefs warns, in document order, for each document whose
// webhooks the joined document does not keep, when what the joined document
// holds of that document, its view in views (from contributedViews), has a
// $ref or operationRef into them, since it names nothing in the joined
// document. A reference in a path item or component a collision strategy
// discarded is not in the joined document, so it is not counted.
func reportWebhookRefs(views []*parser.OAS3Document, result *JoinResult) {
	for _, ctx := range result.withheldWebhooks {
		first, count := "", 0
		walkRefs(views[ctx.docIndex], func(ref *string) bool {
			if _, into := pathutil.CutRefPrefix(*ref, "#/webhooks/"); !into {
				return true
			}
			if count == 0 || *ref < first {
				first = *ref
			}
			count++
			return true
		})
		if count > 0 {
			result.AddWarning(newWebhookRefsWarning(first, count, result.Version, ctx.name()))
		}
	}
}

// reportCarriedComponents warns for each map of joined, the joined document's
// components, that its version does not define and that holds entries all the
// same. It reads the merged maps, so it names what the collision strategy
// kept, whichever document wrote it.
func reportCarriedComponents(joined *parser.Components, result *JoinResult) {
	fields := newerFields[reflect.TypeFor[parser.Components]()]
	if joined == nil || result.OASVersion >= fields.latest {
		return
	}
	value := reflect.ValueOf(joined).Elem()
	for _, field := range fields.fields {
		f := value.Field(field.index)
		if result.OASVersion >= field.introduced || isUnset(f) {
			continue
		}
		names := make([]string, 0, f.Len())
		for _, key := range f.MapKeys() {
			names = append(names, key.String())
		}
		slices.Sort(names)
		result.AddWarning(newFieldBeyondVersionWarning("components."+field.name, names, result.Version, field.introduced))
	}
}

// keepDialect reports whether the joined document can hold the jsonSchemaDialect
// a document states, and reports it as not kept when it cannot.
func (j *Joiner) keepDialect(dialect string, ctx documentContext, result *JoinResult) bool {
	if dialect == "" || result.OASVersion >= dialectIntroduced {
		return true
	}
	j.withheld("jsonSchemaDialect", []string{dialect}, "$.jsonSchemaDialect", dialectIntroduced, ctx, result)
	return false
}

// objectInVersion clears from object, a pointer to one object of the joined
// document that the document ctx names wrote at path ("info",
// "info.license"), each field the joined document's version does not define,
// and reports each field once.
func (j *Joiner) objectInVersion(object any, path string, ctx documentContext, result *JoinResult) {
	for _, field := range clearNewer(object, result.OASVersion) {
		at := field.name
		if path != "" {
			at = path + "." + field.name
		}
		line, col := j.getLocation(ctx.filePath, "$."+at)
		result.AddWarning(newFieldNotInVersionWarning(fieldNotInVersion{
			subject:    at,
			missing:    field.name + " on " + article(objectName(object)),
			path:       at,
			names:      []string{field.name},
			sourceFile: ctx.name(),
			declared:   result.Version,
			introduced: field.introduced,
			line:       line,
			column:     col,
		}))
	}
}

// listed is one object of a list a document wrote, such as a tag or a server:
// label names it, and index is its position in the list as written.
type listed struct {
	label string
	index int
}

// clearedField gathers the objects of one list that set one field the joined
// document's version does not define.
type clearedField struct {
	field   versionedField
	objects []listed
}

// clearedFields gathers, per field, the objects of one list it was cleared
// from, in field order.
type clearedFields []clearedField

// add records that fields were cleared from the object o.
func (c *clearedFields) add(fields []versionedField, o listed) {
	for _, field := range fields {
		i := slices.IndexFunc(*c, func(f clearedField) bool { return f.field.index == field.index })
		if i < 0 {
			i = len(*c)
			*c = append(*c, clearedField{field: field})
		}
		(*c)[i].objects = append((*c)[i].objects, o)
	}
}

// report adds one warning per field, naming the objects that set it once each,
// in bytewise order of their labels, and locating the first named, where it is
// first written. path is the list's path ("tags"), noun what it holds ("tag"),
// and object the specification's name for one.
func (c clearedFields) report(j *Joiner, path, noun, object string, ctx documentContext, result *JoinResult) {
	slices.SortFunc(c, func(a, b clearedField) int { return a.field.index - b.field.index })
	for _, cleared := range c {
		slices.SortStableFunc(cleared.objects, func(a, b listed) int { return strings.Compare(a.label, b.label) })
		cleared.objects = slices.CompactFunc(cleared.objects, func(a, b listed) bool { return a.label == b.label })
		names := make([]string, len(cleared.objects))
		for i, o := range cleared.objects {
			names[i] = o.label
		}
		first := cleared.objects[0]
		at := fmt.Sprintf("%s[%d]", path, first.index)
		line, col := j.getLocation(ctx.filePath, "$."+at)
		what := noun
		if len(names) != 1 {
			what += "s"
		}
		result.AddWarning(newFieldNotInVersionWarning(fieldNotInVersion{
			subject:    fmt.Sprintf("%s on %s %s", cleared.field.name, what, boundedList(names)),
			missing:    cleared.field.name + " on " + article(object),
			path:       at,
			names:      names,
			sourceFile: ctx.name(),
			declared:   result.Version,
			introduced: cleared.field.introduced,
			line:       line,
			column:     col,
		}))
	}
}

// tagFieldsInVersion clears the fields the joined document's version does not
// define from tags, the joined document's own copies of tags the document ctx
// names wrote, and reports each field once. written is that document's list.
// tags follows written in order, skipping the tags a deduplicating merge
// dropped, so the position of each in written is found in one pass.
func (j *Joiner) tagFieldsInVersion(tags, written []*parser.Tag, ctx documentContext, result *JoinResult) {
	var cleared clearedFields
	nameAt := func(i int) (string, bool) {
		if written[i] == nil {
			return "", false
		}
		return written[i].Name, true
	}
	positionsIn(tags, len(written), nameAt, func(tag *parser.Tag, at int) {
		if fields := clearNewer(tag, result.OASVersion); len(fields) > 0 {
			cleared.add(fields, listed{label: tag.Name, index: at})
		}
	})
	cleared.report(j, "tags", "tag", objectName(&parser.Tag{}), ctx, result)
}

// positionsIn calls found with each tag of tags and its position in a list of
// count tags that tags follows in order, skipping some. nameAt returns the name
// at a position, and false where there is no tag. The list is read once, so
// each position is read at most once whatever the number of tags.
func positionsIn(tags []*parser.Tag, count int, nameAt func(int) (string, bool), found func(*parser.Tag, int)) {
	at := 0
	for _, tag := range tags {
		if tag == nil {
			continue
		}
		for at < count {
			if name, ok := nameAt(at); ok && name == tag.Name {
				break
			}
			at++
		}
		found(tag, at)
		at++
	}
}

// serversInVersion clears the fields the joined document's version does not
// define from servers, copies of the list the document ctx names wrote at
// path, and reports each field once. A Server Variable Object has every field
// in every version, so its variables are left alone; the test of fieldVersions
// fails, naming the field, once one does not.
func (j *Joiner) serversInVersion(servers []*parser.Server, path string, ctx documentContext, result *JoinResult) {
	var cleared clearedFields
	for i, server := range servers {
		if server == nil {
			continue
		}
		if fields := clearNewer(server, result.OASVersion); len(fields) > 0 {
			cleared.add(fields, listed{label: server.URL, index: i})
		}
	}
	cleared.report(j, path, "server", objectName(&parser.Server{}), ctx, result)
}

// article puts "a" or "an" before an object's name.
func article(object string) string {
	if strings.ContainsRune("AEIOU", rune(object[0])) {
		return "an " + object
	}
	return "a " + object
}

// rootInVersion clears from the joined document's own objects each field its
// declared version does not define, and reports it: info and externalDocs,
// which the first document wrote, and servers, which the document serversFrom
// names wrote. The root's own fields of that kind are left out and reported
// as each document is merged: webhooks by keepWebhooks, jsonSchemaDialect by
// keepDialect, and $self by checkSelf (joinedSelf decides the one the joined
// document keeps).
func (j *Joiner) rootInVersion(info *parser.Info, externalDocs *parser.ExternalDocs, servers []*parser.Server, docs []parser.ParseResult, serversFrom int, result *JoinResult) {
	first := documentContext{filePath: docs[0].SourcePath}
	if info != nil {
		j.objectInVersion(info, "info", first, result)
		j.objectInVersion(info.License, "info.license", first, result)
		j.objectInVersion(info.Contact, "info.contact", first, result)
	}
	j.objectInVersion(externalDocs, "externalDocs", first, result)
	j.serversInVersion(servers, "servers", documentContext{filePath: docs[serversFrom].SourcePath, docIndex: serversFrom}, result)
}

// serversCopiedInVersion returns servers, a list the document ctx names
// wrote, as given when each field it sets is one the joined document's
// version defines, and otherwise a copy without the others, which it reports.
// copied says which.
func (j *Joiner) serversCopiedInVersion(servers []*parser.Server, ctx documentContext, result *JoinResult) (_ []*parser.Server, copied bool) {
	if !slices.ContainsFunc(servers, func(server *parser.Server) bool { return setsNewer(server, result.OASVersion) }) {
		return servers, false
	}
	servers = copyServers(servers)
	j.serversInVersion(servers, "servers", ctx, result)
	return servers, true
}
