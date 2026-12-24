package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lef237/gst/internal/gitstate"
)

func setHistory(s *gitstate.State, commits ...gitstate.Commit) {
	s.Recent, s.RecentGraph = nil, nil
	for i, c := range commits {
		c.Row, c.Prefix = i, "* "
		s.Recent = append(s.Recent, c)
		s.RecentGraph = append(s.RecentGraph, c.Prefix+c.Short+" "+c.Subject)
	}
}

func TestChangesFollowGitStatusOrder(t *testing.T) {
	files := []gitstate.File{
		{Name: "z.go", Path: "z.go", Status: ".M", Kind: "worktree"},
		{Name: "new.go", Path: "new.go", Status: "??", Kind: "untracked"},
		{Name: "b.go", Path: "a.go -> b.go", Status: "RM", Kind: "staged+worktree"},
		{Name: "a.txt", Path: "a.txt", Status: "UU", Kind: "conflict"},
		{Name: "gone.go", Path: "gone.go", Status: "D.", Kind: "staged"},
	}
	var got []string
	for _, c := range Changes(files) {
		label, _ := c.Group.label()
		got = append(got, label+" "+strings.TrimSpace(c.code())+" "+c.path())
	}
	want := "CONFLICTS UU a.txt|STAGED R a.go -> b.go|STAGED D gone.go|NOT STAGED M b.go|NOT STAGED M z.go|UNTRACKED ? new.go"
	if strings.Join(got, "|") != want {
		t.Fatalf("got  %s\nwant %s", strings.Join(got, "|"), want)
	}
}

func TestOverviewKeepsEveryGroupVisible(t *testing.T) {
	s := gitstate.State{Head: "1234567", Branch: "main"}
	for i := range 40 {
		name := fmt.Sprintf("file%02d.go", i)
		s.Files = append(s.Files,
			gitstate.File{Name: "s" + name, Path: "s" + name, Status: "M.", Kind: "staged"},
			gitstate.File{Name: "w" + name, Path: "w" + name, Status: ".M", Kind: "worktree"})
	}
	s.Files = append(s.Files, gitstate.File{Name: "note", Path: "note", Status: "??", Kind: "untracked"})
	setHistory(&s, gitstate.Commit{Short: "1234567", Subject: "tip", Head: true})
	for _, width := range []int{80, 120} {
		for _, cursor := range []int{0, 39, 40, 79, 80, 81} {
			out := Render(s, Options{Width: width, Height: 24, Interactive: true, Cursor: cursor})
			assertFits(t, out, width, 24)
			for _, want := range []string{"STAGED 40  [", "NOT STAGED 40  [", "UNTRACKED 1", "? note", "tip", "> "} {
				if !strings.Contains(out, want) {
					t.Fatalf("cursor %d misses %q:\n%s", cursor, want, out)
				}
			}
		}
	}
}

func TestOverviewGraphStaysAroundHead(t *testing.T) {
	s := gitstate.State{Head: "headhas", Branch: "old", Files: []gitstate.File{{Name: "a", Path: "a", Status: ".M", Kind: "worktree"}}}
	var commits []gitstate.Commit
	for i := range 100 {
		commits = append(commits, gitstate.Commit{Short: fmt.Sprintf("%07d", i), Subject: "main moved on"})
	}
	commits[60].Subject, commits[60].Head = "where I am", true
	setHistory(&s, commits...)
	for _, width := range []int{80, 120} {
		opts := Options{Width: width, Height: 24, Interactive: true}
		if out := Render(s, opts); !strings.Contains(out, "where I am") || !strings.Contains(out, "commit graph 60-") {
			t.Fatalf("HEAD is out of view:\n%s", out)
		}
		opts.Cursor = 1
		if out := Render(s, opts); !strings.Contains(out, "> * 0000000") {
			t.Fatalf("the selected commit is out of view:\n%s", out)
		}
	}
}

func TestSyncSummary(t *testing.T) {
	for _, tt := range []struct {
		state gitstate.State
		want  string
	}{
		{gitstate.State{Head: "a"}, "no upstream"},
		{gitstate.State{Head: "a", Detached: true}, "detached HEAD"},
		{gitstate.State{Head: "a", Upstream: "o/x"}, "in sync  o/x"},
		{gitstate.State{Head: "a", Upstream: "o/x", UpstreamGone: true}, "upstream gone  o/x"},
		{gitstate.State{Upstream: "o/x", UpstreamGone: true}, "o/x"},
		{gitstate.State{Head: "a", Upstream: "o/x", Ahead: 2, Behind: 1}, "pull 1  <|>>  2 push  o/x"},
		{gitstate.State{Head: "a", Upstream: "o/x", Behind: 3}, "pull 3  <<<|  0 push  o/x"},
		{gitstate.State{Head: "a", Upstream: "o/x", Ahead: 1, Behind: 500}, "pull 500  <<<<<<<<|>  1 push  o/x"},
	} {
		if got := syncSummary(tt.state, Options{}); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}

func TestStripNamesTheBaseOnlyOnce(t *testing.T) {
	s := gitstate.State{Head: "a", Branch: "main", Upstream: "origin/main", Ahead: 2}
	s.Comparison = gitstate.Comparison{Base: "origin/main", Head: "a", Commits: 2, Files: 1}
	opts := Options{Width: 120}
	if text, item := statusStrip(s, opts); strings.Count(text, "origin/main") != 1 || item != CompareRow {
		t.Fatalf("%q %d", text, item)
	}
	s.Branch, s.Upstream = "topic", "origin/topic"
	if text, item := statusStrip(s, opts); !strings.Contains(text, "origin/main +2 commits") || item != CompareRow {
		t.Fatalf("%q %d", text, item)
	}
	s.Comparison = gitstate.Comparison{Head: "a", Problem: "nothing to compare"}
	if text, item := statusStrip(s, opts); strings.Contains(text, "nothing") || item != -1 {
		t.Fatalf("%q %d", text, item)
	}
}

func TestChangeBar(t *testing.T) {
	for _, tt := range []struct {
		added, deleted, most int
		want                 string
	}{
		{0, 0, 5, ""},
		{3, 2, 5, "+++--"},
		{12000, 0, 12000, "++++++++++"},
		{1, 0, 12000, "+"},
		{1, 1, 12000, "+-"},
		{99, 1, 100, "+++++++++-"},
		{0, 100, 100, "----------"},
	} {
		got := changeBar(gitstate.Stat{Known: true, Added: tt.added, Deleted: tt.deleted}, tt.most, Options{})
		if got != tt.want {
			t.Errorf("+%d -%d of %d: got %q, want %q", tt.added, tt.deleted, tt.most, got, tt.want)
		}
	}
}

func TestTruncatePathKeepsFileName(t *testing.T) {
	for _, tt := range []struct {
		path  string
		width int
		want  string
	}{
		{"cmd/main.go", 11, "cmd/main.go"},
		{"packages/web/src/index.ts", 16, ".../src/index.ts"},
		{"packages/web/src/index.ts", 15, ".../index.ts"},
		{"averyveryverylongname.go", 10, "...name.go"},
		{"docs/日本語.md", 11, "...本語.md"},
		{"anything", 2, ".."},
	} {
		if got := truncatePath(tt.path, tt.width); got != tt.want || visibleLen(got) > tt.width {
			t.Errorf("%q in %d: got %q, want %q", tt.path, tt.width, got, tt.want)
		}
	}
}
