package joiner

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// blankOAS3 writes an entry with no value in every map an OAS 3.2 document
// has: each components section, paths, webhooks, a callback, an expression
// of a callback, and responses.
const blankOAS3 = `openapi: 3.2.0
info:
  title: Blank
  version: "1"
paths:
  /blank:
  /pets:
    get:
      callbacks:
        BlankCallback:
        done:
          '{$request.body#/url}':
      responses:
        "200":
        "204":
          description: done
          headers:
            X-Blank:
          content:
            application/json:
          links:
            BlankLink:
webhooks:
  blank:
components:
  schemas:
    Blank:
  responses:
    Blank:
  parameters:
    Blank:
  examples:
    Blank:
  requestBodies:
    Blank:
  headers:
    Blank:
  securitySchemes:
    Blank:
  links:
    Blank:
  callbacks:
    Blank:
  pathItems:
    Blank:
  mediaTypes:
    Blank:
`

// plainOAS3 is a document with an entry in each section that blankOAS3 leaves
// blank, under other names.
const plainOAS3 = `openapi: 3.2.0
info:
  title: Plain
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
      type: object
`

// blankOAS2 writes an entry with no value in every map an OAS 2.0 document
// has.
const blankOAS2 = `swagger: "2.0"
info:
  title: Blank
  version: "1"
paths:
  /blank:
  /pets:
    get:
      responses:
        "200":
definitions:
  Blank:
parameters:
  Blank:
responses:
  Blank:
securityDefinitions:
  Blank:
`

const plainOAS2 = `swagger: "2.0"
info:
  title: Plain
  version: "1"
paths:
  /plain:
    get:
      responses:
        "200":
          description: ok
definitions:
  Plain:
    type: object
`

// A join handles an entry written with no value in every map, under every
// strategy and with semantic deduplication: it does not panic, and the key is
// written back.
func TestJoinKeepsBlankEntries(t *testing.T) {
	strategies := []CollisionStrategy{
		StrategyAcceptLeft, StrategyAcceptRight, StrategyFailOnCollision, StrategyFailOnPaths,
		StrategyRenameLeft, StrategyRenameRight, StrategyDeduplicateEquivalent, StrategyDeduplicateOrRename,
	}
	for _, version := range []struct {
		name         string
		blank, plain string
		keys         [][]string
	}{
		{"OAS 3.2", blankOAS3, plainOAS3, [][]string{
			{"paths", "/blank"}, {"webhooks", "blank"},
			{"paths", "/pets", "get", "callbacks", "BlankCallback"},
			{"paths", "/pets", "get", "callbacks", "done", "{$request.body#/url}"},
			{"paths", "/pets", "get", "responses", "200"},
			{"paths", "/pets", "get", "responses", "204", "headers", "X-Blank"},
			{"paths", "/pets", "get", "responses", "204", "content", "application/json"},
			{"paths", "/pets", "get", "responses", "204", "links", "BlankLink"},
			{"components", "schemas", "Blank"}, {"components", "responses", "Blank"},
			{"components", "parameters", "Blank"}, {"components", "examples", "Blank"},
			{"components", "requestBodies", "Blank"}, {"components", "headers", "Blank"},
			{"components", "securitySchemes", "Blank"}, {"components", "links", "Blank"},
			{"components", "callbacks", "Blank"}, {"components", "pathItems", "Blank"},
			{"components", "mediaTypes", "Blank"},
		}},
		{"OAS 2.0", blankOAS2, plainOAS2, [][]string{
			{"paths", "/blank"}, {"paths", "/pets", "get", "responses", "200"},
			{"definitions", "Blank"}, {"parameters", "Blank"}, {"responses", "Blank"},
			{"securityDefinitions", "Blank"},
		}},
	} {
		for _, other := range []string{"itself", "a plain document"} {
			for _, strategy := range strategies {
				for _, semantic := range []bool{false, true} {
					name := fmt.Sprintf("%s with %s, %s, semantic %v", version.name, other, strategy, semantic)
					t.Run(name, func(t *testing.T) {
						second := version.plain
						if other == "itself" {
							second = version.blank
						}
						docs := parseDocs(t, version.blank, second)
						// Renaming and deduplicating apply to schemas only.
						others := strategy
						if !slices.Contains(pathStrategies, strategy) {
							others = StrategyAcceptLeft
						}
						result, err := JoinWithOptions(WithParsed(docs...),
							WithPathStrategy(others), WithSchemaStrategy(strategy), WithComponentStrategy(others),
							WithEquivalenceMode("deep"), WithSemanticDeduplication(semantic))
						if err != nil {
							// Only a fail strategy refuses, and only a collision.
							require.Contains(t, []CollisionStrategy{StrategyFailOnCollision, StrategyFailOnPaths}, strategy, err.Error())
							require.Equal(t, "itself", other, err.Error())
							return
						}
						out, err := yaml.Marshal(result.Document)
						require.NoError(t, err)
						var written map[string]any
						require.NoError(t, yaml.Unmarshal(out, &written))
						for _, key := range version.keys {
							assert.True(t, holdsKey(written, key), "%v is not written:\n%s", key, out)
						}
					})
				}
			}
		}
	}
}

// pathStrategies are the strategies a path, and a component other than a
// schema, takes.
var pathStrategies = []CollisionStrategy{StrategyAcceptLeft, StrategyAcceptRight, StrategyFailOnCollision, StrategyFailOnPaths}

// holdsKey reports whether the map path names a key that doc holds.
func holdsKey(doc map[string]any, path []string) bool {
	var current any = doc
	for _, key := range path {
		m, ok := current.(map[string]any)
		if !ok {
			return false
		}
		if current, ok = m[key]; !ok {
			return false
		}
	}
	return true
}
