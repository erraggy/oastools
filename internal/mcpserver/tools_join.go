package mcpserver

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/erraggy/oastools/internal/fileutil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/joiner"
	"github.com/erraggy/oastools/parser"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type joinInput struct {
	Specs          []specInput `json:"specs"                         jsonschema:"Array of OAS documents to join (minimum 2)"`
	PathStrategy   string      `json:"path_strategy,omitempty"       jsonschema:"Strategy for path collisions: accept-left or accept-right or fail or fail-on-paths"`
	SchemaStrategy string      `json:"schema_strategy,omitempty"     jsonschema:"Strategy for schema collisions: accept-left or accept-right or fail or rename-left or rename-right or deduplicate or deduplicate-or-rename"`
	SemanticDedup  bool        `json:"semantic_dedup,omitempty"      jsonschema:"Enable semantic deduplication of equivalent schemas. Equivalent names that one schema tree references stay distinct from each other; equivalent names in unrelated trees still merge"`
	DedupScope     string      `json:"dedup_scope,omitempty"         jsonschema:"Which names semantic deduplication may fold: all (default) or generated-only. generated-only leaves every name a source document declared and folds only the names a collision rename generated"`
	DedupMode      string      `json:"dedup_mode,omitempty"          jsonschema:"What becomes of the names folded into the survivor: remove (default) deletes them and repoints their references, pointer keeps each one as a $ref to the survivor so every name still resolves"`
	Output         string      `json:"output,omitempty"              jsonschema:"File path to write joined document. If omitted the result is returned inline."`
}

type joinWarning struct {
	Message string `json:"message"`
}

type joinOutput struct {
	SpecCount      int    `json:"spec_count"`
	Version        string `json:"version"`
	PathCount      int    `json:"path_count"`
	SchemaCount    int    `json:"schema_count"`
	CollisionCount int    `json:"collision_count"`
	// WarningCount counts every warning, those OmittedWarnings says no entry of
	// Warnings holds included.
	WarningCount    int           `json:"warning_count"`
	OmittedWarnings int           `json:"omitted_warnings,omitempty"`
	Warnings        []joinWarning `json:"warnings,omitempty"`
	WrittenTo       string        `json:"written_to,omitempty"`
	Document        string        `json:"document,omitempty"`
	Summary         string        `json:"summary"`
}

func handleJoin(_ context.Context, _ *mcp.CallToolRequest, input joinInput) (*mcp.CallToolResult, joinOutput, error) {
	// Apply config defaults.
	if input.PathStrategy == "" {
		input.PathStrategy = cfg.JoinPathStrategy
	}
	if input.SchemaStrategy == "" {
		input.SchemaStrategy = cfg.JoinSchemaStrategy
	}

	if len(input.Specs) < 2 {
		return errResult(fmt.Errorf("at least 2 specs are required for joining, got %d", len(input.Specs))), joinOutput{}, nil
	}
	if len(input.Specs) > cfg.MaxJoinSpecs {
		return errResult(fmt.Errorf("too many specs: got %d, maximum is %d; set OASTOOLS_MAX_JOIN_SPECS to increase",
			len(input.Specs), cfg.MaxJoinSpecs)), joinOutput{}, nil
	}
	if input.PathStrategy != "" && !validJoinStrategies[input.PathStrategy] {
		return errResult(fmt.Errorf("invalid path_strategy: %q; valid values: %s", input.PathStrategy, validJoinStrategyList)), joinOutput{}, nil
	}
	if input.SchemaStrategy != "" && !validJoinStrategies[input.SchemaStrategy] {
		return errResult(fmt.Errorf("invalid schema_strategy: %q; valid values: %s", input.SchemaStrategy, validJoinStrategyList)), joinOutput{}, nil
	}
	// Checked here rather than left to the option, which reports it only after
	// every spec has been resolved: a spec may be a URL, so a mistyped value
	// would fetch and parse each one before failing.
	if !joiner.IsValidDeduplicationScope(input.DedupScope) {
		return errResult(fmt.Errorf("invalid dedup_scope: %q; valid values: %s",
			input.DedupScope, strings.Join(joiner.ValidDeduplicationScopes(), ", "))), joinOutput{}, nil
	}
	if !joiner.IsValidDeduplicationMode(input.DedupMode) {
		return errResult(fmt.Errorf("invalid dedup_mode: %q; valid values: %s",
			input.DedupMode, strings.Join(joiner.ValidDeduplicationModes(), ", "))), joinOutput{}, nil
	}

	// Resolve all specs.
	parsed := make([]parser.ParseResult, 0, len(input.Specs))
	for i, spec := range input.Specs {
		result, err := spec.resolve()
		if err != nil {
			return errResult(fmt.Errorf("spec[%d]: %w", i, err)), joinOutput{}, nil
		}
		parsed = append(parsed, *result)
		if spec.Content != "" {
			parsed[i].SourcePath = inlineSpecName(i)
		}
	}

	// Build joiner options.
	opts := []joiner.Option{
		joiner.WithParsed(parsed...),
	}
	if input.PathStrategy != "" {
		opts = append(opts, joiner.WithPathStrategy(joiner.CollisionStrategy(input.PathStrategy)))
	}
	if input.SchemaStrategy != "" {
		opts = append(opts, joiner.WithSchemaStrategy(joiner.CollisionStrategy(input.SchemaStrategy)))
	}
	if input.SemanticDedup {
		opts = append(opts, joiner.WithSemanticDeduplication(true))
	}
	if input.DedupScope != "" {
		opts = append(opts, joiner.WithDeduplicationScope(joiner.DeduplicationScope(input.DedupScope)))
	}
	if input.DedupMode != "" {
		opts = append(opts, joiner.WithDeduplicationMode(joiner.DeduplicationMode(input.DedupMode)))
	}

	result, err := joiner.JoinWithOptions(opts...)
	if err != nil {
		return errResult(err), joinOutput{}, nil
	}

	output := joinOutput{
		SpecCount:       len(input.Specs),
		Version:         result.Version,
		PathCount:       result.Stats.PathCount,
		SchemaCount:     result.Stats.SchemaCount,
		CollisionCount:  result.CollisionCount,
		WarningCount:    len(result.Warnings) + result.OmittedWarnings,
		OmittedWarnings: result.OmittedWarnings,
	}

	output.Warnings = makeSlice[joinWarning](len(result.Warnings))
	for _, w := range result.Warnings {
		output.Warnings = append(output.Warnings, joinWarning{Message: w})
	}

	output.Summary = buildJoinSummary(output)

	// Marshal the joined document.
	pr := result.ToParseResult()
	var data []byte
	switch result.SourceFormat {
	case parser.SourceFormatJSON:
		data, err = pr.MarshalOrderedJSONIndent("", "  ")
	default:
		data, err = pr.MarshalOrderedYAML()
	}
	if err != nil {
		return errResult(err), joinOutput{}, nil
	}

	if input.Output != "" {
		cleanPath, pathErr := pathutil.SanitizeOutputPath(input.Output)
		if pathErr != nil {
			return errResult(fmt.Errorf("invalid output path: %w", pathErr)), joinOutput{}, nil
		}
		if err := pathutil.WriteFile(cleanPath, data, fileutil.OwnerReadWrite); err != nil {
			return errResult(fmt.Errorf("failed to write output file: %w", err)), joinOutput{}, nil
		}
		output.WrittenTo = cleanPath
	} else {
		output.Document = string(data)
	}

	return nil, output, nil
}

// inlineSpecName names the document given as inline content at position i of
// specs, which has no path of its own. The joiner puts the name in its messages and,
// for a schema it renames, in the schema's name, so it holds only what a component
// name may.
func inlineSpecName(i int) string {
	return "specs_" + strconv.Itoa(i)
}

func buildJoinSummary(output joinOutput) string {
	summary := "Joined " + strconv.Itoa(output.SpecCount) + " specs into " + output.Version + " document"
	summary += " with " + formatCount(output.PathCount, "path")
	summary += " and " + formatCount(output.SchemaCount, "schema") + "."

	if output.CollisionCount > 0 {
		summary += " " + formatCount(output.CollisionCount, "collision") + " resolved."
	}
	if output.WarningCount > 0 {
		summary += " " + formatCount(output.WarningCount, "warning") + "."
	}

	return summary
}
