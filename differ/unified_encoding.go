package differ

import (
	"fmt"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/internal/httputil"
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

// diffEncodingPointerUnified compares optional encodings on a Media Type or
// Encoding object.
func (d *Differ) diffEncodingPointerUnified(source, target *parser.Encoding, category ChangeCategory, path string, result *DiffResult) {
	switch {
	case source != nil && target != nil:
		d.diffEncodingInUnified(source, target, category, path, result)
	case source != nil:
		d.addChange(result, path, ChangeTypeRemoved, category,
			SeverityWarning, source, nil, "encoding removed")
	case target != nil:
		d.addChange(result, path, ChangeTypeAdded, category,
			SeverityInfo, nil, target, "encoding added")
	}
}

// diffPrefixEncodingsUnified compares prefixEncoding slices positionally (OAS 3.2+).
func (d *Differ) diffPrefixEncodingsUnified(source, target []*parser.Encoding, category ChangeCategory, path string, result *DiffResult) {
	if len(source) == 0 && len(target) == 0 {
		return
	}
	if len(source) == 0 && len(target) > 0 {
		d.addChange(result, path, ChangeTypeAdded, category,
			SeverityInfo, nil, target, "prefixEncoding added")
		return
	}
	if len(source) > 0 && len(target) == 0 {
		d.addChange(result, path, ChangeTypeRemoved, category,
			SeverityWarning, source, nil, "prefixEncoding removed")
		return
	}

	maxLen := max(len(source), len(target))
	for i := range maxLen {
		itemPath := fmt.Sprintf("%s[%d]", path, i)
		switch {
		case i >= len(source):
			d.addChange(result, itemPath, ChangeTypeAdded, category,
				SeverityInfo, nil, target[i], "prefixEncoding entry added")
		case i >= len(target):
			d.addChange(result, itemPath, ChangeTypeRemoved, category,
				SeverityWarning, source[i], nil, "prefixEncoding entry removed")
		default:
			d.diffEncodingInUnified(source[i], target[i], category, itemPath, result)
		}
	}
}

// diffEncodingInUnified compares two Encoding objects.
func (d *Differ) diffEncodingInUnified(source, target *parser.Encoding, category ChangeCategory, path string, result *DiffResult) {
	source, target = orEmpty(source), orEmpty(target)

	if source.ContentType != target.ContentType {
		d.addChange(result, path+".contentType", ChangeTypeModified, category,
			d.grade(unknown, SeverityError, SeverityWarning), source.ContentType, target.ContentType,
			fmt.Sprintf("contentType changed from %q to %q", source.ContentType, target.ContentType))
	}

	if d.Mode == ModeSimple && source.Style != target.Style {
		d.addChange(result, path+".style", ChangeTypeModified, category,
			SeverityInfo, source.Style, target.Style,
			fmt.Sprintf("style changed from %q to %q", source.Style, target.Style))
	}

	if !equalutil.EqualPtr(source.Explode, target.Explode) {
		switch {
		case source.Explode == nil:
			d.addChange(result, path+".explode", ChangeTypeAdded, category,
				SeverityInfo, nil, target.Explode, "explode added")
		case target.Explode == nil:
			d.addChange(result, path+".explode", ChangeTypeRemoved, category,
				SeverityWarning, source.Explode, nil, "explode removed")
		default:
			d.addChange(result, path+".explode", ChangeTypeModified, category,
				d.grade(unknown, SeverityError, SeverityWarning), source.Explode, target.Explode,
				fmt.Sprintf("explode changed from %v to %v", *source.Explode, *target.Explode))
		}
	}

	sourceReserved, targetReserved := source.HasAllowReserved(), target.HasAllowReserved()
	if sourceReserved != targetReserved || (sourceReserved && source.AllowReserved != target.AllowReserved) {
		d.addChange(result, path+".allowReserved", ChangeTypeModified, category,
			d.grade(unknown, SeverityError, SeverityWarning), source.AllowReserved, target.AllowReserved,
			fmt.Sprintf("allowReserved changed from %v to %v", source.AllowReserved, target.AllowReserved))
	}

	d.diffEncodingHeadersUnified(source.Headers, target.Headers, category, path, result)
	d.diffEncodingMapUnified(source.Encoding, target.Encoding, category, path+".encoding", result)
	d.diffEncodingPointerUnified(source.ItemEncoding, target.ItemEncoding, category, path+".itemEncoding", result)
	d.diffPrefixEncodingsUnified(source.PrefixEncoding, target.PrefixEncoding, category, path+".prefixEncoding", result)
	d.diffExtrasUnified(source.Extra, target.Extra, path, result)
}

func (d *Differ) diffEncodingMapUnified(source, target map[string]*parser.Encoding, category ChangeCategory, path string, result *DiffResult) {
	if len(source) == 0 && len(target) == 0 {
		return
	}
	for name, sourceEnc := range source {
		targetEnc, exists := target[name]
		if !exists {
			d.addChange(result, path+"."+name, ChangeTypeRemoved, category,
				SeverityWarning, sourceEnc, nil, fmt.Sprintf("encoding property %q removed", name))
			continue
		}
		d.diffEncodingInUnified(sourceEnc, targetEnc, category, path+"."+name, result)
	}
	for name, targetEnc := range target {
		if _, exists := source[name]; !exists {
			d.addChange(result, path+"."+name, ChangeTypeAdded, category,
				SeverityInfo, nil, targetEnc, fmt.Sprintf("encoding property %q added", name))
		}
	}
}

func (d *Differ) diffEncodingHeadersUnified(source, target map[string]*parser.Header, category ChangeCategory, path string, result *DiffResult) {
	if len(source) == 0 && len(target) == 0 {
		return
	}

	sourceFolded := foldMap(source, httputil.HeaderKey)
	targetFolded := foldMap(target, httputil.HeaderKey)

	for key, entry := range sourceFolded {
		if _, exists := targetFolded[key]; !exists {
			severity := d.grade(unknown, SeverityError, SeverityWarning)
			if ignoredHeader(d.sourceVersion, entry.name) {
				severity = SeverityWarning
			}
			d.addChange(result, fmt.Sprintf("%s.headers.%s", path, entry.name), ChangeTypeRemoved, category,
				severity, entry.value, nil, fmt.Sprintf("header %q removed", entry.name))
		}
	}

	for key, targetEntry := range targetFolded {
		sourceEntry, exists := sourceFolded[key]
		if !exists {
			severity := SeverityInfo
			if headerRequired(d.targetRefs.headers, targetEntry.value) && !ignoredHeader(d.targetVersion, targetEntry.name) {
				severity = d.grade(narrowed, SeverityError, SeverityInfo)
			}
			d.addChange(result, fmt.Sprintf("%s.headers.%s", path, targetEntry.name), ChangeTypeAdded, category,
				severity, nil, targetEntry.value, fmt.Sprintf("header %q added", targetEntry.name))
			continue
		}

		at := d.at
		d.at.ignored = ignoredHeader(d.sourceVersion, sourceEntry.name) && ignoredHeader(d.targetVersion, targetEntry.name)
		d.diffHeaderUnified(sourceEntry.value, targetEntry.value, fmt.Sprintf("%s.headers.%s", path, sourceEntry.name), result)
		d.at = at
	}
}
