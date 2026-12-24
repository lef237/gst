package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lef237/gst/internal/gitstate"
)

func sectionState() gitstate.State {
	s := gitstate.State{
		Head: "1234567", Branch: "main", Upstream: "origin/main",
		Refs: []gitstate.Ref{
			{Name: "alpha", Age: "3 days ago", Updated: 10, Upstream: "origin/alpha", Gone: true},
			{Name: "main", Age: "9 days ago", Updated: 5, Upstream: "origin/main", Current: true},
			{Name: "zeta", Age: "1 hour ago", Updated: 20, Upstream: "origin/zeta", Ahead: 2, Behind: 1},
			{Name: "origin/main", Remote: true},
		},
		Stashes:   []gitstate.Stash{{Name: "stash@{0}", Age: "2 hours ago", Message: "WIP on main"}},
		Tags:      []gitstate.Tag{{Name: "v1.0.0", Age: "5 days ago", Subject: "release"}},
		HeadFiles: []gitstate.FileStat{{Name: "cmd/main.go", Stat: gitstate.Stat{Known: true, Added: 4, Deleted: 1}}},
	}
	setHistory(&s, gitstate.Commit{Short: "1234567", Subject: "the whole subject", Author: "someone", Age: "9 days ago", Head: true})
	return s
}

func TestFreeRowsShowSections(t *testing.T) {
	s := sectionState()
	for _, width := range []int{80, 120} {
		out := Render(s, Options{Width: width, Height: 40, Interactive: true})
		assertFits(t, out, width, 40)
		last := -1
		for _, want := range []string{
			"working tree clean",
			"branches  3", "* main   in sync        9 days ago", "  zeta   ^2 v1          1 hour ago", "  alpha  upstream gone  3 days ago",
			"stash  1", "stash@{0}  2 hours ago  WIP on main",
			"last commit  1234567", "someone  9 days ago  1 file  +4 -1", "cmd/main.go +4 -1  ++++-",
			"tags  1", "v1.0.0  5 days ago  release",
		} {
			i := strings.Index(out, want)
			if i <= last {
				t.Fatalf("missing or misplaced %q:\n%s", want, out)
			}
			last = i
		}
	}
}

func TestSectionsOnlyUseFreeRows(t *testing.T) {
	s := sectionState()
	for i := range 40 {
		name := fmt.Sprintf("file%02d.go", i)
		s.Files = append(s.Files, gitstate.File{Name: name, Path: name, Status: ".M", Kind: "worktree"})
	}
	if out := Render(s, Options{Width: 120, Height: 30, Interactive: true}); strings.Contains(out, "stash@{0}") || !strings.Contains(out, "file22.go") {
		t.Fatalf("changes should use every row first:\n%s", out)
	}
	s.Files = s.Files[:3]
	for _, width := range []int{30, 80, 100, 120} {
		for height := 8; height < 45; height++ {
			assertFits(t, Render(s, Options{Width: width, Height: height, Interactive: true}), width, height)
		}
	}
}

func TestFitSections(t *testing.T) {
	make3 := func() []section {
		return []section{
			{"a", make([]overviewRow, 5)},
			{"b", make([]overviewRow, 1)},
			{"c", make([]overviewRow, 5)},
		}
	}
	for _, tt := range []struct {
		height int
		want   string
	}{
		{0, ""},
		{2, ""},
		{3, "a  [1-1]"},
		{8, "a  [1-3] b"},
		{9, "a  [1-1] b c  [1-1]"},
		{12, "a  [1-3] b c  [1-2]"},
		{30, "a b c"},
	} {
		var got []string
		rows := 0
		for _, s := range fitSections(make3(), tt.height, 2) {
			got = append(got, s.title)
			rows += len(s.rows) + 2
		}
		if strings.Join(got, " ") != tt.want || rows > tt.height {
			t.Errorf("height %d: got %q in %d rows, want %q", tt.height, strings.Join(got, " "), rows, tt.want)
		}
	}
}
