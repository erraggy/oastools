package fixer

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// slowSchemaRenames is how schemas were first given their new names: for each
// one in turn, every number from 2 on. The names must stay the ones it gives.
// returned counts the names it found below one it had already passed, which a
// schema renamed in the meantime left free.
func slowSchemaRenames(schemas map[string]*parser.Schema, oldNames []string, wanted func(oldName string) string) (renames map[string]string, returned int) {
	renames = map[string]string{}
	claimed := map[string]bool{}
	highest := map[string]int{}
	available := func(name string) bool {
		_, exists := schemas[name]
		_, renamed := renames[name]
		return !claimed[name] && (!exists || renamed)
	}
	for _, oldName := range oldNames {
		base := wanted(oldName)
		newName := base
		for i := 2; !available(newName); i++ {
			newName = fmt.Sprintf("%s%d", base, i)
			if available(newName) {
				if i < highest[base] {
					returned++
				}
				highest[base] = max(highest[base], i)
			}
		}
		renames[oldName] = newName
		claimed[newName] = true
	}
	return renames, returned
}

// schemaRenames is the names the fixer gives.
func schemaRenames(t *testing.T, schemas map[string]*parser.Schema, config GenericNamingConfig, version parser.OASVersion) map[string]string {
	t.Helper()
	parsed := parser.ParseResult{OASVersion: version, Version: version.String()}
	if version == parser.OASVersion20 {
		parsed.Document = &parser.OAS2Document{Swagger: "2.0", OASVersion: version, Definitions: schemas}
	} else {
		parsed.Document = &parser.OAS3Document{OpenAPI: version.String(), OASVersion: version, Components: &parser.Components{Schemas: schemas}}
	}
	result, err := FixWithOptions(WithParsed(parsed), WithEnabledFixes(FixTypeRenamedGenericSchema), WithGenericNamingConfig(config))
	require.NoError(t, err)
	renames := map[string]string{}
	for _, fix := range result.Fixes {
		renames[fix.Before.(string)] = fix.After.(string)
	}
	var after map[string]*parser.Schema
	if doc, ok := result.Document.(*parser.OAS2Document); ok {
		after = doc.Definitions
	} else {
		after = result.Document.(*parser.OAS3Document).Components.Schemas
	}
	require.Len(t, after, len(schemas), "a schema was lost")
	return renames
}

func TestASchemaNameThatIsFreedIsFoundAgain(t *testing.T) {
	schemas := map[string]*parser.Schema{}
	for _, name := range []string{"R<User>", "R~User~", "R~User~2", "{R<User>", "|R[User]", "~R<User>", "éR<User>"} {
		schemas[name] = &parser.Schema{Type: "string"}
	}
	config := DefaultGenericNamingConfig()
	config.Separator = "~"
	renames := schemaRenames(t, schemas, config, parser.OASVersion303)
	assert.Equal(t, "R~User~2", renames["|R[User]"])
	assert.Equal(t, "R~User~4", renames["~R<User>"])
}

func TestNewSchemaNamesAreTheOnesASearchFromTheStartFinds(t *testing.T) {
	separators := []string{"_", "~", "%2", "2", "|"}
	strategies := []GenericNamingStrategy{GenericNamingUnderscore, GenericNamingOf, GenericNamingFlattened, GenericNamingDot}
	configs := make([]GenericNamingConfig, 0, 1+len(separators)*len(strategies))
	configs = append(configs, DefaultGenericNamingConfig())
	for _, separator := range separators {
		for _, strategy := range strategies {
			configs = append(configs, GenericNamingConfig{Strategy: strategy, Separator: separator, ParamSeparator: separator})
		}
	}
	for _, version := range []parser.OASVersion{parser.OASVersion20, parser.OASVersion303} {
		returned := 0
		for number, config := range configs {
			r := rand.New(rand.NewPCG(7, uint64(number)))
			for run := range 100 {
				charset := charsetForVersion(version)
				pick := func(from ...string) string { return from[r.IntN(len(from))] }
				schemas := map[string]*parser.Schema{}
				for range 5 + r.IntN(40) {
					name := pick("R", "R", "R2") + pick("<User>", "[User]", "<User2>", "<User,User>", "<2>")
					if r.IntN(2) == 0 {
						// A name the fixer would give, with a number or without.
						name = transformSchemaName(name, config, charset) + pick("", "2", "3", "4", "5", "9", "10", "11", "22", "02", "222")
					} else {
						name = pick("", "{", "|", "~", "é", "!", " ", "}", "[", "<") + pick("", "{", "|", "~", "é") + name
					}
					schemas[name] = &parser.Schema{Type: "string"}
				}
				invalid := slices.DeleteFunc(maputil.SortedKeys(schemas), func(name string) bool {
					return !hasInvalidSchemaNameChars(name, charset)
				})
				want, found := slowSchemaRenames(schemas, invalid, func(name string) string {
					return transformSchemaName(name, config, charset)
				})
				returned += found
				require.Equal(t, want, schemaRenames(t, schemas, config, version),
					"config %+v, run %d, version %s, schemas %q", config, run, version, slices.Sorted(maps.Keys(schemas)))
			}
		}
		assert.Greater(t, returned, 5, "too few searches for %s had to go back to a freed name", version)
	}
}

func TestAFreedNameThatEndsInSeveralDigits(t *testing.T) {
	// "R12" is "R" with 12 and "R1" with 2, so freeing it matters to both, while
	// "R02" is neither. Any name may be renamed here, in any order.
	r := rand.New(rand.NewPCG(10, 11))
	returned := 0
	for run := range 500 {
		schemas := map[string]*parser.Schema{}
		for number := range 40 {
			for _, name := range []string{"R" + strconv.Itoa(number), "R1" + strconv.Itoa(number), "R0" + strconv.Itoa(number), "R"} {
				if r.IntN(3) > 0 {
					schemas[name] = &parser.Schema{}
				}
			}
		}
		oldNames := maputil.SortedKeys(schemas)
		r.Shuffle(len(oldNames), func(i, j int) { oldNames[i], oldNames[j] = oldNames[j], oldNames[i] })
		wanted := map[string]string{}
		for _, name := range oldNames {
			wanted[name] = []string{"R", "R", "R1", "R11", "R0"}[r.IntN(5)]
		}
		want, found := slowSchemaRenames(schemas, oldNames, func(name string) string { return wanted[name] })
		returned += found
		namer := newSchemaNamer(schemas, len(oldNames))
		for _, name := range oldNames {
			require.Equal(t, want[name], namer.rename(name, wanted[name]), "run %d, %q as %q", run, name, wanted[name])
		}
	}
	assert.Greater(t, returned, 500)
}

func TestFreeingANameOfManyDigitsReadsOnlyTheLast(t *testing.T) {
	name := "R" + strings.Repeat("9", 20_000)
	namer := newSchemaNamer(map[string]*parser.Schema{name: {}}, 1)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	namer.free(name)
	runtime.ReadMemStats(&after)
	// Reading a number at each digit is 200 MB.
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(1<<20))
}

func TestGoingBackToFreedNamesDoesNotStartTheSearchOver(t *testing.T) {
	// Every name R~2, R~3 and so on is taken at first, and one is freed for every
	// two schemas that want R~: one takes it, and the other searches on.
	allocs := func(count int) float64 {
		schemas := map[string]*parser.Schema{"R~": {}}
		for i := range count {
			schemas["R~"+strconv.Itoa(i+2)] = &parser.Schema{}
		}
		return testing.AllocsPerRun(1, func() {
			namer := newSchemaNamer(schemas, count)
			namer.rename("first", "R~")
			for i := range count {
				number := strconv.Itoa(i + 2)
				namer.rename("R~"+number, "kept"+number)
				require.Equal(t, "R~"+number, namer.rename("a"+number, "R~"))
				require.Equal(t, "R~"+strconv.Itoa(count+3+i), namer.rename("b"+number, "R~"))
			}
		})
	}
	small, large := allocs(500), allocs(2000)
	assert.Less(t, large, 6*small, "%v allocations for 500 and %v for 2000", small, large)
}

// pathsWithIDs is one GET operation for each operationId.
func pathsWithIDs(ids []string) parser.Paths {
	paths := parser.Paths{}
	for i, id := range ids {
		paths[fmt.Sprintf("/p%05d", i)] = &parser.PathItem{Get: &parser.Operation{OperationID: id}}
	}
	return paths
}

func TestARenamedOperationLeavesNoIDFree(t *testing.T) {
	// The ids a pass gives, against a search from the start that asks each time
	// which ids the document has at that moment: an id is renamed only while an
	// earlier operation keeps it, so none is ever free again.
	r := rand.New(rand.NewPCG(8, 9))
	for run := range 300 {
		ids := make([]string, 60)
		for i := range ids {
			ids[i] = "a" + strings.Repeat("2", r.IntN(4)) + []string{"", "3", "4", "10"}[r.IntN(4)]
		}
		want := slices.Clone(ids)
		for i, id := range want {
			if !slices.Contains(want[:i], id) {
				continue
			}
			for n := 2; ; n++ {
				if name := id + strconv.Itoa(n); !slices.Contains(want, name) {
					want[i] = name
					break
				}
			}
		}
		doc := &parser.OAS2Document{Swagger: "2.0", OASVersion: parser.OASVersion20, Paths: pathsWithIDs(ids)}
		result, err := FixWithOptions(WithParsed(parser.ParseResult{Document: doc, OASVersion: parser.OASVersion20, Version: "2.0"}),
			WithEnabledFixes(FixTypeDuplicateOperationId))
		require.NoError(t, err)
		got := make([]string, len(ids))
		for i := range got {
			got[i] = result.Document.(*parser.OAS2Document).Paths[fmt.Sprintf("/p%05d", i)].Get.OperationID
		}
		require.Equal(t, want, got, "run %d: %q", run, ids)
	}
}

func TestTwoLongNamesHaveDescriptionsOfTheirOwn(t *testing.T) {
	// One long start and one short end, as fully qualified generic names have.
	for _, repeats := range []int{8, 40} {
		t.Run(strconv.Itoa(repeats), func(t *testing.T) {
			testLongNames(t, "Page_"+strings.Repeat("github.com.example.services.", repeats))
		})
	}
}

func testLongNames(t *testing.T, prefix string) {
	doc := `openapi: 3.2.0
info: {title: t, version: '1'}
paths:
  /a/{` + prefix + `One}/{` + prefix + `Two}:
    additionalOperations:
      ` + prefix + `One: {operationId: same, responses: {'200': {description: d}}}
      ` + prefix + `Two: {operationId: same, responses: {'200': {description: d}}}
  /b/{x}/{y}:
    get:
      responses: {'200': {description: d}}
      parameters:
        - {name: ` + prefix + `One, in: path, schema: {type: string}}
        - {name: ` + prefix + `Two, in: path, schema: {type: string}}
components:
  schemas:
    ` + prefix + `One: {type: string}
    ` + prefix + `Two: {type: string}
    '` + prefix + `One!': {type: string}
    '` + prefix + `Two!': {type: string}
`
	result := fixWith(t, doc, WithEnabledFixes(FixTypeMissingPathParameter, FixTypePathParameterNotRequired,
		FixTypePrunedUnusedSchema, FixTypeRenamedGenericSchema, FixTypeDuplicateOperationId))
	byType := map[FixType]map[string]bool{}
	for _, fix := range result.Fixes {
		if byType[fix.Type] == nil {
			byType[fix.Type] = map[string]bool{}
		}
		if fix.Type != FixTypeMissingPathParameter {
			assert.False(t, byType[fix.Type][fix.Description], "said twice: %s", fix.Description)
		}
		byType[fix.Type][fix.Description] = true
	}
	assert.Len(t, byType[FixTypeMissingPathParameter], 4, "%q", byType[FixTypeMissingPathParameter])
	assert.Len(t, byType[FixTypePathParameterNotRequired], 2)
	assert.Len(t, byType[FixTypePrunedUnusedSchema], 4)
	assert.Len(t, byType[FixTypeRenamedGenericSchema], 2)
	// Which operation came first is told by its method, a name of the document's.
	assert.Contains(t, descriptions(result), "ONE /a/")
	// A name of an ordinary length is quoted whole.
	if len(prefix) < 300 {
		assert.NotContains(t, descriptions(result), "...")
	}
}

func TestTheSkippedValuesNotListedAreCounted(t *testing.T) {
	values := make([]string, 8)
	for i := range values {
		values[i] = strings.Repeat(string(rune('a'+i)), 100)
	}
	result := fixWith(t, `openapi: 3.0.3
info: {title: t, version: '1'}
paths: {}
components: {schemas: {S: {type: integer, enum: ['1,`+strings.Join(values, ",")+`']}}}
`, WithEnabledFixes(FixTypeEnumCSVExpanded))
	require.Len(t, result.Fixes, 1)
	assert.Equal(t, "expanded CSV enum string to 1 values (skipped 8 invalid: "+strings.Join(values[:6], ", ")+", ... and 2 more)",
		result.Fixes[0].Description)

	// The limit falls between two values, whichever it is.
	assert.Equal(t, strings.Join(values[:6], ", "), quotedList(values[:6], 6))
	assert.Equal(t, strings.Join(values[:6], ", ")+", ... and 1 more", quotedList(values[:7], 7))
}

func TestPruningADocumentBuiltInGoDoesNotNeedItsVersion(t *testing.T) {
	// The parse result says the document is a 2.0 one in both cases.
	for _, version := range []parser.OASVersion{parser.OASVersion20, parser.Unknown} {
		doc := &parser.OAS2Document{Swagger: "2.0", OASVersion: version, Definitions: map[string]*parser.Schema{
			"Self": {Properties: map[string]*parser.Schema{"next": {Ref: "#/definitions/Self"}}},
			"Used": {Type: "string"},
			"Kept": {Type: "string"},
		}, Paths: parser.Paths{"/a": {Get: &parser.Operation{Parameters: []*parser.Parameter{
			{Name: "b", In: "body", Schema: &parser.Schema{Properties: map[string]*parser.Schema{
				"u": {Ref: "#/definitions/Used"}, "k": {Ref: "#/definitions/Kept"},
			}}},
		}}}}}
		result, err := FixWithOptions(WithParsed(parser.ParseResult{Document: doc, OASVersion: parser.OASVersion20, Version: "2.0"}),
			WithEnabledFixes(FixTypePrunedUnusedSchema))
		require.NoError(t, err)
		assert.Equal(t, []string{"Kept", "Used"}, maputil.SortedKeys(result.Document.(*parser.OAS2Document).Definitions), "version %s", version)
	}
}

func TestALimitOnSizeCutsTheListAtAnySize(t *testing.T) {
	all := fixWith(t, everyKindOfFix, WithEnabledFixes(), WithMaxFixBytes(-1))
	reached := 0
	for i, fix := range all.Fixes {
		reached += fixSize(fix)
		for _, tt := range []struct{ limit, listed int }{
			{reached - 1, i + 1}, // this fix goes past the size
			{reached, i + 1},     // this fix reaches it
			{reached + 1, i + 2}, // one byte is left for the next
		} {
			listed := min(tt.listed, len(all.Fixes))
			got := fixWith(t, everyKindOfFix, WithEnabledFixes(), WithMaxFixBytes(tt.limit))
			require.Equal(t, all.Fixes[:listed], got.Fixes, "limit %d", tt.limit)
			require.Equal(t, len(all.Fixes)-listed, got.OmittedFixes, "limit %d", tt.limit)
			require.Equal(t, len(all.Fixes), got.FixCount, "limit %d", tt.limit)
			require.Equal(t, all.Document, got.Document, "limit %d", tt.limit)
		}
	}
}

// tooDeep is maps nested to the depth limit, with count more below it. Only a
// document built in Go holds maps there.
func tooDeep(count int) map[string]any {
	many := map[string]any{}
	for i := range count {
		many[fmt.Sprintf("p%05d", i)] = map[string]any{}
	}
	nested := map[string]any{"properties": many}
	for range maxRefCollectionDepth {
		nested = map[string]any{"items": nested}
	}
	return nested
}

func TestCollectorWarningsAreTheFirstOfTheSortedList(t *testing.T) {
	doc2 := func(count int) *parser.OAS2Document {
		return &parser.OAS2Document{Definitions: map[string]*parser.Schema{"S": {Items: tooDeep(count)}}}
	}
	doc3 := func(count int) *parser.OAS3Document {
		return &parser.OAS3Document{Components: &parser.Components{Schemas: map[string]*parser.Schema{"S": {Items: tooDeep(count)}}}}
	}
	for name, collect := range map[string]func(c *RefCollector, count int){
		"2.0": func(c *RefCollector, count int) { c.CollectOAS2(doc2(count)) },
		"3.x": func(c *RefCollector, count int) { c.CollectOAS3(doc3(count)) },
		"one pass": func(c *RefCollector, count int) {
			c.poolPrefix = "x."
			c.outsidePool = map[string]bool{}
			c.CollectOAS3(doc3(count))
		},
	} {
		for _, limit := range []int{0, 1, 7, 29, 30, 31} {
			c := NewRefCollector()
			c.warnings.Max = limit
			collect(c, 30)
			listed := 30
			if limit > 0 {
				listed = min(limit, 30)
			}
			require.Len(t, c.Warnings, listed, "%s, limit %d", name, limit)
			require.Equal(t, 30-listed, c.OmittedWarnings, "%s, limit %d", name, limit)
			for i, warning := range c.Warnings {
				require.Contains(t, warning, fmt.Sprintf(".properties.p%05d)", i), "%s, limit %d", name, limit)
			}
		}
	}
}
