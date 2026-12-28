// self_types.go reports the types that hold themselves because several schemas
// come to one Go type name.

package generator

import (
	"fmt"
	"strings"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/internal/stringutil"
	"github.com/erraggy/oastools/parser"
)

// reportSelfTypes warns about each kept schema whose type is an alias of itself,
// or a struct holding itself by value, because a $ref to a skipped schema is
// typed as one that is kept. Go refuses such a type.
//
// A $ref counts as one to a skipped schema only when it is written as refTo
// gives it. resolveRef types a $ref it does not know by its last segment, so a
// type can also refer to itself through a place inside a schema, a
// percent-encoded pointer or another document, and nothing is reported for
// those. Nor is a schema written with no value among the skipped ones.
//
// kept holds the schemas a type is generated for, in name order, and skipped the
// names of those left out for a type name already taken. path is where the
// document holds them, and refTo gives the $ref to a schema by name.
// allOfLastSegment says whether a field of an allOf member is a pointer when only
// the last segment of its $ref comes to the name of the type that holds it, as it
// is for OAS 2.0. A field of the type itself is a pointer in every version.
func (b *baseCodeGenerator) reportSelfTypes(kept []schemaEntry, skipped []string, path string, refTo func(string) string, allOfLastSegment bool) {
	if len(skipped) == 0 {
		return
	}
	skippedRefs := make(map[string]string, len(skipped))
	for _, name := range skipped {
		skippedRefs[refTo(name)] = name
	}
	held := make(map[string][]string, len(kept))
	targets := make(map[string][]string, len(kept))
	for _, entry := range kept {
		typeName := toTypeName(entry.name)
		held[typeName] = b.refsHeldByValue(typeName, entry.schema, allOfLastSegment)
		for _, ref := range held[typeName] {
			targets[typeName] = append(targets[typeName], b.resolveRef(ref))
		}
	}

	cycles := typeCycles(targets)
	through := make(map[string]map[string]bool)
	for holder, refs := range held {
		for i, ref := range refs {
			name, ok := skippedRefs[ref]
			target := targets[holder][i]
			if !ok || cycles[target] != cycles[holder] {
				continue
			}
			if through[target] == nil {
				through[target] = make(map[string]bool)
			}
			through[target][name] = true
		}
	}
	for _, entry := range kept {
		typeName := toTypeName(entry.name)
		if names := through[typeName]; len(names) > 0 {
			b.addIssue(path+"."+entry.name, selfTypeMessage(typeName, maputil.SortedKeys(names)), SeverityWarning)
		}
	}
}

// typeCycles gives each type a number, the same for two types exactly when each
// is reached from the other through targets (Tarjan's strongly connected
// components). Its cost grows with the number of targets, not with the length of
// the chains.
func typeCycles(targets map[string][]string) map[string]int {
	order := make(map[string]int, len(targets))
	cycles := make(map[string]int, len(targets))
	var open []string
	var visit func(name string) int
	visit = func(name string) int {
		number := len(order) + 1
		order[name] = number
		open = append(open, name)
		lowest := number
		for _, target := range targets[name] {
			if order[target] == 0 {
				lowest = min(lowest, visit(target))
			} else if cycles[target] == 0 {
				lowest = min(lowest, order[target])
			}
		}
		if lowest == number {
			for {
				last := open[len(open)-1]
				open = open[:len(open)-1]
				cycles[last] = number
				if last == name {
					break
				}
			}
		}
		return lowest
	}
	for name := range targets {
		if order[name] == 0 {
			visit(name)
		}
	}
	return cycles
}

// selfTypeMessage says that a type refers to itself through the named schemas.
func selfTypeMessage(typeName string, through []string) string {
	if len(through) == 1 {
		return fmt.Sprintf("type %s refers to itself through the skipped schema %q: "+
			"the generated package will not build; rename one of the two schemas", stringutil.Quoted(typeName), stringutil.Quoted(through[0]))
	}
	quoted := make([]string, len(through))
	for i, name := range through {
		quoted[i] = fmt.Sprintf("%q", stringutil.Quoted(name))
	}
	return fmt.Sprintf("type %s refers to itself through the skipped schemas %s: "+
		"the generated package will not build; rename the schemas so that each has a type name of its own",
		stringutil.Quoted(typeName), strings.Join(quoted, ", "))
}

// refsHeldByValue returns the $refs whose types the type generated for schema is
// an alias of, embeds, or has a field of. A pointer, a slice or a map of a type
// does not hold it.
func (b *baseCodeGenerator) refsHeldByValue(typeName string, schema *parser.Schema, allOfLastSegment bool) []string {
	if schema == nil {
		return nil
	}
	if schema.Ref != "" {
		return []string{schema.Ref}
	}
	switch getSchemaType(schema) {
	case "object":
		return b.fieldRefsHeldByValue(nil, typeName, schema, true)
	case "array", "string", "integer", "number", "boolean":
		return nil
	}
	var refs []string
	for _, member := range schemautil.Members(schema.AllOf) {
		if member.Ref != "" {
			refs = append(refs, member.Ref)
			continue
		}
		refs = b.fieldRefsHeldByValue(refs, typeName, member, allOfLastSegment)
	}
	return refs
}

// fieldRefsHeldByValue appends to refs the $ref of each property of schema whose
// field is not a pointer. A field of typeName itself is one, and lastSegment says
// whether a field is one when only the last segment of its $ref comes to typeName.
func (b *baseCodeGenerator) fieldRefsHeldByValue(refs []string, typeName string, schema *parser.Schema, lastSegment bool) []string {
	for _, name := range maputil.SortedKeys(schema.Properties) {
		property := schema.Properties[name]
		if property == nil || property.Ref == "" {
			continue
		}
		if b.g.UsePointers && !isRequired(schema.Required, name) {
			continue
		}
		if b.resolveRef(property.Ref) == typeName || lastSegment && isSelfReference(property, typeName) {
			continue
		}
		refs = append(refs, property.Ref)
	}
	return refs
}
