package parser

import (
	"encoding/json"
	"testing"
)

// A root extension must not move the declared root keys into alphabetical
// order. See issue #779.
func TestRootExtensionKeepsDeclaredKeyOrder(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			"oas2",
			"swagger: \"2.0\"\ninfo: {title: t, version: \"1\"}\npaths: {}\nx-a: 1\n",
			`{"swagger":"2.0","info":{"title":"t","version":"1"},"paths":{},"x-a":1}`,
		},
		{
			"oas3",
			"openapi: 3.0.3\ninfo: {title: t, version: \"1\"}\npaths: {}\nx-a: 1\n",
			`{"openapi":"3.0.3","info":{"title":"t","version":"1"},"paths":{},"x-a":1}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, err := ParseWithOptions(WithBytes([]byte(tc.src)))
			if err != nil {
				t.Fatal(err)
			}
			out, err := json.Marshal(r.Document)
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != tc.want {
				t.Errorf("got  %s\nwant %s", out, tc.want)
			}
		})
	}
}
