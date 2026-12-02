package progress

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/cheggaaa/pb/v3"

	"github.com/osbuild/image-builder/pkg/util"
)

var (
	// This is only needed because pb.Pool require a real terminal.
	// It sets it into "raw-mode" but there is really no need for
	// this (see "func render()" below) so once this is fixed
	// upstream we should remove this.
	ESC         = "\x1b"
	ERASE_LINE  = ESC + "[2K"
	CURSOR_HIDE = ESC + "[?25l"
	CURSOR_SHOW = ESC + "[?25h"
)

// OSC 9;4 reports progress to the terminal emulator's tab or taskbar.
// Use the string terminator (ESC \\), which VTE requires for progress reports.
const (
	clearTabProgress         = "\x1b]9;4;0;0\x1b\\"
	setTabProgress           = "\x1b]9;4;1;%d\x1b\\"
	indeterminateTabProgress = "\x1b]9;4;3;0\x1b\\"
	unknownTabPercent        = -1
)

// Used for testing, this must be a function (instead of the usual
// "var osStderr = os.Stderr" so that higher level libraries can test
// this code by replacing "os.Stderr", e.g. testutil.CaptureStdio()
var osStdout = func() io.Writer {
	return os.Stdout
}
var osStderr = func() io.Writer {
	return os.Stderr
}

func cursorUp(i int) string {
	return fmt.Sprintf("%s[%dA", ESC, i)
}

// ProgressBar is an interface for progress reporting when there is
// an arbitrary amount of sub-progress information (like osbuild)
type ProgressBar interface {
	// SetProgress sets the progress details at the given "level".
	// Levels should start with "0" and increase as the nesting
	// gets deeper.
	//
	// Note that reducing depth is currently not supported, once
	// a sub-progress is added it cannot be removed/hidden
	// (but if required it can be added, its a SMOP)
	SetProgress(level int, msg string, done int, total int) error

	// The high-level message that is displayed in a spinner
	// that contains the current top level step, for bib this
	// is really just "Manifest generation step" and
	// "Image generation step". We could map this to a three-level
	// progress as well but we spend 90% of the time in the
	// "Image generation step" so the UI looks a bit odd.
	SetPulseMsgf(fmt string, args ...any)

	// A high level message with the last operation status.
	// For us this usually comes from the stages and has information
	// like "Starting module org.osbuild.selinux"
	SetMessagef(fmt string, args ...any)

	// Start will start rendering the progress information
	Start()

	// Stop will stop rendering the progress information, the
	// screen is not cleared, the last few lines will be visible
	Stop()

	// Write implements io.Writer that is used to capture output
	// that is written after the progress bar is stopped via
	// Stop().
	Write(p []byte) (n int, err error)
}

type ProgressConfig struct {
	// file progress only
	FilePath string

	// term progress only
	Bytes   bool
	Speed   bool
	WithMsg bool
}

// New creates a new progressbar based on the requested type
func New(typ string, config ProgressConfig) (ProgressBar, error) {
	updateTerminalSize(os.Stdout.Fd())
	w, h := getTerminalSize()

	switch typ {
	case "", "auto":
		// autoselect based on if we are on an interactive
		// terminal, use verbose progress for scripts
		if isattyIsTerminal(os.Stdin.Fd()) && w > 0 && h > 0 {
			return NewTerminalProgressBar(&config)
		}
		return NewVerboseProgressBar()
	case "verbose":
		return NewVerboseProgressBar()
	case "term":
		return NewTerminalProgressBar(&config)
	case "debug":
		return NewDebugProgressBar()
	case "file":
		return NewFileProgressBar(&config)
	default:
		return nil, fmt.Errorf("unknown progress type: %q", typ)
	}
}

type terminalProgressBar struct {
	mu sync.Mutex

	bytes bool
	speed bool

	spinnerPb   *pb.ProgressBar
	msgPb       *pb.ProgressBar
	subLevelPbs []*pb.ProgressBar

	tabPercent int

	shutdownCh chan bool

	out   io.Writer
	buf   bytes.Buffer
	bufMu sync.Mutex
}

// NewTerminalProgressBar creates a new default pb3 based progressbar suitable for
// most terminals.
func NewTerminalProgressBar(config *ProgressConfig) (ProgressBar, error) {
	b := &terminalProgressBar{
		bytes:      config.Bytes,
		speed:      config.Speed,
		out:        osStderr(),
		tabPercent: unknownTabPercent,
	}
	b.spinnerPb = pb.New(0)
	b.spinnerPb.SetTemplate(`[{{ (cycle . "|" "/" "-" "\\") }}] {{ string . "spinnerMsg" }}`)
	if config.WithMsg {
		b.msgPb = pb.New(0)
		b.msgPb.SetTemplate(`Message: {{ string . "msg" }}`)
	}
	return b, nil
}

func (b *terminalProgressBar) SetProgress(subLevel int, msg string, done int, total int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	// auto-add as needed, requires sublevels to get added in order
	// i.e. adding 0 and then 2 will fail
	switch {
	case subLevel == len(b.subLevelPbs):
		apb := pb.New(0)
		progressBarTmpl := `[{{ counters . }}] {{ string . "prefix" }} {{ bar .}} {{ percent . }}`
		if b.speed {
			progressBarTmpl += ` {{ speed . }}`
		}
		apb.SetTemplateString(progressBarTmpl)
		if err := apb.Err(); err != nil {
			return fmt.Errorf("error setting the progressbarTemplat: %w", err)
		}
		// workaround bug when running tests in tmt
		if apb.Width() == 0 {
			// this is pb.defaultBarWidth
			apb.SetWidth(100)
		}
		b.subLevelPbs = append(b.subLevelPbs, apb)
	case subLevel > len(b.subLevelPbs):
		return fmt.Errorf("sublevel added out of order, have %v sublevels but want level %v", len(b.subLevelPbs), subLevel)
	}
	apb := b.subLevelPbs[subLevel]
	apb.SetTotal(int64(total) + 1)
	apb.SetCurrent(int64(done) + 1)
	apb.Set("prefix", msg)
	apb.Set(pb.Bytes, b.bytes)
	if subLevel == 0 {
		b.tabPercent = unknownTabPercent
		if total > 0 {
			b.tabPercent = int(float64(done) * 100 / float64(total))
		}
	}
	return nil
}

func (b *terminalProgressBar) SetPulseMsgf(msg string, args ...any) {
	b.spinnerPb.Set("spinnerMsg", fmt.Sprintf(msg, args...))
}

func (b *terminalProgressBar) SetMessagef(msg string, args ...any) {
	if b.msgPb != nil {
		b.msgPb.Set("msg", fmt.Sprintf(msg, args...))
	}
}

func shortenString(msg string) string {
	width, _ := getTerminalSize()
	msg = strings.ReplaceAll(msg, "\n", " ")
	return util.ShortenString(msg, width)
}

func (b *terminalProgressBar) render() {
	b.mu.Lock()
	subPbs := make([]*pb.ProgressBar, len(b.subLevelPbs))
	copy(subPbs, b.subLevelPbs)
	tabPercent := b.tabPercent
	b.mu.Unlock()

	// Refresh even when the percentage is unchanged: some emulators hide stale progress.
	if tabPercent == unknownTabPercent {
		fmt.Fprint(b.out, indeterminateTabProgress)
	} else {
		fmt.Fprintf(b.out, setTabProgress, tabPercent)
	}

	var renderedLines int
	fmt.Fprintf(b.out, "%s%s\n", ERASE_LINE, shortenString(b.spinnerPb.String()))
	renderedLines++
	for _, prog := range subPbs {
		fmt.Fprintf(b.out, "%s%s\n", ERASE_LINE, prog.String())
		renderedLines++
	}
	if b.msgPb != nil {
		fmt.Fprintf(b.out, "%s%s\n", ERASE_LINE, shortenString(b.msgPb.String()))
		renderedLines++
	}
	fmt.Fprint(b.out, cursorUp(renderedLines))
}

// Workaround for the pb.Pool requiring "raw-mode" - see here how to avoid
// it. Once fixes upstream we should remove this.
func (b *terminalProgressBar) renderLoop() {
	for {
		select {
		case <-b.shutdownCh:
			b.render()
			// finally move cursor down again
			fmt.Fprint(b.out, clearTabProgress, CURSOR_SHOW)
			b.mu.Lock()
			n := len(b.subLevelPbs)
			b.mu.Unlock()
			fmt.Fprint(b.out, strings.Repeat("\n", 2+n))
			// close last to avoid race with b.out
			close(b.shutdownCh)
			return
		case <-time.After(200 * time.Millisecond):
			// break to redraw the screen
		}
		b.render()
	}
}

func (b *terminalProgressBar) Start() {
	// render() already running
	if b.shutdownCh != nil {
		return
	}
	fmt.Fprint(b.out, CURSOR_HIDE, indeterminateTabProgress)
	b.shutdownCh = make(chan bool)
	go b.renderLoop()
}

func (b *terminalProgressBar) Err() error {
	var errs []error
	if err := b.spinnerPb.Err(); err != nil {
		errs = append(errs, fmt.Errorf("error on spinner progressbar: %w", err))
	}
	if b.msgPb != nil {
		if err := b.msgPb.Err(); err != nil {
			errs = append(errs, fmt.Errorf("error on spinner progressbar: %w", err))
		}
	}
	for _, pb := range b.subLevelPbs {
		if err := pb.Err(); err != nil {
			errs = append(errs, fmt.Errorf("error on spinner progressbar: %w", err))
		}
	}
	return errors.Join(errs...)
}

func (b *terminalProgressBar) Write(p []byte) (n int, err error) {
	b.bufMu.Lock()
	defer b.bufMu.Unlock()

	return b.buf.Write(p)
}

func (b *terminalProgressBar) Stop() {
	if b.shutdownCh == nil {
		return
	}
	// request shutdown
	b.shutdownCh <- true
	// wait for ack
	select {
	case <-b.shutdownCh:
	// shudown complete
	case <-time.After(1 * time.Second):
		// I cannot think of how this could happen, i.e. why
		// closing would not work but lets be conservative -
		// without a timeout we hang here forever
		log.Printf("WARNING: no progress channel shutdown after 1sec")
	}
	b.shutdownCh = nil
	// This should never happen but be paranoid, this should
	// never happen but ensure we did not accumulate error while
	// running
	b.mu.Lock()
	pbErr := b.Err()
	b.mu.Unlock()
	if pbErr != nil {
		fmt.Fprintf(b.out, "error from pb.ProgressBar: %v", pbErr)
	}
	// write any buffered output
	if b.buf.Len() > 0 {
		b.bufMu.Lock()
		defer b.bufMu.Unlock()
		fmt.Fprintf(b.out, "%s%s", ERASE_LINE, b.buf.String())
		b.buf.Reset()
	}
}

type verboseProgressBar struct {
	w io.Writer
}

// NewVerboseProgressBar starts a new "verbose" progressbar that will just
// prints message but does not show any progress.
func NewVerboseProgressBar() (ProgressBar, error) {
	b := &verboseProgressBar{w: osStderr()}
	return b, nil
}

func (b *verboseProgressBar) SetPulseMsgf(msg string, args ...any) {
	fmt.Fprintf(b.w, msg, args...)
	fmt.Fprintf(b.w, "\n")
}

func (b *verboseProgressBar) SetMessagef(msg string, args ...any) {
	fmt.Fprintf(b.w, msg, args...)
	fmt.Fprintf(b.w, "\n")
}

func (b *verboseProgressBar) Start() {
}

func (b *verboseProgressBar) Write(p []byte) (n int, err error) {
	return b.w.Write(p)
}

func (b *verboseProgressBar) Stop() {
}

func (b *verboseProgressBar) SetProgress(subLevel int, msg string, done int, total int) error {
	return nil
}

type debugProgressBar struct {
	w io.Writer
}

// NewDebugProgressBar will create a progressbar aimed to debug the
// lower level osbuild/image-builder message. It will never clear the screen
// so "glitches/weird" messages from the lower-layers can be inspected
// easier.
func NewDebugProgressBar() (ProgressBar, error) {
	b := &debugProgressBar{w: osStderr()}
	return b, nil
}

func (b *debugProgressBar) SetPulseMsgf(msg string, args ...any) {
	fmt.Fprintf(b.w, "pulse: ")
	fmt.Fprintf(b.w, msg, args...)
	fmt.Fprintf(b.w, "\n")
}

func (b *debugProgressBar) SetMessagef(msg string, args ...any) {
	fmt.Fprintf(b.w, "msg: ")
	fmt.Fprintf(b.w, msg, args...)
	fmt.Fprintf(b.w, "\n")
}

func (b *debugProgressBar) Start() {
	fmt.Fprintf(b.w, "Start progressbar\n")
}

func (b *debugProgressBar) Write(p []byte) (n int, err error) {
	fmt.Fprintf(b.w, "write: ")
	n, err = b.w.Write(p)
	fmt.Fprintf(b.w, "\n")
	return
}

func (b *debugProgressBar) Stop() {
	fmt.Fprintf(b.w, "Stop progressbar\n")
}

func (b *debugProgressBar) SetProgress(subLevel int, msg string, done int, total int) error {
	fmt.Fprintf(b.w, "%s[%v / %v] %s", strings.Repeat("  ", subLevel), done, total, msg)
	fmt.Fprintf(b.w, "\n")
	return nil
}

type fileProgressBar struct {
	path string

	// Keeps track of different levels of (sub)progress.
	levels []*fileProgressItem
}

type fileProgressItem struct {
	Msg         string            `json:"message"`
	SubProgress *fileProgressItem `json:"subprogress,omitempty"`
	Done        int               `json:"done"`
	Total       int               `json:"total"`
}

// NewFileProgressBar starts a new "file" progressbar that will write any progress to a file.
// Messages without progress information are ignored. The file progress never writes out subprogress
// without the progress above it.
func NewFileProgressBar(config *ProgressConfig) (ProgressBar, error) {
	b := &fileProgressBar{path: config.FilePath}
	return b, nil
}

func (b *fileProgressBar) SetPulseMsgf(msg string, args ...any) {
	// nop: only messages with progress information are important
}

func (b *fileProgressBar) SetMessagef(msg string, args ...any) {
	// nop: only messages with progress information are important
}

func (b *fileProgressBar) Start() {
}

func (b *fileProgressBar) Write(p []byte) (n int, err error) {
	// use os.Rename to ensure atomic updates
	tmpPath := fmt.Sprintf("%s.1", b.path)
	//nolint:gosec // G306, progress can be readable by other users
	err = os.WriteFile(tmpPath, p, 0644)
	if err != nil {
		return 0, err
	}
	return len(p), os.Rename(tmpPath, b.path)
}

func (b *fileProgressBar) Stop() {
}

func (b *fileProgressBar) SetProgress(level int, msg string, done int, total int) error {
	item := fileProgressItem{
		Msg:   msg,
		Done:  done,
		Total: total,
	}
	if level >= len(b.levels) {
		b.levels = append(b.levels, &item)
	} else {
		// When a specific level completes, drop all sublevels. For instance, this ensures
		// that subprogress of stages is cleared after completing a pipeline.
		if done > b.levels[level].Done {
			b.levels = b.levels[:level+1]
		}
		b.levels[level] = &item
	}

	for i := 0; i < len(b.levels)-1; i++ {
		b.levels[i].SubProgress = b.levels[i+1]
	}

	data, err := json.Marshal(b.levels[0])
	if err != nil {
		return err
	}

	// use os.Rename to ensure atomic updates
	tmpPath := fmt.Sprintf("%s.1", b.path)
	//nolint:gosec // G306, progress can be readable by other users
	err = os.WriteFile(tmpPath, data, 0644)
	if err != nil {
		return err
	}
	return os.Rename(tmpPath, b.path)
}
