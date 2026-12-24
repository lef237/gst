package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lef237/gst/internal/gitstate"
)

func TestRepoTabListsEverythingOnce(t *testing.T) {
	s := sectionState()
	s.Refs[1].Hash, s.Refs[3].Hash, s.Refs[3].Age = "aaaaaaa", "bbbbbbb", "4 days ago"
	s.Tags[0].Hash = "ccccccc"
	s.Warnings = []string{"git status: something failed"}
	s.Remotes = []gitstate.Remote{
		{Name: "origin", Kind: "fetch", URL: "git@example.com:repo.git"},
		{Name: "origin", Kind: "push", URL: "git@example.com:repo.git"},
		{Name: "fork", Kind: "fetch", URL: "https://example.com/a.git"},
		{Name: "fork", Kind: "push", URL: "git@example.com:a.git"},
	}
	out := RenderTab(s, TabRepo, Options{Width: 100, Height: 40, Interactive: true})
	assertFits(t, out, 100, 40)
	last := -1
	for _, want := range []string{
		"[4:repo]",
		"warnings  1", "something failed",
		"branches  3", "* main   in sync        origin/main   aaaaaaa  9 days ago", "  zeta   ^2 v1", "  alpha  upstream gone",
		"stash  1", "  stash@{0}  2 hours ago  WIP on main",
		"remotes", "  origin  git@example.com:repo.git", "  fork    https://example.com/a.git  (fetch)", "  fork    git@example.com:a.git  (push)",
		"tags  1", "  v1.0.0  ccccccc  5 days ago  release",
		"remote branches  1  as of the last fetch", "  origin/main  bbbbbbb  4 days ago",
	} {
		i := strings.Index(out, want)
		if i <= last {
			t.Fatalf("missing or misplaced %q:\n%s", want, out)
		}
		last = i
	}
	if strings.Count(out, "stash@{0}") != 1 || strings.Count(out, "repo.git") != 1 {
		t.Fatalf("an entry is listed twice:\n%s", out)
	}
}

func TestRepoTabScrollsAndHandlesEmptyRepositories(t *testing.T) {
	var s gitstate.State
	opts := Options{Width: 80, Height: 12, Interactive: true}
	if out := RenderTab(s, TabRepo, opts); !strings.Contains(out, "no branches, stashes, tags or remotes yet") {
		t.Fatal(out)
	}
	for i := range 50 {
		s.Tags = append(s.Tags, gitstate.Tag{Name: fmt.Sprintf("v%d", i)})
	}
	opts.Scroll = MaxScroll(s, TabRepo, opts)
	if out := RenderTab(s, TabRepo, opts); opts.Scroll == 0 || !strings.Contains(out, "v49") || strings.Contains(out, "tags  50") {
		t.Fatalf("scroll %d:\n%s", opts.Scroll, out)
	}
}
