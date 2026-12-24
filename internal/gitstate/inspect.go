package gitstate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Never infer a revision from a decorated, truncated graph line. Connector
// rows have no NUL fields and are deliberately not selectable.
const historyFormat = "--format=%x00%H%x00%h%x00%s%x00%d%x00%an%x00%cr"

type Commit struct {
	OID, Short, Subject string
	Author, Age         string
	// Prefix is the graph drawn before the hash, and Refs the decoration.
	Prefix, Refs string
	Row          int
	// Head, Unpushed and Unpulled are only set on State.Recent.
	Head, Unpushed, Unpulled bool
}

func parseHistory(out string) ([]string, []Commit) {
	var graph []string
	var commits []Commit
	for _, line := range nonEmptyLines(out) {
		fields := strings.SplitN(line, "\x00", 7)
		if len(fields) == 7 {
			refs := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(fields[4]), "("), ")")
			commits = append(commits, Commit{OID: fields[1], Short: fields[2], Subject: fields[3], Author: fields[5], Age: fields[6], Prefix: fields[0], Refs: refs, Row: len(graph)})
			line = fields[0] + fields[2] + " " + fields[3] + fields[4]
		}
		graph = append(graph, line)
	}
	return graph, commits
}

// collectRecent reads the history that explains where HEAD stands: its own
// commits, the upstream it is pushed to and the default branch it started from.
func collectRecent(ctx context.Context, root string, state *State, limit int) ([]string, []Commit, error) {
	revs := []string{state.headOID}
	sides := map[string]byte{}
	if state.Upstream != "" && !state.UpstreamGone {
		revs = append(revs, "@{upstream}")
		if state.Ahead+state.Behind > 0 {
			out, err := git(ctx, root, "rev-list", "--left-right", state.headOID+"...@{upstream}", "--")
			if err != nil {
				return nil, nil, err
			}
			for _, line := range nonEmptyLines(out) {
				sides[line[1:]] = line[0]
			}
		}
	}
	if _, ref, err := comparisonBase(state); err == nil {
		revs = append(revs, ref)
	}
	args := []string{"log", "--graph", "--decorate=short", "--no-color", "--no-show-signature", historyFormat, "--date-order", "-n", strconv.Itoa(limit)}
	out, err := git(ctx, root, append(append(args, revs...), "--")...)
	if err != nil {
		return nil, nil, err
	}
	graph, commits := parseHistory(out)
	for i := range commits {
		c := &commits[i]
		c.Head = c.OID == state.headOID
		c.Unpushed, c.Unpulled = sides[c.OID] == '<', sides[c.OID] == '>'
	}
	return graph, commits, nil
}

type Stat struct {
	Added, Deleted int
	Binary, Known  bool
}

// --numstat -z --patch separates the stats from the patch with an extra
// NUL. A rename has an empty path followed by the old and new names.
func extractStats(out string, stats map[string]Stat) string {
	if raw, patch, ok := strings.Cut(out, "\x00\x00"); ok {
		parseStats(raw, stats)
		return patch
	}
	return out
}

func parseStats(raw string, stats map[string]Stat) {
	for raw != "" {
		var line string
		line, raw, _ = strings.Cut(raw, "\x00")
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) != 3 {
			continue
		}
		name := fields[2]
		if name == "" {
			_, raw, _ = strings.Cut(raw, "\x00")
			name, raw, _ = strings.Cut(raw, "\x00")
		}
		if name == "" {
			continue
		}
		added, _ := strconv.Atoi(fields[0])
		deleted, _ := strconv.Atoi(fields[1])
		stats[name] = Stat{Added: added, Deleted: deleted, Binary: fields[0] == "-", Known: true}
	}
}

type FileStat struct {
	Name string
	Stat
}

// committedStats remembers the latest answer for one kind of diff. Commits never
// change, so a refresh only reads the files again once an object id differs.
// Every revision in args must therefore be an object id, not a name.
type committedStats struct {
	sync.Mutex
	key   string
	files []FileStat
}

var headFiles, outgoingFiles, comparisonFiles committedStats

func (c *committedStats) read(ctx context.Context, root string, args ...string) ([]FileStat, error) {
	c.Lock()
	defer c.Unlock()
	key := root + "\x00" + strings.Join(args, "\x00")
	if c.key == key {
		return c.files, nil
	}
	out, err := git(ctx, root, append(args, "--")...)
	if err != nil {
		return nil, err
	}
	stats := map[string]Stat{}
	parseStats(out, stats)
	files := make([]FileStat, 0, len(stats))
	for name, stat := range stats {
		files = append(files, FileStat{name, stat})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	c.key, c.files = key, files
	return files, nil
}

func collectHeadFiles(ctx context.Context, root, oid string) ([]FileStat, error) {
	return headFiles.read(ctx, root, "show", "--format=", "--numstat", "-z", "--root", "--diff-merges=first-parent", "--no-ext-diff", "--no-textconv", "--no-color", "--no-notes", "--no-show-signature", oid)
}

// collectOutgoing lists the files a push would change. Like the comparison with
// the default branch it starts at the merge base, which leaves out commits still to be pulled.
func collectOutgoing(ctx context.Context, root, head string) ([]FileStat, error) {
	base, err := gitWithAllowedExitCodes(ctx, root, []int{1}, "merge-base", "@{upstream}", head)
	if base = strings.TrimSpace(base); err != nil || base == "" {
		return nil, err
	}
	return outgoingFiles.read(ctx, root, "diff", "--no-ext-diff", "--no-textconv", "--numstat", "-z", base, head)
}

type Comparison struct {
	Base, MergeBase, Head          string
	Commits, Files, Added, Deleted int
	Stats                          []FileStat
	Problem                        string
}

// comparisonBase picks what HEAD is measured from: the default branch, or on the
// default branch itself the upstream it is pushed to.
func comparisonBase(state *State) (name, ref string, err error) {
	has := func(name string, remote bool) bool {
		return slices.ContainsFunc(state.Refs, func(r Ref) bool { return r.Remote == remote && r.Name == name })
	}
	for _, branch := range []string{state.remoteDefault, "main", "master"} {
		if branch == "" {
			continue
		}
		current, tracked := state.Branch == branch, "origin/"+branch
		switch {
		case current && state.Upstream != "" && !state.UpstreamGone:
			return state.Upstream, "@{upstream}", nil
		case !current && has(branch, false):
			return branch, "refs/heads/" + branch, nil
		case has(tracked, true):
			return tracked, "refs/remotes/" + tracked, nil
		case current:
			return "", "", fmt.Errorf("%s has no upstream to compare with", branch)
		}
	}
	return "", "", errors.New("no default branch to compare with: origin/HEAD, main and master are missing")
}

func compareBase(ctx context.Context, root string, state *State) Comparison {
	head := state.headOID
	c := Comparison{Head: head}
	name, ref, err := comparisonBase(state)
	if err != nil {
		c.Problem = err.Error()
		return c
	}
	c.Base = name
	base, err := git(ctx, root, "merge-base", ref, head)
	if err != nil {
		c.Problem = "no merge base available with " + c.Base
		return c
	}
	c.MergeBase = strings.TrimSpace(base)
	if c.MergeBase == head {
		return c
	}
	count, err := git(ctx, root, "rev-list", "--count", ref+".."+head, "--")
	if err != nil {
		c.Problem = err.Error()
		return c
	}
	c.Commits, _ = strconv.Atoi(strings.TrimSpace(count))
	c.Stats, err = comparisonFiles.read(ctx, root, "diff", "--no-ext-diff", "--no-textconv", "--numstat", "-z", c.MergeBase, head)
	if err != nil {
		c.Problem = err.Error()
		return c
	}
	c.Files = len(c.Stats)
	for _, s := range c.Stats {
		c.Added += s.Added
		c.Deleted += s.Deleted
	}
	return c
}

// DiffRequest identifies one detail view, independently of the current
// branch or cursor. An OID alone selects a commit, two select a comparison.
type DiffRequest struct {
	OID, From         string
	Name, Original    string
	Staged, Untracked bool
}

func (f File) Request(staged bool) DiffRequest {
	return DiffRequest{Name: f.Name, Original: f.Original, Staged: staged, Untracked: f.Kind == "untracked"}
}

func ReadDiff(ctx context.Context, root string, req DiffRequest) ([]string, error) {
	var args []string
	var allowed []int
	switch {
	case req.From != "":
		args = append(diffArgs("diff"), req.From, req.OID, "--")
	case req.OID != "":
		// Include the first commit, and show merges against their first parent.
		args = append(diffArgs("show", "--format=", "--no-notes", "--no-show-signature", "--root", "--diff-merges=first-parent"), req.OID, "--")
	case req.Name == "":
		return nil, fmt.Errorf("no file or commit selected")
	case req.Untracked:
		args = append(diffArgs("diff", "--no-index"), "--", "/dev/null", req.Name)
		allowed = []int{1}
	default:
		args = diffArgs("--literal-pathspecs", "diff")
		if req.Staged {
			args = append(args, "--cached")
		}
		args = append(args, "--", req.Name)
		if req.Staged && req.Original != "" {
			args = append(args, req.Original)
		}
	}
	out, err := gitWithAllowedExitCodes(ctx, root, allowed, args...)
	if err != nil {
		return nil, err
	}
	text, dropped := stripUnappliableSections(out)
	return diffLines(noteOmitted(joinRawDiffs(text), dropped)), nil
}
