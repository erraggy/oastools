package differ

import (
	"github.com/erraggy/oastools/parser"
)

// diffMediaTypeItemSchemaUnified compares the itemSchema of a Media Type Object
// (OAS 3.2+), with the same grading as a whole-value schema except for the
// severity of a newly added one.
func (d *Differ) diffMediaTypeItemSchemaUnified(source, target *parser.Schema, category ChangeCategory, path string, addedSeverity Severity, result *DiffResult) {
	switch {
	case source != nil && target != nil:
		d.diffValueSchemaUnified(source, target, path, result)
	case source != nil:
		d.addChange(result, path, ChangeTypeRemoved, category,
			d.grade(acceptedEffect(source, nil), SeverityError, SeverityWarning), source, nil, "itemSchema removed")
	case target != nil:
		d.addChange(result, path, ChangeTypeAdded, category,
			d.grade(acceptedEffect(nil, target), SeverityError, addedSeverity), nil, target, "itemSchema added")
	}
}
