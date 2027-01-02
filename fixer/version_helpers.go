// version_helpers.go provides version-agnostic helpers for OAS 2.0 and 3.x fixes

package fixer

import (
	"fmt"
	"slices"
	"sort"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// schemaPathPrefix returns the JSON path prefix for schemas based on OAS version.
func schemaPathPrefix(version parser.OASVersion) string {
	if version == parser.OASVersion20 {
		return "definitions"
	}
	return "components.schemas"
}

// buildRefRenameMap creates what the rename looks a $ref up in: a map of old
// refs to new refs, and each schema under the name it had. It is called once
// the document holds every renamed schema under its new name, which is where
// it finds them.
//
// Each rename registers two keys, matching the two-step lookup in
// [lookupRenamedRef]: the name exactly as the document spells it, and the name
// with both escaping conventions reversed. The exact key is what lets a
// component genuinely named "Foo%20Bar[Pet]" match a $ref spelling it the same
// way; the decoded key is what lets any of the encodings a generator might emit
// match a name that carries none of them. Registering only one of the two loses
// whichever case it does not cover.
//
// Exact keys are registered first and never overwritten, so a decoded key that
// would collide with another rename's exact spelling loses to it.
//
// A decoded key is not the name of a schema, so its value begins with
// [decodedMark]: a reference that is such a key as a whole is rewritten, and a
// pointer that goes on past one is not taken to lead into the schema.
//
// The decoded pass runs in sorted order because two names can share a decoded
// form without either being it — "A%2FB[Pet]" and "A~1B[Pet]" both reduce to
// "A/B[Pet]" — and only one of them can claim that key. Ranging over the map
// would hand it to a different rename on each run, so a $ref spelled that way
// would resolve to a different schema run to run.
//
// Values are ready to write into a $ref, so the new name is escaped per RFC
// 6901: a name containing "/" or "~" must build the pointer that reaches the
// renamed component.
//
// kept lists the schemas that keep their names. Each is registered too, exactly
// as spelled and with an empty value, which means the schema is held and a
// reference to it stands. Without that, a reference to one, or into one, could
// be taken for another schema's decoded spelling ("PetA" beside a renamed
// "Pet%41"), or for a pointer into a renamed schema an earlier part of its name
// denotes. They are registered first, so no decoded spelling takes their place.
func buildRefRenameMap(renames map[string]string, kept []string, accessor parser.DocumentAccessor) refRenameMap {
	prefix := accessor.SchemaRefPrefix()
	refs := make(map[string]string, len(renames)*2+len(kept))
	held := accessor.GetSchemas()
	schemas := make(map[string]*parser.Schema, len(renames)+len(kept))
	for _, name := range kept {
		refs[prefix+name] = ""
		schemas[name] = held[name]
	}

	oldNames := make([]string, 0, len(renames))
	for oldName, newName := range renames {
		refs[prefix+oldName] = prefix + pathutil.EscapeRefToken(newName)
		oldNames = append(oldNames, oldName)
		schemas[oldName] = held[newName]
	}
	sort.Strings(oldNames)

	for _, oldName := range oldNames {
		decoded := prefix + pathutil.DecodeRefToken(oldName)
		if _, taken := refs[decoded]; !taken {
			refs[decoded] = decodedMark + prefix + pathutil.EscapeRefToken(renames[oldName])
		}
	}

	return refRenameMap{
		refs:     refs,
		answers:  make(map[string]string),
		mappings: make(map[string]string),
		schemas:  schemas,
		visited:  new(visited),
	}
}

// quotedName returns a name out of the document as a description quotes it. A
// long one keeps both ends, since what tells two generated names apart, a type
// or a number, is often at the end. Names of a few hundred bytes, which fully
// qualified generic types have, are quoted whole.
func quotedName(name string) string {
	return stringutil.QuotedPath(name)
}

// createMissingPathParameter creates a new path parameter for the given OAS version.
// OAS 2.0 uses Type/Format directly, OAS 3.x uses Schema.
func createMissingPathParameter(paramName, paramType, paramFormat string, isOAS2 bool) *parser.Parameter {
	param := &parser.Parameter{
		Name:     paramName,
		In:       parser.ParamInPath,
		Required: true, // Path parameters are always required
	}

	if isOAS2 {
		param.Type = paramType
		if paramFormat != "" {
			param.Format = paramFormat
		}
	} else {
		schema := &parser.Schema{Type: paramType}
		if paramFormat != "" {
			schema.Format = paramFormat
		}
		param.Schema = schema
	}

	return param
}

// buildMissingParamDescription creates a description for a missing path parameter fix.
func buildMissingParamDescription(paramName, paramType, paramFormat string) string {
	desc := fmt.Sprintf("Added missing path parameter '%s' (type: %s", quotedName(paramName), paramType)
	if paramFormat != "" {
		desc += fmt.Sprintf(", format: %s", paramFormat)
	}
	desc += ")"
	return desc
}

// undeclaredTemplateParams returns the parameter names of a path template that
// the path item's own parameters do not account for, each once, in sorted order.
// These are the names an operation of the path item has to declare itself.
//
// This is worked out once for the path item, and not for each operation: a
// template and a path item's parameter list are as long as the document's
// author likes, and reading either again for each operation costs its length
// times the number of operations.
//
// Declared parameters may be $refs into the document's reusable parameter
// definitions, so resolver is used to look through them. When a $ref cannot be
// resolved no name is returned, so no parameter is added to any operation of
// the path item: adding one that the reference already declares would produce a
// duplicate name+location, which is worse than leaving the spec as-is.
func undeclaredTemplateParams(pathPattern string, pathItem *parser.PathItem, resolver paramutil.Resolver) templateParams {
	params := readTemplateParams(pathPattern)
	if len(params.names) == 0 {
		return templateParams{}
	}
	declared, complete := resolver.DeclaredPathParams(pathItem.Parameters)
	if !complete {
		return templateParams{}
	}
	params.names = slices.DeleteFunc(params.names, func(name string) bool { return params.accountedFor(name, declared) })
	return params
}

// findMissingPathParams finds the path parameters an operation is missing,
// given the parameters it declares. undeclared is what undeclaredTemplateParams
// returned for the operation's path item, and the result keeps its sorted order.
//
// A parameter the operation declares may be a $ref too. When one cannot be
// resolved no parameters are reported missing, for the reason given above.
func findMissingPathParams(undeclared templateParams, parameters []*parser.Parameter, resolver paramutil.Resolver) []string {
	if len(undeclared.names) == 0 {
		return nil
	}

	declared, complete := resolver.DeclaredPathParams(parameters)
	if !complete {
		return nil
	}

	// No list is made for an operation that declares them all.
	var missing []string
	for _, paramName := range undeclared.names {
		if !undeclared.accountedFor(paramName, declared) {
			missing = append(missing, paramName)
		}
	}
	return missing
}

// pruneSchemas removes unreferenced schemas from a schema map and returns the fixes.
// held is the document's field, which is given a map of its own before a
// schema is removed (see ownMap).
// The accessor parameter provides version-agnostic access to schema reference prefixes.
func (f *Fixer) pruneSchemas(
	held *map[string]*parser.Schema,
	collector *RefCollector,
	accessor parser.DocumentAccessor,
	result *FixResult,
) {
	schemas := *held
	if len(schemas) == 0 {
		return
	}

	// Build the set of transitively referenced schemas
	referenced := buildReferencedSchemaSet(collector, schemas, accessor)

	// Sort schema names for deterministic output
	schemaNames := maputil.SortedKeys(schemas)

	// Remove unreferenced schemas
	pathPrefix := schemaPathPrefix(accessor.GetVersion())
	own := false
	for _, name := range schemaNames {
		if !referenced[name] {
			if !own {
				schemas, own = ownMap(held), true
			}
			delete(schemas, name)

			f.addFix(result, func() Fix {
				return Fix{
					Type:        FixTypePrunedUnusedSchema,
					Path:        fmt.Sprintf("%s.%s", pathPrefix, name),
					Description: fmt.Sprintf("removed unreferenced schema '%s'", quotedName(name)),
					Before:      name,
					After:       nil,
				}
			})
		}
	}
}

// renameInvalidSchemas renames schemas with invalid characters and returns the ref rename map.
// held is the document's field, which is given a map of its own before a
// schema is renamed (see ownMap).
// The accessor parameter provides version-agnostic access to schema reference prefixes.
func (f *Fixer) renameInvalidSchemas(
	held *map[string]*parser.Schema,
	accessor parser.DocumentAccessor,
	result *FixResult,
) refRenameMap {
	schemas := *held
	if len(schemas) == 0 {
		return refRenameMap{}
	}

	// Sort the candidates before assigning new names. Two names can transform to
	// the same result — "Resp[a/b.Pet]" and "Resp[a.b.Pet]" both reduce to
	// "RespOfa.b.Pet" — and the loser takes the numeric suffix
	// schemaNamer appends. Ranging over the map instead would hand that
	// suffix to a different schema on each run.
	charset := charsetForVersion(accessor.GetVersion())

	candidates := make([]string, 0, len(schemas))
	var kept []string
	for name := range schemas {
		if hasInvalidSchemaNameChars(name, charset) {
			candidates = append(candidates, name)
		} else {
			kept = append(kept, name)
		}
	}
	sort.Strings(candidates)

	// Build rename map: old name -> new name.
	//
	// No candidate can transform to itself — it was selected for containing a
	// character transformSchemaName always removes — so every candidate yields a
	// real rename and none needs a no-op guard here.
	namer := newSchemaNamer(schemas, len(candidates))
	for _, name := range candidates {
		namer.rename(name, transformSchemaName(name, f.GenericNamingConfig, charset))
	}
	renames := namer.renames

	if len(renames) == 0 {
		return refRenameMap{}
	}

	// Already sorted, so the fixes are recorded in a deterministic order.
	oldNames := candidates

	// Apply renames to schemas map and record fixes
	schemas = ownMap(held)
	pathPrefix := schemaPathPrefix(accessor.GetVersion())
	for _, oldName := range oldNames {
		newName := renames[oldName]
		schema := schemas[oldName]
		delete(schemas, oldName)
		schemas[newName] = schema

		f.addFix(result, func() Fix {
			return Fix{
				Type:        FixTypeRenamedGenericSchema,
				Path:        fmt.Sprintf("%s.%s", pathPrefix, oldName),
				Description: fmt.Sprintf("renamed schema '%s' to '%s'", quotedName(oldName), quotedName(newName)),
				Before:      oldName,
				After:       newName,
			}
		})
	}

	// Build and return ref renames map
	return buildRefRenameMap(renames, kept, accessor)
}
