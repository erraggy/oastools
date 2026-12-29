package joiner

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/overlay"
)

// sourceNameScenario is one join run by TestUnnamedDocumentsAreNamedByPosition.
type sourceNameScenario struct {
	name  string
	specs []string
	opts  []Option
	// prefix, when set, is the namespace prefix of every document, keyed by
	// whatever source path it was given.
	prefix string
	// want names categories the scenario has to produce, so it cannot pass
	// without reaching what it is there for.
	want []WarningCategory
	// wantErr says the join fails.
	wantErr bool
}

// reported is what a warning says about where it comes from.
type reported struct {
	Category   WarningCategory
	Path       string
	Message    string
	SourceFile string
	Context    map[string]any
}

// run joins the scenario's documents, each given the source path in paths.
// WarnGenericSourceName is left out: it reads the source path as given, and
// is what names an empty one generic.
func (s sourceNameScenario) run(t *testing.T, paths []string) ([]reported, error) {
	t.Helper()
	docs := parseDocs(t, s.specs...)
	opts := []Option{}
	for i := range docs {
		docs[i].SourcePath = paths[i]
		if s.prefix != "" {
			opts = append(opts, WithNamespacePrefix(paths[i], s.prefix))
		}
	}
	opts = append(append(opts, WithParsed(docs...)), s.opts...)
	result, err := JoinWithOptions(opts...)
	if err != nil {
		return nil, err
	}
	var got []reported
	for _, w := range result.StructuredWarnings {
		if w.Category == WarnGenericSourceName {
			continue
		}
		got = append(got, reported{w.Category, w.Path, w.Message, w.SourceFile, w.Context})
	}
	return got, nil
}

// A document given no source path is named by its position, counted from 0,
// in every warning and error: a join of documents with no source path reports
// exactly what the same join reports when each is given "document 0",
// "document 1" and on as its path. What reads the source path as given (the
// rename template's {{.Source}}, the namespace prefix map, a collision
// handler's LeftSource and RightSource, the collision report and the error of
// a failing collision strategy) is not configured here.
func TestUnnamedDocumentsAreNamedByPosition(t *testing.T) {
	missing := &overlay.Overlay{
		Version: "1.0.0",
		Info:    overlay.Info{Title: "o", Version: "1"},
		Actions: []overlay.Action{{Target: "$.nothing", Update: map[string]any{"x-a": 1}}},
	}
	handler := func(resolution CollisionResolution, err error) CollisionHandler {
		return func(CollisionContext) (CollisionResolution, error) { return resolution, err }
	}
	every := []CollisionType{CollisionTypeSchema, CollisionTypePath, CollisionTypeWebhook, CollisionTypeResponse, CollisionTypeParameter}
	byIndex := WithRenameTemplate("{{.Name}}_{{.Index}}")
	// keepPetLeft settles the one schema collision the deduplicate strategy
	// cannot, and leaves the equivalent one to it.
	keepPetLeft := func(c CollisionContext) (CollisionResolution, error) {
		if c.Name == "Pet" {
			return CollisionResolution{Action: ResolutionAcceptLeft}, nil
		}
		return CollisionResolution{Action: ResolutionContinue}, nil
	}

	// oas3Collide and oas2Collide are two documents colliding in every map a
	// strategy or a collision handler decides.
	oas3Collide := []string{`openapi: 3.1.0
info: {title: A, version: "1"}
paths:
  /pets: {get: {responses: {"200": {description: a}}}}
webhooks:
  hook: {post: {responses: {"200": {description: a}}}}
components:
  schemas:
    Pet: {type: object}
    Same: {type: string}
  responses:
    Gone: {description: a}
`, `openapi: 3.1.0
info: {title: B, version: "1"}
paths:
  /pets: {get: {responses: {"200": {description: b}}}}
webhooks:
  hook: {post: {responses: {"200": {description: b}}}}
components:
  schemas:
    Pet: {type: string}
    Same: {type: string}
  responses:
    Gone: {description: b}
`}
	oas2Collide := []string{`swagger: "2.0"
info: {title: A, version: "1"}
paths:
  /pets: {get: {responses: {"200": {description: a}}}}
definitions:
  Pet: {type: object}
  Same: {type: string}
parameters:
  limit: {name: limit, in: query, type: integer}
responses:
  Gone: {description: a}
securityDefinitions:
  key: {type: apiKey, name: k, in: header}
tags:
  - name: a
`, `swagger: "2.0"
info: {title: B, version: "1"}
paths:
  /pets: {get: {responses: {"200": {description: b}}}}
definitions:
  Pet: {type: string}
  Same: {type: string}
parameters:
  limit: {name: limit, in: query, type: string}
responses:
  Gone: {description: b}
securityDefinitions:
  key: {type: apiKey, name: j, in: header}
tags:
  - name: x
  - name: b
    kind: nav
`}

	scenarios := []sourceNameScenario{
		{
			name: "OAS 3 accept-left", specs: oas3Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptLeft), WithSchemaStrategy(StrategyAcceptLeft), WithComponentStrategy(StrategyAcceptLeft)},
			want: []WarningCategory{WarnPathCollision, WarnWebhookCollision, WarnSchemaCollision},
		},
		{
			name: "OAS 3 accept-right", specs: oas3Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptRight), WithSchemaStrategy(StrategyAcceptRight), WithComponentStrategy(StrategyAcceptRight)},
			want: []WarningCategory{WarnPathCollision, WarnWebhookCollision, WarnSchemaCollision},
		},
		{
			name: "OAS 3 rename-left", specs: oas3Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptLeft), WithSchemaStrategy(StrategyRenameLeft), byIndex},
			want: []WarningCategory{WarnSchemaRenamed},
		},
		{
			name: "OAS 3 rename-right", specs: oas3Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptLeft), WithSchemaStrategy(StrategyRenameRight), byIndex},
			want: []WarningCategory{WarnSchemaRenamed},
		},
		{
			name: "OAS 3 deduplicate", specs: oas3Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptLeft), WithSchemaStrategy(StrategyDeduplicateEquivalent), WithEquivalenceMode("deep"),
				WithCollisionHandlerFor(keepPetLeft, CollisionTypeSchema)},
			want: []WarningCategory{WarnSchemaDeduplicated},
		},
		{
			name: "OAS 3 deduplicate-or-rename", specs: oas3Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptLeft), WithSchemaStrategy(StrategyDeduplicateOrRename), byIndex},
			want: []WarningCategory{WarnSchemaRenamed, WarnSchemaDeduplicated},
		},
		{
			name: "OAS 3 namespace prefix", specs: oas3Collide, prefix: "Ns",
			opts: []Option{WithAlwaysApplyPrefix(true), WithPathStrategy(StrategyAcceptLeft), WithSchemaStrategy(StrategyAcceptLeft)},
			want: []WarningCategory{WarnNamespacePrefixed},
		},
		{
			name: "OAS 3 handler keeps left", specs: oas3Collide,
			opts: []Option{WithCollisionHandlerFor(handler(CollisionResolution{Action: ResolutionAcceptLeft, Message: "left"}, nil), every...)},
			want: []WarningCategory{WarnHandlerResolution, WarnPathCollision},
		},
		{
			name: "OAS 3 handler keeps right", specs: oas3Collide,
			opts: []Option{WithCollisionHandlerFor(handler(CollisionResolution{Action: ResolutionAcceptRight, Message: "right"}, nil), every...)},
			want: []WarningCategory{WarnHandlerResolution, WarnPathCollision},
		},
		{
			name: "OAS 3 handler deduplicates", specs: oas3Collide,
			opts: []Option{WithCollisionHandlerFor(handler(CollisionResolution{Action: ResolutionDeduplicate, Message: "same"}, nil), every...)},
			want: []WarningCategory{WarnHandlerResolution, WarnPathCollision, WarnSchemaDeduplicated},
		},
		{
			name: "OAS 3 handler renames", specs: oas3Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptLeft), byIndex, WithCollisionHandlerFor(
				handler(CollisionResolution{Action: ResolutionRename, Message: "rename"}, nil), CollisionTypeSchema)},
			want: []WarningCategory{WarnHandlerResolution, WarnSchemaRenamed},
		},
		{
			name: "OAS 3 handler fails", specs: oas3Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptLeft), WithComponentStrategy(StrategyAcceptLeft),
				WithCollisionHandlerFor(handler(CollisionResolution{}, errors.New("no")), every...)},
			want: []WarningCategory{WarnHandlerError},
		},
		{
			name: "OAS 2.0 accept-left", specs: oas2Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptLeft), WithSchemaStrategy(StrategyAcceptLeft), WithComponentStrategy(StrategyAcceptLeft)},
			want: []WarningCategory{WarnPathCollision, WarnSchemaCollision, WarnFieldNotInVersion},
		},
		{
			name: "OAS 2.0 accept-right", specs: oas2Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptRight), WithSchemaStrategy(StrategyAcceptRight), WithComponentStrategy(StrategyAcceptRight)},
			want: []WarningCategory{WarnPathCollision, WarnSchemaCollision},
		},
		{
			name: "OAS 2.0 rename-left", specs: oas2Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptLeft), WithSchemaStrategy(StrategyRenameLeft), byIndex},
			want: []WarningCategory{WarnSchemaRenamed},
		},
		{
			name: "OAS 2.0 rename-right", specs: oas2Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptLeft), WithSchemaStrategy(StrategyRenameRight), byIndex},
			want: []WarningCategory{WarnSchemaRenamed},
		},
		{
			name: "OAS 2.0 deduplicate", specs: oas2Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptLeft), WithSchemaStrategy(StrategyDeduplicateEquivalent), WithEquivalenceMode("deep"),
				WithCollisionHandlerFor(keepPetLeft, CollisionTypeSchema)},
			want: []WarningCategory{WarnSchemaDeduplicated},
		},
		{
			name: "OAS 2.0 deduplicate-or-rename", specs: oas2Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptLeft), WithSchemaStrategy(StrategyDeduplicateOrRename), byIndex},
			want: []WarningCategory{WarnSchemaRenamed, WarnSchemaDeduplicated},
		},
		{
			name: "OAS 2.0 namespace prefix", specs: oas2Collide, prefix: "Ns",
			opts: []Option{WithAlwaysApplyPrefix(true), WithPathStrategy(StrategyAcceptLeft), WithSchemaStrategy(StrategyAcceptLeft)},
			want: []WarningCategory{WarnNamespacePrefixed},
		},
		{
			name: "OAS 2.0 handler messages", specs: oas2Collide,
			opts: []Option{WithCollisionHandlerFor(handler(CollisionResolution{Action: ResolutionDeduplicate, Message: "same"}, nil), every...)},
			want: []WarningCategory{WarnHandlerResolution, WarnSchemaDeduplicated},
		},
		{
			name: "OAS 2.0 handler renames", specs: oas2Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptLeft), byIndex, WithCollisionHandlerFor(
				handler(CollisionResolution{Action: ResolutionRename, Message: "rename"}, nil), CollisionTypeSchema)},
			want: []WarningCategory{WarnHandlerResolution, WarnSchemaRenamed},
		},
		{
			name: "OAS 2.0 handler fails", specs: oas2Collide,
			opts: []Option{WithPathStrategy(StrategyAcceptLeft), WithComponentStrategy(StrategyAcceptLeft),
				WithCollisionHandlerFor(handler(CollisionResolution{}, errors.New("no")), every...)},
			want: []WarningCategory{WarnHandlerError},
		},
		{
			name: "extensions kept left",
			specs: []string{`openapi: 3.0.3
info: {title: A, version: "1"}
x-a: 1
paths: {}
components:
  x-c: 1
`, `openapi: 3.0.3
info: {title: B, version: "1"}
x-a: 2
odd: 1
paths: {}
components:
  x-c: 2
  strange: 1
`},
			opts: []Option{WithExtensionStrategy(StrategyAcceptLeft)},
			want: []WarningCategory{WarnExtensionCollision, WarnUnrecognizedKeysDropped},
		},
		{
			name: "extensions overwritten",
			specs: []string{`openapi: 3.0.3
info: {title: A, version: "1"}
x-a: 1
paths: {}
components:
  x-c: 1
`, `openapi: 3.0.3
info: {title: B, version: "1"}
x-a: 2
paths: {}
components:
  x-c: 2
`, `openapi: 3.0.3
info: {title: C, version: "1"}
x-a: 3
paths: {}
components:
  x-c: 3
`},
			opts: []Option{WithExtensionStrategy(StrategyAcceptRight)},
			want: []WarningCategory{WarnExtensionCollision},
		},
		{
			name: "a later document's $self dropped",
			specs: []string{`openapi: 3.2.0
info: {title: A, version: "1"}
$self: https://a.example.com/openapi
paths: {}
`, `openapi: 3.2.0
info: {title: B, version: "1"}
$self: https://b.example.com/openapi
paths: {}
`},
			want: []WarningCategory{WarnSelfDropped},
		},
		{
			name: "relative references rebased and a shared relative $self",
			specs: []string{`openapi: 3.2.0
info: {title: A, version: "1"}
$self: https://a.example.com/openapi
paths: {}
`, `openapi: 3.2.0
info: {title: B, version: "1"}
paths:
  /b: {$ref: 'b.yaml#/item'}
`, `openapi: 3.2.0
info: {title: C, version: "1"}
$self: https://a.example.com/openapi
paths: {}
`},
			want: []WarningCategory{WarnRelativeRefsRebased},
		},
		{
			name: "a $self of a later document before OAS 3.2, dropped beside a relative reference",
			specs: []string{`openapi: 3.2.0
info: {title: A, version: "1"}
$self: https://a.example.com/openapi
paths: {}
`, `openapi: 3.1.0
info: {title: B, version: "1"}
$self: https://b.example.com/openapi
paths:
  /b: {$ref: 'b.yaml#/item'}
`},
			want: []WarningCategory{WarnSelfDropped, WarnRelativeRefsRebased, WarnVersionMismatch},
		},
		{
			name: "the kept $self written by a later document before OAS 3.2, beside a relative reference",
			specs: []string{`openapi: 3.2.0
info: {title: A, version: "1"}
$self: https://a.example.com/openapi
paths: {}
`, `openapi: 3.1.0
info: {title: B, version: "1"}
$self: https://a.example.com/openapi
paths:
  /b: {$ref: 'b.yaml#/item'}
`},
			want: []WarningCategory{WarnRelativeRefsRebased, WarnVersionMismatch},
		},
		{
			name: "a shared relative $self",
			specs: []string{`openapi: 3.2.0
info: {title: A, version: "1"}
$self: api/openapi
paths: {}
`, `openapi: 3.2.0
info: {title: B, version: "1"}
$self: api/openapi
paths:
  /b: {$ref: 'b.yaml#/item'}
`},
			want: []WarningCategory{WarnRelativeRefsRebased},
		},
		{
			name: "$self below its version",
			specs: []string{`openapi: 3.1.0
info: {title: A, version: "1"}
$self: https://a.example.com/openapi
paths: {}
`, `openapi: 3.2.0
info: {title: B, version: "1"}
$self: https://b.example.com/openapi
paths: {}
`},
			want: []WarningCategory{WarnSelfDropped, WarnFieldNotInVersion, WarnVersionMismatch},
		},
		{
			name: "OAS 3 servers folded into the path keys",
			specs: []string{`openapi: 3.0.3
info: {title: A, version: "1"}
servers:
  - url: https://api.example.com/v1
paths:
  /pets: {get: {responses: {"200": {description: a}}}}
`, `openapi: 3.2.0
info: {title: B, version: "1"}
servers:
  - url: https://api.example.com/v2
    name: prod
paths:
  /pets: {get: {responses: {"200": {description: b}}}}
`},
			want: []WarningCategory{WarnPathPrefixFolded, WarnFieldNotInVersion},
		},
		{
			name: "OAS 3 root servers of a first document with no paths",
			specs: []string{`openapi: 3.0.3
info: {title: A, version: "1"}
servers:
  - url: https://a.example.com
paths: {}
`, `openapi: 3.2.0
info: {title: B, version: "1"}
servers:
  - url: https://b.example.com
    name: prod
paths:
  /b: {get: {responses: {"200": {description: b}}}}
`},
			want: []WarningCategory{WarnMetadataOverride, WarnFieldNotInVersion},
		},
		{
			name: "OAS 3 servers per path item after a first document with no paths",
			specs: []string{`openapi: 3.0.3
info: {title: A, version: "1"}
servers:
  - url: https://a.example.com
paths: {}
`, `openapi: 3.0.3
info: {title: B, version: "1"}
servers:
  - url: https://b.example.com
paths:
  /b: {get: {responses: {"200": {description: b}}}}
`, `openapi: 3.0.3
info: {title: C, version: "1"}
servers:
  - url: https://c.example.com
paths:
  /c: {get: {responses: {"200": {description: c}}}}
`},
			want: []WarningCategory{WarnMetadataOverride, WarnServersPerPath},
		},
		{
			name: "OAS 2.0 basePath and schemes",
			specs: []string{`swagger: "2.0"
info: {title: A, version: "1"}
host: api.example.com
basePath: /v1
schemes: [https]
paths:
  /pets: {get: {responses: {"200": {description: a}}}}
`, `swagger: "2.0"
info: {title: B, version: "1"}
host: api.example.com
basePath: /v2
schemes: [http]
x-items:
  away: {get: {responses: {"200": {description: b}}}}
paths:
  /pets:
    x-servers:
      - url: https://other.example.com/z
    get: {responses: {"200": {description: b}}}
  /away: {$ref: '#/x-items/away'}
`},
			want: []WarningCategory{WarnPathPrefixFolded, WarnSchemesPerOperation, WarnPathServersDropped},
		},
		{
			name: "OAS 2.0 base of a first document with no paths",
			specs: []string{`swagger: "2.0"
info: {title: A, version: "1"}
basePath: /v0
schemes: [ws]
paths: {}
`, `swagger: "2.0"
info: {title: B, version: "1"}
basePath: /v1
paths:
  /b: {get: {responses: {"200": {description: b}}}}
`},
			want: []WarningCategory{WarnMetadataOverride},
		},
		{
			name: "OAS 2.0 root x-servers",
			specs: []string{`swagger: "2.0"
info: {title: A, version: "1"}
x-servers:
  - url: https://a.example.com
paths:
  /a: {get: {responses: {"200": {description: a}}}}
`, `swagger: "2.0"
info: {title: B, version: "1"}
x-servers:
  - url: https://b.example.com
paths:
  /b: {get: {responses: {"200": {description: b}}}}
`},
			want: []WarningCategory{WarnServersExtensionDropped},
		},
		{
			name: "overlays",
			specs: []string{`openapi: 3.0.3
info: {title: A, version: "1"}
paths: {}
`, `openapi: 3.0.3
info: {title: B, version: "1"}
paths: {}
`},
			opts: []Option{WithPreJoinOverlay(missing), WithSpecOverlay("1", missing), WithPostJoinOverlay(missing)},
			want: []WarningCategory{WarnOverlayAction},
		},
		{
			name: "dialects",
			specs: []string{`openapi: 3.1.0
info: {title: A, version: "1"}
jsonSchemaDialect: https://example.com/a
paths: {}
`, `openapi: 3.1.0
info: {title: B, version: "1"}
jsonSchemaDialect: https://example.com/b
paths: {}
components:
  schemas:
    B: {type: object}
`, `openapi: 3.1.0
info: {title: C, version: "1"}
paths: {}
components:
  schemas:
    C: {type: object}
`},
			want: []WarningCategory{WarnDialectChanged},
		},
		{
			name: "fields and references the version leaves out",
			specs: []string{`openapi: 3.0.3
info: {title: A, summary: S, version: "1"}
paths: {}
`, `openapi: 3.2.0
info: {title: B, version: "1"}
jsonSchemaDialect: https://example.com/b
tags:
  - name: t
    kind: nav
paths:
  /mirror: {$ref: '#/webhooks/hook'}
webhooks:
  hook: {post: {responses: {"200": {description: b}}}}
components:
  pathItems:
    P: {}
`},
			want: []WarningCategory{WarnFieldNotInVersion, WarnFieldBeyondVersion, WarnVersionMismatch},
		},
		{
			name: "incompatible versions",
			specs: []string{`swagger: "2.0"
info: {title: A, version: "1"}
paths: {}
`, `openapi: 3.0.3
info: {title: B, version: "1"}
paths: {}
`},
			wantErr: true,
		},
	}
	for _, s := range scenarios {
		t.Run(s.name, func(t *testing.T) {
			unnamedPaths := make([]string, len(s.specs))
			namedPaths := make([]string, len(s.specs))
			for i := range namedPaths {
				namedPaths[i] = fmt.Sprintf("document %d", i)
			}
			named, namedErr := s.run(t, namedPaths)
			unnamed, unnamedErr := s.run(t, unnamedPaths)
			if s.wantErr {
				require.Error(t, namedErr)
				require.Error(t, unnamedErr)
				assert.Equal(t, namedErr.Error(), unnamedErr.Error())
				assert.Contains(t, namedErr.Error(), "document 1")
				return
			}
			require.NoError(t, namedErr)
			require.NoError(t, unnamedErr)
			require.NotEmpty(t, s.want)
			for _, category := range s.want {
				assert.True(t, hasCategory(named, category), "no %s warning", category)
			}
			assert.Equal(t, named, unnamed)
		})
	}
}

func hasCategory(warnings []reported, category WarningCategory) bool {
	for _, w := range warnings {
		if w.Category == category {
			return true
		}
	}
	return false
}
