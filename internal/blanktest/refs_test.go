package blanktest_test

// refsOAS3 is an OAS 3.2 document whose every kind of component is written
// blank and used from the place that kind is used: by a $ref, or for a security
// scheme by a security requirement naming it. Either resolves to nothing.
const refsOAS3 = `openapi: 3.2.0
info:
  title: refs
  version: "1"
paths:
  /ops:
    parameters:
      - $ref: '#/components/parameters/P'
    post:
      operationId: ops
      security:
        - S: []
      requestBody:
        $ref: '#/components/requestBodies/B'
      callbacks:
        cb:
          $ref: '#/components/callbacks/C'
      responses:
        "200":
          $ref: '#/components/responses/R'
        "201":
          description: ok
          headers:
            X-H:
              $ref: '#/components/headers/H'
          links:
            l:
              $ref: '#/components/links/L'
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Blank'
              examples:
                e:
                  $ref: '#/components/examples/E'
            application/xml:
              $ref: '#/components/mediaTypes/M'
  /item:
    $ref: '#/components/pathItems/I'
webhooks:
  hook:
    $ref: '#/components/pathItems/I'
components:
  schemas:
    Blank:
    Holder:
      type: object
      properties:
        blank:
          $ref: '#/components/schemas/Blank'
      items:
        $ref: '#/components/schemas/Blank'
  responses:
    R:
  parameters:
    P:
  examples:
    E:
  requestBodies:
    B:
  headers:
    H:
  securitySchemes:
    S:
  links:
    L:
  callbacks:
    C:
  pathItems:
    I:
  mediaTypes:
    M:
`

// refsOAS2 is the OAS 2.0 counterpart of refsOAS3, for the kinds of
// definition OAS 2.0 has.
const refsOAS2 = `swagger: "2.0"
info:
  title: refs
  version: "1"
paths:
  /ops:
    parameters:
      - $ref: '#/parameters/P'
    post:
      operationId: ops
      security:
        - S: []
      parameters:
        - $ref: '#/parameters/Body'
      responses:
        "200":
          $ref: '#/responses/R'
        "201":
          description: ok
          schema:
            $ref: '#/definitions/Blank'
definitions:
  Blank:
  Holder:
    type: object
    properties:
      blank:
        $ref: '#/definitions/Blank'
    items:
      $ref: '#/definitions/Blank'
parameters:
  P:
  Body:
responses:
  R:
securityDefinitions:
  S:
`
