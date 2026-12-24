package gitstate

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestParseStatusPorcelainV2(t *testing.T) {
	out := `# branch.oid abcdef1234567890
# branch.head feature
# branch.upstream origin/feature
# branch.ab +2 -1
1 M. N... 100644 100644 100644 aaaaaaa bbbbbbb file.go
1 .M N... 100644 100644 100644 aaaaaaa bbbbbbb README.md
? scratch.txt
u UU N... 100644 100644 100644 100644 aaaaaaa bbbbbbb ccccccc ddddddd conflict.txt
`
	var state State
	parseStatus(out, &state)

	if state.Branch != "feature" || state.Upstream != "origin/feature" {
		t.Fatalf("branch parse failed: %#v", state)
	}
	if state.Ahead != 2 || state.Behind != 1 {
		t.Fatalf("ahead/behind parse failed: +%d -%d", state.Ahead, state.Behind)
	}
	if state.Counts.Staged != 1 || state.Counts.Modified != 1 || state.Counts.Untracked != 1 || state.Counts.Conflicted != 1 {
		t.Fatalf("counts mismatch: %#v", state.Counts)
	}
	if len(state.Files) != 4 {
		t.Fatalf("files mismatch: %d", len(state.Files))
	}
}

func TestParseStatusPorcelainV2KeepsFullPaths(t *testing.T) {
	out := strings.Join([]string{
		"# branch.oid abcdef1234567890",
		"# branch.head feature/with space",
		"1 .M N... 100644 100644 100644 aaaaaaa bbbbbbb file with spaces.txt",
		"2 R. N... 100644 100644 100644 aaaaaaa bbbbbbb R100 renamed file.txt",
		"file with spaces.txt",
		"? scratch file.txt",
		"",
	}, "\x00")
	var state State
	parseStatus(out, &state)

	if state.Branch != "feature/with space" {
		t.Fatalf("branch with space parse failed: %q", state.Branch)
	}
	if len(state.Files) != 3 {
		t.Fatalf("files mismatch: %#v", state.Files)
	}
	if state.Files[0].Path != "file with spaces.txt" {
		t.Fatalf("path with spaces was not preserved: %#v", state.Files[0])
	}
	if state.Files[1].Path != "file with spaces.txt -> renamed file.txt" {
		t.Fatalf("rename direction/path mismatch: %#v", state.Files[1])
	}
	if state.Files[2].Path != "scratch file.txt" {
		t.Fatalf("untracked path with spaces was not preserved: %#v", state.Files[2])
	}
}

func TestParseStatusPorcelainV2UnquotesNonZPaths(t *testing.T) {
	out := "# branch.oid (initial)\n" +
		"# branch.head main\n" +
		"1 .M N... 100644 100644 100644 aaaaaaa bbbbbbb \"quote\\npath.txt\"\n" +
		"2 R. N... 100644 100644 100644 aaaaaaa bbbbbbb R100 renamed.txt\t\"old\\tname.txt\"\n"
	var state State
	parseStatus(out, &state)

	if state.Head != "" {
		t.Fatalf("initial oid should render as no commits, got %q", state.Head)
	}
	if len(state.Files) != 2 {
		t.Fatalf("files mismatch: %#v", state.Files)
	}
	if state.Files[0].Path != "quote\npath.txt" {
		t.Fatalf("quoted path was not decoded: %#v", state.Files[0])
	}
	if state.Files[1].Path != "old\tname.txt -> renamed.txt" {
		t.Fatalf("quoted rename path was not decoded: %#v", state.Files[1])
	}
}

func TestParseRefsSortsCurrentFirst(t *testing.T) {
	refs := parseRefs("refs/remotes/origin/main\torigin/main\t1111111\t2 days ago\t\nrefs/heads/main\tmain\t2222222\t1 day ago\torigin/main\n", "main")
	if len(refs) != 2 {
		t.Fatalf("refs mismatch: %d", len(refs))
	}
	if refs[0].Name != "main" || !refs[0].Current {
		t.Fatalf("current ref should be first: %#v", refs)
	}
}

func TestParseRefsKeepsSlashLocalBranchesLocal(t *testing.T) {
	refs := parseRefs("refs/heads/feature/demo\tfeature/demo\t2222222\t1 day ago\torigin/feature/demo\nrefs/remotes/origin/main\torigin/main\t1111111\t2 days ago\t\n", "feature/demo")
	if len(refs) != 2 {
		t.Fatalf("refs mismatch: %#v", refs)
	}
	if refs[0].Name != "feature/demo" || refs[0].Remote || !refs[0].Current {
		t.Fatalf("slash local branch should be current local ref: %#v", refs[0])
	}
	if refs[1].Name != "origin/main" || !refs[1].Remote || refs[1].Current {
		t.Fatalf("remote ref parse failed: %#v", refs[1])
	}
}

func TestParseRefsAllowsPipeInRefNames(t *testing.T) {
	refs := parseRefs("refs/heads/feature|demo\tfeature|demo\t2222222\t1 day ago\t\n", "feature|demo")
	if len(refs) != 1 {
		t.Fatalf("refs mismatch: %#v", refs)
	}
	if refs[0].Name != "feature|demo" || refs[0].Remote || !refs[0].Current {
		t.Fatalf("pipe branch should parse as current local ref: %#v", refs[0])
	}
}

func TestParseRefsKeepsLocalBranchNamedOrigin(t *testing.T) {
	refs := parseRefs("refs/remotes/origin/HEAD\torigin\t1111111\t2 days ago\t\nrefs/heads/origin\torigin\t2222222\t1 day ago\t\n", "origin")
	if len(refs) != 1 {
		t.Fatalf("refs mismatch: %#v", refs)
	}
	if refs[0].Name != "origin" || refs[0].Remote || !refs[0].Current {
		t.Fatalf("local branch named origin should be kept: %#v", refs[0])
	}
}

func TestParseTagsPeelsAnnotatedTags(t *testing.T) {
	tags := parseTags("v1.0.0\t9999999\t1111111\ttag\t2 days ago\trelease v1\nv0.9.0\t2222222\t\tcommit\t3 days ago\tinitial\n")
	if len(tags) != 2 {
		t.Fatalf("tags mismatch: %#v", tags)
	}
	if tags[0].Name != "v1.0.0" || tags[0].Hash != "1111111" || !tags[0].Annotated || tags[0].Subject != "release v1" {
		t.Fatalf("annotated tag parse failed: %#v", tags[0])
	}
	if tags[1].Name != "v0.9.0" || tags[1].Hash != "2222222" || tags[1].Annotated || tags[1].Subject != "initial" {
		t.Fatalf("lightweight tag parse failed: %#v", tags[1])
	}
}

func TestCollectIncludesTags(t *testing.T) {
	root := initTestRepo(t)
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "file.txt")
	runGit(t, root, "commit", "-qm", "initial")
	runGit(t, root, "tag", "v0.1.0")
	runGit(t, root, "tag", "-a", "v1.0.0", "-m", "release v1")

	state, err := Collect(context.Background(), root, Options{LogLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Tag{}
	for _, tag := range state.Tags {
		byName[tag.Name] = tag
	}
	if len(byName) != 2 {
		t.Fatalf("tags mismatch: %#v", state.Tags)
	}
	if tag := byName["v0.1.0"]; tag.Name == "" || tag.Annotated || tag.Hash != state.Head {
		t.Fatalf("lightweight tag mismatch: %#v, head %q", tag, state.Head)
	}
	if tag := byName["v1.0.0"]; tag.Name == "" || !tag.Annotated || tag.Hash != state.Head || tag.Subject != "release v1" {
		t.Fatalf("annotated tag mismatch: %#v, head %q", tag, state.Head)
	}
}

func TestDetectOperationMerge(t *testing.T) {
	root := initTestRepo(t)
	if err := os.WriteFile(filepath.Join(root, ".git", "MERGE_HEAD"), []byte("abc\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	op, err := detectOperation(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if !op.InProgress || op.Kind != "merge" {
		t.Fatalf("operation mismatch: %#v", op)
	}
	if op.ContinueCommand != "git merge --continue" || op.AbortCommand != "git merge --abort" {
		t.Fatalf("commands mismatch: %#v", op)
	}
}

func TestDetectOperationRebase(t *testing.T) {
	root := initTestRepo(t)
	if err := os.Mkdir(filepath.Join(root, ".git", "rebase-merge"), 0o755); err != nil {
		t.Fatal(err)
	}

	op, err := detectOperation(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if !op.InProgress || op.Kind != "rebase" {
		t.Fatalf("operation mismatch: %#v", op)
	}
	if op.ContinueCommand != "git rebase --continue" || op.AbortCommand != "git rebase --abort" || op.SkipCommand != "git rebase --skip" {
		t.Fatalf("commands mismatch: %#v", op)
	}
}

func TestCollectGraphExcludesStashInternals(t *testing.T) {
	root := initRepoWithStash(t)

	state, err := Collect(context.Background(), root, Options{LogLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	graph := strings.Join(state.Graph, "\n")
	if strings.Contains(graph, "refs/stash") || strings.Contains(graph, "index on") || strings.Contains(graph, "WIP on") {
		t.Fatalf("graph should hide stash internals:\n%s", graph)
	}
	if len(state.Stashes) == 0 {
		t.Fatal("stash list should still expose stash entries")
	}
}

func TestCollectGraphAllIncludesStashInternals(t *testing.T) {
	root := initRepoWithStash(t)

	state, err := Collect(context.Background(), root, Options{LogLimit: 20, GraphAll: true})
	if err != nil {
		t.Fatal(err)
	}
	graph := strings.Join(state.Graph, "\n")
	if !strings.Contains(graph, "refs/stash") && !strings.Contains(graph, "index on") && !strings.Contains(graph, "WIP on") {
		t.Fatalf("graph --all should expose stash internals:\n%s", graph)
	}
}

func TestCollectDiffIncludesStagedAndWorktreeDiffs(t *testing.T) {
	root := initTestRepo(t)
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "file.txt")
	runGit(t, root, "commit", "-qm", "initial")
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "file.txt")
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("fresh\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	state, err := Collect(context.Background(), root, Options{LogLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	diff := strings.Join(state.Diff, "\n")
	for _, want := range []string{"staged diff", "worktree diff", "-one", "+two", "-two", "+three"} {
		if !strings.Contains(diff, want) {
			t.Fatalf("diff missing %q:\n%s", want, diff)
		}
	}
	headDiff := strings.Join(state.HeadDiff, "\n")
	for _, want := range []string{"-one", "+three", "new file mode", "+++ b/new.txt", "+fresh"} {
		if !strings.Contains(headDiff, want) {
			t.Fatalf("head diff missing %q:\n%s", want, headDiff)
		}
	}
}

func TestCollectHeadDiffIncludesUntrackedOnlyFiles(t *testing.T) {
	root := initTestRepo(t)
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	if err := os.WriteFile(filepath.Join(root, "tracked.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "tracked.txt")
	runGit(t, root, "commit", "-m", "initial")
	if err := os.WriteFile(filepath.Join(root, "untracked.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	state, err := Collect(context.Background(), root, Options{LogLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	headDiff := strings.Join(state.HeadDiff, "\n")
	for _, want := range []string{"diff --git a/untracked.txt b/untracked.txt", "new file mode", "+++ b/untracked.txt", "+new"} {
		if !strings.Contains(headDiff, want) {
			t.Fatalf("head diff missing untracked %q:\n%s", want, headDiff)
		}
	}
}

func TestCollectWorktreeDiffIncludesUntrackedFiles(t *testing.T) {
	root := initTestRepo(t)
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	if err := os.WriteFile(filepath.Join(root, "tracked.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "tracked.txt")
	runGit(t, root, "commit", "-m", "initial")
	if err := os.WriteFile(filepath.Join(root, "tracked.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "untracked.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	state, err := Collect(context.Background(), root, Options{LogLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	worktreeDiff := strings.Join(state.WorktreeDiff, "\n")
	for _, want := range []string{"+changed", "diff --git a/untracked.txt b/untracked.txt", "new file mode", "+++ b/untracked.txt", "+new"} {
		if !strings.Contains(worktreeDiff, want) {
			t.Fatalf("worktree diff missing %q:\n%s", want, worktreeDiff)
		}
	}
}

func TestCollectHeadDiffOmitsUntrackedBinaryContents(t *testing.T) {
	root := initTestRepo(t)
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	if err := os.WriteFile(filepath.Join(root, "tracked.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "tracked.txt")
	runGit(t, root, "commit", "-m", "initial")
	if err := os.WriteFile(filepath.Join(root, "image.bin"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}

	state, err := Collect(context.Background(), root, Options{LogLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	headDiff := strings.Join(state.HeadDiff, "\n")
	if !strings.Contains(headDiff, "# binary file omitted: image.bin") {
		t.Fatalf("head diff should note the omitted binary file:\n%s", headDiff)
	}
	for _, unwanted := range []string{"Binary files", "GIT binary patch", "literal ", "diff --git a/image.bin"} {
		if strings.Contains(headDiff, unwanted) {
			t.Fatalf("head diff should omit binary section %q:\n%s", unwanted, headDiff)
		}
	}
}

func TestCollectOmitsTrackedBinaryFilesFromEveryDiff(t *testing.T) {
	root := initTestRepo(t)
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	if err := os.WriteFile(filepath.Join(root, "text.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "image.bin"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "text.txt", "image.bin")
	runGit(t, root, "commit", "-qm", "initial")
	if err := os.WriteFile(filepath.Join(root, "image.bin"), []byte{0x00, 0x03, 0x04, 0xfe}, 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "image.bin")
	if err := os.WriteFile(filepath.Join(root, "text.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	state, err := Collect(context.Background(), root, Options{LogLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	for name, diff := range map[string][]string{
		"staged":   state.StagedDiff,
		"worktree": state.WorktreeDiff,
		"head":     state.HeadDiff,
	} {
		text := strings.Join(diff, "\n")
		if strings.Contains(text, "Binary files") || strings.Contains(text, "diff --git a/image.bin") {
			t.Fatalf("%s diff still carries the binary section:\n%s", name, text)
		}
	}
	staged := strings.Join(state.StagedDiff, "\n")
	if !strings.Contains(staged, "# binary file omitted: image.bin") {
		t.Fatalf("staged diff should note the omitted binary file:\n%s", staged)
	}
	worktree := strings.Join(state.WorktreeDiff, "\n")
	if strings.Contains(worktree, "# binary file omitted") {
		t.Fatalf("worktree diff has no binary change to note:\n%s", worktree)
	}
	if !strings.Contains(worktree, "+two") {
		t.Fatalf("worktree diff lost its text change:\n%s", worktree)
	}
}

func TestCollectKeepsHunklessTextSections(t *testing.T) {
	root := initTestRepo(t)
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	if err := os.WriteFile(filepath.Join(root, "mode.sh"), []byte("echo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "old.txt"), []byte("stable\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "mode.sh", "old.txt")
	runGit(t, root, "commit", "-qm", "initial")
	if err := os.Chmod(filepath.Join(root, "mode.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "mv", "old.txt", "new.txt")
	if err := os.WriteFile(filepath.Join(root, "empty.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "-A")

	state, err := Collect(context.Background(), root, Options{LogLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	staged := strings.Join(state.StagedDiff, "\n")
	// None of these carry a hunk, so they must not be mistaken for binary.
	for _, want := range []string{"new mode 100755", "rename to new.txt", "diff --git a/empty.txt b/empty.txt"} {
		if !strings.Contains(staged, want) {
			t.Fatalf("staged diff dropped hunkless section %q:\n%s", want, staged)
		}
	}
	if strings.Contains(staged, "# binary file omitted") {
		t.Fatalf("staged diff has no binary change to note:\n%s", staged)
	}
}

func TestCollectDiffsApplyCleanly(t *testing.T) {
	root := initTestRepo(t)
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	// Config a user might plausibly have set, each of which reshapes diff
	// output into something git apply would reject.
	runGit(t, root, "config", "color.ui", "always")
	runGit(t, root, "config", "diff.mnemonicPrefix", "true")
	runGit(t, root, "config", "diff.noprefix", "true")
	runGit(t, root, "config", "core.autocrlf", "true")
	if err := os.WriteFile(filepath.Join(root, "text.txt"), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "image.bin"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "-qm", "initial")
	if err := os.WriteFile(filepath.Join(root, "text.txt"), []byte("one\nTWO\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "image.bin"), []byte{0x00, 0x03, 0x04, 0xfe}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "added.txt"), []byte("fresh\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	state, err := Collect(context.Background(), root, Options{LogLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	patch := strings.Join(state.HeadDiff, "\n") + "\n"
	if strings.Contains(patch, "\x1b[") {
		t.Fatalf("patch carries ANSI color escapes:\n%q", patch)
	}
	if strings.Contains(patch, "warning:") {
		t.Fatalf("patch carries a git warning from stderr:\n%s", patch)
	}
	if !strings.Contains(patch, "--- a/text.txt") || !strings.Contains(patch, "+++ b/text.txt") {
		t.Fatalf("patch does not use a/ and b/ prefixes:\n%s", patch)
	}

	// Apply into a clone of the base commit; the untracked file must not
	// already exist there or git apply would reject it as a duplicate.
	target := initTestRepo(t)
	runGit(t, target, "config", "user.email", "a@example.com")
	runGit(t, target, "config", "user.name", "a")
	runGit(t, target, "fetch", "-q", root, "HEAD")
	runGit(t, target, "checkout", "-q", "FETCH_HEAD")

	patchFile := filepath.Join(t.TempDir(), "gst.patch")
	if err := os.WriteFile(patchFile, []byte(patch), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "apply", "--check", patchFile)
	cmd.Dir = target
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git apply --check rejected the yanked diff: %v\n%s\n--- patch ---\n%s", err, out, patch)
	}
}

func TestStripBinaryDiffsKeepsTextSections(t *testing.T) {
	raw := strings.Join([]string{
		"diff --git a/image.png b/image.png",
		"index 20f982d..df1cf1d 100644",
		"Binary files a/image.png and b/image.png differ",
		"diff --git a/text.txt b/text.txt",
		"index b77b4eb..7061c57 100644",
		"--- a/text.txt",
		"+++ b/text.txt",
		"@@ -1,2 +1,2 @@",
		" x",
		"-y",
		"+Y",
		"diff --git a/added.bin b/added.bin",
		"new file mode 100644",
		"index 0000000..1939cfc",
		"Binary files /dev/null and b/added.bin differ",
		"diff --git a/gone.bin b/gone.bin",
		"deleted file mode 100644",
		"index 1939cfc..0000000",
		"Binary files a/gone.bin and /dev/null differ",
		"",
	}, "\n")

	text, dropped := stripUnappliableSections(raw)

	want := []string{"image.png", "added.bin", "gone.bin"}
	if len(dropped.binary) != len(want) {
		t.Fatalf("binary paths mismatch: %#v", dropped.binary)
	}
	for i, path := range want {
		if dropped.binary[i] != path {
			t.Fatalf("binary path %d: got %q want %q", i, dropped.binary[i], path)
		}
	}
	if strings.Contains(text, "Binary files") {
		t.Fatalf("binary sections survived:\n%s", text)
	}
	if !strings.Contains(text, "+Y") || !strings.Contains(text, "diff --git a/text.txt b/text.txt") {
		t.Fatalf("text section was dropped:\n%s", text)
	}
}

func TestStripUnappliableSectionsDropsSubmodulePointers(t *testing.T) {
	raw := strings.Join([]string{
		"diff --git a/changed b/changed",
		"index b4d3c5f..cecbc06 160000",
		"--- a/changed",
		"+++ b/changed",
		"@@ -1 +1 @@",
		"-Subproject commit b4d3c5f9f0a7e423be03d7aed5c22a493ab14e49",
		"+Subproject commit cecbc06b7b45deb1763d03121916404c27ec2f53",
		"diff --git a/added b/added",
		"new file mode 160000",
		"index 0000000..ebebe33",
		"--- /dev/null",
		"+++ b/added",
		"@@ -0,0 +1 @@",
		"+Subproject commit ebebe337847a719153d8149f315a67845d221f21",
		"diff --git a/gone b/gone",
		"deleted file mode 160000",
		"index ebebe33..0000000",
		"--- a/gone",
		"+++ /dev/null",
		"@@ -1 +0,0 @@",
		"-Subproject commit ebebe337847a719153d8149f315a67845d221f21",
		// A plain text file may quote a gitlink hunk verbatim, so the hunk body
		// alone must never be taken as proof of a submodule.
		"diff --git a/docs.md b/docs.md",
		"index b77b4eb..7061c57 100644",
		"--- a/docs.md",
		"+++ b/docs.md",
		"@@ -1,2 +1,2 @@",
		" A submodule hunk reads like this:",
		"-Subproject commit 1111111111111111111111111111111111111111",
		"+Subproject commit 2222222222222222222222222222222222222222",
		"",
	}, "\n")

	text, dropped := stripUnappliableSections(raw)

	want := []string{"changed", "added", "gone"}
	if len(dropped.submodule) != len(want) {
		t.Fatalf("submodule paths mismatch: %#v", dropped.submodule)
	}
	for i, path := range want {
		if dropped.submodule[i] != path {
			t.Fatalf("submodule path %d: got %q want %q", i, dropped.submodule[i], path)
		}
	}
	if strings.Contains(text, "160000") {
		t.Fatalf("submodule sections survived:\n%s", text)
	}
	if !strings.Contains(text, "diff --git a/docs.md b/docs.md") || !strings.Contains(text, "+Subproject commit 2222222") {
		t.Fatalf("text section quoting a gitlink hunk was dropped:\n%s", text)
	}
}

// TestCollectDiffsWithSubmoduleApplyCleanly covers the whole path from a real
// submodule to the clipboard: the pointer section must be gone, the note must
// name it, and the surviving text change must still apply where the submodule
// was never checked out.
func TestCollectDiffsWithSubmoduleApplyCleanly(t *testing.T) {
	lib := initTestRepo(t)
	runGit(t, lib, "config", "user.email", "a@example.com")
	runGit(t, lib, "config", "user.name", "a")
	if err := os.WriteFile(filepath.Join(lib, "lib.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, lib, "add", "-A")
	runGit(t, lib, "commit", "-qm", "v1")
	if err := os.WriteFile(filepath.Join(lib, "lib.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, lib, "add", "-A")
	runGit(t, lib, "commit", "-qm", "v2")

	root := initTestRepo(t)
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "-A")
	runGit(t, root, "commit", "-qm", "initial")
	// Local paths need the protocol allowance git 2.38.1 added for CVE-2022-39253.
	runGit(t, root, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, "lib")
	runGit(t, root, "commit", "-qm", "add submodule")

	// Move the pointer back a commit and leave uncommitted work inside the
	// submodule, which is what makes git append the invalid "-dirty" suffix.
	runGit(t, filepath.Join(root, "lib"), "checkout", "-q", "HEAD~1")
	if err := os.WriteFile(filepath.Join(root, "lib", "lib.txt"), []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("hello\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	state, err := Collect(context.Background(), root, Options{LogLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	for name, diff := range map[string][]string{"worktree": state.WorktreeDiff, "head": state.HeadDiff} {
		patch := strings.Join(diff, "\n") + "\n"
		if strings.Contains(patch, "Subproject commit") || strings.Contains(patch, "160000") {
			t.Fatalf("%s diff still carries the submodule pointer:\n%s", name, patch)
		}
		if strings.Contains(patch, "-dirty") {
			t.Fatalf("%s diff carries a -dirty pseudo commit:\n%s", name, patch)
		}
		if !strings.Contains(patch, "# submodule change omitted: lib") {
			t.Fatalf("%s diff does not note the dropped submodule:\n%s", name, patch)
		}
		if !strings.Contains(patch, "+world") {
			t.Fatalf("%s diff lost the text change:\n%s", name, patch)
		}
	}

	// Apply where the submodule path does not exist at all. git apply is
	// all-or-nothing, so an surviving gitlink section would take the README
	// change down with it.
	target := initTestRepo(t)
	runGit(t, target, "config", "user.email", "a@example.com")
	runGit(t, target, "config", "user.name", "a")
	if err := os.WriteFile(filepath.Join(target, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, target, "add", "-A")
	runGit(t, target, "commit", "-qm", "initial")

	patchFile := filepath.Join(t.TempDir(), "gst.patch")
	if err := os.WriteFile(patchFile, []byte(strings.Join(state.HeadDiff, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "apply", "--check", patchFile)
	cmd.Dir = target
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git apply --check rejected the yanked diff: %v\n%s", err, out)
	}
}

func TestCollectHeadDiffIncludesInitialStagedAndUntrackedFiles(t *testing.T) {
	root := initTestRepo(t)
	if err := os.WriteFile(filepath.Join(root, "staged.txt"), []byte("staged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "staged.txt")
	if err := os.WriteFile(filepath.Join(root, "untracked.txt"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	state, err := Collect(context.Background(), root, Options{LogLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	headDiff := strings.Join(state.HeadDiff, "\n")
	for _, want := range []string{"diff --git a/staged.txt b/staged.txt", "+++ b/staged.txt", "+staged", "diff --git a/untracked.txt b/untracked.txt", "+++ b/untracked.txt", "+untracked"} {
		if !strings.Contains(headDiff, want) {
			t.Fatalf("initial head diff missing %q:\n%s", want, headDiff)
		}
	}
}

func TestCollectEmptyRepoDoesNotWarnAboutMissingHead(t *testing.T) {
	root := initTestRepo(t)

	state, err := Collect(context.Background(), root, Options{LogLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Graph) != 0 {
		t.Fatalf("empty repo should not have graph lines: %#v", state.Graph)
	}
	if len(state.Warnings) != 0 {
		t.Fatalf("empty repo should not warn: %#v", state.Warnings)
	}
}

// TestCollectEmptyRepoWithLocalizedGit pins the empty-repo path to git's exit
// code rather than to its wording. git translates "Needed a single revision",
// so on a machine whose git ships the matching message catalog a repository
// without commits must still collect cleanly instead of failing and leaving
// every diff empty. A shim standing in for a localized git keeps the test
// deterministic on hosts that have no translations installed.
func TestCollectEmptyRepoWithLocalizedGit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the git shim needs a POSIX shell")
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skipf("git not found: %v", err)
	}
	root := initTestRepo(t)
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	shimDir := t.TempDir()
	script := "#!/bin/sh\n" +
		"err=$(mktemp)\n" +
		"'" + realGit + "' \"$@\" 2>\"$err\"\n" +
		"status=$?\n" +
		"sed -e 's/Needed a single revision/Behovde ensam revision/' -e 's/^fatal:/odesdigert:/' \"$err\" >&2\n" +
		"rm -f \"$err\"\n" +
		"exit $status\n"
	if err := os.WriteFile(filepath.Join(shimDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	state, err := Collect(context.Background(), root, Options{LogLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Warnings) != 0 {
		t.Fatalf("localized git should not warn on an empty repo: %#v", state.Warnings)
	}
	if len(state.Graph) != 0 {
		t.Fatalf("empty repo should not have graph lines: %#v", state.Graph)
	}
	for name, diff := range map[string][]string{"worktree": state.WorktreeDiff, "head": state.HeadDiff} {
		if !strings.Contains(strings.Join(diff, "\n"), "+hello") {
			t.Fatalf("%s diff lost the untracked file: %#v", name, diff)
		}
	}
}

func TestCollectHandlesPathsWithSpacesAndRenames(t *testing.T) {
	root := initTestRepo(t)
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	if err := os.WriteFile(filepath.Join(root, "file with spaces.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "file with spaces.txt")
	runGit(t, root, "commit", "-qm", "initial")
	runGit(t, root, "mv", "file with spaces.txt", "renamed file.txt")

	state, err := Collect(context.Background(), root, Options{LogLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Files) != 1 {
		t.Fatalf("files mismatch: %#v", state.Files)
	}
	if state.Files[0].Path != "file with spaces.txt -> renamed file.txt" {
		t.Fatalf("rename path mismatch: %#v", state.Files[0])
	}
}

func initRepoWithStash(t *testing.T) string {
	t.Helper()
	root := initTestRepo(t)
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "file.txt")
	runGit(t, root, "commit", "-qm", "initial")
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "file.txt")
	if err := os.WriteFile(filepath.Join(root, "file.txt"), []byte("three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "stash", "push", "-q", "-m", "hide changes")
	return root
}

func initTestRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	return root
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func TestInspectHistoryAndCompare(t *testing.T) {
	root := initTestRepo(t)
	ctx := context.Background()
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	runGit(t, root, "symbolic-ref", "HEAD", "refs/heads/main")
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(name, body string) {
		t.Helper()
		write(name, body)
		runGit(t, root, "add", "--", name)
		runGit(t, root, "commit", "-qm", "change "+name)
	}
	collect := func() State {
		t.Helper()
		s, err := Collect(ctx, root, Options{})
		if err != nil || len(s.Warnings) != 0 {
			t.Fatalf("collect: %v %v", err, s.Warnings)
		}
		return s
	}
	inspect := func(r DiffRequest) string {
		t.Helper()
		lines, err := ReadDiff(ctx, root, r)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(lines, "\n")
	}
	commit("root", "root content\n")
	runGit(t, root, "branch", "topic")
	commit("upstream", "only on main\n")
	runGit(t, root, "checkout", "-q", "topic")
	commit("topic", "new text\n")
	write("topic", "dirty\n")
	write("unknown", "not committed\n")
	s := collect()
	if len(s.Recent) != 3 || len(s.Commits) != 3 {
		t.Fatalf("history: %#v %#v", s.Recent, s.Commits)
	}
	recent := map[string]Commit{}
	for _, c := range s.Recent {
		recent[c.Subject] = c
		if !strings.Contains(s.RecentGraph[c.Row], c.Prefix+c.Short+" "+c.Subject) {
			t.Fatalf("mapping %v %v", c, s.RecentGraph)
		}
	}
	topic, first := recent["change topic"], recent["change root"]
	if topic.Author == "" || topic.Age == "" {
		t.Fatalf("author and age: %#v", topic)
	}
	if want := []FileStat{{"topic", Stat{Added: 1, Known: true}}}; !slices.Equal(s.HeadFiles, want) {
		t.Fatalf("head files = %v, want %v", s.HeadFiles, want)
	}
	if !topic.Head || topic.Refs != "HEAD -> topic" || recent["change upstream"].Refs != "main" {
		t.Fatalf("decoration: %#v", s.Recent)
	}
	for _, c := range s.Commits {
		if !strings.Contains(s.Graph[c.Row], c.Short+" "+c.Subject) {
			t.Fatalf("mapping %v %v", c, s.Graph)
		}
	}
	c := s.Comparison
	if c.Problem != "" || c.Files != 1 || c.Commits != 1 || c.Added != 1 || c.Deleted != 0 || c.MergeBase != first.OID {
		t.Fatalf("comparison: %+v", c)
	}
	if want := []FileStat{{"topic", Stat{Added: 1, Known: true}}}; !slices.Equal(c.Stats, want) || s.Outgoing != nil {
		t.Fatalf("comparison files = %v, outgoing = %v", c.Stats, s.Outgoing)
	}
	got := inspect(DiffRequest{From: c.MergeBase, OID: c.Head})
	if !strings.Contains(got, "+new text") || strings.Contains(got, "upstream") || strings.Contains(got, "dirty") || strings.Contains(got, "unknown") {
		t.Fatal(got)
	}
	if got != inspect(DiffRequest{OID: topic.OID}) {
		t.Fatal("single commit mismatched comparison")
	}
	if got := inspect(DiffRequest{OID: first.OID}); !strings.Contains(got, "+root content") {
		t.Fatal(got)
	}
	runGit(t, root, "add", "topic")
	runGit(t, root, "commit", "-qm", "edit topic")
	runGit(t, root, "merge", "--no-ff", "-qm", "merge main", "main")
	merged := collect()
	if len(merged.HeadFiles) != 1 || merged.HeadFiles[0].Name != "upstream" {
		t.Fatalf("files merged into the first parent: %v", merged.HeadFiles)
	}
	merge := merged.Recent[0]
	if got := inspect(DiffRequest{OID: merge.OID}); !strings.Contains(got, "+only on main") || strings.Contains(got, "dirty") {
		t.Fatalf("first parent: %s", got)
	}
	runGit(t, root, "update-ref", "refs/remotes/origin/main", "main")
	runGit(t, root, "branch", "-D", "main")
	if c := collect().Comparison; c.Base != "origin/main" || c.Problem != "" {
		t.Fatalf("fallback: %+v", c)
	}
	runGit(t, root, "update-ref", "-d", "refs/remotes/origin/main")
	if c := collect().Comparison; c.Problem == "" {
		t.Fatalf("no main: %+v", c)
	}
}

func TestRecentHistoryMarksDistanceToUpstream(t *testing.T) {
	root := initTestRepo(t)
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	commit := func(subject string) { runGit(t, root, "commit", "-q", "--allow-empty", "-m", subject) }
	collect := func() State {
		t.Helper()
		s, err := Collect(context.Background(), root, Options{})
		if err != nil || len(s.Warnings) != 0 {
			t.Fatalf("collect: %v %v", err, s.Warnings)
		}
		return s
	}
	commit("shared")
	runGit(t, root, "branch", "shared-base")
	runGit(t, root, "checkout", "-q", "-b", "unrelated")
	commit("someone else")
	runGit(t, root, "checkout", "-q", "-b", "server", "shared-base")
	commit("to pull")
	runGit(t, root, "checkout", "-q", "-b", "topic", "shared-base")
	commit("to push")
	runGit(t, root, "branch", "-q", "--set-upstream-to=server")

	s := collect()
	if s.Ahead != 1 || s.Behind != 1 || s.UpstreamGone {
		t.Fatalf("distance: %+v", s)
	}
	marks := map[string][3]bool{}
	for _, c := range s.Recent {
		marks[c.Subject] = [3]bool{c.Head, c.Unpushed, c.Unpulled}
	}
	want := map[string][3]bool{"to push": {true, true, false}, "to pull": {false, false, true}, "shared": {}}
	if !maps.Equal(marks, want) {
		t.Fatalf("marks = %v, want %v", marks, want)
	}
	branch := func(s State, name string) Ref {
		i := slices.IndexFunc(s.Refs, func(r Ref) bool { return r.Name == name })
		if i < 0 {
			t.Fatalf("no branch %s in %v", name, s.Refs)
		}
		return s.Refs[i]
	}
	if r := branch(s, "topic"); r.Ahead != 1 || r.Behind != 1 || r.Gone || r.Updated == 0 {
		t.Fatalf("branch distance: %+v", r)
	}
	if r := branch(s, "unrelated"); r.Upstream != "" || r.Ahead != 0 || r.Gone {
		t.Fatalf("branch without upstream: %+v", r)
	}
	if len(s.Commits) != 4 {
		t.Fatalf("the full graph should keep unrelated branches: %v", s.Graph)
	}

	runGit(t, root, "branch", "-q", "-D", "server")
	s = collect()
	if !s.UpstreamGone || s.Upstream != "server" || len(s.Recent) != 2 || s.Recent[0].Unpushed {
		t.Fatalf("missing upstream: %+v", s)
	}
	if !branch(s, "topic").Gone {
		t.Fatalf("branch should lose its upstream: %+v", s.Refs)
	}
}

func TestComparisonBase(t *testing.T) {
	local := func(names ...string) (refs []Ref) {
		for _, name := range names {
			refs = append(refs, Ref{Name: name, Remote: strings.HasPrefix(name, "origin/")})
		}
		return refs
	}
	for _, tt := range []struct {
		name  string
		state State
		base  string
		ref   string
	}{
		{"local main", State{Branch: "topic", Refs: local("main", "master", "origin/main")}, "main", "refs/heads/main"},
		{"fetched main", State{Branch: "topic", Refs: local("origin/main")}, "origin/main", "refs/remotes/origin/main"},
		{"master", State{Branch: "topic", Refs: local("master")}, "master", "refs/heads/master"},
		{"origin/HEAD wins", State{Branch: "topic", remoteDefault: "develop", Refs: local("main", "develop")}, "develop", "refs/heads/develop"},
		{"origin/HEAD without local", State{Branch: "topic", remoteDefault: "develop", Refs: local("main", "origin/develop")}, "origin/develop", "refs/remotes/origin/develop"},
		{"main is not the default", State{Branch: "main", Upstream: "origin/main", remoteDefault: "develop", Refs: local("main", "develop", "origin/main")}, "develop", "refs/heads/develop"},
		{"default to upstream", State{Branch: "main", Upstream: "fork/main", Refs: local("main", "origin/main")}, "fork/main", "@{upstream}"},
		{"default without upstream", State{Branch: "main", Refs: local("main", "origin/main")}, "origin/main", "refs/remotes/origin/main"},
		{"default with lost upstream", State{Branch: "main", Upstream: "fork/main", UpstreamGone: true, Refs: local("main")}, "", ""},
		{"unknown default", State{Branch: "topic", Refs: local("topic", "trunk")}, "", ""},
	} {
		base, ref, err := comparisonBase(&tt.state)
		if base != tt.base || ref != tt.ref || (err != nil) != (tt.base == "") {
			t.Errorf("%s: got %q %q %v, want %q %q", tt.name, base, ref, err, tt.base, tt.ref)
		}
	}
}

func TestCompareFollowsRemoteDefaultBranch(t *testing.T) {
	origin := initTestRepo(t)
	runGit(t, origin, "config", "user.email", "a@example.com")
	runGit(t, origin, "config", "user.name", "a")
	runGit(t, origin, "symbolic-ref", "HEAD", "refs/heads/develop")
	runGit(t, origin, "commit", "-q", "--allow-empty", "-m", "first")
	runGit(t, origin, "branch", "main")

	root := filepath.Join(t.TempDir(), "clone")
	runGit(t, origin, "clone", "-q", origin, root)
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	commit := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(name+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		runGit(t, root, "add", name)
		runGit(t, root, "commit", "-qm", name)
	}
	compare := func() Comparison {
		t.Helper()
		s, err := Collect(context.Background(), root, Options{})
		if err != nil || len(s.Warnings) != 0 {
			t.Fatalf("collect: %v %v", err, s.Warnings)
		}
		if slices.ContainsFunc(s.Refs, func(r Ref) bool { return strings.Contains(r.Name, "HEAD") || r.Name == "origin" }) {
			t.Fatalf("origin/HEAD is not a branch: %v", s.Refs)
		}
		return s.Comparison
	}
	if c := compare(); c.Base != "origin/develop" || c.Commits != 0 || c.Problem != "" {
		t.Fatalf("in sync: %+v", c)
	}
	commit("unpushed")
	if c := compare(); c.Base != "origin/develop" || c.Commits != 1 || c.Files != 1 {
		t.Fatalf("on the default branch: %+v", c)
	}
	runGit(t, root, "checkout", "-q", "-b", "topic")
	commit("topic")
	if c := compare(); c.Base != "develop" || c.Commits != 1 || len(c.Stats) != 1 || c.Stats[0].Name != "topic" {
		t.Fatalf("on a topic branch: %+v", c)
	}
}

func TestOutgoingListsOnlyFilesToPush(t *testing.T) {
	root := initTestRepo(t)
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	commit := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(name+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		runGit(t, root, "add", name)
		runGit(t, root, "commit", "-qm", name)
	}
	outgoing := func() string {
		t.Helper()
		s, err := Collect(context.Background(), root, Options{})
		if err != nil || len(s.Warnings) != 0 {
			t.Fatalf("collect: %v %v", err, s.Warnings)
		}
		var names []string
		for _, f := range s.Outgoing {
			names = append(names, f.Name)
		}
		return strings.Join(names, " ")
	}
	commit("shared")
	runGit(t, root, "checkout", "-q", "-b", "server")
	runGit(t, root, "checkout", "-q", "-b", "topic")
	runGit(t, root, "branch", "-q", "--set-upstream-to=server")
	if got := outgoing(); got != "" {
		t.Fatalf("in sync: %q", got)
	}
	commit("b")
	commit("a")
	if got := outgoing(); got != "a b" {
		t.Fatalf("two commits: %q", got)
	}
	runGit(t, root, "checkout", "-q", "server")
	commit("theirs")
	runGit(t, root, "checkout", "-q", "topic")
	if err := os.WriteFile(filepath.Join(root, "dirty"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if got := outgoing(); got != "a b" {
		t.Fatalf("diverged: %q", got)
	}
	// The remembered result must not survive a new commit or a push.
	commit("c")
	if got := outgoing(); got != "a b c" {
		t.Fatalf("after a commit: %q", got)
	}
	runGit(t, root, "branch", "-f", "server", "topic~1")
	if got := outgoing(); got != "c" {
		t.Fatalf("after a partial push: %q", got)
	}

	runGit(t, root, "checkout", "-q", "--orphan", "elsewhere")
	runGit(t, root, "commit", "-qm", "unrelated history")
	runGit(t, root, "branch", "-q", "--set-upstream-to=server")
	if got := outgoing(); got != "" {
		t.Fatalf("unrelated history: %q", got)
	}
}

func TestStashesKeepTheirIndex(t *testing.T) {
	root := initRepoWithStash(t)
	s, err := Collect(context.Background(), root, Options{})
	if err != nil || len(s.Stashes) != 1 || s.Stashes[0].Name != "stash@{0}" || !strings.HasSuffix(s.Stashes[0].Age, "ago") {
		t.Fatalf("%v %+v", err, s.Stashes)
	}
}

func TestFileStatsAndLiteralDiff(t *testing.T) {
	root := initTestRepo(t)
	ctx := context.Background()
	runGit(t, root, "config", "user.email", "a@example.com")
	runGit(t, root, "config", "user.name", "a")
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("[ab]", "old\n")
	write("a", "also old\n")
	write("before", "renamed\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-qm", "initial")
	runGit(t, root, "mv", "before", "after -> file")
	write("[ab]", "staged\n")
	runGit(t, root, "add", ".")
	write("[ab]", "workspace\nsecond\n")
	write("a", "unrelated\n")
	write("new file", "fresh\n")
	s, err := Collect(ctx, root, Options{})
	if err != nil || len(s.Files) != 4 {
		t.Fatalf("%v %+v", err, s.Files)
	}
	for _, f := range s.Files {
		read := func(staged bool) string {
			t.Helper()
			lines, err := ReadDiff(ctx, root, f.Request(staged))
			if err != nil {
				t.Fatal(err)
			}
			return strings.Join(lines, "\n")
		}
		switch f.Name {
		case "[ab]":
			if f.Staged.Added != 1 || f.Worktree.Added != 2 || f.Worktree.Deleted != 1 {
				t.Fatalf("stats: %+v", f)
			}
			if out := read(false); !strings.Contains(out, "+workspace") || strings.Contains(out, "unrelated") {
				t.Fatal(out)
			}
			if out := read(true); !strings.Contains(out, "+staged") || strings.Contains(out, "workspace") {
				t.Fatal(out)
			}
		case "after -> file":
			if !f.Staged.Known || f.Original != "before" || !strings.Contains(read(true), "rename from before") {
				t.Fatalf("rename: %+v", f)
			}
		case "new file":
			if f.Worktree.Added != 1 || !strings.Contains(read(false), "+fresh") {
				t.Fatalf("new: %+v", f)
			}
		case "a":
		default:
			t.Fatalf("unexpected file: %+v", f)
		}
	}
}
