package differ

import (
	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
)

// diffMediaTypeItemSchemaUnified compares the itemSchema of a Media Type Object
// (OAS 3.2+), with the same grading as a whole-value schema except for the
// severity of a newly added one. path is the place of the Media Type Object.
func (d *Differ) diffMediaTypeItemSchemaUnified(source, target *parser.Schema, category ChangeCategory, path docpath.Route, addedSeverity Severity, result *DiffResult) {
	if source == nil && target == nil {
		return // as in most media types, which need no path made for it
	}
	path = path.Field("itemSchema")
	switch {
	case source != nil && target != nil:
		d.diffValueSchemaUnified(source, target, path, result)
	case source != nil:
		d.addChange(result, path, ChangeTypeRemoved, category,
			d.grade(acceptedEffect(source, nil), SeverityError, SeverityWarning), source, nil, "itemSchema removed")
	default:
		d.addChange(result, path, ChangeTypeAdded, category,
			d.grade(acceptedEffect(nil, target), SeverityError, addedSeverity), nil, target, "itemSchema added")
	}
}
