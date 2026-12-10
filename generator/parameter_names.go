package generator

import (
	"go/types"
	"slices"
	"strconv"
	"sync"

	"github.com/erraggy/oastools/parser"
)

// uniqueName returns base, or base with suffix and then a number appended until
// it is in neither taken nor reserved, and adds it to taken.
func uniqueName(base, suffix string, taken, reserved map[string]bool) string {
	name := base
	if taken[name] || reserved[name] {
		name = base + suffix
	}
	for i := 2; taken[name] || reserved[name]; i++ {
		name = base + suffix + strconv.Itoa(i)
	}
	taken[name] = true
	return name
}

// clientMethodNames are the names a path parameter argument of a client method
// may not take: the receiver, the other arguments, the locals and packages the
// body uses beside it, and Go's predeclared identifiers, which the body and the
// result type use too (len, make, nil). The result is read only.
var clientMethodNames = sync.OnceValue(func() map[string]bool {
	names := map[string]bool{
		"body": true, "bodyData": true, "bytes": true, "c": true, "ctx": true, "err": true,
		"fmt": true, "http": true, "io": true, "json": true, "params": true, "path": true,
		"query": true, "req": true, "resp": true, "result": true, "time": true, "url": true,
	}
	for _, name := range types.Universe.Names() {
		names[name] = true
	}
	return names
})

// paramFieldNames gives each parameter the struct field it takes, in order, none
// of them one already in taken. A name that is taken has the parameter's location
// appended.
func paramFieldNames(params []*parser.Parameter, taken map[string]bool) map[*parser.Parameter]string {
	names := make(map[*parser.Parameter]string, len(params))
	for _, param := range params {
		names[param] = uniqueName(toFieldName(param.Name), toFieldName(param.In), taken, nil)
	}
	return names
}

// requestFieldLocations are the parameter locations that have a field in a
// request struct, in the order of their claim on a name.
var requestFieldLocations = []string{parser.ParamInPath, parser.ParamInQuery, parser.ParamInHeader, parser.ParamInCookie}

// requestFieldNames gives each parameter of op its field in the request struct.
// The struct, the binder and the router all name a field through it.
func requestFieldNames(op *parser.Operation) map[*parser.Parameter]string {
	taken := map[string]bool{"HTTPRequest": true}
	var params []*parser.Parameter
	for _, param := range op.Parameters {
		if param == nil {
			continue
		}
		if param.In == parser.ParamInBody {
			taken["Body"] = true
		} else if slices.Contains(requestFieldLocations, param.In) {
			params = append(params, param)
		}
	}
	if op.RequestBody != nil {
		taken["Body"] = true
	}
	slices.SortStableFunc(params, func(a, b *parser.Parameter) int {
		return slices.Index(requestFieldLocations, a.In) - slices.Index(requestFieldLocations, b.In)
	})
	return paramFieldNames(params, taken)
}
