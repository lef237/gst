package main

import (
	"context"
	"time"

	"github.com/lef237/gst/internal/gitstate"
	"github.com/lef237/gst/internal/ui"
)

// The list, a detail opened from it and the comparison each own their
// scroll offset. Closing a view restores the one underneath.
type navigation struct {
	tab                         ui.Tab
	cursor, scroll              map[ui.Tab]int
	detail, compare, help       bool
	detailScroll, compareScroll int
	diffStaged, showPreview     bool
	// otherSide shows the opposite side of a file with staged and unstaged edits.
	otherSide bool
}

func newNavigation() navigation {
	return navigation{cursor: map[ui.Tab]int{}, scroll: map[ui.Tab]int{}}
}

func (n *navigation) active() ui.Tab {
	if n.help {
		return ui.TabHelp
	}
	return n.tab
}

func (n *navigation) switchTo(t ui.Tab) {
	n.tab = t
	n.detail, n.compare, n.help, n.otherSide = false, false, false, false
}

func (n *navigation) back() {
	switch {
	case n.help:
		n.help = false
	case n.compare:
		n.compare = false
	case n.detail:
		n.detail = false
		n.otherSide = false
	default:
		n.switchTo(ui.TabOverview)
	}
}

func items(s gitstate.State, tab ui.Tab) ([]ui.Change, []gitstate.Commit) {
	switch tab {
	case ui.TabOverview:
		return ui.Changes(s.Files), s.Recent
	case ui.TabGraph:
		return nil, s.Commits
	case ui.TabFiles:
		files := make([]ui.Change, len(s.Files))
		for i, f := range s.Files {
			files[i] = ui.FileChange(f)
		}
		return files, nil
	}
	return nil, nil
}

// findChange prefers the same side of the file, then follows the file to the
// group it moved to, for example after git add.
func findChange(changes []ui.Change, want ui.Change) (index int, moved bool) {
	index = -1
	for i, c := range changes {
		if c.File.Name != want.File.Name {
			continue
		}
		if c.Group == want.Group {
			return i, false
		}
		if index < 0 {
			index = i
		}
	}
	return index, index >= 0
}

// Retain the actual selection across refreshes, including when a newly
// staged file moves up or a new commit arrives at the top of the graph.
func (n *navigation) refresh(old, next gitstate.State) {
	for _, tab := range []ui.Tab{ui.TabOverview, ui.TabGraph, ui.TabFiles} {
		files, commits := items(old, tab)
		newFiles, newCommits := items(next, tab)
		i := n.cursor[tab]
		found := -1
		switch {
		case i < len(files):
			var moved bool
			found, moved = findChange(newFiles, files[i])
			if moved && n.tab == tab {
				n.otherSide = false
			}
		case i-len(files) < len(commits):
			for j, c := range newCommits {
				if c.OID == commits[i-len(files)].OID {
					found = len(newFiles) + j
					break
				}
			}
		}
		if found < 0 {
			found = min(i, max(0, len(newFiles)+len(newCommits)-1))
			if n.tab == tab && n.detail {
				n.detail = false
				n.otherSide = false
			}
		}
		n.cursor[tab] = found
	}
}

func (n *navigation) selection(s gitstate.State) (gitstate.DiffRequest, ui.Detail) {
	var req gitstate.DiffRequest
	if n.compare {
		c := s.Comparison
		d := ui.Detail{Title: ui.CompareTitle(c)}
		switch {
		case c.Head == "":
			d.Message = "no commits to compare"
		case c.Problem != "":
			d.Message = c.Problem
		case c.Head == c.MergeBase && c.Base == s.Upstream:
			d.Message = "nothing to push to " + c.Base
		case c.Head == c.MergeBase || c.Files == 0:
			d.Message = "no committed changes since the merge base with " + c.Base
		default:
			req = gitstate.DiffRequest{OID: c.Head, From: c.MergeBase}
		}
		return req, d
	}
	files, commits := items(s, n.tab)
	i := n.cursor[n.tab]
	if i < len(files) {
		f := files[i].File
		mixed := f.Kind == "staged+worktree"
		staged := (files[i].Group == ui.Staged) != (mixed && n.otherSide)
		label := "worktree"
		if staged {
			label = "staged"
		}
		return f.Request(staged), ui.Detail{Title: label + "  " + f.Path, Mixed: mixed}
	}
	if i -= len(files); i < len(commits) {
		c := commits[i]
		return gitstate.DiffRequest{OID: c.OID}, ui.Detail{Title: c.Short + "  " + c.Subject, Commit: true}
	}
	return req, ui.Detail{}
}

func (n *navigation) move(s gitstate.State, delta int) {
	advance := func(pos int) int { return max(0, pos+delta) }
	switch {
	case n.help:
		n.scroll[ui.TabHelp] = advance(n.scroll[ui.TabHelp])
	case n.compare:
		n.compareScroll = advance(n.compareScroll)
	case n.detail:
		n.detailScroll = advance(n.detailScroll)
	case n.tab == ui.TabOverview || n.tab == ui.TabFiles || n.tab == ui.TabGraph:
		files, commits := items(s, n.tab)
		n.cursor[n.tab] = min(max(0, len(files)+len(commits)-1), advance(n.cursor[n.tab]))
	default:
		n.scroll[n.tab] = advance(n.scroll[n.tab])
	}
}

func moveBy(key string, height int) int {
	switch key {
	case "down", "j", "J":
		return 1
	case "up", "k", "K":
		return -1
	case "wheeldown":
		return wheelStep
	case "wheelup":
		return -wheelStep
	case "pagedown", "f", "F":
		return pageStep(height)
	case "pageup", "b", "B":
		return -pageStep(height)
	case "d", "D":
		return halfPageStep(height)
	case "u", "U":
		return -halfPageStep(height)
	case "home":
		return -1 << 30
	case "end":
		return 1 << 30
	}
	return 0
}

func (n *navigation) handle(key string, s gitstate.State, opts ui.Options) {
	if delta := moveBy(key, opts.Height); delta != 0 {
		n.move(s, delta)
		return
	}
	if n.help {
		return
	}
	if row, col, ok := parseMouseKey(key); ok && opts.Mouse {
		idx, hit := ui.ItemAt(s, n.tab, opts, row, col)
		if !hit {
			return
		}
		if idx == ui.CompareRow {
			key = "c"
		} else {
			n.cursor[n.tab] = idx
			key = "\r"
		}
	}
	if key == "c" {
		n.compare = !n.compare
		n.compareScroll = 0
		return
	}
	if n.compare {
		return
	}
	files, commits := items(s, n.tab)
	pos := n.cursor[n.tab]
	if n.detail {
		switch {
		case pos < len(files) && files[pos].File.Kind == "staged+worktree" && (key == "s" || key == "S"):
			n.otherSide = !n.otherSide
		case key == "n" && pos >= len(files) && pos+1 < len(files)+len(commits):
			n.cursor[n.tab]++
		case key == "p" && pos > len(files):
			n.cursor[n.tab]--
		default:
			return
		}
		n.detailScroll = 0
		return
	}
	switch key {
	case "\r", "\n":
		if pos < len(files)+len(commits) {
			n.detail = true
			n.detailScroll = 0
		}
	case "p":
		if n.tab == ui.TabOverview && ui.CanPreview(opts) {
			n.showPreview = !n.showPreview
		}
	case "s", "S":
		if n.tab == ui.TabDiff {
			n.diffStaged = !n.diffStaged
			n.scroll[n.tab] = 0
		}
	}
}

type diffResult struct {
	id    int
	lines []string
	err   error
}

type diffLoader struct {
	results     chan diffResult
	cancel      context.CancelFunc
	id          int
	key         gitstate.DiffRequest
	lines       []string
	message     string
	pending     bool
	copyOnReady bool
}

func (l *diffLoader) reset() {
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.id++
	l.key = gitstate.DiffRequest{}
	l.lines = nil
	l.message = ""
	l.pending = false
	l.copyOnReady = false
}

func (l *diffLoader) request(ctx context.Context, root string, key gitstate.DiffRequest, preview bool) {
	if key == l.key {
		return
	}
	l.reset()
	l.key = key
	if key == (gitstate.DiffRequest{}) {
		return
	}
	query, cancel := context.WithTimeout(ctx, 5*time.Second)
	l.cancel = cancel
	l.pending = true
	l.message = "loading diff..."
	go func(id int) {
		defer cancel()
		if preview {
			// Skip intermediate rows when the user holds down j or k.
			select {
			case <-time.After(80 * time.Millisecond):
			case <-query.Done():
				return
			}
		}
		lines, err := gitstate.ReadDiff(query, root, key)
		select {
		case l.results <- diffResult{id, lines, err}:
		case <-ctx.Done():
		}
	}(l.id)
}

// A copy requested while loading belongs only to this specific selection.
func (l *diffLoader) accept(result diffResult) (copyNow bool) {
	if result.id != l.id {
		return false
	}
	l.pending = false
	l.lines = result.lines
	l.message = ""
	if result.err != nil {
		l.message = "diff unavailable: " + result.err.Error()
	}
	copyNow = l.copyOnReady
	l.copyOnReady = false
	return copyNow
}

func (n *navigation) renderOptions(ctx context.Context, s gitstate.State, opts ui.Options, l *diffLoader) ui.Options {
	active := n.active()
	opts.Cursor = n.cursor[active]
	opts.Scroll = n.scroll[active]
	opts.DiffStaged = n.diffStaged
	preview := n.showPreview && active == ui.TabOverview && ui.CanPreview(opts)
	if !n.help && (n.detail || n.compare || preview) {
		req, d := n.selection(s)
		full := n.detail || n.compare
		l.request(ctx, s.RepoRoot, req, !full)
		if req != (gitstate.DiffRequest{}) {
			d.Lines, d.Message = l.lines, l.message
		}
		if full {
			opts.Detail = &d
			scroll := &n.detailScroll
			if n.compare {
				scroll = &n.compareScroll
			}
			if !l.pending {
				*scroll = min(*scroll, ui.MaxScroll(s, active, opts))
			}
			opts.Scroll = *scroll
			return opts
		}
		if d.Title != "" {
			opts.Preview = &d
		}
	} else if !n.help && l.pending {
		l.reset()
	}
	if active == ui.TabGraph || active == ui.TabFiles {
		opts.Scroll = ui.ListScroll(s, active, opts)
	}
	opts.Scroll = min(opts.Scroll, ui.MaxScroll(s, active, opts))
	n.scroll[active] = opts.Scroll
	return opts
}

func (l *diffLoader) copy(ctx context.Context) string {
	if l.pending {
		l.copyOnReady = true
		return ""
	}
	if len(l.lines) == 0 {
		return "no diff to copy"
	}
	return copyText(ctx, "diff", joinDiffSections(l.lines))
}
