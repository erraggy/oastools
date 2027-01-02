// Package converter provides version conversion for OpenAPI Specification documents.
//
// The converter supports OAS 2.0 ↔ OAS 3.x conversions, performing best-effort
// conversion with detailed issue tracking. Features converted include servers,
// schemas, parameters, security schemes, and request/response bodies. The converter
// preserves the input file format (JSON or YAML) in the ConversionResult.SourceFormat
// field, allowing tools to maintain format consistency when writing output.
//
// # Quick Start
//
// Convert a file using functional options:
//
//	result, err := converter.ConvertWithOptions(
//		converter.WithFilePath("swagger.yaml"),
//		converter.WithTargetVersion("3.0.3"),
//	)
//	if err != nil {
//		log.Fatal(err)
//	}
//	if result.HasCriticalIssues() {
//		fmt.Printf("%d critical issue(s)\n", result.CriticalCount)
//	}
//
// Or use a reusable Converter instance:
//
//	c := converter.New()
//	c.StrictMode = false
//	result1, _ := c.Convert("api1.yaml", "3.0.3")
//	result2, _ := c.Convert("api2.yaml", "3.0.3")
//
// # Conversion Issues
//
// The converter tracks three severity levels: Info (conversion choices), Warning
// (lossy conversions), and Critical (features that cannot be converted). Some
// OAS 3.x features (webhooks, callbacks, links, TRACE method) cannot convert to
// OAS 2.0. Additionally, OAS 3.x schema keywords that lack OAS 2.0 equivalents
// (if/then/else, prefixItems, contains, propertyNames) are detected and emit
// warnings during downgrade. See the examples in example_test.go for handling
// issues. A document gives the same issues in the same order on every run,
// though it holds its components, paths and properties in maps.
//
// The author of a document chooses how many issues it has, so a result keeps the
// first 100,000 in its order, and at most about 64 MiB of text, and counts the
// rest in OmittedIssues (see WithMaxIssues and WithMaxIssueBytes). InfoCount,
// WarningCount, CriticalCount and Success speak of every issue found.
//
// # A Limit on the Converted Document
//
// Where the target version has no way to refer to something, a conversion writes
// it out at each use: OAS 2.0 has no component headers, and OAS 3.x repeats a
// schema for each media type of an OAS 2.0 produces list. The author of a
// document chooses how large that something is and how often it is used, so a
// conversion that comes to too much is refused before it writes that much. The
// limit is the largest of 64 MiB, 32 times the size of the source, and 8 times
// the size of the document as it is held in memory, which resolving $refs makes
// larger than its source, the last being at most 768 times the source. The error matches [oaserrors.ErrResourceLimit]. WithMaxOutputBytes
// sets another limit, and a negative number is none. The limit is on the
// conversion: what a post-conversion overlay adds afterwards is not held to it.
//
// # Security Schemes OAS 2.0 Cannot Define
//
// Converting to OAS 2.0 drops four kinds of scheme, each reported as critical:
// http with a scheme other than basic, openIdConnect, mutualTLS, and an apiKey
// in a cookie. A security requirement naming one is kept as written and
// reported as critical at its own path, at the root and on each operation, so
// the output fails validation: removing the requirement, or a name from it,
// would change what a server enforces. The same is said of any other name the
// output has no definition for, such as one the source declares no scheme for.
//
//	security: [{bearer: []}]   # kept; critical at security[0].bearer
//	components:
//	  securitySchemes:
//	    bearer: {type: http, scheme: bearer}   # dropped; critical
//
// OAS 2.0 names a scheme only by its key. A security scheme written as a $ref
// is written as a copy of the scheme it names, under its own name, and the same
// rule applies to it. An OAS 3.2 requirement naming by URI a scheme the output
// defines is written with that scheme's name, as info, and one whose URI names
// anything else is kept and reported as critical.
//
//	security: [{'#/components/securitySchemes/key': []}]   # becomes [{key: []}]
//	components:
//	  securitySchemes:
//	    key: {type: apiKey, name: k, in: header}
//	    alias: {$ref: '#/components/securitySchemes/key'}   # written as a copy
//
// # References
//
// A local $ref is kept naming the same object where the conversion moves or
// renames it, request body and body parameter references are converted as what
// they name, and a path item $ref is carried across. A reference whose target
// the output does not hold is reported.
//
// # Nullable
//
// Converting an OAS 3.0 source to 3.1 or later replaces "nullable: true" beside
// a type with "null" in that type, and drops it where there is no type, since it
// had no effect there. An enum is left as written. Each rewrite is reported as
// info.
//
// Converting to OAS 3.0, whose type is one name and never "null", writes what
// admits null, and a list of types, so that the schema accepts the same values,
// but for arrays an unevaluatedItems refused (#793), each reported as info. That
// holds for a reader that applies the const the output keeps, which OAS 3.0 does
// not have:
//
//	# OAS 3.1
//	a: {type: [string, "null"]}
//	b: {anyOf: [{type: string}, {type: "null"}]}
//	c: {anyOf: [{type: string}, {type: integer}, {type: "null"}]}
//	d: {anyOf: [{$ref: '#/components/schemas/Owner'}, {type: "null"}]}
//	e: {type: [string, integer, "null"], minLength: 2}
//	f: {type: "null"}
//	g: {type: [array, "null"]}
//	# OAS 3.0
//	a: {type: string, nullable: true}
//	b: {type: string, nullable: true}
//	c: {anyOf: [{type: string, nullable: true}, {type: integer}]}
//	d: {anyOf: [{$ref: '#/components/schemas/Owner'}, {enum: [null]}]}
//	e: {anyOf: [{type: string, nullable: true}, {type: integer}], minLength: 2}
//	f: {enum: [null]}
//	g: {type: array, items: {}, nullable: true}
//
// OAS 3.0 applies nullable only beside a type in the same Schema Object, so it
// goes on a member that has one, and the null member stays, as in d, where none
// can take it. OAS 3.0 requires items beside a type of array, so an array written
// this way gets an empty one where it had none, as in g. An unevaluatedItems then
// has no element left to refuse, which is reported as a warning. Where a const
// refuses null in the source, a null beside other types or members is removed with
// no nullable written, since OAS 3.0 has no const to refuse it with. One in a oneOf
// stays where another member is not known to refuse null, since the two together
// refuse it. A type of null alone is written as in f all the same, since a schema
// without it accepts more.
//
// A nullable in an OAS 3.1 or later source, where it says nothing, is dropped
// first, with a warning, since OAS 3.0 has the keyword and whoever wrote it may
// expect null to be accepted, or with info where the schema's own type, or an
// anyOf with a null member, admits null without it; going to OAS 2.0, which has no such keyword, it is dropped with info. A type
// list, a type of null and a nullable in an OAS 2.0 source, which takes type from
// JSON Schema draft 4 and has no nullable, are treated the same way. A list that
// is empty or holds anything but strings is left as written, with a warning.
//
// # Keywords OAS 2.0 Lacks
//
// OAS 2.0 documents say nullable, writeOnly, deprecated and a parameter's
// example with extensions, which the converter turns into the target's keywords
// and back (#806), under the names the builder writes at OAS 2.0:
//
//	x-nullable: true     nullable: true (3.0), "null" in type (3.1 and later)
//	x-write-only: true   writeOnly: true
//	x-deprecated: true   deprecated: true (schema, parameter, header)
//	x-example: v         example: v (parameter, header)
//
// The extensions of a formData parameter become keywords of the property it
// turns into. An Items Object keeps its own as written, under any parameter or
// header.
//
// x-nullable beside an allOf, which has no type to widen, becomes an anyOf of
// the schema and null, as the builder writes it:
//
//	# OAS 2.0
//	owner: {allOf: [{$ref: '#/definitions/Owner'}], x-nullable: true}
//	# OAS 3.1
//	owner: {anyOf: [{$ref: '#/components/schemas/Owner'}, {type: "null"}]}
//
// OAS 2.0 ignores every keyword beside a $ref, so by default the three
// extensions written beside a bare $ref are left as written, with a warning.
// go-swagger writes them there meaning that they apply, and
// [Converter.ApplyExtensionsBesideRef] ([WithApplyExtensionsBesideRef], CLI
// --apply-extensions-beside-ref) converts them as it does anywhere else where
// one of them is true:
//
//	# OAS 2.0
//	owner: {$ref: '#/definitions/Owner', x-nullable: true}
//	# OAS 3.1, by default, with a warning
//	owner: {$ref: '#/components/schemas/Owner', x-nullable: true}
//	# OAS 3.1, with ApplyExtensionsBesideRef
//	owner: {anyOf: [{$ref: '#/components/schemas/Owner'}, {type: "null"}]}
//
// A value that is not a boolean, and an extension contradicting the keyword
// beside it, are left as written and reported. So is an x-write-only beside
// "readOnly: true" going to OAS 3.0, which forbids both being true, and a schema
// that holds both keywords is reported going there from any version. false says what no keyword says,
// so it is removed, except beside a $ref left as written. Each change is
// reported as info. Converting to OAS 2.0, a schema declared inline (a
// parameter outside the body, a header, an Items Object) has no keywords for
// these, so they are dropped and reported, as are those of a component its $ref
// names, while the extensions it writes itself are carried to the object
// declaring it. A parameter's or header's examples map has no OAS 2.0 field:
// one named example is written as x-example, and any other map is reported as
// dropped. A response has one example for each media type in OAS 2.0, so of
// several named ones the first by name that holds a value is kept. One of the four extensions in an OAS 3.x source, where it means
// nothing, is left as written and reported where OAS 2.0 would read it as a
// keyword the source does not say.
//
// OAS 2.0 and 3.0 ignore every keyword beside a $ref, and OAS 3.1 applies
// them, so one that can refuse a value, or a readOnly, writeOnly or
// deprecated, is dropped with a warning wherever the output would apply it;
// annotations such as description are kept:
//
//	# OAS 2.0
//	code: {$ref: '#/definitions/Str', minLength: 3}
//	# OAS 3.1, with a warning at code.minLength
//	code: {$ref: '#/components/schemas/Str'}
//
// From OAS 3.1 or later to 3.0 or 2.0 the $ref moves into an allOf instead,
// so such a keyword keeps applying, as do readOnly, writeOnly and deprecated:
//
//	# OAS 3.1
//	code: {$ref: '#/components/schemas/Str', minLength: 3}
//	# OAS 3.0
//	code: {allOf: [{$ref: '#/components/schemas/Str'}], minLength: 3}
//
// JSON Schema ignored such a keyword until 2019-09, so in an OAS 3.1 or later
// document the schema's dialect, its nearest $schema or else the document's
// jsonSchemaDialect, says whether it applies. The dialect decides that, and
// whether a const, if or $dynamicRef can refuse null going to OAS 2.0, and
// nothing else. Under draft-07, draft-06 or draft-04, as in an OAS 3.0 source,
// the keywords stay beside the $ref and are not moved into an allOf, but for a
// writeOnly or deprecated, dropped and reported going to OAS 2.0. Under a dialect
// the converter does not know they stay there too, with a warning, and any
// keyword for null is left as written going to OAS 2.0, with another. A schema
// inside a keyword that stays is still spelled for the target version, which
// changes nothing the source applied where the dialect ignores the keyword: a
// "null" in its type becomes x-nullable at OAS 2.0, with Info. A feature OAS 2.0
// lacks is reported for such a schema only where another $ref names it, or a
// schema applying it. One with its own $id, $anchor or $dynamicAnchor counts as
// named, and every one does where the document holds a reference whose target the
// converter does not know, such as a $dynamicRef or a $ref to another file. An
// OAS 2.0 parameter or header declared inline has no $ref to leave a keyword
// beside, so in both cases it is left out, with a warning where the dialect is
// not known:
//
//	jsonSchemaDialect: http://json-schema.org/draft-07/schema#
//	code: {$ref: '#/components/schemas/Str', minLength: 3}   # no allOf in OAS 3.0
//
// # Array Serialization
//
// OAS 2.0 collectionFormat and OAS 3.x style with explode are mapped in both
// directions, on parameters and response headers, and from a formData parameter
// to the Encoding Object. A query or form array that wrote neither is given the
// fields that keep its joining, since the two versions default differently.
// What the target cannot express is reported: "tsv", a delimiter on a path
// parameter or header, a nested array, a joined array in a multipart body below
// 3.1 or in any form body from 3.2, and the styles OAS 2.0 lacks. A
// form-urlencoded request body still converts to a body parameter, so its
// Encoding Object is dropped and reported.
//
// # Inline Declarations
//
// OAS 2.0 declares a parameter outside the body, and a response header, with a
// type rather than a schema. Converting down, a $ref to a component schema is
// followed into that declaration and allOf members are merged. Of several anyOf
// or oneOf alternatives only one type is kept, and that is reported, as is a
// reference that cannot be followed.
//
// # What the Converted Document Carries
//
// Specification extensions are preserved on every object the converter rebuilds:
// the root document, Info, Path Item, Operation, Responses, Response, Parameter,
// Security Scheme and Schema. Where an object changes shape across versions the
// extensions follow it, so an OAS 2.0 body parameter's extensions land on the
// OAS 3.x requestBody, and a formData parameter's on the property schema it
// becomes. A discriminator converted to the OAS 2.0 string form is the exception:
// that form is a bare string with nowhere to hold them, and the drop is reported.
//
// Any other key the parser has no field for on the source object is carried
// the same way, unless the object it would land on has a field of that name,
// in any letter case, since a JSON reader in Go matches a field ignoring case.
// That key is left out with a warning, and the converted field is what the
// output holds. In an OAS 2.0 operation:
//
//	parameters:
//	  - name: tags
//	    in: query
//	    type: array
//	    items:
//	      type: string
//	      description: One tag   # no field of an OAS 2.0 Items Object
//
// The items object becomes a Schema Object, which has a description field, so
// the key is left out. The same holds for a root key of the other version (an
// OAS 3.x document holding securityDefinitions), for a formData parameter and
// for a request body that becomes a body parameter.
//
// The parser reads the fields of an operation and a response in every version. One that
// the source version does not define, such as requestBody in an OAS 2.0 operation or
// consumes in an OAS 3.x one, is left out with a warning too.
//
// The objects the converter rebuilds are copies, not the source's. Info, tags,
// externalDocs, security, response headers and OAuth scope maps are all copied,
// so writing to any of those in the result never reaches the parsed input.
// Schema validation values carried across unchanged (Default, Enum and the
// numeric bounds) are still the source's own, so treat them as read-only. A
// document built in Go whose schemas share a subtree is copied once for each
// path that reaches it, so sharing makes a conversion no cheaper (#838).
//
// # Component Names OAS 3.x Forbids
//
// OAS 2.0 sets no charset on definitions, parameters, responses and
// securityDefinitions keys, while OAS 3.x requires every Components key to match
// ^[a-zA-Z0-9._-]+$. Converting 2.0 to 3.x renames each name that fails
// (sanitized, suffixed on collision), rewrites every $ref, security requirement
// and discriminator value that reaches it, and reports each rename as a warning.
//
// # Parse Errors Are Refused
//
// [Converter.ConvertParsed] returns an error for a [parser.ParseResult] that
// carries parse errors, and every entry point reaches that check, including
// [Converter.Convert] and the WithParsed option. Passing a fixer result through
// can therefore fail, since ToParseResult carries the errors no fix resolved: consult
// HasParseErrors on the fix result first.
//
// # Downgrading Between 3.x Versions Is Also Lossy
//
// A conversion within OAS 3.x can lose information too, which is easy to miss
// because both ends are "OAS 3". Whenever the target is below 3.2, the converter
// reports the OAS 3.2 fixed fields the source uses:
//
//	'<field>' is OAS 3.2+ only and has no equivalent in OAS <target>
//
// So a 3.2 to 3.0.3 conversion is not the trivially safe operation it looks
// like. The field is preserved in the output rather than dropped, which means
// the result is not a valid document for the version it now declares. That is
// the deliberate choice: silently discarding a field the author wrote is worse
// than handing back something that needs a decision, and the warning names what
// to decide about.
//
// Validate the result against the target version before shipping it. The
// section below shows the pattern.
//
// Info fields are the exception: when the conversion changes the version, an
// Info field the target version does not define is removed from the converted
// document (never from the source) and
// reported as a Warning naming the path and the dropped value. That covers
// info.summary and info.license.identifier when the target is below 3.1, and a
// termsOfService that is not a URL when converting 2.0 to 3.x, since 2.0 allows
// free text there. No license.url is derived from an SPDX identifier. A request
// whose target equals the source version returns the document unchanged, so
// nothing is removed then.
//
// A source that leaves out paths, which OAS 3.1 made optional, gains an empty
// Paths Object when the target is below 3.1, reported as an Info issue, since
// OAS 3.0 requires the field.
//
// # Operations With No Responses
//
// OAS 2.0 and 3.0 require an operation to have responses, and OAS 3.1 made them
// optional. Converting an OAS 3.1 or later source to 3.0 or 2.0 gives each
// operation of the output that has none a default response, and reports a
// Warning at the operation's path:
//
//	get:
//	  summary: List pets
//	  responses:                                  # added
//	    default:
//	      description: No response is documented
//
// The added response says more than the source did: default covers every status
// code, and in OAS 2.0 a response with no schema says that no content is
// returned. An operation under an x- key of a Callback Object is part of an
// extension, and gains no response.
//
// A Responses Object with no response in it is invalid in every version. Under
// paths and webhooks it is a parse error, which stops the conversion. Under
// components.pathItems, in a callback, and in a document built in Go or parsed
// with structure validation off, it is given the default response too.
//
// Nothing marks the response as added, so a conversion back to 3.1 does not
// remove it. By way of 2.0 it can also gain the media types of other operations,
// which the 2.0 document lists in its root produces.
//
// # Converting with the Validator Package
//
// Always validate converted documents for the target version:
//
//	convResult, err := converter.ConvertWithOptions(
//		converter.WithFilePath("swagger.yaml"),
//		converter.WithTargetVersion("3.0.3"),
//	)
//	if err != nil {
//		// convResult is nil here, so check before reading it
//		return err
//	}
//	data, _ := convResult.ToParseResult().MarshalOrderedYAML()
//	tmpFile := "temp.yaml"
//	os.WriteFile(tmpFile, data, 0600)
//	valResult, _ := validator.ValidateWithOptions(
//		validator.WithFilePath(tmpFile),
//		validator.WithIncludeWarnings(true),
//	)
//	if !valResult.Valid {
//		fmt.Printf("Conversion produced invalid document\n")
//	}
//
// See the exported ConversionResult and ConversionIssue types for complete details.
//
// # Overlay Integration
//
// Apply overlays before or after conversion:
//
//	result, err := converter.ConvertWithOptions(
//	    converter.WithFilePath("swagger.yaml"),
//	    converter.WithTargetVersion("3.0.3"),
//	    converter.WithPreConversionOverlayFile("fix-v2.yaml"),   // Fix v2-specific issues
//	    converter.WithPostConversionOverlayFile("enhance.yaml"), // Add v3-specific extensions
//	)
//
// Pre-conversion overlays are useful for normalizing or fixing the source document.
// Post-conversion overlays can add version-specific extensions to the result.
//
// # Chaining with Other Packages
//
// Use [ConversionResult.ToParseResult] to convert the result for use with other packages:
//
//	// Convert to OAS 3.1
//	convResult, _ := converter.ConvertWithOptions(
//	    converter.WithFilePath("swagger.yaml"),
//	    converter.WithTargetVersion("3.1.0"),
//	)
//
//	// Validate the converted result
//	v := validator.New()
//	validationResult, _ := v.ValidateParsed(*convResult.ToParseResult())
//
//	// Or join with other specifications
//	j := joiner.New(joiner.DefaultConfig())
//	joinResult, _ := j.JoinParsed([]parser.ParseResult{
//	    *convResult.ToParseResult(),
//	    otherSpec,
//	})
//
//	// Or diff against the original
//	diffResult, _ := differ.DiffWithOptions(
//	    differ.WithSourceFilePath("swagger.yaml"),
//	    differ.WithTargetParsed(*convResult.ToParseResult()),
//	)
//
// The returned [parser.ParseResult] uses the target version (post-conversion) for
// version fields and converts all conversion issues to warnings.
//
// # Related Packages
//
// Conversion integrates with other oastools packages:
//   - [github.com/erraggy/oastools/parser] - Parse specifications before conversion
//   - [github.com/erraggy/oastools/validator] - Validate converted specifications
//   - [github.com/erraggy/oastools/fixer] - Fix common validation errors in specifications
//   - [github.com/erraggy/oastools/joiner] - Join converted specifications
//   - [github.com/erraggy/oastools/differ] - Compare original and converted specifications
//   - [github.com/erraggy/oastools/generator] - Generate code from converted specifications
//   - [github.com/erraggy/oastools/builder] - Programmatically build specifications
//   - [github.com/erraggy/oastools/overlay] - Apply overlay transformations
package converter
