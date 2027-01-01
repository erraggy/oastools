// This file implements detection and transformation of invalid schema names.
// Third-party code generators often produce OpenAPI specs with schema names containing
// unencoded special characters (like Response[User] for generic types). This file provides
// detection, parsing, and transformation of such names into valid schema names.

package fixer

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/erraggy/oastools/internal/naming"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/internal/schemautil"
	"github.com/erraggy/oastools/parser"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// GenericNamingStrategy defines how generic type parameters are formatted
// in schema names when transforming invalid names to valid ones.
type GenericNamingStrategy int

const (
	// GenericNamingUnderscore replaces brackets with underscores.
	// Example: Response[User] -> Response_User_
	GenericNamingUnderscore GenericNamingStrategy = iota

	// GenericNamingOf uses "Of" separator between base type and parameters.
	// Example: Response[User] -> ResponseOfUser
	GenericNamingOf

	// GenericNamingFor uses "For" separator.
	// Example: Response[User] -> ResponseForUser
	GenericNamingFor

	// GenericNamingFlattened removes brackets entirely.
	// Example: Response[User] -> ResponseUser
	GenericNamingFlattened

	// GenericNamingDot uses dots as separator.
	// Example: Response[User] -> Response.User
	GenericNamingDot
)

// String returns the string representation of a GenericNamingStrategy.
func (s GenericNamingStrategy) String() string {
	switch s {
	case GenericNamingUnderscore:
		return "underscore"
	case GenericNamingOf:
		return "of"
	case GenericNamingFor:
		return "for"
	case GenericNamingFlattened:
		return "flattened"
	case GenericNamingDot:
		return "dot"
	default:
		return fmt.Sprintf("unknown(%d)", int(s))
	}
}

// ParseGenericNamingStrategy parses a string into a GenericNamingStrategy.
// Supported values: "underscore", "of", "for", "flattened", "dot" (case-insensitive).
func ParseGenericNamingStrategy(s string) (GenericNamingStrategy, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "underscore", "_":
		return GenericNamingUnderscore, nil
	case "of":
		return GenericNamingOf, nil
	case "for":
		return GenericNamingFor, nil
	case "flattened", "flat":
		return GenericNamingFlattened, nil
	case "dot", ".":
		return GenericNamingDot, nil
	default:
		return GenericNamingUnderscore, fmt.Errorf("fixer: unknown generic naming strategy: %q", s)
	}
}

// GenericNamingConfig provides fine-grained control over generic type naming.
type GenericNamingConfig struct {
	// Strategy is the primary generic naming approach.
	Strategy GenericNamingStrategy

	// Separator is used between base type and parameters for underscore strategy.
	// Default: "_"
	Separator string

	// ParamSeparator is used between multiple type parameters.
	// Example with ParamSeparator="_": Map[string,int] -> Map_string_int
	// Default: "_"
	ParamSeparator string

	// PreserveCasing when false converts type parameters to PascalCase.
	// When true, keeps original casing of type parameters.
	// Default: false (convert to PascalCase)
	PreserveCasing bool
}

// DefaultGenericNamingConfig returns the default generic naming configuration.
// This uses underscore strategy with "_" separators and converts params to PascalCase.
func DefaultGenericNamingConfig() GenericNamingConfig {
	return GenericNamingConfig{
		Strategy:       GenericNamingUnderscore,
		Separator:      "_",
		ParamSeparator: "_",
		PreserveCasing: false,
	}
}

// invalidSchemaNameChars contains characters that require URL encoding in $ref values.
// These characters cause issues when used in schema names because JSON Pointer
// references to them require percent-encoding.
//
// This is the whole detection rule only under [charsetUnrestricted], where the
// spec imposes none of its own. OAS 3.x has an allowlist that already covers
// every character here, so [charsetComponentName] never consults this list —
// see [nameCharset.allowsInName].
var invalidSchemaNameChars = []rune{
	'[', ']', // square brackets (generics)
	'<', '>', // angle brackets (generics in some languages)
	',',      // comma (multiple type parameters)
	' ',      // space
	'{', '}', // curly braces
	'|',  // pipe
	'\\', // backslash
	'^',  // caret
	'`',  // backtick
}

// nameCharset is the set of characters a schema name may use. The OAS versions
// disagree, so both halves of a rename — deciding a name needs one, and building
// the replacement — are driven by this rather than by one hardcoded rule.
type nameCharset uint8

const (
	// charsetUnrestricted applies to OAS 2.0, which places no charset constraint
	// on the keys of the definitions object. A name there is renamed only for
	// the characters in [invalidSchemaNameChars], which is the fixer's own
	// judgement about what trips up tooling rather than anything the spec says.
	charsetUnrestricted nameCharset = iota

	// charsetComponentName applies to OAS 3.x, whose Components Object requires
	// every key to match [naming.ComponentNamePattern]. That rule is an
	// allowlist, so a denylist can never keep up with it: "pkg/Pet", "Pet@v1"
	// and "Pét" are all illegal without containing a single character worth
	// enumerating.
	charsetComponentName
)

// charsetForVersion returns the charset a document's schema names must satisfy.
func charsetForVersion(version parser.OASVersion) nameCharset {
	if version == parser.OASVersion20 {
		return charsetUnrestricted
	}
	return charsetComponentName
}

// allowsInName reports whether r may appear in a name the fixer leaves alone.
//
// This is the detection rule, and it is deliberately not the same question as
// [nameCharset.allowsInReplacement]. Under OAS 2.0 a "/" is legal in a
// definitions key and resolves correctly once escaped, so renaming it would
// rewrite a valid document; the fixer only steps in for the characters it knows
// break tooling. Under OAS 3.x the spec itself settles it.
func (c nameCharset) allowsInName(r rune) bool {
	if c == charsetComponentName {
		return naming.IsComponentNameChar(r)
	}
	return !slices.Contains(invalidSchemaNameChars, r)
}

// allowsInReplacement reports whether r may appear in a name the fixer builds.
//
// Stricter than [nameCharset.allowsInName] under OAS 2.0: a generated name
// should not reintroduce a character that forces every $ref reaching it to be
// escaped, even where the spec would permit it.
func (c nameCharset) allowsInReplacement(r rune) bool {
	if c == charsetComponentName {
		return naming.IsComponentNameChar(r)
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.'
}

// hasInvalidSchemaNameChars returns true if name contains characters that
// require the schema to be renamed under the given charset.
func hasInvalidSchemaNameChars(name string, charset nameCharset) bool {
	// Empty or whitespace-only names are invalid
	if strings.TrimSpace(name) == "" {
		return true
	}

	for _, c := range name {
		if !charset.allowsInName(c) {
			return true
		}
	}
	return false
}

// unnamedSchema is the name given to a schema whose own name leaves nothing a
// name can be made of.
const unnamedSchema = "UnnamedSchema"

// transformSchemaName applies the naming strategy to generate a valid schema name
// from an invalid generic-style name.
//
// Examples with GenericNamingOf and an empty ParamSeparator:
//
//	"Response[User]" -> "ResponseOfUser"
//	"Map[string,int]" -> "MapOfStringOfInt"
//	"Response[List[User]]" -> "ResponseOfListOfUser"
//
// A name is generic when it holds a "[" with a "]" somewhere after it: the text
// before the first "[" is the base and the text up to the last "]" is the type
// parameters, split at the commas that no bracket inside them encloses. A name
// with no such pair is read the same way for "<" and ">". Whatever follows the
// closing bracket is left out. Each parameter is read as a name in turn, after
// the leading "*" of a Go pointer comes off it, and is put into PascalCase
// unless the configuration preserves its casing. A parameter that is
// package-qualified (it holds a dot and no bracket) is not cased itself, so
// it keeps its dots where it is a parameter of the name as a whole. Inside a
// parameter that is cased, it is cased with that parameter and loses them:
// "A[common.Pet]" keeps "common.Pet" and "A[B[common.Pet]]" has "BCommonPet".
//
// The author of a document chooses how long a name is and how deeply it nests,
// and a level of nesting takes two bytes. So the name is read in one pass over
// positions worked out once (see [nameWriter]), with no call and no copy of the
// remaining text for each level.
func transformSchemaName(name string, config GenericNamingConfig, charset nameCharset) string {
	// With no opening bracket the whole name is one fragment. It gets the same
	// treatment a base or a type parameter would, so a path-qualified name
	// reduces the same way whether or not it happens to be generic:
	// "example.com/pkg/Pet" and "Resp[example.com/pkg/Pet]" both keep their
	// qualification as dots rather than losing it to underscores. An empty
	// or whitespace-only name leaves no fragment.
	if !strings.ContainsAny(name, "[<") {
		if fragment := toNameFragment(name, charset); fragment != "" {
			return fragment
		}
		return unnamedSchema
	}

	w := newNameWriter(name, config, charset)
	w.out = make([]byte, 0, len(name))
	w.schemaName(0, len(name))
	for len(w.todo) > 0 {
		step := w.todo[len(w.todo)-1]
		w.todo = w.todo[:len(w.todo)-1]
		if step.leaves {
			w.leaveParam(step)
		} else {
			w.nextParam(step)
		}
	}
	return string(w.out)
}

// The two bracket styles a generic name is written in, in the order they are
// tried.
var (
	nameOpeners = [2]byte{'[', '<'}
	nameClosers = [2]byte{']', '>'}
)

// nameIndex answers, for any part of a name, the questions reading it as a
// generic name asks, each without reading the part: where its first opening
// bracket is, where its last closing one is, and where its next comma outside
// every bracket is. Asking the text instead reads the rest of the name at each
// level of nesting.
type nameIndex struct {
	// opens[style][i] is the first position at or after i that holds the
	// style's opening bracket, or the name's length.
	opens [2][]int
	// closes[style][i] is the last position before i that holds the style's
	// closing bracket, or -1.
	closes [2][]int
	// comma[i] is the first position at or after i that holds a comma as deep
	// in brackets as position i is, or the name's length. Depth counts both
	// styles together and may go below where it began, as a count of the
	// brackets in a part of the name does.
	comma []int
}

func newNameIndex(name string) nameIndex {
	n := len(name)
	// One allocation holds the five lists and, after them, the list the last
	// of them is worked out with.
	positions := make([]int, 6*(n+1))
	cut := func() []int {
		part := positions[: n+1 : n+1]
		positions = positions[n+1:]
		return part
	}
	idx := nameIndex{opens: [2][]int{cut(), cut()}, closes: [2][]int{cut(), cut()}, comma: cut()}

	depth, lowest, highest := 0, 0, 0
	for style := range idx.closes {
		idx.closes[style][0] = -1
	}
	for i := range n {
		for style, closer := range nameClosers {
			idx.closes[style][i+1] = idx.closes[style][i]
			if name[i] == closer {
				idx.closes[style][i+1] = i
			}
		}
		depth += bracketStep(name[i])
		lowest, highest = min(lowest, depth), max(highest, depth)
	}

	// The nearest comma to the right at each depth, as the name is read from
	// its end.
	nearest := positions[:highest-lowest+1]
	for i := range nearest {
		nearest[i] = n
	}
	for style := range idx.opens {
		idx.opens[style][n] = n
	}
	idx.comma[n] = n
	for i := n - 1; i >= 0; i-- {
		for style, opener := range nameOpeners {
			idx.opens[style][i] = idx.opens[style][i+1]
			if name[i] == opener {
				idx.opens[style][i] = i
			}
		}
		depth -= bracketStep(name[i])
		if name[i] == ',' {
			nearest[depth-lowest] = i
		}
		idx.comma[i] = nearest[depth-lowest]
	}
	return idx
}

// bracketStep is what a character adds to the depth of the text after it.
func bracketStep(c byte) int {
	switch c {
	case '[', '<':
		return 1
	case ']', '>':
		return -1
	}
	return 0
}

// nameStep is work a [nameWriter] has put off until what it wrote in between
// is finished.
type nameStep struct {
	// A step that does not leave a parameter reads the next one of a list:
	// lo and hi bound the text of the list not yet read (lo is hi or past
	// it once its last parameter is read), and first says none has been written.
	lo, hi int
	first  bool

	// leaves marks the end of a parameter put into PascalCase, with the
	// casing the text around it was written in and where its text began.
	leaves          bool
	pascal, capNext bool
	start           int
	// cut is the start of a rune that the text around the parameter ended
	// with, see [nameWriter.cut].
	cut string
}

// nameWriter writes the new name of one generic schema name. A parameter that
// is generic itself is not handed to a call of its own: what remains to be
// done after it waits in todo, so a name nested a million levels deep needs no
// more stack than a flat one.
type nameWriter struct {
	name    string
	config  GenericNamingConfig
	charset nameCharset
	idx     nameIndex
	out     []byte
	todo    []nameStep

	// What the strategy writes after the base, between two parameters and
	// after the last one.
	prefix, between, suffix string

	// pascal is set while the text written belongs to a parameter put into
	// PascalCase, and capNext while its next letter begins a word.
	pascal, capNext bool
	title           cases.Caser
	// cut holds the last bytes of the text cased so far when they are the
	// start of a rune that the text ends within. Only a separator of the
	// configuration that is not UTF-8 ends so. The bytes are not written until
	// the text that follows shows what they are: the rest of the rune, when a
	// separator that begins with it comes next, and otherwise bytes that are
	// no rune, each written as U+FFFD.
	cut string
}

func newNameWriter(name string, config GenericNamingConfig, charset nameCharset) nameWriter {
	w := nameWriter{name: name, config: config, charset: charset, idx: newNameIndex(name)}
	switch config.Strategy {
	case GenericNamingOf:
		w.prefix, w.between = "Of", config.ParamSeparator+"Of"
	case GenericNamingFor:
		w.prefix, w.between = "For", config.ParamSeparator+"For"
	case GenericNamingFlattened:
	case GenericNamingDot:
		w.prefix, w.between = ".", "."
	default: // GenericNamingUnderscore
		sep := config.Separator
		if sep == "" {
			sep = "_"
		}
		paramSep := config.ParamSeparator
		if paramSep == "" {
			paramSep = "_"
		}
		w.prefix, w.between, w.suffix = sep, paramSep, sep
	}
	if !config.PreserveCasing {
		// Use golang.org/x/text/cases for proper Unicode title casing
		w.title = cases.Title(language.English, cases.NoLower)
	}
	return w
}

// schemaName writes the new name of name[lo:hi], or its base and the start of
// its parameters, leaving the parameters to todo.
func (w *nameWriter) schemaName(lo, hi int) {
	if baseEnd, paramsLo, paramsHi, ok := w.generic(lo, hi); ok {
		if _, _, _, any := w.param(paramsLo, paramsHi); any {
			// The base is spliced into the result, so it carries whatever the
			// original name had in front of the bracket: "Res ponse[User]"
			// and "pkg/v1.Response[Pet]" both reach here. It needs the
			// treatment a parameter gets or the new name is no more legal
			// than the old one.
			w.write(toNameFragment(w.name[lo:baseEnd], w.charset))
			w.write(w.prefix)
			w.todo = append(w.todo, nameStep{lo: paramsLo, hi: paramsHi, first: true})
			return
		}
	}
	// With no type parameters the whole name is one fragment, and a name of
	// nothing but space, or of nothing, leaves none.
	if fragment := toNameFragment(w.name[lo:hi], w.charset); fragment != "" {
		w.write(fragment)
		return
	}
	w.write(unnamedSchema)
}

// generic reads name[lo:hi] as a base and bracketed type parameters: where the
// base ends and where the text between the brackets begins and ends. Square
// brackets are tried first, and a name that has a pair of them is not tried
// for angle brackets, whatever is between them.
func (w *nameWriter) generic(lo, hi int) (baseEnd, paramsLo, paramsHi int, ok bool) {
	for style := range nameOpeners {
		if open := w.idx.opens[style][lo]; open < hi {
			if end := w.idx.closes[style][hi]; end > open {
				return open, open + 1, end, true
			}
		}
	}
	return 0, 0, 0, false
}

// param finds the first type parameter in name[lo:hi], a list split at the
// commas no bracket in it encloses: the parameter's bounds with the space
// around it left out, and where the list goes on after it, which is hi or
// past it after the last one. A part of the list with nothing but space in it is no
// parameter. ok is false when the list has none left.
func (w *nameWriter) param(lo, hi int) (start, end, next int, ok bool) {
	for lo < hi {
		partEnd := min(w.idx.comma[lo], hi)
		part := w.name[lo:partEnd]
		start = lo + len(part) - len(strings.TrimLeftFunc(part, unicode.IsSpace))
		end = start + len(strings.TrimSpace(part))
		lo = partEnd + 1
		if start < end {
			return start, end, lo, true
		}
	}
	return 0, 0, 0, false
}

// nextParam writes the next type parameter of a list, or what ends the list.
func (w *nameWriter) nextParam(step nameStep) {
	start, end, next, ok := w.param(step.lo, step.hi)
	if !ok {
		w.write(w.suffix)
		return
	}
	if !step.first {
		w.write(w.between)
	}
	w.todo = append(w.todo, nameStep{lo: next, hi: step.hi})
	w.typeParam(start, end)
}

// typeParam writes the type parameter name[lo:hi] while preserving package
// qualification, which the casing of a parameter around it still removes.
// Examples:
//
//	"*common.Pet" → "common.Pet" (pointer stripped, package preserved)
//	"common.Pet" → "common.Pet" (package preserved)
//	"*User" → "User" (pointer stripped, then PascalCased if configured)
//	"List[User]" → read as a name of its own
func (w *nameWriter) typeParam(lo, hi int) {
	// Strip leading pointer asterisks (Go pointer syntax leaking from code generators)
	for lo < hi && w.name[lo] == '*' {
		lo++
	}

	// If it's a package-qualified name (like common.Pet), preserve the
	// qualification to avoid corrupting the reference, cleaning only the
	// characters that cannot survive into a schema name
	if w.packageQualified(lo, hi) {
		w.write(toNameFragment(w.name[lo:hi], w.charset))
		return
	}

	// A generic type or a simple name is read as a name, in PascalCase unless
	// casing is preserved. Its casing starts afresh, and what was in force
	// around it comes back when it ends.
	if !w.config.PreserveCasing {
		// A cut rune is written here as what it is if the parameter writes
		// anything, since cased text begins with a whole rune. If it writes
		// nothing that is taken back, and the rune stays cut.
		step := nameStep{leaves: true, pascal: w.pascal, capNext: w.capNext, cut: w.cut}
		w.endCut()
		step.start = len(w.out)
		w.todo = append(w.todo, step)
		w.pascal, w.capNext = true, true
	}
	w.schemaName(lo, hi)
}

// packageQualified reports whether name[lo:hi] appears to be a
// package-qualified name: it contains a dot but no brackets indicating
// generics. Examples: "common.Pet" → true, "Response[User]" → false,
// "Pet" → false. The brackets are asked of the index, so the text is read for
// its dot only where nothing is nested in it.
func (w *nameWriter) packageQualified(lo, hi int) bool {
	for style := range nameOpeners {
		if w.idx.opens[style][lo] < hi || w.idx.closes[style][hi] >= lo {
			return false
		}
	}
	return strings.Contains(w.name[lo:hi], ".")
}

// leaveParam ends a parameter put into PascalCase. A parameter that wrote
// anything leaves the text around it in the middle of a word: PascalCase holds
// no separator, and its first letter is cased already. One that wrote nothing
// leaves the casing around it where it was.
func (w *nameWriter) leaveParam(step nameStep) {
	w.endCut()
	w.pascal = step.pascal
	if len(w.out) > step.start {
		w.capNext = false
		return
	}
	w.out = w.out[:step.start-len(step.cut)*utf8.RuneLen(utf8.RuneError)]
	w.capNext, w.cut = step.capNext, step.cut
}

// endCut writes the bytes of a cut rune as text that ends there.
func (w *nameWriter) endCut() {
	for range len(w.cut) {
		w.writeRune(utf8.RuneError)
	}
	w.cut = ""
}

// write adds text to the new name, in PascalCase inside a parameter that is put
// into it: separators (underscore, hyphen, dot, slash, space) are left out and
// the letter after one is capitalized, as the first letter is.
//
// Examples:
//
//	"user_data" -> "UserData"
//	"some-name" -> "SomeName"
//	"alreadyPascal" -> "AlreadyPascal"
//
// Text is cased as one text however many calls write it (see the cut field),
// and once, by the innermost parameter it belongs to. Casing it again
// for each parameter around that one, as nesting would have it, changes
// nothing: cased text holds no separator, and the title case of a letter is
// its own title case.
func (w *nameWriter) write(text string) {
	if !w.pascal {
		w.out = append(w.out, text...)
		return
	}
	if w.cut != "" {
		text, w.cut = w.cut+text, ""
	}
	for i, r := range text {
		if !utf8.FullRuneInString(text[i:]) {
			w.cut = text[i:]
			return
		}
		w.writeRune(r)
	}
}

// writeRune adds one rune of the text of a parameter put into PascalCase.
func (w *nameWriter) writeRune(r rune) {
	if r == '_' || r == '-' || r == '.' || r == '/' || r == ' ' {
		w.capNext = true
		return
	}
	if w.capNext {
		w.out = append(w.out, w.title.String(string(r))...)
		w.capNext = false
	} else {
		w.out = utf8.AppendRune(w.out, r)
	}
}

// toNameFragment reduces one fragment of a generated schema name — a base name
// or a package-qualified type parameter — to the characters a schema name may
// contain.
//
// Every fragment spliced into a transformed name needs this. Cleaning only the
// parameters leaves the base free to carry a bracket-adjacent space, comma, or
// brace straight through, producing a name as illegal as the one it replaced.
//
// Path separators are folded to "." before the general sanitizer runs, so they
// do not become the "_" it would otherwise produce: a dot is what the fragment
// already uses to qualify its package, and it keeps every segment, so two types
// differing only by package still reduce to distinct names.
func toNameFragment(name string, charset nameCharset) string {
	return sanitizeSchemaName(flattenPathQualifier(name), charset)
}

// flattenPathQualifier rewrites the "/" separators of a path-qualified type
// name as dots: "example.com/petstore/pkg/store.Pet" becomes
// "example.com.petstore.pkg.store.Pet".
//
// Code-first generators emit these for package-qualified generic parameters, and
// a "/" cannot stay in the new name: OAS 3.x rejects a component name outright
// unless it satisfies [naming.ComponentNamePattern], and while OAS 2.0 permits
// one in a definitions key, every $ref reaching it then needs escaping —
// exactly the encoding trouble this fix removes.
//
// Empty segments are dropped, so a doubled, leading, or trailing slash cannot
// leave a stray dot behind.
func flattenPathQualifier(name string) string {
	if !strings.Contains(name, "/") {
		return name
	}
	return strings.Join(strings.FieldsFunc(name, func(r rune) bool { return r == '/' }), ".")
}

// sanitizeSchemaName removes or replaces invalid characters with underscores.
// This is a fallback for names that aren't cleanly generic-style but still
// contain problematic characters.
func sanitizeSchemaName(name string, charset nameCharset) string {
	// The OAS 3.x charset has one sanitizer, shared with the converter.
	if charset == charsetComponentName {
		return naming.SanitizeComponentName(name)
	}

	var result strings.Builder
	result.Grow(len(name))

	for _, r := range name {
		if charset.allowsInReplacement(r) {
			result.WriteRune(r)
		} else {
			result.WriteRune('_')
		}
	}

	// Clean up multiple consecutive underscores
	s := result.String()
	for strings.Contains(s, "__") {
		s = strings.ReplaceAll(s, "__", "_")
	}

	// Remove leading/trailing underscores
	s = strings.Trim(s, "_")

	return s
}

// splitSchemaRef splits a schema $ref into its prefix and its name token, for
// either OAS version. ok is false for a ref that names something other than a
// local schema, an external one included.
//
// The prefix is matched through [pathutil.CutRefPrefix], so a ref that
// percent-encodes the pointer separators themselves — "#%2Fcomponents%2Fschemas%2F…"
// — splits like the raw form and yields the raw prefix. That matters because
// [buildRefRenameMap] keys on raw prefixes: matching only the raw spelling here
// left such a ref dangling after a rename, while prune already recognized it and
// kept the schema alive.
func splitSchemaRef(ref string) (prefix, name string, ok bool) {
	for _, p := range [2]string{pathutil.RefPrefixSchemas, pathutil.RefPrefixDefinitions} {
		if n, found := pathutil.CutRefPrefix(ref, p); found {
			return p, n, true
		}
	}
	return "", "", false
}

// canonicalSchemaRefKey reduces a schema $ref to the decoded key
// [buildRefRenameMap] registers alongside the undecoded one: the prefix
// verbatim, followed by the name with both escaping conventions reversed.
//
// This is the fallback half of the lookup, not the whole of it. Decoding is
// lossy — see [pathutil.DecodeRefToken] — so a ref is matched against its exact
// spelling first and only reduced here when that misses. Reducing
// unconditionally would stop a component genuinely named "Foo%20Bar[Pet]" from
// matching a $ref that spells it the same way.
//
// A ref that names something other than a schema is returned unchanged, and so
// matches no key.
func canonicalSchemaRefKey(ref string) string {
	// Without an escape sequence the ref is already its own decoded form. This
	// runs for every $ref in the document, so the fast path is worth it.
	if !strings.ContainsAny(ref, "%~") {
		return ref
	}
	prefix, name, ok := splitSchemaRef(ref)
	if !ok {
		return ref
	}
	return prefix + pathutil.DecodeRefToken(name)
}

// lookupRenamedRef resolves a $ref against the rename map and returns what to
// write in its place. ok is false where the reference stands.
//
// A reference that is a schema's name with nothing in it to read two ways is
// answered from the map. Any other is worked out by [rewrittenRef] and the
// answer is remembered: one reference can be written at many places for the
// cost of one, as a YAML alias does, so it is worked out once and every use of
// it is given the same string.
func lookupRenamedRef(ref string, renames refRenameMap) (newRef string, ok bool) {
	if newRef, held, decoded := schemaEntry(renames, ref); held && !decoded && namesOneSchema(ref) {
		return newRef, newRef != ""
	}
	answer, known := renames.answers[ref]
	if !known {
		answer = rewrittenRef(ref, renames)
		renames.answers[ref] = answer
	}
	return answer, answer != ""
}

// namesOneSchema reports whether ref, which is the prefix of a schema's
// reference as it is spelled followed by a name the document holds, leads to
// the schema of that name. It does unless a "/" ends the name before that or a
// "~" makes it another: a percent sign is read as written first.
func namesOneSchema(ref string) bool {
	_, rest, _ := splitSchemaRef(ref)
	return strings.IndexByte(rest, '/') < 0 && strings.IndexByte(rest, '~') < 0
}

// decodedMark begins the value renames holds under the decoded spelling of a
// renamed schema's name, where that spelling is not the name itself (see
// [buildRefRenameMap]), followed by the schema's new reference.
const decodedMark = "\x01"

// schemaEntry returns what renames holds for a schema under key. held reports
// an entry, newRef is empty for a schema that keeps its name, and decoded
// reports that key is not the schema's name but what its name decodes to.
func schemaEntry(renames refRenameMap, key string) (newRef string, held, decoded bool) {
	newRef, held = renames.refs[key]
	newRef, decoded = strings.CutPrefix(newRef, decodedMark)
	return newRef, held, decoded
}

// rewrittenRef works out what replaces ref, or "" where ref stands.
//
// The readings [pathutil.ResolvePointer] makes come first, in its order, so
// that a reference keeps the target it had (see [followedRef]). One that leads
// nowhere for it is then taken as one name, which is how generators that do not
// escape a "/" inside a name write a reference ("#/definitions/pkg/store.Pet"):
// under the name its RFC 6901 escapes give, as written, and decoded, or only
// decoded where it percent-encodes its prefix. Last of all it follows a schema
// whose own name decodes to the same (see [lookupSchemaRef]): no schema is
// called what it says, and left alone it would lose that one to a prune. So
// "User/properties/data" is the property of "User" where there is one, and the
// schema called all of that only where there is not.
func rewrittenRef(ref string, renames refRenameMap) string {
	prefix, rest, ok := splitSchemaRef(ref)
	if !ok {
		return ""
	}
	followed, led := followedRef(ref, prefix, rest, renames)
	if led {
		return followed
	}
	if strings.HasPrefix(ref, prefix) && strings.Contains(rest, "~") {
		if newRef, held := heldSchemaRef(ref, prefix, rest, pathutil.UnescapeRefToken(rest), renames); held {
			return newRef
		}
	}
	if newRef, held := lookupSchemaRef(ref, renames); held {
		return newRef
	}
	return followed
}

// followedRef reads ref as [pathutil.ResolvePointer] does: as written first,
// then percent-decoded. The first reading that leads somewhere decides, and
// newRef is then what replaces ref, or "" where the schema it leads to or into
// keeps its name. So "Pet%41/properties/id" beside a schema called "PetA" is a
// pointer into "PetA" unless the schema called "Pet%41" has that property.
//
// led is false where no reading leads anywhere. newRef is then what to write if
// the reference is not one name either: it must lead nowhere afterwards too,
// and follows the rename of the schema it names only where that is certain.
//
// A new reference is the renamed schema's followed by the rest of the pointer
// as it was written, so "#/components/schemas/Page<User>/properties/data" keeps
// its "/properties/data". Where the reference was read decoded, the rest is
// written decoded, unless it still holds a percent sign then and the schema has
// nothing spelled as the rest is written: it stays as written, behind a "/".
func followedRef(ref, prefix, rest string, renames refRenameMap) (newRef string, led bool) {
	written, deeper := cutWritten(rest)
	// What is written where no reading leads anywhere: see below.
	nowhere := ""
	// Only a reference that writes its prefix as it is spelled is read as
	// written, and a name with a "~" that escapes nothing is no pointer's.
	if strings.HasPrefix(ref, prefix) && pathutil.ValidTildes(written) {
		name := pathutil.UnescapeRefToken(written)
		newRef, held := heldSchemaRef(ref, prefix, written, name, renames)
		switch {
		case held && (deeper == "" || renames.leads(name, deeper)):
			return intoSchema(newRef, deeper), true
		case held:
			nowhere = intoSchema(newRef, deeper)
		}
		if !strings.Contains(rest, "%") {
			// With nothing to decode, the decoded reading is the one just tried.
			return nowhere, false
		}
	}
	// A reference that led nowhere before the rename must lead nowhere after
	// it. Behind the new name its rest is safe where it holds nothing to
	// decode, since both readings of it are then the one that led nowhere.
	// Otherwise the reference stands, and its old name leads nowhere unless
	// the rename gives that very name to another schema.
	if strings.Contains(deeper, "%") {
		nowhere = ""
	}
	decoded, _ := cutDecoded(written)
	// The rest of the pointer starts where the decoded name ends.
	deeper = rest[len(decoded):]
	// The whole reference is decoded in this reading, the name and the rest
	// alike, and one that cannot be decoded has no such reading.
	token, err := url.PathUnescape(decoded)
	if err != nil || !pathutil.ValidTildes(token) {
		return nowhere, false
	}
	unescaped, err := url.PathUnescape(deeper)
	if err != nil {
		return nowhere, false
	}
	name := pathutil.UnescapeRefToken(token)
	newRef, held := heldSchemaRef(ref, prefix, decoded, name, renames)
	switch {
	case !held:
		return nowhere, false
	case deeper == "":
		return newRef, true
	case !renames.leads(name, unescaped):
		if strings.Contains(unescaped, "%") {
			return nowhere, false
		}
		// It led nowhere, and behind the new name it has one reading, the one
		// that led nowhere.
		return intoSchema(newRef, unescaped), false
	}
	// The new name is found as written, so the rest opens with a "/" as
	// written, whether it did or opened with the encoded form of one.
	if deeper[0] != '/' {
		deeper = "/" + deeper[len("%2F"):]
	}
	if strings.Contains(unescaped, "%") && !renames.leads(name, deeper) {
		// Written decoded, a rest that holds a percent sign once decoded would
		// be decoded a second time by a reader that decodes before it looks.
		// Nothing in the schema is spelled as the rest is written, so the rest
		// stays as written and is still found by decoding it once.
		return intoSchema(newRef, deeper), true
	}
	// The rest is written decoded and is found as written, like the name:
	// "%69d" would otherwise name a property called that and no longer "id".
	return intoSchema(newRef, unescaped), true
}

// intoSchema returns the reference to what deeper leads to in the schema whose
// new reference is newRef, or "" for a schema that keeps its name.
func intoSchema(newRef, deeper string) string {
	if newRef == "" {
		return ""
	}
	return newRef + deeper
}

// heldSchemaRef looks up the schema called name, which ref spells as token
// right after prefix. held reports that the rename map has an entry for that
// name, and newRef is empty for a schema that keeps its name (see
// [buildRefRenameMap]). The name is looked up as it is, never decoded again,
// and an entry under what another schema's name decodes to is not one for it:
// each reading of a reference has one name for the schema, and anything looser
// finds a schema that reading does not lead to.
//
// The key is cut from ref, with no new string, where ref spells the name as it
// is called and writes its prefix as it is spelled.
func heldSchemaRef(ref, prefix, token, name string, renames refRenameMap) (newRef string, held bool) {
	var decoded bool
	if name == token && strings.HasPrefix(ref, prefix) {
		newRef, held, decoded = schemaEntry(renames, ref[:len(prefix)+len(token)])
	} else {
		newRef, held, decoded = schemaEntry(renames, prefix+name)
	}
	if decoded {
		return "", false
	}
	return newRef, held
}

// lookupSchemaRef resolves a reference to a schema by name against the rename
// map: a schema called what the reference spells, then one called what the
// reference decodes to, then one whose own name decodes to what the reference
// decodes to or, last, to what it spells. held reports that the document holds such a schema, and
// newRef is empty for one that keeps its name (see [buildRefRenameMap]).
func lookupSchemaRef(ref string, renames refRenameMap) (newRef string, held bool) {
	spelled, spelledHeld, decoded := schemaEntry(renames, ref)
	if spelledHeld && !decoded {
		return spelled, true
	}
	if newRef, held, _ = schemaEntry(renames, canonicalSchemaRefKey(ref)); held {
		return newRef, true
	}
	return spelled, spelledHeld
}

// rewriteSchemaRefs recursively rewrites $ref values in a schema using the rename map.
// Look refs up with [lookupRenamedRef] rather than indexing the map directly,
// or a ref that spells the name in any encoding will miss.
//
// Example:
//
//	renames.refs = map[string]string{
//	    "#/components/schemas/Response[User]": "#/components/schemas/ResponseOfUser",
//	}
//
// This handles all schema locations where $ref can appear:
//   - Direct schema.Ref
//   - properties map
//   - additionalProperties
//   - items
//   - allOf, anyOf, oneOf arrays
//   - not schema
//   - prefixItems, contains, propertyNames
//   - dependentSchemas, if/then/else, $defs
//   - discriminator.mapping values
func rewriteSchemaRefs(schema *parser.Schema, renames refRenameMap) {
	if schema == nil || len(renames.refs) == 0 {
		return
	}

	// Track visited schemas to handle circular references
	visited := make(map[*parser.Schema]bool)
	rewriteSchemaRefsRecursive(schema, renames, visited)
}

// rewriteSchemaRefsRecursive is the internal recursive implementation.
func rewriteSchemaRefsRecursive(schema *parser.Schema, renames refRenameMap, visited map[*parser.Schema]bool) {
	if schema == nil {
		return
	}

	// Circular reference protection
	if visited[schema] {
		return
	}
	visited[schema] = true
	defer delete(visited, schema)

	// Rewrite direct $ref
	if schema.Ref != "" {
		if newRef, ok := lookupRenamedRef(schema.Ref, renames); ok {
			schema.Ref = newRef
		}
	}

	// Properties
	for _, propSchema := range schema.Properties {
		rewriteSchemaRefsRecursive(propSchema, renames, visited)
	}

	// Schema-or-bool fields
	for _, field := range []any{
		schema.AdditionalProperties,
		schema.Items,
		schema.AdditionalItems,
		schema.UnevaluatedProperties,
		schema.UnevaluatedItems,
	} {
		for _, s := range schemautil.SchemaOrBoolSchemas(field) {
			rewriteSchemaRefsRecursive(s, renames, visited)
		}
	}

	// Schema composition
	for _, s := range schema.AllOf {
		rewriteSchemaRefsRecursive(s, renames, visited)
	}
	for _, s := range schema.AnyOf {
		rewriteSchemaRefsRecursive(s, renames, visited)
	}
	for _, s := range schema.OneOf {
		rewriteSchemaRefsRecursive(s, renames, visited)
	}
	if schema.Not != nil {
		rewriteSchemaRefsRecursive(schema.Not, renames, visited)
	}

	// OAS 3.1+ / JSON Schema Draft 2020-12 fields
	for _, s := range schema.PrefixItems {
		rewriteSchemaRefsRecursive(s, renames, visited)
	}
	if schema.Contains != nil {
		rewriteSchemaRefsRecursive(schema.Contains, renames, visited)
	}
	if schema.PropertyNames != nil {
		rewriteSchemaRefsRecursive(schema.PropertyNames, renames, visited)
	}
	for _, depSchema := range schema.DependentSchemas {
		rewriteSchemaRefsRecursive(depSchema, renames, visited)
	}

	// Conditional schemas (OAS 3.1+)
	if schema.If != nil {
		rewriteSchemaRefsRecursive(schema.If, renames, visited)
	}
	if schema.Then != nil {
		rewriteSchemaRefsRecursive(schema.Then, renames, visited)
	}
	if schema.Else != nil {
		rewriteSchemaRefsRecursive(schema.Else, renames, visited)
	}

	// $defs (OAS 3.1+)
	for _, defSchema := range schema.Defs {
		rewriteSchemaRefsRecursive(defSchema, renames, visited)
	}

	// JSON Schema 2020-12 content keywords
	if schema.ContentSchema != nil {
		rewriteSchemaRefsRecursive(schema.ContentSchema, renames, visited)
	}

	// Pattern properties
	for _, propSchema := range schema.PatternProperties {
		rewriteSchemaRefsRecursive(propSchema, renames, visited)
	}

	// Discriminator mapping values
	if schema.Discriminator != nil {
		for key, ref := range schema.Discriminator.Mapping {
			if newValue, ok := lookupRenamedMappingValue(ref, renames); ok {
				schema.Discriminator.Mapping[key] = newValue
			}
		}
		// defaultMapping (OAS 3.2+) names a schema exactly as a mapping value
		// does, in either spelling, so it goes through the same lookup. Rewriting
		// mapping without it leaves the fallback target dangling after a rename.
		// An empty one is absent, and not the name of a schema called "".
		if schema.Discriminator.DefaultMapping != "" {
			if newValue, ok := lookupRenamedMappingValue(schema.Discriminator.DefaultMapping, renames); ok {
				schema.Discriminator.DefaultMapping = newValue
			}
		}
	}
}

// lookupRenamedMappingValue resolves one discriminator mapping value against the
// rename map, in the spelling the document used it: a full $ref stays a $ref, a
// bare schema name stays a bare name.
//
// A mapping may name its target either way — "#/components/schemas/Dog" or just
// "Dog" — so a bare name is completed into a ref before lookup rather than
// compared against the map's keys directly. That routes it through the
// exact-then-decoded match of [lookupSchemaRef], so a bare name carrying an
// encoding resolves too, and an exact spelling still wins over a decoded one.
// A bare name is one name as it is spelled: its "~1" is no escape, as it is in
// a $ref.
// Comparing against extracted key names instead would have to iterate the map,
// and no iteration order can honor that precedence.
//
// Both prefixes are tried because a rename map is built for one OAS version, so
// the other simply matches nothing.
//
// The answer is remembered, as [lookupRenamedRef] remembers its own.
func lookupRenamedMappingValue(ref string, renames refRenameMap) (newValue string, ok bool) {
	newValue, known := renames.mappings[ref]
	if !known {
		newValue = renamedMappingValue(ref, renames)
		renames.mappings[ref] = newValue
	}
	return newValue, newValue != ""
}

// renamedMappingValue works out what replaces a discriminator mapping value, or
// "" where the value stands.
func renamedMappingValue(ref string, renames refRenameMap) string {
	if newRef, ok := lookupRenamedRef(ref, renames); ok {
		return newRef
	}

	for _, prefix := range [2]string{pathutil.RefPrefixSchemas, pathutil.RefPrefixDefinitions} {
		// A bare name is one name whatever it holds, so it is never read as a
		// pointer into a schema.
		if newRef, _ := lookupSchemaRef(prefix+ref, renames); newRef != "" {
			// Values are escaped for a pointer, so the escaping is reversed
			// before the name goes back as a bare value.
			return pathutil.UnescapeRefToken(extractSchemaNameFromRefPath(newRef))
		}
	}

	return ""
}

// extractSchemaNameFromRefPath extracts the schema name from a $ref path.
// Returns empty string if not a schema reference.
func extractSchemaNameFromRefPath(ref string) string {
	_, name, _ := splitSchemaRef(ref)
	return name
}
