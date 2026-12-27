package mcpserver

import (
	"context"
	"strings"

	"github.com/erraggy/oastools/internal/httputil"
	"github.com/erraggy/oastools/internal/walkcollect"
	"github.com/erraggy/oastools/parser"
	"github.com/erraggy/oastools/walker"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type walkResponsesInput struct {
	Spec        specInput `json:"spec"                     jsonschema:"The OAS document to walk"`
	Status      string    `json:"status,omitempty"         jsonschema:"Filter by status code: exact (200\\, 404)\\, wildcard (2xx\\, 4xx\\, 5xx)\\, or default (case-insensitive)"`
	Path        string    `json:"path,omitempty"           jsonschema:"Filter by path pattern (* = one segment\\, ** = zero or more segments\\, e.g. /users/* or /drives/**/workbook/**)"`
	Method      string    `json:"method,omitempty"         jsonschema:"Filter by HTTP method (get\\, post\\, put\\, delete\\, patch\\, etc.)"`
	Extension   string    `json:"extension,omitempty"      jsonschema:"Filter by extension key=value (e.g. x-internal=true)"`
	ResolveRefs bool      `json:"resolve_refs,omitempty"   jsonschema:"Resolve $ref pointers in output. Inlines referenced objects instead of showing $ref strings."`
	GroupBy     string    `json:"group_by,omitempty"       jsonschema:"Group results and return counts instead of individual items. Values: status_code\\, method"`
	Detail      bool      `json:"detail,omitempty"         jsonschema:"Return full response objects instead of summaries"`
	Limit       int       `json:"limit,omitempty"          jsonschema:"Maximum number of results to return (default 100; 25 in detail mode)"`
	Offset      int       `json:"offset,omitempty"         jsonschema:"Skip the first N results (for pagination)"`
}

type responseSummary struct {
	Status      string `json:"status"`
	Path        string `json:"path,omitempty"`
	Method      string `json:"method,omitempty"`
	Description string `json:"description,omitempty"`
}

type responseDetail struct {
	Status   string           `json:"status"`
	Path     string           `json:"path,omitempty"`
	Method   string           `json:"method,omitempty"`
	Response *parser.Response `json:"response"`
}

type walkResponsesOutput struct {
	Total      int               `json:"total"`
	Matched    int               `json:"matched"`
	Returned   int               `json:"returned"`
	Summaries  []responseSummary `json:"summaries,omitempty"`
	Responses  []responseDetail  `json:"responses,omitempty"`
	Groups     []groupCount      `json:"groups,omitempty"`
	TypeErrors []string          `json:"type_errors,omitempty"`
}

func handleWalkResponses(_ context.Context, _ *mcp.CallToolRequest, input walkResponsesInput) (*mcp.CallToolResult, any, error) {
	var extraOpts []parser.Option
	if input.ResolveRefs {
		extraOpts = append(extraOpts, parser.WithResolveRefs(true))
	}

	result, err := input.Spec.resolve(extraOpts...)
	if err != nil {
		return errResult(err), nil, nil
	}

	if err := validateGroupBy(input.GroupBy, input.Detail, []string{groupByStatusCode, groupByMethod}); err != nil {
		return errResult(err), nil, nil
	}

	all, err := walkcollect.Responses(result)
	if err != nil {
		return errResult(err), nil, nil
	}

	// Filter responses.
	matched, err := filterWalkResponses(all, input)
	if err != nil {
		return errResult(err), nil, nil
	}

	// group_by: aggregate matched responses and return counts.
	if input.GroupBy != "" {
		groups := groupAndSort(matched, func(info *walker.ResponseInfo) []string {
			switch strings.ToLower(input.GroupBy) {
			case groupByStatusCode:
				if info.StatusCode == "" {
					return []string{"(component)"}
				}
				return []string{info.StatusCode}
			case groupByMethod:
				if info.Method == "" {
					return []string{"(component)"}
				}
				return []string{httputil.RequestMethod(info.Method)}
			default:
				return nil
			}
		})
		paged := paginate(groups, input.Offset, input.Limit)
		output := walkResponsesOutput{
			TypeErrors: typeErrors(result),
			Total:      len(all),
			Matched:    len(matched),
			Returned:   len(paged),
			Groups:     paged,
		}
		return nil, output, nil
	}

	// Apply offset/limit pagination.
	limit := input.Limit
	if input.Detail {
		limit = detailLimit(limit)
	}
	returned := paginate(matched, input.Offset, limit)

	output := walkResponsesOutput{
		TypeErrors: typeErrors(result),
		Total:      len(all),
		Matched:    len(matched),
		Returned:   len(returned),
	}

	if input.Detail {
		output.Responses = makeSlice[responseDetail](len(returned))
		for _, info := range returned {
			output.Responses = append(output.Responses, responseDetail{
				Status:   info.StatusCode,
				Path:     info.PathTemplate,
				Method:   httputil.RequestMethod(info.Method),
				Response: info.Response,
			})
		}
	} else {
		output.Summaries = makeSlice[responseSummary](len(returned))
		for _, info := range returned {
			s := responseSummary{
				Status: info.StatusCode,
				Path:   info.PathTemplate,
				Method: httputil.RequestMethod(info.Method),
			}
			if info.Response != nil {
				s.Description = info.Response.Description
			}
			output.Summaries = append(output.Summaries, s)
		}
	}

	return nil, output, nil
}

// filterWalkResponses applies all response filters and returns the matching subset.
func filterWalkResponses(responses []*walker.ResponseInfo, input walkResponsesInput) ([]*walker.ResponseInfo, error) {
	var extKey, extValue string
	var hasExtFilter bool
	if input.Extension != "" {
		key, val, err := parseExtensionKeyValue(input.Extension)
		if err != nil {
			return nil, err
		}
		extKey = key
		extValue = val
		hasExtFilter = true
	}

	// Nothing to filter: skip the walk and the allocation.
	if len(responses) == 0 {
		return nil, nil
	}

	matchPath := walkPathMatcher(input.Path)
	matched := make([]*walker.ResponseInfo, 0, len(responses))
	for _, info := range responses {
		if input.Status != "" && !statusCodeMatches(info.StatusCode, input.Status) {
			continue
		}
		if !matchPath(info.PathTemplate) {
			continue
		}
		if input.Method != "" && !strings.EqualFold(info.Method, input.Method) {
			continue
		}
		if hasExtFilter && (info.Response == nil || !matchExtension(info.Response.Extra, extKey, extValue)) {
			continue
		}
		matched = append(matched, info)
	}
	return matched, nil
}

// statusCodeMatches checks if a status code matches a filter pattern.
// Supports exact match ("200"), wildcard patterns ("4xx"), and "default".
func statusCodeMatches(statusCode, filter string) bool {
	if strings.EqualFold(statusCode, filter) {
		return true
	}
	// Support wildcard patterns like "2xx", "4xx", "5xx".
	if len(filter) == 3 && strings.HasSuffix(strings.ToLower(filter), "xx") && len(statusCode) == 3 {
		return statusCode[0] == filter[0]
	}
	return false
}
