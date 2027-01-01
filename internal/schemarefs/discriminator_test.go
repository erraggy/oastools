package schemarefs

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/parser"
)

// schemasDoc is an OAS 3.2 document of nothing but component schemas.
func schemasDoc(schemas map[string]*parser.Schema) *parser.OAS3Document {
	return &parser.OAS3Document{
		OpenAPI:    "3.2.0",
		Components: &parser.Components{Schemas: schemas},
		OASVersion: parser.OASVersion320,
	}
}

func extends(names ...string) *parser.Schema {
	schema := &parser.Schema{}
	for _, name := range names {
		schema.AllOf = append(schema.AllOf, &parser.Schema{Ref: "#/components/schemas/" + name})
	}
	return schema
}

func chooses(mapping map[string]string) *parser.Schema {
	return &parser.Schema{Discriminator: &parser.Discriminator{PropertyName: "kind", Mapping: mapping}}
}

func TestCollectHoldsApartWhatADiscriminatorChooses(t *testing.T) {
	apart := [][]string{{"Cat"}, {"Dog"}}
	together := [][]string{{"Cat", "Dog"}}

	tests := []struct {
		name    string
		schemas map[string]*parser.Schema
		want    [][]string
	}{
		{"mapping of references", map[string]*parser.Schema{
			"Pet": chooses(map[string]string{"c": "#/components/schemas/Cat", "d": "#/components/schemas/Dog"}),
		}, apart},
		{"mapping of bare names", map[string]*parser.Schema{
			"Pet": chooses(map[string]string{"c": "Cat", "d": "Dog"}),
		}, apart},
		{"default mapping", map[string]*parser.Schema{
			"Pet": {Discriminator: &parser.Discriminator{
				PropertyName: "kind", Mapping: map[string]string{"c": "Cat"}, DefaultMapping: "Dog",
			}},
		}, apart},
		{"mapping below a property", map[string]*parser.Schema{
			"Owner": {Properties: map[string]*parser.Schema{
				"pet": chooses(map[string]string{"c": "Cat", "d": "Dog"}),
			}},
		}, apart},
		{"mapping to other documents", map[string]*parser.Schema{
			"Pet": chooses(map[string]string{"c": "./pets.yaml#/Cat", "d": "Dog.yaml"}),
		}, together},
		{"mapping that names one of them", map[string]*parser.Schema{
			"Pet": chooses(map[string]string{"c": "Cat", "kitten": "#/components/schemas/Cat"}),
		}, together},
		{"children", map[string]*parser.Schema{
			"Pet": chooses(nil), "Cat": extends("Pet"), "Dog": extends("Pet"),
		}, apart},
		{"child and grandchild", map[string]*parser.Schema{
			"Pet": chooses(nil), "Tame": extends("Pet"), "Cat": extends("Pet"), "Dog": extends("Tame"),
		}, apart},
		{"children below a second discriminator", map[string]*parser.Schema{
			"Pet": chooses(nil), "Tame": {AllOf: append(extends("Pet").AllOf, chooses(nil))},
			"Cat": extends("Pet"), "Dog": extends("Tame"),
		}, apart},
		{"allOf inside allOf", map[string]*parser.Schema{
			"Pet": chooses(nil), "Cat": {AllOf: []*parser.Schema{extends("Pet")}}, "Dog": extends("Pet"),
		}, apart},
		{"parent reached through a reference", map[string]*parser.Schema{
			"Pet": chooses(nil), "Animal": {Ref: "#/components/schemas/Pet"},
			"Cat": extends("Animal"), "Dog": extends("Pet"),
		}, apart},
		{"discriminator in the parent's allOf", map[string]*parser.Schema{
			"Pet": {AllOf: []*parser.Schema{chooses(nil)}}, "Cat": extends("Pet"), "Dog": extends("Pet"),
		}, apart},
		{"children of a parent with no discriminator", map[string]*parser.Schema{
			"Pet": {Type: "object"}, "Cat": extends("Pet"), "Dog": extends("Pet"),
		}, together},
		{"children of two parents", map[string]*parser.Schema{
			"Feline": chooses(nil), "Canine": chooses(nil), "Cat": extends("Feline"), "Dog": extends("Canine"),
		}, together},
		{"children of two parents that a third schema links", map[string]*parser.Schema{
			"Feline": chooses(nil), "Canine": chooses(nil), "Cat": extends("Feline"), "Dog": extends("Canine"),
			"Both": extends("Canine", "Feline"),
		}, apart},
		{"schemas that extend each other", map[string]*parser.Schema{
			"Pet": {AllOf: append(extends("Cat").AllOf, chooses(nil))}, "Cat": extends("Pet"),
		}, together},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, name := range []string{"Cat", "Dog"} {
				if tt.schemas[name] == nil {
					tt.schemas[name] = &parser.Schema{Type: "object"}
				}
			}
			d, err := Collect(schemasDoc(tt.schemas))
			require.NoError(t, err)
			assert.Equal(t, tt.want, d.Split([]string{"Dog", "Cat"}))
		})
	}
}

// OAS 2.0 has no mapping, so the children are all its discriminator has.
func TestCollectHoldsApartTheChildrenOfAnOAS2Discriminator(t *testing.T) {
	child := func() *parser.Schema {
		return &parser.Schema{AllOf: []*parser.Schema{{Ref: "#/definitions/Pet"}}}
	}
	d, err := Collect(&parser.OAS2Document{
		Swagger: "2.0",
		Definitions: map[string]*parser.Schema{
			"Pet": {Discriminator: &parser.Discriminator{PropertyName: "kind", StringForm: true}},
			"Cat": child(),
			"Dog": child(),
		},
		OASVersion: parser.OASVersion20,
	})
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"Cat"}, {"Dog"}}, d.Split([]string{"Cat", "Dog"}))
}

// A mapping can still name a schema an earlier pass folded away.
func TestCollectAliasedFollowsAFoldedNameInAMapping(t *testing.T) {
	d, err := CollectAliased(schemasDoc(map[string]*parser.Schema{
		"Pet": chooses(map[string]string{"c": "Kitten", "d": "Dog"}),
		"Cat": {Type: "object"},
		"Dog": {Type: "object"},
	}), map[string]string{"Kitten": "Cat"})
	require.NoError(t, err)
	assert.Equal(t, [][]string{{"Cat"}, {"Dog"}}, d.Split([]string{"Cat", "Dog"}))
}

// Each schema of a chain of discriminators is recorded once, under the top of
// the chain, so a long one does not cost the square of its length.
func TestCollectRecordsAChainOfDiscriminatorsOnce(t *testing.T) {
	const length = 50
	schemas := map[string]*parser.Schema{"S0": chooses(nil)}
	for i := 1; i < length; i++ {
		schemas["S"+strconv.Itoa(i)] = &parser.Schema{
			AllOf: append(extends("S"+strconv.Itoa(i-1)).AllOf, chooses(nil)),
		}
	}
	d, err := Collect(schemasDoc(schemas))
	require.NoError(t, err)
	for i := 1; i < length; i++ {
		assert.Contains(t, d.trees["S"+strconv.Itoa(i)], familyPrefix+"S0")
		assert.LessOrEqual(t, len(d.trees["S"+strconv.Itoa(i)]), 2)
	}
}

// A schema that extends many unrelated holders joins them into one family, so
// neither it nor what extends it is recorded once for each of them.
func TestCollectRecordsTheChildrenOfManyDiscriminatorsOnce(t *testing.T) {
	const holders, children = 200, 200
	schemas := make(map[string]*parser.Schema, holders+children+1)
	names := make([]string, holders)
	for i := range names {
		names[i] = "Holder" + strconv.Itoa(i)
		schemas[names[i]] = chooses(nil)
	}
	schemas["Middle"] = extends(names...)
	want := make([]string, 0, children+1)
	want = append(want, "Middle")
	for i := range children {
		name := "Child" + strconv.Itoa(i)
		schemas[name] = extends("Middle")
		want = append(want, name)
	}

	d, err := Collect(schemasDoc(schemas))
	require.NoError(t, err)

	families := map[string]struct{}{}
	entries := 0
	for _, name := range want {
		for tree := range d.trees[name] {
			if strings.HasPrefix(tree, familyPrefix) {
				families[tree] = struct{}{}
				entries++
			}
		}
	}
	assert.Equal(t, len(want), entries, "one entry for each schema")
	assert.Len(t, families, 1)
	assert.Len(t, d.Split(want), len(want), "all of them are still held apart")
}
