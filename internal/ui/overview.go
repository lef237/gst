package ui

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/lef237/gst/internal/gitstate"
)

const (
	// splitWidth is where changes and history fit side by side.
	splitWidth = 100
	// stripHeight is the body height that leaves room for the status strip.
	stripHeight = 6
	barWidth    = 10
	meterWidth  = 8
)

type Group int

const (
	Conflicts Group = iota
	Staged
	NotStaged
	Untracked
)

func (g Group) label() (string, style) {
	switch g {
	case Conflicts:
		return "CONFLICTS", red
	case Staged:
		return "STAGED", green
	case Untracked:
		return "UNTRACKED", magenta
	default:
		return "NOT STAGED", yellow
	}
}

// Change is one selectable file row and the side of the file it stands for.
type Change struct {
	File  gitstate.File
	Group Group
}

// FileChange is the single row a file gets in the Files tab. A file with both
// staged and unstaged edits opens on its worktree side.
func FileChange(f gitstate.File) Change {
	switch f.Kind {
	case "conflict":
		return Change{f, Conflicts}
	case "staged":
		return Change{f, Staged}
	case "untracked":
		return Change{f, Untracked}
	default:
		return Change{f, NotStaged}
	}
}

// Changes groups files in the order git status prints them. Like git status, a
// file with staged and unstaged edits appears in both groups.
func Changes(files []gitstate.File) []Change {
	out := make([]Change, 0, len(files))
	for _, f := range files {
		out = append(out, FileChange(f))
		if f.Kind == "staged+worktree" {
			out = append(out, Change{f, Staged})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		return out[i].File.Name < out[j].File.Name
	})
	return out
}

func (c Change) stat() gitstate.Stat {
	switch c.Group {
	case Conflicts:
		return gitstate.Stat{}
	case Staged:
		return c.File.Staged
	default:
		return c.File.Worktree
	}
}

func (c Change) code() string {
	status := padRight(c.File.Status, 2)
	switch c.Group {
	case Conflicts:
		return status
	case Staged:
		return " " + status[:1]
	default:
		return " " + status[1:2]
	}
}

func (c Change) path() string {
	// A staged rename is already done from the worktree's point of view.
	if c.Group == NotStaged && strings.HasPrefix(c.File.Status, "R") {
		return safeText(c.File.Name)
	}
	return safeText(c.File.Path)
}

// overviewRow is one line and the item a click on it selects, or -1.
type overviewRow struct {
	text string
	item int
}

// overviewLayout keeps the rendered rows and the click targets in one place.
// The right column is empty when everything is stacked.
type overviewLayout struct {
	top, left, right []overviewRow
	leftWidth        int
}

func layoutOverview(state gitstate.State, opts Options, height int) overviewLayout {
	l := overviewLayout{top: topRows(state, opts, height), leftWidth: opts.Width}
	height -= len(l.top)
	changes := Changes(state.Files)
	if opts.Preview == nil && opts.Width < splitWidth {
		l.left = stackedRows(state, changes, opts.Width, height, opts)
		return l
	}
	l.leftWidth = opts.Width/2 - 1
	rightWidth := opts.Width - l.leftWidth - 2
	if opts.Preview != nil {
		l.left = stackedRows(state, changes, l.leftWidth, height, opts)
		for _, line := range blockLines(previewPanel(opts.Preview, rightWidth, height, opts)) {
			l.right = append(l.right, overviewRow{line, -1})
		}
		return l
	}
	l.left = panelRows(changesTitle(state), changeRows(changes, l.leftWidth-4, height-2, opts), l.leftWidth, height, opts)
	for _, s := range fitSections(sections(state, l.leftWidth-4, opts), height-len(l.left), 2) {
		l.left = append(l.left, panelRows(s.title, s.rows, l.leftWidth, len(s.rows)+2, opts)...)
	}
	graph, start := graphRows(state, len(changes), rightWidth-4, height-2, opts)
	l.right = panelRows(graphTitle(state, start, len(graph)), graph, rightWidth, height, opts)
	return l
}

func overview(state gitstate.State, opts Options, height int) string {
	l := layoutOverview(state, opts, height)
	var lines []string
	for _, row := range l.top {
		lines = append(lines, row.text)
	}
	for i := range max(len(l.left), len(l.right)) {
		line := ""
		if i < len(l.left) {
			line = l.left[i].text
		}
		if i < len(l.right) {
			line = padRight(line, l.leftWidth+2) + l.right[i].text
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// itemAt takes a zero-based body row and a one-based column.
func (l overviewLayout) itemAt(row, col int) (int, bool) {
	rows := l.top
	if row >= len(rows) {
		row -= len(rows)
		rows = l.left
		if col > l.leftWidth {
			rows = l.right
		}
	}
	if row < 0 || row >= len(rows) || rows[row].item == -1 {
		return 0, false
	}
	return rows[row].item, true
}

// stackedRows lists changes above history. Changes come first: history keeps
// about a third of the height, or whatever the changes leave unused.
func stackedRows(state gitstate.State, changes []Change, width, height int, opts Options) []overviewRow {
	history := max(1, len(state.RecentGraph)) + 1
	reserved := 0
	if height >= 9 {
		reserved = min(history, height/3)
	}
	if opts.Cursor >= len(changes) && len(state.Recent) > 0 {
		reserved = max(reserved, min(2, height))
	}
	rows := changeRows(changes, width, height-reserved-1, opts)
	if len(rows) > 0 {
		rows = append([]overviewRow{{sectionRule(changesTitle(state), width, opts), -1}}, rows...)
	}
	room := height - len(rows)
	if room == 1 && opts.Cursor >= len(changes) {
		graph, _ := graphRows(state, len(changes), width, 1, opts)
		return append(rows, graph...)
	}
	if room < 2 {
		return rows
	}
	graph, start := graphRows(state, len(changes), width, room-1, opts)
	rows = append(rows, overviewRow{sectionRule(graphTitle(state, start, len(graph)), width, opts), -1})
	rows = append(rows, graph...)
	for _, s := range fitSections(sections(state, width, opts), height-len(rows), 1) {
		rows = append(rows, overviewRow{sectionRule(s.title, width, opts), -1})
		rows = append(rows, s.rows...)
	}
	return rows
}

func sectionRule(title string, width int, opts Options) string {
	title = truncate(title, width-4)
	return color(opts, "-- ", dim) + color(opts, title, cyanBold) + color(opts, " "+strings.Repeat("-", max(0, width-visibleLen(title)-4)), dim)
}

func panelRows(title string, rows []overviewRow, width, height int, opts Options) []overviewRow {
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = row.text
	}
	var out []overviewRow
	for i, line := range blockLines(panel(title, lines, width, height, opts)) {
		item := -1
		if i > 0 && i <= len(rows) {
			item = rows[i-1].item
		}
		out = append(out, overviewRow{line, item})
	}
	return out
}

// topRows holds what must be noticed first, followed by the status strip.
func topRows(state gitstate.State, opts Options, height int) []overviewRow {
	var rows []overviewRow
	add := func(text string, item int) { rows = append(rows, overviewRow{truncate(text, opts.Width), item}) }
	alert := attentionLines(state, opts)
	for _, line := range alert[:min(len(alert), max(1, height-stripHeight))] {
		add(line, -1)
	}
	if len(state.Warnings) > 0 {
		add(color(opts, "! "+count(len(state.Warnings), "warning")+"  "+safeText(state.Warnings[0]), yellow), -1)
	}
	if height >= stripHeight {
		text, item := statusStrip(state, opts)
		add(text, item)
	}
	return rows
}

func attentionLines(state gitstate.State, opts Options) []string {
	op, conflicts := state.Operation, state.Counts.Conflicted
	if !op.InProgress && conflicts == 0 {
		return nil
	}
	title := "attention"
	if op.InProgress {
		title += "  " + op.Kind + " in progress"
	}
	if conflicts > 0 {
		title += "  " + count(conflicts, "conflict")
	}
	var next, other []string
	if conflicts > 0 {
		next = append(next, "resolve conflicted files", "git add <resolved files>")
	}
	if op.ContinueCommand != "" {
		next = append(next, op.ContinueCommand)
	}
	if len(next) > 1 {
		for i := range next {
			next[i] = fmt.Sprintf("%d. %s", i+1, next[i])
		}
	}
	if op.SkipCommand != "" {
		other = append(other, "skip: "+op.SkipCommand)
	}
	if op.AbortCommand != "" {
		other = append(other, "abort: "+op.AbortCommand)
	}
	if opts.Interactive {
		other = append(other, "press t for native git status")
	}
	lines := []string{color(opts, title, red)}
	if len(next) > 0 {
		lines = append(lines, wrapFooterItems("  next:", next, opts.Width)...)
	}
	if len(other) > 0 {
		lines = append(lines, wrapFooterItems("  also:", other, opts.Width)...)
	}
	return lines
}

// statusStrip sums up the position of HEAD in one line. Segments are ordered
// by importance, and the last ones are dropped when the terminal is narrow.
func statusStrip(state gitstate.State, opts Options) (string, int) {
	c := state.Comparison
	// The default branch is compared with its upstream, which the distance to the
	// upstream already covers.
	available := c.Base != "" && c.Head != ""
	compare := available && c.Base != state.Upstream
	segments := func(full bool) []string {
		out := []string{syncSummary(state, opts)}
		switch {
		case compare && c.Problem != "":
			out = append(out, color(opts, safeText(c.Problem), yellow))
		case compare:
			text := color(opts, c.Base, cyanBold) + " +" + count(c.Commits, "commit")
			if full && c.Files > 0 {
				text += "  " + count(c.Files, "file") + "  " + lineStat(c.Added, c.Deleted, opts)
			}
			out = append(out, text)
		}
		if n := len(state.Stashes); n > 0 {
			out = append(out, color(opts, fmt.Sprintf("stash %d", n), yellow))
		}
		if len(state.Tags) > 0 {
			out = append(out, "tag "+safeText(state.Tags[0].Name))
		}
		locals := 0
		for _, ref := range state.Refs {
			if !ref.Remote {
				locals++
			}
		}
		if locals > 1 {
			out = append(out, fmt.Sprintf("branches %d", locals))
		}
		return out
	}
	const gap = "    "
	parts := segments(true)
	if visibleLen(strings.Join(parts, gap)) > opts.Width {
		parts = segments(false)
	}
	for len(parts) > 1 && visibleLen(strings.Join(parts, gap)) > opts.Width {
		parts = parts[:len(parts)-1]
	}
	item := -1
	if available && (!compare || len(parts) > 1) {
		item = CompareRow
	}
	return strings.Join(parts, gap), item
}

// syncSummary draws the distance to the upstream around a center line, so the
// longer side shows at a glance which way the commits have to move.
func syncSummary(state gitstate.State, opts Options) string {
	upstream := safeText(state.Upstream)
	switch {
	case state.Detached:
		return color(opts, "detached HEAD", yellow)
	case upstream == "":
		return color(opts, "no upstream", yellow)
	case state.Head == "":
		return upstream
	case state.UpstreamGone:
		return color(opts, "upstream gone", yellow) + "  " + upstream
	case state.Ahead+state.Behind == 0:
		return color(opts, "in sync", green) + "  " + upstream
	}
	most := max(state.Ahead, state.Behind)
	meter := func(n int, mark string) string {
		if most > meterWidth && n > 0 {
			n = 1 + n*(meterWidth-1)/most
		}
		return strings.Repeat(mark, n)
	}
	return color(opts, fmt.Sprintf("pull %d  %s", state.Behind, meter(state.Behind, "<")), magenta) + "|" +
		color(opts, fmt.Sprintf("%s  %d push", meter(state.Ahead, ">"), state.Ahead), green) + "  " + upstream
}

func changesTitle(state gitstate.State) string {
	if len(state.Files) == 0 {
		return "changes"
	}
	return "changes  " + count(len(state.Files), "file")
}

// statColumns aligns a list of files. It has to see every file, including those
// out of view, so that the columns stay in place while scrolling.
type statColumns struct {
	path, added, deleted, most int
	stats                      bool
}

func (cols *statColumns) add(path string, s gitstate.Stat) {
	cols.path = max(cols.path, visibleLen(path))
	if s.Known {
		cols.stats = true
		cols.added = max(cols.added, len(fmt.Sprint(s.Added)))
		cols.deleted = max(cols.deleted, len(fmt.Sprint(s.Deleted)))
		cols.most = max(cols.most, s.Added+s.Deleted)
	}
}

func changeLine(c Change, cols statColumns, width int, opts Options) string {
	_, st := c.Group.label()
	return color(opts, c.code(), st) + " " + cols.line(c.path(), c.stat(), width-3, opts)
}

func (cols statColumns) line(path string, s gitstate.Stat, width int, opts Options) string {
	if !cols.stats || width < 30 {
		return truncatePath(path, width)
	}
	statWidth := max(len("binary"), cols.added+cols.deleted+3)
	room := width - statWidth - 1
	bar := width >= 40
	if bar {
		room -= barWidth + 1
	}
	room = min(room, cols.path)
	line := padRight(truncatePath(path, room), room) + " "
	switch {
	case !s.Known:
		return line
	case s.Binary:
		return line + color(opts, "binary", dim)
	default:
		added, deleted := fmt.Sprintf("+%d", s.Added), fmt.Sprintf("-%d", s.Deleted)
		line += strings.Repeat(" ", cols.added+1-len(added)) + color(opts, added, green) + " " + color(opts, deleted, red)
		if bar {
			pad := statWidth - (cols.added + 1) - 1 - len(deleted)
			line += strings.Repeat(" ", pad+1) + changeBar(s, cols.most, opts)
		}
		return line
	}
}

// changeBar looks like git diff --stat: one mark per line while that fits, then
// relative to the largest change. The square root keeps ordinary edits apart
// from each other when a lockfile or a new file dwarfs them.
func changeBar(s gitstate.Stat, most int, opts Options) string {
	total := s.Added + s.Deleted
	if total == 0 {
		return ""
	}
	cells := total
	if most > barWidth {
		cells = 1 + int(math.Sqrt(float64(total)/float64(most))*(barWidth-1))
	}
	plus := cells
	if s.Added == 0 {
		plus = 0
	} else if s.Deleted > 0 {
		cells = max(cells, 2)
		plus = min(max((cells*s.Added+total/2)/total, 1), cells-1)
	}
	return color(opts, strings.Repeat("+", plus), green) + color(opts, strings.Repeat("-", cells-plus), red)
}

// changeRows keeps the heading and the count of every group on screen and
// divides the remaining rows between the groups.
func changeRows(changes []Change, width, height int, opts Options) []overviewRow {
	if height <= 0 {
		return nil
	}
	if len(changes) == 0 {
		return []overviewRow{{truncate(color(opts, "working tree clean", green), width), -1}}
	}
	type span struct{ start, size, rows int }
	var spans []span
	active := -1
	for i, c := range changes {
		if i == 0 || c.Group != changes[i-1].Group {
			spans = append(spans, span{start: i})
		}
		spans[len(spans)-1].size++
		if i == opts.Cursor {
			active = len(spans) - 1
		}
	}
	if !opts.Interactive {
		active = -1
	}
	if active >= 0 && height <= len(spans) {
		spans, active = spans[active:active+1], 0
	}
	sizes := make([]int, len(spans))
	for i, s := range spans {
		sizes[i] = s.size
	}
	for i, n := range shareRows(height-len(spans), sizes, max(active, 0)) {
		spans[i].rows = n
	}
	var cols statColumns
	for _, c := range changes {
		cols.add(c.path(), c.stat())
	}
	var rows []overviewRow
	for i, s := range spans {
		offset := 0
		if i == active {
			if height == 1 {
				s.rows = 1
			}
			offset = clampScroll(opts.Cursor-s.start-s.rows+1, s.size, s.rows)
		}
		if i != active || height > 1 {
			label, st := changes[s.start].Group.label()
			heading := color(opts, fmt.Sprintf("%s %d", label, s.size), st)
			if s.rows > 0 && s.rows < s.size {
				heading += color(opts, fmt.Sprintf("  [%d-%d]", offset+1, offset+s.rows), dim)
			}
			rows = append(rows, overviewRow{truncate(heading, width), -1})
		}
		for j := s.start + offset; j < s.start+offset+s.rows; j++ {
			rows = append(rows, overviewRow{cursorLine(changeLine(changes[j], cols, width-2, opts), j, opts), j})
		}
	}
	return rows[:min(len(rows), height)]
}

// shareRows hands out rows one at a time, beginning with first, until the room
// or the lists run out. Short lists leave their share to the longer ones.
func shareRows(room int, sizes []int, first int) []int {
	rows := make([]int, len(sizes))
	for given := true; given && room > 0; {
		given = false
		for i := range sizes {
			if i = (i + first) % len(sizes); room > 0 && rows[i] < sizes[i] {
				rows[i]++
				room--
				given = true
			}
		}
	}
	return rows
}

func graphTitle(state gitstate.State, start, rows int) string {
	title := "commit graph"
	if start > 0 {
		title += fmt.Sprintf(" %d-%d/%d", start+1, start+rows, len(state.RecentGraph))
	}
	if state.Ahead > 0 {
		title += "  ^ unpushed"
	}
	if state.Behind > 0 {
		title += "  v unpulled"
	}
	return title
}

// graphRows returns the visible part of the history and its first row. Until
// a commit is selected the view stays around HEAD. Commits are numbered from
// first, after the changes.
func graphRows(state gitstate.State, first, width, height int, opts Options) ([]overviewRow, int) {
	if len(state.Recent) == 0 {
		return []overviewRow{{truncate(color(opts, "no commits yet", dim), width), -1}}, 0
	}
	commits := make(map[int]int, len(state.Recent))
	start := 0
	for i, c := range state.Recent {
		commits[c.Row] = i
		if c.Head && c.Row >= height {
			start = c.Row - 1
		}
	}
	if i := opts.Cursor - first; opts.Interactive && i >= 0 && i < len(state.Recent) {
		start = state.Recent[i].Row - height + 1
	}
	start = clampScroll(start, len(state.RecentGraph), height)
	var rows []overviewRow
	for row := start; row < min(len(state.RecentGraph), start+height); row++ {
		if i, ok := commits[row]; ok {
			line := truncate(recentLine(state.Recent[i], width-2, opts), width-2)
			rows = append(rows, overviewRow{cursorLine(line, first+i, opts), first + i})
			continue
		}
		rows = append(rows, overviewRow{"  " + truncate(colorGraph(safeText(state.RecentGraph[row]), opts), width-2), -1})
	}
	return rows, start
}

func recentLine(c gitstate.Commit, width int, opts Options) string {
	line := colorGraph(c.Prefix, opts) + color(opts, c.Short, yellow)
	switch {
	case c.Unpushed:
		line += " " + color(opts, "^", green)
	case c.Unpulled:
		line += " " + color(opts, "v", magenta)
	}
	if refs := safeText(c.Refs); refs != "" {
		// The header already names the current branch.
		if rest, ok := strings.CutPrefix(refs, "HEAD -> "); ok {
			refs = "HEAD"
			if _, others, ok := strings.Cut(rest, ", "); ok {
				refs += ", " + others
			}
		}
		line += " " + color(opts, "("+truncate(refs, max(12, width/2))+")", cyan)
	}
	return line + " " + safeText(c.Subject)
}

// truncatePath keeps the file name, which matters more than its directories.
func truncatePath(path string, width int) string {
	if visibleLen(path) <= width {
		return path
	}
	if width <= 3 {
		return strings.Repeat(".", max(0, width))
	}
	runes := []rune(path)
	used, i := 3, len(runes)
	for i > 0 && used+runeWidth(runes[i-1]) <= width {
		i--
		used += runeWidth(runes[i])
	}
	tail := string(runes[i:])
	// Cut at a directory boundary so that neighboring files line up.
	if slash := strings.Index(tail, "/"); slash > 0 {
		tail = tail[slash:]
	}
	return "..." + tail
}
