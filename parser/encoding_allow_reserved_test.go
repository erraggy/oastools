package parser

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

// TestEncodingKeepsAllowReservedFalse reads an Encoding Object with each decoder,
// writes it in both formats, and reads it back.
func TestEncodingKeepsAllowReservedFalse(t *testing.T) {
	tests := []struct {
		name, json      string
		written, isTrue bool
		wantJSON        string
		wantYAML        string
	}{
		{"true", `{"allowReserved":true}`, true, true, `{"allowReserved":true}`, "allowReserved: true\n"},
		{"false", `{"allowReserved":false}`, true, false, `{"allowReserved":false}`, "allowReserved: false\n"},
		{"false between other fields",
			`{"contentType":"a/b","headers":{"X":{"schema":true}},"style":"form","explode":false,"allowReserved":false,"itemEncoding":{"style":"form"}}`,
			true, false,
			`{"contentType":"a/b","headers":{"X":{"schema":true}},"style":"form","explode":false,"allowReserved":false,"itemEncoding":{"style":"form"}}`,
			"contentType: a/b\nheaders:\n    X:\n        schema: true\nstyle: form\nexplode: false\nallowReserved: false\nitemEncoding:\n    style: form\n"},
		{"false beside an extension", `{"allowReserved":false,"x-a":1}`, true, false,
			`{"allowReserved":false,"x-a":1}`, "allowReserved: false\nx-a: 1\n"},
		{"true beside an extension", `{"allowReserved":true,"x-a":1}`, true, true,
			`{"allowReserved":true,"x-a":1}`, "allowReserved: true\nx-a: 1\n"},
		{"false in each nested encoding",
			`{"allowReserved":false,"encoding":{"a":{"allowReserved":false}},"itemEncoding":{"allowReserved":false},"prefixEncoding":[{"allowReserved":false},{}]}`,
			true, false,
			`{"allowReserved":false,"encoding":{"a":{"allowReserved":false}},"itemEncoding":{"allowReserved":false},"prefixEncoding":[{"allowReserved":false},{}]}`,
			"allowReserved: false\nencoding:\n    a:\n        allowReserved: false\nitemEncoding:\n    allowReserved: false\nprefixEncoding:\n    - allowReserved: false\n    - {}\n"},
		{"missing", `{}`, false, false, `{}`, "{}\n"},
		{"missing beside an extension", `{"x-a":1}`, false, false, `{"x-a":1}`, "x-a: 1\n"},
		{"null", `{"allowReserved":null}`, false, false, `{}`, "{}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var generic map[string]any
			require.NoError(t, json.Unmarshal([]byte(tt.json), &generic))
			var fromMap, fromJSON, fromYAML Encoding
			fromMap.decodeFromMap(generic)
			require.NoError(t, json.Unmarshal([]byte(tt.json), &fromJSON))
			require.NoError(t, yaml.Unmarshal([]byte(tt.json), &fromYAML))

			for decoder, e := range map[string]*Encoding{"map": &fromMap, "JSON": &fromJSON, "YAML": &fromYAML} {
				assert.Equal(t, tt.written, e.HasAllowReserved(), decoder)
				assert.Equal(t, tt.isTrue, e.AllowReserved, decoder)
				assert.Equal(t, tt.written, e.DeepCopy().HasAllowReserved(), decoder)
				assert.True(t, equalEncoding(e, e.DeepCopy()), decoder)

				asYAML, err := yaml.Marshal(e)
				require.NoError(t, err)
				assert.Equal(t, tt.wantYAML, string(asYAML), decoder)
				var again Encoding
				require.NoError(t, yaml.Unmarshal(asYAML, &again))
				assert.True(t, equalEncoding(e, &again), "%s, through YAML", decoder)

				asJSON, err := json.Marshal(e)
				require.NoError(t, err)
				assert.Equal(t, tt.wantJSON, string(asJSON), decoder)
				again = Encoding{}
				require.NoError(t, json.Unmarshal(asJSON, &again))
				assert.True(t, equalEncoding(e, &again), "%s, through JSON", decoder)
			}
		})
	}

	t.Run("decoding again forgets the earlier value", func(t *testing.T) {
		for _, text := range []string{`{}`, `{"allowReserved": null}`, `{"allowReserved": true}`} {
			e := Encoding{AllowReservedFalse: true}
			require.NoError(t, json.Unmarshal([]byte(text), &e))
			assert.False(t, e.AllowReservedFalse, "JSON %s", text)

			e = Encoding{AllowReservedFalse: true}
			require.NoError(t, yaml.Unmarshal([]byte(text), &e))
			assert.False(t, e.AllowReservedFalse, "YAML %s", text)
		}
	})
	t.Run("a value of another type is not false", func(t *testing.T) {
		var e Encoding
		e.decodeFromMap(map[string]any{"allowReserved": 0})
		assert.False(t, e.HasAllowReserved())

		require.Error(t, json.Unmarshal([]byte(`{"allowReserved": 5}`), &e))
		require.Error(t, yaml.Unmarshal([]byte(`allowReserved: 5`), &e))
	})
	t.Run("a merged false is written", func(t *testing.T) {
		var encodings map[string]*Encoding
		require.NoError(t, yaml.Unmarshal([]byte(`
a: &a {allowReserved: false}
b: {<<: *a, style: form}
c: *a
`), &encodings))
		for name, e := range encodings {
			assert.True(t, e.HasAllowReserved(), name)
		}
	})
	t.Run("a written false is not a missing one", func(t *testing.T) {
		assert.False(t, equalEncoding(&Encoding{AllowReservedFalse: true}, &Encoding{}))
		assert.False(t, equalEncoding(&Encoding{AllowReservedFalse: true}, &Encoding{AllowReserved: true}))
		assert.True(t, equalEncoding(&Encoding{AllowReservedFalse: true}, &Encoding{AllowReservedFalse: true}))
		assert.True(t, equalEncoding(&Encoding{AllowReserved: true, AllowReservedFalse: true}, &Encoding{AllowReserved: true}))
	})
	t.Run("true wins over the flag", func(t *testing.T) {
		for _, e := range []*Encoding{
			{AllowReserved: true, AllowReservedFalse: true},
			{AllowReserved: true, AllowReservedFalse: true, Extra: map[string]any{"x-a": 1}},
		} {
			asJSON, err := json.Marshal(e)
			require.NoError(t, err)
			assert.Contains(t, string(asJSON), `"allowReserved":true`)
			asYAML, err := yaml.Marshal(e)
			require.NoError(t, err)
			assert.Contains(t, string(asYAML), "allowReserved: true\n")
		}
	})
	t.Run("a nil encoding", func(t *testing.T) {
		asYAML, err := yaml.Marshal(map[string]*Encoding{"a": nil})
		require.NoError(t, err)
		assert.Equal(t, "a: null\n", string(asYAML))

		value, err := (*Encoding)(nil).MarshalYAML()
		require.NoError(t, err)
		assert.Nil(t, value)
	})
}

// TestEncodingWithAllowReservedWrittenHasTheSameTags checks that the type written for an
// encoding with `allowReserved: false` writes every other field as Encoding does.
func TestEncodingWithAllowReservedWrittenHasTheSameTags(t *testing.T) {
	want, got := reflect.TypeFor[Encoding](), reflect.TypeOf((&Encoding{}).withAllowReservedWritten()).Elem()
	require.Equal(t, want.NumField(), got.NumField())
	for i := range want.NumField() {
		tag := string(want.Field(i).Tag)
		if want.Field(i).Name == "AllowReserved" {
			tag = strings.ReplaceAll(tag, ",omitempty", "")
		}
		assert.Equal(t, tag, string(got.Field(i).Tag), want.Field(i).Name)
	}
}

// A direct YAML decode of an encoding stays inside the one decoder, so the library
// still refuses an anchor that holds itself and a document that expands too many
// aliases.
func TestEncodingYAMLDecodeKeepsTheLibraryGuards(t *testing.T) {
	t.Run("an anchor that holds itself", func(t *testing.T) {
		for _, target := range []any{&Encoding{}, &map[string]*Encoding{}} {
			err := yaml.Unmarshal([]byte(`&a
style: form
itemEncoding: *a
`), target)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "contains itself")
		}
	})
	t.Run("too many aliases", func(t *testing.T) {
		var doc strings.Builder
		doc.WriteString("e0: &e0 {style: form}\n")
		for level := 1; level <= 6; level++ {
			fmt.Fprintf(&doc, "e%d: &e%d\n  encoding:\n", level, level)
			for k := range 10 {
				fmt.Fprintf(&doc, "    k%d: *e%d\n", k, level-1)
			}
		}
		var out map[string]*Encoding
		err := yaml.Unmarshal([]byte(doc.String()), &out)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "excessive aliasing")
	})
}

// A decoder told to refuse unknown fields still reads an encoding: the second read
// names one field and has to let the others by.
func TestEncodingYAMLDecodeWithKnownFields(t *testing.T) {
	for _, tt := range []struct {
		name, src string
		want      Encoding
	}{
		{"no allowReserved", `contentType: text/plain
`, Encoding{ContentType: "text/plain"}},
		{"allowReserved false", `contentType: text/plain
allowReserved: false
`, Encoding{ContentType: "text/plain", AllowReservedFalse: true}},
		{"an extension", `x-a: 1
style: form
`, Encoding{Style: "form", Extra: map[string]any{"x-a": 1}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			decoder := yaml.NewDecoder(strings.NewReader(tt.src))
			decoder.KnownFields(true)
			var got Encoding
			require.NoError(t, decoder.Decode(&got))
			assert.Equal(t, tt.want, got)
		})
	}
}
