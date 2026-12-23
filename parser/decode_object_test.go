package parser

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecodeObjectReadsAsAParseDoes(t *testing.T) {
	media, err := DecodeObject[MediaType](map[string]any{
		"itemSchema": map[string]any{"type": "object", "maxProperties": 3, "x-own": "kept"},
		"prefixEncoding": []any{
			map[string]any{"contentType": "text/plain"},
			nil,
		},
		"x-note": "kept",
	})
	require.NoError(t, err)
	three := 3
	assert.Equal(t, &MediaType{
		ItemSchema:     &Schema{Type: "object", MaxProperties: &three, Extra: map[string]any{"x-own": "kept"}},
		PrefixEncoding: []*Encoding{{ContentType: "text/plain"}, nil},
		Extra:          map[string]any{"x-note": "kept"},
	}, media)

	boolean, err := DecodeObject[MediaType](map[string]any{"itemSchema": false})
	require.NoError(t, err)
	value, isBool := boolean.ItemSchema.IsBool()
	assert.True(t, isBool)
	assert.False(t, value)
}

// Each type is decoded with its own fields, and a value of the wrong type is
// refused for each.
func TestDecodeObjectReadsEachType(t *testing.T) {
	type decoded struct {
		got any
		err error
	}
	of := func(v any, err error) decoded { return decoded{v, err} }
	tests := []struct {
		name  string
		good  decoded
		want  any
		wrong decoded
		fault string
	}{
		{"OAS3Document", of(DecodeObject[OAS3Document](map[string]any{"$self": "u"})), &OAS3Document{Self: "u"},
			of(DecodeObject[OAS3Document](map[string]any{"$self": 1})), "parser: invalid type at '$self': expected string, got number"},
		{"Server", of(DecodeObject[Server](map[string]any{"name": "n"})), &Server{Name: "n"},
			of(DecodeObject[Server](map[string]any{"name": 1})), "parser: invalid type at 'name': expected string, got number"},
		{"Tag", of(DecodeObject[Tag](map[string]any{"kind": "nav"})), &Tag{Kind: "nav"},
			of(DecodeObject[Tag](map[string]any{"kind": time.Time{}})), "parser: invalid type at 'kind': expected string, got date"},
		{"Response", of(DecodeObject[Response](map[string]any{"summary": "s"})), &Response{Summary: "s"},
			of(DecodeObject[Response](map[string]any{"summary": true})), "parser: invalid type at 'summary': expected string, got boolean"},
		{"MediaType", of(DecodeObject[MediaType](map[string]any{"itemEncoding": map[string]any{}})), &MediaType{ItemEncoding: &Encoding{}},
			of(DecodeObject[MediaType](map[string]any{"itemSchema": map[string]any{"title": 1}})), "parser: invalid type at 'itemSchema.title': expected string, got number"},
		{"Encoding", of(DecodeObject[Encoding](map[string]any{"encoding": map[string]any{}})), &Encoding{Encoding: map[string]*Encoding{}},
			of(DecodeObject[Encoding](map[string]any{"prefixEncoding": []any{"a"}})), "parser: invalid type at 'prefixEncoding[0]': expected object, got string"},
		{"Example", of(DecodeObject[Example](map[string]any{"dataValue": 1.5})), &Example{DataValue: 1.5},
			of(DecodeObject[Example](map[string]any{"serializedValue": 1})), "parser: invalid type at 'serializedValue': expected string, got number"},
		{"SecurityScheme", of(DecodeObject[SecurityScheme](map[string]any{"deprecated": true})), &SecurityScheme{Deprecated: true},
			of(DecodeObject[SecurityScheme](map[string]any{"deprecated": "yes"})), "parser: invalid type at 'deprecated': expected boolean, got string"},
		{"OAuthFlows", of(DecodeObject[OAuthFlows](map[string]any{"deviceAuthorization": map[string]any{}})), &OAuthFlows{DeviceAuthorization: &OAuthFlow{}},
			of(DecodeObject[OAuthFlows](map[string]any{"deviceAuthorization": "a"})), "parser: invalid type at 'deviceAuthorization': expected object, got string"},
		{"OAuthFlow", of(DecodeObject[OAuthFlow](map[string]any{"deviceAuthorizationUrl": "u"})), &OAuthFlow{DeviceAuthorizationURL: "u"},
			of(DecodeObject[OAuthFlow](map[string]any{"deviceAuthorizationUrl": 1})), "parser: invalid type at 'deviceAuthorizationUrl': expected string, got number"},
		{"Discriminator", of(DecodeObject[Discriminator](map[string]any{"defaultMapping": "Pet"})), &Discriminator{DefaultMapping: "Pet"},
			of(DecodeObject[Discriminator](map[string]any{"defaultMapping": 1})), "parser: invalid type at 'defaultMapping': expected string, got number"},
		{"XML", of(DecodeObject[XML](map[string]any{"nodeType": "text"})), &XML{NodeType: "text"},
			of(DecodeObject[XML](map[string]any{"nodeType": 1})), "parser: invalid type at 'nodeType': expected string, got number"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, tt.good.err)
			assert.Equal(t, tt.want, tt.good.got)
			require.ErrorIs(t, tt.wrong.err, ErrInvalidType)
			assert.EqualError(t, tt.wrong.err, tt.fault)
			assert.Nil(t, tt.wrong.got)
		})
	}
}

// A float64 of 2^53 or more may stand for another integer than was written.
func TestDecodeObjectRefusesARoundedInteger(t *testing.T) {
	read := func(maxLength any) error {
		_, err := DecodeObject[MediaType](map[string]any{"itemSchema": map[string]any{"maxLength": maxLength}})
		return err
	}
	assert.NoError(t, read(1<<53+1))
	assert.NoError(t, read(float64(1<<53-1)))
	err := read(float64(1 << 53))
	require.ErrorIs(t, err, ErrInvalidType)
	assert.EqualError(t, err, "parser: invalid type: an integer of 2^53 or more is held as a float64, which cannot say which integer was written")
}
