package commands

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/erraggy/oastools/internal/yamlutil"
)

// RenderSummaryTable renders a table of results.
// In quiet mode, headers are omitted and rows are tab-separated for piping.
// In normal mode, a fixed-width table with headers is rendered.
// A cell is one line of text from the document, so each is printed through
// escapeControl: a line break or a tab in it would otherwise read as the end
// of the row or of the cell. A cell with nothing to escape is not copied.
func RenderSummaryTable(w io.Writer, headers []string, rows [][]string, quiet bool) {
	if len(rows) == 0 {
		return
	}

	// Calculate column widths
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = len(h)
	}
	for _, row := range rows {
		for i, cell := range row {
			if printed := len(escapeControl(cell)); i < len(widths) && printed > widths[i] {
				widths[i] = printed
			}
		}
	}

	if !quiet {
		// Print header
		for i, h := range headers {
			if i > 0 {
				_, _ = fmt.Fprint(w, "  ")
			}
			_, _ = fmt.Fprintf(w, "%-*s", widths[i], h)
		}
		_, _ = fmt.Fprintln(w)
	}

	// Print rows
	for _, row := range rows {
		for i, cell := range row {
			cell = escapeControl(cell)
			if quiet {
				if i > 0 {
					_, _ = fmt.Fprint(w, "\t")
				}
				_, _ = fmt.Fprint(w, cell)
			} else {
				if i > 0 {
					_, _ = fmt.Fprint(w, "  ")
				}
				_, _ = fmt.Fprintf(w, "%-*s", widths[i], cell)
			}
		}
		_, _ = fmt.Fprintln(w)
	}
}

// RenderSummaryStructured renders summary table data as structured output (JSON or YAML).
// It converts header+row pairs into []map[string]string with lowercase keys.
func RenderSummaryStructured(w io.Writer, headers []string, rows [][]string, format string) error {
	records := make([]map[string]string, 0, len(rows))
	for _, row := range rows {
		rec := make(map[string]string, len(headers))
		for i, h := range headers {
			val := ""
			if i < len(row) {
				val = row[i]
			}
			rec[strings.ToLower(h)] = val
		}
		records = append(records, rec)
	}
	return RenderDetail(w, records, format)
}

// RenderDetail renders a single node in the specified format (JSON, YAML, or text).
func RenderDetail(w io.Writer, node any, format string) error {
	var data []byte
	var err error

	switch format {
	case FormatJSON:
		data, err = json.MarshalIndent(node, "", "  ")
	case FormatYAML, FormatText:
		data, err = yamlutil.Marshal(node)
	default:
		return fmt.Errorf("unsupported format: %s", format)
	}

	if err != nil {
		return fmt.Errorf("marshaling output: %w", err)
	}

	if _, err := fmt.Fprintln(w, strings.TrimRight(string(data), "\n")); err != nil {
		return fmt.Errorf("writing output: %w", err)
	}
	return nil
}

// renderDetails renders the nodes a walk matched: one JSON array or one YAML
// sequence, whatever their number, so that a parser can read the output. In
// text format they are printed one after another.
//
// Each node is written as soon as it is marshaled, so a large document is not
// held in memory as text a second time.
func renderDetails[T any](w io.Writer, nodes []T, format string) error {
	switch format {
	case FormatJSON:
		separator := "[\n  "
		for _, node := range nodes {
			data, err := json.MarshalIndent(node, "  ", "  ")
			if err != nil {
				return fmt.Errorf("marshaling output: %w", err)
			}
			if _, err := fmt.Fprintf(w, "%s%s", separator, data); err != nil {
				return fmt.Errorf("writing output: %w", err)
			}
			separator = ",\n  "
		}
		end := "\n]"
		if len(nodes) == 0 {
			end = "[]"
		}
		if _, err := fmt.Fprintln(w, end); err != nil {
			return fmt.Errorf("writing output: %w", err)
		}
		return nil
	case FormatYAML:
		if len(nodes) == 0 {
			return RenderDetail(w, nodes, format)
		}
		// Sequences of one entry, one after another, are one sequence.
		for i := range nodes {
			if err := RenderDetail(w, nodes[i:i+1], format); err != nil {
				return err
			}
		}
		return nil
	default:
		for _, node := range nodes {
			if err := RenderDetail(w, node, format); err != nil {
				return err
			}
		}
		return nil
	}
}
