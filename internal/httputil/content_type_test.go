package httputil

import (
	"mime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseContentTypeReadsAShortHeaderAsMimeDoes(t *testing.T) {
	for _, header := range []string{
		"", "application/json", "Application/JSON; Charset=utf-8", "application/json;", "application/json; charset",
		"application/json; a=1; a=2", "json", "a/b/c", `multipart/form-data; boundary="a;b"`,
	} {
		want, _, wantErr := mime.ParseMediaType(header)
		got, err := ParseContentType(header)
		assert.Equal(t, want, got, header)
		assert.Equal(t, wantErr, err, header)
	}
}

func TestParseContentTypeReadsNoParametersOfALongHeader(t *testing.T) {
	const start = "Application/JSON; a="
	longest := start + strings.Repeat("b", maxContentType-len(start))
	mediaType, err := ParseContentType(longest)
	require.NoError(t, err)
	assert.Equal(t, "application/json", mediaType)

	mediaType, err = ParseContentType(longest + "b")
	require.ErrorIs(t, err, ErrContentTypeTooLong)
	assert.Equal(t, "application/json", mediaType)

	mediaType, err = ParseContentType(strings.Repeat("/", maxContentType+1))
	require.ErrorIs(t, err, ErrContentTypeTooLong)
	assert.Empty(t, mediaType)
}
