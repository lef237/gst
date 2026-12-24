package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lef237/gst/internal/gitstate"
	"github.com/lef237/gst/internal/ui"
)

// version is overridable at build time with
// -ldflags "-X main.version=v0.1.0"; otherwise it is read from the module
// build info so `go install ...@v0.1.0` reports the installed tag.
var version = ""

func main() {
	os.Exit(run(os.Args[1:]))
}

func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

func run(args []string) int {
	flags := flag.NewFlagSet("gst", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	var (
		once     = flags.Bool("once", false, "print one snapshot and exit")
		interval = flags.Duration("interval", 2*time.Second, "refresh interval for the TUI")
		mouse    = flags.Bool("mouse", false, "start with mouse clicks and wheel scrolling enabled")
		noColor  = flags.Bool("no-color", false, "disable ANSI colors")
		logLimit = flags.Int("log", 200, "number of commits to keep available in the graph")
		version  = flags.Bool("version", false, "print version and exit")
	)
	if err := flags.Parse(args); err != nil {
		return 2
	}

	if *version {
		fmt.Println("gst " + buildVersion())
		return 0
	}

	color := !*noColor && os.Getenv("NO_COLOR") == "" && isTerminal(os.Stdout)
	width, height := terminalSize()
	opts := gitstate.Options{LogLimit: *logLimit}

	if *once {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return printOnce(ctx, opts, ui.Options{Color: color, Width: width, Height: height})
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	resizes := make(chan os.Signal, 1)
	stopResize := notifyResize(resizes)
	defer stopResize()
	restoreInput, err := enableCBreakMode()
	if err != nil {
		fmt.Fprintf(os.Stderr, "gst: %v\n", err)
		return 1
	}
	enterTUI(*mouse)
	tuiActive := true
	cleanupTUI := func() {
		if !tuiActive {
			return
		}
		leaveTUI()
		restoreInput()
		tuiActive = false
	}
	defer cleanupTUI()
	failTUI := func(err error) int {
		cleanupTUI()
		fmt.Fprintf(os.Stderr, "gst: %v\n", err)
		return 1
	}

	ticker := time.NewTicker(max(*interval, 500*time.Millisecond))
	defer ticker.Stop()
	keys := readKeys(ctx)
	stateRefreshes := make(chan stateRefreshResult, 1)
	nativeRefreshes := make(chan nativeRefreshResult, 1)
	nav := newNavigation()
	loader := diffLoader{results: make(chan diffResult, 1)}
	defer loader.reset()
	nativeStatus := false
	graphAll := false

	var state gitstate.State
	stateReady := false
	nativeOutput := ""
	nativeReady := false
	stateRefreshPending := true
	stateRefreshing := false
	stateRefreshID := 0
	nativeRefreshPending := false
	nativeRefreshing := false
	nativeRefreshID := 0
	drawer := frameDrawer{}
	lastFrame := ""
	forceDraw := true
	notice := ""
	selecting := false

	for {
		active := nav.active()
		renderOpts := ui.Options{Color: color, Width: width, Height: height, Interactive: true, GraphAll: graphAll, Mouse: *mouse, Notice: notice, Selecting: selecting}
		frame := ""
		if nativeStatus {
			if (nativeRefreshPending || !nativeReady) && !nativeRefreshing && !selecting {
				nativeRefreshPending = false
				nativeRefreshing = true
				nativeRefreshID++
				startNativeRefresh(ctx, nativeRefreshID, renderOpts.Color, nativeRefreshes)
			}
			if nativeReady {
				frame = ui.RenderNativeStatus(nativeOutput, renderOpts)
			} else {
				frame = loadingFrame("loading git status...", width, height)
			}
		} else {
			if (stateRefreshPending || !stateReady) && !stateRefreshing && !selecting {
				stateRefreshPending = false
				stateRefreshing = true
				stateRefreshID++
				startStateRefresh(ctx, stateRefreshID, opts, graphAll, stateRefreshes)
			}
			if stateReady {
				renderOpts = nav.renderOptions(ctx, state, renderOpts, &loader)
				frame = ui.RenderTab(state, active, renderOpts)
			} else {
				frame = loadingFrame("loading repository state...", width, height)
			}
		}
		if forceDraw || frame != lastFrame {
			drawer.draw(frame)
			lastFrame = frame
			forceDraw = false
		}

		diffResults := loader.results
		if selecting {
			diffResults = nil
		}
		select {
		case <-ctx.Done():
			return 0
		case result := <-diffResults:
			if loader.accept(result) {
				notice = loader.copy(ctx)
			}
		case result := <-stateRefreshes:
			stateRefreshing = false
			if selecting && stateReady {
				continue
			}
			if result.id != stateRefreshID {
				continue
			}
			if result.graphAll != graphAll {
				stateRefreshPending = true
				forceDraw = true
				continue
			}
			if result.err != nil {
				return failTUI(result.err)
			}
			nav.refresh(state, result.state)
			if loader.key.Name != "" {
				// Leave a stable preview alone when the watch tick changed nothing.
				changed := !slices.Equal(state.WorktreeDiff, result.state.WorktreeDiff)
				if loader.key.Staged {
					changed = !slices.Equal(state.StagedDiff, result.state.StagedDiff)
				}
				if changed {
					loader.reset()
				}
			}
			state = result.state
			stateReady = true
			if !selecting {
				forceDraw = true
			}
		case result := <-nativeRefreshes:
			nativeRefreshing = false
			if selecting && nativeReady {
				continue
			}
			if result.id != nativeRefreshID {
				continue
			}
			if result.err != nil {
				return failTUI(result.err)
			}
			nativeOutput = result.output
			nativeReady = true
			if !selecting {
				forceDraw = true
			}
		case key, ok := <-keys:
			loader.copyOnReady = false
			if !ok {
				return 0
			}
			if selecting {
				switch key {
				case "v", "V":
					selecting = false
					if *mouse {
						setMouseCapture(true)
					}
					if nativeStatus {
						nativeRefreshPending = true
					} else {
						stateRefreshPending = true
					}
					forceDraw = true
				case "q", "Q", "\x03":
					return 0
				}
				continue
			}
			if notice != "" {
				notice = ""
				forceDraw = true
			}
			if next, ok := tabClick(key, active, nativeStatus, stateReady, width); ok && *mouse {
				nav.switchTo(next)
				continue
			}
			switch key {
			case "q", "Q", "\x03":
				return 0
			case imeKey:
				notice = "IME is on: switch to ASCII input"
				forceDraw = true
			case "esc":
				if nativeStatus {
					nativeStatus = false
				} else {
					nav.back()
				}
			case "\t", "right":
				nav.switchTo(nextTab(active))
				nativeStatus = false
			case "left":
				nav.switchTo(previousTab(active))
				nativeStatus = false
			case "?":
				nativeStatus = false
				nav.help = !nav.help
				nav.scroll[ui.TabHelp] = 0
			case "t", "T":
				nativeStatus = !nativeStatus
				if nativeStatus {
					nativeRefreshPending = true
				}
			case "a", "A", "y", "i":
				if nativeStatus || !stateReady {
					continue
				}
				switch {
				case renderOpts.Detail != nil:
					if key == "y" {
						notice = loader.copy(ctx)
					}
				case active == ui.TabGraph && (key == "a" || key == "A"):
					graphAll = !graphAll
					nav.scroll[ui.TabGraph] = 0
					stateReady = false
					stateRefreshPending = true
				case active == ui.TabDiff && key != "A":
					targets := map[string]diffTarget{"y": worktreeDiffTarget, "i": stagedDiffTarget, "a": fullDiffTarget}
					notice = copyDiff(ctx, state, targets[key])
				case renderOpts.Preview != nil && key == "y":
					notice = loader.copy(ctx)
				}
			case "v", "V":
				selecting = true
				if *mouse {
					setMouseCapture(false)
				}
			case "m", "M":
				*mouse = !*mouse
				setMouseCapture(*mouse)
				if *mouse {
					notice = "mouse on: click tabs and scroll"
				} else {
					notice = "mouse off: drag to select text"
				}
				forceDraw = true
			case "1", "2", "3", "4", "5", "6", "7", "8", "9":
				next := ui.Tab(key[0] - '1')
				if int(next) < len(ui.Tabs()) {
					nativeStatus = false
					nav.switchTo(next)
					forceDraw = true
				}
			case "r", "R":
				loader.reset()
				if nativeStatus {
					nativeReady = false
					nativeRefreshPending = true
				} else {
					stateRefreshPending = true
				}
				forceDraw = true
			default:
				if stateReady && !nativeStatus {
					nav.handle(key, state, renderOpts)
				}
			}
		case <-ticker.C:
			if selecting {
				continue
			}
			if nativeStatus {
				nativeRefreshPending = true
			} else {
				stateRefreshPending = true
			}
		case <-resizes:
			// Redraw even at an unchanged size: signals can be merged when the
			// window shrinks and grows back, and the rows have moved by then.
			width, height = terminalSize()
			drawer.reset()
			forceDraw = true
		}
	}
}

func printOnce(ctx context.Context, opts gitstate.Options, render ui.Options) int {
	state, err := gitstate.Collect(ctx, ".", opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gst: %v\n", err)
		return 1
	}
	fmt.Println(ui.Render(state, render))
	return 0
}

type stateRefreshResult struct {
	id       int
	graphAll bool
	state    gitstate.State
	err      error
}

type nativeRefreshResult struct {
	id     int
	output string
	err    error
}

func startStateRefresh(ctx context.Context, id int, opts gitstate.Options, graphAll bool, results chan<- stateRefreshResult) {
	go func() {
		refreshCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()

		collectOpts := opts
		collectOpts.GraphAll = graphAll
		state, err := gitstate.Collect(refreshCtx, ".", collectOpts)
		select {
		case results <- stateRefreshResult{id: id, graphAll: graphAll, state: state, err: err}:
		case <-ctx.Done():
		}
	}()
}

func startNativeRefresh(ctx context.Context, id int, color bool, results chan<- nativeRefreshResult) {
	go func() {
		refreshCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()

		output, err := gitstate.NativeStatus(refreshCtx, ".", color)
		select {
		case results <- nativeRefreshResult{id: id, output: output, err: err}:
		case <-ctx.Done():
		}
	}()
}

func loadingFrame(message string, width, height int) string {
	if width < 30 {
		width = 30
	}
	if height < 8 {
		height = 8
	}
	lines := make([]string, height)
	lines[0] = fitPlain(" gst ", width)
	if height > 2 {
		lines[2] = fitPlain(message, width)
	}
	return strings.Join(lines, "\n")
}

func fitPlain(s string, width int) string {
	if len(s) <= width {
		return s
	}
	if width <= 1 {
		return ""
	}
	return s[:width-1] + "."
}

func nextTab(active ui.Tab) ui.Tab {
	if active == ui.TabHelp {
		return ui.TabOverview
	}
	return (active + 1) % ui.Tab(len(ui.Tabs()))
}

func previousTab(active ui.Tab) ui.Tab {
	if active == ui.TabHelp || active == ui.TabOverview {
		return ui.Tab(len(ui.Tabs()) - 1)
	}
	return active - 1
}

func tabClick(key string, active ui.Tab, nativeStatus, stateReady bool, width int) (ui.Tab, bool) {
	if nativeStatus || !stateReady {
		return ui.TabOverview, false
	}
	row, col, ok := parseMouseKey(key)
	if !ok || row != 2 {
		return ui.TabOverview, false
	}
	return ui.TabAtColumn(active, ui.Options{Width: width, Interactive: true}, col)
}

type diffTarget int

const (
	worktreeDiffTarget diffTarget = iota
	stagedDiffTarget
	fullDiffTarget
)

func copyDiff(ctx context.Context, state gitstate.State, target diffTarget) string {
	label, text := diffPayload(state, target)
	return copyText(ctx, label, text)
}
func copyText(ctx context.Context, label, text string) string {
	if text == "" {
		return "nothing to copy: " + label + " is empty"
	}

	copyCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := writeClipboard(copyCtx, text); err != nil {
		return "copy failed: " + err.Error()
	}
	return "copied " + label
}

func diffPayload(state gitstate.State, target diffTarget) (string, string) {
	switch target {
	case stagedDiffTarget:
		return "staged diff", joinDiffSections(state.StagedDiff)
	case fullDiffTarget:
		return "full diff", joinDiffSections(state.HeadDiff)
	default:
		return "worktree diff", joinDiffSections(state.WorktreeDiff)
	}
}

func joinDiffSections(sections ...[]string) string {
	var chunks []string
	for _, section := range sections {
		if len(section) == 0 {
			continue
		}
		chunks = append(chunks, strings.Join(section, "\n"))
	}
	if len(chunks) == 0 {
		return ""
	}
	return strings.Join(chunks, "\n\n") + "\n"
}

const wheelStep = 3

func pageStep(height int) int {
	return max(1, height-6)
}

func halfPageStep(height int) int {
	return max(1, pageStep(height)/2)
}

func terminalSize() (int, int) {
	if size, ok := sttySize(); ok {
		return size.width, size.height
	}
	width := 100
	height := 32
	if cols := strings.TrimSpace(os.Getenv("COLUMNS")); cols != "" {
		var n int
		if _, err := fmt.Sscanf(cols, "%d", &n); err == nil && n >= 30 {
			width = n
		}
	}
	if lines := strings.TrimSpace(os.Getenv("LINES")); lines != "" {
		var n int
		if _, err := fmt.Sscanf(lines, "%d", &n); err == nil && n >= 8 {
			height = n
		}
	}
	return width, height
}

type termSize struct {
	width  int
	height int
}

func sttySize() (termSize, bool) {
	cmd := exec.Command("stty", "size")
	cmd.Stdin = os.Stdin
	out, err := cmd.Output()
	if err != nil {
		return termSize{}, false
	}
	var rows, cols int
	if _, err := fmt.Sscanf(strings.TrimSpace(string(out)), "%d %d", &rows, &cols); err != nil {
		return termSize{}, false
	}
	if rows < 8 || cols < 30 {
		return termSize{}, false
	}
	return termSize{width: cols, height: rows}, true
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func enableCBreakMode() (func(), error) {
	if !isTerminal(os.Stdin) {
		return func() {}, nil
	}
	before, err := stty("-g")
	if err != nil {
		return nil, fmt.Errorf("could not inspect terminal mode: %w", err)
	}
	if _, err := stty("-icanon", "-echo", "min", "1", "time", "0"); err != nil {
		return nil, fmt.Errorf("could not enter terminal input mode: %w", err)
	}
	return func() {
		_, _ = stty(strings.TrimSpace(before))
	}, nil
}

const mouseCaptureOn = "\x1b[?1000h\x1b[?1006h"
const mouseCaptureOff = "\x1b[?1006l\x1b[?1000l"

func enterTUI(mouse bool) {
	fmt.Print("\x1b[?1049h\x1b[?25l\x1b[H")
	if mouse {
		setMouseCapture(true)
	}
}

func leaveTUI() {
	fmt.Print(mouseCaptureOff + "\x1b[?25h\x1b[?1049l")
}

func setMouseCapture(on bool) {
	if on {
		fmt.Print(mouseCaptureOn)
	} else {
		fmt.Print(mouseCaptureOff)
	}
}

type frameDrawer struct {
	lines []string
}

// reset forgets the previous frame. A terminal moves or rewraps its rows when
// it is resized, so they can no longer be compared with the next frame.
func (d *frameDrawer) reset() {
	d.lines = nil
}

func (d *frameDrawer) draw(frame string) {
	if out := d.render(frame); out != "" {
		fmt.Print(out + parkCursor(frame))
	}
}

// parkCursor leaves the hidden cursor after the key hints. Terminals show text
// that an IME has not committed yet at the cursor, and gst receives nothing until
// then, so this is the only sign that the keys are going to the IME.
func parkCursor(frame string) string {
	last := frame[strings.LastIndex(frame, "\n")+1:]
	return fmt.Sprintf("\x1b[%d;%dH", strings.Count(frame, "\n")+1, ui.VisibleWidth(last)+2)
}

func (d *frameDrawer) render(frame string) string {
	next := strings.Split(frame, "\n")
	var out strings.Builder
	out.Grow(len(frame) + len(next)*10)
	if len(d.lines) == 0 {
		out.WriteString("\x1b[H")
		for i, line := range next {
			if i > 0 {
				out.WriteString("\n")
			}
			out.WriteString("\x1b[2K")
			out.WriteString(line)
		}
		out.WriteString("\x1b[J")
		d.lines = next
		return out.String()
	}

	coveredRows, forcedRows := d.writeScrollShift(&out, next)
	rows := max(len(d.lines), len(next))
	for i := 0; i < rows; i++ {
		if coveredRows[i] {
			continue
		}
		oldLine := ""
		if i < len(d.lines) {
			oldLine = d.lines[i]
		}
		newLine := ""
		if i < len(next) {
			newLine = next[i]
		}
		if oldLine == newLine && !forcedRows[i] {
			continue
		}
		writeMoveClear(&out, i+1)
		out.WriteString(newLine)
	}
	d.lines = next
	return out.String()
}

func writeMoveClear(out *strings.Builder, row int) {
	out.WriteString("\x1b[")
	out.WriteString(strconv.Itoa(row))
	out.WriteString(";1H\x1b[2K")
}

type scrollShift struct {
	runStart    int
	runEnd      int
	regionStart int
	regionEnd   int
	edgeRow     int
	direction   int
}

func (d *frameDrawer) writeScrollShift(out *strings.Builder, next []string) ([]bool, []bool) {
	rows := max(len(d.lines), len(next))
	coveredRows := make([]bool, rows)
	forcedRows := make([]bool, rows)
	shift, ok := findScrollShift(d.lines, next)
	if !ok {
		return coveredRows, forcedRows
	}

	writeScrollRegion(out, shift)
	for i := shift.runStart; i <= shift.runEnd; i++ {
		coveredRows[i] = true
	}
	forcedRows[shift.edgeRow] = true
	return coveredRows, forcedRows
}

func findScrollShift(oldLines, nextLines []string) (scrollShift, bool) {
	if len(oldLines) != len(nextLines) {
		return scrollShift{}, false
	}
	up := longestScrollShift(oldLines, nextLines, 1)
	down := longestScrollShift(oldLines, nextLines, -1)
	if down.runLength() > up.runLength() {
		up = down
	}
	if up.runLength() < 3 {
		return scrollShift{}, false
	}
	return up, true
}

func longestScrollShift(oldLines, nextLines []string, direction int) scrollShift {
	bestStart := 0
	bestLen := 0
	currentStart := 0
	currentLen := 0
	for i := 0; i < len(nextLines); i++ {
		oldIndex := i + direction
		matches := oldIndex >= 0 && oldIndex < len(oldLines) && nextLines[i] == oldLines[oldIndex]
		if matches {
			if currentLen == 0 {
				currentStart = i
			}
			currentLen++
			if currentLen > bestLen {
				bestStart = currentStart
				bestLen = currentLen
			}
			continue
		}
		currentLen = 0
	}
	if bestLen == 0 {
		return scrollShift{}
	}

	shift := scrollShift{runStart: bestStart, runEnd: bestStart + bestLen - 1, direction: direction}
	if direction > 0 {
		shift.regionStart = shift.runStart
		shift.regionEnd = shift.runEnd + 1
		shift.edgeRow = shift.regionEnd
	} else {
		shift.regionStart = shift.runStart - 1
		shift.regionEnd = shift.runEnd
		shift.edgeRow = shift.regionStart
	}
	if shift.regionStart < 0 || shift.regionEnd >= len(nextLines) {
		return scrollShift{}
	}
	return shift
}

func (s scrollShift) runLength() int {
	if s.direction == 0 || s.runEnd < s.runStart {
		return 0
	}
	return s.runEnd - s.runStart + 1
}

func writeScrollRegion(out *strings.Builder, shift scrollShift) {
	out.WriteString("\x1b[")
	out.WriteString(strconv.Itoa(shift.regionStart + 1))
	out.WriteString(";")
	out.WriteString(strconv.Itoa(shift.regionEnd + 1))
	out.WriteString("r\x1b[")
	out.WriteString(strconv.Itoa(shift.regionStart + 1))
	out.WriteString(";1H")
	if shift.direction > 0 {
		out.WriteString("\x1b[S")
	} else {
		out.WriteString("\x1b[T")
	}
	out.WriteString("\x1b[r")
}

func stty(args ...string) (string, error) {
	cmd := exec.Command("stty", args...)
	cmd.Stdin = os.Stdin
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Escape by itself means "back", but it can also begin a mouse report or
// an arrow key. Wait briefly for a continuation, including across reads.
func readKeys(ctx context.Context) <-chan string {
	chunks := make(chan []byte)
	go func() {
		defer close(chunks)
		for {
			buf := make([]byte, 256)
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				select {
				case chunks <- buf[:n]:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return decodeKeys(ctx, chunks)
}

func decodeKeys(ctx context.Context, chunks <-chan []byte) <-chan string {
	keys := make(chan string, 32)
	go func() {
		defer close(keys)
		var pending []byte
		var timeout <-chan time.Time
		for {
			expired := false
			select {
			case <-ctx.Done():
				return
			case chunk, ok := <-chunks:
				if !ok {
					chunks = nil
				}
				pending = append(pending, chunk...)
			case <-timeout:
				expired = true
			}
			for len(pending) > 0 {
				key := "esc"
				used := 1
				if pending[0] != '\x1b' {
					key, used = decodeText(pending, expired || chunks == nil)
					if used == 0 {
						break
					}
				} else if len(pending) == 1 || pending[1] == '[' || pending[1] == 'O' {
					r := bytes.NewReader(pending[1:])
					parsed, err := parseKey(r, pending[0])
					if err == io.EOF && !expired && chunks != nil && len(pending) < 128 {
						break
					}
					used = len(pending) - r.Len()
					if err == nil {
						key = parsed
					} else if used > 1 {
						key = ""
					}
				}
				pending = pending[used:]
				if key != "" {
					select {
					case keys <- key:
					case <-ctx.Done():
						return
					}
				}
			}
			if chunks == nil {
				return
			}
			timeout = nil
			if len(pending) > 0 {
				timeout = time.After(50 * time.Millisecond)
			}
		}
	}()
	return keys
}

// imeKey stands for text that is not a command, such as kana.
const imeKey = "ime"

// decodeText reads one key from input that does not start with an escape. Full-
// width letters count as the keys they stand for. Other text comes from an IME
// or a paste, so the whole run becomes a single imeKey: acting on the letters
// inside it would trigger commands nobody asked for. It uses no bytes while the
// last character is still incomplete, unless final says nothing will follow.
func decodeText(input []byte, final bool) (key string, used int) {
	if input[0] < ' ' || input[0] == 0x7f {
		return string(input[:1]), 1
	}
	run := input
	if i := bytes.IndexFunc(input, unicode.IsControl); i > 0 {
		run = input[:i]
	} else if !final {
		last := len(run) - 1
		for last > 0 && !utf8.RuneStart(run[last]) {
			last--
		}
		if !utf8.FullRune(run[last:]) {
			return "", 0
		}
	}
	for i := 0; i < len(run); {
		r, size := utf8.DecodeRune(run[i:])
		if r == utf8.RuneError && size == 1 {
			if i == 0 {
				return "", 1
			}
			break
		}
		if halfWidth(r) >= utf8.RuneSelf {
			return imeKey, len(run)
		}
		i += size
	}
	r, size := utf8.DecodeRune(run)
	return string(halfWidth(r)), size
}

// halfWidth maps the full-width forms of ASCII to ASCII. They run from U+FF01
// to U+FF5E in the same order. The full-width space is U+3000.
func halfWidth(r rune) rune {
	switch {
	case r == 0x3000:
		return ' '
	case r >= 0xff01 && r <= 0xff5e:
		return r - 0xff01 + '!'
	}
	return r
}

func parseKey(reader io.ByteReader, b byte) (string, error) {
	if b != '\x1b' {
		return string([]byte{b}), nil
	}

	next, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	switch next {
	case '[':
		return parseCSIKey(reader)
	case 'O':
		final, err := reader.ReadByte()
		if err != nil {
			return "", err
		}
		return keyFromSS3(final), nil
	default:
		return "", nil
	}
}

func parseCSIKey(reader io.ByteReader) (string, error) {
	var seq strings.Builder
	for {
		b, err := reader.ReadByte()
		if err != nil {
			return "", err
		}
		seq.WriteByte(b)
		if b >= 0x40 && b <= 0x7e {
			break
		}
	}

	s := seq.String()
	if s == "M" {
		return parseLegacyMouse(reader)
	}
	if strings.HasPrefix(s, "<") {
		return parseSGRMouse(s), nil
	}

	switch s {
	case "A":
		return "up", nil
	case "B":
		return "down", nil
	case "C":
		return "right", nil
	case "D":
		return "left", nil
	case "F", "4~": // tmux and screen send the numbered form
		return "end", nil
	case "H", "1~":
		return "home", nil
	case "5~":
		return "pageup", nil
	case "6~":
		return "pagedown", nil
	default:
		return "", nil
	}
}

func keyFromSS3(final byte) string {
	switch final {
	case 'A':
		return "up"
	case 'B':
		return "down"
	case 'C':
		return "right"
	case 'D':
		return "left"
	case 'F':
		return "end"
	case 'H':
		return "home"
	default:
		return ""
	}
}

const mouseKeyPrefix = "mouse:"

func mouseKey(row, col int) string {
	return fmt.Sprintf("%s%d:%d", mouseKeyPrefix, row, col)
}

func parseMouseKey(key string) (int, int, bool) {
	if !strings.HasPrefix(key, mouseKeyPrefix) {
		return 0, 0, false
	}
	coords := strings.TrimPrefix(key, mouseKeyPrefix)
	rowText, colText, ok := strings.Cut(coords, ":")
	if !ok {
		return 0, 0, false
	}
	row, rowErr := strconv.Atoi(rowText)
	col, colErr := strconv.Atoi(colText)
	if rowErr != nil || colErr != nil {
		return 0, 0, false
	}
	return row, col, true
}

func parseSGRMouse(seq string) string {
	if len(seq) < 2 {
		return ""
	}
	final := seq[len(seq)-1]
	if final != 'M' {
		return ""
	}
	body := seq[1 : len(seq)-1]
	parts := strings.Split(body, ";")
	if len(parts) != 3 {
		return ""
	}
	button, buttonErr := strconv.Atoi(parts[0])
	col, colErr := strconv.Atoi(parts[1])
	row, rowErr := strconv.Atoi(parts[2])
	if buttonErr != nil || colErr != nil || rowErr != nil {
		return ""
	}
	return mousePressKey(button, row, col)
}

func parseLegacyMouse(reader io.ByteReader) (string, error) {
	buttonByte, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	colByte, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	rowByte, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	button := int(buttonByte) - 32
	col := int(colByte) - 32
	row := int(rowByte) - 32
	return mousePressKey(button, row, col), nil
}

func mousePressKey(button, row, col int) string {
	if row <= 0 || col <= 0 {
		return ""
	}
	if button&32 != 0 {
		return ""
	}
	if button&64 != 0 {
		switch button & 3 {
		case 0:
			return "wheelup"
		case 1:
			return "wheeldown"
		}
		return ""
	}
	if button&3 != 0 {
		return ""
	}
	return mouseKey(row, col)
}
