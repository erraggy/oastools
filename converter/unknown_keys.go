package converter

import (
	"fmt"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/internal/maputil"
	"github.com/erraggy/oastools/parser"
)

// leaveOutTargetFields removes from extra each key the target object has a field
// for, and reports it. extra holds the unknown keys of a source object and is
// about to be the Extra of an object of another type, which may define as a
// field what the source's type left unknown (#876).
//
// declares is the target type's parser.Declares, which answers for the type in
// every version, so a key is left out even where the target version lacks the
// field: the document would be read with it all the same. source and target
// name the two objects in the message, and path is where the source object is.
func (c *Converter) leaveOutTargetFields(extra map[string]any, declares func(string) bool, result *ConversionResult, path docpath.Route, source, target string) {
	for _, key := range takeTargetFields(extra, declares) {
		c.addIssueWithContext(result, path.Key(key),
			fmt.Sprintf("Key '%s' is left out: it is no field of %s, and would be read as a field of %s it becomes", key, source, target),
			leftOutAdvice)
	}
}

const leftOutAdvice = "Remove the key, or rename it to an 'x-' extension to have it carried"

// takeTargetFields removes from extra each key declares reports, and returns
// them sorted. An extra holding none costs no allocation.
func takeTargetFields(extra map[string]any, declares func(string) bool) []string {
	var found bool
	for key := range extra {
		if declares(key) {
			found = true
			break
		}
	}
	if !found {
		return nil
	}
	var taken []string
	for _, key := range maputil.SortedKeys(extra) {
		if declares(key) {
			delete(extra, key)
			taken = append(taken, key)
		}
	}
	return taken
}

// foreignField is a field the parser reads in every version, and that the source
// version's object does not define.
type foreignField struct {
	name    string
	written bool
}

// reportForeignFields reports each written field: the target is built from the
// fields of the source version only, so these are left out (#885). kind names the
// source object at path.
func (c *Converter) reportForeignFields(result *ConversionResult, path docpath.Route, kind string, fields ...foreignField) {
	for _, field := range fields {
		if field.written {
			c.addIssueWithContext(result, path.Field(field.name),
				fmt.Sprintf("Key '%s' is left out: it is no field of an OAS %s %s Object", field.name, quoted(result.SourceVersion), kind),
				"Only the fields of the source version are converted; write what it says with those, or remove the key")
		}
	}
}

// leaveOutBodyParameterFields applies leaveOutTargetFields to a body parameter
// made from the Request Body Object at path, or standing for a reference
// written there.
func (c *Converter) leaveOutBodyParameterFields(param *parser.Parameter, result *ConversionResult, path docpath.Route) {
	c.leaveOutTargetFields(param.Extra, parser.Declares[parser.Parameter], result, path,
		fmt.Sprintf("an OAS %s Request Body Object", quoted(result.SourceVersion)), "the body parameter")
}

// leaveOutCopiedBodyFields does the same for a body parameter that is a copy of
// the Request Body Object a reference at path leads to. The keys are written on
// that object and not at path, so the issue is placed on the reference.
func (c *Converter) leaveOutCopiedBodyFields(param *parser.Parameter, result *ConversionResult, path docpath.Route) {
	for _, key := range takeTargetFields(param.Extra, parser.Declares[parser.Parameter]) {
		c.addIssueWithContext(result, path,
			fmt.Sprintf("Key '%s' of the request body referenced here is left out of the copy written for it: it is no field of an OAS %s Request Body Object, and would be read as a field of the body parameter it becomes", key, quoted(result.SourceVersion)),
			leftOutAdvice)
	}
}
