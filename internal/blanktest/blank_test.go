package blanktest_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/builder"
	"github.com/erraggy/oastools/converter"
	"github.com/erraggy/oastools/differ"
	"github.com/erraggy/oastools/fixer"
	"github.com/erraggy/oastools/generator"
	"github.com/erraggy/oastools/httpvalidator"
	"github.com/erraggy/oastools/internal/blanktest"
	"github.com/erraggy/oastools/joiner"
	"github.com/erraggy/oastools/overlay"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/validator"
	"github.com/erraggy/oastools/walker"
)

// input is one document holding blank entries, as a package receives it.
type input struct {
	name string
	// base is parsed or built once; each entry point is given a copy.
	base *parser.ParseResult
	// want is the count of blank entries base holds, per map field.
	want map[string]int
	// keeps reports whether an operation that is meant to keep every blank
	// entry can be checked by count: a document whose references were
	// resolved shares objects, which a copy does not.
	keeps bool
	// blanks names the entries the builder is pointed at: a path, a webhook,
	// and a schema, parameter, response and security scheme name.
	blanks blankNames
	// every runs every join strategy. A document built in Go is the parsed one
	// less the blank status codes and Reference entries no parse makes, and a
	// resolved document is the unresolved one with its references followed, so
	// each runs one strategy.
	every bool
	// layouts runs the one file layout beside the split one, which only the
	// filled documents need: the generated code is formatted, which is the
	// slow part, and the documents of references reach nothing in the one
	// file layout the filled ones do not.
	layouts bool
}

type blankNames struct {
	path, webhook, schema, parameter, response, scheme string
}

// fresh returns a copy of the input's document for one entry point.
func (in input) fresh() parser.ParseResult {
	return *in.base.Copy()
}

var fillerNames = blankNames{"/blank", "blankWebhooks", "blankSchemas", "blankParameters", "blankResponses", "blankSecuritySchemes"}

var refsNames = blankNames{"/item", "hook", "Blank", "P", "R", "S"}

// inputs builds each document once per test binary: the two filled documents,
// built in Go and parsed from their YAML, and the two documents of $refs to
// blank components, parsed with references resolved and not.
var inputs = sync.OnceValue(func() []input {
	parse := func(data []byte, resolve bool) *parser.ParseResult {
		result, err := parser.ParseWithOptions(parser.WithBytes(data), parser.WithResolveRefs(resolve))
		if err != nil {
			panic(err)
		}
		if len(result.Errors) > 0 {
			panic(fmt.Sprint(result.Errors))
		}
		return result
	}
	all := make([]input, 0, 8)
	for _, doc := range []any{blanktest.OAS3(), blanktest.OAS2()} {
		version, oas := "3.2.0", parser.OASVersion320
		if _, ok := doc.(*parser.OAS2Document); ok {
			version, oas = "2.0", parser.OASVersion20
		}
		built := &parser.ParseResult{Document: doc, Version: version, OASVersion: oas, SourcePath: "blank.yaml", SourceFormat: parser.SourceFormatYAML}
		data, err := yaml.Marshal(doc)
		if err != nil {
			panic(err)
		}
		counts := blanktest.Count(doc)
		all = append(all,
			input{"OAS " + version + " built", built, counts, true, fillerNames, false, false},
			input{"OAS " + version + " parsed", parse(data, false), blanktest.AsParsed(counts), true, fillerNames, true, true},
		)
	}
	refs3 := map[string]int{
		"Components.Schemas": 1, "Components.Responses": 1, "Components.Parameters": 1, "Components.Examples": 1,
		"Components.RequestBodies": 1, "Components.Headers": 1, "Components.SecuritySchemes": 1, "Components.Links": 1,
		"Components.Callbacks": 1, "Components.PathItems": 1, "Components.MediaTypes": 1,
	}
	refs2 := map[string]int{"OAS2Document.Definitions": 1, "OAS2Document.Parameters": 2, "OAS2Document.Responses": 1, "OAS2Document.SecurityDefinitions": 1}
	all = append(all,
		input{"refs OAS 3.2", parse([]byte(refsOAS3), false), refs3, true, refsNames, true, false},
		input{"refs OAS 3.2 resolved", parse([]byte(refsOAS3), true), nil, false, refsNames, false, false},
		input{"refs OAS 2.0", parse([]byte(refsOAS2), false), refs2, true, refsNames, true, false},
		input{"refs OAS 2.0 resolved", parse([]byte(refsOAS2), true), nil, false, refsNames, false, false},
	)
	return all
})

// plain returns a small document of the same version as in, holding no blank
// entry.
func plain(t *testing.T, in input) parser.ParseResult {
	t.Helper()
	spec := `openapi: 3.2.0
info:
  title: plain
  version: "1"
paths:
  /plain:
    get:
      responses:
        "200":
          description: ok
components:
  schemas:
    Plain:
      type: string
`
	if in.base.OASVersion == parser.OASVersion20 {
		spec = `swagger: "2.0"
info:
  title: plain
  version: "1"
paths:
  /plain:
    get:
      responses:
        "200":
          description: ok
definitions:
  Plain:
    type: string
`
	}
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
	require.NoError(t, err)
	return *parsed
}

// notPanics runs fn and fails with the stack of a panic, so the site that
// dereferenced a blank entry is named in the failure.
func notPanics(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			assert.Failf(t, "panic", "%s panicked: %v\n%s", name, r, debug.Stack())
		}
	}()
	fn()
}

// keeps checks that doc, the output of an operation meant to keep every
// blank entry, holds each the input held.
func keeps(t *testing.T, in input, what string, doc any) {
	t.Helper()
	if in.keeps {
		assert.Equal(t, in.want, blanktest.Count(doc), "%s does not keep the blank entries", what)
	}
}

// writes marshals doc as JSON and as YAML. Where reread is set it also checks a
// parse of each holds the blank entries the input held: the writers are the
// same for every document, so reading back the output of an operation that
// keeps the blank entries, whose count keeps has already checked, is done for
// a copy and for a builder's output only.
func writes(t *testing.T, in input, what string, doc any, reread bool) {
	t.Helper()
	asJSON, err := json.Marshal(doc)
	require.NoError(t, err)
	asYAML, err := yaml.Marshal(doc)
	require.NoError(t, err)
	if !reread || !in.keeps {
		return
	}
	for format, data := range map[string][]byte{"JSON": asJSON, "YAML": asYAML} {
		parsed, err := parser.ParseWithOptions(parser.WithBytes(data))
		require.NoError(t, err)
		assert.Equal(t, blanktest.AsParsed(in.want), blanktest.Count(parsed.Document), "%s written as %s does not keep the blank entries", what, format)
	}
}

var allFixes = []fixer.FixType{
	fixer.FixTypeMissingPathParameter,
	fixer.FixTypePathParameterNotRequired,
	fixer.FixTypePrunedEmptyPath,
	fixer.FixTypePrunedUnusedSchema,
	fixer.FixTypeRenamedGenericSchema,
	fixer.FixTypeEnumCSVExpanded,
	fixer.FixTypeDuplicateOperationId,
	fixer.FixTypeStubMissingRef,
	fixer.FixTypeNullableReplaced,
}

var strategies = []joiner.CollisionStrategy{
	joiner.StrategyAcceptLeft,
	joiner.StrategyAcceptRight,
	joiner.StrategyFailOnCollision,
	joiner.StrategyFailOnPaths,
	joiner.StrategyRenameLeft,
	joiner.StrategyRenameRight,
	joiner.StrategyDeduplicateEquivalent,
	joiner.StrategyDeduplicateOrRename,
}

// TestBlankEntriesReachEveryEntryPoint runs the public entry points of every
// package over documents holding blank entries. Each document is checked to
// hold the blank entries it should before anything runs, none of the entry
// points may panic, and an operation meant to keep the document as it is
// (the default fixes, a conversion within OAS 3 or within OAS 2.0, a join
// with a document holding no blank entry, an overlay that does not touch
// them, a builder made from the document, and writing any of these as JSON or
// YAML) has to keep each blank entry.
func TestBlankEntriesReachEveryEntryPoint(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every entry point over documents of more than a megabyte")
	}
	for _, in := range inputs() {
		t.Run(in.name, func(t *testing.T) {
			t.Parallel()
			if in.want != nil {
				require.Equal(t, in.want, blanktest.Count(in.base.Document), "the input does not hold the blank entries it should")
			}
			if strings.HasSuffix(in.name, "built") {
				for _, field := range blanktest.Fields(in.base.Document) {
					require.Positive(t, in.want[field], "the input holds no blank entry in %s", field)
				}
			}
			t.Run("validate", func(t *testing.T) { t.Parallel(); sweepValidate(t, in) })
			t.Run("fix", func(t *testing.T) { t.Parallel(); sweepFix(t, in) })
			t.Run("convert", func(t *testing.T) { t.Parallel(); sweepConvert(t, in) })
			t.Run("join", func(t *testing.T) { t.Parallel(); sweepJoin(t, in) })
			t.Run("overlay", func(t *testing.T) { t.Parallel(); sweepOverlay(t, in) })
			t.Run("diff", func(t *testing.T) { t.Parallel(); sweepDiff(t, in) })
			t.Run("generate", func(t *testing.T) { t.Parallel(); sweepGenerate(t, in) })
			t.Run("walk", func(t *testing.T) { t.Parallel(); sweepWalk(t, in) })
			t.Run("httpvalidator", func(t *testing.T) { t.Parallel(); sweepHTTPValidator(t, in) })
			t.Run("builder", func(t *testing.T) { t.Parallel(); sweepBuilder(t, in) })
			t.Run("marshal", func(t *testing.T) {
				t.Parallel()
				doc := in.fresh().Document
				keeps(t, in, "a copy", doc)
				writes(t, in, "a copy", doc, true)
			})
		})
	}
}

func sweepValidate(t *testing.T, in input) {
	for _, strict := range []bool{false, true} {
		v := validator.New()
		v.StrictMode = strict
		notPanics(t, "ValidateParsed", func() {
			_, err := v.ValidateParsed(in.fresh())
			require.NoError(t, err)
		})
	}
}

func sweepFix(t *testing.T, in input) {
	notPanics(t, "FixParsed with the default fixes", func() {
		result, err := fixer.New().FixParsed(in.fresh())
		require.NoError(t, err)
		keeps(t, in, "the default fixes", result.Document)
		writes(t, in, "the default fixes", result.Document, false)
	})
	for _, dryRun := range []bool{false, true} {
		f := fixer.New()
		f.EnabledFixes = allFixes
		f.InferTypes = true
		f.DryRun = dryRun
		notPanics(t, "FixParsed with every fix", func() {
			result, err := f.FixParsed(in.fresh())
			require.NoError(t, err)
			writes(t, in, "every fix", result.Document, false)
		})
	}
}

func sweepConvert(t *testing.T, in input) {
	for _, target := range []string{"2.0", "3.0.3", "3.1.0", "3.2.0"} {
		notPanics(t, "ConvertParsed to "+target, func() {
			result, err := converter.New().ConvertParsed(in.fresh(), target)
			require.NoError(t, err)
			// A conversion between OAS 2.0 and OAS 3 rebuilds the document in
			// the other version's shape, so only one within a version family
			// is held to the count, and only for the fields the target
			// version defines.
			within := (target == "2.0") == (in.base.OASVersion == parser.OASVersion20)
			if within && in.keeps {
				version := result.TargetOASVersion
				assert.Equal(t, blanktest.CountAt(in.base.Document, version), blanktest.CountAt(result.Document, version),
					"a conversion to %s does not keep the blank entries", target)
			}
			writes(t, in, "a conversion to "+target, result.Document, false)
		})
	}
}

func sweepJoin(t *testing.T, in input) {
	for _, strategy := range strategies {
		if !in.every && strategy != joiner.StrategyAcceptLeft {
			continue
		}
		cfg := joiner.DefaultConfig()
		cfg.SchemaStrategy = strategy
		cfg.EquivalenceMode = "deep"
		// The rename and deduplicate strategies apply to schemas alone.
		if !strings.HasPrefix(string(strategy), "rename") && !strings.HasPrefix(string(strategy), "deduplicate") {
			cfg.DefaultStrategy = strategy
			cfg.ComponentStrategy = strategy
		}
		// Joined with itself every path collides, so a path strategy that
		// refuses a collision would end the join before any schema is
		// compared.
		cfg.PathStrategy = joiner.StrategyAcceptLeft
		if strategy == joiner.StrategyAcceptRight {
			cfg.PathStrategy = strategy
		}
		cfg.MergeArrays = true
		cfg.DeduplicateTags = true
		cfg.CollisionReport = true
		// Semantic deduplication compares every pair of schemas, so it runs
		// over the document joined with itself, and with the two strategies
		// that decide which of two equal schemas survives.
		semantic := cfg
		semantic.SemanticDeduplication = strategy == joiner.StrategyAcceptLeft || strategy == joiner.StrategyDeduplicateOrRename
		runs := []struct {
			name string
			cfg  joiner.JoinerConfig
			docs []parser.ParseResult
			kept bool
		}{
			{"itself", semantic, []parser.ParseResult{in.fresh(), in.fresh()}, false},
			{"blank first", cfg, []parser.ParseResult{in.fresh(), plain(t, in)}, true},
			{"blank second", cfg, []parser.ParseResult{plain(t, in), in.fresh()}, true},
		}
		for _, run := range runs {
			run.docs[0].SourcePath, run.docs[1].SourcePath = "first.yaml", "second.yaml"
			name := fmt.Sprintf("JoinParsed %s %s", strategy, run.name)
			notPanics(t, name, func() {
				result, err := joiner.New(run.cfg).JoinParsed(run.docs)
				if strategy == joiner.StrategyFailOnCollision && run.name == "itself" {
					require.ErrorContains(t, err, "collision in")
					return
				}
				require.NoError(t, err)
				if run.kept {
					keeps(t, in, name, result.Document)
				}
				writes(t, in, name, result.Document, false)
			})
		}
	}
}

func sweepOverlay(t *testing.T, in input) {
	untouched, err := overlay.ParseOverlay([]byte(`overlay: 1.0.0
info:
  title: o
  version: "1"
actions:
  - target: $.info
    update:
      description: d
`))
	require.NoError(t, err)
	everywhere, err := overlay.ParseOverlay([]byte(`overlay: 1.0.0
info:
  title: o
  version: "1"
actions:
  - target: $.paths.*
    update:
      x-touched: true
  - target: $..properties
    update:
      added:
        type: string
  - target: $..blankProperties
    remove: true
`))
	require.NoError(t, err)
	for name, o := range map[string]*overlay.Overlay{"untouched": untouched, "everywhere": everywhere} {
		notPanics(t, "ApplyParsed "+name, func() {
			spec := in.fresh()
			result, err := overlay.NewApplier().ApplyParsed(&spec, o)
			require.NoError(t, err)
			reparsed, err := overlay.ReparseDocument(&spec, result.Document)
			require.NoError(t, err)
			if name == "untouched" && in.keeps {
				assert.Equal(t, blanktest.AsParsed(in.want), blanktest.Count(reparsed.Document), "an overlay that does not touch them drops blank entries")
			}
			writes(t, in, "an overlay", reparsed.Document, false)
		})
		notPanics(t, "DryRun "+name, func() {
			spec := in.fresh()
			_, err := overlay.NewApplier().DryRun(&spec, o)
			require.NoError(t, err)
		})
	}
}

func sweepDiff(t *testing.T, in input) {
	for _, mode := range []differ.DiffMode{differ.ModeSimple, differ.ModeBreaking} {
		d := differ.New()
		d.Mode = mode
		d.IncludeInfo = true
		pairs := map[string][2]parser.ParseResult{
			"blank to plain": {in.fresh(), plain(t, in)},
			"plain to blank": {plain(t, in), in.fresh()},
			"blank to blank": {in.fresh(), in.fresh()},
		}
		for name, pair := range pairs {
			notPanics(t, "DiffParsed "+name, func() {
				result, err := d.DiffParsed(pair[0], pair[1])
				require.NoError(t, err)
				if mode != differ.ModeBreaking {
					return
				}
				// The json and yaml output formats write the result whole; the
				// text format reads only its counts and changes. The two
				// modes write alike, so one is written.
				_, err = json.Marshal(result)
				require.NoError(t, err)
				_, err = yaml.Marshal(result)
				require.NoError(t, err)
			})
		}
	}
}

func sweepGenerate(t *testing.T, in input) {
	// The limits of 1 make the generator split its output, which is where it
	// collects the types each operation uses from every media type. How the
	// split groups operations (by tag, by path prefix or alphabetically)
	// reads tags and path keys only, and is not varied here. Each layout
	// takes one of the two routers.
	layouts := map[string][]generator.Option{
		"one file": {generator.WithServerRouter("stdlib")},
		"split": {
			generator.WithServerRouter("chi"),
			generator.WithMaxOperationsPerFile(1), generator.WithMaxTypesPerFile(1), generator.WithMaxLinesPerFile(1),
		},
	}
	{
		for layout, opts := range layouts {
			if !in.layouts && layout != "split" {
				continue
			}
			notPanics(t, "generate "+layout, func() {
				all := append([]generator.Option{
					generator.WithParsed(in.fresh()), generator.WithPackageName("api"),
					generator.WithClient(true), generator.WithServer(true), generator.WithTypes(true),
					generator.WithServerAll(),
					generator.WithValidation(true), generator.WithSecurity(true), generator.WithReadme(true),
					generator.WithSecurityEnforce(true), generator.WithOIDCDiscovery(true), generator.WithCredentialMgmt(true),
				}, opts...)
				_, err := generator.GenerateWithOptions(all...)
				require.NoError(t, err)
			})
		}
	}
}

func sweepWalk(t *testing.T, in input) {
	notPanics(t, "Walk", func() {
		spec := in.fresh()
		require.NoError(t, walker.Walk(&spec, walkEverything()...))
	})
}

func sweepHTTPValidator(t *testing.T, in input) {
	notPanics(t, "httpvalidator", func() {
		spec := in.fresh()
		v, err := httpvalidator.New(&spec)
		require.NoError(t, err)
		for _, target := range []string{"/filled?q=1", "/blank", "/ops", "/item", "/plain"} {
			for _, method := range []string{http.MethodGet, http.MethodPost, "filledAdditionalOperations"} {
				req := httptest.NewRequest(method, target, strings.NewReader(`{"filledProperties":{}}`))
				req.Header.Set("Content-Type", "application/json")
				_, err := v.ValidateRequest(req)
				require.NoError(t, err)
				_, err = v.ValidateResponseData(req, http.StatusOK, http.Header{"Content-Type": {"application/json"}}, []byte(`{}`))
				require.NoError(t, err)
				_, err = v.ValidateResponseData(req, http.StatusCreated, http.Header{"Content-Type": {"application/json"}}, []byte(`{}`))
				require.NoError(t, err)
				_, err = v.ValidateResponseData(req, http.StatusNoContent, http.Header{}, nil)
				require.NoError(t, err)
			}
		}
	})
}

// Owner is a type the builder registers under a schema name written blank.
type Owner struct {
	Name string `json:"name"`
}

// fromDocument makes a builder from in's document, owning it or copying it.
func fromDocument(in input, owned bool) *builder.Builder {
	opts := []builder.BuilderOption{builder.WithOwnedDocument(owned), builder.WithSemanticDeduplication(true)}
	switch doc := in.fresh().Document.(type) {
	case *parser.OAS3Document:
		return builder.FromDocument(doc, opts...)
	case *parser.OAS2Document:
		return builder.FromOAS2Document(doc, opts...)
	}
	return nil
}

// build builds b's document in its version.
func build(t *testing.T, b *builder.Builder, in input) (any, error) {
	t.Helper()
	if in.base.OASVersion == parser.OASVersion20 {
		return b.BuildOAS2()
	}
	return b.BuildOAS3()
}

func sweepBuilder(t *testing.T, in input) {
	for _, owned := range []bool{false, true} {
		mode := map[bool]string{false: "copy", true: "owned"}[owned]
		notPanics(t, "builder "+mode+" untouched", func() {
			doc, err := build(t, fromDocument(in, owned), in)
			require.NoError(t, err)
			keeps(t, in, "a builder made from the document", doc)
			writes(t, in, "a builder made from the document", doc, true)
		})
		notPanics(t, "builder "+mode+" every method", func() {
			exerciseBuilder(t, fromDocument(in, owned), in)
		})
		notPanics(t, "server builder "+mode, func() {
			exerciseServerBuilder(t, fromDocument(in, owned), in)
		})
	}
}

// exerciseBuilder calls every exported Builder method, each aimed at an entry
// the document wrote blank.
func exerciseBuilder(t *testing.T, b *builder.Builder, in input) {
	n := in.blanks
	b.SetInfo(&parser.Info{Title: "t", Version: "1"}).
		SetTitle("t").SetVersion("2").SetDescription("d").SetTermsOfService("https://example.com/tos").
		SetContact(&parser.Contact{Name: "c"}).SetLicense(&parser.License{Name: "l"}).
		SetExternalDocs(&parser.ExternalDocs{URL: "https://example.com"}).
		AddServer("https://example.com").AddTag("blank")
	b.RegisterType(Owner{})
	b.RegisterTypeAs(n.schema, Owner{})
	b.AddParameter(n.parameter, "query", "q", "")
	b.AddResponse(n.response, "gone", Owner{})
	b.AddSecurityScheme(n.scheme, &parser.SecurityScheme{Type: "apiKey", Name: "k", In: "header"})
	b.AddAPIKeySecurityScheme("blankKey", "query", "k", "")
	b.AddHTTPSecurityScheme("blankHTTP", "bearer", "JWT", "")
	b.AddOAuth2SecurityScheme("blankOAuth", &parser.OAuthFlows{ClientCredentials: &parser.OAuthFlow{TokenURL: "https://example.com/token", Scopes: map[string]string{}}}, "")
	b.AddOpenIDConnectSecurityScheme("blankOIDC", "https://example.com/.well-known/openid-configuration", "")
	b.SetSecurity(parser.SecurityRequirement{n.scheme: {}})
	_ = b.SchemaRef(n.schema)
	_ = b.ParameterRef(n.parameter)
	_ = b.ResponseRef(n.response)
	b.AddOperation(http.MethodPost, n.path,
		builder.WithOperationID("addBlank"),
		builder.WithParameterRef(b.ParameterRef(n.parameter)),
		builder.WithRequestBody("application/json", Owner{}),
		builder.WithResponse(http.StatusOK, Owner{}),
		builder.WithResponseRef(http.StatusNotFound, b.ResponseRef(n.response)))
	if in.base.OASVersion != parser.OASVersion20 {
		b.AddWebhook(n.webhook, http.MethodPost, builder.WithOperationID("onBlank"), builder.WithResponse(http.StatusOK, Owner{}))
	}
	b.DeduplicateSchemas()
	_, err := build(t, b, in)
	require.NoError(t, err)
	_, err = b.BuildResult()
	require.NoError(t, err)
	_, err = b.MarshalYAML()
	require.NoError(t, err)
	_, err = b.MarshalJSON()
	require.NoError(t, err)
	require.NoError(t, b.WriteFile(filepath.Join(t.TempDir(), "out.yaml")))
}

// exerciseServerBuilder calls every exported ServerBuilder method and serves a
// request to each path, the blank one included.
func exerciseServerBuilder(t *testing.T, b *builder.Builder, in input) {
	s := builder.FromBuilder(b).
		SetTitle("t").SetVersion("1").SetDescription("d").AddServer("https://example.com").AddTag("blank").
		AddSecurityScheme("blankServer", &parser.SecurityScheme{Type: "apiKey", Name: "k", In: "header"}).
		SetSecurity(parser.SecurityRequirement{}).
		AddOperation(http.MethodGet, "/served", builder.WithOperationID("served"), builder.WithResponse(http.StatusOK, Owner{})).
		Handle(http.MethodGet, "/served", func(context.Context, *builder.Request) builder.Response {
			return builder.JSON(http.StatusOK, Owner{})
		}).
		HandleFunc(http.MethodPost, in.blanks.path, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }).
		Use(func(next http.Handler) http.Handler { return next })
	result, err := s.BuildServer()
	require.NoError(t, err)
	for _, path := range []string{"/served", in.blanks.path, "/filled", "/ops"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			result.Handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, path, nil))
		}
	}
	_ = s.MustBuildServer()
}

// walkEverything registers a handler for every node type, so the walker
// descends everywhere.
func walkEverything() []walker.Option {
	return []walker.Option{
		walker.WithDocumentHandler(func(*walker.WalkContext, any) walker.Action { return walker.Continue }),
		walker.WithInfoHandler(func(*walker.WalkContext, *parser.Info) walker.Action { return walker.Continue }),
		walker.WithServerHandler(func(*walker.WalkContext, *parser.Server) walker.Action { return walker.Continue }),
		walker.WithTagHandler(func(*walker.WalkContext, *parser.Tag) walker.Action { return walker.Continue }),
		walker.WithPathHandler(func(*walker.WalkContext, *parser.PathItem) walker.Action { return walker.Continue }),
		walker.WithPathItemHandler(func(*walker.WalkContext, *parser.PathItem) walker.Action { return walker.Continue }),
		walker.WithOperationHandler(func(*walker.WalkContext, *parser.Operation) walker.Action { return walker.Continue }),
		walker.WithParameterHandler(func(*walker.WalkContext, *parser.Parameter) walker.Action { return walker.Continue }),
		walker.WithRequestBodyHandler(func(*walker.WalkContext, *parser.RequestBody) walker.Action { return walker.Continue }),
		walker.WithResponseHandler(func(*walker.WalkContext, *parser.Response) walker.Action { return walker.Continue }),
		walker.WithSchemaHandler(func(*walker.WalkContext, *parser.Schema) walker.Action { return walker.Continue }),
		walker.WithSecuritySchemeHandler(func(*walker.WalkContext, *parser.SecurityScheme) walker.Action { return walker.Continue }),
		walker.WithHeaderHandler(func(*walker.WalkContext, *parser.Header) walker.Action { return walker.Continue }),
		walker.WithMediaTypeHandler(func(*walker.WalkContext, *parser.MediaType) walker.Action { return walker.Continue }),
		walker.WithLinkHandler(func(*walker.WalkContext, *parser.Link) walker.Action { return walker.Continue }),
		walker.WithCallbackHandler(func(*walker.WalkContext, parser.Callback) walker.Action { return walker.Continue }),
		walker.WithExampleHandler(func(*walker.WalkContext, *parser.Example) walker.Action { return walker.Continue }),
		walker.WithExternalDocsHandler(func(*walker.WalkContext, *parser.ExternalDocs) walker.Action { return walker.Continue }),
		walker.WithSchemaSkippedHandler(func(*walker.WalkContext, string, *parser.Schema) {}),
		walker.WithSchemaPostHandler(func(*walker.WalkContext, *parser.Schema) {}),
		walker.WithOperationPostHandler(func(*walker.WalkContext, *parser.Operation) {}),
		walker.WithPathItemPostHandler(func(*walker.WalkContext, *parser.PathItem) {}),
		walker.WithResponsePostHandler(func(*walker.WalkContext, *parser.Response) {}),
		walker.WithRequestBodyPostHandler(func(*walker.WalkContext, *parser.RequestBody) {}),
		walker.WithCallbackPostHandler(func(*walker.WalkContext, parser.Callback) {}),
		walker.WithRefTracking(),
		walker.WithRefHandler(func(*walker.WalkContext, *walker.RefInfo) walker.Action { return walker.Continue }),
		walker.WithParentTracking(),
		walker.WithMapRefTracking(),
	}
}

// TestCountAtLeavesOutWhatTheVersionLacks checks that CountAt leaves out the
// fields a version does not define, and what they lead to, and counts the rest.
func TestCountAtLeavesOutWhatTheVersionLacks(t *testing.T) {
	doc := blanktest.OAS3()
	all := blanktest.Count(doc)
	at30 := blanktest.CountAt(doc, parser.OASVersion303)
	at31 := blanktest.CountAt(doc, parser.OASVersion310)
	at32 := blanktest.CountAt(doc, parser.OASVersion320)
	for _, field := range []string{"OAS3Document.Webhooks", "Components.PathItems", "Schema.Defs"} {
		assert.Positive(t, all[field], field)
		assert.Zero(t, at30[field], field)
		assert.Positive(t, at31[field], field)
	}
	for _, field := range []string{"Components.MediaTypes", "PathItem.AdditionalOperations", "Encoding.Encoding"} {
		assert.Positive(t, all[field], field)
		assert.Zero(t, at31[field], field)
		assert.Positive(t, at32[field], field)
	}
	for _, field := range []string{"OAS3Document.Paths", "Components.Schemas", "Schema.Properties", "Encoding.Headers"} {
		assert.Positive(t, at30[field], field)
	}
	// Each version leaves out the schemas under the keywords it lacks, and
	// 3.2 still leaves out those under additionalItems.
	assert.Less(t, at30["Schema.Properties"], at31["Schema.Properties"])
	assert.Less(t, at31["Schema.Properties"], at32["Schema.Properties"])
	assert.Less(t, at32["Schema.Properties"], all["Schema.Properties"])
}
