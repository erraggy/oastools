# Multi-API Merge

Demonstrates merging multiple OpenAPI specifications using the joiner package.

## What You'll Learn

- How to merge microservice specifications into a unified API
- Configuring collision resolution strategies
- Using semantic deduplication for shared schemas
- Understanding merge warnings and collisions

## Prerequisites

- Go 1.26+

## Quick Start

```bash
cd examples/workflows/multi-api-merge
go run main.go
```

## Expected Output

```
Multi-API Merge Workflow
========================

Inputs:
  1. users-api.yaml
  2. orders-api.yaml

[1/4] Configuration:
      Path Strategy: fail-on-paths
      Schema Strategy: accept-left
      Semantic Deduplication: true
      Deduplicate Tags: true
      Merge Arrays: true

[2/4] Joining specifications...
      Result Version: 3.0.3
      Collisions Resolved: 1

[3/4] Warnings (2):
      - the documents name different servers, so each document's servers are stated on its own path items and the joined document has none of its own
      - components.schemas 'Error' kept existing value: source /path/to/specs/orders-api.yaml

[4/4] Writing merged specification...
      Output: /tmp/merged-api.yaml

--- Merged API Summary ---
Title: Users API
Version: 1.0.0

Tags: 2
  - users
  - orders

Paths: 4
  - /orders
      served at https://orders.example.com/v1
  - /orders/{orderId}
      served at https://orders.example.com/v1
  - /users
      served at https://users.example.com/v1
  - /users/{userId}
      served at https://users.example.com/v1

Schemas: 4
  - CreateOrderRequest
  - Error
  - Order
  - User

---
Merge completed successfully
```

## Files

| File | Purpose |
|------|---------|
| main.go | Demonstrates the multi-spec merge workflow |
| specs/users-api.yaml | User management microservice spec |
| specs/orders-api.yaml | Order management microservice spec |

## Key Concepts

### Collision Strategies

| Strategy | Behavior |
|----------|----------|
| `StrategyFailOnPaths` | Error if paths conflict |
| `StrategyFailOnCollision` | Error on any component collision |
| `StrategyAcceptLeft` | Keep the first document's version |
| `StrategyAcceptRight` | Keep the second document's version |

### Semantic Deduplication

When `SemanticDeduplication: true`, the joiner identifies structurally identical schemas across documents and consolidates them. In this example:

- Both APIs define an `Error` schema with identical structure
- The joiner recognizes this and keeps a single `Error` schema

### Merge Arrays

When `MergeArrays: true`, root `security` requirements are merged. Tags are combined either way (with deduplication if enabled).

### Servers

The two APIs are served at different hosts, and a `servers` list at the root of a document applies to every path. The joiner therefore states each document's servers on its own path items and leaves the root without any, so every operation stays at the URL its own document gave it. See "Where Paths Are Served" in the [joiner package documentation](https://pkg.go.dev/github.com/erraggy/oastools/joiner#hdr-Where_Paths_Are_Served).

## Use Cases

- **API Gateway composition** - Combine microservice specs into a gateway API
- **Modular documentation** - Split large APIs into manageable parts
- **Multi-team development** - Each team maintains their own spec

## Next Steps

- [Joiner Deep Dive](../../../packages/joiner/) - Complete joiner documentation
- [Breaking Change Detection](../breaking-change-detection/) - Compare merged versions
- [Overlay Transformations](../overlay-transformations/) - Apply post-merge customizations

---

*Generated for [oastools](https://github.com/erraggy/oastools)*
