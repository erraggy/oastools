package generator

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPathTemplate(t *testing.T) {
	id, owner := pathParam{name: "id", varName: "id"}, pathParam{name: "owner-name", varName: "ownerName"}
	params := []pathParam{id, owner}
	for _, tc := range []struct {
		why, path, template string
		args                []pathParam
	}{
		{"one parameter", "/pets/{id}", "/pets/{id}", []pathParam{id}},
		{"the order declared, not of the path", "/o/{owner-name}/p/{id}", "/o/{owner-name}/p/{id}", []pathParam{id, owner}},
		{"a repeated placeholder has one argument", "/pets/{id}/copies/{id}", "/pets/{id}/copies/{id}", []pathParam{id}},
		{"only a declared {name} is a placeholder", "/x/{unknown}/{id", "/x/%7Bunknown%7D/%7Bid", nil},
		{"what a URL holds as written stays", "/a%20b/v1:x@(y)[z]?q='1'&r=~#f", "/a%20b/v1:x@(y)[z]?q='1'&r=~#f", nil},
		{"what it cannot hold is encoded", "/caf\u00e9 \"\n^/{id}", "/caf%C3%A9%20%22%0A%5E/{id}", []pathParam{id}},
		{"a percent sign alone is encoded", "/100%/%4/%{id}/%z2%2z%2f", "/100%25/%254/%25{id}/%25z2%252z%2f", []pathParam{id}},
	} {
		template, args := pathTemplate(tc.path, params)
		assert.Equal(t, tc.template, template, tc.why)
		assert.Equal(t, tc.args, args, tc.why)
	}
}

func TestWriteURLBuildingQuotesTheTemplate(t *testing.T) {
	var buf bytes.Buffer
	writeURLBuilding(&buf, "/p/{i\"d}/%q\nx", []pathParam{{name: "i\"d", varName: "id"}}, "*Pet")
	assert.Equal(t, `	path, err := c.requestPath("/p/{i\"d}/%25q%0Ax", "i\"d", id)
	if err != nil {
		return nil, err
	}
`, buf.String())

	buf.Reset()
	writeURLBuilding(&buf, "/{id}", []pathParam{{name: "id", varName: "id"}}, "Pet")
	assert.Contains(t, buf.String(), "return Pet{}, err")

	buf.Reset()
	writeURLBuilding(&buf, "/plain", nil, "*Pet")
	assert.Equal(t, "\tpath := \"/plain\"\n", buf.String())
}

func TestRequestPathIsWrittenWhereItIsCalled(t *testing.T) {
	for want, path := range map[bool]string{true: "/files/{name}", false: "/files"} {
		spec := `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  ` + path + `:
    get:
      operationId: getFile
      parameters:
        - {name: name, in: path, required: true, schema: {type: string}}
        - {name: q, in: query, schema: {type: string}}
      responses: {"204": {description: ok}}
`
		client := goFiles(generateFromSpec(t, spec, WithClient(true)))["client.go"]
		assert.Equal(t, want, strings.Contains(client, "c.requestPath("), path)
		assert.Equal(t, want, strings.Contains(client, "func (c *Client) requestPath("), path)
		assert.Equal(t, want, strings.Contains(client, "c.encodedBaseURL()+path"), path)
		assert.Equal(t, want, strings.Contains(client, "func (c *Client) encodedBaseURL("), path)
	}
}

// Two placeholders can match at one place, and the first declared is the one
// the method fills.
func TestPathTemplateFillsTheFirstDeclaredMatch(t *testing.T) {
	long, short := pathParam{name: "a}b", varName: "x"}, pathParam{name: "a", varName: "y"}
	template, args := pathTemplate("/n/{a}/{a}b}", []pathParam{long, short})
	assert.Equal(t, "/n/{a}/{a}b}", template)
	assert.Equal(t, []pathParam{long, short}, args)
}

const pathValueSpec3 = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /files/{name}:
    get:
      operationId: getFile
      tags: [files]
      parameters:
        - {name: name, in: path, required: true, schema: {type: string}}
      responses: {"204": {description: ok}}
  /files/{name}/notes:
    get:
      operationId: getNote
      tags: [notes]
      parameters:
        - {name: name, in: path, required: true, schema: {type: string}}
      responses:
        "200":
          description: ok
          content: {application/json: {schema: {$ref: '#/components/schemas/Note'}}}
  /a%20b/{unknown}/{base}.{ext}/{num}/{base}:
    get:
      operationId: getMany
      tags: [files]
      parameters:
        - {name: num, in: path, required: true, schema: {type: integer}}
        - {name: base, in: path, required: true, schema: {type: string}}
        - {name: ext, in: path, required: true, schema: {type: string}}
        - {name: q, in: query, schema: {type: string}}
      responses: {"204": {description: ok}}
components:
  schemas:
    Note: {type: object, properties: {text: {type: string}}}
`

const pathValueSpec2 = `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /files/{name}:
    get:
      operationId: getFile
      tags: [files]
      parameters:
        - {name: name, in: path, required: true, type: string}
      responses: {"204": {description: ok}}
  /files/{name}/notes:
    get:
      operationId: getNote
      tags: [notes]
      parameters:
        - {name: name, in: path, required: true, type: string}
      responses:
        "200":
          description: ok
          schema: {$ref: '#/definitions/Note'}
  /a%20b/{unknown}/{base}.{ext}/{num}/{base}:
    get:
      operationId: getMany
      tags: [files]
      parameters:
        - {name: num, in: path, required: true, type: integer}
        - {name: base, in: path, required: true, type: string}
        - {name: ext, in: path, required: true, type: string}
        - {name: q, in: query, type: string}
      responses: {"204": {description: ok}}
definitions:
  Note: {type: object, properties: {text: {type: string}}}
`

// pathValueClientTest runs beside a generated client. It calls the client
// against a server that records the request target as it was sent.
const pathValueClientTest = `package testapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPathValues(t *testing.T) {
	var target string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target = r.RequestURI
		_, _ = io.WriteString(w, "{}")
	}))
	defer server.Close()
	c, err := NewClient(server.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	for value, sent := range map[string]string{
		"7":           "7",
		"A-z_0.9~":    "A-z_0.9~",
		"../x":        "..%2Fx",
		"..\\x":       "..%5Cx",
		"a/b":         "a%2Fb",
		"a?b":         "a%3Fb",
		"a#b":         "a%23b",
		"a%2Fb":       "a%252Fb",
		"%2e%2e":      "%252e%252e",
		"a b+c":       "a%20b%2Bc",
		"a;b=c,d&e":   "a%3Bb%3Dc%2Cd%26e",
		"me@x:1":      "me%40x%3A1",
		"caf\u00e9":   "caf%C3%A9",
		"...":         "...",
		"..a":         "..a",
		"{name}":      "%7Bname%7D",
		"%v":          "%25v",
	} {
		if _, err := c.GetFile(ctx, value); err != nil {
			t.Errorf("GetFile(%q): %v", value, err)
		} else if want := "/v1/files/" + sent; target != want {
			t.Errorf("GetFile(%q) sent %s, want %s", value, target, want)
		}
		if _, err := c.GetNote(ctx, value); err != nil {
			t.Errorf("GetNote(%q): %v", value, err)
		} else if want := "/v1/files/" + sent + "/notes"; target != want {
			t.Errorf("GetNote(%q) sent %s, want %s", value, target, want)
		}
	}

	q := "x"
	if _, err := c.GetMany(ctx, 5, "..", "{num}", &GetManyParams{Q: &q}); err == nil {
		t.Error("a segment of two dots alone was sent")
	}
	if _, err := c.GetMany(ctx, 5, "a/b", "{num}", &GetManyParams{Q: &q}); err != nil {
		t.Error(err)
	} else if want := "/v1/a%20b/%7Bunknown%7D/a%2Fb.%7Bnum%7D/5/a%2Fb?q=x"; target != want {
		t.Errorf("GetMany sent %s, want %s", target, want)
	}

	// A path key can carry a query or a fragment.
	if path, err := c.requestPath("/x/{a}?b={b}#c", "a", "1/2", "b", "3&d=4/.."); err != nil || path != "/x/1%2F2?b=3%26d%3D4%2F..#c" {
		t.Errorf("made %s, %v", path, err)
	}
	if path, err := c.requestPath("/x/{a}#c", "a", "1"); err != nil || path != "/x/1#c" {
		t.Errorf("made %s, %v", path, err)
	}

	for _, template := range []string{"/x/{a}#c", "/x/{a}?c"} {
		if path, err := c.requestPath(template, "a", ".."); err == nil {
			t.Errorf("made %s", path)
		}
	}
	if path, err := c.requestPath("/x?p=a/{a}", "a", ".."); err != nil || path != "/x?p=a/.." {
		t.Errorf("made %s, %v", path, err)
	}

	for base, sent := range map[string]string{
		"/caf\u00e9":     "/caf%C3%A9/files/..%2Fx%28",
		"/caf%c3%a9":     "/caf%c3%a9/files/..%2Fx%28",
		"/a b(1)":        "/a%20b%281%29/files/..%2Fx%28",
		"/a(1)":          "/a(1)/files/..%2Fx%28",
		"/":              "/files/..%2Fx%28",
		"/?url=http://u": "/?url=http://u/files/..%2Fx%28",
	} {
		c, err := NewClient(server.URL + base)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.GetFile(ctx, "../x("); err != nil || target != sent {
			t.Errorf("GetFile under %s sent %s, %v, want %s", base, target, err, sent)
		}
	}

	target = ""
	for value, message := range map[string]string{
		"":   "path parameter \"name\" is empty",
		".":  "path parameters make a dot segment: \"/files/.\"",
		"..": "path parameters make a dot segment: \"/files/..\"",
	} {
		if _, err := c.GetFile(ctx, value); err == nil || err.Error() != message {
			t.Errorf("GetFile(%q) returned the error %v, want %s", value, err, message)
		}
		if _, err := c.GetNote(ctx, value); err == nil {
			t.Errorf("GetNote(%q) returned no error", value)
		}
	}
	if target != "" {
		t.Errorf("a refused value was sent: %s", target)
	}
}

func TestDotSegments(t *testing.T) {
	// Two values can make a dot segment that neither of them is.
	if path, err := new(Client).requestPath("/x/{a}{b}", "a", ".", "b", "."); err == nil {
		t.Errorf("made %s", path)
	}
	// A segment the document writes itself stands, and so does a dot beside text.
	if path, err := new(Client).requestPath("/./{a}.txt", "a", ".."); err != nil || path != "/./...txt" {
		t.Errorf("made %s, %v", path, err)
	}
	if path, err := new(Client).requestPath("/./{a}", "a", "."); err == nil {
		t.Errorf("made %s", path)
	}
}
`

func TestGeneratedClientEscapesPathValues(t *testing.T) {
	for name, tc := range map[string]struct {
		spec  string
		split bool
	}{
		"2.0":       {pathValueSpec2, false},
		"2.0 split": {pathValueSpec2, true},
		"3.0":       {pathValueSpec3, false},
		"3.0 split": {pathValueSpec3, true},
		"3.2":       {strings.Replace(pathValueSpec3, "3.0.3", "3.2.0", 1), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tc.spec)))
			require.NoError(t, err)
			require.Empty(t, parsed.Errors)
			opts := []Option{WithParsed(*parsed), WithPackageName("testapi"), WithClient(true), WithTypes(true)}
			if tc.split {
				opts = append(opts, WithMaxOperationsPerFile(1), WithSplitByTag(true))
			}
			result, err := GenerateWithOptions(opts...)
			require.NoError(t, err)
			require.Equal(t, tc.split, result.GetFile("client_notes.go") != nil)

			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(testModuleGoMod), 0o600))
			for file, content := range goFiles(result) {
				require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600))
			}
			require.NoError(t, os.WriteFile(filepath.Join(dir, "path_test.go"), []byte(pathValueClientTest), 0o600))
			goInModule(t, dir, "test", "./...")
		})
	}
}

// A path with many "{" and no matching "}" must not make reading it quadratic:
// the spec controls the path.
func TestPathTemplateIsLinearOnUnmatchedBraces(t *testing.T) {
	path := "/" + strings.Repeat("{", 3_000_000) + "x"
	params := []pathParam{{name: "id", varName: "id"}}

	done := make(chan struct{})
	go func() { pathTemplate(path, params); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.Fail(t, "too slow", "reading a 3,000,000 brace path took over 2s")
	}
}
