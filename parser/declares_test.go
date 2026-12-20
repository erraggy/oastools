package parser

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// jsonFieldKeys returns the key of every field of the struct v points to that
// is written under a name of its own.
func jsonFieldKeys(v any) []string {
	var keys []string
	typ := reflect.TypeOf(v).Elem()
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	return keys
}

func TestDeclares(t *testing.T) {
	types := []struct {
		name     string
		declares func(string) bool
		keys     []string
		// own is a key no other type here has a field for.
		own string
	}{
		{"OAS2Document", Declares[OAS2Document], jsonFieldKeys(&OAS2Document{}), "securityDefinitions"},
		{"OAS3Document", Declares[OAS3Document], jsonFieldKeys(&OAS3Document{}), "webhooks"},
		{"Parameter", Declares[Parameter], jsonFieldKeys(&Parameter{}), "allowReserved"},
		{"Schema", Declares[Schema], jsonFieldKeys(&Schema{}), "patternProperties"},
	}
	for _, tt := range types {
		t.Run(tt.name, func(t *testing.T) {
			assert.NotEmpty(t, tt.keys)
			for _, key := range tt.keys {
				assert.True(t, tt.declares(key), key)
				assert.True(t, tt.declares(strings.ToUpper(key)), "in capitals: %s", key)
			}
			assert.False(t, tt.declares("x-extension"))
			assert.False(t, tt.declares("X-"+tt.own), "an extension is no field in any case")
			assert.False(t, tt.declares("unknown"))
			assert.False(t, tt.declares(""))
			for _, other := range types {
				assert.Equal(t, other.name == tt.name, other.declares(tt.own), "%s asked for %s", other.name, tt.own)
			}
		})
	}
}
