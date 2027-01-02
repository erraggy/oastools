package generator

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/erraggy/oastools/parser"
	"github.com/stretchr/testify/require"
)

const responseBodySpec3 = `
openapi: 3.0.3
info: {title: T, version: "1"}
paths:
  /note:
    get:
      operationId: getNote
      responses:
        "200": {description: the note, content: {text/plain: {schema: {type: string}}}}
  /item:
    get:
      operationId: getItem
      responses:
        "200": {description: ok, content: {application/json: {schema: {$ref: '#/components/schemas/Item'}}}}
components:
  schemas:
    Item: {type: object, properties: {name: {type: string}}}
`

const responseBodySpec2 = `
swagger: "2.0"
info: {title: T, version: "1"}
paths:
  /note:
    get:
      operationId: getNote
      responses: {"200": {description: the note}}
  /item:
    get:
      operationId: getItem
      produces: [application/json]
      responses:
        "200": {description: ok, schema: {$ref: '#/definitions/Item'}}
definitions:
  Item: {type: object, properties: {name: {type: string}}}
`

// responseBodyClientTest runs beside a generated client. Its transport records
// whether the body of the last response was closed.
const responseBodyClientTest = `package testapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type body struct {
	io.Reader
	closed bool
}

func (b *body) Read(p []byte) (int, error) {
	if b.closed {
		return 0, errors.New("read on closed body")
	}
	return b.Reader.Read(p)
}

func (b *body) Close() error {
	b.closed = true
	return nil
}

type transport struct {
	status int
	last   *body
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.last = &body{Reader: strings.NewReader("{\"name\": \"milk\"}")}
	return &http.Response{StatusCode: t.status, Header: http.Header{}, Body: t.last, Request: req}, nil
}

func TestResponseBody(t *testing.T) {
	sent := &transport{status: 200}
	c, err := NewClient("http://example.com", WithHTTPClient(&http.Client{Transport: sent}))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	resp, err := c.GetNote(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := io.ReadAll(resp.Body); err != nil || string(text) != "{\"name\": \"milk\"}" {
		t.Errorf("the caller read %q, %v", text, err)
	}

	item, err := c.GetItem(ctx)
	if err != nil || item.Name == nil || *item.Name != "milk" {
		t.Errorf("decoded %v, %v", item, err)
	}
	if !sent.last.closed {
		t.Error("the body of a decoded response was left open")
	}

	sent.status = 404
	var failed *APIError
	if resp, err := c.GetNote(ctx); resp != nil || !errors.As(err, &failed) || !strings.Contains(string(failed.Body), "milk") {
		t.Errorf("an error response gave %v, %v", resp, err)
	}
	if !sent.last.closed {
		t.Error("the body of an error response was left open")
	}
}
`

// A client method that returns the response leaves its body open for the caller,
// and closes the body of every response it does not return.
func TestGeneratedClientLeavesAReturnedBodyOpen(t *testing.T) {
	for name, spec := range map[string]string{"2.0": responseBodySpec2, "3.0": responseBodySpec3} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(spec)))
			require.NoError(t, err)
			require.Empty(t, parsed.Errors)
			result, err := GenerateWithOptions(WithParsed(*parsed), WithPackageName("testapi"), WithClient(true), WithTypes(true))
			require.NoError(t, err)

			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(testModuleGoMod), 0o600))
			for file, content := range goFiles(result) {
				require.NoError(t, os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600))
			}
			require.NoError(t, os.WriteFile(filepath.Join(dir, "body_test.go"), []byte(responseBodyClientTest), 0o600))
			goInModule(t, dir, "test", "./...")
		})
	}
}
