package ui

import (
	"fmt"

	"github.com/lef237/gst/internal/gitstate"
)

// repoLines lists everything that exists apart from the current work. Short
// lists come first, since remote branches and tags can run to hundreds.
func repoLines(state gitstate.State, width int, opts Options) []string {
	var lines []string
	add := func(title string, rows []string) {
		if len(rows) == 0 {
			return
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, color(opts, title, cyanBold))
		for _, row := range rows {
			lines = append(lines, truncate(row, width))
		}
	}

	var warnings []string
	for _, warning := range state.Warnings {
		warnings = append(warnings, "  "+color(opts, safeText(warning), yellow))
	}
	add(fmt.Sprintf("warnings  %d", len(warnings)), warnings)

	var branches [][]string
	for _, ref := range latestBranches(state, false) {
		branches = append(branches, []string{branchName(ref, width/2, opts), branchDistance(ref, opts), safeText(ref.Upstream), color(opts, ref.Hash, yellow), color(opts, ref.Age, dim)})
	}
	add(fmt.Sprintf("branches  %d", len(branches)), table(branches))

	add(fmt.Sprintf("stash  %d", len(state.Stashes)), indent(recentStashes(state, opts)))

	remotes := remoteRows(state)
	add("remotes", table(remotes))

	var tags [][]string
	for _, tag := range state.Tags {
		tags = append(tags, []string{"  " + color(opts, safeText(tag.Name), cyan), color(opts, tag.Hash, yellow), color(opts, tag.Age, dim), safeText(tag.Subject)})
	}
	add(fmt.Sprintf("tags  %d", len(tags)), table(tags))

	var tracked [][]string
	for _, ref := range latestBranches(state, true) {
		tracked = append(tracked, []string{branchName(ref, width/2, opts), color(opts, ref.Hash, yellow), color(opts, ref.Age, dim)})
	}
	add(fmt.Sprintf("remote branches  %d", len(tracked))+"  as of the last fetch", table(tracked))

	if len(lines) == 0 {
		return []string{color(opts, "no branches, stashes, tags or remotes yet", dim)}
	}
	return lines
}

// remoteRows names a direction only when fetch and push use different URLs.
func remoteRows(state gitstate.State) [][]string {
	var rows [][]string
	for i := 0; i < len(state.Remotes); i++ {
		r := state.Remotes[i]
		row := []string{"  " + safeText(r.Name), safeText(r.URL)}
		if i+1 < len(state.Remotes) && state.Remotes[i+1].Name == r.Name && state.Remotes[i+1].URL == r.URL {
			i++
		} else {
			row[1] += "  (" + r.Kind + ")"
		}
		rows = append(rows, row)
	}
	return rows
}

func indent(lines []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = "  " + line
	}
	return out
}
