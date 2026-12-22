package schemautil

import "strings"

const (
	// DialectOAS31 is the id the 3.1.0, 3.1.1, 3.1.2 and 3.2.0 texts each give
	// as the OAS Schema Object dialect.
	DialectOAS31 = "https://spec.openapis.org/oas/3.1/dialect/base"
	// DialectOAS32Prefix begins each id of the form [IsDialectOAS32] reads.
	DialectOAS32Prefix = "https://spec.openapis.org/oas/3.2/dialect/"
)

// IsDialectOAS32 reports whether id has the form the 3.2.1 text gives its OAS
// dialect schema id: [DialectOAS32Prefix] and a date, YYYY-MM-DD. Only the form
// of the date is checked, not that it names a day or a published dialect.
func IsDialectOAS32(id string) bool {
	date, ok := strings.CutPrefix(id, DialectOAS32Prefix)
	if !ok || len(date) != len("YYYY-MM-DD") {
		return false
	}
	for i := range len(date) {
		if i == 4 || i == 7 {
			if date[i] != '-' {
				return false
			}
		} else if date[i] < '0' || date[i] > '9' {
			return false
		}
	}
	return true
}
