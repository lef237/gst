package ui

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/lef237/gst/internal/gitstate"
)

// section is a read-only summary that fills rows the overview has left over.
type section struct {
	title string
	rows  []overviewRow
	// lead marks the section that may claim up to half of the rows first.
	lead bool
}

// sections are listed by how much they say about the current work.
func sections(state gitstate.State, width int, opts Options) []section {
	var out []section
	add := func(title string, lines []string) {
		if len(lines) == 0 {
			return
		}
		rows := make([]overviewRow, len(lines))
		for i, line := range lines {
			rows[i] = overviewRow{truncate(line, width), -1}
		}
		out = append(out, section{title: title, rows: rows})
	}
	title, files := unpushed(state)
	add(title, fileStatLines(files, width, opts))
	if len(out) > 0 {
		out[0].lead = true
	}
	branches := recentBranches(state, opts)
	add(fmt.Sprintf("branches  %d", len(branches)), branches)
	add(fmt.Sprintf("stash  %d", len(state.Stashes)), recentStashes(state, opts))
	title, commit := lastCommit(state, files, width, opts)
	add(title, commit)
	add(fmt.Sprintf("tags  %d", len(state.Tags)), recentTags(state, opts))
	return out
}

// fitSections keeps the sections that fit with at least one row each, then
// lets them share the rest. Every section costs a fixed number of frame rows.
func fitSections(all []section, height, frame int) []section {
	n := min(len(all), max(0, height)/(frame+1))
	all = all[:n]
	sizes := make([]int, n)
	for i, s := range all {
		sizes[i] = len(s.rows)
	}
	room, claimed := height-n*frame, 0
	if n > 0 && all[0].lead {
		claimed = min(sizes[0], room/2)
		sizes[0] -= claimed
	}
	for i, rows := range shareRows(room-claimed, sizes, 0) {
		if i == 0 {
			rows += claimed
		}
		if s := &all[i]; rows < len(s.rows) {
			s.title += fmt.Sprintf("  [1-%d]", rows)
			s.rows = s.rows[:rows]
		}
	}
	return all
}

// column pads cells to the widest one.
func column(cells []string) []string {
	width := 0
	for _, cell := range cells {
		width = max(width, visibleLen(cell))
	}
	out := make([]string, len(cells))
	for i, cell := range cells {
		out[i] = padRight(cell, width)
	}
	return out
}

// recentBranches puts the current branch first and then the latest work.
func recentBranches(state gitstate.State, opts Options) []string {
	var refs []gitstate.Ref
	for _, ref := range state.Refs {
		if !ref.Remote {
			refs = append(refs, ref)
		}
	}
	sort.SliceStable(refs, func(i, j int) bool {
		if refs[i].Current != refs[j].Current {
			return refs[i].Current
		}
		return refs[i].Updated > refs[j].Updated
	})
	names, distances := make([]string, len(refs)), make([]string, len(refs))
	for i, ref := range refs {
		names[i] = "  " + truncate(safeText(ref.Name), 28)
		if ref.Current {
			names[i] = color(opts, "* "+truncate(safeText(ref.Name), 28), green)
		}
		distances[i] = branchDistance(ref, opts)
	}
	names, distances = column(names), column(distances)
	lines := make([]string, len(refs))
	for i, ref := range refs {
		lines[i] = names[i] + "  " + distances[i] + "  " + color(opts, ref.Age, dim)
	}
	return lines
}

func branchDistance(ref gitstate.Ref, opts Options) string {
	switch {
	case ref.Upstream == "":
		return color(opts, "no upstream", dim)
	case ref.Gone:
		return color(opts, "upstream gone", yellow)
	case ref.Ahead+ref.Behind == 0:
		return color(opts, "in sync", green)
	}
	var sides []string
	if ref.Ahead > 0 {
		sides = append(sides, color(opts, fmt.Sprintf("^%d", ref.Ahead), green))
	}
	if ref.Behind > 0 {
		sides = append(sides, color(opts, fmt.Sprintf("v%d", ref.Behind), magenta))
	}
	return strings.Join(sides, " ")
}

func recentStashes(state gitstate.State, opts Options) []string {
	names, ages := make([]string, len(state.Stashes)), make([]string, len(state.Stashes))
	for i, s := range state.Stashes {
		names[i], ages[i] = color(opts, s.Name, yellow), color(opts, s.Age, dim)
	}
	names, ages = column(names), column(ages)
	lines := make([]string, len(names))
	for i, s := range state.Stashes {
		lines[i] = names[i] + "  " + ages[i] + "  " + safeText(s.Message)
	}
	return lines
}

func recentTags(state gitstate.State, opts Options) []string {
	names, ages := make([]string, len(state.Tags)), make([]string, len(state.Tags))
	for i, tag := range state.Tags {
		names[i], ages[i] = color(opts, safeText(tag.Name), cyan), color(opts, tag.Age, dim)
	}
	names, ages = column(names), column(ages)
	lines := make([]string, len(names))
	for i, tag := range state.Tags {
		lines[i] = names[i] + "  " + ages[i] + "  " + safeText(tag.Subject)
	}
	return lines
}

// unpushed lists the files of the commits that only exist here. A branch without
// an upstream has no fixed push target, so it is measured from the default branch.
func unpushed(state gitstate.State) (string, []gitstate.FileStat) {
	c := state.Comparison
	switch {
	case state.Ahead > 0:
		return "to push  " + count(state.Ahead, "commit") + "  " + count(len(state.Outgoing), "file"), state.Outgoing
	case state.Upstream == "" && c.Commits > 0 && c.Problem == "":
		return "since " + c.Base + "  " + count(c.Commits, "commit") + "  " + count(c.Files, "file"), c.Stats
	}
	return "", nil
}

func fileStatLines(files []gitstate.FileStat, width int, opts Options) []string {
	var cols statColumns
	for _, f := range files {
		cols.add(safeText(f.Name), f.Stat)
	}
	lines := make([]string, len(files))
	for i, f := range files {
		lines[i] = "  " + cols.line(safeText(f.Name), f.Stat, width-2, opts)
	}
	return lines
}

// lastCommit leaves out its files when the section of listed files shows the
// same ones, which is the usual case for a single unpushed commit.
func lastCommit(state gitstate.State, listed []gitstate.FileStat, width int, opts Options) (string, []string) {
	for _, c := range state.Recent {
		if !c.Head {
			continue
		}
		added, deleted := 0, 0
		for _, f := range state.HeadFiles {
			added += f.Added
			deleted += f.Deleted
		}
		lines := []string{
			safeText(c.Subject),
			color(opts, safeText(c.Author)+"  "+c.Age, dim) + "  " + count(len(state.HeadFiles), "file") + "  " + lineStat(added, deleted, opts),
		}
		if !slices.Equal(state.HeadFiles, listed) {
			lines = append(lines, fileStatLines(state.HeadFiles, width, opts)...)
		}
		return "last commit  " + c.Short, lines
	}
	return "", nil
}
