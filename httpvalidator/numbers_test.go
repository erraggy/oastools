package httpvalidator

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/erraggy/oastools/internal/equalutil"
	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 2^53, past which a float64 no longer holds every integer.
const two53 = 1 << 53

func floatPtr(f float64) *float64 { return &f }

// numberCase is a value, a schema and the messages validating the one against
// the other gives, at the path "v".
type numberCase struct {
	name   string
	value  any
	schema *parser.Schema
	want   []string
}

func checkNumberCases(t *testing.T, cases []numberCase) {
	t.Helper()
	v := NewSchemaValidator()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs := v.Validate(tc.value, tc.schema, "v")
			got := make([]string, 0, len(errs))
			for _, e := range errs {
				assert.Equal(t, "v", e.Path)
				got = append(got, e.Message)
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

// Each bound is compared without rounding, whatever Go type the value and the
// bound arrive as (#683).
func TestNumberBoundsAreExact(t *testing.T) {
	checkNumberCases(t, []numberCase{
		// float64 rounds 2^53+3 up to the minimum, 2^53+4.
		{"integer past 2^53 below a minimum it rounds onto", int64(two53 + 3),
			&parser.Schema{Minimum: floatPtr(two53 + 4)},
			[]string{"value 9007199254740995 is less than minimum 9.007199254740996e+15"}},
		// and 2^53+5 down to the maximum, 2^53+4.
		{"integer past 2^53 above a maximum it rounds onto", int64(two53 + 5),
			&parser.Schema{Maximum: floatPtr(two53 + 4)},
			[]string{"value 9007199254740997 exceeds maximum 9.007199254740996e+15"}},
		{"integer at 2^53 on its bounds", int64(two53),
			&parser.Schema{Minimum: floatPtr(two53), Maximum: floatPtr(two53)}, []string{}},
		{"integer at 2^53+1 between bounds float64 holds", int64(two53 + 1),
			&parser.Schema{Minimum: floatPtr(two53), Maximum: floatPtr(two53 + 2)}, []string{}},
		{"integer at 2^53+1 above an exclusive maximum of 2^53", int64(two53 + 1),
			&parser.Schema{Maximum: floatPtr(two53), ExclusiveMaximum: true},
			[]string{"value 9007199254740993 must be less than 9.007199254740992e+15"}},
		{"float64 just below 2^53", float64(two53 - 1),
			&parser.Schema{Minimum: floatPtr(two53)},
			[]string{"value 9.007199254740991e+15 is less than minimum 9.007199254740992e+15"}},
		{"negative integer past -2^53 above a maximum it rounds onto", int64(-two53 - 3),
			&parser.Schema{Maximum: floatPtr(-two53 - 4)},
			[]string{"value -9007199254740995 exceeds maximum -9.007199254740996e+15"}},
		{"negative float below a minimum", -0.5,
			&parser.Schema{Minimum: floatPtr(0)},
			[]string{"value -0.5 is less than minimum 0"}},
		{"zero on its bounds", 0.0,
			&parser.Schema{Minimum: floatPtr(0), Maximum: floatPtr(0)}, []string{}},
		{"negative zero is zero to an inclusive minimum", math.Copysign(0, -1),
			&parser.Schema{Minimum: floatPtr(0)}, []string{}},
		{"negative zero is not above an exclusive minimum of zero", math.Copysign(0, -1),
			&parser.Schema{Minimum: floatPtr(0), ExclusiveMinimum: true},
			[]string{"value -0 must be greater than 0"}},
		{"zero is not below an exclusive maximum of negative zero", 0.0,
			&parser.Schema{ExclusiveMaximum: math.Copysign(0, -1)},
			[]string{"value 0 must be less than -0"}},
		// The largest uint64 is 2^64-1, which float64 rounds to 2^64.
		{"largest uint64 below an exclusive maximum of 2^64", uint64(math.MaxUint64),
			&parser.Schema{ExclusiveMaximum: 18446744073709551616.0}, []string{}},
		{"largest uint64 below a minimum of 2^64", uint64(math.MaxUint64),
			&parser.Schema{Minimum: floatPtr(18446744073709551616.0)},
			[]string{"value 18446744073709551615 is less than minimum 1.8446744073709552e+19"}},
		{"smallest int64 on a minimum of -2^63", int64(math.MinInt64),
			&parser.Schema{Minimum: floatPtr(-9223372036854775808.0)}, []string{}},
		{"smallest int64 on an exclusive minimum of -2^63", int64(math.MinInt64),
			&parser.Schema{ExclusiveMinimum: -9223372036854775808.0},
			[]string{"value -9223372036854775808 must be greater than -9.223372036854776e+18"}},
		{"largest int64 below 2^63", int64(math.MaxInt64),
			&parser.Schema{ExclusiveMaximum: 9223372036854775808.0}, []string{}},
		{"float below a bound past every integer type", 1e300,
			&parser.Schema{Minimum: floatPtr(math.Nextafter(1e300, math.Inf(1)))},
			[]string{"value 1e+300 is less than minimum 1.0000000000000002e+300"}},
		{"integer below a bound past every integer type", int64(math.MaxInt64),
			&parser.Schema{Maximum: floatPtr(1e300)}, []string{}},
		// A Go-built schema may give an exclusive bound as an integer.
		{"float above an integer exclusive minimum past 2^53", float64(two53 + 2),
			&parser.Schema{ExclusiveMinimum: int64(two53 + 1)}, []string{}},
		{"float below an integer exclusive minimum past 2^53", float64(two53),
			&parser.Schema{ExclusiveMinimum: int64(two53 + 1)},
			[]string{"value 9.007199254740992e+15 must be greater than 9007199254740993"}},
		{"integer equal to an integer exclusive minimum past 2^53", int64(two53 + 1),
			&parser.Schema{ExclusiveMinimum: int64(two53 + 1)},
			[]string{"value 9007199254740993 must be greater than 9007199254740993"}},
		{"integer beside a uint64 exclusive maximum", int64(math.MaxInt64),
			&parser.Schema{ExclusiveMaximum: uint64(1 << 63)}, []string{}},
		{"float32 on a bound", float32(0.1),
			&parser.Schema{Maximum: floatPtr(0.1)},
			[]string{"value 0.1 exceeds maximum 0.1"}},
		// float64 rounds the int 2^53+1 down onto the maximum, 2^53.
		{"int past 2^53 above a maximum it rounds onto", int(two53 + 1),
			&parser.Schema{Maximum: floatPtr(two53)},
			[]string{"value 9007199254740993 exceeds maximum 9.007199254740992e+15"}},
		{"int below an int exclusive minimum", -3,
			&parser.Schema{ExclusiveMinimum: -2}, []string{"value -3 must be greater than -2"}},
		{"NaN is rejected by no bound", math.NaN(),
			&parser.Schema{Minimum: floatPtr(0), Maximum: floatPtr(0), ExclusiveMinimum: 1.0}, []string{}},
		{"a NaN bound rejects nothing", 5.0,
			&parser.Schema{Minimum: floatPtr(math.NaN()), ExclusiveMaximum: math.NaN()}, []string{}},
		{"an infinite value above a maximum", math.Inf(1),
			&parser.Schema{Maximum: floatPtr(math.MaxFloat64)},
			[]string{"value +Inf exceeds maximum 1.7976931348623157e+308"}},
	})
}

// requestNumberCase is a document, a request and the errors validating the
// request gives, as "path: message".
type requestNumberCase struct {
	name   string
	spec   string
	target string
	body   string
	want   []string
}

func checkRequestNumberCases(t *testing.T, cases []requestNumberCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := New(mustParse(t, tc.spec))
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			if tc.body != "" {
				req = httptest.NewRequest(http.MethodPost, tc.target, strings.NewReader(tc.body))
				req.Header.Set("Content-Type", "application/json")
			}
			result, err := v.ValidateRequest(req)
			require.NoError(t, err)
			got := make([]string, 0, len(result.Errors))
			for _, e := range result.Errors {
				got = append(got, e.Path+": "+e.Message)
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

// A query or path value arrives as text, so an integer past 2^53 is read
// exactly, and a body number is whatever the JSON decoder made of it.
func TestNumberBoundsFromRequests(t *testing.T) {
	checkRequestNumberCases(t, []requestNumberCase{
		{
			name: "query integer past 2^53 below a minimum float64 rounds it onto",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /n:
    get:
      parameters:
        - {name: v, in: query, schema: {type: integer, minimum: 9007199254740996}}
      responses: {"200": {description: ok}}
`,
			target: "/n?v=9007199254740995",
			want:   []string{"query.v: value 9007199254740995 is less than minimum 9.007199254740996e+15"},
		},
		{
			name: "path integer past 2^53 on an exclusive maximum",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /n/{v}:
    get:
      parameters:
        - {name: v, in: path, required: true, schema: {type: integer, exclusiveMaximum: 9007199254740994}}
      responses: {"200": {description: ok}}
`,
			target: "/n/9007199254740993",
			want:   []string{},
		},
		{
			name: "query negative integer at its minimum",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /n:
    get:
      parameters:
        - {name: v, in: query, schema: {type: integer, minimum: -10, maximum: -1}}
      responses: {"200": {description: ok}}
`,
			target: "/n?v=-10",
			want:   []string{},
		},
		{
			name: "query number written with an exponent",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /n:
    get:
      parameters:
        - {name: v, in: query, schema: {type: number, exclusiveMaximum: 1000}}
      responses: {"200": {description: ok}}
`,
			target: "/n?v=1e3",
			want:   []string{"query.v: value 1000 must be less than 1000"},
		},
		{
			name: "body integer written as 1e3 and 3.0",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /n:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: array
              items: {type: integer, minimum: 3, maximum: 999}
      responses: {"200": {description: ok}}
`,
			target: "/n",
			body:   `[1e3, 3.0, 2.0]`,
			want: []string{
				"requestBody[0]: value 1000 exceeds maximum 999",
				"requestBody[2]: value 2 is less than minimum 3",
			},
		},
		{
			name: "body negative zero against an exclusive minimum of zero",
			spec: `
openapi: 3.1.0
info: {title: t, version: "1"}
paths:
  /n:
    post:
      requestBody:
        content:
          application/json:
            schema: {type: number, exclusiveMinimum: 0}
      responses: {"200": {description: ok}}
`,
			target: "/n",
			body:   `-0`,
			want:   []string{"requestBody: value -0 must be greater than 0"},
		},
	})
}

// A number in range spells no message, so checking one against its bounds
// allocates nothing (#683).
func TestNumberInBoundsAllocatesNothing(t *testing.T) {
	v := NewSchemaValidator()
	schema := &parser.Schema{
		Type:             "number",
		Minimum:          floatPtr(0),
		Maximum:          floatPtr(1000),
		ExclusiveMaximum: 1000.0,
	}
	for _, value := range []any{42.5, int64(42), uint64(42)} {
		require.Empty(t, v.Validate(value, schema, "v"))
		allocs := testing.AllocsPerRun(100, func() {
			_ = v.Validate(value, schema, "v")
		})
		assert.Zero(t, allocs, "%T", value)
	}
}

// multipleOf reads a float as the shortest decimal that spells it, and a whole
// number at or past 2^53 by its exact binary value too. The decimal reading is
// worked out without big.Rat where a uint64 holds it (#683).
func TestMultipleOfIsExact(t *testing.T) {
	notMultiple := func(value, divisor string) []string {
		return []string{"value " + value + " is not a multiple of " + divisor}
	}
	multipleOf := func(d float64) *parser.Schema { return &parser.Schema{MultipleOf: floatPtr(d)} }
	checkNumberCases(t, []numberCase{
		// In float64, 19.99 / 0.01 is 1998.9999999999998, and
		// 1000000000000.0701 / 0.01 is the whole 100000000000007.
		{"decimal a float64 quotient misses", 19.99, multipleOf(0.01), []string{}},
		{"decimal a float64 quotient wrongly finds", 1000000000000.0701, multipleOf(0.01),
			notMultiple("1.0000000000000701e+12", "0.01")},
		{"0.3 of 0.1", 0.3, multipleOf(0.1), []string{}},
		{"divisor that is not an integer", 1.5, multipleOf(0.5), []string{}},
		{"value finer than the divisor", 1.25, multipleOf(0.5), notMultiple("1.25", "0.5")},
		{"tiny divisor", 0.0000003, multipleOf(1e-7), []string{}},
		{"negative integer", int64(-15), multipleOf(5), []string{}},
		{"negative decimal", -7.5, multipleOf(2.5), []string{}},
		{"negative decimal off the step", -7.4, multipleOf(2.5), notMultiple("-7.4", "2.5")},
		{"negative divisor", 6.0, multipleOf(-3), []string{}},
		{"zero", 0.0, multipleOf(0.01), []string{}},
		{"negative zero", math.Copysign(0, -1), multipleOf(0.01), []string{}},
		{"divisor larger than the value", int64(3), multipleOf(5), notMultiple("3", "5")},
		{"decimal divisor larger than the value", 0.005, multipleOf(0.01), notMultiple("0.005", "0.01")},
		{"integer past 2^53 of 2", int64(two53 + 1), multipleOf(2), notMultiple("9007199254740993", "2")},
		{"even integer past 2^53 of 2", int64(two53 + 2), multipleOf(2), []string{}},
		// float64 holds 2^53+3 as 2^53+4, which 4 divides.
		{"integer past 2^53 float64 would round onto a multiple", int64(two53 + 3), multipleOf(4),
			notMultiple("9007199254740995", "4")},
		{"largest uint64 of 5", uint64(math.MaxUint64), multipleOf(5), []string{}},
		{"largest uint64 of 2", uint64(math.MaxUint64), multipleOf(2), notMultiple("18446744073709551615", "2")},
		{"smallest int64 of 2", int64(math.MinInt64), multipleOf(2), []string{}},
		{"smallest int64 of 3", int64(math.MinInt64), multipleOf(3), notMultiple("-9223372036854775808", "3")},
		{"1e20 of 3", 1e20, multipleOf(3), notMultiple("1e+20", "3")},
		// 2^60 is spelled 1.152921504606847e+18, which 1024 does not divide,
		// while 2^60 itself is a multiple of 1024.
		{"whole float past 2^53 by its binary value", float64(1 << 60), multipleOf(1024), []string{}},
		{"divisor at 2^53", float64(1 << 54), multipleOf(two53), []string{}},
		{"divisor past every integer type", 1e300, multipleOf(1e300), []string{}},
		{"int of an integer divisor", 35, multipleOf(7), []string{}},
		{"integer of itself", int64(10), multipleOf(10), []string{}},
		{"integer zero", int64(0), multipleOf(10), []string{}},
		{"float zero of a larger divisor", 0.0, multipleOf(100), []string{}},
		// The divisor's spelling 1.152921504606847e+18 does not divide 2^61 or
		// 3*2^60, while 2^60 itself divides both.
		{"integer of a divisor past 2^53", int64(1 << 61), multipleOf(1 << 60), []string{}},
		{"uint64 of a divisor past 2^53", uint64(3 << 60), multipleOf(1 << 60), []string{}},
		// 2^55 is spelled 3.602879701896397e+16, which does not divide 2^56.
		{"integer of a divisor between 2^54 and 2^60", int64(1 << 56), multipleOf(1 << 55), []string{}},
		{"integer of a divisor past every integer type", int64(7), multipleOf(1e300),
			notMultiple("7", "1e+300")},
		{"largest uint64 of a divisor past it", uint64(math.MaxUint64), multipleOf(1e100),
			notMultiple("18446744073709551615", "1e+100")},
		{"infinite value", math.Inf(1), multipleOf(1), notMultiple("+Inf", "1")},
	})
}

// A query integer arrives as text and is read exactly, and a body number is
// the float64 the JSON decoder made of it.
func TestMultipleOfFromRequests(t *testing.T) {
	checkRequestNumberCases(t, []requestNumberCase{
		{
			// float64 rounds 2^53+1 to 2^53, which 3 does not divide.
			name: "query integer past 2^53",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /n:
    get:
      parameters:
        - {name: v, in: query, schema: {type: integer, multipleOf: 3}}
      responses: {"200": {description: ok}}
`,
			target: "/n?v=9007199254740993",
			want:   []string{},
		},
		{
			// The divisor, 2^60, is spelled 1.152921504606847e+18, which does
			// not divide 2^61.
			name: "query integer of a divisor past 2^53",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /n:
    get:
      parameters:
        - {name: v, in: query, schema: {type: integer, multipleOf: 1152921504606846976}}
      responses: {"200": {description: ok}}
`,
			target: "/n?v=2305843009213693952",
			want:   []string{},
		},
		{
			name: "query decimal",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /n:
    get:
      parameters:
        - {name: v, in: query, schema: {type: number, multipleOf: 0.01}}
      responses: {"200": {description: ok}}
`,
			target: "/n?v=19.99",
			want:   []string{},
		},
		{
			name: "body integers written as 1e3 and 3.0",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /n:
    post:
      requestBody:
        content:
          application/json:
            schema:
              type: array
              items: {type: integer, multipleOf: 3}
      responses: {"200": {description: ok}}
`,
			target: "/n",
			body:   `[1e3, 3.0, -9]`,
			want:   []string{"requestBody[0]: value 1000 is not a multiple of 3"},
		},
	})
}

// A multiple in range spells no message and reads both numbers into uint64
// values, so it allocates nothing (#683).
func TestMultipleOfAllocatesNothing(t *testing.T) {
	v := NewSchemaValidator()
	for _, tc := range []struct {
		value   any
		divisor float64
	}{
		{int64(1500), 5},
		{19.99, 0.01},
		{499.5, 0.5},
		{uint64(1 << 40), 1024},
	} {
		schema := &parser.Schema{Type: "number", MultipleOf: floatPtr(tc.divisor)}
		require.Empty(t, v.Validate(tc.value, schema, "v"))
		allocs := testing.AllocsPerRun(100, func() {
			_ = v.Validate(tc.value, schema, "v")
		})
		assert.Zero(t, allocs, "%v multipleOf %v", tc.value, tc.divisor)
	}
}

// uniqueItems compares numbers by value whatever Go type they arrive as, and
// keys those a float64 holds exactly by that float64 (#683).
func TestUniqueItemsComparesNumbersByValue(t *testing.T) {
	type count int
	for _, tc := range []struct {
		name string
		arr  []any
		dup  bool
	}{
		{"distinct numbers", []any{1.0, 2.0, int64(3), uint64(4)}, false},
		{"float and int64", []any{int64(1), 2.0, 1.0}, true},
		{"zero and negative zero", []any{0.0, math.Copysign(0, -1)}, true},
		{"int8 and float", []any{int8(3), 3.0}, true},
		{"named integer type and uint64", []any{count(7), uint64(7)}, true},
		{"float32 and float64 of the same value", []any{float32(0.5), 0.5}, true},
		{"float32 and float64 of different values", []any{float32(0.1), 0.1}, false},
		{"2^60 as int64 and float64", []any{int64(1 << 60), float64(1 << 60)}, true},
		{"integer past 2^53 and the float64 it rounds to", []any{int64(two53 + 1), float64(two53)}, false},
		{"integer past 2^53 as int64 and uint64", []any{int64(two53 + 1), uint64(two53 + 1)}, true},
		{"largest uint64 and 2^64", []any{uint64(math.MaxUint64), 18446744073709551616.0}, false},
		{"integers past 2^53 that differ only there", []any{int64(two53 + 1), int64(two53 + 3), uint64(two53 + 5)}, false},
		{"int past 2^53 and int64 of the same value", []any{int(two53 + 1), int64(two53 + 1)}, true},
		{"uint64 past the largest int64 and its float64", []any{uint64(1 << 63), float64(1 << 63)}, true},
		{"uint64 past the largest int64 and the float64 it rounds to", []any{uint64(1<<63 + 1), float64(1 << 63)}, false},
		{"uint64 past the largest int64 twice", []any{uint64(1<<63 + 1), 2.0, uint64(1<<63 + 1)}, true},
		{"json.Number twice", []any{json.Number("9007199254740993"), json.Number("9007199254740993")}, true},
		{"negative integers", []any{int64(-5), -5.0}, true},
		{"NaN twice", []any{math.NaN(), math.NaN()}, true},
		{"number and its spelling", []any{"1", 1.0}, false},
		{"arrays of the same numbers", []any{[]any{1.0, 2.0}, []any{int64(1), int64(2)}}, true},
		{"objects of the same number", []any{map[string]any{"a": 1.0}, map[string]any{"a": int64(1)}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.dup, hasDuplicates(tc.arr))
		})
	}
}

// A body array of numbers decodes each one to a float64, so 1e3 and 1000 are
// the same item.
func TestUniqueItemsFromRequests(t *testing.T) {
	checkRequestNumberCases(t, []requestNumberCase{
		{
			name: "body integers written two ways",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /n:
    post:
      requestBody:
        content:
          application/json:
            schema: {type: array, uniqueItems: true, items: {type: integer}}
      responses: {"200": {description: ok}}
`,
			target: "/n",
			body:   `[1e3, 7, 1000]`,
			want:   []string{"requestBody: array items must be unique"},
		},
		{
			name: "query integers past 2^53 a float64 would make equal",
			spec: `
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /n:
    get:
      parameters:
        - name: v
          in: query
          explode: false
          schema: {type: array, uniqueItems: true, items: {type: integer}}
      responses: {"200": {description: ok}}
`,
			target: "/n?v=9007199254740992,9007199254740993",
			want:   []string{},
		},
	})
}

// Checking 1000 distinct numbers for a duplicate costs only the growth of one
// map, not an allocation per number (#683).
func TestUniqueItemsOnNumbersAllocatesLittle(t *testing.T) {
	arr := make([]any, 1000)
	for i := range arr {
		arr[i] = float64(i) + 0.5
	}
	require.False(t, hasDuplicates(arr))
	allocs := testing.AllocsPerRun(20, func() {
		_ = hasDuplicates(arr)
	})
	assert.Less(t, allocs, 50.0)
}

// An integer no float64 holds is keyed once, by its exact spelling: checking
// such values for a duplicate costs each one its key and the map's copy of it,
// the first key of each half the buffer the others reuse, and the map its growth. The
// values are int64 past 2^53 and uint64 past the largest int64, as a query
// integer may decode to either.
func TestUniqueItemsPastTwo53KeysEachValueOnce(t *testing.T) {
	arr := make([]any, 100)
	keys := make([]string, len(arr))
	for i := range arr {
		if i < len(arr)/2 {
			arr[i] = int64(two53 + 1 + 2*i)
		} else {
			arr[i] = uint64(math.MaxInt64) + 2 + 2*uint64(i)
		}
		key, ok := equalutil.AppendJSONKey(nil, arr[i])
		require.True(t, ok)
		keys[i] = string(key)
	}
	require.False(t, hasDuplicates(arr))

	first := testing.AllocsPerRun(20, func() {
		buffer, _ := equalutil.AppendJSONKey(nil, arr[0])
		_, _ = equalutil.AppendJSONKey(buffer[:0], arr[len(arr)-1])
	})
	var key []byte
	keying := 0.0
	for _, v := range []any{arr[0], arr[len(arr)-1]} {
		keying = max(keying, testing.AllocsPerRun(20, func() {
			key, _ = equalutil.AppendJSONKey(key[:0], v)
		}))
	}
	growth := testing.AllocsPerRun(20, func() {
		seen := make(map[string]bool)
		for _, k := range keys {
			seen[k] = true
		}
	})
	allocs := testing.AllocsPerRun(20, func() {
		_ = hasDuplicates(arr)
	})
	assert.LessOrEqual(t, allocs, first+1+float64(len(arr)-1)*(keying+1)+growth)
}

// Each element of an array is reported at its own index, at any depth, and
// checking an element in range costs one allocation, the spelling of its path,
// besides the one buffer the array's paths are spelled in (#683).
func TestArrayItemPathsAndCost(t *testing.T) {
	v := NewSchemaValidator()
	schema := &parser.Schema{
		Type: "array",
		Items: &parser.Schema{
			Type:  "array",
			Items: &parser.Schema{Type: "number", Minimum: floatPtr(0), Maximum: floatPtr(1000)},
		},
	}
	errs := v.Validate([]any{[]any{1.0}, []any{2.0, -1.0}, []any{}, []any{3.0, 4.0, 5.0, 6.0, 7.0, 8.0, 9.0, 10.0, 11.0, 1001.0}}, schema, "body")
	paths := make([]string, 0, len(errs))
	for _, e := range errs {
		paths = append(paths, e.Path)
	}
	assert.Equal(t, []string{"body[1][1]", "body[3][9]"}, paths)

	flat := schema.Items.(*parser.Schema)
	empty := testing.AllocsPerRun(20, func() {
		_ = v.Validate([]any{}, flat, "body")
	})
	// The buffer holds the path, the brackets and the digits of the last index.
	// Each length is one byte past an allocation size class, so a buffer even
	// one byte short is replaced while the paths are spelled.
	for _, length := range []int{1, 10, 11, 100, 101, 1000} {
		for _, spelled := range []int{9, 17, 25, 33} {
			arr := make([]any, length)
			for i := range arr {
				arr[i] = float64(i) + 0.5
			}
			path := strings.Repeat("p", spelled-2-len(strconv.Itoa(length-1)))
			require.Empty(t, v.Validate(arr, flat, path))
			allocs := testing.AllocsPerRun(20, func() {
				_ = v.Validate(arr, flat, path)
			})
			assert.LessOrEqual(t, allocs, empty+1+float64(length), "%d elements, %d bytes", length, spelled)
		}
	}
}

// Deciding that a value is not a multiple allocates nothing where the decimal
// reading fits a uint64 (#683).
func TestNotAMultipleIsDecidedWithoutAllocating(t *testing.T) {
	for _, tc := range []struct {
		value   any
		divisor float64
	}{
		{int64(7), 5},
		{int64(-3), 2},
		{1.25, 0.5},
		{uint64(1001), 10},
	} {
		require.False(t, isMultipleOf(tc.value, tc.divisor))
		allocs := testing.AllocsPerRun(100, func() {
			_ = isMultipleOf(tc.value, tc.divisor)
		})
		assert.Zero(t, allocs, "%v multipleOf %v", tc.value, tc.divisor)
	}
}

// A json.Number, which a decoder told to use it gives, is validated as the
// number it spells.
func TestValidateReadsJSONNumber(t *testing.T) {
	v := NewSchemaValidator()
	schema := &parser.Schema{Type: "integer", Maximum: floatPtr(10), Enum: []any{7, 11}}
	assert.Empty(t, v.Validate(json.Number("7"), schema, "v"))
	assert.Len(t, v.Validate(json.Number("8"), schema, "v"), 1, "not in the enum")
	assert.Len(t, v.Validate(json.Number("11"), schema, "v"), 1, "above the maximum")
	assert.Len(t, v.Validate(json.Number("7"), &parser.Schema{Type: "string"}, "v"), 1, "not a string")
}

// A json.Number no Go number holds without turning a fraction into a whole
// number is refused, whatever the schema asks (the schema true too), and never
// read as the number it rounds to or as a string.
func TestJSONNumberThatCannotBeReadIsRefused(t *testing.T) {
	v := NewSchemaValidator()
	for _, text := range []string{"1.00000000000000000001", "0.99999999999999999999", "9007199254740993.5", "1e-400", "1e400", "abc"} {
		for name, schema := range map[string]*parser.Schema{
			"integer":     {Type: "integer"},
			"number":      {Type: "number"},
			"string":      {Type: "string"},
			"no type":     {},
			"maximum":     {Maximum: floatPtr(1)},
			"enum":        {Enum: []any{1, 0, "abc", text}},
			"multipleOf":  {MultipleOf: floatPtr(1)},
			"anyOf":       {AnyOf: []*parser.Schema{{Type: "string"}, {Type: "number"}}},
			"array items": {Type: "array", Items: &parser.Schema{}},
			"true":        parser.NewBoolSchema(true),
		} {
			var data any = json.Number(text)
			if name == "array items" {
				data = []any{data}
			}
			errs := v.Validate(data, schema, "v")
			if assert.NotEmpty(t, errs, "%s against %s", text, name) {
				assert.Contains(t, errs[0].Message, text, name)
			}
		}
	}

	// The text of a JSON value that is no number is named as that.
	for _, text := range []string{"null", "true", `"x"`, " 1 ", "{}", "abc", ""} {
		errs := v.Validate(json.Number(text), &parser.Schema{}, "v")
		require.Len(t, errs, 1, text)
		assert.Contains(t, errs[0].Message, "is not a JSON number", text)
	}

	redacting := NewRedactingSchemaValidator()
	for _, text := range []string{"1.00000000000000000001", "s3cret"} {
		errs := redacting.Validate(json.Number(text), &parser.Schema{Type: "integer"}, "v")
		require.Len(t, errs, 1)
		assert.NotContains(t, errs[0].Message, text)

		errs = redacting.Validate(map[string]any{"s3cret-key": []any{json.Number(text)}}, &parser.Schema{}, "v")
		require.Len(t, errs, 1)
		assert.Equal(t, "v", errs[0].Path, "a key of the data is not named either")
		assert.NotContains(t, errs[0].Message, text)
	}
}

// The refusal holds wherever in the data the number is, whether or not a schema
// reaches it, so no keyword answers for a value it could not read: a oneOf
// branch is not counted out by it, and two spellings of it are not two items.
func TestJSONNumberThatCannotBeReadIsRefusedAtAnyDepth(t *testing.T) {
	v := NewSchemaValidator()
	unread := json.Number("1.00000000000000000001")
	object := map[string]any{"b": []any{1, unread}, "a": 1, "c": json.Number("1e400")}
	number := &parser.Schema{Properties: map[string]*parser.Schema{"b": {Type: "array", Items: &parser.Schema{Type: "number"}}}}
	for name, schema := range map[string]*parser.Schema{
		"no keyword":           {},
		"true":                 parser.NewBoolSchema(true),
		"oneOf":                {OneOf: []*parser.Schema{number, {Type: "object"}}},
		"additionalProperties": {Type: "object", AdditionalProperties: &parser.Schema{}},
	} {
		for range 50 {
			errs := v.Validate(object, schema, "v")
			require.Len(t, errs, 1, name)
			assert.Equal(t, "v.b[1]", errs[0].Path, name)
			assert.Contains(t, errs[0].Message, string(unread), name)
		}
	}
	unique := &parser.Schema{Type: "array", UniqueItems: true}
	errs := v.Validate([]any{unread, json.Number("1.000000000000000000010")}, unique, "v")
	require.Len(t, errs, 1)
	assert.Equal(t, "v[0]", errs[0].Path)

	// A container of another type is looked through as well.
	for name, data := range map[string]any{
		"map of numbers":  map[string]json.Number{"a": "1.5", "b": unread},
		"slice of maps":   []map[string]any{{"b": unread}},
		"array of slices": [1][]json.Number{{"1", unread}},
	} {
		assert.Len(t, v.Validate(data, &parser.Schema{}, "v"), 1, name)
	}

	// Data that reaches itself by two ways, or shares one value many times
	// over, is looked through once.
	loop := []any{nil, nil, 1}
	loop[0], loop[1] = loop, loop
	assert.Empty(t, v.Validate(loop, &parser.Schema{}, "v"))
	var shared any = 1
	for range 200 {
		shared = []any{shared, shared}
	}
	assert.Empty(t, v.Validate(shared, &parser.Schema{}, "v"))

	assert.Empty(t, v.Validate(object, nil, "v"), "no schema is no validation")
	assert.Empty(t, v.Validate(map[string]any{"a": []any{json.Number("1.5"), json.Number("7")}}, &parser.Schema{}, "v"))
}

// A whole number written with a fraction or an exponent is the integer it
// names, exactly, where 64 bits hold it.
func TestJSONNumberWholeInAnySpellingIsExact(t *testing.T) {
	v := NewSchemaValidator()
	even := &parser.Schema{Type: "integer", MultipleOf: floatPtr(2)}
	for _, text := range []string{"9007199254740993", "9007199254740993.0", "9007199254740993e0", "900719925474099.3e1", "90071992547409930e-1"} {
		assert.Len(t, v.Validate(json.Number(text), even, "v"), 1, text)
		assert.Empty(t, v.Validate(json.Number(text), &parser.Schema{Enum: []any{uint64(9007199254740993)}}, "v"), text)
		assert.Len(t, v.Validate(json.Number(text), &parser.Schema{Enum: []any{uint64(9007199254740992)}}, "v"), 1, text)
	}
}

// An exclusive bound a schema built in Go holds as a json.Number with no reading
// decides nothing, so it is reported and not passed over.
func TestExclusiveBoundThatCannotBeReadIsReported(t *testing.T) {
	v := NewSchemaValidator()
	for _, text := range []string{"1.00000000000000000001", "1e400", "abc"} {
		bound := json.Number(text)
		for name, schema := range map[string]*parser.Schema{
			"exclusiveMaximum": {ExclusiveMaximum: bound},
			"exclusiveMinimum": {ExclusiveMinimum: bound},
		} {
			for _, value := range []any{2, 0.5, json.Number("-3")} {
				errs := v.Validate(value, schema, "v")
				require.Len(t, errs, 1, "%s %s", name, text)
				assert.Equal(t, name+" "+strconv.Quote(text)+" cannot be read as a number", errs[0].Message)
			}
			assert.Empty(t, v.Validate("a string", schema, "v"), "a bound says nothing of a string")
		}
	}
	// A composition reaches its verdict as if the bound were not written, and
	// the report comes through it at any depth. Only an anyOf branch that matches
	// with nothing left out drops it, since no reading of the bound changes that.
	unread := &parser.Schema{ExclusiveMaximum: json.Number("1e400")}
	message := `exclusiveMaximum "1e400" cannot be read as a number`
	for name, tt := range map[string]struct {
		schema *parser.Schema
		want   []string
	}{
		"oneOf, another branch matches": {
			&parser.Schema{OneOf: []*parser.Schema{unread, {}}},
			[]string{message, "value matches 2 oneOf schemas, expected exactly 1"},
		},
		"oneOf, no other branch matches": {
			&parser.Schema{OneOf: []*parser.Schema{unread, {Type: "string"}}},
			[]string{message},
		},
		"oneOf, its branch fails a bound that is read": {
			&parser.Schema{OneOf: []*parser.Schema{{Maximum: floatPtr(0), ExclusiveMaximum: json.Number("1e400")}, {}}},
			[]string{message},
		},
		"oneOf, two branches with it": {
			&parser.Schema{OneOf: []*parser.Schema{unread, unread}},
			[]string{message, "value matches 2 oneOf schemas, expected exactly 1"},
		},
		"anyOf, no other branch matches": {
			&parser.Schema{AnyOf: []*parser.Schema{unread, {Type: "string"}}},
			[]string{message},
		},
		"anyOf, a later branch matches whole": {
			&parser.Schema{AnyOf: []*parser.Schema{unread, {}}},
			[]string{},
		},
		"anyOf, an earlier branch matches whole": {
			&parser.Schema{AnyOf: []*parser.Schema{{}, unread}},
			[]string{},
		},
		"anyOf, two bounds and no branch whole": {
			&parser.Schema{AnyOf: []*parser.Schema{unread, {ExclusiveMinimum: json.Number("abc")}}},
			[]string{`exclusiveMaximum "1e400" cannot be read as a number`, `exclusiveMinimum "abc" cannot be read as a number`},
		},
		"anyOf, its branch fails a bound that is read": {
			&parser.Schema{AnyOf: []*parser.Schema{{Maximum: floatPtr(0), ExclusiveMaximum: json.Number("1e400")}}},
			[]string{message, "value does not match any of the anyOf schemas"},
		},
		"anyOf inside oneOf": {
			&parser.Schema{OneOf: []*parser.Schema{{AnyOf: []*parser.Schema{{Type: "string"}, unread}}, {Type: "string"}}},
			[]string{message},
		},
		"oneOf inside oneOf": {
			&parser.Schema{OneOf: []*parser.Schema{{OneOf: []*parser.Schema{unread, {}}}, {}}},
			[]string{message},
		},
		"oneOf inside anyOf": {
			&parser.Schema{AnyOf: []*parser.Schema{{OneOf: []*parser.Schema{unread, {}}}, {Type: "string"}}},
			[]string{message, "value does not match any of the anyOf schemas"},
		},
		"allOf and anyOf naming one bound": {
			&parser.Schema{AllOf: []*parser.Schema{unread}, AnyOf: []*parser.Schema{unread}},
			[]string{message},
		},
		"the schema and its allOf naming one bound": {
			&parser.Schema{ExclusiveMaximum: json.Number("1e400"), AllOf: []*parser.Schema{unread, unread}},
			[]string{message},
		},
		"allOf": {
			&parser.Schema{AllOf: []*parser.Schema{unread, {Type: "string"}}},
			[]string{"allOf[1] validation failed", message, "expected type string but got integer"},
		},
	} {
		errs := v.Validate(1, tt.schema, "v")
		messages := make([]string, 0, len(errs))
		for _, e := range errs {
			messages = append(messages, e.Message)
		}
		assert.Equal(t, tt.want, messages, name)
	}

	// One with a reading is the bound, exactly.
	past := &parser.Schema{ExclusiveMaximum: json.Number("9007199254740993.0")}
	assert.Empty(t, v.Validate(uint64(9007199254740992), past, "v"))
	assert.Len(t, v.Validate(uint64(9007199254740993), past, "v"), 1)
}

// A json.Number whose rounding keeps a fraction a fraction is the float64 a
// decoder gives for the same text.
func TestJSONNumberRoundedLikeADecoder(t *testing.T) {
	v := NewSchemaValidator()
	assert.Empty(t, v.Validate(json.Number("0.10000000000000001"), &parser.Schema{Type: "number", Enum: []any{0.1}}, "v"))
	assert.Empty(t, v.Validate(json.Number("1.000"), &parser.Schema{Type: "integer", Enum: []any{1}}, "v"))
	assert.Empty(t, v.Validate(json.Number("12345678901234567890123"), &parser.Schema{Type: "integer"}, "v"))
}

// The JSON number a decoder kept is one value with the same number held in
// another Go type, and not one with the string that spells it.
func TestJSONNumberAgainstEnumAndUniqueItems(t *testing.T) {
	v := NewSchemaValidator()
	unique := &parser.Schema{Type: "array", UniqueItems: true}
	assert.Empty(t, v.Validate(json.Number("1"), &parser.Schema{Enum: []any{1}}, "x"))
	assert.Len(t, v.Validate(json.Number("1"), &parser.Schema{Enum: []any{"1"}}, "x"), 1)
	assert.Empty(t, v.Validate([]any{json.Number("1"), "1"}, unique, "x"))
	assert.Len(t, v.Validate([]any{json.Number("1"), json.Number("1.0")}, unique, "x"), 1)
	assert.Empty(t, v.Validate(1, &parser.Schema{Enum: []any{json.Number("1")}}, "x"))
	assert.Empty(t, v.Validate(json.Number("1.5"), &parser.Schema{Type: "number"}, "x"))
	assert.Len(t, v.Validate(json.Number("1.5"), &parser.Schema{Type: "integer"}, "x"), 1)
}

// Deeply nested items are told apart by a key each. An item with no key would be
// compared with every other.
func TestUniqueItemsOfDeepValues(t *testing.T) {
	items := func(n int) []any {
		out := make([]any, n)
		for i := range out {
			var item any
			text := strings.Repeat("[", 1500) + strconv.Itoa(i) + strings.Repeat("]", 1500)
			require.NoError(t, json.Unmarshal([]byte(text), &item))
			out[i] = item
		}
		return out
	}
	arr := items(300)
	for _, item := range arr {
		_, ok := equalutil.AppendJSONKey(nil, item)
		require.True(t, ok)
	}
	assert.False(t, hasDuplicates(arr))
	assert.True(t, hasDuplicates(append(arr, items(1)...)))
}

// Every composition of allOf, anyOf and oneOf two deep over a schema with an
// exclusive bound is validated with the bound unread, admitting and rejecting.
// Unread, the verdict is the admitting one, and the bound is reported wherever
// the rejecting verdict differs, so no verdict rests on it unsaid.
func TestUnreadBoundIsReportedWhereverTheVerdictRestsOnIt(t *testing.T) {
	compositions := func(bound any) []*parser.Schema {
		level := []*parser.Schema{{ExclusiveMaximum: bound}, {}, {Type: "string"}, {Maximum: floatPtr(0)}}
		for range 2 {
			next := slices.Clone(level)
			for _, a := range level {
				for _, b := range level {
					next = append(next,
						&parser.Schema{AllOf: []*parser.Schema{a, b}},
						&parser.Schema{AnyOf: []*parser.Schema{a, b}},
						&parser.Schema{OneOf: []*parser.Schema{a, b}})
				}
			}
			level = next
		}
		return level
	}
	v := NewSchemaValidator()
	messages := func(schema *parser.Schema) (verdict []string, reported bool) {
		verdict = []string{}
		for _, e := range v.Validate(1, schema, "v") {
			if e.Severity == SeverityCritical {
				reported = true
			} else {
				verdict = append(verdict, e.Message)
			}
		}
		return verdict, reported
	}
	unread, admitting, rejecting := compositions(json.Number("1e400")), compositions(2.0), compositions(0.0)
	require.Greater(t, len(unread), 8000)
	for i := range unread {
		verdict, reported := messages(unread[i])
		admitted, _ := messages(admitting[i])
		require.Equal(t, admitted, verdict, "composition %d", i)
		if rejected, _ := messages(rejecting[i]); !reported {
			require.Equal(t, rejected, verdict, "composition %d names no bound", i)
		}
	}
}
