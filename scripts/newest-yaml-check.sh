#!/usr/bin/env bash
# Builds and runs a small module that uses oastools beside the newest release of
# the YAML library and of kin-openapi, and compares what it prints with the text
# kept in testdata/newest-yaml/want.txt.
#
# Go builds a program with the highest version of a module that anything in it
# asks for, so a program that uses oastools can run it with a newer YAML library
# than go.mod names here, and no test of this module sees that. A new release of
# either module can therefore fail this check on a change that touched neither.
#
# Usage: scripts/newest-yaml-check.sh [--record]
#   --record writes want.txt from what the program prints.
set -euo pipefail
unset CDPATH

repo=$(cd -- "$(dirname -- "$0")/.." && pwd)
source_dir="$repo/testdata/newest-yaml"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# quietly runs a command and shows what it printed only when it fails.
quietly() {
    if ! "$@" >"$work/step.log" 2>&1; then
        echo "failed: $*" >&2
        cat "$work/step.log" >&2
        exit 1
    fi
}

cp "$source_dir/main.go" "$work/"
cd -- "$work"
quietly go mod init newestyaml
quietly go mod edit -require github.com/erraggy/oastools@v0.0.0 -replace "github.com/erraggy/oastools=$repo"
quietly go get go.yaml.in/yaml/v4@latest github.com/getkin/kin-openapi@latest
quietly go mod tidy
go list -m go.yaml.in/yaml/v4 github.com/getkin/kin-openapi

go run . >got.txt
if [ "${1:-}" = "--record" ]; then
    cp got.txt "$source_dir/want.txt"
    echo "recorded $source_dir/want.txt"
    exit 0
fi
diff -u "$source_dir/want.txt" got.txt
echo "the output is the text kept in testdata/newest-yaml/want.txt"
