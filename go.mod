module github.com/erraggy/oastools

go 1.26.12

require (
	github.com/modelcontextprotocol/go-sdk v1.8.0
	github.com/stretchr/testify v1.12.1
	// Not pinned below v4.0.0 any more: Go builds a program with the highest
	// version anything in it asks for, other modules ask for v4.0.0, and
	// oastools did not build beside it. Measured against v4.0.0-rc.4, the last
	// version before loading and dumping became a three-stage pipeline, it
	// costs +10-16% allocations and +2-6% bytes on a YAML parse, +42-49%
	// allocations and +8-10% bytes on yaml.Marshal of a document, +37% and
	// +16% on BuilderMarshal, +51% and +15% on JoinWriteResult. JSON read and
	// written without the YAML library is unchanged. Before the next bump, run
	// the parser, joiner and builder benchmarks and make newest-yaml-check.
	go.yaml.in/yaml/v4 v4.0.0
	golang.org/x/text v0.44.0
	golang.org/x/tools v0.53.0
)

require (
	github.com/google/jsonschema-go v0.4.3 // indirect
	github.com/segmentio/asm v1.2.1 // indirect
	github.com/segmentio/encoding v0.5.4 // indirect
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/oauth2 v0.36.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/time v0.15.0 // indirect
)
