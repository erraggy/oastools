package commands

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/walker"
)

// pathInfo holds collected path item data for filtering and rendering.
type pathInfo struct {
	pathTemplate string
	pathItem     *parser.PathItem
}

// WalkPathsFlags contains flags for the walk paths subcommand.
type WalkPathsFlags struct {
	Path string
	WalkFlags
}

// SetupWalkPathsFlags creates and configures a FlagSet for the walk paths subcommand.
func SetupWalkPathsFlags() (*flag.FlagSet, *WalkPathsFlags) {
	fs := flag.NewFlagSet("walk paths", flag.ContinueOnError)
	flags := &WalkPathsFlags{}

	fs.StringVar(&flags.Path, "path", "", "Filter by path pattern (supports glob with *)")

	fs.StringVar(&flags.Format, "format", FormatText, "Output format: text, json, yaml")
	fs.BoolVar(&flags.Quiet, "quiet", false, "Suppress headers and decoration")
	fs.BoolVar(&flags.Quiet, "q", false, "Suppress headers and decoration (shorthand)")
	fs.BoolVar(&flags.Detail, "detail", false, "Show full path item instead of summary table")
	fs.StringVar(&flags.Extension, "extension", "", "Filter by extension (e.g., x-internal=true)")
	fs.BoolVar(&flags.ResolveRefs, "resolve-refs", false, "Resolve $ref pointers before output")

	return fs, flags
}

// handleWalkPaths implements the "walk paths" subcommand.
// It collects path items from the spec, applies filters, and renders output.
func handleWalkPaths(args []string) error {
	fs, flags := SetupWalkPathsFlags()

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if err := ValidateOutputFormat(flags.Format); err != nil {
		return err
	}

	specPath, err := walkSpecArg(fs, "paths")
	if err != nil {
		return err
	}

	// 1. Collect: parse spec and walk with path handler
	result, err := parseSpec(specPath, flags.ResolveRefs)
	if err != nil {
		return fmt.Errorf("walk paths: %w", err)
	}

	paths, err := collectPaths(result)
	if err != nil {
		return fmt.Errorf("walk paths: collecting paths: %w", err)
	}

	// 2. Filter
	paths, err = filterPaths(paths, flags.Path, flags.Extension)
	if err != nil {
		return err
	}

	if len(paths) == 0 {
		renderNoResults("paths", flags.Quiet)
		return nil
	}

	// 3. Render
	if flags.Detail {
		return renderPathsDetail(paths, flags.WalkFlags)
	}
	return renderPathsSummary(paths, flags.WalkFlags)
}

// collectPaths walks the spec and collects all path items.
func collectPaths(result *parser.ParseResult) ([]pathInfo, error) {
	if result == nil {
		return nil, fmt.Errorf("walk paths: nil parse result")
	}
	var paths []pathInfo
	err := walker.Walk(result,
		walker.WithLazyPaths(),
		walker.WithPathHandler(func(wc *walker.WalkContext, pi *parser.PathItem) walker.Action {
			paths = append(paths, pathInfo{pathTemplate: wc.PathTemplate, pathItem: pi})
			return walker.Continue
		}),
	)
	if err != nil {
		return nil, err
	}
	return paths, nil
}

// filterPaths applies path pattern and extension filters and returns the matching subset.
func filterPaths(paths []pathInfo, pathPattern, extension string) ([]pathInfo, error) {
	// Parse extension filter once if provided
	var extFilter *ExtensionFilter
	if extension != "" {
		ef, err := ParseExtensionFilter(extension)
		if err != nil {
			return nil, fmt.Errorf("walk paths: %w", err)
		}
		extFilter = &ef
	}

	// Nothing to filter: skip the walk and the allocation.
	if len(paths) == 0 {
		return nil, nil
	}

	matchPath := pathMatcher(pathPattern)
	matched := make([]pathInfo, 0, len(paths))
	for _, p := range paths {
		if !matchPath(p.pathTemplate) {
			continue
		}
		if extFilter != nil && !extFilter.Match(p.pathItem.Extra) {
			continue
		}
		matched = append(matched, p)
	}
	return matched, nil
}

// pathMethods returns a comma-separated list of HTTP methods with non-nil operations.
func pathMethods(pi *parser.PathItem) string {
	var methods []string
	if pi.Get != nil {
		methods = append(methods, strings.ToUpper(httputil.MethodGet))
	}
	if pi.Put != nil {
		methods = append(methods, strings.ToUpper(httputil.MethodPut))
	}
	if pi.Post != nil {
		methods = append(methods, strings.ToUpper(httputil.MethodPost))
	}
	if pi.Delete != nil {
		methods = append(methods, strings.ToUpper(httputil.MethodDelete))
	}
	if pi.Options != nil {
		methods = append(methods, strings.ToUpper(httputil.MethodOptions))
	}
	if pi.Head != nil {
		methods = append(methods, strings.ToUpper(httputil.MethodHead))
	}
	if pi.Patch != nil {
		methods = append(methods, strings.ToUpper(httputil.MethodPatch))
	}
	if pi.Trace != nil {
		methods = append(methods, strings.ToUpper(httputil.MethodTrace))
	}
	if pi.Query != nil {
		methods = append(methods, strings.ToUpper(httputil.MethodQuery))
	}
	if len(pi.AdditionalOperations) > 0 {
		extra := make([]string, 0, len(pi.AdditionalOperations))
		for m := range pi.AdditionalOperations {
			extra = append(extra, m)
		}
		slices.Sort(extra)
		methods = append(methods, extra...)
	}
	return strings.Join(methods, ", ")
}

// pathDetailView wraps a path item with its template for serialization.
type pathDetailView struct {
	Path     string           `json:"path" yaml:"path"`
	PathItem *parser.PathItem `json:"pathItem" yaml:"pathItem"`
}

// renderPathsSummary renders a summary table of path items.
func renderPathsSummary(paths []pathInfo, flags WalkFlags) error {
	headers := []string{headerPath, "METHODS", headerSummary, headerExtensions}
	rows := make([][]string, 0, len(paths))

	for _, p := range paths {
		rows = append(rows, []string{
			p.pathTemplate,
			pathMethods(p.pathItem),
			p.pathItem.Summary,
			FormatExtensions(p.pathItem.Extra),
		})
	}

	if flags.Format != FormatText {
		return RenderSummaryStructured(os.Stdout, headers, rows, flags.Format)
	}
	RenderSummaryTable(os.Stdout, headers, rows, flags.Quiet)
	return nil
}

// renderPathsDetail renders each matched path item in full detail.
func renderPathsDetail(paths []pathInfo, flags WalkFlags) error {
	views := make([]pathDetailView, 0, len(paths))
	for _, p := range paths {
		views = append(views, pathDetailView{
			Path:     p.pathTemplate,
			PathItem: p.pathItem,
		})
	}
	if err := renderDetails(os.Stdout, views, flags.Format); err != nil {
		return fmt.Errorf("walk paths: rendering detail: %w", err)
	}
	return nil
}
