package main

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/lef237/gst/internal/gitstate"
	"github.com/lef237/gst/internal/ui"
)

func TestKeySequenceAndStandaloneEscape(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	chunks := make(chan []byte, 4)
	keys := decodeKeys(ctx, chunks)
	chunks <- []byte("3jj\x1b")
	chunks <- []byte("[B\r\x1bq\x1b")
	for _, want := range []string{"3", "j", "j", "down", "\r", "esc", "q", "esc"} {
		select {
		case got := <-keys:
			if got != want {
				t.Fatalf("got %q want %q", got, want)
			}
		case <-time.After(time.Second):
			t.Fatal("missing key", want)
		}
	}
	close(chunks)
	if _, ok := <-keys; ok {
		t.Fatal("extra key")
	}
}

func TestFrameDrawerOnlyWritesChangedLines(t *testing.T) {
	drawer := frameDrawer{}
	first := drawer.render("one\ntwo\nthree")
	if !strings.Contains(first, "\x1b[H") || !strings.Contains(first, "one") || !strings.Contains(first, "three") {
		t.Fatalf("initial draw should paint the whole frame: %q", first)
	}

	second := drawer.render("one\nTWO\nthree")
	if !strings.Contains(second, "\x1b[2;1H\x1b[2KTWO") {
		t.Fatalf("second draw should update only row 2: %q", second)
	}
	if strings.Contains(second, "one") || strings.Contains(second, "three") {
		t.Fatalf("second draw repainted unchanged lines: %q", second)
	}

	unchanged := drawer.render("one\nTWO\nthree")
	if unchanged != "" {
		t.Fatalf("unchanged frame should not write terminal output: %q", unchanged)
	}
}

func TestFrameDrawerClearsRemovedLines(t *testing.T) {
	drawer := frameDrawer{}
	_ = drawer.render("one\ntwo\nthree")

	out := drawer.render("one")
	if !strings.Contains(out, "\x1b[2;1H\x1b[2K") || !strings.Contains(out, "\x1b[3;1H\x1b[2K") {
		t.Fatalf("shorter frame should clear removed rows: %q", out)
	}
}

func TestFrameDrawerUsesScrollRegionForOneLineScroll(t *testing.T) {
	drawer := frameDrawer{}
	_ = drawer.render("title 1\nA\nB\nC\nD\nfooter")

	out := drawer.render("title 2\nB\nC\nD\nE\nfooter")
	if !strings.Contains(out, "\x1b[2;5r\x1b[2;1H\x1b[S\x1b[r") {
		t.Fatalf("one-line scroll should use a terminal scroll region: %q", out)
	}
	if strings.Contains(out, "\x1b[2;1H\x1b[2KB") || strings.Contains(out, "\x1b[3;1H\x1b[2KC") || strings.Contains(out, "\x1b[4;1H\x1b[2KD") {
		t.Fatalf("shifted rows should not be repainted after scroll region: %q", out)
	}
	if !strings.Contains(out, "\x1b[1;1H\x1b[2Ktitle 2") || !strings.Contains(out, "\x1b[5;1H\x1b[2KE") {
		t.Fatalf("scroll title and new edge row should be redrawn: %q", out)
	}
}

func TestPrintOnceReturnsFailureOutsideGitRepo(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(cwd); err != nil {
			t.Fatal(err)
		}
	})
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	if got := printOnce(context.Background(), gitstate.Options{}, ui.Options{}); got != 1 {
		t.Fatalf("printOnce outside a git repository = %d, want 1", got)
	}
}

func TestParseKeyDecodesArrowKeys(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{input: "\x1b[A", want: "up"},
		{input: "\x1b[B", want: "down"},
		{input: "\x1b[C", want: "right"},
		{input: "\x1b[D", want: "left"},
		{input: "\x1b[5~", want: "pageup"},
		{input: "\x1b[6~", want: "pagedown"},
		{input: "\x1b[H", want: "home"},
		{input: "\x1b[F", want: "end"},
		{input: "\x1b[1~", want: "home"},
		{input: "\x1b[4~", want: "end"},
		{input: "\x1bOC", want: "right"},
		{input: "\x1bOD", want: "left"},
		{input: "\x1b[<0;39;2M", want: mouseKey(2, 39)},
		{input: "\x1b[M" + string([]byte{32, 32 + 39, 32 + 2}), want: mouseKey(2, 39)},
		{input: "\x1b[<64;39;2M", want: "wheelup"},
		{input: "\x1b[<65;39;2M", want: "wheeldown"},
		{input: "\x1b[M" + string([]byte{32 + 64, 32 + 39, 32 + 2}), want: "wheelup"},
		{input: "\x1b[M" + string([]byte{32 + 65, 32 + 39, 32 + 2}), want: "wheeldown"},
		{input: "q", want: "q"},
	}

	for _, tt := range tests {
		reader := bufio.NewReader(strings.NewReader(tt.input))
		first, err := reader.ReadByte()
		if err != nil {
			t.Fatal(err)
		}
		got, err := parseKey(reader, first)
		if err != nil {
			t.Fatalf("parseKey(%q): %v", tt.input, err)
		}
		if got != tt.want {
			t.Fatalf("parseKey(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestParseKeyIgnoresNonClickMouseSequences(t *testing.T) {
	tests := []string{
		"\x1b[<0;39;2m",
		"\x1b[<66;39;2M",
		"\x1b[<32;39;2M",
	}

	for _, input := range tests {
		reader := bufio.NewReader(strings.NewReader(input + "q"))
		first, err := reader.ReadByte()
		if err != nil {
			t.Fatal(err)
		}
		got, err := parseKey(reader, first)
		if err != nil {
			t.Fatalf("parseKey(%q): %v", input, err)
		}
		if got != "" {
			t.Fatalf("parseKey(%q) = %q, want ignored", input, got)
		}
		next, err := reader.ReadByte()
		if err != nil {
			t.Fatalf("ignored sequence should be fully consumed: %v", err)
		}
		if next != 'q' {
			t.Fatalf("ignored sequence left extra byte %q before q", next)
		}
	}
}

func TestTabClickSelectsRenderedTab(t *testing.T) {
	tab, ok := tabClick(mouseKey(2, 30), ui.TabOverview, false, true, 120)
	if !ok || tab != ui.TabRepo {
		t.Fatalf("tab click = %v, %v; want repo", tab, ok)
	}

	if tab, ok := tabClick(mouseKey(3, 30), ui.TabOverview, false, true, 120); ok {
		t.Fatalf("click outside tab row should be ignored, got %v", tab)
	}
	if tab, ok := tabClick(mouseKey(2, 30), ui.TabOverview, true, true, 120); ok {
		t.Fatalf("native status click should be ignored, got %v", tab)
	}
	if tab, ok := tabClick(mouseKey(2, 30), ui.TabOverview, false, false, 120); ok {
		t.Fatalf("loading click should be ignored, got %v", tab)
	}
}

func TestTabNavigationWraps(t *testing.T) {
	if got := nextTab(ui.TabOverview); got != ui.TabDiff {
		t.Fatalf("next overview = %v, want diff", got)
	}
	if got := previousTab(ui.TabOverview); got != ui.TabRepo {
		t.Fatalf("previous overview = %v, want repo", got)
	}
	if got := nextTab(ui.TabHelp); got != ui.TabOverview {
		t.Fatalf("next help = %v, want overview", got)
	}
	if got := previousTab(ui.TabHelp); got != ui.TabRepo {
		t.Fatalf("previous help = %v, want repo", got)
	}
}

func TestDiffClipboardPayloads(t *testing.T) {
	state := gitstate.State{
		StagedDiff: []string{
			"diff --git a/file.txt b/file.txt",
			"+staged",
		},
		WorktreeDiff: []string{
			"diff --git a/file.txt b/file.txt",
			"+worktree",
		},
		HeadDiff: []string{
			"diff --git a/file.txt b/file.txt",
			"+final",
		},
	}

	label, text := diffPayload(state, worktreeDiffTarget)
	if label != "worktree diff" || text != "diff --git a/file.txt b/file.txt\n+worktree\n" {
		t.Fatalf("worktree payload = %q, %q", label, text)
	}

	label, text = diffPayload(state, stagedDiffTarget)
	if label != "staged diff" || text != "diff --git a/file.txt b/file.txt\n+staged\n" {
		t.Fatalf("staged payload = %q, %q", label, text)
	}

	label, text = diffPayload(state, fullDiffTarget)
	want := "diff --git a/file.txt b/file.txt\n+final\n"
	if label != "full diff" || text != want {
		t.Fatalf("all payload = %q, %q", label, text)
	}
}

func TestDiffClipboardPayloadEmpty(t *testing.T) {
	_, text := diffPayload(gitstate.State{}, fullDiffTarget)
	if text != "" {
		t.Fatalf("empty all-diff payload = %q, want empty", text)
	}
}

func TestNavigationPreservesSelectionAcrossViews(t *testing.T) {
	s := gitstate.State{
		Files:      []gitstate.File{{Name: "both", Path: "both", Kind: "staged+worktree"}},
		Recent:     []gitstate.Commit{{OID: "a", Short: "a"}, {OID: "b", Short: "b"}},
		Comparison: gitstate.Comparison{Base: "main", MergeBase: "base", Head: "head", Files: 1},
	}
	n := newNavigation()
	press := func(k string) { n.handle(k, s, ui.Options{Width: 100, Height: 24, Interactive: true}) }
	press("\r")
	req, d := n.selection(s)
	if !n.detail || !d.Mixed || !req.Staged || req.Name != "both" {
		t.Fatal(req, d)
	}
	press("s")
	if req, _ := n.selection(s); req.Staged {
		t.Fatal(req)
	}
	n.back()
	press("j")
	if req, _ := n.selection(s); req.Staged || req.Name != "both" {
		t.Fatal(req)
	}
	press("j")
	press("\n")
	press("n")
	press("j")
	if req, d := n.selection(s); !d.Commit || req.OID != "b" || n.detailScroll != 1 {
		t.Fatal(req, d, n)
	}
	press("c")
	press("d")
	if req, _ := n.selection(s); req.From != "base" || req.OID != "head" || n.compareScroll == 0 {
		t.Fatal(req, n)
	}
	n.help = true
	n.back()
	n.back()
	if n.compare || !n.detail || n.detailScroll != 1 {
		t.Fatal(n)
	}
	press("p")
	if n.detailScroll != 0 || n.cursor[ui.TabOverview] != 2 {
		t.Fatal(n)
	}
	updated := s
	updated.Recent = append([]gitstate.Commit{{OID: "new"}}, s.Recent...)
	n.refresh(s, updated)
	n.back()
	if n.cursor[ui.TabOverview] != 3 || n.detail {
		t.Fatal(n)
	}
	n.refresh(updated, gitstate.State{})
	if n.cursor[ui.TabOverview] != 0 {
		t.Fatal(n)
	}
}

func TestFrameDrawerRepaintsUnchangedLinesAfterReset(t *testing.T) {
	d := frameDrawer{}
	d.render("header\nbody")
	if out := d.render("header\nbody"); out != "" {
		t.Fatalf("an unchanged frame should not be drawn: %q", out)
	}
	d.reset()
	out := d.render("header\nbody")
	if !strings.Contains(out, "header") || !strings.Contains(out, "body") || !strings.HasSuffix(out, "\x1b[J") {
		t.Fatalf("reset should repaint everything: %q", out)
	}
}

func TestSelectionFollowsFileBetweenGroups(t *testing.T) {
	file := func(name, kind string) gitstate.File { return gitstate.File{Name: name, Path: name, Kind: kind} }
	state := func(files ...gitstate.File) gitstate.State { return gitstate.State{Files: files} }
	before := state(file("a", "worktree"), file("b", "staged+worktree"))
	n := newNavigation()
	n.cursor[ui.TabOverview] = 2 // the unstaged side of b
	n.detail, n.otherSide = true, true
	if req, _ := n.selection(before); req.Name != "b" || !req.Staged {
		t.Fatal(req)
	}
	after := state(file("a", "worktree"), file("b", "staged"))
	n.refresh(before, after)
	if req, _ := n.selection(after); !n.detail || n.otherSide || req.Name != "b" || !req.Staged {
		t.Fatal(n, req)
	}

	// git rm --cached leaves a staged deletion and an untracked file.
	both := state(file("c", "staged"), file("c", "untracked"))
	n = newNavigation()
	n.cursor[ui.TabOverview] = 1
	n.refresh(both, both)
	if req, _ := n.selection(both); !req.Untracked {
		t.Fatal(n, req)
	}
}

func TestPrintOnceEndsWithNewline(t *testing.T) {
	t.Chdir(t.TempDir())
	if out, err := exec.Command("git", "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	stdout := os.Stdout
	defer func() { os.Stdout = stdout }()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := run([]string{"--once"})
	w.Close()
	out, err := io.ReadAll(r)
	if err != nil || code != 0 || !strings.HasSuffix(string(out), "\n") || strings.HasSuffix(string(out), "\n\n") {
		t.Fatalf("%d %v %q", code, err, out)
	}
}

func TestGraphNavigationSkipsConnectorsAndKeepsCursorVisible(t *testing.T) {
	s := gitstate.State{Graph: []string{"* a", "|/", "* b", "|\\", "* c", "* d"}, Commits: []gitstate.Commit{
		{OID: "a", Row: 0}, {OID: "b", Row: 2}, {OID: "c", Row: 4}, {OID: "d", Row: 5},
	}}
	n := newNavigation()
	n.switchTo(ui.TabGraph)
	opts := ui.Options{Width: 90, Height: 8, Interactive: true, Mouse: true}
	n.handle(mouseKey(5, 4), s, opts)
	if n.detail {
		t.Fatal("connector selected")
	}
	n.handle(mouseKey(6, 4), s, opts)
	req, _ := n.selection(s)
	if !n.detail || req.OID != "b" {
		t.Fatal(n, req)
	}
	n.back()
	n.handle("end", s, opts)
	got := n.renderOptions(context.Background(), s, opts, &diffLoader{})
	if got.Scroll != 3 || !strings.Contains(ui.RenderTab(s, ui.TabGraph, got), "> * d") {
		t.Fatal(got)
	}
}

func TestIgnoreLateDiffResult(t *testing.T) {
	l := diffLoader{id: 3, pending: true}
	if got := l.copy(context.Background()); got != "" || !l.copyOnReady {
		t.Fatal("copy was not queued")
	}
	if l.accept(diffResult{id: 2, lines: []string{"old"}}) {
		t.Fatal("stale result triggered copy")
	}
	if !l.pending || len(l.lines) != 0 {
		t.Fatal(l)
	}
	if !l.accept(diffResult{id: 3, lines: []string{"new"}}) || l.copyOnReady {
		t.Fatal("matching result should trigger one copy")
	}
	if l.pending || len(l.lines) != 1 || l.lines[0] != "new" {
		t.Fatal(l)
	}
}

func TestNavigationPreviewAndEmptyComparison(t *testing.T) {
	n := newNavigation()
	l := diffLoader{key: gitstate.DiffRequest{OID: "c"}, lines: []string{"+hello"}}
	s := gitstate.State{Recent: []gitstate.Commit{{OID: "c", Short: "c", Subject: "show diff"}}}
	opts := ui.Options{Width: 120, Height: 24, Interactive: true}
	render := func() ui.Options { return n.renderOptions(context.Background(), s, opts, &l) }
	if o := render(); o.Preview != nil {
		t.Fatal("the preview should start closed")
	}
	l.key, l.lines = gitstate.DiffRequest{OID: "c"}, []string{"+hello"}
	n.handle("p", s, opts)
	if o := render(); o.Preview == nil || !strings.Contains(ui.Render(s, o), "+hello") {
		t.Fatal(o)
	}
	n.handle("p", s, opts)
	if o := render(); o.Preview != nil {
		t.Fatal(o)
	}
	n.handle("c", s, opts)
	if o := render(); o.Detail == nil || !strings.Contains(o.Detail.Message, "no commits") {
		t.Fatal(o)
	}
}
