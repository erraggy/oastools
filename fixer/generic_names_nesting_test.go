package fixer

import (
	"math/rand/v2"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"

	"github.com/erraggy/oastools/internal/pathcosttest"
	"github.com/erraggy/oastools/parser"
)

// The functions below are the reading of a generic name that the fixer shipped
// before it read a name in one pass: every level of nesting is cut out of the
// text and worked on as a string of its own. They state what a new name is, and
// the tests in this file hold transformSchemaName to them.

func recursiveSchemaName(name string, config GenericNamingConfig, charset nameCharset) string {
	if strings.TrimSpace(name) == "" {
		return "UnnamedSchema"
	}
	base, params := recursiveGenericName(name)
	if len(params) == 0 {
		fragment := toNameFragment(name, charset)
		if fragment == "" {
			return "UnnamedSchema"
		}
		return fragment
	}
	base = toNameFragment(base, charset)
	transformed := make([]string, len(params))
	for i, param := range params {
		transformed[i] = recursiveTypeParam(param, config, charset)
	}
	switch config.Strategy {
	case GenericNamingOf:
		return base + "Of" + strings.Join(transformed, config.ParamSeparator+"Of")
	case GenericNamingFor:
		return base + "For" + strings.Join(transformed, config.ParamSeparator+"For")
	case GenericNamingFlattened:
		return base + strings.Join(transformed, "")
	case GenericNamingDot:
		return base + "." + strings.Join(transformed, ".")
	default:
		sep := config.Separator
		if sep == "" {
			sep = "_"
		}
		paramSep := config.ParamSeparator
		if paramSep == "" {
			paramSep = "_"
		}
		return base + sep + strings.Join(transformed, paramSep) + sep
	}
}

func recursiveGenericName(name string) (base string, params []string) {
	if idx := strings.Index(name, "["); idx != -1 {
		if endIdx := strings.LastIndex(name, "]"); endIdx > idx {
			return name[:idx], recursiveSplitParams(name[idx+1 : endIdx])
		}
	}
	if idx := strings.Index(name, "<"); idx != -1 {
		if endIdx := strings.LastIndex(name, ">"); endIdx > idx {
			return name[:idx], recursiveSplitParams(name[idx+1 : endIdx])
		}
	}
	return name, nil
}

func recursiveSplitParams(s string) []string {
	if s == "" {
		return nil
	}
	var (
		params  []string
		current strings.Builder
		depth   = 0
	)
	for _, r := range s {
		switch r {
		case '[', '<':
			depth++
			current.WriteRune(r)
		case ']', '>':
			depth--
			current.WriteRune(r)
		case ',':
			if depth == 0 {
				if param := strings.TrimSpace(current.String()); param != "" {
					params = append(params, param)
				}
				current.Reset()
			} else {
				current.WriteRune(r)
			}
		default:
			current.WriteRune(r)
		}
	}
	if param := strings.TrimSpace(current.String()); param != "" {
		params = append(params, param)
	}
	return params
}

func recursiveTypeParam(param string, config GenericNamingConfig, charset nameCharset) string {
	param = strings.TrimLeft(param, "*")
	if strings.Contains(param, ".") && !strings.ContainsAny(param, "[]<>") {
		return toNameFragment(param, charset)
	}
	transformed := recursiveSchemaName(param, config, charset)
	if !config.PreserveCasing {
		transformed = recursivePascalCase(transformed)
	}
	return transformed
}

func recursivePascalCase(s string) string {
	titleCaser := cases.Title(language.English, cases.NoLower)
	var result strings.Builder
	capitalizeNext := true
	for _, r := range s {
		if r == '_' || r == '-' || r == '.' || r == '/' || r == ' ' {
			capitalizeNext = true
			continue
		}
		if capitalizeNext {
			result.WriteString(titleCaser.String(string(r)))
			capitalizeNext = false
		} else {
			result.WriteRune(r)
		}
	}
	return result.String()
}

// namingConfigs is every strategy with its casing both ways, with the default
// separators and with separators that are themselves cased or dropped when a
// parameter is put into PascalCase.
func namingConfigs() []GenericNamingConfig {
	strategies := []GenericNamingStrategy{
		GenericNamingUnderscore, GenericNamingOf, GenericNamingFor, GenericNamingFlattened, GenericNamingDot,
	}
	separators := [][2]string{{"_", "_"}, {"", ""}, {"x", "y"}, {".", "-"}, {"_and_", " "}, {"é", "ß"}, {"_", "y"}, {"-", "é"}, {"/", "/"},
		// Separators that are not UTF-8, which side by side can make a rune.
		{"\xc3", "\xa9"}, {"\xa9\xc3", "\xa9\xc3"}, {"\xe2\x82", "\xac"}, {"\xe2", "\x82\xac"}, {"\xf0\x9f", "\x98"}}
	configs := make([]GenericNamingConfig, 0, 2*len(separators)*len(strategies))
	for _, strategy := range strategies {
		for _, separator := range separators {
			for _, preserve := range []bool{false, true} {
				configs = append(configs, GenericNamingConfig{
					Strategy: strategy, Separator: separator[0], ParamSeparator: separator[1], PreserveCasing: preserve,
				})
			}
		}
	}
	return configs
}

func requireTheRecursiveReading(t *testing.T, name string) {
	t.Helper()
	for _, charset := range []nameCharset{charsetUnrestricted, charsetComponentName} {
		for _, config := range namingConfigs() {
			require.Equal(t, recursiveSchemaName(name, config, charset), transformSchemaName(name, config, charset),
				"name %q, config %+v, charset %d", name, config, charset)
		}
	}
}

// TestTransformSchemaNameReadsANameAsTheRecursiveReadingDoes holds the new
// name of a schema to what the recursive reading gives, for names written by
// hand around each rule of that reading and for names made at random from the
// characters the rules turn on.
func TestTransformSchemaNameReadsANameAsTheRecursiveReadingDoes(t *testing.T) {
	names := []string{
		"", " ", "Pet", "Response[User]", "Map[string,int]", "Response[List[User]]", "List<Item>",
		"Map<string,List<Item>>", "Response[List<User>]", "List<Map[K,V]>",
		// A base, a parameter or a whole name with nothing in it.
		"[]", "[User]", "A[]", "A[ ]", "A[,]", "A[ , ,]", "A[,B]", "A[B,]", "A[B,,C]", "A[[]]", "A[B[]]", "A[*]", "A[**]",
		"A[* ]", "A[ * b]", "A[-]", "A[.]", "A[_]", "A[B[-],C]", "A[B[.],c]", "A[B[-,c]]", "A[B[c,-,d]]", "A[B[c,d]]", "A[b[c[d,e],f],g]", "A[[-,c]]", "A[B[-,-,-]]", "A[B[-,c,-],-]", "A[B[C[-],-],d]", "A[[-],[-],[-]]", "A[[[-]],[x.y],[[-]]]", "<>", "A<>", "A< >", "[[[]]]",
		// Brackets that do not pair.
		"A[", "A]", "]A[", "A[B", "A]B[", "A[B]]", "A[[B]", "A[B]C", "A[B]C]", "A[B],C]", "A[B],C[D]", "A[B[C],D]]E",
		"A[]]B,C]", "A[B>,C]", "A[B<,C]", "A[B,C<D]", "A<B]", "A<B[C>]", "A<B[C]>", "A[B<C]>", "A>B<C[D]", "A<B]>",
		"A[B<C,D],E>]", "A[B],[C]", "A[<B,C>,D]", "a[b<c[d<e[f<g>>>", "a<b[c<d[e>]>]", "A[B]<C>", "A<B>[C]", "A<B[C",
		// Commas above and below the level they are written at.
		"A[B],C[D,E]", "A[B]],C,[[D]", "A[]],B,[C]", "A[>,B,<]", "A[B[C,D],E,F[G,H[I,J]]]", "A[B,C][D,E]",
		// Package qualified parameters, pointers and path qualified names.
		"A[common.Pet]", "A[*common.Pet]", "A[**a.b,*c]", "A[B[common.Pet]]", "A[B[common.Pet],x.y]", "A[a.b[c]]",
		"A[a.b<c]", "A[.]", "A[..]", "A[b.]", "A[.b]", "A[* a.b]", "A[*]", "pkg/v1.Response[Pet]", "Res ponse[User]",
		"Resp[example.com/pkg/Pet]", "Resp[List[example.com/pkg/Pet]]", "example.com/pkg/Pet", "a/b[c/d[e/f]]",
		// Casing, and characters a name fragment loses.
		"a[b]", "a[b[c]]", "a[b_c[d_e]]", "a[b-c,d.e,f g]", "A[user_data[some-name]]", "A[b c[d e]]", "A[_b[_c]]",
		"A[b[c]_]", "A[ß]", "A[ß[ß]]", "A[é[é.é]]", "A[ǆ[ǆ]]", "A[ŉ[ŉ]]", "A[1[2]]", "A[{b}[|c|]]", "A[b@c[d#e]]",
		"A[\xff[\xff]]", "\xff[\xff]", "A[b\xffc]", "A[\u00a0B\u00a0]", "A[\tB\n,\rC]", "A[\u2003]", "A[B[\u2003]]",
		"A[UnnamedSchema]", "A[[],[]]", "A[*[*]]", "A[*B[*C]]", "A[B*[C*]]",
	}
	for _, name := range names {
		requireTheRecursiveReading(t, name)
	}

	pieces := []string{
		"[", "[", "]", "]", "<", ">", ",", ",", ".", "/", "*", " ", "_", "-", "A", "b", "é", "ß", "1", "{", "\xff", "\u00a0",
	}
	r := rand.New(rand.NewPCG(11, 28))
	for range 4000 {
		var name strings.Builder
		for range 1 + r.IntN(14) {
			name.WriteString(pieces[r.IntN(len(pieces))])
		}
		requireTheRecursiveReading(t, name.String())
	}
}

// FuzzTransformSchemaName holds the new name to the recursive reading for
// whatever text the fuzzer finds.
func FuzzTransformSchemaName(f *testing.F) {
	for _, seed := range []string{"Response[List[User]]", "Map<string,List<Item>>", "A[B],C]", "A[*a.b,c/d[e]]"} {
		f.Add(seed, uint8(0), "_", "_", false, false)
		f.Add(seed, uint8(0), "\xc3", "\xa9", false, false)
	}
	f.Fuzz(func(t *testing.T, name string, strategy uint8, separator, paramSeparator string, preserve, oas3 bool) {
		config := GenericNamingConfig{
			Strategy:       GenericNamingStrategy(strategy % 5),
			Separator:      separator,
			ParamSeparator: paramSeparator,
			PreserveCasing: preserve,
		}
		charset := charsetUnrestricted
		if oas3 {
			charset = charsetComponentName
		}
		require.Equal(t, recursiveSchemaName(name, config, charset), transformSchemaName(name, config, charset))
	})
}

// nestedNames are schema names whose length is all nesting, each a way to write
// one level in a few bytes. A name is the size its author gives it.
func nestedNames(depth int) map[string]string {
	return map[string]string{
		"square brackets":       strings.Repeat("A[", depth) + "B" + strings.Repeat("]", depth),
		"angle brackets":        strings.Repeat("A<", depth) + "B" + strings.Repeat(">", depth),
		"both in turn":          strings.Repeat("A[B<", depth/2) + "C" + strings.Repeat(">]", depth/2),
		"square never closed":   strings.Repeat("a[b<", depth/2) + "c" + strings.Repeat(">", depth/2),
		"two parameters":        strings.Repeat("A[b,C[", depth/2) + "D" + strings.Repeat("],e]", depth/2),
		"no base":               strings.Repeat("[", depth) + "B" + strings.Repeat("]", depth),
		"pointers":              strings.Repeat("A[*", depth) + "B" + strings.Repeat("]", depth),
		"a qualified leaf":      strings.Repeat("A[", depth) + "common.Pet" + strings.Repeat("]", depth),
		"closed more than once": strings.Repeat("A[", depth) + "B" + strings.Repeat("]", 2*depth),
		"opened more than once": strings.Repeat("A[", 2*depth) + "B" + strings.Repeat("]", depth),
		"nothing inside":        strings.Repeat("A[", depth) + strings.Repeat("]", depth),
		"commas at every level": strings.Repeat("A[,", depth) + "B" + strings.Repeat(",]", depth),
	}
}

// TestANestedNameIsReadAsTheRecursiveReadingReadsIt compares the two readings
// over names nested deeply enough to leave every small case behind, and still
// shallow enough for the recursive reading to finish.
func TestANestedNameIsReadAsTheRecursiveReadingReadsIt(t *testing.T) {
	for shape, name := range nestedNames(300) {
		t.Run(shape, func(t *testing.T) {
			requireTheRecursiveReading(t, name)
		})
	}
}

// TestANestedNameCostsItsLength holds what renaming one schema allocates to a
// multiple of its name's length. A level of nesting takes two bytes of a name,
// so a reading that copies the rest of the name at each level costs the square
// of what the author wrote. The cost is measured in bytes allocated, which a
// slow machine does not change.
func TestANestedNameCostsItsLength(t *testing.T) {
	pathcosttest.SkipInRaceBuild(t)

	const depth = 6000
	// What a rename may allocate for each byte of the name: the positions kept
	// for the name's brackets and commas, the steps put off at each level, the
	// fragments, their casing and the new name.
	const perByte = 400
	for shape, name := range nestedNames(depth) {
		for _, config := range []GenericNamingConfig{
			DefaultGenericNamingConfig(),
			{Strategy: GenericNamingOf, PreserveCasing: true},
		} {
			for _, charset := range []nameCharset{charsetUnrestricted, charsetComponentName} {
				var got string
				allocated := pathcosttest.Allocated(func() { got = transformSchemaName(name, config, charset) })
				assert.NotEmpty(t, got)
				assert.LessOrEqual(t, allocated, uint64(perByte*len(name)),
					"%s, config %+v, charset %d: %d bytes allocated for a name of %d", shape, config, charset, allocated, len(name))
			}
		}
	}
}

// TestFixRenamesADeeplyNestedSchemaName runs the fix itself over a document
// whose one schema name is nested a hundred thousand levels deep, with the
// stack held to a size that a call for each level would pass.
func TestFixRenamesADeeplyNestedSchemaName(t *testing.T) {
	defer debug.SetMaxStack(debug.SetMaxStack(1 << 20))

	const depth = 100_000
	name := strings.Repeat("A[", depth) + "user" + strings.Repeat("]", depth)
	doc := &parser.OAS3Document{
		OpenAPI:    "3.0.3",
		OASVersion: parser.OASVersion303,
		Info:       &parser.Info{Title: "t", Version: "1"},
		Paths:      parser.Paths{},
		Components: &parser.Components{Schemas: map[string]*parser.Schema{name: {Type: "string"}}},
	}
	f := New()
	f.EnabledFixes = []FixType{FixTypeRenamedGenericSchema}
	result, err := f.FixParsed(parser.ParseResult{
		Version: "3.0.3", OASVersion: parser.OASVersion303, Document: doc, SourceFormat: parser.SourceFormatYAML,
	})
	require.NoError(t, err)

	fixed, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	// Every parameter below the first is put into PascalCase, which drops the
	// separators written around it.
	want := "A_" + strings.Repeat("A", depth-1) + "User_"
	require.Len(t, fixed.Components.Schemas, 1)
	for got := range fixed.Components.Schemas {
		require.Equal(t, len(want), len(got))
		require.True(t, got == want, "the new name is not the expected one")
	}
}
