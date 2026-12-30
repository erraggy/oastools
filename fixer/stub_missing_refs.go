// This file implements stubbing for missing local $ref targets.
// When a document references schemas or responses that don't exist,
// this fixer creates empty stub definitions to make the document structurally valid.

package fixer

import (
	"fmt"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// StubConfig configures how missing reference stubs are created.
type StubConfig struct {
	// ResponseDescription is the description text for stub responses.
	// If empty, defaults to DefaultStubConfig().ResponseDescription.
	ResponseDescription string
}

// DefaultStubConfig returns the default configuration for stub creation.
func DefaultStubConfig() StubConfig {
	return StubConfig{
		ResponseDescription: "Auto-generated stub for missing reference",
	}
}

// missingRefName returns the name to add a stub under for a reference of the
// kind prefix starts, or "" when the reference is not of that kind, names no
// component (nothing follows the prefix, so the name is empty), leads to or
// into an entry the document holds, or percent-encodes its prefix and goes on
// past a name. [pathutil.ResolvePointer] reads that last kind only decoded as a
// whole, where it leads into the entry of that name, so an entry under all of
// its text is one it never reaches.
func missingRefName[V any](entries map[string]*V, ref, prefix string) string {
	rest, ok := pathutil.CutRefPrefix(ref, prefix)
	if !ok || holdsRefTarget(entries, rest) {
		return ""
	}
	if !strings.HasPrefix(ref, prefix) {
		if _, deeper := cutDecoded(rest); deeper != "" {
			return ""
		}
	}
	return stubName(ref, prefix, rest)
}

// missingRefNames returns the names to add stubs under for refs, each once, in
// the order of the first reference to it. Every name is decided against the
// entries the document was given, before any stub is added, so which stubs are
// added does not depend on the order the references sort in.
func missingRefNames[V any](entries map[string]*V, refs []string, prefix string) []string {
	var names []string
	var seen map[string]struct{}
	for _, ref := range refs {
		name := missingRefName(entries, ref, prefix)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		if seen == nil {
			seen = make(map[string]struct{})
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	return names
}

// stubMissingRefsOAS2 creates stub definitions for unresolved local references
// in an OAS 2.0 document.
func (f *Fixer) stubMissingRefsOAS2(doc *parser.OAS2Document, result *FixResult) {
	if doc == nil {
		return
	}

	// Collect all refs in the document
	collector := newPassCollector(parser.OASVersion20)
	collector.CollectOAS2(doc)
	collector.logWarnings()

	// Check schema refs and stub missing ones
	// Sort refs for deterministic output order
	schemaRefs := maputil.SortedKeys(collector.RefsByType[RefTypeSchema])
	for _, name := range missingRefNames(doc.Definitions, schemaRefs, pathutil.RefPrefixDefinitions) {
		f.stubSchemaOAS2(doc, name, result)
	}

	// Check response refs and stub missing ones
	// Sort refs for deterministic output order
	responseRefs := maputil.SortedKeys(collector.RefsByType[RefTypeResponse])
	for _, name := range missingRefNames(doc.Responses, responseRefs, pathutil.RefPrefixResponses) {
		f.stubResponseOAS2(doc, name, result)
	}
}

// stubSchemaOAS2 creates a stub schema definition in an OAS 2.0 document.
func (f *Fixer) stubSchemaOAS2(doc *parser.OAS2Document, name string, result *FixResult) {
	// Initialize definitions map if nil
	if doc.Definitions == nil {
		doc.Definitions = make(map[string]*parser.Schema)
	}

	// Create empty stub schema
	stub := &parser.Schema{}

	// Add to definitions
	doc.Definitions[name] = stub

	// Record fix
	f.addFix(result, func() Fix {
		return Fix{
			Type:        FixTypeStubMissingRef,
			Path:        fmt.Sprintf("definitions.%s", name),
			Description: "Created stub schema for missing reference " + stringutil.QuotedPath(pathutil.DefinitionRef(name)),
			Before:      nil,
			After:       stub,
		}
	})
}

// stubResponseOAS2 creates a stub response definition in an OAS 2.0 document.
func (f *Fixer) stubResponseOAS2(doc *parser.OAS2Document, name string, result *FixResult) {
	// Initialize responses map if nil
	if doc.Responses == nil {
		doc.Responses = make(map[string]*parser.Response)
	}

	// Get description from config, use default if empty
	description := f.StubConfig.ResponseDescription
	if description == "" {
		description = DefaultStubConfig().ResponseDescription
	}

	// Create stub response with required description
	stub := &parser.Response{
		Description: description,
	}

	// Add to responses
	doc.Responses[name] = stub

	// Record fix
	f.addFix(result, func() Fix {
		return Fix{
			Type:        FixTypeStubMissingRef,
			Path:        fmt.Sprintf("responses.%s", name),
			Description: "Created stub response for missing reference " + stringutil.QuotedPath(pathutil.ResponseRef(name, true)),
			Before:      nil,
			After:       stub,
		}
	})
}

// stubMissingRefsOAS3 creates stub definitions for unresolved local references
// in an OAS 3.x document.
func (f *Fixer) stubMissingRefsOAS3(doc *parser.OAS3Document, result *FixResult) {
	if doc == nil {
		return
	}

	// Collect all refs in the document
	collector := newPassCollector(doc.OASVersion)
	collector.CollectOAS3(doc)
	collector.logWarnings()

	// Check schema refs and stub missing ones
	// Sort refs for deterministic output order
	schemaRefs := maputil.SortedKeys(collector.RefsByType[RefTypeSchema])
	var schemas map[string]*parser.Schema
	var responses map[string]*parser.Response
	if doc.Components != nil {
		schemas, responses = doc.Components.Schemas, doc.Components.Responses
	}
	for _, name := range missingRefNames(schemas, schemaRefs, pathutil.RefPrefixSchemas) {
		f.stubSchemaOAS3(doc, name, result)
	}

	// Check response refs and stub missing ones
	// Sort refs for deterministic output order
	responseRefs := maputil.SortedKeys(collector.RefsByType[RefTypeResponse])
	for _, name := range missingRefNames(responses, responseRefs, pathutil.RefPrefixResponses3) {
		f.stubResponseOAS3(doc, name, result)
	}
}

// stubSchemaOAS3 creates a stub schema definition in an OAS 3.x document.
func (f *Fixer) stubSchemaOAS3(doc *parser.OAS3Document, name string, result *FixResult) {
	// Initialize Components if nil
	if doc.Components == nil {
		doc.Components = &parser.Components{}
	}

	// Initialize schemas map if nil
	if doc.Components.Schemas == nil {
		doc.Components.Schemas = make(map[string]*parser.Schema)
	}

	// Create empty stub schema
	stub := &parser.Schema{}

	// Add to schemas
	doc.Components.Schemas[name] = stub

	// Record fix
	f.addFix(result, func() Fix {
		return Fix{
			Type:        FixTypeStubMissingRef,
			Path:        fmt.Sprintf("components.schemas.%s", name),
			Description: "Created stub schema for missing reference " + stringutil.QuotedPath(pathutil.SchemaRef(name)),
			Before:      nil,
			After:       stub,
		}
	})
}

// stubResponseOAS3 creates a stub response definition in an OAS 3.x document.
func (f *Fixer) stubResponseOAS3(doc *parser.OAS3Document, name string, result *FixResult) {
	// Initialize Components if nil
	if doc.Components == nil {
		doc.Components = &parser.Components{}
	}

	// Initialize responses map if nil
	if doc.Components.Responses == nil {
		doc.Components.Responses = make(map[string]*parser.Response)
	}

	// Get description from config, use default if empty
	description := f.StubConfig.ResponseDescription
	if description == "" {
		description = DefaultStubConfig().ResponseDescription
	}

	// Create stub response with required description
	stub := &parser.Response{
		Description: description,
	}

	// Add to responses
	doc.Components.Responses[name] = stub

	// Record fix
	f.addFix(result, func() Fix {
		return Fix{
			Type:        FixTypeStubMissingRef,
			Path:        fmt.Sprintf("components.responses.%s", name),
			Description: "Created stub response for missing reference " + stringutil.QuotedPath(pathutil.ResponseRef(name, false)),
			Before:      nil,
			After:       stub,
		}
	})
}
