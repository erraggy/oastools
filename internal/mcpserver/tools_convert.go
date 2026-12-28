package mcpserver

import (
	"context"
	"fmt"

	"github.com/erraggy/oastools/converter"
	"github.com/erraggy/oastools/internal/fileutil"
	"github.com/erraggy/oastools/internal/pathutil"
	"github.com/erraggy/oastools/parser"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type convertInput struct {
	Spec   specInput `json:"spec"               jsonschema:"The OAS document to convert"`
	Target string    `json:"target"             jsonschema:"Target OAS version (2.0\\, 3.0\\, 3.1\\, or 3.2)"`
	Output string    `json:"output,omitempty"   jsonschema:"File path to write converted document. If omitted the document is returned inline."`

	ApplyExtensionsBesideRef *bool `json:"apply_extensions_beside_ref,omitempty" jsonschema:"Read x-nullable\\, x-write-only and x-deprecated beside a $ref in an OAS 2.0 document as applying\\, as go-swagger does (OAS 2.0 ignores them there)"`
}

type convertIssue struct {
	Severity string `json:"severity"`
	Path     string `json:"path"`
	Message  string `json:"message"`
}

type convertOutput struct {
	SourceVersion string         `json:"source_version"`
	TargetVersion string         `json:"target_version"`
	Success       bool           `json:"success"`
	IssueCount    int            `json:"issue_count"`
	OmittedIssues int            `json:"omitted_issues,omitempty"`
	Issues        []convertIssue `json:"issues,omitempty"`
	WrittenTo     string         `json:"written_to,omitempty"`
	Document      string         `json:"document,omitempty"`
}

func handleConvert(_ context.Context, _ *mcp.CallToolRequest, input convertInput) (*mcp.CallToolResult, convertOutput, error) {
	if input.Target == "" {
		return errResult(fmt.Errorf("target version is required")), convertOutput{}, nil
	}

	opts, err := buildConverterOptions(input)
	if err != nil {
		return errResult(err), convertOutput{}, nil
	}

	result, err := converter.ConvertWithOptions(opts...)
	if err != nil {
		return errResult(err), convertOutput{}, nil
	}

	output := convertOutput{
		SourceVersion: result.SourceVersion,
		TargetVersion: result.TargetVersion,
		Success:       result.Success,
		IssueCount:    len(result.Issues) + result.OmittedIssues,
		OmittedIssues: result.OmittedIssues,
	}

	output.Issues = makeSlice[convertIssue](len(result.Issues))
	for _, issue := range result.Issues {
		output.Issues = append(output.Issues, convertIssue{
			Severity: issue.Severity.String(),
			Path:     issue.Path,
			Message:  issue.Message,
		})
	}

	// Marshal the converted document.
	pr := result.ToParseResult()
	var data []byte
	switch result.SourceFormat {
	case parser.SourceFormatJSON:
		data, err = pr.MarshalOrderedJSONIndent("", "  ")
	default:
		data, err = pr.MarshalOrderedYAML()
	}
	if err != nil {
		return errResult(err), convertOutput{}, nil
	}

	if input.Output != "" {
		cleanPath, pathErr := pathutil.SanitizeOutputPath(input.Output)
		if pathErr != nil {
			return errResult(fmt.Errorf("invalid output path: %w", pathErr)), convertOutput{}, nil
		}
		if err := pathutil.WriteFile(cleanPath, data, fileutil.OwnerReadWrite); err != nil {
			return errResult(fmt.Errorf("failed to write output file: %w", err)), convertOutput{}, nil
		}
		output.WrittenTo = cleanPath
	} else {
		output.Document = string(data)
	}

	return nil, output, nil
}

// buildConverterOptions translates the MCP input into converter options: the
// resolved specification, the target version, and whether extensions beside a
// $ref apply, which the configured default decides when the input leaves it out.
func buildConverterOptions(input convertInput) ([]converter.Option, error) {
	parseResult, err := input.Spec.resolve()
	if err != nil {
		return nil, err
	}

	apply := cfg.ConvertApplyExtensionsBesideRef
	if input.ApplyExtensionsBesideRef != nil {
		apply = *input.ApplyExtensionsBesideRef
	}

	return []converter.Option{
		converter.WithParsed(*parseResult),
		converter.WithTargetVersion(input.Target),
		converter.WithApplyExtensionsBesideRef(apply),
	}, nil
}
