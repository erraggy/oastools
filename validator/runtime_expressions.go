package validator

import (
	"fmt"

	"github.com/erraggy/oastools/internal/runtimeexpr"
	"github.com/erraggy/oastools/parser"
)

// validateLinkExpressions checks the runtime expressions of a named Link map: the
// values of each link's `parameters` and its `requestBody`. A value is held to
// the grammar only when it claims to be an expression, so a constant passes.
func (v *Validator) validateLinkExpressions(links map[string]*parser.Link, path string, result *ValidationResult) {
	for name, link := range links {
		v.validateLinkObjectExpressions(link, path+".links."+name, result)
	}
}

// validateLinkObjectExpressions checks one Link Object. components.links reaches
// it without the `.links.` segment validateLinkExpressions adds, so the caller
// gives the whole path.
func (v *Validator) validateLinkObjectExpressions(link *parser.Link, path string, result *ValidationResult) {
	if link == nil {
		return
	}
	for param, value := range link.Parameters {
		v.checkRuntimeExpression(value, path+".parameters."+param, result)
	}
	v.checkRuntimeExpression(link.RequestBody, path+".requestBody", result)
}

// checkRuntimeExpression reports a string value that claims to be a runtime
// expression and is malformed. Only a string can be one: any other value is a
// literal.
func (v *Validator) checkRuntimeExpression(value any, path string, result *ValidationResult) {
	s, ok := value.(string)
	if !ok {
		return
	}
	if err := runtimeexpr.Check(s); err != nil {
		v.addError(result, path,
			fmt.Sprintf("Invalid runtime expression: %v", err),
			withSpecRef(v.specRef("#runtime-expressions")),
			withValue(s),
		)
	}
}
