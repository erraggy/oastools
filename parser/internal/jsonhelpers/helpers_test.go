package jsonhelpers

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMarshalWithExtras(t *testing.T) {
	t.Run("without extras", func(t *testing.T) {
		base := map[string]any{
			"name":  "test",
			"value": 42,
		}
		data, err := MarshalWithExtras(base, nil)
		require.NoError(t, err)

		var result map[string]any
		err = json.Unmarshal(data, &result)
		require.NoError(t, err)

		assert.Equal(t, "test", result["name"])
		assert.Equal(t, float64(42), result["value"])
		assert.Len(t, result, 2)
	})

	t.Run("with extras", func(t *testing.T) {
		base := map[string]any{
			"name": "test",
		}
		extras := map[string]any{
			"x-custom": "value",
			"x-count":  10,
		}
		data, err := MarshalWithExtras(base, extras)
		require.NoError(t, err)

		var result map[string]any
		err = json.Unmarshal(data, &result)
		require.NoError(t, err)

		assert.Equal(t, "test", result["name"])
		assert.Equal(t, "value", result["x-custom"])
		assert.Equal(t, float64(10), result["x-count"])
		assert.Len(t, result, 3)
	})

	t.Run("extras override base", func(t *testing.T) {
		base := map[string]any{
			"name": "original",
		}
		extras := map[string]any{
			"name": "overridden",
		}
		data, err := MarshalWithExtras(base, extras)
		require.NoError(t, err)

		var result map[string]any
		err = json.Unmarshal(data, &result)
		require.NoError(t, err)

		assert.Equal(t, "overridden", result["name"])
	})

	t.Run("empty base and extras", func(t *testing.T) {
		data, err := MarshalWithExtras(map[string]any{}, nil)
		require.NoError(t, err)
		assert.Equal(t, "{}", string(data))
	})
}

func TestSetIfNotEmpty(t *testing.T) {
	t.Run("non-empty string", func(t *testing.T) {
		m := map[string]any{}
		SetIfNotEmpty(m, "name", "test")
		assert.Equal(t, "test", m["name"])
	})

	t.Run("empty string", func(t *testing.T) {
		m := map[string]any{}
		SetIfNotEmpty(m, "name", "")
		assert.NotContains(t, m, "name")
	})
}

func TestSetIfNotNil(t *testing.T) {
	t.Run("non-nil value", func(t *testing.T) {
		m := map[string]any{}
		SetIfNotNil(m, "field", "value")
		assert.Equal(t, "value", m["field"])
	})

	t.Run("nil value", func(t *testing.T) {
		m := map[string]any{}
		SetIfNotNil(m, "field", nil)
		assert.NotContains(t, m, "field")
	})

	t.Run("zero value is not nil", func(t *testing.T) {
		m := map[string]any{}
		SetIfNotNil(m, "field", 0)
		assert.Equal(t, 0, m["field"])
	})

	// Typed nil edge cases - these are wrapped in any and are NOT equal to nil
	t.Run("typed nil pointer", func(t *testing.T) {
		m := map[string]any{}
		var nilPtr *int = nil
		SetIfNotNil(m, "ptr", nilPtr)
		assert.NotContains(t, m, "ptr", "typed nil pointer should not be added")
	})

	t.Run("typed nil slice", func(t *testing.T) {
		m := map[string]any{}
		var nilSlice []string = nil
		SetIfNotNil(m, "slice", nilSlice)
		assert.NotContains(t, m, "slice", "typed nil slice should not be added")
	})

	t.Run("typed nil map", func(t *testing.T) {
		m := map[string]any{}
		var nilMap map[string]int = nil
		SetIfNotNil(m, "map", nilMap)
		assert.NotContains(t, m, "map", "typed nil map should not be added")
	})

	t.Run("typed nil chan", func(t *testing.T) {
		m := map[string]any{}
		var nilChan chan int = nil
		SetIfNotNil(m, "chan", nilChan)
		assert.NotContains(t, m, "chan", "typed nil channel should not be added")
	})

	t.Run("typed nil func", func(t *testing.T) {
		m := map[string]any{}
		var nilFunc func() = nil
		SetIfNotNil(m, "func", nilFunc)
		assert.NotContains(t, m, "func", "typed nil function should not be added")
	})

	t.Run("typed nil interface", func(t *testing.T) {
		m := map[string]any{}
		var nilInterface error = nil
		SetIfNotNil(m, "iface", nilInterface)
		assert.NotContains(t, m, "iface", "typed nil interface should not be added")
	})

	// Non-nil typed values should still be added
	t.Run("non-nil pointer", func(t *testing.T) {
		m := map[string]any{}
		val := 42
		SetIfNotNil(m, "ptr", &val)
		assert.Contains(t, m, "ptr")
		assert.Equal(t, &val, m["ptr"])
	})

	t.Run("non-nil slice", func(t *testing.T) {
		m := map[string]any{}
		slice := []string{"a", "b"}
		SetIfNotNil(m, "slice", slice)
		assert.Contains(t, m, "slice")
		assert.Equal(t, []string{"a", "b"}, m["slice"])
	})

	t.Run("empty but non-nil slice", func(t *testing.T) {
		m := map[string]any{}
		slice := []string{}
		SetIfNotNil(m, "slice", slice)
		assert.Contains(t, m, "slice", "empty but allocated slice should be added")
	})
}

func TestSetIfTrue(t *testing.T) {
	t.Run("true value", func(t *testing.T) {
		m := map[string]any{}
		SetIfTrue(m, "flag", true)
		assert.Equal(t, true, m["flag"])
	})

	t.Run("false value", func(t *testing.T) {
		m := map[string]any{}
		SetIfTrue(m, "flag", false)
		assert.NotContains(t, m, "flag")
	})
}

// declaresNameAndValue is the key predicate of a type with the fields `name`,
// `value`, `desc`, `nested` and `tags`.
func declaresNameAndValue(key []byte) bool {
	switch string(key) {
	case "name", "value", "desc", "nested", "tags":
		return true
	}
	return false
}

func TestExtractUndeclared(t *testing.T) {
	tests := []struct {
		name string
		data string
		want map[string]any
	}{
		{"declared keys only", `{"name": "test", "value": 42}`, nil},
		{"extensions", `{"name": "test", "x-custom": "value", "x-count": 10}`, map[string]any{"x-custom": "value", "x-count": float64(10)}},
		{"a key the type has no field for", `{"name": "test", "unknown": [1], "Name": "other case"}`, map[string]any{"unknown": []any{float64(1)}, "Name": "other case"}},
		{"a key written with no value", `{"unknown": null}`, map[string]any{"unknown": nil}},
		{"nothing declared", `{"x-one": 1, "x-two": "two"}`, map[string]any{"x-one": float64(1), "x-two": "two"}},
		{"empty object", `{}`, nil},
		{"spaces and line ends", " {\n\t\"name\" : 1 ,\r\n \"value\":{ \"a\" : [ ] } }\n", nil},
		{"invalid JSON", `{invalid`, nil},
		{"cut short after a key", `{"name"`, nil},
		{"cut short inside a value", `{"name": {"a": [1, "b`, nil},
		{"not an object", `["x-custom"]`, nil},
		{"null", `null`, nil},
		{"an undeclared key in a string value", `{"desc": "the \"unknown\": key, and x-api-key"}`, nil},
		{"an undeclared key in a nested object", `{"nested": {"x-custom": true, "unknown": {"deeper": [{"unknown": 1}]}}}`, nil},
		{"an undeclared key in an array", `{"tags": ["x-custom-tag", {"unknown": "}"}, "]"]}`, nil},
		{"brackets and quotes inside strings", `{"desc": "}{][\\", "name": "\\\"", "unknown": 1}`, map[string]any{"unknown": float64(1)}},
		{"declared and nested undeclared", `{"x-top": true, "nested": {"x-nested": false}}`, map[string]any{"x-top": true}},
		{"the shortest extension name", `{"x-": "empty extension name"}`, map[string]any{"x-": "empty extension name"}},
		{"a value with structure", `{"x-config": {"nested": {"deep": true}, "array": [1, 2, 3]}}`, map[string]any{"x-config": map[string]any{"nested": map[string]any{"deep": true}, "array": []any{float64(1), float64(2), float64(3)}}}},
		{"an escape in an undeclared key", `{"\u0078-custom": "escaped x"}`, map[string]any{"x-custom": "escaped x"}},
		{"an escape in a declared key", `{"n\u0061me": "escaped a"}`, nil},
		{"an escape in a value", `{"desc": "\u0078-api-key is required"}`, nil},
		{"numbers, booleans and null as values", `{"name": -1.5e3, "value": true, "desc": null, "unknown": false}`, map[string]any{"unknown": false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, ExtractUndeclared([]byte(tt.data), declaresNameAndValue))
		})
	}
}

// The scan that decides whether to decode must never miss an undeclared key, so
// it is held to the decode over objects built from every pairing of key and value
// shape.
func TestExtractUndeclaredScanAgreesWithDecoding(t *testing.T) {
	keys := []string{`"name"`, `"unknown"`, `"x-a"`, `"n\u0061me"`, `"a\"b"`, `""`}
	values := []string{`1`, `-2.5e-3`, `"s"`, `"}"`, `"\\"`, `"a\"]"`, `null`, `true`, `[]`, `{}`, `[{"unknown":["]"]}]`, `{"unknown":{"name":"}"}}`}
	for _, first := range keys {
		for _, second := range keys {
			for _, value := range values {
				data := []byte("{" + first + ":" + value + " , " + second + " : " + value + "}")
				var decoded map[string]any
				require.NoError(t, json.Unmarshal(data, &decoded), string(data))
				var want map[string]any
				for k, v := range decoded {
					if !declaresNameAndValue([]byte(k)) {
						if want == nil {
							want = map[string]any{}
						}
						want[k] = v
					}
				}
				assert.Equal(t, want, ExtractUndeclared(data, declaresNameAndValue), string(data))
			}
		}
	}
}

// The scan answers false only for an object whose keys are all declared, which
// is what spares the common object a decode, and true for whatever it does not
// read.
func TestMayHoldUndeclaredKey(t *testing.T) {
	for data, want := range map[string]bool{
		`{}`:          false,
		` { } `:       false,
		`{"name": 1}`: false,
		"{\"name\"\r\n:\t1 ,\r\"value\" : [ { \"unknown\" : \"}\" } ] }": false,
		`{"name": "a\\", "value": "\"]"}`:                                false,
		`{"desc": {"a": "\\\""}, "tags": []}`:                            false,
		`"name"`:                                                         false,
		`[{"unknown": 1}]`:                                               false,
		`{"unknown": 1}`:                                                 true,
		`{"name": 1, "x-a": 2}`:                                          true,
		`{"n\u0061me": 1}`:                                               true,
		`{"name" 1}`:                                                     true,
		`{"name"`:                                                        true,
		`{name: 1}`:                                                      true,
		`{"name": 1`:                                                     true,
	} {
		assert.Equal(t, want, mayHoldUndeclaredKey([]byte(data), declaresNameAndValue), data)
	}
}

// Integration test: Round-trip through MarshalWithExtras and ExtractUndeclared
func TestMarshalUnmarshalRoundTrip(t *testing.T) {
	extra := map[string]any{
		"x-custom": "value",
		"x-count":  10,
	}

	base := map[string]any{
		"name":  "test",
		"count": 42,
	}
	data, err := MarshalWithExtras(base, extra)
	require.NoError(t, err)

	var temp map[string]any
	require.NoError(t, json.Unmarshal(data, &temp))
	assert.Equal(t, "test", temp["name"])
	assert.Equal(t, float64(42), temp["count"])

	got := ExtractUndeclared(data, declaresOperationKeys)
	require.NotNil(t, got)
	assert.Len(t, got, 2, "name and count are declared")
	assert.Equal(t, "value", got["x-custom"])
	// Extension values that were ints become float64 after the JSON round-trip
	assert.Equal(t, float64(10), got["x-count"])
}

// declaresOperationKeys is the key predicate of a type with the fields the
// objects below use.
func declaresOperationKeys(key []byte) bool {
	switch string(key) {
	case "name", "count", "operationId", "summary", "description", "tags", "parameters", "responses":
		return true
	}
	return false
}

// BenchmarkExtractUndeclared_NoExtensions benchmarks the common case, an object
// holding declared keys only, which the key scan answers without decoding.
func BenchmarkExtractUndeclared_NoExtensions(b *testing.B) {
	// Typical OpenAPI Operation object without extensions
	data := []byte(`{
		"operationId": "createPaymentIntent",
		"summary": "Creates a PaymentIntent object",
		"description": "After the PaymentIntent is created, attach a payment method.",
		"tags": ["Payment Intents"],
		"parameters": [
			{"name": "amount", "in": "body", "required": true},
			{"name": "currency", "in": "body", "required": true}
		],
		"responses": {
			"200": {"description": "Returns the PaymentIntent object"},
			"400": {"description": "Bad Request"}
		}
	}`)

	b.ReportAllocs()
	for b.Loop() {
		ExtractUndeclared(data, declaresOperationKeys)
	}
}

// BenchmarkExtractUndeclared_WithExtensions benchmarks an object that has
// extensions, which is decoded once the key scan finds the first.
func BenchmarkExtractUndeclared_WithExtensions(b *testing.B) {
	data := []byte(`{
		"operationId": "createPaymentIntent",
		"summary": "Creates a PaymentIntent object",
		"x-stripe-resource": "payment_intent",
		"x-expandable-fields": ["customer", "invoice"],
		"x-rate-limit": 100,
		"parameters": [{"name": "amount", "in": "body"}],
		"responses": {"200": {"description": "Success"}}
	}`)

	b.ReportAllocs()
	for b.Loop() {
		ExtractUndeclared(data, declaresOperationKeys)
	}
}

// BenchmarkExtractUndeclared_ExtensionTextInAValue benchmarks an object whose
// only "x- is inside a string value, which the key scan passes over.
func BenchmarkExtractUndeclared_ExtensionTextInAValue(b *testing.B) {
	data := []byte(`{
		"operationId": "getUsers",
		"description": "Use the x-api-key header for authentication",
		"responses": {"200": {"description": "Success"}}
	}`)

	b.ReportAllocs()
	for b.Loop() {
		ExtractUndeclared(data, declaresOperationKeys)
	}
}

// A value that cannot be decoded into a float64 does not cost the other keys.
func TestExtractUndeclaredKeepsKeysBesideANumberOutOfRange(t *testing.T) {
	extra := ExtractUndeclared([]byte(`{"name": "n", "limit": 1e400, "label": "kept", "within": {"a": [1e400, 2]}}`), declaresNameAndValue)
	assert.Equal(t, map[string]any{
		"limit":  json.Number("1e400"),
		"label":  "kept",
		"within": map[string]any{"a": []any{json.Number("1e400"), json.Number("2")}},
	}, extra)
}

// The scan reads an object whose keys are written plainly, and leaves one it
// cannot read to the decoder.
func TestScanUndeclared(t *testing.T) {
	tests := []struct {
		data string
		want map[string]any
		ok   bool
	}{
		{`{"name": 1, "unknown": {"a": [1, "}"]}, "x-a": "s" , "value": 2}`, map[string]any{"unknown": map[string]any{"a": []any{1.0, "}"}}, "x-a": "s"}, true},
		{"{ \"unknown\"\r\n:\t-2.5e-3 }", map[string]any{"unknown": -2.5e-3}, true},
		{`{"unknown": 1, "unknown": 2}`, map[string]any{"unknown": 2.0}, true},
		{`{"unknown": null, "": true}`, map[string]any{"unknown": nil, "": true}, true},
		{`{"name": 1}`, nil, true},
		{`{"n\u0061me": 1, "unknown": 2}`, nil, false},
		{`{"unknown": 1, "a\"b": 2}`, nil, false},
		{`{"unknown" 1}`, nil, false},
		{`{"unknown":}`, nil, false},
		{`{"unknown": 1`, nil, false},
		{`[1]`, nil, false},
		{"{\"x-\xff\": 1}", nil, false},
	}
	for _, tt := range tests {
		extra, ok := scanUndeclared([]byte(tt.data), declaresNameAndValue)
		assert.Equal(t, tt.ok, ok, tt.data)
		assert.Equal(t, tt.want, extra, tt.data)
	}
}

// An object nested in itself is read without copying what each level holds:
// the bytes allocated grow with the document, where copying each level's
// members grows with the square of its depth.
func TestExtractUndeclaredDoesNotCopyNestedObjects(t *testing.T) {
	const depth = 2000
	data := []byte(strings.Repeat(`{"unknown":1,"nested":`, depth) + `{}` + strings.Repeat(`}`, depth))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	at := data
	for range depth {
		require.Equal(t, map[string]any{"unknown": 1.0}, ExtractUndeclared(at, declaresNameAndValue))
		at = at[len(`{"unknown":1,"nested":`) : len(at)-1]
	}
	runtime.ReadMemStats(&after)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(4<<20), "bytes allocated at depth %d", depth)
}
