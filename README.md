# gst

`gst` is a read-only Git status visualizer for people who want to understand the
shape of a repository before they run Git commands.

Open `gst`, select a file or commit with `j` / `k`, and press `Enter` to
inspect the diff. Press `Esc` to return to the same row. To review the
current branch against `main`, press `c`.

```text
project  topic @ eb93aa7  no upstream
[1:overview] 2:diff 3:graph 4:files 5:branches 6:stash 7:refs 8:remote
main...HEAD  1 commit  1 file  +1 -1   stash 0  tags 0
Changes  2 files  1 staged  1 modified  1 new
> MM INDEX+WT entry.go                                          S +1 -1  W +1 -1
  ?? NEW      new file                                                     +1 -0
Recent commits
  eb93aa7  test topic
  599f4ad  initial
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
default. Use `--once` for a single snapshot. The overview keeps both changed
files and recent commits on screen, including in an 80-column terminal.
At 120 columns and 12 rows or more, the interactive overview also previews
the selected diff on the right. Press `p` to hide or show this preview.

### Inspect changes

| Key | Action |
| --- | --- |
| `j` / `k`, down / up | Select a file or commit in Overview, Graph or Files. Scroll in other views. |
| `Enter` | Open the selected file or commit in a full-width diff. |
| `Esc` | Return to the previous view and selection. |
| `s` | Switch worktree / staged in Diff or when inspecting a file with both kinds of changes. |
| `n` / `p` | Move to the next / previous commit while viewing a commit diff. |
| `c` | Open or close the comparison with main. |
| `y` | Copy the open detail, comparison or overview preview. |
| `d` / `u`, `f` / `b` | Move half a page or a full page. Home / End jump to the edges. |

A file with staged and unstaged edits counts as one file. In the overview,
`S` shows the staged line counts and `W` shows the worktree counts. Opening
such a file shows worktree edits first. New files include untracked content.
The full diff and clipboard retain the patch headers hidden in the preview.

For a commit, the diff is relative to its first parent, including for merges.
The first commit shows all files it introduced. The overview lists commits
reachable from HEAD. The graph also includes commits on other branches.

### Compare with main

`c` shows committed changes from the merge base to HEAD, equivalent to
`git diff main...HEAD`. Changes made only on main after the branches diverged
are excluded, as are staged and unstaged edits. The commit count covers
commits reachable from HEAD and absent from main.

The comparison prefers local `main` and falls back to `origin/main`. It uses
the last fetched remote state and never fetches. The view explains when
there is no base branch, no shared history or no commit yet.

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
| `1` | Overview | Branch, upstream distance, changes, recent commits, stashes and tags |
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
