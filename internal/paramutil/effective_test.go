package paramutil_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/erraggy/oastools/internal/paramutil"
	"github.com/erraggy/oastools/parser"
)

func TestResolverEffective(t *testing.T) {
	param := func(name, in string) *parser.Parameter {
		return &parser.Parameter{Name: name, In: in}
	}
	var (
		org     = param("org", "path")
		limit   = param("limit", "query")
		trace   = param("X-Trace", "header")
		orgDef  = param("org", "path")
		orgOwn  = param("org", "path")
		trace2  = param("x-trace", "header")
		limitUp = param("Limit", "query")
		missing = ref("#/components/parameters/missing")
		other   = ref("#/components/parameters/other")
		toOrg   = ref("#/components/parameters/org")
		payload = param("payload", "body")
		data    = param("data", "body")
	)
	resolver := paramutil.NewOAS3Resolver(&parser.OAS3Document{
		Components: &parser.Components{Parameters: map[string]*parser.Parameter{"org": orgDef}},
	})
	list := func(p ...*parser.Parameter) []*parser.Parameter { return p }

	tests := []struct {
		name           string
		pathLevel, own []*parser.Parameter
		want           []*parser.Parameter
	}{
		{"none", nil, nil, nil},
		{"inherited first, then the operation's as written", list(org, trace), list(limit), list(org, trace, limit)},
		{"an override takes the operation's place in the order", list(org, trace), list(limit, orgOwn), list(trace, limit, orgOwn)},
		{"a header overrides ignoring case", list(trace), list(trace2), list(trace2)},
		{"a query name in another case is another parameter", list(limit), list(limitUp), list(limit, limitUp)},
		{"a reference is replaced by its target", nil, list(toOrg), list(orgDef)},
		{"a reference is overridden by what it names", list(toOrg), list(orgOwn), list(orgOwn)},
		{"unfollowable references are kept as written, one per target", list(missing), list(other, missing), list(other, missing)},
		{"an operation has one body, so its own replaces the path item's", list(payload, org), list(data), list(org, data)},
		{"the path item's body stands when the operation declares none", list(payload), list(limit), list(payload, limit)},
		{"two bodies in one list are left as written", nil, list(payload, data), list(payload, data)},
		{"nil entries are dropped", list(nil, org), list(nil), list(org)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolver.Effective(tt.pathLevel, tt.own)
			if tt.want == nil && len(tt.pathLevel)+len(tt.own) == 0 {
				assert.Nil(t, got, "an operation without parameters costs nothing")
			}
			assert.Equal(t, len(tt.want), len(got))
			for i := range min(len(got), len(tt.want)) {
				assert.Same(t, tt.want[i], got[i], "position %d", i)
			}
		})
	}
}
