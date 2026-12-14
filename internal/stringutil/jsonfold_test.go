package stringutil

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FoldJSONName is held to encoding/json itself: a key is one the decoder places
// in the field exactly when it folds as the field's name does.
func TestFoldJSONNameAgreesWithEncodingJSON(t *testing.T) {
	const field = "tokenUrls"
	for _, key := range []string{
		"tokenUrls", "TOKENURLS", "tokenurls", "TokenUrls",
		"toKenUrls", "tokenUrlſ", "TOKENURLſ",
		"tokenUrl", "tokenUrlss", "token-urls", "token_urls", "tökenUrls", "", "x-tokenUrls",
	} {
		data, err := json.Marshal(map[string]int{key: 1})
		require.NoError(t, err)
		var decoded struct {
			TokenUrls int `json:"tokenUrls"`
		}
		require.NoError(t, json.Unmarshal(data, &decoded))
		assert.Equal(t, decoded.TokenUrls == 1, FoldJSONName([]byte(key)) == FoldJSONName([]byte(field)), "key %q", key)
	}
}
