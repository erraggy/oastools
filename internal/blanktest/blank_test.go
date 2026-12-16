package blanktest_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime/debug"
	"strings"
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

// input is one way a document holding blank entries reaches a package: built
// in Go, or parsed from what that document writes.
type input struct {
	name   string
	result func(t *testing.T) parser.ParseResult
}

// inputs returns the OAS 3.2 and OAS 2.0 documents, each built in Go and
// parsed from YAML. Each call of result returns a fresh document, since some
// entry points change the one they are given: a parsed document is parsed once
// and copied for each call, the copy being the one under test.
func inputs() []input {
	built := func(doc func() any, version string, oas parser.OASVersion) func(*testing.T) parser.ParseResult {
		return func(*testing.T) parser.ParseResult {
			return parser.ParseResult{Document: doc(), Version: version, OASVersion: oas, SourcePath: "blank.yaml", SourceFormat: parser.SourceFormatYAML}
		}
	}
	parsed := func(doc func() any) func(*testing.T) parser.ParseResult {
		var base *parser.ParseResult
		return func(t *testing.T) parser.ParseResult {
			if base == nil {
				data, err := yaml.Marshal(doc())
				require.NoError(t, err)
				base, err = parser.ParseWithOptions(parser.WithBytes(data))
				require.NoError(t, err)
				require.Empty(t, base.Errors)
			}
			return *base.Copy()
		}
	}
	oas3 := func() any { return blanktest.OAS3() }
	oas2 := func() any { return blanktest.OAS2() }
	return []input{
		{"OAS 3.2 built", built(oas3, "3.2.0", parser.OASVersion320)},
		{"OAS 3.2 parsed", parsed(oas3)},
		{"OAS 2.0 built", built(oas2, "2.0", parser.OASVersion20)},
		{"OAS 2.0 parsed", parsed(oas2)},
	}
}

// plain returns a small document of the same version as result, holding no
// blank entry.
func plain(t *testing.T, result parser.ParseResult) parser.ParseResult {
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
	if result.OASVersion == parser.OASVersion20 {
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

func allFixes() []fixer.FixType {
	return []fixer.FixType{
		fixer.FixTypeMissingPathParameter,
		fixer.FixTypePathParameterNotRequired,
		fixer.FixTypePrunedEmptyPath,
		fixer.FixTypePrunedUnusedSchema,
		fixer.FixTypeRenamedGenericSchema,
		fixer.FixTypeEnumCSVExpanded,
		fixer.FixTypeDuplicateOperationId,
		fixer.FixTypeStubMissingRef,
	}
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

// TestBlankEntriesReachEveryEntryPoint runs every public entry point of every
// package over documents holding a blank entry in each map of pointers. None
// may panic: a blank entry is a key written with no value, and a package meets
// it as a nil value.
func TestBlankEntriesReachEveryEntryPoint(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every entry point over documents of several megabytes")
	}
	for _, in := range inputs() {
		t.Run(in.name, func(t *testing.T) {
			t.Parallel()
			t.Run("validate", func(t *testing.T) {
				for _, strict := range []bool{false, true} {
					v := validator.New()
					v.StrictMode = strict
					notPanics(t, "ValidateParsed", func() { _, _ = v.ValidateParsed(in.result(t)) })
				}
			})
			t.Run("fix", func(t *testing.T) {
				for _, dryRun := range []bool{false, true} {
					f := fixer.New()
					f.EnabledFixes = allFixes()
					f.InferTypes = true
					f.DryRun = dryRun
					notPanics(t, "FixParsed", func() { _, _ = f.FixParsed(in.result(t)) })
				}
			})
			t.Run("convert", func(t *testing.T) {
				for _, target := range []string{"2.0", "3.0.3", "3.1.0", "3.2.0"} {
					notPanics(t, "ConvertParsed to "+target, func() {
						result, err := converter.New().ConvertParsed(in.result(t), target)
						if err == nil {
							_, _ = yaml.Marshal(result.Document)
							_, _ = json.Marshal(result.Document)
						}
					})
				}
			})
			t.Run("join", func(t *testing.T) {
				for _, strategy := range strategies {
					cfg := joiner.DefaultConfig()
					cfg.DefaultStrategy = strategy
					cfg.MergeArrays = true
					cfg.DeduplicateTags = true
					cfg.CollisionReport = true
					// Semantic deduplication compares every pair of schemas, so it
					// runs once per strategy, over the document joined with itself.
					semantic := cfg
					semantic.SemanticDeduplication = true
					runs := []struct {
						name string
						cfg  joiner.JoinerConfig
						docs []parser.ParseResult
					}{
						{"itself", semantic, []parser.ParseResult{in.result(t), in.result(t)}},
						{"blank first", cfg, []parser.ParseResult{in.result(t), plain(t, in.result(t))}},
						{"blank second", cfg, []parser.ParseResult{plain(t, in.result(t)), in.result(t)}},
					}
					for _, run := range runs {
						run.docs[0].SourcePath, run.docs[1].SourcePath = "first.yaml", "second.yaml"
						notPanics(t, fmt.Sprintf("JoinParsed %s %s", strategy, run.name), func() {
							result, err := joiner.New(run.cfg).JoinParsed(run.docs)
							if err == nil {
								_, _ = yaml.Marshal(result.Document)
							}
						})
					}
				}
			})
			t.Run("overlay", func(t *testing.T) {
				o, err := overlay.ParseOverlay([]byte(`overlay: 1.0.0
info:
  title: o
  version: "1"
actions:
  - target: $.info
    update:
      description: d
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
				notPanics(t, "ApplyParsed", func() {
					spec := in.result(t)
					result, err := overlay.NewApplier().ApplyParsed(&spec, o)
					if err == nil {
						_, _ = overlay.ReparseDocument(&spec, result.Document)
					}
				})
			})
			t.Run("diff", func(t *testing.T) {
				for _, mode := range []differ.DiffMode{differ.ModeSimple, differ.ModeBreaking} {
					d := differ.New()
					d.Mode = mode
					d.IncludeInfo = true
					notPanics(t, "DiffParsed blank to plain", func() { _, _ = d.DiffParsed(in.result(t), plain(t, in.result(t))) })
					notPanics(t, "DiffParsed plain to blank", func() { _, _ = d.DiffParsed(plain(t, in.result(t)), in.result(t)) })
					notPanics(t, "DiffParsed blank to blank", func() { _, _ = d.DiffParsed(in.result(t), in.result(t)) })
				}
			})
			t.Run("generate", func(t *testing.T) {
				for _, router := range []string{"", "stdlib", "chi"} {
					g := generator.New()
					g.PackageName = "api"
					g.GenerateClient = true
					g.GenerateServer = true
					g.GenerateTypes = true
					g.IncludeValidation = true
					g.GenerateSecurity = true
					g.GenerateOAuth2Flows = true
					g.GenerateCredentialMgmt = true
					g.GenerateSecurityEnforce = true
					g.GenerateOIDCDiscovery = true
					g.GenerateReadme = true
					g.ServerRouter = router
					g.ServerMiddleware = true
					g.ServerBinder = true
					g.ServerResponses = true
					g.ServerStubs = true
					g.ServerEmbedSpec = true
					g.SplitByTag = true
					notPanics(t, "GenerateParsed router="+router, func() { _, _ = g.GenerateParsed(in.result(t)) })
				}
			})
			t.Run("walk", func(t *testing.T) {
				notPanics(t, "Walk", func() {
					spec := in.result(t)
					_ = walker.Walk(&spec, walkEverything()...)
				})
			})
			t.Run("httpvalidator", func(t *testing.T) {
				notPanics(t, "httpvalidator", func() {
					spec := in.result(t)
					v, err := httpvalidator.New(&spec)
					if err != nil {
						return
					}
					for _, target := range []string{"/filled?q=1", "/blank", "/plain"} {
						for _, method := range []string{http.MethodGet, http.MethodPost, "filledAdditionalOperations"} {
							req := httptest.NewRequest(method, target, strings.NewReader(`{"filledProperties":{}}`))
							req.Header.Set("Content-Type", "application/json")
							_, _ = v.ValidateRequest(req)
							_, _ = v.ValidateResponseData(req, http.StatusOK, http.Header{"Content-Type": {"application/json"}}, []byte(`{}`))
							_, _ = v.ValidateResponseData(req, http.StatusNoContent, http.Header{}, nil)
						}
					}
				})
			})
			t.Run("builder", func(t *testing.T) {
				notPanics(t, "builder", func() {
					var b *builder.Builder
					switch doc := in.result(t).Document.(type) {
					case *parser.OAS3Document:
						b = builder.FromDocument(doc)
					case *parser.OAS2Document:
						b = builder.FromOAS2Document(doc)
					}
					_, _ = b.BuildResult()
					_, _ = b.MarshalYAML()
					_, _ = b.MarshalJSON()
				})
			})
			t.Run("marshal", func(t *testing.T) {
				notPanics(t, "marshal", func() {
					doc := in.result(t).Document
					_, err := yaml.Marshal(doc)
					assert.NoError(t, err)
					_, err = json.Marshal(doc)
					assert.NoError(t, err)
				})
			})
		})
	}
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
