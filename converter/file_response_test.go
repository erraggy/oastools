package converter

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/erraggy/oastools/parser"
)

const fileResponseYAML = `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
schemes: [https]
paths:
  /report:
    get:
      produces: [text/csv, application/pdf]
      responses:
        "200":
          description: ok
          schema:
            type: file
            title: Report
            description: The report
            x-origin: export
        default:
          description: a page describing the error
          schema: {type: file}
  /shared:
    get:
      produces: [text/csv]
      responses:
        "200": {$ref: "#/responses/Shared"}
responses:
  Shared:
    description: ok
    schema: {type: file}
`

const fileResponseJSON = `{
  "swagger": "2.0",
  "info": {"title": "t", "version": "1"},
  "host": "api.example.com",
  "schemes": ["https"],
  "paths": {
    "/report": {
      "get": {
        "produces": ["text/csv", "application/pdf"],
        "responses": {
          "200": {
            "description": "ok",
            "schema": {
              "type": "file",
              "title": "Report",
              "description": "The report",
              "x-origin": "export"
            }
          },
          "default": {
            "description": "a page describing the error",
            "schema": {"type": "file"}
          }
        }
      }
    },
    "/shared": {
      "get": {
        "produces": ["text/csv"],
        "responses": {
          "200": {"$ref": "#/responses/Shared"}
        }
      }
    }
  },
  "responses": {
    "Shared": {
      "description": "ok",
      "schema": {"type": "file"}
    }
  }
}`

var binaryString = map[string]any{"type": "string", "format": "binary"}

// OAS 2.0 lets the root type of a response schema be file, which no OAS 3.x
// version defines.
func TestFileResponseBecomesBinaryString(t *testing.T) {
	for format, source := range map[string]string{"yaml": fileResponseYAML, "json": fileResponseJSON} {
		for _, target := range []string{"3.0.3", "3.1.0", "3.2.0"} {
			t.Run(format+" to "+target, func(t *testing.T) {
				result := convertSpec(t, source, target)

				responses := []string{"paths", "/report", "get", "responses"}
				for _, mediaType := range []string{"text/csv", "application/pdf"} {
					assertValueAt(t, result.Document, map[string]any{
						"type": "string", "format": "binary",
						"title": "Report", "description": "The report", "x-origin": "export",
					}, append(responses, "200", "content", mediaType, "schema")...)
					assertValueAt(t, result.Document, binaryString,
						append(responses, "default", "content", mediaType, "schema")...)
				}
				assertValueAt(t, result.Document, map[string]any{"$ref": "#/components/responses/Shared"},
					"paths", "/shared", "get", "responses", "200")
				assertValueAt(t, result.Document, binaryString,
					"components", "responses", "Shared", "content", "application/json", "schema")

				assert.Empty(t, result.Issues, "a file form parameter is converted with no issue, and so is a response")
				assert.Empty(t, validateConverted(t, result).Errors)
			})
		}
	}
}

func TestFileResponseMatchesFileFormParameter(t *testing.T) {
	const source = `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /copy:
    post:
      consumes: [multipart/form-data]
      produces: [application/pdf]
      parameters:
        - {name: upload, in: formData, type: file, format: pdf, description: A document}
      responses:
        "200":
          description: ok
          schema: {type: file, format: pdf, description: A document}
`
	for _, target := range []string{"3.0.3", "3.1.0", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			doc, ok := convertSpec(t, source, target).Document.(*parser.OAS3Document)
			require.True(t, ok)
			post := doc.Paths["/copy"].Post
			sent := post.RequestBody.Content["multipart/form-data"].Schema.Properties["upload"]
			received := post.Responses.Codes["200"].Content["application/pdf"].Schema
			require.NotNil(t, sent)
			require.NotNil(t, received)
			assert.Equal(t, "string", received.Type)
			assert.Equal(t, "binary", received.Format)
			assert.True(t, sent.Equals(received), "sent %+v, received %+v", sent, received)
		})
	}
}

func TestNullableFileResponse(t *testing.T) {
	const source = `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /report:
    get:
      produces: [text/csv]
      responses:
        "200":
          description: ok
          schema: {type: file, x-nullable: true}
`
	tests := map[string]map[string]any{
		"3.0.3": {"type": "string", "format": "binary", "nullable": true},
		"3.1.0": {"type": []any{"string", "null"}, "format": "binary"},
		"3.2.0": {"type": []any{"string", "null"}, "format": "binary"},
	}
	for target, want := range tests {
		t.Run(target, func(t *testing.T) {
			result := convertSpec(t, source, target)
			assertValueAt(t, result.Document, want,
				"paths", "/report", "get", "responses", "200", "content", "text/csv", "schema")
			assert.Empty(t, validateConverted(t, result).Errors)
		})
	}
}

// A $ref into the response schema has to follow it to the media type.
func TestRefToFileResponseSchema(t *testing.T) {
	const source = `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /report:
    get:
      produces: [text/csv]
      responses:
        "200":
          description: ok
          schema: {type: file}
  /copy:
    get:
      produces: [text/csv]
      responses:
        "200":
          description: ok
          schema: {$ref: "#/paths/~1report/get/responses/200/schema"}
`
	for _, target := range []string{"3.0.3", "3.1.0", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			result := convertSpec(t, source, target)
			assertValueAt(t, result.Document, binaryString,
				"paths", "/report", "get", "responses", "200", "content", "text/csv", "schema")
			assertValueAt(t, result.Document,
				map[string]any{"$ref": "#/paths/~1report/get/responses/200/content/text~1csv/schema"},
				"paths", "/copy", "get", "responses", "200", "content", "text/csv", "schema")
			assert.Empty(t, validateConverted(t, result).Errors)
		})
	}
}

// OAS 2.0 ignores a type beside a $ref, so there is no file to convert, and what
// is reported as dropped is what the document wrote.
func TestFileBesideRefInResponse(t *testing.T) {
	const source = `swagger: "2.0"
info: {title: t, version: "1"}
paths:
  /pet:
    get:
      produces: [application/json]
      responses:
        "200":
          description: ok
          schema: {$ref: "#/definitions/Pet", type: file}
definitions:
  Pet: {type: object}
`
	result := convertSpec(t, source, "3.1.0")
	assertValueAt(t, result.Document, map[string]any{"$ref": "#/components/schemas/Pet"},
		"paths", "/pet", "get", "responses", "200", "content", "application/json", "schema")
	at := "paths./pet.get.responses.200.schema"
	assert.Len(t, reportsAt(result, at+".type"), 1)
	assert.Empty(t, reportsAt(result, at+".format"))
}

func TestFileResponseLeavesSourceUnchanged(t *testing.T) {
	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(fileResponseYAML)))
	require.NoError(t, err)
	before, err := yaml.Marshal(parsed.Document)
	require.NoError(t, err)

	result, err := New().ConvertParsed(*parsed, "3.0.3")
	require.NoError(t, err)
	doc, ok := result.Document.(*parser.OAS3Document)
	require.True(t, ok)
	doc.Paths["/report"].Get.Responses.Codes["200"].Content["text/csv"].Schema.Extra["x-origin"] = "changed"

	after, err := yaml.Marshal(parsed.Document)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after))
	written, err := json.Marshal(doc.Paths["/report"].Get.Responses.Codes["200"].Content["application/pdf"].Schema)
	require.NoError(t, err)
	assert.Contains(t, string(written), `"x-origin":"export"`, "each media type has a schema of its own")
}

// fileFormatYAML writes a format other than binary beside type: file at every
// position OAS 2.0 allows a file.
const fileFormatYAML = `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
schemes: [https]
paths:
  /operation:
    post:
      consumes: [multipart/form-data]
      produces: [text/csv, application/pdf]
      parameters:
        - {name: own, in: formData, type: file, format: pdf}
      responses:
        "200":
          description: ok
          schema: {type: file, format: csv}
        default:
          description: a page describing the error
          schema: {type: file, format: html}
  /pathItem:
    parameters:
      - {name: inherited, in: formData, type: file, format: png}
    post:
      consumes: [multipart/form-data]
      responses:
        "204": {description: stored}
  /shared:
    post:
      consumes: [multipart/form-data]
      parameters:
        - {$ref: "#/parameters/Upload"}
      responses:
        "200": {$ref: "#/responses/Shared"}
parameters:
  Upload: {name: upload, in: formData, type: file, format: zip}
responses:
  Shared:
    description: ok
    schema: {type: file, format: xml}
`

const fileFormatJSON = `{
  "swagger": "2.0",
  "info": {"title": "t", "version": "1"},
  "host": "api.example.com",
  "schemes": ["https"],
  "paths": {
    "/operation": {
      "post": {
        "consumes": ["multipart/form-data"],
        "produces": ["text/csv", "application/pdf"],
        "parameters": [
          {"name": "own", "in": "formData", "type": "file", "format": "pdf"}
        ],
        "responses": {
          "200": {
            "description": "ok",
            "schema": {"type": "file", "format": "csv"}
          },
          "default": {
            "description": "a page describing the error",
            "schema": {"type": "file", "format": "html"}
          }
        }
      }
    },
    "/pathItem": {
      "parameters": [
        {"name": "inherited", "in": "formData", "type": "file", "format": "png"}
      ],
      "post": {
        "consumes": ["multipart/form-data"],
        "responses": {
          "204": {"description": "stored"}
        }
      }
    },
    "/shared": {
      "post": {
        "consumes": ["multipart/form-data"],
        "parameters": [
          {"$ref": "#/parameters/Upload"}
        ],
        "responses": {
          "200": {"$ref": "#/responses/Shared"}
        }
      }
    }
  },
  "parameters": {
    "Upload": {"name": "upload", "in": "formData", "type": "file", "format": "zip"}
  },
  "responses": {
    "Shared": {
      "description": "ok",
      "schema": {"type": "file", "format": "xml"}
    }
  }
}`

func TestFormatReplacedOnFileIsReported(t *testing.T) {
	for format, source := range map[string]string{"yaml": fileFormatYAML, "json": fileFormatJSON} {
		for _, target := range []string{"3.0.3", "3.1.0", "3.2.0"} {
			t.Run(format+" to "+target, func(t *testing.T) {
				replaced := func(path, format string) ConversionIssue {
					return ConversionIssue{
						Path:     path,
						Message:  "'format: " + format + "' replaced by 'format: binary'",
						Severity: SeverityInfo,
						Context:  "OAS " + target + " has no type 'file': it is written as 'type: string' with 'format: binary'",
					}
				}
				want := []ConversionIssue{
					replaced("components.responses.Shared.schema", "xml"),
					{
						Path:     "parameters.Upload",
						Message:  "formData parameter definition has no OAS 3.x component; it is written into each request body that uses it",
						Severity: SeverityInfo,
						Context:  "OAS 3.x describes form fields as properties of a request body schema",
					},
					replaced("paths./operation.post.requestBody.properties.own", "pdf"),
					replaced("paths./operation.post.responses.200.schema", "csv"),
					replaced("paths./operation.post.responses.default.schema", "html"),
					replaced("paths./pathItem.post.requestBody.properties.inherited", "png"),
					replaced("paths./shared.post.requestBody.properties.upload", "zip"),
				}

				// Paths and status codes are ranged in map order, so one run proves
				// nothing about the order of the issues.
				for range 50 {
					require.Equal(t, want, convertSpec(t, source, target).Issues)
				}

				result := convertSpec(t, source, target)
				form := []string{"requestBody", "content", "multipart/form-data", "schema", "properties"}
				for path, name := range map[string]string{"/operation": "own", "/pathItem": "inherited", "/shared": "upload"} {
					at := append([]string{"paths", path, "post"}, form...)
					assertValueAt(t, result.Document, binaryString, append(at, name)...)
				}
				for _, code := range []string{"200", "default"} {
					for _, mediaType := range []string{"text/csv", "application/pdf"} {
						assertValueAt(t, result.Document, binaryString,
							"paths", "/operation", "post", "responses", code, "content", mediaType, "schema")
					}
				}
				assertValueAt(t, result.Document, binaryString,
					"components", "responses", "Shared", "content", "application/json", "schema")
				assert.Empty(t, validateConverted(t, result).Errors)
			})
		}
	}
}

// A file with no format, or with the one the output has, loses nothing, and
// neither does a value that is no file.
func TestFileWithNoFormatToReplaceIsNotReported(t *testing.T) {
	const source = `swagger: "2.0"
info: {title: t, version: "1"}
host: api.example.com
schemes: [https]
paths:
  /copy:
    post:
      consumes: [multipart/form-data]
      produces: [application/pdf]
      parameters:
        - {name: plain, in: formData, type: file}
        - {name: binary, in: formData, type: file, format: binary}
        - {name: text, in: formData, type: string, format: pdf}
      responses:
        "200":
          description: ok
          schema: {type: file}
        "201":
          description: ok
          schema: {type: file, format: binary}
        "202":
          description: ok
          schema: {type: string, format: pdf}
`
	text := map[string]any{"type": "string", "format": "pdf"}
	for _, target := range []string{"3.0.3", "3.1.0", "3.2.0"} {
		t.Run(target, func(t *testing.T) {
			result := convertSpec(t, source, target)
			assert.Empty(t, result.Issues)
			for name, want := range map[string]any{"plain": binaryString, "binary": binaryString, "text": text} {
				assertValueAt(t, result.Document, want, "paths", "/copy", "post", "requestBody", "content",
					"multipart/form-data", "schema", "properties", name)
			}
			for code, want := range map[string]any{"200": binaryString, "201": binaryString, "202": text} {
				assertValueAt(t, result.Document, want, "paths", "/copy", "post", "responses", code, "content",
					"application/pdf", "schema")
			}
		})
	}
}
