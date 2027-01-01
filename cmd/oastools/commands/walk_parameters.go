package commands

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/walkcollect"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/walker"
)

// parameterDetailView wraps a parameter with its walker context for serialization.
type parameterDetailView struct {
	Path      string            `json:"path" yaml:"path"`
	Method    string            `json:"method" yaml:"method"`
	Parameter *parser.Parameter `json:"parameter" yaml:"parameter"`
}

// WalkParametersFlags contains flags for the walk parameters subcommand.
type WalkParametersFlags struct {
	In     string
	Name   string
	Path   string
	Method string
	WalkFlags
}

// SetupWalkParametersFlags creates and configures a FlagSet for the walk parameters subcommand.
func SetupWalkParametersFlags() (*flag.FlagSet, *WalkParametersFlags) {
	fs := flag.NewFlagSet("walk parameters", flag.ContinueOnError)
	flags := &WalkParametersFlags{}

	fs.StringVar(&flags.In, "in", "", "Filter by location (path, query, header, cookie)")
	fs.StringVar(&flags.Name, "name", "", "Filter by parameter name")
	fs.StringVar(&flags.Path, "path", "", "Filter by owning path pattern (supports glob with *)")
	fs.StringVar(&flags.Method, "method", "", "Filter by owning operation method")

	fs.StringVar(&flags.Format, "format", FormatText, "Output format: text, json, yaml")
	fs.BoolVar(&flags.Quiet, "quiet", false, "Suppress headers and decoration")
	fs.BoolVar(&flags.Quiet, "q", false, "Suppress headers and decoration (shorthand)")
	fs.BoolVar(&flags.Detail, "detail", false, "Show full parameter instead of summary table")
	fs.StringVar(&flags.Extension, "extension", "", "Filter by extension (e.g., x-internal=true)")
	fs.BoolVar(&flags.ResolveRefs, "resolve-refs", false, "Resolve $ref pointers before output")

	return fs, flags
}

// handleWalkParameters implements the "walk parameters" subcommand.
func handleWalkParameters(args []string) error {
	fs, flags := SetupWalkParametersFlags()

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if err := ValidateOutputFormat(flags.Format); err != nil {
		return err
	}

	specPath, err := walkSpecArg(fs, "parameters")
	if err != nil {
		return err
	}

	// 1. Collect
	result, err := parseSpec(specPath, flags.ResolveRefs)
	if err != nil {
		return fmt.Errorf("walk parameters: %w", err)
	}

	all, err := walkcollect.Parameters(result)
	if err != nil {
		return fmt.Errorf("walk parameters: %w", err)
	}

	// 2. Filter
	var extFilter ExtensionFilter
	var hasExtFilter bool
	if flags.Extension != "" {
		extFilter, err = ParseExtensionFilter(flags.Extension)
		if err != nil {
			return fmt.Errorf("walk parameters: %w", err)
		}
		hasExtFilter = true
	}

	// Nothing to filter: skip the walk and the allocation.
	if len(all) == 0 {
		renderNoResults("parameters", flags.Quiet)
		return nil
	}

	matchPath := pathMatcher(flags.Path)
	filtered := make([]*walker.ParameterInfo, 0, len(all))
	for _, info := range all {
		if flags.In != "" && !strings.EqualFold(info.In, flags.In) {
			continue
		}
		if flags.Name != "" && !strings.EqualFold(info.Name, flags.Name) {
			continue
		}
		if !matchPath(info.PathTemplate) {
			continue
		}
		if flags.Method != "" && !strings.EqualFold(info.Method, flags.Method) {
			continue
		}
		if hasExtFilter && !extFilter.Match(info.Parameter.Extra) {
			continue
		}
		filtered = append(filtered, info)
	}

	// 3. Render
	if len(filtered) == 0 {
		renderNoResults("parameters", flags.Quiet)
		return nil
	}

	if flags.Detail {
		views := make([]parameterDetailView, 0, len(filtered))
		for _, info := range filtered {
			views = append(views, parameterDetailView{
				Path:      info.PathTemplate,
				Method:    httputil.RequestMethod(info.Method),
				Parameter: info.Parameter,
			})
		}
		if err := renderDetails(os.Stdout, views, flags.Format); err != nil {
			return fmt.Errorf("walk parameters: %w", err)
		}
		return nil
	}

	// Summary table
	headers := []string{headerName, "IN", "REQUIRED", headerPath, headerMethod, headerExtensions}
	rows := make([][]string, 0, len(filtered))
	for _, info := range filtered {
		rows = append(rows, []string{
			info.Name,
			info.In,
			fmt.Sprintf("%v", info.Parameter.Required),
			info.PathTemplate,
			httputil.RequestMethod(info.Method),
			FormatExtensions(info.Parameter.Extra),
		})
	}

	if flags.Format != FormatText {
		return RenderSummaryStructured(os.Stdout, headers, rows, flags.Format)
	}
	RenderSummaryTable(os.Stdout, headers, rows, flags.Quiet)
	return nil
}
