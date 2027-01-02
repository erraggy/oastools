# Build variables
BINARY_NAME=oastools
BUILD_DIR=bin
MAIN_PATH=./cmd/oastools
BENCH_DIR=benchmarks
BENCH_TIME=5s

# The golangci-lint version this repository is checked against. CI installs this
# exact version in both workflows, so `make lint` and CI cannot disagree. Bumping
# it is a deliberate, reviewable change; see issue #413 for why it is pinned.
GOLANGCI_VERSION=v2.16.0

# The govulncheck version `make vuln` runs, fetched with `go run` so nothing has
# to be installed and CI and a laptop run the same scanner. Bumping it is a
# deliberate, reviewable change.
GOVULNCHECK_VERSION=v1.10.0

# The markdownlint-cli2 version `make lint-md` runs, fetched with npx.
MARKDOWNLINT_VERSION=0.25.0

# Allow go commands to automatically download the toolchain version declared in
# go.mod when the local Go binary is older. This is the portable alternative to
# pinning GOROOT/PATH to a specific SDK path.
QUALITY_TARGETS := tidy fmt test test-quick test-race test-full test-coverage corpus-download corpus-update corpus-record corpus-check corpus-check-vendored test-corpus test-corpus-short integration-test integration-test-scenarios integration-test-debug count-tests count-benchmarks lint vet vuln build-examples check check-ci
$(QUALITY_TARGETS): export GOTOOLCHAIN = auto

# Default target
all: build

# =============================================================================
# Build Targets
# =============================================================================

## build: Build the binary
.PHONY: build
build:
	@echo "Building $(BINARY_NAME)..."
	@mkdir -p $(BUILD_DIR)
	go build -o $(BUILD_DIR)/$(BINARY_NAME) $(MAIN_PATH)

## install: Install the binary
.PHONY: install
install:
	@echo "Installing $(BINARY_NAME)..."
	go install $(MAIN_PATH)

## run: Run the CLI with arguments (usage: make run ARGS="generate -server ...")
.PHONY: run
run:
	@go run $(MAIN_PATH) $(ARGS)

## clean: Clean build artifacts and benchmark outputs
.PHONY: clean
clean:
	@echo "Cleaning..."
	@rm -rf $(BUILD_DIR)
	@rm -rf dist/
	@rm -f coverage.txt coverage.html
	@rm -f benchmark-*.txt
	@rm -rf site/
	@rm -rf .tmp/

# =============================================================================
# Test Targets
# =============================================================================

## test: Run tests with coverage (parallel execution for speed)
## Note: Fuzz tests are skipped in regular test runs. Use 'make test-fuzz-parse' to run them separately.
##
## -coverpkg=./... credits a test to the package it exercises, not only the one it
## lives in. Go attributes coverage per-package by default, which discards
## everything a test in one package covers in another.
.PHONY: test
test:
	@echo "Running tests..."
ifeq ("$(shell command -v gotestsum)", "")
	go test -coverpkg=./... -coverprofile=coverage.txt -covermode=atomic -timeout=5m -skip='^Fuzz' ./...
else
	gotestsum --format testname -- -coverpkg=./... -coverprofile=coverage.txt -covermode=atomic -timeout=5m -failfast -skip='^Fuzz' ./...
endif

## test-quick: Run tests quickly for rapid iteration (no coverage, short mode)
.PHONY: test-quick
test-quick:
	@echo "Running quick tests..."
	go test -short -skip='^Fuzz' ./...

## test-race: Run tests with race detector (slower, thorough race detection)
.PHONY: test-race
test-race:
	@echo "Running tests with race detector (this may take several minutes)..."
ifeq ("$(shell command -v gotestsum)", "")
	GORACE="halt_on_error=1" GOMAXPROCS=1 go test -v -race -short -timeout=10m -p=1 -parallel=1 -skip='^Fuzz' ./...
else
	GORACE="halt_on_error=1" GOMAXPROCS=1 gotestsum --format testname -- -v -race -short -timeout=10m -failfast -p=1 -parallel=1 -skip='^Fuzz' ./...
endif

## test-full: Run comprehensive tests including race detection and all test modes
.PHONY: test-full
test-full:
	@echo "Running comprehensive tests (this may take several minutes)..."
	@echo ""
	@echo "Phase 1: Unit tests with race detection..."
	GORACE="halt_on_error=1" go test -race -short -timeout=10m -skip='^Fuzz' ./...
	@echo ""
	@echo "Phase 2: Full test suite with coverage..."
	go test -v -coverprofile=coverage.txt -covermode=atomic -timeout=10m -skip='^Fuzz' ./...
	@echo ""
	@echo "Comprehensive tests complete."

## test-coverage: Run tests with coverage report
.PHONY: test-coverage
test-coverage: test
	@echo "Generating coverage report..."
	go tool cover -html=coverage.txt -o coverage.html
	@echo "Coverage report generated at coverage.html"

## integration-test: Run every integration test under -tags=integration, the corpus records included
.PHONY: integration-test
integration-test:
	@echo "Running integration tests..."
	go test -tags=integration ./integration/... -v -count=1 -timeout=30m

## integration-test-scenarios: Run the scenarios and harness tests CI runs (no corpus download)
.PHONY: integration-test-scenarios
integration-test-scenarios:
	@echo "Running integration scenarios..."
	go test -tags=integration ./integration ./integration/harness -v -count=1 -timeout=10m

## integration-test-debug: Run integration tests with debug output
.PHONY: integration-test-debug
integration-test-debug:
	INTEGRATION_DEBUG=1 go test -tags=integration ./integration/... -v -count=1 -timeout=30m

## test-fuzz-parse: Run fuzz tests for parser (default: 1m30s, override with FUZZ_TIME, optionally set FUZZ_LOG=1 to save output)
.PHONY: test-fuzz-parse
test-fuzz-parse:
	@echo "Running fuzz tests for ParseBytes..."
	@FUZZ_TIME=$${FUZZ_TIME:-1m30s}; \
	FUZZ_LOG=$${FUZZ_LOG:-0}; \
	echo "Fuzz time: $${FUZZ_TIME}"; \
	if [ "$$FUZZ_LOG" = "1" ]; then \
		TIMESTAMP=$$(date +%Y%m%d-%H%M%S); \
		LOG_FILE="fuzz-parse-$${TIMESTAMP}.log"; \
		echo "Saving output to: $${LOG_FILE}"; \
		go test -v ./parser -run=^$$ -fuzz=FuzzParseBytes -fuzztime=$${FUZZ_TIME} -fuzzminimizetime=30s -parallel=4 2>&1 | tee "$${LOG_FILE}"; \
		echo ""; \
		echo "Fuzz log saved to: $${LOG_FILE}"; \
	else \
		go test -v ./parser -run=^$$ -fuzz=FuzzParseBytes -fuzztime=$${FUZZ_TIME} -fuzzminimizetime=30s -parallel=4; \
	fi
	@echo ""
	@echo "Fuzz corpus stored in: parser/testdata/fuzz/FuzzParseBytes"
	@echo ""
	@echo "To re-run a specific failing input: go test ./parser -run=FuzzParseBytes/<hash>"
	@echo "To save fuzz output to a log file: FUZZ_LOG=1 make test-fuzz-parse"

## count-tests: Count all test runs including subtests
.PHONY: count-tests
count-tests:
	@echo "Counting test runs (includes table-driven subtests)..."
	@go test -v ./... 2>&1 | grep -c "=== RUN" || echo "0"

## count-benchmarks: Count all benchmark runs including sub-benchmarks
.PHONY: count-benchmarks
count-benchmarks:
	@echo "Counting benchmark runs (includes parameterized cases)..."
	@go test -bench=. -benchtime=1x ./... 2>&1 | grep -c "^Benchmark" || echo "0"

# =============================================================================
# Code Quality Targets
# =============================================================================

## lint: Run linter
.PHONY: lint
lint:
	@echo "Running linter..."
	@if ! command -v golangci-lint >/dev/null 2>&1; then \
		echo "golangci-lint not installed. Install $(GOLANGCI_VERSION) with:"; \
		echo "  make lint-install"; \
		exit 1; \
	fi
	@installed=$$(golangci-lint --version 2>/dev/null | grep -oE 'version [0-9]+\.[0-9]+\.[0-9]+' | cut -d' ' -f2); \
	if [ "v$$installed" != "$(GOLANGCI_VERSION)" ]; then \
		echo "golangci-lint v$$installed is installed, but this repository pins $(GOLANGCI_VERSION)."; \
		echo "Findings will not match CI. Install the pinned version with:"; \
		echo "  make lint-install"; \
		exit 1; \
	fi
	@golangci-lint run ./...

## lint-install: Install the pinned golangci-lint version
.PHONY: lint-install
lint-install:
	@echo "Installing golangci-lint $(GOLANGCI_VERSION)..."
	@curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/$(GOLANGCI_VERSION)/install.sh \
		| sh -s -- -b $$(go env GOPATH)/bin $(GOLANGCI_VERSION)

## fmt: Format code
.PHONY: fmt
fmt:
	@echo "Formatting code..."
	go fmt ./...

## vet: Run go vet
.PHONY: vet
vet:
	@echo "Running go vet..."
	go vet ./...

## newest-yaml-check: Build and run a module using oastools beside the newest YAML library and kin-openapi
.PHONY: newest-yaml-check
newest-yaml-check:
	@scripts/newest-yaml-check.sh

## build-examples: Build every example module
.PHONY: build-examples
build-examples:
	@echo "Building example modules..."
	@modules=$$(find examples -name go.mod -exec dirname {} \; | sort); \
	if [ -z "$$modules" ]; then \
		echo "No example modules found under examples/."; \
		exit 1; \
	fi; \
	failed=""; \
	for dir in $$modules; do \
		if ! pkgs=$$(go -C "$$dir" list ./...); then \
			failed="$$failed $$dir"; \
			continue; \
		fi; \
		for pkg in $$pkgs; do \
			if ! go -C "$$dir" build -o /dev/null "$$pkg" 2>&1; then \
				failed="$$failed $$dir($$pkg)"; \
				break; \
			fi; \
		done; \
	done; \
	if [ -n "$$failed" ]; then \
		echo "Example modules failed to build:"; \
		for dir in $$failed; do echo "  $$dir"; done; \
		echo "A stale go.sum is the usual cause: run 'go -C <dir> mod tidy'."; \
		echo "Any other error above is a real fault in the example itself."; \
		exit 1; \
	fi; \
	echo "All $$(echo $$modules | wc -w | tr -d ' ') example modules build."

## lint-md: Lint markdown files
.PHONY: lint-md
lint-md:
	@echo "Linting markdown..."
	@if command -v npx >/dev/null 2>&1; then \
		npx --yes markdownlint-cli2@$(MARKDOWNLINT_VERSION); \
	else \
		echo "npx not found (Node.js required). Skipping markdown lint."; \
	fi

## vuln: Check for known vulnerabilities in the module's dependencies and the standard library (govulncheck)
## Needs network access: it reads the Go vulnerability database. It reports only
## vulnerabilities in code this module can actually call, and fails if there is one.
.PHONY: vuln
vuln:
	@echo "Running govulncheck $(GOVULNCHECK_VERSION)..."
	@go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

## check: Run check-ci, integration-test-scenarios and corpus-check-vendored, then git status
##
## CI runs these on a pull request, and also newest-yaml-check and
## outside-check, which this target does not run. The corpus-check of CI compares
## the records of the committed corpus documents, the only ones it has, and
## corpus-check-vendored compares the same ones. The race detector and the docs
## build run on main only.
.PHONY: check
check: check-ci integration-test-scenarios corpus-check-vendored
	@echo "Running git status..."
	@git status

## check-ci: Run tidy, fmt, lint, lint-md, vuln, build-examples, and test
##
## The build job of CI runs this. The integration job of CI runs the
## integration scenarios and corpus-check, which check covers with
## integration-test-scenarios and corpus-check-vendored.
.PHONY: check-ci
check-ci: tidy fmt lint lint-md vuln build-examples test

# =============================================================================
# Dependency Targets
# =============================================================================

## deps: Download dependencies
.PHONY: deps
deps:
	@echo "Downloading dependencies..."
	go mod download
	go mod tidy

## tidy: Tidy go modules
.PHONY: tidy
tidy:
	@echo "Tidying go modules..."
	go mod tidy

# =============================================================================
# Benchmark Targets
# =============================================================================

## bench: Run all benchmarks
.PHONY: bench
bench:
	@echo "Running all benchmarks ($(BENCH_TIME) per benchmark)..."
	@go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./parser ./validator ./fixer ./httpvalidator ./converter ./joiner ./differ ./generator ./builder

## bench-parser: Run parser benchmarks only
.PHONY: bench-parser
bench-parser:
	@echo "Running parser benchmarks..."
	@go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./parser

## bench-validator: Run validator benchmarks only
.PHONY: bench-validator
bench-validator:
	@echo "Running validator benchmarks..."
	@go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./validator

## bench-fixer: Run fixer benchmarks only
.PHONY: bench-fixer
bench-fixer:
	@echo "Running fixer benchmarks..."
	@go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./fixer

## bench-httpvalidator: Run httpvalidator benchmarks only
.PHONY: bench-httpvalidator
bench-httpvalidator:
	@echo "Running httpvalidator benchmarks..."
	@go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./httpvalidator

## bench-converter: Run converter benchmarks only
.PHONY: bench-converter
bench-converter:
	@echo "Running converter benchmarks..."
	@go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./converter

## bench-joiner: Run joiner benchmarks only
.PHONY: bench-joiner
bench-joiner:
	@echo "Running joiner benchmarks..."
	@go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./joiner

## bench-differ: Run differ benchmarks only
.PHONY: bench-differ
bench-differ:
	@echo "Running differ benchmarks..."
	@go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./differ

## bench-generator: Run generator benchmarks only
.PHONY: bench-generator
bench-generator:
	@echo "Running generator benchmarks..."
	@go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./generator

## bench-builder: Run builder benchmarks only
.PHONY: bench-builder
bench-builder:
	@echo "Running builder benchmarks..."
	@go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./builder

## bench-overlay: Run overlay and jsonpath benchmarks only
.PHONY: bench-overlay
bench-overlay:
	@echo "Running overlay benchmarks..."
	@go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./overlay ./internal/jsonpath

## bench-save: Run all benchmarks and save to timestamped file
.PHONY: bench-save
bench-save:
	@echo "Running benchmarks and saving results..."
	@TIMESTAMP=$$(date +%Y%m%d-%H%M%S); \
	OUTPUT_FILE="benchmark-$${TIMESTAMP}.txt"; \
	go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./parser ./validator ./fixer ./httpvalidator ./converter ./joiner ./differ ./generator ./builder ./overlay ./internal/jsonpath ./internal/docpath 2>&1 | tee "$${OUTPUT_FILE}"; \
	echo ""; \
	echo "Benchmark results saved to: $${OUTPUT_FILE}"

## bench-baseline: Run benchmarks and update baseline file
.PHONY: bench-baseline
bench-baseline:
	@echo "Running benchmarks and updating baseline..."
	@go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./parser ./validator ./fixer ./httpvalidator ./converter ./joiner ./differ ./generator ./builder ./overlay ./internal/jsonpath ./internal/docpath 2>&1 | tee benchmark-baseline.txt
	@echo ""
	@echo "Baseline updated: benchmark-baseline.txt"

## bench-release: Run benchmarks for upcoming release (usage: make bench-release VERSION=v1.19.1)
## Note: Corpus benchmarks require -tags=corpus and are excluded by default.
## Use 'make bench-corpus' to run corpus benchmarks separately.
.PHONY: bench-release
bench-release:
	@if [ -z "$(VERSION)" ]; then \
		echo "Error: VERSION required"; \
		echo "Usage: make bench-release VERSION=v1.19.1"; \
		exit 1; \
	fi
	@echo "Running benchmarks for $(VERSION)..."
	@go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./parser ./validator ./fixer ./converter ./joiner ./differ ./generator ./builder ./overlay ./httpvalidator 2>&1 | tee "$(BENCH_DIR)/benchmark-$(VERSION).txt"
	@echo ""
	@echo "Benchmark saved to: $(BENCH_DIR)/benchmark-$(VERSION).txt"
	@echo ""
	@./scripts/compare-with-previous.sh "$(VERSION)" || true

## bench-quick: Run I/O-isolated benchmarks only (~2 min)
## Use for quick regression checks during development. Matches *Core, *Parsed, *Bytes benchmarks.
.PHONY: bench-quick
bench-quick:
	@echo "Running quick benchmarks (I/O-isolated only, 2s per benchmark)..."
	@go test -bench='Core|Parsed|Bytes' -benchmem -benchtime=2s -timeout=10m ./parser ./validator ./fixer ./converter ./joiner ./differ ./generator ./builder

## bench-fast: Run full benchmarks with reduced iteration time (~5-7 min)
## Faster than default but covers all benchmarks.
.PHONY: bench-fast
bench-fast:
	@echo "Running fast benchmarks (1s per benchmark)..."
	@$(MAKE) bench BENCH_TIME=1s

## bench-parallel: Run benchmarks in parallel across packages (local only)
## Faster wall-clock time but may have CPU contention. Results are interleaved.
.PHONY: bench-parallel
bench-parallel:
	@echo "Running benchmarks in parallel ($(BENCH_TIME) per benchmark)..."
	@for pkg in parser validator fixer httpvalidator converter joiner differ generator builder; do \
		go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -timeout=15m ./$$pkg & \
	done; wait
	@echo ""
	@echo "Parallel benchmark run complete."

## bench-compare: Compare two benchmark files (usage: make bench-compare OLD=file1.txt NEW=file2.txt)
.PHONY: bench-compare
bench-compare:
	@if [ -z "$(OLD)" ] || [ -z "$(NEW)" ]; then \
		echo "Error: Please specify OLD and NEW benchmark files"; \
		echo "Usage: make bench-compare OLD=benchmark-baseline.txt NEW=benchmark-20251117.txt"; \
		exit 1; \
	fi
	@if command -v benchstat >/dev/null 2>&1; then \
		echo "Comparing $(OLD) vs $(NEW)..."; \
		benchstat "$(OLD)" "$(NEW)"; \
	else \
		echo "benchstat not installed. Install it with:"; \
		echo "  go install golang.org/x/perf/cmd/benchstat@latest"; \
		echo ""; \
		echo "Showing simple diff instead:"; \
		echo ""; \
		diff -u "$(OLD)" "$(NEW)" || true; \
	fi

## bench-clean: Remove timestamped benchmark and fuzz output files (preserves baseline and corpus)
.PHONY: bench-clean
bench-clean:
	@echo "Cleaning benchmark and fuzz outputs..."
	@rm -f benchmark-[0-9]*.txt
	@rm -f cpu-profile-*.prof
	@rm -f mem-profile-*.prof
	@rm -f fuzz-parse-*.log
	@echo "Benchmark and fuzz outputs cleaned (baseline and corpus preserved)"

# =============================================================================
# Profiling Targets
# =============================================================================

## bench-cpu: Run benchmarks with CPU profiling
.PHONY: bench-cpu
bench-cpu:
	@echo "Running benchmarks with CPU profiling..."
	@TIMESTAMP=$$(date +%Y%m%d-%H%M%S); \
	PROFILE_FILE="cpu-profile-$${TIMESTAMP}.prof"; \
	go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -cpuprofile="$${PROFILE_FILE}" ./parser ./validator ./converter ./joiner ./differ ./builder; \
	echo ""; \
	echo "CPU profile saved to: $${PROFILE_FILE}"; \
	echo "Analyze with: go tool pprof $${PROFILE_FILE}"

## bench-mem: Run benchmarks with memory profiling
.PHONY: bench-mem
bench-mem:
	@echo "Running benchmarks with memory profiling..."
	@TIMESTAMP=$$(date +%Y%m%d-%H%M%S); \
	PROFILE_FILE="mem-profile-$${TIMESTAMP}.prof"; \
	go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -memprofile="$${PROFILE_FILE}" ./parser ./validator ./converter ./joiner ./differ ./builder; \
	echo ""; \
	echo "Memory profile saved to: $${PROFILE_FILE}"; \
	echo "Analyze with: go tool pprof $${PROFILE_FILE}"

## bench-profile: Run benchmarks with both CPU and memory profiling
.PHONY: bench-profile
bench-profile:
	@echo "Running benchmarks with CPU and memory profiling..."
	@TIMESTAMP=$$(date +%Y%m%d-%H%M%S); \
	CPU_PROFILE="cpu-profile-$${TIMESTAMP}.prof"; \
	MEM_PROFILE="mem-profile-$${TIMESTAMP}.prof"; \
	go test -bench=. -benchmem -benchtime=$(BENCH_TIME) -cpuprofile="$${CPU_PROFILE}" -memprofile="$${MEM_PROFILE}" ./parser ./validator ./converter ./joiner ./differ ./builder; \
	echo ""; \
	echo "CPU profile saved to: $${CPU_PROFILE}"; \
	echo "Memory profile saved to: $${MEM_PROFILE}"; \
	echo "Analyze with: go tool pprof <profile-file>"

# =============================================================================
# Release Targets
# =============================================================================

## release-test: Test GoReleaser configuration locally (creates dist/ without publishing)
.PHONY: release-test
release-test:
	@echo "Testing GoReleaser configuration (snapshot mode)..."
	@if ! command -v goreleaser >/dev/null 2>&1; then \
		echo "Error: goreleaser not installed. Install it with:"; \
		echo "  brew install goreleaser"; \
		exit 1; \
	fi
	@goreleaser release --snapshot --clean
	@echo ""
	@echo "Test successful! Check dist/ directory for generated artifacts."
	@echo "To clean up: make release-clean"
	@echo ""
	@echo "To create a real release, use:"
	@echo "  gh release create vX.Y.Z --title \"vX.Y.Z - Description\" --notes \"...\""

## release-clean: Clean GoReleaser artifacts from local testing
.PHONY: release-clean
release-clean:
	@echo "Cleaning release artifacts..."
	@rm -rf dist/
	@echo "Release artifacts cleaned"

# =============================================================================
# Corpus Testing Targets
# =============================================================================

## corpus-download: Download the corpus pinned in internal/corpustest/sources.json
.PHONY: corpus-download
corpus-download:
	@go run ./internal/corpustest/cmd/corpus download

## corpus-update: Move each corpus pin to its branch's current head and rewrite the manifest
.PHONY: corpus-update
corpus-update:
	@go run ./internal/corpustest/cmd/corpus update
	@echo "Review 'git diff internal/corpustest/sources.json testdata/corpus/vendored', then run 'make corpus-download' and 'make corpus-record' and review 'git diff testdata/corpus/records' before committing."

## corpus-clean: Remove downloaded corpus files (keeps the vendored ones)
.PHONY: corpus-clean
corpus-clean:
	@echo "Cleaning corpus files..."
	@rm -f testdata/corpus/*.json testdata/corpus/*.yaml testdata/corpus/*.yml
	@echo "Corpus files removed (README.md and vendored/ preserved)"

## test-corpus: Run the TestCorpus_ tests outside integration/corpus, which needs -tags=integration (requires corpus-download; the records are corpus-check)
.PHONY: test-corpus
test-corpus:
	@echo "Running corpus integration tests..."
	@go test -v -count=1 ./... -run 'TestCorpus_'

## test-corpus-short: Run the TestCorpus_ tests outside integration/corpus in short mode, excluding the specs marked large (requires corpus-download)
.PHONY: test-corpus-short
test-corpus-short:
	@echo "Running corpus integration tests (short mode, excludes large specs)..."
	@go test -v -short -tags=short -count=1 ./... -run 'TestCorpus_'

# corpus-records runs TestCorpusRecords with the arguments given, verbosely,
# through awk: without go test's package result line ("ok", two spaces, a tab),
# or with any line starting "FAIL", awk prints the whole output and fails;
# otherwise it prints the result line and, when documents were skipped for not
# being cached, how many.
corpus-records = go test -tags=integration ./integration/corpus -run '^TestCorpusRecords$$' -count=1 -timeout=30m -v $(1) 2>&1 | awk ' \
	{ out[NR] = $$0 } \
	/^ok  \t/ { ok = $$0 } \
	/^FAIL/ { failed = 1 } \
	/^    --- SKIP: TestCorpusRecords\// { skipped++ } \
	/^    --- PASS: TestCorpusRecords\// && !/NoStrayRecords/ { ran++ } \
	END { \
		if (ok == "" || failed) { for (i = 1; i <= NR; i++) print out[i]; exit 1 } \
		print ok; \
		if (skipped > 0) printf "corpus records: %d documents checked, %d skipped as not cached (run make corpus-download)\n", ran, skipped \
	}'

## corpus-record: Rewrite testdata/corpus/records from the cached corpus documents
.PHONY: corpus-record
corpus-record:
	@$(call corpus-records,-corpus.update)
	@echo "Review 'git diff testdata/corpus/records' before committing."

## corpus-check: Compare each cached corpus document's record with testdata/corpus/records
.PHONY: corpus-check
corpus-check:
	@$(call corpus-records,)

## corpus-check-vendored: Compare the records of the committed corpus documents only, as CI does
.PHONY: corpus-check-vendored
corpus-check-vendored:
	@$(call corpus-records,-corpus.vendored)

## bench-corpus: Run corpus benchmarks (requires -tags=corpus)
## Note: Corpus benchmarks require large specs and more memory.
## These are excluded from regular benchmark runs to prevent memory exhaustion.
.PHONY: bench-corpus
bench-corpus:
	@echo "Running corpus benchmarks (requires -tags=corpus)..."
	@go test -tags=corpus -bench='BenchmarkCorpus' -benchmem -benchtime=$(BENCH_TIME) ./parser ./validator ./fixer ./differ ./joiner ./converter ./builder

# =============================================================================
# Conformance Suite Targets
# =============================================================================
# Unlike the corpus, these fixtures are committed. They are vendored from the
# OpenAPI Specification repository at an exact commit, so measuring conformance
# needs no network and cannot drift under a branch that moved.

## conformance-vendor: Re-materialize the vendored OAI suite at its pinned commits
.PHONY: conformance-vendor
conformance-vendor:
	@./scripts/conformance-vendor.sh

## conformance-update: Move the pins to each ref's current head, then re-vendor
.PHONY: conformance-update
conformance-update:
	@./scripts/conformance-vendor.sh --update

# =============================================================================
# Outside Verdict Targets
# =============================================================================
# The verdicts of a JSON Schema validator that is not part of this module are
# committed, so go test needs no Python. Neither target is part of check.

OUTSIDE_PYTHON ?= python3
OUTSIDE_DIR := differ/testdata/outside

## outside-record: Rewrite the verdicts of Python jsonschema on differ/testdata/outside/cases.json
.PHONY: outside-record
outside-record:
	@"$(OUTSIDE_PYTHON)" -I scripts/outside-verdicts.py $(OUTSIDE_DIR)/cases.json $(OUTSIDE_DIR)/verdicts.json

## outside-check: Record the verdicts again and fail when they differ from the committed ones
.PHONY: outside-check
outside-check:
	@"$(OUTSIDE_PYTHON)" -I scripts/outside-verdicts.py --check $(OUTSIDE_DIR)/cases.json $(OUTSIDE_DIR)/verdicts.json

# =============================================================================
# Documentation Targets
# =============================================================================

## docs-prepare: Prepare documentation files
.PHONY: docs-prepare
docs-prepare:
	@chmod +x scripts/prepare-docs.sh
	@./scripts/prepare-docs.sh

## docs-build: Build static documentation site
.PHONY: docs-build
docs-build: docs-prepare
	@echo "Building documentation..."
	@if command -v mkdocs >/dev/null 2>&1; then \
		mkdocs build; \
	elif [ -f "$(HOME)/Library/Python/3.9/bin/mkdocs" ]; then \
		"$(HOME)/Library/Python/3.9/bin/mkdocs" build; \
	else \
		echo "Error: mkdocs not found. Please install it or add it to your PATH."; \
		exit 1; \
	fi

## docs-serve: Serve documentation locally (blocking)
.PHONY: docs-serve
docs-serve: docs-prepare
	@echo "Serving documentation at http://127.0.0.1:8000/oastools/ ..."
	@if command -v mkdocs >/dev/null 2>&1; then \
		mkdocs serve --dev-addr 127.0.0.1:8000; \
	elif [ -f "$(HOME)/Library/Python/3.9/bin/mkdocs" ]; then \
		"$(HOME)/Library/Python/3.9/bin/mkdocs" serve --dev-addr 127.0.0.1:8000; \
	else \
		echo "Error: mkdocs not found."; \
		exit 1; \
	fi

## docs-start: Start documentation server in background
.PHONY: docs-start
docs-start: docs-prepare
	@echo "Starting documentation server in background..."
	@mkdir -p .tmp
	@if command -v mkdocs >/dev/null 2>&1; then \
		nohup mkdocs serve --dev-addr 127.0.0.1:8000 > .tmp/mkdocs.log 2>&1 & echo $$! > .tmp/mkdocs.pid; \
	elif [ -f "$(HOME)/Library/Python/3.9/bin/mkdocs" ]; then \
		nohup "$(HOME)/Library/Python/3.9/bin/mkdocs" serve --dev-addr 127.0.0.1:8000 > .tmp/mkdocs.log 2>&1 & echo $$! > .tmp/mkdocs.pid; \
	else \
		echo "Error: mkdocs not found."; \
		exit 1; \
	fi
	@echo "Server started. Logs: .tmp/mkdocs.log"
	@echo "Stop with: make docs-stop"

## docs-stop: Stop background documentation server
.PHONY: docs-stop
docs-stop:
	@if [ -f .tmp/mkdocs.pid ]; then \
		kill $$(cat .tmp/mkdocs.pid) 2>/dev/null || true; \
		rm .tmp/mkdocs.pid; \
		echo "Server stopped."; \
	else \
		echo "No PID file found. Trying pkill mkdocs..."; \
		pkill -f "mkdocs serve" || echo "No mkdocs server found."; \
	fi

## docs-clean: Clean documentation artifacts
.PHONY: docs-clean
docs-clean:
	@echo "Cleaning documentation..."
	@rm -rf site/
	@rm -rf .tmp/
	@rm -f mkdocs.log mkdocs_error.log
	@rm -f docs/index.md.tmp
	@rm -f docs/CONTRIBUTING.md docs/CONTRIBUTORS.md docs/LICENSE.md docs/benchmarks.md
	@rm -rf docs/packages docs/examples

## lint-links: Check for broken links in assembled docs
.PHONY: lint-links
lint-links: docs-prepare
	@echo "Checking links in docs/..."
	@if command -v lychee >/dev/null 2>&1; then \
		lychee --no-progress docs/; \
	else \
		echo "WARNING: lychee not found — link checking SKIPPED." >&2; \
		echo "Install: brew install lychee (or cargo install lychee)" >&2; \
	fi

## docs-check: Full documentation validation (prepare + link check)
.PHONY: docs-check
docs-check: lint-links

# =============================================================================
# Help Target
# =============================================================================

## help: Show this help message
.PHONY: help
help:
	@echo "Usage: make [target]"
	@echo ""
	@echo "Targets:"
	@sed -n 's/^##//p' $(MAKEFILE_LIST) | column -t -s ':' | sed -e 's/^/ /'
	@echo ""
	@echo "Benchmark Configuration:"
	@echo "  BENCH_TIME=<duration>  Benchmark run time per test (default: 5s)"
	@echo "                         Example: make bench BENCH_TIME=10s"
	@echo ""
	@echo "Corpus Testing:"
	@echo "  1. make corpus-download    # Download the pinned specs"
	@echo "  2. make test-corpus-short  # Run tests (excludes large specs)"
	@echo "  3. make test-corpus        # Run the TestCorpus_ tests outside integration/corpus"
	@echo "  4. make corpus-check       # Compare each document's record (testdata/corpus/records)"
	@echo "     make check runs corpus-check-vendored: the committed documents only, as CI does"
	@echo "     make corpus-record      # Rewrite the records after a behavior change"
	@echo "     make corpus-update      # Move the pins, then corpus-download and corpus-record"
	@echo ""
	@echo "Documentation:"
	@echo "  make docs-serve    # Serve docs locally (blocking)"
	@echo "  make docs-start    # Start docs server in background"
	@echo "  make docs-stop     # Stop docs server"
	@echo "  make docs-build    # Build static site"
