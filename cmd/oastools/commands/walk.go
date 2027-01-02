package commands

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/walkcollect"
	"github.com/erraggy/oastools/parser"
)

// HandleWalk routes the walk command to the appropriate subcommand handler.
func HandleWalk(args []string) error {
	if len(args) < 1 {
		printWalkUsage()
		return fmt.Errorf("walk command requires a subcommand")
	}

	subcommand := args[0]

	// Handle --help at walk level
	if subcommand == flagHelpLong || subcommand == "-h" || subcommand == "help" {
		printWalkUsage()
		return nil
	}

	subArgs := args[1:]

	switch subcommand {
	case "operations":
		return handleWalkOperations(subArgs)
	case "schemas":
		return handleWalkSchemas(subArgs)
	case "parameters":
		return handleWalkParameters(subArgs)
	case "responses":
		return handleWalkResponses(subArgs)
	case "security":
		return handleWalkSecurity(subArgs)
	case "paths":
		return handleWalkPaths(subArgs)
	default:
		printWalkUsage()
		return fmt.Errorf("unknown walk subcommand: %s", subcommand)
	}
}

// WalkFlags contains common flags shared by all walk subcommands.
type WalkFlags struct {
	Format      string // Output format: text, json, yaml.
	Quiet       bool   // Suppress headers and decoration for piping.
	Detail      bool   // Show full node instead of summary table.
	Extension   string // Extension filter expression (e.g., "x-internal=true").
	ResolveRefs bool   // Resolve $ref pointers before output.
}

// walkSpecArg returns the one argument a walk subcommand takes. The flag package
// stops at the first argument that is no flag, so a flag written after the file
// would otherwise be ignored and the walk run without it.
func walkSpecArg(fs *flag.FlagSet, subcommand string) (string, error) {
	if fs.NArg() == 1 {
		return fs.Arg(0), nil
	}
	err := fmt.Errorf("walk %s requires exactly one file path, URL, or '-' for stdin", subcommand)
	if late := fs.Arg(1); len(late) > 1 && late[0] == '-' {
		err = fmt.Errorf("%w; write %s before %s", err, late, fs.Arg(0))
	}
	return "", err
}

// parseSpec parses an OAS file from a file path, URL, or stdin ("-").
// When resolveRefs is true, all $ref pointers are resolved during parsing.
//
// A value of the wrong type is not in the returned document, so each one is
// written to stderr.
func parseSpec(specPath string, resolveRefs bool) (*parser.ParseResult, error) {
	p := parser.New()
	p.ResolveRefs = resolveRefs

	var result *parser.ParseResult
	var err error
	if specPath == StdinFilePath {
		p.BaseDir = "." // stdin is the user's own shell: its working directory is the base
		result, err = p.ParseReader(os.Stdin)
	} else {
		result, err = p.Parse(specPath)
	}
	if err != nil {
		return nil, err
	}
	const maxWarnings = 20
	found := 0
	for _, parseErr := range result.Errors {
		if !errors.Is(parseErr, parser.ErrInvalidType) {
			continue
		}
		if found++; found <= maxWarnings {
			Writef(os.Stderr, "Warning: not shown: %s\n", escapeControl(parseErr.Error()))
		}
	}
	if found > maxWarnings {
		Writef(os.Stderr, "Warning: and %d more; run 'oastools validate' to list them.\n", found-maxWarnings)
	}
	return result, nil
}

// renderNoResults prints an informative message when no results match the filters.
func renderNoResults(nodeType string, quiet bool) {
	if !quiet {
		Writef(os.Stderr, "No %s matched the given filters.\n", nodeType)
	}
}

// pathMatcher returns a function that checks if a path template matches a
// pattern. Every template matches an empty one.
// Supports simple glob matching where * matches exactly one path segment
// (e.g., /pets/* matches /pets/123 but not /pets/123/details).
func pathMatcher(pattern string) func(pathTemplate string) bool {
	if pattern == "" {
		return func(string) bool { return true }
	}
	if !strings.Contains(pattern, "*") {
		return func(pathTemplate string) bool { return pathTemplate == pattern }
	}
	patternParts := strings.Split(pattern, "/")
	return walkcollect.OncePerText(func(pathTemplate string) bool {
		return slices.EqualFunc(patternParts, strings.Split(pathTemplate, "/"), func(pattern, segment string) bool {
			return pattern == "*" || pattern == segment
		})
	})
}

// matchStatusCode checks if a status code matches a pattern.
// Supports wildcards like "2xx" or "4xx" which match any 3-digit code starting with
// the same digit. Non-wildcard patterns require exact match (e.g., "default").
func matchStatusCode(code, pattern string) bool {
	if pattern == "" {
		return true
	}
	pattern = strings.ToLower(pattern)
	code = strings.ToLower(code)
	if len(pattern) == 3 && strings.HasSuffix(pattern, "xx") {
		return len(code) == 3 && code[0] == pattern[0]
	}
	return code == pattern
}

func printWalkUsage() {
	Writef(os.Stderr, `Usage: oastools walk <subcommand> [flags] <file|url|->

Query and explore OpenAPI specification documents.

Subcommands:
  operations    List or inspect operations
  schemas       List or inspect schemas
  parameters    List or inspect parameters
  responses     List or inspect responses
  security      List or inspect security schemes
  paths         List or inspect path items

Common Flags:
  --format      Output format: text (default), json, yaml
  -q, --quiet   Suppress headers and decoration for piping
  --detail      Show full node instead of summary table (json: one array,
                yaml: one sequence)
  --extension   Filter by extension (e.g., x-internal=true)
  --resolve-refs  Resolve $ref pointers in detail output

Examples:
  oastools walk operations api.yaml
  oastools walk operations --method get --path /pets --detail api.yaml
  oastools walk schemas --name Pet --detail api.yaml
  oastools walk operations --extension x-audited-by api.yaml
  oastools walk responses --status '4xx' -q --detail --format json api.yaml | jq

Run 'oastools walk <subcommand> --help' for subcommand-specific flags.
`)
}
