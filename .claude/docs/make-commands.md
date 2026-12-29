# Make Commands

## Recommended Workflow

After making changes to Go source files:

```bash
make check  # Runs the quality checks (`check-ci`, which is tidy, fmt, lint, lint-md, vuln, build-examples and test, then integration-test-scenarios and corpus-check-vendored) and shows git status; CI runs these on a pull request, and also newest-yaml-check and outside-check, which make check does not run
```

## Building

```bash
make build    # Build binary to bin/oastools
make install  # Install to $GOPATH/bin
```

## Testing

```bash
make test          # Run tests with coverage (parallel, fast)
make test-quick    # Run tests quickly (no coverage, for rapid iteration)
make test-full     # Run comprehensive tests with race detection
make test-coverage # Generate and view HTML coverage report
```

## Code Quality

```bash
make fmt      # Format all Go code
make vet      # Run go vet
make lint         # Run golangci-lint
make lint-install # Install the golangci-lint version the Makefile pins
make lint-md      # Lint markdown files (markdownlint-cli2)
make vuln         # govulncheck at the version pinned in the Makefile (needs network; part of make check)
make newest-yaml-check # Build and run a program using oastools beside the newest YAML library and kin-openapi (needs network; not part of make check)
```

## Maintenance

```bash
make deps  # Download and tidy dependencies
make clean # Remove build artifacts
```

## Documentation

```bash
make docs-prepare  # Run prepare-docs.sh (copies generated files into docs/)
make docs-serve    # Preview locally at http://127.0.0.1:8000 (blocking)
make docs-start    # Start docs server in background
make docs-stop     # Stop background docs server
make docs-build    # Build static site to site/
make docs-clean    # Remove generated docs artifacts
```

For details on source vs generated files, see [docs-website.md](docs-website.md).

## Security

```bash
go run golang.org/x/vuln/cmd/govulncheck@latest ./...  # Check for vulnerabilities
```

For security fix workflows and PR check commands, see [WORKFLOW.md](../../WORKFLOW.md).
