# gst

`gst` is a read-only Git status visualizer for people who want to understand the
shape of a repository before they run Git commands.

Use it where you would type `git status`. The overview shows what is staged,
what is not, how far you are from the upstream, and where you are in the graph.

Select a file or commit with `j` / `k`, and press `Enter` to inspect the diff.
Press `Esc` to return to the same row. To review everything the current branch
adds, press `c`.

```text
project  feature/login @ 10fcb01
[1:overview] 2:diff 3:graph 4:files 5:branches 6:stash 7:refs 8:remote
pull 1  <|>>  2 push  origin/feature/login    main +5 commits    stash 1    tag v0.1.0    branches 2
+- changes  6 files ----------------------------+  +- commit graph  ^ unpushed  v unpulled --------+
| STAGED 2                                      |  |   * 10fcb01 ^ (HEAD) fix(cmd): default login. |
| >  M .../api/router.go      +9 -0  ++++       |  |   | * f50520a v (origin/feature/login) remot. |
|    M .../api/server.go     +41 -16 ++++++---  |  |   | | * 848e232 (origin/main, main) chore: b. |
| NOT STAGED 3                                  |  |   * | | d1ace33 ^ feat(cmd): wire login flag  |
|    M cmd/main.go            +1 -0  ++         |  |   |/ /                                        |
|    M docs/usage.md          +0 -4  ---        |  |   * | f24a8fa feat(api): add login route ste. |
|    M .../api/server.go      +1 -0  ++         |  |   * | 40546e7 feat(api): add login route ste. |
| UNTRACKED 2                                   |  |   * | c1f9c6b feat(api): add login route ste. |
|    ? .../api/session.go    +60 -0  ++++++++++ |  |   |/                                          |
|    ? notes.txt              +1 -0  ++         |  |   * 940f009 (tag: v0.1.0) docs: revise usage. |
+-----------------------------------------------+  |   * 70efebf docs: revise usage part 4         |
+- to push  2 commits  1 file ------------------+  |   * 2f477f2 docs: revise usage part 3         |
|   cmd/main.go +2 -0  ++                       |  |   * 2361d40 docs: revise usage part 2         |
+-----------------------------------------------+  |   * 6db7beb docs: revise usage part 1         |
+- branches  2 ---------------------------------+  |   * 655914b initial import                    |
| * feature/login  ^2 v1        2 hours ago     |  +-----------------------------------------------+
|   main           no upstream  2 hours ago     |
+-----------------------------------------------+
+- stash  1 ------------------------------------+
| stash@{0}  2 hours ago  WIP on feature/login. |
+-----------------------------------------------+
```

[Demo of an earlier version](https://youtu.be/EMO3DaNkqT0) ·
[Earlier screenshot](https://github.com/user-attachments/assets/09fd03cf-2781-4d9f-b73d-f057e9e1ac90)

## Motivation

Git beginners often struggle because the current state is split across several
places:

- commits and branches form a graph
- local branches and remote tracking branches can point at different commits
- the index and working tree can each contain different file changes

`gst` puts those pieces into one terminal dashboard. It does not push, pull,
checkout, commit, merge, rebase, or mutate the repository.

## Install

```sh
go install github.com/lef237/gst/cmd/gst@latest
```

Or with Homebrew:

```sh
brew install lef237/tap/gst
```

For local development:

```sh
go run ./cmd/gst
```

To build a local binary:

```sh
go build -o tmp/gst ./cmd/gst
```

Release steps are documented in [docs/release.md](docs/release.md).

## Usage

```sh
gst
gst --mouse
gst --interval 1s
gst --once
gst --no-color
gst --log 500
```

`gst` opens an interactive dashboard and refreshes every two seconds by
default. Use `--once` for a single snapshot.

### Read the overview

- **Position**: `pull 1  <|>>  2 push` draws the commits to pull on the left and
  the commits to push on the right. The rest of the line shows the commits since
  the default branch, stashes, the latest tag and the number of local branches.
  A narrow terminal drops items from the right.
- **Changes**: files are grouped like `git status`. A file with staged and
  unstaged edits appears in both groups but counts as one file. When the list is
  too long, every group keeps its heading and its total.
- **Bars**: `+` and `-` show the size of each change. The scale is compressed so
  that small edits stay readable next to a lockfile.
- **Commit graph**: `^` marks commits to push and `v` marks commits to pull. The
  graph covers HEAD, its upstream and the default branch, and opens around HEAD.
- **Free rows**: when changes leave room, the overview adds the files a push would
  send, recent branches with their distance to the upstream, stashes, the last
  commit and tags. A branch without an upstream lists its files since the default
  branch.

At 100 columns or more, changes and the graph sit side by side. Below that they
are stacked, and changes get the larger share of the rows. At 100 columns and 12
rows or more, press `p` to show or hide a preview of the selected diff on the
right.

### Inspect changes

| Key | Action |
| --- | --- |
| `j` / `k`, down / up | Select a file or commit in Overview, Graph or Files. Scroll in other views. |
| `Enter` | Open the selected file or commit in a full-width diff. |
| `Esc` | Return to the previous view and selection. |
| `s` | Switch worktree / staged in Diff or when inspecting a file with both kinds of changes. |
| `n` / `p` | Move to the next / previous commit while viewing a commit diff. |
| `c` | Open or close the comparison with the default branch, or with the upstream on the default branch itself. |
| `y` | Copy the open detail, comparison or overview preview. |
| `d` / `u`, `f` / `b` | Move half a page or a full page. Home / End jump to the edges. |

In the overview, the `STAGED` and `NOT STAGED` rows of a file open the matching
side. In the Files tab, such a file has one row: `S` shows the staged line
counts and `W` shows the worktree counts, and opening it shows worktree edits
first. New files include untracked content. The full diff and clipboard retain
the patch headers hidden in the preview.

For a commit, the diff is relative to its first parent, including for merges.
The first commit shows all files it introduced. The overview graph covers HEAD,
its upstream and the default branch. The Graph tab also includes the other branches.

### Compare branches

`c` shows the committed changes the current branch adds:

| Current branch | Compared with | Equivalent command |
| --- | --- | --- |
| Any other branch | The default branch | `git diff main...HEAD` |
| The default branch | Its upstream, so you see what a push would send | `git diff origin/main...HEAD` |

Changes made only on the other side after the branches diverged are excluded, as
are staged and unstaged edits. The commit count covers commits reachable from
HEAD and absent from the other side.

The default branch is the one `origin/HEAD` points to, which `git clone` records.
Without it, `gst` looks for `main` and then `master`. The local branch is
preferred over the one on `origin`. The comparison uses the last fetched remote
state and never fetches. The view explains when there is nothing to compare with,
no shared history or no commit yet.

### Select and copy

Drag to select text using the terminal's normal selection. Press `v` to
pause updates while selecting. Press `v` again to resume.

Enable mouse clicks and wheel scrolling with `m` or start with `gst --mouse`.
When enabled, click a tab to switch views or a file or commit to inspect it.
Press `m` again to return the mouse to the terminal. Pausing temporarily
releases the mouse and restores the previous setting on resume.

The **Diff tab** (`2`) has three copy shortcuts. Their targets stay the same
when you toggle the displayed diff.

- `y` copies the worktree diff, including untracked files.
- `i` copies the staged diff.
- `a` copies the full diff from HEAD to the worktree, including untracked files.

Copying uses the system clipboard. `gst` never creates patch files.
Binary content and submodule pointer changes are omitted, with a note
at the end of the diff for each omitted path.

### Views and shortcuts

Use Tab or the left/right arrows to move between views. Press `?` for help,
`t` for native Git status, `r` to refresh, or `q` to quit.

| Key | View | Contents |
| --- | --- | --- |
| `1` | Overview | Distance to upstream and default branch, grouped changes, commit graph, stashes and tags |
| `2` | Diff | Worktree and staged patches |
| `3` | Graph | Local and remote history. Press `a` for the detailed `--all` graph |
| `4` | Files | All changed files, with conflicts first |
| `5` | Branches | Local branches and their upstream relationships |
| `6` | Stash | Temporary saved work |
| `7` | Refs | Branches and tags with their ages |
| `8` | Remote | Remote URLs, stash entries and collection warnings |

The overview highlights conflicts and operations in progress. Commands
displayed in this guidance are suggestions for you to run separately.

## Reading Git status

- `local ahead`: your branch contains commits missing from the upstream
- `local behind`: the upstream has commits missing from your branch
- `diverged`: both sides have unique commits
- `index`: the next commit you are building
- `worktree`: the files currently on disk

## Design Constraints

- read-only Git commands only
- no network synchronization
- no dependency on a GitHub API token
- works as a plain CLI snapshot and as a lightweight watch-mode TUI
