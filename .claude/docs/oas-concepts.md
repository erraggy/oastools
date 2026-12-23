# OpenAPI Specification Concepts

## Supported Versions

- **OAS 2.0** (Swagger): https://spec.openapis.org/oas/v2.0.html
- **OAS 3.0.x**: https://spec.openapis.org/oas/v3.0.0.html through v3.0.4
- **OAS 3.1.x**: https://spec.openapis.org/oas/v3.1.0.html through v3.1.2
- **OAS 3.2.x**: https://spec.openapis.org/oas/v3.2.0.html through v3.2.1

All OAS versions utilize **JSON Schema Specification Draft 2020-12**: https://www.ietf.org/archive/id/draft-bhutton-json-schema-01.html

## OAS Version Evolution

### OAS 2.0 (Swagger) → OAS 3.0

- **Servers**: `host`, `basePath`, and `schemes` → unified `servers` array with URL templates
- **Components**: `definitions`, `parameters`, `responses`, `securityDefinitions` → `components.*`
- **Request Bodies**: `consumes` + body parameter → `requestBody.content` with media types
- **Response Bodies**: `produces` + schema → `responses.*.content` with media types
- **Security**: `securityDefinitions` → `components.securitySchemes` with flows restructuring
- **New Features**: Links, callbacks, and more flexible parameter serialization

### OAS 3.0 → OAS 3.1

- **JSON Schema Alignment**: OAS 3.1 fully aligns with JSON Schema Draft 2020-12
- **Type Arrays**: `type` can be a string or array (e.g., `type: ["string", "null"]`)
- **Nullable Handling**: There is no `nullable` keyword; `"null"` in `type` replaces it (`type: ["string", "null"]`). In OAS 3.0 `nullable` works only beside a `type` in the same schema, `type` is a single string, and null alone is `enum: [null]`
- **Webhooks**: New top-level `webhooks` object for event-driven APIs
- **License**: Added `identifier` field to license object

### OAS 3.2.0 → OAS 3.2.1

3.2.1 is a patch release: no fields were added. To see what changed, diff the Markdown source
(`versions/3.2.0.md` against `versions/3.2.1.md` in OAI/OpenAPI-Specification), which gives a
line diff the rendered page cannot. The published HTML is the authoritative text, so settle any
disagreement between the two there. The release notes overstate the changes. The JSON Schemas
are not in that repository's tag; they are published at `spec.openapis.org/oas/3.2/schema/`
(latest `2026-11-12`, dialect `2026-02-26`) and carry rules the prose does not.

Enforced:

- **Cookie `explode: false` is invalid** (both `style: form` and `style: cookie`), because the
  Cookie header forbids the commas it would produce. `validateCookieExplode` gates it on 3.2.1,
  and `converter.detectOAS321Constraints` warns when an upgrade produces it
- **A template variable never matches a value containing `/`**: `httpvalidator` path matching
- **Schema-only rules, new in the published 3.2 schema**: a path parameter `name` has no braces,
  `additionalOperations` keys are RFC 9110 tokens, and a discriminator requires `propertyName`
  (stated by every 3.x version's prose, and previously accepted by `validator` in all of them)

Deliberately not enforced:

- **`form` with `explode: true` for arrays and objects in an Encoding Object.** The 3.2.1 release
  notes list it as prohibited, but the specification text does not say so, and its own Style
  Examples table shows `form`, `explode: true` as valid output. Enforcing it would reject
  documents the normative text accepts
- **The `encoding.contentType` ABNF** (`media-range *( "," OWS media-range )`). It carries no
  MUST, and the published schema dropped its `format: media-range` assertion in the same
  release, so a check would be stricter than the schema
- **The default dialect URI**, now `https://spec.openapis.org/oas/3.2/dialect/YYYY-MM-DD` rather
  than `.../3.1/dialect/base`. `joiner` compares `jsonSchemaDialect` and `converter/dialect.go` reads
  it and `$schema` for what a keyword beside a `$ref` does
- **`prefixEncoding` / `itemEncoding` entries with no matching item** are ignored by the
  specification, and need the data instance to check

Citations stay on the patch-numbered `v3.2.x.html` URLs: the plain `v3.2.html` serves whichever
patch is newest, so a citation there would change under the rule it names.

## Version-Specific Features

**OAS 2.0 Only:**

- `collectionFormat`, single `host`/`basePath`/`schemes`, bare-string `discriminator`

**OAS 3.0+ Only:**

- `requestBody`, `callbacks`, `links`, cookie parameters, `servers` array, TRACE method, `discriminator` object with `propertyName`/`mapping`

**OAS 3.1+ Only:**

- `webhooks`, JSON Schema 2020-12 alignment, `type` as array, `license.identifier`

**Fixed fields OAS 3.2 added over 3.1.1** (not an exhaustive 3.2 changelog — 3.2
also adjusted serialization behavior such as `allowReserved` applicability):

- OpenAPI `$self`; Components `mediaTypes`; Path Item `query`, `additionalOperations`
- Tag `summary`, `parent`, `kind`; Server `name`; Response `summary`
- Media Type `itemSchema`, `itemEncoding`, `prefixEncoding`
- Encoding `encoding`, `itemEncoding`, `prefixEncoding`
- Example `dataValue`, `serializedValue`
- Security Scheme `deprecated`, `oauth2MetadataUrl`; OAuth Flows `deviceAuthorization`;
  OAuth Flow `deviceAuthorizationUrl`
- Discriminator `defaultMapping`; XML `nodeType`; Parameter `in: "querystring"`

Since v1.59.0 the validator **errors** on any of these in a document declaring a
version below 3.2, so a test fixture using one must declare `3.2.0`.

**JSON Schema 2020-12 Keywords (OAS 3.1+):**

- `unevaluatedProperties`, `unevaluatedItems` - strict validation of uncovered properties/items
- `contentEncoding`, `contentMediaType`, `contentSchema` - encoded content validation

## Critical Type System Considerations

### interface{} Fields

Several OAS 3.1+ fields use `interface{}` to support multiple types. Always use type assertions:

```go
if typeStr, ok := schema.Type.(string); ok {
    // Handle string type
} else if typeArr, ok := schema.Type.([]string); ok {
    // Handle array type
}
```

### Pointer vs Value Types

- `OAS3Document.Servers` uses `[]*parser.Server` (slice of pointers)
- Always use `&parser.Server{...}` for pointer semantics
- This pattern applies to other nested structures to avoid unexpected mutations

## Common Pitfalls and Solutions

1. **Assuming schema.Type is always a string** - Use type assertions and handle both string and []string cases
2. **Creating value slices instead of pointer slices** - Check parser types and use `&Type{...}` syntax
3. **Forgetting to track conversion issues** - Add issues for every lossy conversion or unsupported feature
4. **Mutating source documents** - Always deep copy before modification using generated `DeepCopy()` methods (e.g., `doc.DeepCopy()`). Never use JSON marshal/unmarshal — it loses `interface{}` type distinctions and drops `json:"-"` fields
5. **Not handling operation-level consumes/produces** - Check operation-level first, then fall back to document-level
6. **Ignoring version-specific features during conversion** - Explicitly check and warn about features that don't convert
7. **Assuming `Schema.Discriminator` implies OAS 3.x** - A hand-built OAS 2.0 fixture must set `Discriminator.StringForm: true`, or the validator rejects it as the 3.0+ object form. Likewise, assuming `schema.Items` may be a `map[string]any` — every parser decode path promotes it to `*parser.Schema`
8. **Confusing Version (string) with OASVersion (enum)** - `ParseResult` has TWO version fields:
   - `Version` (string): The literal version string from the document (e.g., `"3.0.3"`, `"2.0"`)
   - `OASVersion` (parser.OASVersion enum): Our canonical enum for each published spec version

### OASVersion Constants

See `parser/versions.go`:

- `OASVersion20` - OpenAPI 2.0 (Swagger)
- `OASVersion300`, `OASVersion301`, `OASVersion302`, `OASVersion303`, `OASVersion304` - OpenAPI 3.0.x
- `OASVersion310`, `OASVersion311`, `OASVersion312` - OpenAPI 3.1.x
- `OASVersion320`, `OASVersion321` - OpenAPI 3.2.x

### ParseResult in Tests

**ALWAYS set both fields when constructing ParseResult:**

```go
parseResult := parser.ParseResult{
    Version:    "3.0.0",               // String from document
    OASVersion: parser.OASVersion300,  // Our enum - REQUIRED for validation
    Document:   &parser.OAS3Document{...},
}
```

The validator uses `OASVersion` to determine which validation rules to apply. Setting only `Version` will cause "unsupported OAS version: unknown" errors.
