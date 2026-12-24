package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lef237/gst/internal/gitstate"
)

type Options struct {
	Color           bool
	Width           int
	Height          int
	Interactive     bool
	GraphAll        bool
	DiffStaged      bool
	Scroll          int
	Cursor          int
	Detail, Preview *Detail
	Mouse           bool
	Notice          string
	Selecting       bool
}

type Tab int

const (
	TabOverview Tab = iota
	TabDiff
	TabGraph
	TabRepo
	TabHelp
)

func Tabs() []string {
	return []string{"overview", "diff", "graph", "repo"}
}

func Render(state gitstate.State, opts Options) string {
	return RenderTab(state, TabOverview, opts)
}

func RenderTab(state gitstate.State, active Tab, opts Options) string {
	opts = normalizeOptions(opts)

	footer := footerLines(active, opts)
	bodyHeight := tabBodyHeight(opts, len(footer))
	prefix := []string{header(state, opts)}
	if active != TabOverview || opts.Detail != nil || bodyHeight < stripHeight {
		// The overview shows this in its status strip instead.
		prefix[0] = truncate(prefix[0]+"  "+syncSummary(state, opts), opts.Width)
	}
	if opts.Interactive {
		prefix = append(prefix, tabBar(active, opts))
	}

	body := renderTabBody(state, active, opts, bodyHeight)
	if opts.Interactive {
		return composeWithFooter(prefix, body, footer, opts.Height)
	}

	var out strings.Builder
	for i, line := range prefix {
		if i > 0 {
			out.WriteString("\n")
		}
		out.WriteString(line)
	}
	out.WriteString("\n")
	out.WriteString(body)
	return trimToHeight(out.String(), opts.Height)
}

func renderTabBody(state gitstate.State, active Tab, opts Options, bodyHeight int) string {
	if opts.Detail != nil {
		return detailPanel(opts.Detail, opts.Width, bodyHeight, opts)
	}
	switch active {
	case TabGraph:
		title := "commit graph"
		if opts.GraphAll {
			title = "commit graph --all"
		}
		return graphScrollPanel(title, state, opts.Width, bodyHeight, opts)
	case TabDiff:
		d := workspaceDiff(state, opts)
		return detailPanel(&d, opts.Width, bodyHeight, opts)
	case TabRepo:
		return scrollPanel("repository", repoLines(state, opts.Width-4, opts), opts.Width, bodyHeight, opts)
	case TabHelp:
		return scrollPanel("help", helpLines(state, opts.Width-4, opts), opts.Width, bodyHeight, opts)
	default:
		return overview(state, opts, bodyHeight)
	}
}

func MaxScroll(state gitstate.State, active Tab, opts Options) int {
	opts = normalizeOptions(opts)
	footerRows := 0
	if opts.Interactive {
		footerRows = len(footerLines(active, opts))
	}
	bodyHeight := tabBodyHeight(opts, footerRows)
	rows := bodyHeight - 2
	if opts.Detail != nil {
		return max(0, len(opts.Detail.Lines)-rows)
	}
	switch active {
	case TabGraph:
		return max(0, len(state.Graph)-rows)
	case TabDiff:
		return max(0, len(workspaceDiff(state, opts).Lines)-rows)
	case TabRepo:
		return max(0, len(repoLines(state, opts.Width-4, opts))-rows)
	case TabHelp:
		return max(0, len(helpLines(state, opts.Width-4, opts))-rows)
	default:
		return 0
	}
}

func RenderNativeStatus(status string, opts Options) string {
	opts = normalizeOptions(opts)
	var footer []string
	bodyHeight := opts.Height - 2
	if opts.Interactive {
		footer = nativeStatusFooterLines(opts)
		bodyHeight = opts.Height - 1 - len(footer)
	}
	if bodyHeight < 3 {
		bodyHeight = 3
	}
	body := panel("git status", nativeStatusLines(status), opts.Width, bodyHeight, opts)
	if opts.Interactive {
		return composeWithFooter([]string{nativeStatusBar(opts)}, body, footer, opts.Height)
	}

	var out strings.Builder
	out.WriteString(nativeStatusBar(opts))
	out.WriteString("\n")
	out.WriteString(body)
	return trimToHeight(out.String(), opts.Height)
}

func normalizeOptions(opts Options) Options {
	if opts.Width < 30 {
		opts.Width = 30
	}
	if opts.Height < 8 {
		opts.Height = 8
	}
	return opts
}

func tabBodyHeight(opts Options, footerRows int) int {
	if opts.Interactive {
		return max(3, opts.Height-2-footerRows)
	}
	if opts.Height-2 < 6 {
		return 6
	}
	return opts.Height - 2
}

func composeWithFooter(prefix []string, body string, footer []string, height int) string {
	if height <= 0 {
		return ""
	}
	lines := append([]string(nil), prefix...)
	bodyLimit := max(0, height-len(lines)-len(footer))
	lines = append(lines, blockLines(trimToHeight(body, bodyLimit))...)
	for len(lines) < height-len(footer) {
		lines = append(lines, "")
	}
	lines = append(lines, footer...)
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

func blockLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(s, "\n"), "\n")
}

func tabBar(active Tab, opts Options) string {
	if active == TabHelp {
		return helpTabBar(opts)
	}

	tabs := Tabs()
	var parts []string
	for i, name := range tabs {
		label := fmt.Sprintf("%d:%s", i+1, name)
		if Tab(i) == active {
			label = color(opts, "["+label+"]", cyanBold)
		} else {
			label = color(opts, label, dim)
		}
		parts = append(parts, label)
	}

	line := strings.Join(parts, " ")
	if visibleLen(line) <= opts.Width {
		return line
	}

	return compactTabBar(active, tabs, opts)
}

func TabAtColumn(active Tab, opts Options, col int) (Tab, bool) {
	opts = normalizeOptions(opts)
	if col < 1 {
		return TabOverview, false
	}
	if active == TabHelp {
		return helpTabAtColumn(opts, col)
	}

	tabs := Tabs()
	spans, width := tabSpans(active, tabs)
	if width > opts.Width {
		return TabOverview, false
	}
	for _, span := range spans {
		if col >= span.start && col <= span.end {
			return span.tab, true
		}
	}
	return TabOverview, false
}

type tabSpan struct {
	tab        Tab
	start, end int
}

func tabSpans(active Tab, tabs []string) ([]tabSpan, int) {
	spans := make([]tabSpan, 0, len(tabs))
	col := 1
	for i, name := range tabs {
		label := fmt.Sprintf("%d:%s", i+1, name)
		if Tab(i) == active {
			label = "[" + label + "]"
		}
		width := visibleLen(label)
		spans = append(spans, tabSpan{tab: Tab(i), start: col, end: col + width - 1})
		col += width + 1
	}
	return spans, col - 2
}

func helpTabAtColumn(opts Options, col int) (Tab, bool) {
	tabs := Tabs()
	spans, width := helpTabSpans(tabs)
	if width > opts.Width {
		return TabOverview, false
	}
	for _, span := range spans {
		if col >= span.start && col <= span.end {
			return span.tab, true
		}
	}
	return TabOverview, false
}

func helpTabSpans(tabs []string) ([]tabSpan, int) {
	spans := make([]tabSpan, 0, len(tabs))
	col := 1
	for i, name := range tabs {
		label := fmt.Sprintf("%d:%s", i+1, name)
		width := visibleLen(label)
		spans = append(spans, tabSpan{tab: Tab(i), start: col, end: col + width - 1})
		col += width + 1
	}
	return spans, visibleLen(helpTabBar(Options{Width: 1 << 30}))
}

func compactTabBar(active Tab, tabs []string, opts Options) string {
	prefix := fmt.Sprintf("[%d/%d ", int(active)+1, len(tabs))
	suffix := "]"
	nameWidth := opts.Width - visibleLen(prefix) - visibleLen(suffix)
	if nameWidth < 1 {
		return truncate(fmt.Sprintf("[%d/%d]", int(active)+1, len(tabs)), opts.Width)
	}
	name := truncate(tabs[int(active)], nameWidth)
	return color(opts, prefix+name+suffix, cyanBold)
}

func helpTabBar(opts Options) string {
	var line strings.Builder
	for i, name := range Tabs() {
		fmt.Fprintf(&line, "%d:%s ", i+1, name)
	}
	line.WriteString("[? help]")
	if visibleLen(line.String()) <= opts.Width {
		return line.String()
	}
	return truncate("[? help]", opts.Width)
}

func nativeStatusBar(opts Options) string {
	line := "[git status]"
	return truncate(line, opts.Width)
}

func footerLines(active Tab, opts Options) []string {
	if opts.Selecting {
		return []string{color(opts, truncate("[paused] v:back  drag to select text", opts.Width), yellow)}
	}
	items := tabKeyItems(active, opts)
	lines := wrapFooterItems("[keys]", items, opts.Width)
	for i := range lines {
		lines[i] = color(opts, truncate(lines[i], opts.Width), dim)
	}
	if opts.Color && active == TabDiff && opts.Detail == nil && len(lines) > 0 {
		lines[0] = strings.Replace(lines[0], items[0], color(opts, items[0], yellowBold)+string(dim), 1)
	}
	if opts.Notice != "" {
		lines = append([]string{color(opts, truncate("[notice] "+safeText(opts.Notice), opts.Width), yellow)}, lines...)
	}
	return lines
}

func tabKeyItems(active Tab, opts Options) []string {
	if d := opts.Detail; d != nil {
		items := []string{"Esc:back", "j/k:scroll", "y:copy"}
		if d.Commit {
			items = append(items, "n/p:commit")
		}
		if d.Mixed {
			items = append(items, "s:toggle")
		}
		return append(items, "?:help", "q:quit")
	}
	var items []string
	switch active {
	case TabOverview, TabGraph:
		items = []string{"j/k:select", "Enter:diff", "c:compare"}
		if active == TabGraph {
			if opts.GraphAll {
				items = append(items, "a:normal")
			} else {
				items = append(items, "a:--all")
			}
		}
		if active == TabOverview && CanPreview(opts) {
			items = append(items, "p:preview")
		}
		if opts.Width >= 78 {
			mouse := "m:mouse"
			if opts.Mouse {
				mouse = "m:release"
			}
			items = append(items, mouse, "v:pause")
		}
	case TabDiff:
		toggle := "s:staged"
		if opts.DiffStaged {
			toggle = "s:worktree"
		}
		items = []string{toggle, "y:copy-worktree", "i:copy-staged", "a:copy-full"}
		if opts.Width < 80 {
			items = []string{toggle, "y:wt", "i:stg", "a:full"}
		}
	case TabHelp:
		return []string{"Esc:back", "j/k:scroll", "q:quit"}
	default:
		items = []string{"j/k:scroll", "c:compare", "t:native"}
	}
	return append(items, "?:help", "q:quit")
}

func nativeStatusFooterLines(opts Options) []string {
	if opts.Selecting {
		return footerLines(TabOverview, opts)
	}
	if opts.Notice != "" {
		return []string{truncate(safeText(opts.Notice), opts.Width)}
	}
	return wrapFooterItems("[keys]", []string{"t:back", "v:pause", "r:refresh", "q:quit"}, opts.Width)
}

func wrapFooterItems(label string, items []string, width int) []string {
	if len(items) == 0 {
		return []string{truncate(label, width)}
	}
	prefix := label + " "
	indent := strings.Repeat(" ", visibleLen(prefix))
	var lines []string
	current := prefix
	for _, item := range items {
		part := item
		if current != prefix && current != indent {
			part = ", " + item
		}
		if visibleLen(current)+visibleLen(part) <= width {
			current += part
			continue
		}
		lines = append(lines, current)
		current = indent + item
	}
	lines = append(lines, current)
	return lines
}

func nativeStatusLines(status string) []string {
	lines := strings.Split(strings.TrimRight(status, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return []string{"git status produced no output"}
	}
	for i, line := range lines {
		lines[i] = expandTabs(strings.TrimRight(line, "\r"), 8)
	}
	return lines
}

func expandTabs(s string, tabWidth int) string {
	if tabWidth <= 0 || !strings.ContainsRune(s, '\t') {
		return s
	}
	var b strings.Builder
	col := 0
	inEsc := false
	for _, r := range s {
		if r == '\x1b' {
			inEsc = true
			b.WriteRune(r)
			continue
		}
		if inEsc {
			b.WriteRune(r)
			if r == 'm' {
				inEsc = false
			}
			continue
		}
		if r == '\t' {
			spaces := tabWidth - col%tabWidth
			b.WriteString(strings.Repeat(" ", spaces))
			col += spaces
			continue
		}
		b.WriteRune(r)
		col += runeWidth(r)
	}
	return b.String()
}

func header(state gitstate.State, opts Options) string {
	name := filepath.Base(state.RepoRoot)
	if name == "." {
		name = "gst"
	}
	branch := state.Branch
	if branch == "" {
		branch = "(unknown)"
	}
	head := state.Head
	if head == "" {
		head = "no commits"
	}
	return truncate(color(opts, safeText(name), cyanBold)+"  "+color(opts, branch, whiteBold)+" @ "+head, opts.Width)
}

func safeText(s string) string {
	if strings.IndexFunc(s, unicode.IsControl) < 0 {
		return s
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, s)
}

func count(n int, unit string) string {
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}

func comparisonSummary(c gitstate.Comparison, opts Options) string {
	if c.Problem != "" {
		return color(opts, safeText(c.Problem), yellow)
	}
	if c.Head == "" {
		return "no commits to compare"
	}
	return color(opts, c.Base+"...HEAD", cyanBold) + "  " + count(c.Commits, "commit") + "  " + count(c.Files, "file") + "  " + lineStat(c.Added, c.Deleted, opts)
}

func lineStat(added, deleted int, opts Options) string {
	return color(opts, fmt.Sprintf("+%d", added), green) + " " + color(opts, fmt.Sprintf("-%d", deleted), red)
}

func cursorLine(line string, i int, opts Options) string {
	if opts.Interactive && opts.Cursor == i {
		return color(opts, "> ", cyanBold) + line
	}
	return "  " + line
}

func graphScrollPanel(title string, state gitstate.State, width, height int, opts Options) string {
	if len(state.Graph) == 0 {
		return panel(title, []string{"no commits yet"}, width, height, opts)
	}
	selected := -1
	if opts.Cursor >= 0 && opts.Cursor < len(state.Commits) {
		selected = state.Commits[opts.Cursor].Row
	}
	return scrollPanelFromSource(title, len(state.Graph), func(row int) string {
		prefix := "  "
		if opts.Interactive && row == selected {
			prefix = color(opts, "> ", cyanBold)
		}
		return prefix + colorGraph(truncate(safeText(state.Graph[row]), width-6), opts)
	}, width, height, opts)
}

func workspaceDiff(state gitstate.State, opts Options) Detail {
	if opts.DiffStaged {
		return Detail{Title: "diff staged", Lines: state.StagedDiff, Message: "no staged diff"}
	}
	return Detail{Title: "diff worktree", Lines: state.WorktreeDiff, Message: "no worktree diff"}
}

func helpLines(state gitstate.State, width int, opts Options) []string {
	lines := []string{
		color(opts, "keys", cyanBold),
		"tab       move to the next view",
		"right     move to the next view",
		"left      move to the previous view",
		"m         toggle mouse clicks and wheel scrolling (off by default)",
		"          drag to select text when mouse capture is off",
		"v         pause refresh and release the mouse for text selection",
		"q         quit",
		"j/k       select a file or commit, or scroll a diff",
		"Enter     open selected diff (or click a row with mouse enabled)",
		"Esc       go back to the same selection",
		"n/p       next / previous commit in a commit diff",
		"p         show or hide the overview diff preview at 100 columns or more",
		"c         committed changes since the default branch, or on the default",
		"          branch itself the commits to push",
		"y         copy the open detail, comparison or overview preview",
		"s         switch staged/worktree for a file changed in both",
		"d/u       scroll graph and diff by half a page",
		"f/b       scroll graph and diff by one page",
		"page keys scroll graph and diff by one page",
		"s         toggle staged/worktree diff on diff view",
		"y         copy worktree diff (incl. new files) on diff view",
		"i         copy staged/index diff on diff view",
		"a         copy full text patch on diff view; binary/submodule omitted",
		"          toggle --all on graph view",
		"1-4       jump to a view directly",
		"?         open this help view",
		"t         toggle native git status",
		"r         refresh immediately",
		"",
		color(opts, "views", cyanBold),
		"overview  distance to upstream and default branch, changes, commit graph",
		"          ^ marks commits to push, v marks commits to pull",
		"          the graph covers HEAD, its upstream and the default branch",
		"          free rows show files to push, branches, stashes, the last",
		"          commit and tags",
		"diff      current staged and worktree patch",
		"graph     normal graph; press a for detailed --all graph",
		"repo      all branches, stashes, remotes, tags and collection warnings",
		"",
		color(opts, "mental model", cyanBold),
		"local is your checked-out repository state",
		"remote-tracking refs are the last fetched view of the remote",
		"stash is work saved outside every branch until you apply it",
		"index is the next commit you are preparing",
		"worktree is the files currently on disk",
		"gst never runs write operations; commands shown here are suggestions",
	}
	if state.Counts.Conflicted > 0 {
		lines = append(lines, "", color(opts, "attention: conflicts are present", red))
	}
	if state.Upstream == "" {
		lines = append(lines, "", color(opts, "attention: current branch has no upstream", yellow))
	}
	for i, line := range lines {
		lines[i] = truncate(line, width)
	}
	return lines
}

func panel(title string, lines []string, width, maxHeight int, opts Options) string {
	if width < 20 {
		width = 20
	}
	if titleWidth := visibleLen(title) + 6; width < titleWidth {
		title = truncate(title, max(1, width-6))
	}
	if maxHeight < 3 {
		maxHeight = 3
	}
	inner := width - 4
	contentRows := maxHeight - 2
	truncated := false
	if len(lines) > contentRows {
		lines = lines[:contentRows]
		truncated = true
	}
	if truncated && len(lines) > 1 {
		lines[len(lines)-1] = color(opts, fmt.Sprintf("... more (%s tab for full view)", title), dim)
	}
	var b strings.Builder
	b.WriteString(panelTopBorder(title, width, opts))
	b.WriteString("\n")
	for _, line := range lines {
		b.WriteString(color(opts, "|", dim))
		b.WriteString(" ")
		b.WriteString(padRight(truncate(line, inner), inner))
		b.WriteString(" ")
		b.WriteString(color(opts, "|", dim))
		b.WriteString("\n")
	}
	b.WriteString(panelBorder("+"+strings.Repeat("-", width-2)+"+", opts))
	return b.String()
}

func panelTopBorder(title string, width int, opts Options) string {
	return panelBorder("+- ", opts) +
		color(opts, title, cyanBold) +
		panelBorder(" "+strings.Repeat("-", max(0, width-visibleLen(title)-5))+"+", opts)
}

func panelBorder(s string, opts Options) string {
	return color(opts, s, dim)
}

func scrollPanel(title string, lines []string, width, maxHeight int, opts Options) string {
	return scrollPanelFromSource(title, len(lines), func(i int) string { return lines[i] }, width, maxHeight, opts)
}

func scrollPanelFromSource(title string, total int, lineAt func(int) string, width, maxHeight int, opts Options) string {
	if maxHeight < 3 {
		maxHeight = 3
	}
	contentRows := maxHeight - 2
	scroll := clampScroll(opts.Scroll, total, contentRows)
	displayTitle := title
	if total > contentRows {
		start := scroll + 1
		end := min(total, scroll+contentRows)
		suffix := fmt.Sprintf(" %d-%d/%d", start, end, total)
		displayTitle = truncate(title, width-6-visibleLen(suffix)) + suffix
	}

	visibleRows := min(contentRows, max(0, total-scroll))
	lines := make([]string, 0, visibleRows)
	for i := 0; i < visibleRows; i++ {
		lines = append(lines, lineAt(scroll+i))
	}
	return panel(displayTitle, lines, width, maxHeight, opts)
}

func clampScroll(scroll, total, rows int) int {
	if scroll < 0 || total <= rows {
		return 0
	}
	maxScroll := max(0, total-rows)
	return min(scroll, maxScroll)
}

func colorGraph(line string, opts Options) string {
	if !opts.Color {
		return line
	}
	replacer := strings.NewReplacer(
		"*", color(opts, "*", yellow),
		"|", color(opts, "|", dim),
		"/", color(opts, "/", dim),
		"\\", color(opts, "\\", dim),
		"(", color(opts, "(", cyan),
		")", color(opts, ")", cyan),
	)
	return replacer.Replace(line)
}

func colorDiffLine(line string, opts Options) string {
	if !opts.Color {
		return line
	}
	switch {
	case strings.HasPrefix(line, "staged diff"), strings.HasPrefix(line, "worktree diff"):
		return color(opts, line, cyanBold)
	case strings.HasPrefix(line, "diff --git"), strings.HasPrefix(line, "index "):
		return color(opts, line, dim)
	case strings.HasPrefix(line, "@@"):
		return color(opts, line, cyan)
	case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
		return color(opts, line, green)
	case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
		return color(opts, line, red)
	default:
		return line
	}
}

type style string

const (
	reset      style = "\x1b[0m"
	dim        style = "\x1b[2m"
	red        style = "\x1b[31m"
	green      style = "\x1b[32m"
	yellow     style = "\x1b[33m"
	yellowBold style = "\x1b[1;33m"
	magenta    style = "\x1b[35m"
	cyan       style = "\x1b[36m"
	cyanBold   style = "\x1b[1;36m"
	whiteBold  style = "\x1b[1;37m"
)

func color(opts Options, s string, st style) string {
	if !opts.Color {
		return s
	}
	return string(st) + s + string(reset)
}

func trimToHeight(s string, height int) string {
	if height <= 0 {
		return s
	}
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) <= height {
		return strings.Join(lines, "\n")
	}
	return strings.Join(lines[:height], "\n")
}

func truncate(s string, width int) string {
	if visibleLen(s) <= width {
		return s
	}
	if width <= 1 {
		return ""
	}
	var b strings.Builder
	used := 0
	inEsc := false
	styleActive := false
	var esc strings.Builder
	for _, r := range s {
		if r == '\x1b' {
			inEsc = true
			esc.Reset()
			esc.WriteRune(r)
			b.WriteRune(r)
			continue
		}
		if inEsc {
			esc.WriteRune(r)
			b.WriteRune(r)
			if r == 'm' {
				inEsc = false
				code := esc.String()
				if code == string(reset) {
					styleActive = false
				} else {
					styleActive = true
				}
			}
			continue
		}
		w := runeWidth(r)
		if used+w > width-1 {
			break
		}
		b.WriteRune(r)
		used += w
	}
	if styleActive {
		return b.String() + "." + string(reset)
	}
	return b.String() + "."
}

func padRight(s string, width int) string {
	return s + strings.Repeat(" ", max(0, width-visibleLen(s)))
}

// VisibleWidth is the number of terminal columns s takes, ignoring colors.
func VisibleWidth(s string) int {
	return visibleLen(s)
}

func visibleLen(s string) int {
	n := 0
	inEsc := false
	for _, r := range s {
		if r == '\x1b' {
			inEsc = true
			continue
		}
		if inEsc {
			if r == 'm' {
				inEsc = false
			}
			continue
		}
		n += runeWidth(r)
	}
	return n
}

func runeWidth(r rune) int {
	if r == utf8.RuneError {
		return 1
	}
	if r >= 0x1100 {
		return 2
	}
	return 1
}
