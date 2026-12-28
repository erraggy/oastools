// Package walkcollect collects the nodes of a document for the walk commands
// and the walk tools, in the order the walker visits them.
//
// It gives the lists [walker.CollectSchemas] and its siblings give, without the
// text of a path for every item. Those hold it in an exported JSONPath field,
// so a document with one long path template over many nodes costs the length of
// the template for each node, and they refuse the document once the paths pass
// a limit. The commands and tools print the path of a schema alone, and only
// for the ones they show, so they need no limit.
//
// [OncePerText] does the same for the filters that read those lists.
package walkcollect

import (
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/walker"
)

// Schema is a schema of the document and where it is.
type Schema struct {
	Schema      *parser.Schema
	Name        string // the component or property name; empty for others
	Path        walker.Path
	IsComponent bool
}

// Schemas collects every schema.
func Schemas(result *parser.ParseResult) ([]*Schema, error) {
	var all []*Schema
	err := walker.Walk(result, walker.WithLazyPaths(),
		walker.WithSchemaHandler(func(wc *walker.WalkContext, schema *parser.Schema) walker.Action {
			all = append(all, &Schema{Schema: schema, Name: wc.Name, Path: wc.Path(), IsComponent: wc.IsComponent})
			return walker.Continue
		}))
	return all, err
}

// Operations collects every operation. JSONPath is left empty.
func Operations(result *parser.ParseResult) ([]*walker.OperationInfo, error) {
	var all []*walker.OperationInfo
	err := walker.Walk(result, walker.WithLazyPaths(),
		walker.WithOperationHandler(func(wc *walker.WalkContext, op *parser.Operation) walker.Action {
			all = append(all, &walker.OperationInfo{Operation: op, PathTemplate: wc.PathTemplate, Method: wc.Method})
			return walker.Continue
		}))
	return all, err
}

// Parameters collects every parameter. JSONPath is left empty.
func Parameters(result *parser.ParseResult) ([]*walker.ParameterInfo, error) {
	var all []*walker.ParameterInfo
	err := walker.Walk(result, walker.WithLazyPaths(),
		walker.WithParameterHandler(func(wc *walker.WalkContext, param *parser.Parameter) walker.Action {
			all = append(all, &walker.ParameterInfo{
				Parameter:    param,
				Name:         param.Name,
				In:           param.In,
				PathTemplate: wc.PathTemplate,
				Method:       wc.Method,
				IsComponent:  wc.IsComponent,
			})
			return walker.Continue
		}))
	return all, err
}

// Responses collects every response. JSONPath is left empty.
func Responses(result *parser.ParseResult) ([]*walker.ResponseInfo, error) {
	var all []*walker.ResponseInfo
	err := walker.Walk(result, walker.WithLazyPaths(),
		walker.WithResponseHandler(func(wc *walker.WalkContext, resp *parser.Response) walker.Action {
			all = append(all, &walker.ResponseInfo{
				Response:     resp,
				StatusCode:   wc.StatusCode,
				PathTemplate: wc.PathTemplate,
				Method:       wc.Method,
				IsComponent:  wc.IsComponent,
			})
			return walker.Continue
		}))
	return all, err
}

// SecuritySchemes collects every security scheme. JSONPath is left empty.
func SecuritySchemes(result *parser.ParseResult) ([]*walker.SecuritySchemeInfo, error) {
	var all []*walker.SecuritySchemeInfo
	err := walker.Walk(result, walker.WithLazyPaths(),
		walker.WithSecuritySchemeHandler(func(wc *walker.WalkContext, scheme *parser.SecurityScheme) walker.Action {
			all = append(all, &walker.SecuritySchemeInfo{SecurityScheme: scheme, Name: wc.Name})
			return walker.Continue
		}))
	return all, err
}

// OncePerText returns match with its answers remembered, for a filter that asks
// it about the path template or the method of every item. Many items share one,
// which the author of the document can make as long as they like, so what match
// does to read it is done once for each text and not for each item.
func OncePerText(match func(text string) bool) func(text string) bool {
	answers := make(map[string]bool)
	return func(text string) bool {
		answer, asked := answers[text]
		if !asked {
			answer = match(text)
			answers[text] = answer
		}
		return answer
	}
}
