package paramutil

import (
	"slices"

	"github.com/erraggy/oastools/parser"
)

// Key is what two entries of a parameter list must share to be one parameter:
// its [Identity], or, for a $ref that has not been followed and so has neither a
// name nor a location, the reference itself.
func Key(param *parser.Parameter) string {
	if param.Ref != "" && param.Name == "" && param.In == "" {
		return "$ref:" + param.Ref
	}
	return Identity(param.Name, param.In)
}

// Effective returns the parameters an operation takes: the path item's, with the
// operation's own overriding the one of the same [Key]. Those only the path item
// declares come first, then the operation's, each in the order written. An
// operation has one body, so its own also replaces a path item body of another
// name.
//
// A $ref is replaced by the definition it names. One that cannot be followed is
// returned as written, with Ref set, so a caller can report it or leave it out.
func (r Resolver) Effective(pathLevel, own []*parser.Parameter) []*parser.Parameter {
	size := len(pathLevel) + len(own)
	if size == 0 {
		return nil
	}
	effective := make([]*parser.Parameter, 0, size)
	index := make(map[string]int, size)
	body := -1 // the position of the path item's body parameter
	for level, list := range [...][]*parser.Parameter{pathLevel, own} {
		for _, param := range list {
			if param == nil {
				continue
			}
			if resolved, ok := r.Resolve(param); ok {
				param = resolved
			}
			key := Key(param)
			if i, ok := index[key]; ok {
				effective[i] = nil
			}
			if param.In == parser.ParamInBody {
				if level == 0 {
					body = len(effective)
				} else if body >= 0 {
					effective[body] = nil
				}
			}
			index[key] = len(effective)
			effective = append(effective, param)
		}
	}
	return slices.DeleteFunc(effective, func(p *parser.Parameter) bool { return p == nil })
}
