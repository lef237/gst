package ui

import (
	"strings"

	"github.com/lef237/gst/internal/gitstate"
)

type Detail struct {
	Title, Message string
	Lines          []string
	Commit, Mixed  bool
}

func CompareTitle(c gitstate.Comparison) string {
	if c.Head == "" || c.Problem != "" {
		return "compare with main"
	}
	return comparisonSummary(c, Options{}) + "  (committed only)"
}

func detailPanel(d *Detail, width, height int, opts Options) string {
	if len(d.Lines) == 0 {
		message := d.Message
		if message == "" {
			message = "no changes"
		}
		return panel(safeText(d.Title), []string{safeText(message)}, width, height, opts)
	}
	return scrollPanelFromSource(safeText(d.Title), len(d.Lines), func(index int) string {
		return diffText(d.Lines[index], width-4, opts)
	}, width, height, opts)
}

func diffText(raw string, width int, opts Options) string {
	// Keep control sequences from file contents out of the terminal. The
	// clipboard still receives the original patch, including its tabs.
	line := safeText(strings.ReplaceAll(raw, "\t", "    "))
	return colorDiffLine(truncate(line, width), opts)
}

// Show the content of the first hunk quickly even on a short terminal.
// Leave headers, mode changes and rename information intact in the full diff.
func previewPanel(d *Detail, width, height int, opts Options) string {
	if len(d.Lines) == 0 {
		return detailPanel(d, width, height, opts)
	}
	var lines []string
	inHunk := false
	for _, line := range d.Lines {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			inHunk = false
			if !d.Commit {
				continue
			}
		case strings.HasPrefix(line, "@@"):
			inHunk = true
		case !inHunk && (strings.HasPrefix(line, "index ") || strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ")):
			continue
		}
		if len(lines) == height-2 {
			lines[len(lines)-1] = color(opts, "... Enter for full diff", dim)
			break
		}
		lines = append(lines, diffText(line, width-4, opts))
	}
	return panel(safeText(d.Title), lines, width, height, opts)
}

func CanPreview(opts Options) bool {
	return opts.Interactive && opts.Width >= 120 && opts.Height >= 12
}

func listWidth(opts Options) int {
	if opts.Preview != nil {
		return opts.Width/2 - 1
	}
	return opts.Width
}

func overview(state gitstate.State, opts Options, height int) string {
	width := opts.Width
	opts.Width = listWidth(opts)
	rows := overviewRows(state, opts, height)
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = row.text
	}
	if opts.Preview == nil {
		return strings.Join(lines, "\n")
	}
	right := previewPanel(opts.Preview, width-opts.Width-2, height, opts)
	return joinPanels(lines, right, opts.Width)
}

func listHeight(active Tab, opts Options) int {
	return tabBodyHeight(opts, len(footerLines(active, opts))) - 2
}

// Keep the selected item visible even across a resize. A graph connector
// consumes display space without consuming a position in the commit list.
func ListScroll(state gitstate.State, active Tab, opts Options) int {
	row := opts.Cursor
	if active == TabGraph && row >= 0 && row < len(state.Commits) {
		row = state.Commits[row].Row
	}
	return max(0, min(row, max(opts.Scroll, row-listHeight(active, opts)+1)))
}

const CompareRow = -2

func ItemAt(state gitstate.State, active Tab, opts Options, row, col int) (int, bool) {
	if opts.Detail != nil || col < 1 || col > opts.Width || row < 3 {
		return 0, false
	}
	height := listHeight(active, opts)
	if active == TabOverview {
		opts.Width = listWidth(opts)
		if col > opts.Width {
			return 0, false
		}
		rows := overviewRows(state, opts, height+2)
		if i := row - 3; i < len(rows) && rows[i].item != -1 {
			return rows[i].item, true
		}
		return 0, false
	}
	if row < 4 || row >= 4+height {
		return 0, false
	}
	idx := row - 4 + opts.Scroll
	switch active {
	case TabFiles:
		return idx, idx < len(state.Files)
	case TabGraph:
		for i, c := range state.Commits {
			if c.Row == idx {
				return i, true
			}
		}
	}
	return 0, false
}
