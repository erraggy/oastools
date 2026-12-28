package converter

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/erraggy/oastools/internal/docpath"
	"github.com/erraggy/oastools/parser"
)

// The documents below report something at every position each walk pushes for,
// hold at least two entries wherever a walk ranges over a map or a list, and
// report something after each ranged collection, so a segment left on a path
// shows up in the path reported next.

// Every OAS 3.2 field the downconversion reports is reported at the path that
// locates it, whatever the target.
func TestDetectOAS32FeaturesReportsEveryPosition(t *testing.T) {
	const source = `openapi: 3.2.0
$self: https://example.com/root
info:
  title: t
  version: "1"
servers:
  - url: https://a.example.com
    name: a
  - url: https://b.example.com
    name: b
tags:
  - name: t1
    summary: s
    parent: t2
    kind: nav
  - name: t2
    kind: nav
paths:
  /a:
    parameters:
      - name: qs
        in: querystring
        content:
          application/json:
            itemSchema:
              type: string
      - name: h
        in: header
        examples:
          x1:
            dataValue: 1
          x2:
            serializedValue: "1"
        content:
          text/plain:
            itemSchema:
              type: string
    query:
      responses:
        "200":
          description: ok
          summary: s
    additionalOperations:
      LINK:
        responses:
          "200":
            description: ok
            summary: s
      PURGE:
        responses:
          "200":
            description: ok
            summary: s
  /b:
    get:
      parameters:
        - name: q1
          in: querystring
        - name: q2
          in: querystring
      requestBody:
        content:
          application/json:
            itemSchema:
              type: string
          text/plain:
            itemSchema:
              type: string
      responses:
        "200":
          description: ok
          summary: s
          headers:
            X-A:
              examples:
                a:
                  dataValue: 1
                b:
                  dataValue: 2
              content:
                text/plain:
                  itemSchema:
                    type: string
            X-B:
              examples:
                a:
                  serializedValue: "1"
          content:
            application/json:
              itemSchema:
                type: string
            text/plain:
              itemSchema:
                type: string
          links:
            l1:
              operationId: x
              server:
                url: https://l1.example.com
                name: l1
            l2:
              operationId: x
              server:
                url: https://l2.example.com
                name: l2
        "404":
          description: missing
          summary: s
    query:
      responses:
        "200":
          description: ok
webhooks:
  w1:
    query:
      responses:
        "200":
          description: ok
  w2:
    query:
      responses:
        "200":
          description: ok
components:
  mediaTypes:
    M1:
      itemSchema:
        xml:
          nodeType: element
      itemEncoding:
        itemEncoding:
          contentType: text/plain
      prefixEncoding:
        - prefixEncoding:
            - contentType: text/plain
        - encoding:
            z:
              contentType: text/plain
      examples:
        e1:
          dataValue: 1
        e2:
          dataValue: 2
      schema:
        xml:
          nodeType: text
      encoding:
        a:
          encoding:
            n1:
              itemEncoding:
                contentType: text/plain
            n2:
              prefixEncoding:
                - contentType: text/plain
          itemEncoding:
            encoding:
              z:
                contentType: text/plain
          prefixEncoding:
            - itemEncoding:
                contentType: text/plain
            - encoding:
                z:
                  contentType: text/plain
        b:
          itemEncoding:
            contentType: text/plain
    M2:
      itemSchema:
        type: string
  pathItems:
    I1:
      query:
        responses:
          "200":
            description: ok
    I2:
      parameters:
        - name: q
          in: querystring
  schemas:
    S1:
      xml:
        nodeType: element
      discriminator:
        propertyName: k
        defaultMapping: "#/components/schemas/S2"
      properties:
        a:
          xml:
            nodeType: element
        b:
          xml:
            nodeType: element
      patternProperties:
        "^a":
          xml:
            nodeType: element
        "^b":
          xml:
            nodeType: element
      $defs:
        d1:
          xml:
            nodeType: element
        d2:
          xml:
            nodeType: element
      dependentSchemas:
        a:
          xml:
            nodeType: element
        b:
          xml:
            nodeType: element
      allOf:
        - xml:
            nodeType: element
        - xml:
            nodeType: element
      anyOf:
        - xml:
            nodeType: element
        - xml:
            nodeType: element
      oneOf:
        - xml:
            nodeType: element
        - xml:
            nodeType: element
      prefixItems:
        - xml:
            nodeType: element
        - xml:
            nodeType: element
      additionalProperties:
        xml:
          nodeType: element
      items:
        - xml:
            nodeType: element
        - xml:
            nodeType: element
      additionalItems:
        xml:
          nodeType: element
      unevaluatedProperties:
        xml:
          nodeType: element
      unevaluatedItems:
        xml:
          nodeType: element
      not:
        xml:
          nodeType: element
      contains:
        xml:
          nodeType: element
      propertyNames:
        xml:
          nodeType: element
      if:
        xml:
          nodeType: element
      then:
        xml:
          nodeType: element
      else:
        xml:
          nodeType: element
      contentSchema:
        xml:
          nodeType: element
    S2:
      xml:
        nodeType: text
  examples:
    E1:
      dataValue: 1
    E2:
      serializedValue: "1"
  parameters:
    P1:
      name: p1
      in: querystring
    P2:
      name: p2
      in: querystring
  headers:
    H1:
      examples:
        a:
          dataValue: 1
    H2:
      content:
        text/plain:
          itemSchema:
            type: string
  requestBodies:
    B1:
      content:
        application/json:
          itemSchema:
            type: string
    B2:
      content:
        application/json:
          itemSchema:
            type: string
  responses:
    R1:
      description: ok
      summary: s
    R2:
      description: ok
      summary: s
  securitySchemes:
    O1:
      type: oauth2
      deprecated: true
      oauth2MetadataUrl: https://o.example.com/meta
      flows:
        deviceAuthorization:
          deviceAuthorizationUrl: https://o.example.com/device
          tokenUrl: https://o.example.com/token
          scopes: {}
        authorizationCode:
          authorizationUrl: https://o.example.com/authorize
          tokenUrl: https://o.example.com/token
          deviceAuthorizationUrl: https://o.example.com/device
          scopes: {}
    O2:
      type: oauth2
      flows:
        implicit:
          authorizationUrl: https://o.example.com/authorize
          deviceAuthorizationUrl: https://o.example.com/device
          scopes: {}
        password:
          tokenUrl: https://o.example.com/token
          deviceAuthorizationUrl: https://o.example.com/device
          scopes: {}
        clientCredentials:
          tokenUrl: https://o.example.com/token
          deviceAuthorizationUrl: https://o.example.com/device
          scopes: {}
  links:
    L1:
      operationId: x
      server:
        url: https://l1.example.com
        name: l1
    L2:
      operationId: x
      server:
        url: https://l2.example.com
        name: l2
`
	want := []string{
		`$self: $self`,
		`components.examples.E1: dataValue`,
		`components.examples.E2: serializedValue`,
		`components.headers.H1.examples.a: dataValue`,
		`components.headers.H2.content.text/plain: itemSchema`,
		`components.links.L1.server: name`,
		`components.links.L2.server: name`,
		`components.mediaTypes.M1.encoding.a.encoding.n1: itemEncoding`,
		`components.mediaTypes.M1.encoding.a.encoding.n2: prefixEncoding`,
		`components.mediaTypes.M1.encoding.a.itemEncoding: encoding`,
		`components.mediaTypes.M1.encoding.a.prefixEncoding[0]: itemEncoding`,
		`components.mediaTypes.M1.encoding.a.prefixEncoding[1]: encoding`,
		`components.mediaTypes.M1.encoding.a: encoding`,
		`components.mediaTypes.M1.encoding.a: itemEncoding`,
		`components.mediaTypes.M1.encoding.a: prefixEncoding`,
		`components.mediaTypes.M1.encoding.b: itemEncoding`,
		`components.mediaTypes.M1.examples.e1: dataValue`,
		`components.mediaTypes.M1.examples.e2: dataValue`,
		`components.mediaTypes.M1.itemEncoding: itemEncoding`,
		`components.mediaTypes.M1.itemSchema.xml: nodeType`,
		`components.mediaTypes.M1.prefixEncoding[0]: prefixEncoding`,
		`components.mediaTypes.M1.prefixEncoding[1]: encoding`,
		`components.mediaTypes.M1.schema.xml: nodeType`,
		`components.mediaTypes.M1: itemEncoding`,
		`components.mediaTypes.M1: itemSchema`,
		`components.mediaTypes.M1: prefixEncoding`,
		`components.mediaTypes.M2: itemSchema`,
		`components.mediaTypes: mediaTypes`,
		`components.parameters.P1: in: "querystring"`,
		`components.parameters.P2: in: "querystring"`,
		`components.pathItems.I1: query`,
		`components.pathItems.I2.parameters[0]: in: "querystring"`,
		`components.requestBodies.B1.content.application/json: itemSchema`,
		`components.requestBodies.B2.content.application/json: itemSchema`,
		`components.responses.R1: summary`,
		`components.responses.R2: summary`,
		`components.schemas.S1.$defs.d1.xml: nodeType`,
		`components.schemas.S1.$defs.d2.xml: nodeType`,
		`components.schemas.S1.additionalItems.xml: nodeType`,
		`components.schemas.S1.additionalProperties.xml: nodeType`,
		`components.schemas.S1.allOf[0].xml: nodeType`,
		`components.schemas.S1.allOf[1].xml: nodeType`,
		`components.schemas.S1.anyOf[0].xml: nodeType`,
		`components.schemas.S1.anyOf[1].xml: nodeType`,
		`components.schemas.S1.contains.xml: nodeType`,
		`components.schemas.S1.contentSchema.xml: nodeType`,
		`components.schemas.S1.dependentSchemas.a.xml: nodeType`,
		`components.schemas.S1.dependentSchemas.b.xml: nodeType`,
		`components.schemas.S1.discriminator: defaultMapping`,
		`components.schemas.S1.else.xml: nodeType`,
		`components.schemas.S1.if.xml: nodeType`,
		`components.schemas.S1.items[0].xml: nodeType`,
		`components.schemas.S1.items[1].xml: nodeType`,
		`components.schemas.S1.not.xml: nodeType`,
		`components.schemas.S1.oneOf[0].xml: nodeType`,
		`components.schemas.S1.oneOf[1].xml: nodeType`,
		`components.schemas.S1.patternProperties.^a.xml: nodeType`,
		`components.schemas.S1.patternProperties.^b.xml: nodeType`,
		`components.schemas.S1.prefixItems[0].xml: nodeType`,
		`components.schemas.S1.prefixItems[1].xml: nodeType`,
		`components.schemas.S1.properties.a.xml: nodeType`,
		`components.schemas.S1.properties.b.xml: nodeType`,
		`components.schemas.S1.propertyNames.xml: nodeType`,
		`components.schemas.S1.then.xml: nodeType`,
		`components.schemas.S1.unevaluatedItems.xml: nodeType`,
		`components.schemas.S1.unevaluatedProperties.xml: nodeType`,
		`components.schemas.S1.xml: nodeType`,
		`components.schemas.S2.xml: nodeType`,
		`components.securitySchemes.O1.flows.authorizationCode: deviceAuthorizationUrl`,
		`components.securitySchemes.O1.flows.deviceAuthorization: deviceAuthorizationUrl`,
		`components.securitySchemes.O1.flows: deviceAuthorization`,
		`components.securitySchemes.O1: deprecated`,
		`components.securitySchemes.O1: oauth2MetadataUrl`,
		`components.securitySchemes.O2.flows.clientCredentials: deviceAuthorizationUrl`,
		`components.securitySchemes.O2.flows.implicit: deviceAuthorizationUrl`,
		`components.securitySchemes.O2.flows.password: deviceAuthorizationUrl`,
		`paths./a.additionalOperations.LINK.responses.200: summary`,
		`paths./a.additionalOperations.PURGE.responses.200: summary`,
		`paths./a.parameters[0].content.application/json: itemSchema`,
		`paths./a.parameters[0]: in: "querystring"`,
		`paths./a.parameters[1].content.text/plain: itemSchema`,
		`paths./a.parameters[1].examples.x1: dataValue`,
		`paths./a.parameters[1].examples.x2: serializedValue`,
		`paths./a.query.responses.200: summary`,
		`paths./a: additionalOperations`,
		`paths./a: query`,
		`paths./b.get.parameters[0]: in: "querystring"`,
		`paths./b.get.parameters[1]: in: "querystring"`,
		`paths./b.get.requestBody.content.application/json: itemSchema`,
		`paths./b.get.requestBody.content.text/plain: itemSchema`,
		`paths./b.get.responses.200.content.application/json: itemSchema`,
		`paths./b.get.responses.200.content.text/plain: itemSchema`,
		`paths./b.get.responses.200.headers.X-A.content.text/plain: itemSchema`,
		`paths./b.get.responses.200.headers.X-A.examples.a: dataValue`,
		`paths./b.get.responses.200.headers.X-A.examples.b: dataValue`,
		`paths./b.get.responses.200.headers.X-B.examples.a: serializedValue`,
		`paths./b.get.responses.200.links.l1.server: name`,
		`paths./b.get.responses.200.links.l2.server: name`,
		`paths./b.get.responses.200: summary`,
		`paths./b.get.responses.404: summary`,
		`paths./b: query`,
		`servers[0]: name`,
		`servers[1]: name`,
		`tags[0]: kind`,
		`tags[0]: parent`,
		`tags[0]: summary`,
		`tags[1]: kind`,
		`webhooks.w1: query`,
		`webhooks.w2: query`,
	}
	slices.Sort(want)

	for _, target := range []string{"3.1.0", "3.0.3"} {
		t.Run(target, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(source)))
			require.NoError(t, err)
			result, err := New().ConvertParsed(*parsed, target)
			require.NoError(t, err)

			var got []string
			for _, issue := range result.Issues {
				field, ok := strings.CutPrefix(issue.Message, "'")
				if !ok {
					continue
				}
				if field, _, ok = strings.Cut(field, "' is OAS 3.2+ only"); ok {
					got = append(got, issue.Path+": "+field)
				}
			}
			slices.Sort(got)
			assert.Equal(t, want, got)
		})
	}
}

// Every schema position is visited with the path that locates it, and with
// the schema held there.
func TestForEachOAS3SchemaVisitsEveryPosition(t *testing.T) {
	const source = `openapi: 3.2.0
info:
  title: t
  version: "1"
paths:
  /a:
    parameters:
      - name: p1
        in: query
        schema:
          title: 'paths./a.parameters[0].schema'
      - name: p2
        in: query
        content:
          application/json:
            schema:
              title: 'paths./a.parameters[1].content.application/json.schema'
    get:
      parameters:
        - name: q1
          in: query
          schema:
            title: 'paths./a.get.parameters[0].schema'
        - name: q2
          in: query
          schema:
            title: 'paths./a.get.parameters[1].schema'
      requestBody:
        content:
          application/json:
            schema:
              title: 'paths./a.get.requestBody.content.application/json.schema'
          text/plain:
            schema:
              title: 'paths./a.get.requestBody.content.text/plain.schema'
      responses:
        default:
          description: fallback
          content:
            application/json:
              schema:
                title: 'paths./a.get.responses.default.content.application/json.schema'
        "200":
          description: ok
          headers:
            X-A:
              schema:
                title: 'paths./a.get.responses.200.headers.X-A.schema'
            X-B:
              content:
                text/plain:
                  schema:
                    title: 'paths./a.get.responses.200.headers.X-B.content.text/plain.schema'
          content:
            application/json:
              schema:
                title: 'paths./a.get.responses.200.content.application/json.schema'
        "404":
          description: missing
          content:
            application/json:
              schema:
                title: 'paths./a.get.responses.404.content.application/json.schema'
      callbacks:
        cbA:
          '{$request.body#/a}':
            post:
              requestBody:
                content:
                  application/json:
                    schema:
                      title: 'paths./a.get.callbacks.cbA.{$request.body#/a}.post.requestBody.content.application/json.schema'
          '{$request.body#/b}':
            post:
              requestBody:
                content:
                  application/json:
                    schema:
                      title: 'paths./a.get.callbacks.cbA.{$request.body#/b}.post.requestBody.content.application/json.schema'
        cbB:
          '{$url}':
            put:
              requestBody:
                content:
                  application/json:
                    schema:
                      title: 'paths./a.get.callbacks.cbB.{$url}.put.requestBody.content.application/json.schema'
    put:
      requestBody:
        content:
          application/json:
            schema:
              title: 'paths./a.put.requestBody.content.application/json.schema'
    query:
      requestBody:
        content:
          application/json:
            schema:
              title: 'paths./a.query.requestBody.content.application/json.schema'
    additionalOperations:
      LINK:
        requestBody:
          content:
            application/json:
              schema:
                title: 'paths./a.additionalOperations.LINK.requestBody.content.application/json.schema'
      PURGE:
        requestBody:
          content:
            application/json:
              schema:
                title: 'paths./a.additionalOperations.PURGE.requestBody.content.application/json.schema'
  /b:
    get:
      requestBody:
        content:
          application/json:
            schema:
              title: 'paths./b.get.requestBody.content.application/json.schema'
webhooks:
  w1:
    post:
      requestBody:
        content:
          application/json:
            schema:
              title: 'webhooks.w1.post.requestBody.content.application/json.schema'
  w2:
    post:
      requestBody:
        content:
          application/json:
            schema:
              title: 'webhooks.w2.post.requestBody.content.application/json.schema'
components:
  schemas:
    S1:
      title: 'components.schemas.S1'
    S2:
      title: 'components.schemas.S2'
  parameters:
    P1:
      name: p1
      in: query
      schema:
        title: 'components.parameters.P1.schema'
    P2:
      name: p2
      in: query
      content:
        application/json:
          schema:
            title: 'components.parameters.P2.content.application/json.schema'
  headers:
    H1:
      schema:
        title: 'components.headers.H1.schema'
    H2:
      content:
        text/plain:
          schema:
            title: 'components.headers.H2.content.text/plain.schema'
  requestBodies:
    B1:
      content:
        application/json:
          schema:
            title: 'components.requestBodies.B1.content.application/json.schema'
    B2:
      content:
        application/json:
          schema:
            title: 'components.requestBodies.B2.content.application/json.schema'
  responses:
    R1:
      description: ok
      headers:
        H:
          schema:
            title: 'components.responses.R1.headers.H.schema'
      content:
        application/json:
          schema:
            title: 'components.responses.R1.content.application/json.schema'
    R2:
      description: ok
      content:
        application/json:
          schema:
            title: 'components.responses.R2.content.application/json.schema'
  pathItems:
    I1:
      get:
        requestBody:
          content:
            application/json:
              schema:
                title: 'components.pathItems.I1.get.requestBody.content.application/json.schema'
    I2:
      post:
        requestBody:
          content:
            application/json:
              schema:
                title: 'components.pathItems.I2.post.requestBody.content.application/json.schema'
  mediaTypes:
    M1:
      schema:
        title: 'components.mediaTypes.M1.schema'
      itemSchema:
        title: 'components.mediaTypes.M1.itemSchema'
      encoding:
        e1:
          headers:
            X-1:
              schema:
                title: 'components.mediaTypes.M1.encoding.e1.headers.X-1.schema'
            X-2:
              schema:
                title: 'components.mediaTypes.M1.encoding.e1.headers.X-2.schema'
          encoding:
            n1:
              headers:
                X-N:
                  schema:
                    title: 'components.mediaTypes.M1.encoding.e1.encoding.n1.headers.X-N.schema'
            n2:
              headers:
                X-N:
                  schema:
                    title: 'components.mediaTypes.M1.encoding.e1.encoding.n2.headers.X-N.schema'
          itemEncoding:
            headers:
              X-I:
                schema:
                  title: 'components.mediaTypes.M1.encoding.e1.itemEncoding.headers.X-I.schema'
          prefixEncoding:
            - headers:
                X-P:
                  schema:
                    title: 'components.mediaTypes.M1.encoding.e1.prefixEncoding[0].headers.X-P.schema'
            - headers:
                X-P:
                  schema:
                    title: 'components.mediaTypes.M1.encoding.e1.prefixEncoding[1].headers.X-P.schema'
        e2:
          headers:
            X-3:
              schema:
                title: 'components.mediaTypes.M1.encoding.e2.headers.X-3.schema'
      itemEncoding:
        headers:
          X-4:
            schema:
              title: 'components.mediaTypes.M1.itemEncoding.headers.X-4.schema'
      prefixEncoding:
        - headers:
            X-5:
              schema:
                title: 'components.mediaTypes.M1.prefixEncoding[0].headers.X-5.schema'
        - headers:
            X-6:
              schema:
                title: 'components.mediaTypes.M1.prefixEncoding[1].headers.X-6.schema'
    M2:
      schema:
        title: 'components.mediaTypes.M2.schema'
  callbacks:
    C1:
      '{$url}':
        post:
          requestBody:
            content:
              application/json:
                schema:
                  title: 'components.callbacks.C1.{$url}.post.requestBody.content.application/json.schema'
    C2:
      '{$url}':
        post:
          requestBody:
            content:
              application/json:
                schema:
                  title: 'components.callbacks.C2.{$url}.post.requestBody.content.application/json.schema'
`
	want := []string{
		`components.callbacks.C1.{$url}.post.requestBody.content.application/json.schema`,
		`components.callbacks.C2.{$url}.post.requestBody.content.application/json.schema`,
		`components.headers.H1.schema`,
		`components.headers.H2.content.text/plain.schema`,
		`components.mediaTypes.M1.encoding.e1.encoding.n1.headers.X-N.schema`,
		`components.mediaTypes.M1.encoding.e1.encoding.n2.headers.X-N.schema`,
		`components.mediaTypes.M1.encoding.e1.headers.X-1.schema`,
		`components.mediaTypes.M1.encoding.e1.headers.X-2.schema`,
		`components.mediaTypes.M1.encoding.e1.itemEncoding.headers.X-I.schema`,
		`components.mediaTypes.M1.encoding.e1.prefixEncoding[0].headers.X-P.schema`,
		`components.mediaTypes.M1.encoding.e1.prefixEncoding[1].headers.X-P.schema`,
		`components.mediaTypes.M1.encoding.e2.headers.X-3.schema`,
		`components.mediaTypes.M1.itemEncoding.headers.X-4.schema`,
		`components.mediaTypes.M1.itemSchema`,
		`components.mediaTypes.M1.prefixEncoding[0].headers.X-5.schema`,
		`components.mediaTypes.M1.prefixEncoding[1].headers.X-6.schema`,
		`components.mediaTypes.M1.schema`,
		`components.mediaTypes.M2.schema`,
		`components.parameters.P1.schema`,
		`components.parameters.P2.content.application/json.schema`,
		`components.pathItems.I1.get.requestBody.content.application/json.schema`,
		`components.pathItems.I2.post.requestBody.content.application/json.schema`,
		`components.requestBodies.B1.content.application/json.schema`,
		`components.requestBodies.B2.content.application/json.schema`,
		`components.responses.R1.content.application/json.schema`,
		`components.responses.R1.headers.H.schema`,
		`components.responses.R2.content.application/json.schema`,
		`components.schemas.S1`,
		`components.schemas.S2`,
		`paths./a.additionalOperations.LINK.requestBody.content.application/json.schema`,
		`paths./a.additionalOperations.PURGE.requestBody.content.application/json.schema`,
		`paths./a.get.callbacks.cbA.{$request.body#/a}.post.requestBody.content.application/json.schema`,
		`paths./a.get.callbacks.cbA.{$request.body#/b}.post.requestBody.content.application/json.schema`,
		`paths./a.get.callbacks.cbB.{$url}.put.requestBody.content.application/json.schema`,
		`paths./a.get.parameters[0].schema`,
		`paths./a.get.parameters[1].schema`,
		`paths./a.get.requestBody.content.application/json.schema`,
		`paths./a.get.requestBody.content.text/plain.schema`,
		`paths./a.get.responses.200.content.application/json.schema`,
		`paths./a.get.responses.200.headers.X-A.schema`,
		`paths./a.get.responses.200.headers.X-B.content.text/plain.schema`,
		`paths./a.get.responses.404.content.application/json.schema`,
		`paths./a.get.responses.default.content.application/json.schema`,
		`paths./a.parameters[0].schema`,
		`paths./a.parameters[1].content.application/json.schema`,
		`paths./a.put.requestBody.content.application/json.schema`,
		`paths./a.query.requestBody.content.application/json.schema`,
		`paths./b.get.requestBody.content.application/json.schema`,
		`webhooks.w1.post.requestBody.content.application/json.schema`,
		`webhooks.w2.post.requestBody.content.application/json.schema`,
	}

	parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(source)))
	require.NoError(t, err)
	doc, ok := parsed.Document.(*parser.OAS3Document)
	require.True(t, ok)

	// Each schema's title is the path that locates it, so a schema handed over
	// with another position's path shows up as a mismatch.
	var got []string
	forEachOAS3Schema(doc, func(schema *parser.Schema, path docpath.Route) {
		got = append(got, path.String()+" holds "+schema.Title)
	})
	slices.Sort(got)
	assert.Equal(t, schemaVisits(want...), got)
}

// The per-schema passes report a subschema under every keyword they descend
// into at the path that locates it below the schema they were handed.
func TestSchemaPassesReportEveryKeyword(t *testing.T) {
	tests := []struct {
		name    string
		target  string
		message string
		// inline, when set, is the message the walk for a schema OAS 2.0
		// declares inline reports at the same paths.
		inline string
		spec   string
		want   []string
	}{
		{
			name:    "exclusive bounds for 3.1",
			target:  "3.1.0",
			message: "Schema has 'exclusiveMinimum: true' but no 'minimum' value",
			spec: `openapi: 3.0.3
info:
  title: t
  version: "1"
paths: {}
components:
  schemas:
    S:
      exclusiveMinimum: true
      properties:
        a:
          exclusiveMinimum: true
        b:
          exclusiveMinimum: true
      patternProperties:
        "^a":
          exclusiveMinimum: true
        "^b":
          exclusiveMinimum: true
      additionalProperties:
        exclusiveMinimum: true
      items:
        - exclusiveMinimum: true
        - exclusiveMinimum: true
      allOf:
        - exclusiveMinimum: true
        - exclusiveMinimum: true
      anyOf:
        - exclusiveMinimum: true
        - exclusiveMinimum: true
      oneOf:
        - exclusiveMinimum: true
        - exclusiveMinimum: true
      not:
        exclusiveMinimum: true
      additionalItems:
        exclusiveMinimum: true
      prefixItems:
        - exclusiveMinimum: true
        - exclusiveMinimum: true
      contains:
        exclusiveMinimum: true
      propertyNames:
        exclusiveMinimum: true
      dependentSchemas:
        a:
          exclusiveMinimum: true
        b:
          exclusiveMinimum: true
      unevaluatedProperties:
        exclusiveMinimum: true
      unevaluatedItems:
        exclusiveMinimum: true
      contentSchema:
        exclusiveMinimum: true
      if:
        exclusiveMinimum: true
      then:
        exclusiveMinimum: true
      else:
        exclusiveMinimum: true
      $defs:
        d1:
          exclusiveMinimum: true
        d2:
          exclusiveMinimum: true
    T:
      exclusiveMinimum: true
`,
			want: []string{
				`components.schemas.S`,
				`components.schemas.S.$defs.d1`,
				`components.schemas.S.$defs.d2`,
				`components.schemas.S.additionalItems`,
				`components.schemas.S.additionalProperties`,
				`components.schemas.S.allOf[0]`,
				`components.schemas.S.allOf[1]`,
				`components.schemas.S.anyOf[0]`,
				`components.schemas.S.anyOf[1]`,
				`components.schemas.S.contains`,
				`components.schemas.S.contentSchema`,
				`components.schemas.S.dependentSchemas.a`,
				`components.schemas.S.dependentSchemas.b`,
				`components.schemas.S.else`,
				`components.schemas.S.if`,
				`components.schemas.S.items[0]`,
				`components.schemas.S.items[1]`,
				`components.schemas.S.not`,
				`components.schemas.S.oneOf[0]`,
				`components.schemas.S.oneOf[1]`,
				`components.schemas.S.patternProperties.^a`,
				`components.schemas.S.patternProperties.^b`,
				`components.schemas.S.prefixItems[0]`,
				`components.schemas.S.prefixItems[1]`,
				`components.schemas.S.properties.a`,
				`components.schemas.S.properties.b`,
				`components.schemas.S.propertyNames`,
				`components.schemas.S.then`,
				`components.schemas.S.unevaluatedItems`,
				`components.schemas.S.unevaluatedProperties`,
				`components.schemas.T`,
			},
		},
		{
			name:    "keywords OAS 2.0 writes as extensions",
			target:  "2.0",
			message: "'writeOnly: true' written as 'x-write-only: true'",
			inline:  "Schema uses 'writeOnly' which is OAS 3.0+",
			spec: `openapi: 3.1.0
info:
  title: t
  version: "1"
paths: {}
components:
  schemas:
    S:
      writeOnly: true
      properties:
        a:
          writeOnly: true
        b:
          writeOnly: true
      patternProperties:
        "^a":
          writeOnly: true
        "^b":
          writeOnly: true
      additionalProperties:
        writeOnly: true
      items:
        - writeOnly: true
        - writeOnly: true
      allOf:
        - writeOnly: true
        - writeOnly: true
      anyOf:
        - writeOnly: true
        - writeOnly: true
      oneOf:
        - writeOnly: true
        - writeOnly: true
      not:
        writeOnly: true
      additionalItems:
        writeOnly: true
      prefixItems:
        - writeOnly: true
        - writeOnly: true
      contains:
        writeOnly: true
      propertyNames:
        writeOnly: true
      dependentSchemas:
        a:
          writeOnly: true
        b:
          writeOnly: true
      unevaluatedProperties:
        writeOnly: true
      unevaluatedItems:
        writeOnly: true
      contentSchema:
        writeOnly: true
      if:
        writeOnly: true
      then:
        writeOnly: true
      else:
        writeOnly: true
      $defs:
        d1:
          writeOnly: true
        d2:
          writeOnly: true
    T:
      writeOnly: true
`,
			want: []string{
				`components.schemas.S`,
				`components.schemas.S.$defs.d1`,
				`components.schemas.S.$defs.d2`,
				`components.schemas.S.additionalItems`,
				`components.schemas.S.additionalProperties`,
				`components.schemas.S.allOf[0]`,
				`components.schemas.S.allOf[1]`,
				`components.schemas.S.anyOf[0]`,
				`components.schemas.S.anyOf[1]`,
				`components.schemas.S.contains`,
				`components.schemas.S.contentSchema`,
				`components.schemas.S.dependentSchemas.a`,
				`components.schemas.S.dependentSchemas.b`,
				`components.schemas.S.else`,
				`components.schemas.S.if`,
				`components.schemas.S.items[0]`,
				`components.schemas.S.items[1]`,
				`components.schemas.S.not`,
				`components.schemas.S.oneOf[0]`,
				`components.schemas.S.oneOf[1]`,
				`components.schemas.S.patternProperties.^a`,
				`components.schemas.S.patternProperties.^b`,
				`components.schemas.S.prefixItems[0]`,
				`components.schemas.S.prefixItems[1]`,
				`components.schemas.S.properties.a`,
				`components.schemas.S.properties.b`,
				`components.schemas.S.propertyNames`,
				`components.schemas.S.then`,
				`components.schemas.S.unevaluatedItems`,
				`components.schemas.S.unevaluatedProperties`,
				`components.schemas.T`,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := parser.ParseWithOptions(parser.WithBytes([]byte(tt.spec)))
			require.NoError(t, err)
			result, err := New().ConvertParsed(*parsed, tt.target)
			require.NoError(t, err)

			var got []string
			for _, issue := range result.Issues {
				if strings.HasPrefix(issue.Message, tt.message) {
					got = append(got, issue.Path)
				}
			}
			slices.Sort(got)
			assert.Equal(t, tt.want, got)

			if tt.inline == "" {
				return
			}
			doc, ok := parsed.Document.(*parser.OAS3Document)
			require.True(t, ok)
			inline := &ConversionResult{SourceOASVersion: parsed.OASVersion}
			for name, schema := range doc.Components.Schemas {
				walkSchemaFeatures(New(), schema, inline, docpath.RouteOf("components.schemas."+name), true)
			}
			got = got[:0]
			for _, issue := range inline.Issues {
				if strings.HasPrefix(issue.Message, tt.inline) {
					got = append(got, issue.Path)
				}
			}
			slices.Sort(got)
			assert.Equal(t, tt.want, got, "inline")
		})
	}
}
