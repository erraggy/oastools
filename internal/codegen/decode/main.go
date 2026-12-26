// Package main generates decodeFromMap methods for parser package types.
//
// This generator uses go/types to introspect parser package struct types that
// have an Extra map[string]any field, and generates decodeFromMap methods that
// populate struct fields from a map[string]any, which is how every parse builds
// its document. Beside each it generates the check that reports a value of the
// wrong type and the list of keys the type declares.
//
// Usage:
//
//	go run ./internal/codegen/decode
//	go run ./internal/codegen/decode -check  # verify freshness
//
// Or via go generate:
//
//	//go:generate go run ../internal/codegen/decode
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/format"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"text/template"

	"golang.org/x/tools/go/packages"

	"github.com/erraggy/oastools/internal/stringutil"
)

// decodeTarget holds metadata for a single struct type that will get a
// generated decodeFromMap method.
type decodeTarget struct {
	Name   string
	Fields []fieldInfo
	// Keys are the keys the type declares, sorted, whether or not a field has
	// a decode strategy. Any other key of the object is kept in Extra.
	Keys []string
}

// fieldInfo describes one struct field and the decode strategy to use.
type fieldInfo struct {
	FieldName string // Go field name
	JSONKey   string // JSON/YAML key from struct tag
	Strategy  string // decode strategy key
	ElemType  string // element type name for slices/maps of OAS structs
	// SkipCheck is set on an absent_string field whose key another field already
	// holds as a string, so the key is type-checked once.
	SkipCheck bool
}

// polymorphicFields maps "StructName.FieldName" to true for fields where
// `any` means "*Schema or bool" rather than plain any.
var polymorphicFields = map[string]bool{
	"Schema.Items":                 true,
	"Schema.AdditionalItems":       true,
	"Schema.AdditionalProperties":  true,
	"Schema.UnevaluatedItems":      true,
	"Schema.UnevaluatedProperties": true,
}

// absenceFlags maps "StructName.FieldName" to the JSON key whose absence the
// field records. The field is a bool excluded from the serialized form, so it has
// no key of its own, and it is true unless a string was written under the key.
// ServerVariable.DefaultAbsent is one: "" is a valid default, and a string field
// cannot tell it from a default that was never written.
var absenceFlags = map[string]string{
	"ServerVariable.DefaultAbsent": "default",
}

// emptyFlags maps "StructName.FieldName" to the JSON key of a string field for
// which the field records that "" was written. Like an absence flag it is a bool
// with no key of its own.
var emptyFlags = map[string]string{
	"Response.EmptyDescription": "description",
}

// falseFlags maps "StructName.FieldName" to the JSON key of a bool field for which
// the field records that false was written. It has no key of its own either.
var falseFlags = map[string]string{
	"Encoding.AllowReservedFalse": "allowReserved",
}

// stringOrObjectFields maps "StructName.FieldName" to true for pointer-to-OAS-struct
// fields that a document may also spell as a bare string. Schema.Discriminator is
// an object in OAS 3.0+ but a plain string in OAS 2.0, so the default oas_ptr
// strategy (which only matches map[string]any) would silently drop the 2.0 form.
var stringOrObjectFields = map[string]bool{
	"Schema.Discriminator": true,
}

// oasStructTypes is populated during discovery with the names of all struct
// types in the parser package that have an Extra map[string]any field.
var oasStructTypes = map[string]bool{}

func main() {
	check := flag.Bool("check", false, "Compare generated output with existing file and exit non-zero if stale")
	flag.Parse()

	// Determine paths relative to working directory. The generator can be
	// invoked from the project root (go run ./internal/codegen/decode) or
	// from the parser directory (go generate).
	parserDir := "parser"
	outputPath := filepath.Join("parser", "zz_generated_decode.go")
	if _, err := os.Stat("parser"); os.IsNotExist(err) {
		// Likely running from the parser directory via go generate
		parserDir = "."
		outputPath = "zz_generated_decode.go"
	}

	// Resolve the absolute path for the overlay key. go/packages uses
	// absolute paths internally, so the overlay key must match.
	absOutput, err := filepath.Abs(outputPath)
	if err != nil {
		fatal("failed to resolve absolute path for %s: %v", outputPath, err)
	}

	// Use an overlay to replace the generated file with a minimal stub.
	// This prevents stale method signatures from causing type errors
	// during package loading, while keeping decode_helpers.go compilable
	// by providing every method it references.
	stub := []byte(`package parser

func (x *OAS2Document) decodeFromMap(m map[string]any)  {}
func (x *OAS3Document) decodeFromMap(m map[string]any)  {}
func (x *Schema) decodeFromMap(m map[string]any)        {}
func (x *PathItem) decodeFromMap(m map[string]any)      {}
func (x *Response) decodeFromMap(m map[string]any)      {}
func (x *Discriminator) decodeFromMap(m map[string]any) {}
func (x *Reference) decodeFromMap(m map[string]any)     {}

func checkSchema(m map[string]any, f *faults) {}
func checkPathItem(m map[string]any, f *faults) {}
func checkResponse(m map[string]any, f *faults) {}
func checkDiscriminator(m map[string]any, f *faults) {}
func checkReference(m map[string]any, f *faults) {}
func checkServerVariable(m map[string]any, f *faults) {}
func checkOAS2Document(m map[string]any, f *faults) {}
func checkOAS3Document(m map[string]any, f *faults) {}
`)

	stub = append(stub, declaresStubs(parserDir, filepath.Base(outputPath))...)

	// Load the parser package using go/types
	cfg := &packages.Config{
		Mode:    packages.NeedTypes | packages.NeedSyntax | packages.NeedName,
		Dir:     parserDir,
		Overlay: map[string][]byte{absOutput: stub},
	}
	pkgs, err := packages.Load(cfg, ".")
	if err != nil {
		fatal("failed to load parser package: %v", err)
	}
	if len(pkgs) == 0 {
		fatal("no packages found")
	}
	pkg := pkgs[0]
	if len(pkg.Errors) > 0 {
		for _, e := range pkg.Errors {
			fmt.Fprintf(os.Stderr, "package error: %v\n", e)
		}
		fatal("package has errors")
	}

	scope := pkg.Types.Scope()

	// Phase 1: Discover all struct types with Extra map[string]any field
	var targetNames []string
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		tn, ok := obj.(*types.TypeName)
		if !ok {
			continue
		}
		st, ok := tn.Type().Underlying().(*types.Struct)
		if !ok {
			continue
		}
		if hasExtraField(st) {
			oasStructTypes[name] = true
			targetNames = append(targetNames, name)
		}
	}
	sort.Strings(targetNames)

	// Responses lacks Extra but has a hand-written decodeFromMap method,
	// so it must be registered as an OAS struct type for classifyField to
	// recognize *Responses fields (e.g., Operation.Responses) as oas_ptr.
	oasStructTypes["Responses"] = true

	// Phase 2: For each discovered type, introspect fields and classify
	targets := make([]decodeTarget, 0, len(targetNames))
	for _, name := range targetNames {
		// Responses gets a hand-written method
		if name == "Responses" {
			continue
		}

		obj := scope.Lookup(name)
		st := obj.Type().Underlying().(*types.Struct)

		var fields []fieldInfo
		var keys []string
		for i := range st.NumFields() {
			f := st.Field(i)
			tag := st.Tag(i)

			// Skip unexported fields
			if !f.Exported() {
				continue
			}

			fieldName := f.Name()

			if key, ok := absenceFlags[name+"."+fieldName]; ok {
				fields = append(fields, fieldInfo{FieldName: fieldName, JSONKey: key, Strategy: "absent_string"})
				keys = append(keys, key)
				continue
			}

			if key, ok := emptyFlags[name+"."+fieldName]; ok {
				fields = append(fields, fieldInfo{FieldName: fieldName, JSONKey: key, Strategy: "empty_string"})
				continue
			}

			if key, ok := falseFlags[name+"."+fieldName]; ok {
				fields = append(fields, fieldInfo{FieldName: fieldName, JSONKey: key, Strategy: "written_false"})
				continue
			}

			// Parse the JSON key from the struct tag
			jsonKey := parseJSONKey(tag)
			if jsonKey == "" {
				// No json tag or json:"-" — skip
				continue
			}
			keys = append(keys, jsonKey)

			// Classify the field type into a decode strategy
			strategy, elemType := classifyField(name, fieldName, f.Type())
			if strategy == "" {
				// Warn about skipped fields so silent data loss is visible.
				// Fields intentionally skipped (Extra, OASVersion) are
				// handled before classifyField returns ("", "").
				if fieldName != "Extra" {
					fmt.Fprintf(os.Stderr, "warning: skipping %s.%s (type %s): no decode strategy\n",
						name, fieldName, types.TypeString(f.Type(), nil))
				}
				continue
			}

			fields = append(fields, fieldInfo{
				FieldName: fieldName,
				JSONKey:   jsonKey,
				Strategy:  strategy,
				ElemType:  elemType,
			})
		}

		for i := range fields {
			if fields[i].Strategy != "absent_string" {
				continue
			}
			for _, other := range fields {
				if other.Strategy == "string" && other.JSONKey == fields[i].JSONKey {
					fields[i].SkipCheck = true
				}
			}
		}

		sort.Strings(keys)
		keys = slices.Compact(keys)

		targets = append(targets, decodeTarget{
			Name:   name,
			Fields: fields,
			Keys:   keys,
		})
	}

	// Phase 3: Generate code using template
	tmpl, err := template.New("decode").Funcs(template.FuncMap{
		"fold": func(name string) string { return stringutil.FoldJSONName([]byte(name)) },
	}).Parse(decodeTemplate)
	if err != nil {
		fatal("failed to parse template: %v", err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, targets); err != nil {
		fatal("failed to execute template: %v", err)
	}

	// Format the generated code
	formatted, err := format.Source(buf.Bytes())
	if err != nil {
		fatal("failed to format generated code: %v\n\nGenerated code:\n%s", err, buf.String())
	}

	if *check {
		existing, err := os.ReadFile(outputPath)
		if err != nil {
			fatal("failed to read existing file %s: %v", outputPath, err)
		}
		if !bytes.Equal(existing, formatted) {
			fatal("%s is stale; run 'go generate ./parser/' to regenerate", outputPath)
		}
		fmt.Printf("%s is up to date\n", outputPath)
		return
	}

	if err := os.WriteFile(outputPath, formatted, 0644); err != nil {
		fatal("failed to write %s: %v", outputPath, err)
	}
	fmt.Printf("Generated %s\n", outputPath)
}

// declaresName matches the generated key predicates the hand-written files
// name: the ones ending in JSON, which the UnmarshalJSON methods pass to
// jsonhelpers.ExtractUndeclared, and the ones taking a string, which Declares
// answers from.
var declaresName = regexp.MustCompile(`\bdeclares[A-Za-z0-9]+\b`)

// declaresStubs returns a stub for each key predicate the package's own files
// name, so the package loads before the file that defines them is written. The
// names are read from the source because the list of types is what loading the
// package is for.
func declaresStubs(parserDir, generated string) []byte {
	entries, err := os.ReadDir(parserDir)
	if err != nil {
		fatal("failed to read %s: %v", parserDir, err)
	}
	names := map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == generated {
			continue
		}
		src, err := os.ReadFile(filepath.Join(parserDir, name))
		if err != nil {
			fatal("failed to read %s: %v", name, err)
		}
		for _, found := range declaresName.FindAll(src, -1) {
			names[string(found)] = true
		}
	}
	var stubs bytes.Buffer
	for _, name := range slices.Sorted(maps.Keys(names)) {
		keyType := "string"
		if strings.HasSuffix(name, "JSON") {
			keyType = "[]byte"
		}
		fmt.Fprintf(&stubs, "func %s(key %s) bool { return false }\n", name, keyType)
	}
	return stubs.Bytes()
}

// hasExtraField returns true if the struct has a field named "Extra" of type
// map[string]any.
func hasExtraField(st *types.Struct) bool {
	for i := range st.NumFields() {
		f := st.Field(i)
		if f.Name() != "Extra" {
			continue
		}
		mt, ok := f.Type().(*types.Map)
		if !ok {
			return false
		}
		keyBasic, ok := mt.Key().(*types.Basic)
		if !ok || keyBasic.Kind() != types.String {
			return false
		}
		// Use Unalias because `any` is a type alias for interface{} in Go 1.22+
		_, ok = types.Unalias(mt.Elem()).(*types.Interface)
		return ok
	}
	return false
}

// parseJSONKey extracts the JSON key from a struct tag string.
// Returns "" for fields tagged json:"-" or without a json tag.
func parseJSONKey(tag string) string {
	st := reflect.StructTag(tag)
	jsonTag := st.Get("json")
	if jsonTag == "" || jsonTag == "-" {
		return ""
	}
	key, _, _ := strings.Cut(jsonTag, ",")
	if key == "-" {
		return ""
	}
	return key
}

// classifyField determines the decode strategy for a field based on its Go type.
// Returns the strategy key and an optional element type name (for OAS struct
// slices/maps). Returns ("", "") for fields that should be skipped.
func classifyField(structName, fieldName string, t types.Type) (strategy, elemType string) {
	// 1. Check polymorphic override (Schema.Items, etc.)
	if polymorphicFields[structName+"."+fieldName] {
		return "polymorphic_schema", ""
	}

	// 1b. Check string-or-object override (Schema.Discriminator). The named
	// decode helper handles both spellings; ElemType selects which one.
	if stringOrObjectFields[structName+"."+fieldName] {
		if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
			if named, ok := ptr.Elem().(*types.Named); ok {
				return "string_or_object", named.Obj().Name()
			}
		}
		fatal("stringOrObjectFields entry %s.%s is not a pointer to a named type", structName, fieldName)
	}

	// 2. Check for Extra field — handled separately
	if fieldName == "Extra" {
		return "", ""
	}

	// Unwrap type aliases (e.g., `any` is an alias for `interface{}` in Go 1.22+)
	t = types.Unalias(t)

	switch typ := t.(type) {
	case *types.Basic:
		// 3. Basic types: string, bool
		switch typ.Kind() {
		case types.String:
			return "string", ""
		case types.Bool:
			return "bool", ""
		default:
			return "", ""
		}

	case *types.Pointer:
		// 4. Pointer types: *bool, *int, *float64, *OASStruct
		elem := typ.Elem()
		if basic, ok := elem.(*types.Basic); ok {
			switch basic.Kind() {
			case types.Bool:
				return "ptr_bool", ""
			case types.Int:
				return "ptr_int", ""
			case types.Float64:
				return "ptr_float64", ""
			}
		}
		if named, ok := elem.(*types.Named); ok {
			name := named.Obj().Name()
			if oasStructTypes[name] {
				return "oas_ptr", name
			}
		}
		return "", ""

	case *types.Interface:
		// 5. Interface type (any) — if not polymorphic (checked above), plain assign
		return "any", ""

	case *types.Named:
		// 6. Named types
		name := typ.Obj().Name()
		switch name {
		case "Paths":
			return "paths", ""
		case "OASVersion":
			return "", "" // skip
		default:
			// Check if it's a slice of SecurityRequirement
			if name == "SecurityRequirement" {
				return "", "" // handled below as slice element
			}
			return "", ""
		}

	case *types.Slice:
		// 7. Slice types
		elem := types.Unalias(typ.Elem())

		// []string
		if basic, ok := elem.(*types.Basic); ok && basic.Kind() == types.String {
			return "string_slice", ""
		}

		// []any
		if _, ok := elem.(*types.Interface); ok {
			return "any_slice", ""
		}

		// []*T where T is an OAS struct
		if ptr, ok := elem.(*types.Pointer); ok {
			if named, ok := ptr.Elem().(*types.Named); ok {
				name := named.Obj().Name()
				if oasStructTypes[name] {
					return "oas_slice", name
				}
			}
		}

		// []SecurityRequirement
		if named, ok := elem.(*types.Named); ok {
			if named.Obj().Name() == "SecurityRequirement" {
				return "security_reqs", ""
			}
		}

		return "", ""

	case *types.Map:
		// 8. Map types
		keyBasic, ok := typ.Key().(*types.Basic)
		if !ok || keyBasic.Kind() != types.String {
			return "", ""
		}

		valType := types.Unalias(typ.Elem())

		// map[string]string
		if basic, ok := valType.(*types.Basic); ok && basic.Kind() == types.String {
			return "string_map", ""
		}

		// map[string]bool
		if basic, ok := valType.(*types.Basic); ok && basic.Kind() == types.Bool {
			return "bool_map", ""
		}

		// map[string]any
		if _, ok := valType.(*types.Interface); ok {
			return "any_map", ""
		}

		// map[string][]string (DependentRequired)
		if sliceType, ok := valType.(*types.Slice); ok {
			if basic, ok := sliceType.Elem().(*types.Basic); ok && basic.Kind() == types.String {
				return "dependent_required", ""
			}
		}

		// map[string]ServerVariable (value type, not pointer)
		if named, ok := valType.(*types.Named); ok {
			if named.Obj().Name() == "ServerVariable" {
				return "server_variable_map", ""
			}
		}

		// map[string]*T where T is OAS struct
		if ptr, ok := valType.(*types.Pointer); ok {
			if named, ok := ptr.Elem().(*types.Named); ok {
				name := named.Obj().Name()
				// map[string]*Callback is special (Callback is map type, not struct).
				// ElemType carries the companion field's prefix here rather than a
				// map element type: the template emits x.<ElemType>Refs, which has
				// to match the CallbackRefs field declared beside Callbacks on both
				// Operation and Components.
				if name == "Callback" {
					return "callbacks_map", name
				}
				if oasStructTypes[name] {
					return "oas_map", name
				}
			}
		}

		return "", ""
	}

	return "", ""
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

const decodeTemplate = `// Code generated by internal/codegen/decode; DO NOT EDIT.
//
// This file contains decodeFromMap methods for parser package types, which
// build each type from the map[string]any a parse decoded the document into,
// and the check and key list generated from the same fields.

package parser

import (
	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/stringutil"
)
{{range .}}
func (x *{{.Name}}) decodeFromMap(m map[string]any) {
{{- range .Fields}}
{{- if eq .Strategy "string"}}
	x.{{.FieldName}}, _ = m["{{.JSONKey}}"].(string)
{{- else if eq .Strategy "absent_string"}}
	_, written := m["{{.JSONKey}}"].(string)
	x.{{.FieldName}} = !written
{{- else if eq .Strategy "empty_string"}}
	x.{{.FieldName}} = m["{{.JSONKey}}"] == ""
{{- else if eq .Strategy "written_false"}}
	x.{{.FieldName}} = m["{{.JSONKey}}"] == false
{{- else if eq .Strategy "bool"}}
	x.{{.FieldName}}, _ = m["{{.JSONKey}}"].(bool)
{{- else if eq .Strategy "ptr_bool"}}
	x.{{.FieldName}} = mapGetBoolPtr(m, "{{.JSONKey}}")
{{- else if eq .Strategy "ptr_int"}}
	x.{{.FieldName}} = mapGetIntPtr(m, "{{.JSONKey}}")
{{- else if eq .Strategy "ptr_float64"}}
	x.{{.FieldName}} = mapGetFloat64Ptr(m, "{{.JSONKey}}")
{{- else if eq .Strategy "any"}}
	x.{{.FieldName}} = m["{{.JSONKey}}"]
{{- else if eq .Strategy "polymorphic_schema"}}
	x.{{.FieldName}} = decodeSchemaOrBool(m["{{.JSONKey}}"])
{{- else if eq .Strategy "string_slice"}}
	x.{{.FieldName}} = mapGetStringSlice(m, "{{.JSONKey}}")
{{- else if eq .Strategy "any_slice"}}
	if arr, ok := m["{{.JSONKey}}"].([]any); ok {
		x.{{.FieldName}} = arr
	}
{{- else if eq .Strategy "oas_slice"}}
	if arr, ok := m["{{.JSONKey}}"].([]any); ok {
		// An entry that is no object stays as nil, so those after it keep the
		// index they were written at.
		x.{{.FieldName}} = make([]*{{.ElemType}}, len(arr))
{{- if eq .ElemType "Schema"}}
		for i, item := range arr {
			x.{{.FieldName}}[i] = decodeSchemaValue(item)
		}
{{- else}}
		for i, item := range arr {
			if sub, ok := item.(map[string]any); ok {
				x.{{.FieldName}}[i] = new({{.ElemType}})
				x.{{.FieldName}}[i].decodeFromMap(sub)
			}
		}
{{- end}}
	}
{{- else if eq .Strategy "oas_ptr"}}
{{- if eq .ElemType "Schema"}}
	x.{{.FieldName}} = decodeSchemaValue(m["{{.JSONKey}}"])
{{- else}}
	if sub, ok := m["{{.JSONKey}}"].(map[string]any); ok {
		x.{{.FieldName}} = new({{.ElemType}})
		x.{{.FieldName}}.decodeFromMap(sub)
	}
{{- end}}
{{- else if eq .Strategy "string_or_object"}}
	x.{{.FieldName}} = decode{{.ElemType}}(m["{{.JSONKey}}"])
{{- else if eq .Strategy "oas_map"}}
	if sub, ok := m["{{.JSONKey}}"].(map[string]any); ok {
		x.{{.FieldName}} = make(map[string]*{{.ElemType}}, len(sub))
		for k, v := range sub {
{{- if eq .ElemType "Schema"}}
			if elem := decodeSchemaValue(v); elem != nil || v == nil {
				x.{{.FieldName}}[k] = elem
			}
{{- else}}
			if vm, ok := v.(map[string]any); ok {
				elem := new({{.ElemType}})
				elem.decodeFromMap(vm)
				x.{{.FieldName}}[k] = elem
			} else if v == nil {
				x.{{.FieldName}}[k] = nil
			}
{{- end}}
		}
	}
{{- else if eq .Strategy "string_map"}}
	x.{{.FieldName}} = mapGetStringMap(m, "{{.JSONKey}}")
{{- else if eq .Strategy "bool_map"}}
	x.{{.FieldName}} = mapGetBoolMap(m, "{{.JSONKey}}")
{{- else if eq .Strategy "dependent_required"}}
	x.{{.FieldName}} = mapGetDependentRequired(m, "{{.JSONKey}}")
{{- else if eq .Strategy "any_map"}}
	if sub, ok := m["{{.JSONKey}}"].(map[string]any); ok {
		x.{{.FieldName}} = sub
	}
{{- else if eq .Strategy "server_variable_map"}}
	if sub, ok := m["{{.JSONKey}}"].(map[string]any); ok {
		x.{{.FieldName}} = make(map[string]ServerVariable, len(sub))
		for k, v := range sub {
			if vm, ok := v.(map[string]any); ok {
				var sv ServerVariable
				sv.decodeFromMap(vm)
				x.{{.FieldName}}[k] = sv
			} else if v == nil {
				// The name is written and no default is.
				x.{{.FieldName}}[k] = ServerVariable{DefaultAbsent: true}
			}
		}
	}
{{- else if eq .Strategy "paths"}}
	if sub, ok := m["{{.JSONKey}}"].(map[string]any); ok {
		x.{{.FieldName}} = decodePaths(sub)
	}
{{- else if eq .Strategy "callbacks_map"}}
	if sub, ok := m["{{.JSONKey}}"].(map[string]any); ok {
		x.{{.FieldName}}, x.{{.ElemType}}Refs = decodeCallbackMap(sub)
	}
{{- else if eq .Strategy "security_reqs"}}
	if arr, ok := m["{{.JSONKey}}"].([]any); ok {
		x.{{.FieldName}} = decodeSecurityRequirements(arr)
	}
{{- end}}
{{- end}}
	x.Extra = nil
	for k, v := range m {
		if !declares{{.Name}}(k) {
			if x.Extra == nil {
				x.Extra = make(map[string]any)
			}
			x.Extra[k] = v
		}
	}
}

// declares{{.Name}} reports whether key is one {{.Name}} has a field for. An
// object's other keys are kept in Extra.
func declares{{.Name}}(key string) bool {
	switch key {
	case {{range $i, $k := .Keys}}{{if $i}}, {{end}}"{{$k}}"{{end}}:
		return true
	}
	return false
}

// declares{{.Name}}JSON reports whether encoding/json places key in a field of
// {{.Name}}, which it does for a name spelled in another case too.
func declares{{.Name}}JSON(key []byte) bool {
	if declares{{.Name}}(string(key)) {
		return true
	}
	if len(key) > 1 && key[0] == 'x' && key[1] == '-' {
		return false
	}
	switch stringutil.FoldJSONName(key) {
	case {{range $i, $k := .Keys}}{{if $i}}, {{end}}"{{fold $k}}"{{end}}:
		return true
	}
	return false
}

// check{{.Name}} reports each value of m that decodeFromMap cannot place in
// {{.Name}} because its type is wrong.
func check{{.Name}}(m map[string]any, f *faults) {
{{- range .Fields}}
{{- if eq .Strategy "string"}}
	faultString(m, "{{.JSONKey}}", f)
{{- else if eq .Strategy "absent_string"}}
{{- if not .SkipCheck}}
	faultString(m, "{{.JSONKey}}", f)
{{- end}}
{{- else if eq .Strategy "bool"}}
	faultBool(m, "{{.JSONKey}}", f)
{{- else if eq .Strategy "ptr_bool"}}
	faultBool(m, "{{.JSONKey}}", f)
{{- else if eq .Strategy "ptr_int"}}
	faultInt(m, "{{.JSONKey}}", f)
{{- else if eq .Strategy "ptr_float64"}}
	faultNumber(m, "{{.JSONKey}}", f)
{{- else if eq .Strategy "polymorphic_schema"}}
	faultSchemaOrBool(m, "{{.JSONKey}}", f)
{{- else if eq .Strategy "string_slice"}}
	faultStringSlice(m, "{{.JSONKey}}", f)
{{- else if eq .Strategy "any_slice"}}
	faultArray(m, "{{.JSONKey}}", f)
{{- else if eq .Strategy "oas_slice"}}
{{- if eq .ElemType "Schema"}}
	faultSchemaSlice(m, "{{.JSONKey}}", f)
{{- else}}
	if v, ok := m["{{.JSONKey}}"]; ok && v != nil {
		f.push("{{.JSONKey}}")
		if arr, ok := v.([]any); ok {
			for i, item := range arr {
				f.pushIndex(i)
				if sub, ok := item.(map[string]any); ok {
					check{{.ElemType}}(sub, f)
				} else {
					f.wrong("object", item)
				}
				f.pop()
			}
		} else {
			f.wrong("array", v)
		}
		f.pop()
	}
{{- end}}
{{- else if eq .Strategy "oas_ptr"}}
{{- if eq .ElemType "Schema"}}
	if v, ok := m["{{.JSONKey}}"]; ok {
		f.push("{{.JSONKey}}")
		faultSchema(v, f)
		f.pop()
	}
{{- else}}
	if v, ok := m["{{.JSONKey}}"]; ok && v != nil {
		f.push("{{.JSONKey}}")
		if sub, ok := v.(map[string]any); ok {
			check{{.ElemType}}(sub, f)
		} else {
			f.wrong("object", v)
		}
		f.pop()
	}
{{- end}}
{{- else if eq .Strategy "string_or_object"}}
	if v, ok := m["{{.JSONKey}}"]; ok && v != nil {
		f.push("{{.JSONKey}}")
		switch t := v.(type) {
		case string:
		case map[string]any:
			check{{.ElemType}}(t, f)
		default:
			f.wrong("string or object", v)
		}
		f.pop()
	}
{{- else if eq .Strategy "oas_map"}}
	if v, ok := m["{{.JSONKey}}"]; ok && v != nil {
		f.push("{{.JSONKey}}")
		if sub, ok := v.(map[string]any); ok {
			for k, v := range sub {
				f.push(k)
{{- if eq .ElemType "Schema"}}
				faultSchema(v, f)
{{- else}}
				if vm, ok := v.(map[string]any); ok {
					check{{.ElemType}}(vm, f)
				} else {
					f.wrong("object", v)
				}
{{- end}}
				f.pop()
			}
		} else {
			f.wrong("object", v)
		}
		f.pop()
	}
{{- else if eq .Strategy "string_map"}}
	faultStringMap(m, "{{.JSONKey}}", f)
{{- else if eq .Strategy "bool_map"}}
	faultBoolMap(m, "{{.JSONKey}}", f)
{{- else if eq .Strategy "dependent_required"}}
	faultDependentRequired(m, "{{.JSONKey}}", f)
{{- else if eq .Strategy "any_map"}}
	faultObject(m, "{{.JSONKey}}", f)
{{- else if eq .Strategy "server_variable_map"}}
	if v, ok := m["{{.JSONKey}}"]; ok && v != nil {
		f.push("{{.JSONKey}}")
		if sub, ok := v.(map[string]any); ok {
			for k, v := range sub {
				f.push(k)
				if vm, ok := v.(map[string]any); ok {
					checkServerVariable(vm, f)
				} else {
					f.wrong("object", v)
				}
				f.pop()
			}
		} else {
			f.wrong("object", v)
		}
		f.pop()
	}
{{- else if eq .Strategy "paths"}}
	faultPaths(m, "{{.JSONKey}}", f)
{{- else if eq .Strategy "callbacks_map"}}
	faultCallbacks(m, "{{.JSONKey}}", f)
{{- else if eq .Strategy "security_reqs"}}
	faultSecurityRequirements(m, "{{.JSONKey}}", f)
{{- end}}
{{- end}}
}
{{end}}
func (x *Responses) decodeFromMap(m map[string]any) {
	// Every field describes this map alone, so decoding into a reused value
	// carries nothing forward from the one it held before.
	x.Codes = make(map[string]*Response)
	x.Extra = extractExtensionsFromMap(m)
	x.Default = nil

	for key, value := range m {
		if isExtensionKey(key) {
			continue
		}
		sub, isObject := value.(map[string]any)
		switch {
		case key == httputil.ResponsesKeyDefault:
			if isObject || value == nil {
				x.Default = new(Response)
				x.Default.decodeFromMap(sub)
			}
		case isObject || value == nil:
			// A key that is not a status code is kept, not discarded. This
			// method cannot return an error, so validateStructure is what
			// reports it, and discarding the key would take the response too.
			// A key written with no value is kept as an empty response.
			resp := new(Response)
			resp.decodeFromMap(sub)
			x.Codes[key] = resp
		case !httputil.IsStatusCode(key):
			// The key is reportable even though its value is not a Response,
			// so it is kept for validateStructure to name. A well-formed
			// status code whose value is not an object is left out instead:
			// nothing here validates the value, and inventing an empty
			// Response would report a response the document does not declare.
			x.Codes[key] = new(Response)
		}
	}
}
`
