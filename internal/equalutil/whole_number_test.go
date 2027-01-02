package equalutil

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsWholeJSONNumber(t *testing.T) {
	for text, want := range map[string]bool{
		"0": true, "-0.0": true, "0e999999999999": true, "7": true, "7.0": true, "1e3": true, "1.5e1": true,
		"10e-1": true, "18446744073709551616": true,
		"0.5": false, "1.9999999999999999": false, "4503599627370496.5": false, "1.25e1": false, "1e-400": false,
		// Whole, but past farExponent.
		"1e999999999999": false,
		"":               false, "+1": false, "01": false, "1.": false, "0x1p4": false, "NaN": false, "two": false,
	} {
		assert.Equal(t, want, IsWholeJSONNumber(text), text)
	}
}
