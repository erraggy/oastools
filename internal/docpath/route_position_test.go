package docpath

import (
	"hash/maphash"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// positionSum is the hash of the path a Route writes.
func positionSum(r Route) uint64 {
	h := r.PositionHash()
	return h.Sum64()
}

// Whatever was asked before, of the Route or of one it shares steps with, the
// answer is the hash of the text.
func TestPositionHashIsTheHashOfTheTextInAnyOrder(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // the same routes on every run
	names := []string{"", "a", "a.b", "[3]", "get", strings.Repeat("k", minKeptHash-7), strings.Repeat("n", 3*minKeptHash)}
	name := func() string { return names[rng.IntN(len(names))] }
	step := func(r Route) Route {
		switch rng.IntN(7) {
		case 0:
			return r.Field(name())
		case 1:
			return r.Key(name())
		case 2:
			return r.Child(name(), name())
		case 3:
			return r.At(name(), rng.IntN(200)-1)
		case 4:
			return r.Index(rng.IntN(200) - 1)
		case 5:
			return r.Text(name())
		default:
			return r
		}
	}
	for range 60 {
		routes := []Route{{}}
		for range 120 {
			from := routes[rng.IntN(len(routes))]
			if rng.IntN(8) == 0 {
				routes = append(routes, from.Join(routes[rng.IntN(len(routes))]))
			} else {
				routes = append(routes, step(from))
			}
			asked := routes[rng.IntN(len(routes))]
			if asked.Len() > 1<<16 {
				routes = routes[:1]
				continue
			}
			require.Equal(t, maphash.String(PositionSeed, asked.String()), positionSum(asked))
		}
		for _, i := range rng.Perm(len(routes)) {
			require.Equal(t, maphash.String(PositionSeed, routes[i].String()), positionSum(routes[i]))
		}
	}
}

// A question starts from the state kept below the long names above the place. The
// kept state is replaced here by that of another text, which the answers then
// begin with, so nothing above it is read.
func TestPositionHashReadsOnlyTheStepsBelowAKeptOne(t *testing.T) {
	long := strings.Repeat("a", minKeptHash)
	path := RouteOf("paths").Key(long)
	operation := path.Field("get")
	positionSum(operation.At("parameters", 0))
	require.NotNil(t, path.last.hashed)
	assert.Nil(t, operation.last.hashed, "a state is kept for a few bytes")
	replaceHashed(path, "X")

	assert.Equal(t, maphash.String(PositionSeed, "X.get.parameters[1]"), positionSum(operation.At("parameters", 1)))
	schema := path.Field("post").At("parameters", 2).Field("schema")
	assert.Equal(t, maphash.String(PositionSeed, "X.post.parameters[2].schema"), positionSum(schema))

	// A long name further down has a state of its own, going on from the first.
	property := schema.Child("properties", long)
	assert.Equal(t, maphash.String(PositionSeed, "X.post.parameters[2].schema.properties."+long+".type"), positionSum(property.Field("type")))
	replaceHashed(property, "Y")
	assert.Equal(t, maphash.String(PositionSeed, "Y.items"), positionSum(property.Field("items")))
	assert.Equal(t, maphash.String(PositionSeed, "Y"), positionSum(property))
}

// replaceHashed replaces the state kept in the last step of r by that of text.
func replaceHashed(r Route, text string) {
	r.last.hashed.Reset()
	_, _ = r.last.hashed.WriteString(text)
}

// The steps of a Route joined below another are at another path there.
func TestPositionHashOfJoinedStepsIsThatOfTheirNewPath(t *testing.T) {
	under := RouteOf("paths").Key(strings.Repeat("a", minKeptHash)).Field("get")
	positionSum(under)
	joined := RouteOf("z").Join(under)
	assert.Equal(t, maphash.String(PositionSeed, joined.String()), positionSum(joined))
	assert.Equal(t, maphash.String(PositionSeed, joined.String()+".tags"), positionSum(joined.Field("tags")))
}

// A path of many short steps is read a bounded number of times too.
func TestPositionHashOfADeepPathKeepsStatesAlongIt(t *testing.T) {
	route, kept := Route{}, 0
	steps := make([]Route, 0, minKeptHash)
	for i := range minKeptHash {
		route = route.At("allOf", i%10)
		steps = append(steps, route)
	}
	assert.Equal(t, maphash.String(PositionSeed, route.String()), positionSum(route))
	for _, step := range steps {
		if step.last.hashed != nil {
			kept++
		}
	}
	assert.Equal(t, route.Len()/minKeptHash, kept)
}

func TestPositionHashOfAShortPathKeepsNothing(t *testing.T) {
	var sum uint64
	assert.Zero(t, testing.AllocsPerRun(100, func() {
		operation := Route{}.Child("paths", "/pets").Key("get")
		for i := range 10 {
			sum += positionSum(operation.At("parameters", i).Field("schema"))
		}
	}))
	assert.NotZero(t, sum)
}
