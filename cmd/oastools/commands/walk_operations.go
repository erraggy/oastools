package commands

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/walkcollect"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/walker"
)

// WalkOperationsFlags contains flags for the walk operations subcommand.
type WalkOperationsFlags struct {
	Method      string
	Path        string
	Tag         string
	Deprecated  bool
	OperationID string
	WalkFlags
}

// SetupWalkOperationsFlags creates and configures a FlagSet for the walk operations subcommand.
func SetupWalkOperationsFlags() (*flag.FlagSet, *WalkOperationsFlags) {
	fs := flag.NewFlagSet("walk operations", flag.ContinueOnError)
	flags := &WalkOperationsFlags{}

	fs.StringVar(&flags.Method, "method", "", "Filter by HTTP method (e.g., get, post)")
	fs.StringVar(&flags.Path, "path", "", "Filter by path pattern (supports glob with *)")
	fs.StringVar(&flags.Tag, "tag", "", "Filter by tag")
	fs.BoolVar(&flags.Deprecated, "deprecated", false, "Only show deprecated operations")
	fs.StringVar(&flags.OperationID, "operationId", "", "Select by operationId")

	fs.StringVar(&flags.Format, "format", FormatText, "Output format: text, json, yaml")
	fs.BoolVar(&flags.Quiet, "quiet", false, "Suppress headers and decoration")
	fs.BoolVar(&flags.Quiet, "q", false, "Suppress headers and decoration (shorthand)")
	fs.BoolVar(&flags.Detail, "detail", false, "Show full operation instead of summary table")
	fs.StringVar(&flags.Extension, "extension", "", "Filter by extension (e.g., x-internal=true)")
	fs.BoolVar(&flags.ResolveRefs, "resolve-refs", false, "Resolve $ref pointers before output")

	return fs, flags
}

// handleWalkOperations implements the "walk operations" subcommand.
// It collects operations from the spec, applies filters, and renders output.
func handleWalkOperations(args []string) error {
	fs, flags := SetupWalkOperationsFlags()

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if err := ValidateOutputFormat(flags.Format); err != nil {
		return err
	}

	specPath, err := walkSpecArg(fs, "operations")
	if err != nil {
		return err
	}

	// 1. Collect: parse spec and collect operations
	result, err := parseSpec(specPath, flags.ResolveRefs)
	if err != nil {
		return fmt.Errorf("walk operations: %w", err)
	}

	all, err := walkcollect.Operations(result)
	if err != nil {
		return fmt.Errorf("walk operations: collecting operations: %w", err)
	}

	// 2. Filter
	matched, err := filterOperations(all, flags.Method, flags.Path, flags.Tag, flags.Deprecated, flags.OperationID, flags.Extension)
	if err != nil {
		return err
	}

	if len(matched) == 0 {
		renderNoResults("operations", flags.Quiet)
		return nil
	}

	// 3. Render
	if flags.Detail {
		return renderOperationsDetail(matched, flags.WalkFlags)
	}
	return renderOperationsSummary(matched, flags.WalkFlags)
}

// filterOperations applies all operation filters and returns the matching subset.
func filterOperations(
	ops []*walker.OperationInfo,
	method, path, tag string,
	deprecated bool,
	operationID, extension string,
) ([]*walker.OperationInfo, error) {
	// Parse extension filter once if provided
	var extFilter *ExtensionFilter
	if extension != "" {
		ef, err := ParseExtensionFilter(extension)
		if err != nil {
			return nil, fmt.Errorf("walk operations: %w", err)
		}
		extFilter = &ef
	}

	// Nothing to filter: skip the walk and the allocation.
	if len(ops) == 0 {
		return nil, nil
	}

	matchPath := pathMatcher(path)
	matched := make([]*walker.OperationInfo, 0, len(ops))
	for _, op := range ops {
		if !matchOperationMethod(op.Method, method) {
			continue
		}
		if !matchPath(op.PathTemplate) {
			continue
		}
		if !matchOperationTag(op.Operation.Tags, tag) {
			continue
		}
		if deprecated && !op.Operation.Deprecated {
			continue
		}
		if operationID != "" && op.Operation.OperationID != operationID {
			continue
		}
		if extFilter != nil && !extFilter.Match(op.Operation.Extra) {
			continue
		}
		matched = append(matched, op)
	}
	return matched, nil
}

// matchOperationMethod checks if an operation's method matches the filter.
func matchOperationMethod(opMethod, filter string) bool {
	if filter == "" {
		return true
	}
	return strings.EqualFold(opMethod, filter)
}

// matchOperationTag checks if an operation has the specified tag.
func matchOperationTag(tags []string, filter string) bool {
	if filter == "" {
		return true
	}
	return slices.Contains(tags, filter)
}

// renderOperationsSummary renders a summary table of operations.
func renderOperationsSummary(ops []*walker.OperationInfo, flags WalkFlags) error {
	headers := []string{headerMethod, headerPath, headerSummary, "TAGS", headerExtensions}
	rows := make([][]string, 0, len(ops))

	for _, op := range ops {
		rows = append(rows, []string{
			httputil.RequestMethod(op.Method),
			op.PathTemplate,
			op.Operation.Summary,
			strings.Join(op.Operation.Tags, ", "),
			FormatExtensions(op.Operation.Extra),
		})
	}

	if flags.Format != FormatText {
		return RenderSummaryStructured(os.Stdout, headers, rows, flags.Format)
	}
	RenderSummaryTable(os.Stdout, headers, rows, flags.Quiet)
	return nil
}

// operationDetailView wraps an operation with its path and method for serialization.
type operationDetailView struct {
	Method    string            `json:"method" yaml:"method"`
	Path      string            `json:"path" yaml:"path"`
	Operation *parser.Operation `json:"operation" yaml:"operation"`
}

// renderOperationsDetail renders each matched operation in full detail.
func renderOperationsDetail(ops []*walker.OperationInfo, flags WalkFlags) error {
	views := make([]operationDetailView, 0, len(ops))
	for _, op := range ops {
		views = append(views, operationDetailView{
			Method:    httputil.RequestMethod(op.Method),
			Path:      op.PathTemplate,
			Operation: op.Operation,
		})
	}
	if err := renderDetails(os.Stdout, views, flags.Format); err != nil {
		return fmt.Errorf("walk operations: rendering detail: %w", err)
	}
	return nil
}
