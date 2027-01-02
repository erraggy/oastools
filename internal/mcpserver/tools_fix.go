package mcpserver

import (
	"context"
	"fmt"
	"slices"

	"github.com/erraggy/oastools/fixer"
	"github.com/erraggy/oastools/internal/fileutil"
	"github.com/erraggy/oastools/internal/parseerrors"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fixInput struct {
	Spec                     specInput `json:"spec"                                  jsonschema:"The OAS document to fix"`
	FixSchemaNames           bool      `json:"fix_schema_names,omitempty"            jsonschema:"Rename schemas whose names are illegal for the document's OAS version (such as Response[User]) and rewrite the $refs to them"`
	FixDuplicateOperationIds bool      `json:"fix_duplicate_operationids,omitempty"  jsonschema:"Fix duplicate operationId values"`
	ExpandCSVEnums           bool      `json:"expand_csv_enums,omitempty"            jsonschema:"Split integer and number enums written as one comma-separated string (such as [\"1,2,3\"]) into their values, leaving out any part that is not a number of that type"`
	Prune                    bool      `json:"prune,omitempty"                       jsonschema:"Remove empty paths and unused schemas"`
	StubMissingRefs          bool      `json:"stub_missing_refs,omitempty"           jsonschema:"Create stubs for missing $ref targets (not for parameters\\, links or security schemes)"`
	NoFixNullable            bool      `json:"no_fix_nullable,omitempty"             jsonschema:"Leave nullable: true in an OAS 3.1 or later document as written"`
	DryRun                   bool      `json:"dry_run,omitempty"                     jsonschema:"Preview fixes without applying them"`
	IncludeDocument          bool      `json:"include_document,omitempty"            jsonschema:"Include the full corrected document in output"`
	Output                   string    `json:"output,omitempty"                     jsonschema:"File path to write the fixed document. If omitted the document is returned inline when include_document is true."`
	Offset                   int       `json:"offset,omitempty"                     jsonschema:"Skip the first N fixes (for pagination)"`
	Limit                    int       `json:"limit,omitempty"                      jsonschema:"Maximum number of fixes to return (default 100)"`
}

type fixApplied struct {
	Type        string `json:"type"`
	Path        string `json:"path"`
	Description string `json:"description"`
}

// maxReportedFixErrors caps the errors echoed back. The count is always exact;
// only the messages are trimmed, since a large document can carry a great many
// and this tool's output is already the largest the server produces.
const maxReportedFixErrors = 20

type fixOutput struct {
	FixCount int          `json:"fix_count"`
	Returned int          `json:"returned"`
	Fixes    []fixApplied `json:"fixes,omitempty"`
	// OmittedFixes is how many of FixCount were applied and are on no page,
	// since the fixer lists only the first ones of a document that needs many.
	OmittedFixes int `json:"omitted_fixes,omitempty"`
	// ErrorCount is how many parse errors of the source document the fixes did
	// not resolve, or in a dry run would not.
	ErrorCount int `json:"error_count"`
	// Errors holds up to maxReportedFixErrors of those messages.
	Errors    []string `json:"errors,omitempty"`
	Version   string   `json:"version"`
	WrittenTo string   `json:"written_to,omitempty"`
	Document  string   `json:"document,omitempty"`
}

func handleFix(_ context.Context, _ *mcp.CallToolRequest, input fixInput) (*mcp.CallToolResult, fixOutput, error) {
	opts, err := buildFixerOptions(input)
	if err != nil {
		return errResult(err), fixOutput{}, nil
	}

	result, err := fixer.FixWithOptions(opts...)
	if err != nil {
		return errResult(err), fixOutput{}, nil
	}

	output := fixOutput{
		FixCount:     result.FixCount,
		OmittedFixes: result.OmittedFixes,
		Version:      result.SourceVersion,
		ErrorCount:   parseerrors.Count(result.ParseErrors),
	}

	for _, parseErr := range result.ParseErrors {
		if len(output.Errors) == maxReportedFixErrors {
			break
		}
		output.Errors = append(output.Errors, parseErr.Error())
	}

	output.Fixes = makeSlice[fixApplied](len(result.Fixes))
	for _, f := range result.Fixes {
		output.Fixes = append(output.Fixes, fixApplied{
			Type:        string(f.Type),
			Path:        f.Path,
			Description: f.Description,
		})
	}

	output.Fixes = paginate(output.Fixes, input.Offset, input.Limit)
	output.Returned = len(output.Fixes)

	needsDocument := !input.DryRun && (input.Output != "" || input.IncludeDocument)
	if needsDocument {
		pr := result.ToParseResult()
		var data []byte
		switch result.SourceFormat {
		case parser.SourceFormatJSON:
			data, err = pr.MarshalOrderedJSONIndent("", "  ")
		default:
			data, err = pr.MarshalOrderedYAML()
		}
		if err != nil {
			return errResult(err), fixOutput{}, nil
		}

		if input.Output != "" {
			cleanPath, pathErr := pathutil.SanitizeOutputPath(input.Output)
			if pathErr != nil {
				return errResult(fmt.Errorf("invalid output path: %w", pathErr)), fixOutput{}, nil
			}
			if err := pathutil.WriteFile(cleanPath, data, fileutil.OwnerReadWrite); err != nil {
				return errResult(fmt.Errorf("failed to write output file: %w", err)), fixOutput{}, nil
			}
			output.WrittenTo = cleanPath
		}
		if input.IncludeDocument {
			output.Document = string(data)
		}
	}

	return nil, output, nil
}

// buildFixerOptions translates the MCP input into fixer options: the resolved
// specification and all optional fix flags.
func buildFixerOptions(input fixInput) ([]fixer.Option, error) {
	// The result may be cached, so the fixer works on a copy of it.
	parseResult, err := input.Spec.resolve()
	if err != nil {
		return nil, err
	}
	opts := []fixer.Option{fixer.WithParsed(*parseResult)}

	// Build the list of enabled fix types based on input flags, starting from the
	// fixer's own defaults (the path parameter fixes, always enabled, and the nullable fix).
	fixes := fixer.DefaultEnabledFixes()
	if input.NoFixNullable {
		fixes = slices.DeleteFunc(fixes, func(t fixer.FixType) bool {
			return t == fixer.FixTypeNullableReplaced
		})
	}
	if input.FixSchemaNames {
		fixes = append(fixes, fixer.FixTypeRenamedGenericSchema)
	}
	if input.FixDuplicateOperationIds {
		fixes = append(fixes, fixer.FixTypeDuplicateOperationId)
	}
	if input.Prune {
		fixes = append(fixes, fixer.FixTypePrunedEmptyPath, fixer.FixTypePrunedUnusedSchema)
	}
	if input.StubMissingRefs {
		fixes = append(fixes, fixer.FixTypeStubMissingRef)
	}
	if input.ExpandCSVEnums {
		fixes = append(fixes, fixer.FixTypeEnumCSVExpanded)
	}
	opts = append(opts, fixer.WithEnabledFixes(fixes...))

	if input.DryRun {
		opts = append(opts, fixer.WithDryRun(true))
	}

	return opts, nil
}
