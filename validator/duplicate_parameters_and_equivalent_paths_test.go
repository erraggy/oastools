package validator

import (
	"testing"
)

func TestValidator_DuplicateParameters_Issue607(t *testing.T) {
	spec := `
openapi: 3.0.4
info:
  title: Test API
  version: 1.0.0
paths:
  /items/{id}:
    parameters:
      - name: id
        in: path
        required: true
        schema:
          type: string
      - name: id
        in: path
        required: true
        schema:
          type: string
    get:
      parameters:
        - $ref: '#/components/parameters/limit'
        - $ref: '#/components/parameters/limit'
      responses:
        '200':
          description: OK
  /items/{itemId}:
    get:
      parameters:
        - name: itemId
          in: path
          required: true
          schema:
            type: string
      responses:
        '200':
          description: OK
components:
  parameters:
    limit:
      name: limit
      in: query
      schema:
        type: integer
`
	errs := validationErrors(t, spec)
	assertErrorsMatch(t, errs, []string{
		"paths./items/{id}.parameters[1]: Duplicate parameter 'id' in 'path'",
		"paths./items/{id}.get.parameters[1]: Duplicate parameter 'limit' in 'query'",
		"paths./items/{itemId}: Equivalent templated path '/items/{itemId}' conflicts with '/items/{id}'",
	})
}

func TestValidator_DuplicateParameters_DifferentInLocations(t *testing.T) {
	spec := `
openapi: 3.0.4
info:
  title: Test API
  version: 1.0.0
paths:
  /items:
    get:
      parameters:
        - name: filter
          in: query
          schema:
            type: string
        - name: filter
          in: header
          schema:
            type: string
      responses:
        '200':
          description: OK
`
	errs := validationErrors(t, spec)
	assertErrorsMatch(t, errs, nil)
}

func TestValidator_DuplicateParameters_OperationOverride(t *testing.T) {
	spec := `
openapi: 3.0.4
info:
  title: Test API
  version: 1.0.0
paths:
  /items:
    parameters:
      - name: limit
        in: query
        schema:
          type: integer
    get:
      parameters:
        - name: limit
          in: query
          schema:
            type: integer
      responses:
        '200':
          description: OK
`
	errs := validationErrors(t, spec)
	assertErrorsMatch(t, errs, nil)
}

func TestValidator_EquivalentPaths(t *testing.T) {
	spec := `
openapi: 3.0.4
info:
  title: Test API
  version: 1.0.0
paths:
  /pets/{petId}:
    get:
      parameters:
        - name: petId
          in: path
          required: true
          schema:
            type: string
      responses:
        '200':
          description: OK
  /pets/{id}:
    get:
      parameters:
        - name: id
          in: path
          required: true
          schema:
            type: string
      responses:
        '200':
          description: OK
  /pets/mine:
    get:
      responses:
        '200':
          description: OK
  /users/{userId}/posts/{postId}:
    get:
      parameters:
        - name: userId
          in: path
          required: true
          schema:
            type: string
        - name: postId
          in: path
          required: true
          schema:
            type: string
      responses:
        '200':
          description: OK
  /users/{u}/posts/{p}:
    get:
      parameters:
        - name: u
          in: path
          required: true
          schema:
            type: string
        - name: p
          in: path
          required: true
          schema:
            type: string
      responses:
        '200':
          description: OK
`
	errs := validationErrors(t, spec)
	assertErrorsMatch(t, errs, []string{
		"paths./pets/{petId}: Equivalent templated path '/pets/{petId}' conflicts with '/pets/{id}'",
		"paths./users/{u}/posts/{p}: Equivalent templated path '/users/{u}/posts/{p}' conflicts with '/users/{userId}/posts/{postId}'",
	})
}

func TestValidator_OAS2_DuplicateParameters_And_EquivalentPaths(t *testing.T) {
	spec := `
swagger: "2.0"
info:
  title: Swagger 2.0 Test
  version: 1.0.0
paths:
  /pets/{id}:
    parameters:
      - name: id
        in: path
        required: true
        type: string
      - name: id
        in: path
        required: true
        type: string
    get:
      parameters:
        - name: limit
          in: query
          type: integer
        - name: limit
          in: query
          type: integer
      responses:
        200:
          description: OK
  /pets/{pet_id}:
    get:
      parameters:
        - name: pet_id
          in: path
          required: true
          type: string
      responses:
        200:
          description: OK
`
	errs := validationErrors(t, spec)
	assertErrorsMatch(t, errs, []string{
		"paths./pets/{id}.parameters[1]: Duplicate parameter 'id' in 'path'",
		"paths./pets/{id}.get.parameters[1]: Duplicate parameter 'limit' in 'query'",
		"paths./pets/{pet_id}: Equivalent templated path '/pets/{pet_id}' conflicts with '/pets/{id}'",
	})
}

func TestValidator_OAS31_ComponentPathItems_DuplicateParameters(t *testing.T) {
	spec := `
openapi: 3.1.0
info:
  title: OAS 3.1 Components PathItems
  version: 1.0.0
paths: {}
components:
  pathItems:
    SharedItem:
      parameters:
        - name: id
          in: path
          required: true
          schema:
            type: string
        - name: id
          in: path
          required: true
          schema:
            type: string
      get:
        parameters:
          - name: q
            in: query
            schema:
              type: string
          - name: q
            in: query
            schema:
              type: string
        responses:
          '200':
            description: OK
`
	errs := validationErrors(t, spec)
	assertErrorsMatch(t, errs, []string{
		"components.pathItems.SharedItem.parameters[1]: Duplicate parameter 'id' in 'path'",
		"components.pathItems.SharedItem.get.parameters[1]: Duplicate parameter 'q' in 'query'",
	})
}

func TestValidator_OAS31_Webhooks_DuplicateParameters(t *testing.T) {
	spec := `
openapi: 3.1.0
info:
  title: OAS 3.1 Webhooks
  version: 1.0.0
paths: {}
webhooks:
  userEvent:
    parameters:
      - name: eventId
        in: header
        required: true
        schema:
          type: string
      - name: eventId
        in: header
        required: true
        schema:
          type: string
    post:
      parameters:
        - name: signature
          in: header
          required: true
          schema:
            type: string
        - name: signature
          in: header
          required: true
          schema:
            type: string
      responses:
        '200':
          description: OK
`
	errs := validationErrors(t, spec)
	assertErrorsMatch(t, errs, []string{
		"webhooks.userEvent.parameters[1]: Duplicate parameter 'eventId' in 'header'",
		"webhooks.userEvent.post.parameters[1]: Duplicate parameter 'signature' in 'header'",
	})
}
