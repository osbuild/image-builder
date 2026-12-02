package progress_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/osbuild/image-builder/pkg/progress"
)

func TestProgressNew(t *testing.T) {
	for _, tc := range []struct {
		typ         string
		expected    any
		expectedErr string
	}{
		{"term", &progress.TerminalProgressBar{}, ""},
		{"debug", &progress.DebugProgressBar{}, ""},
		{"verbose", &progress.VerboseProgressBar{}, ""},
		// unknown progress type
		{"bad", nil, `unknown progress type: "bad"`},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			restoreIsTerminal := progress.MockIsattyIsTerminal(func(uintptr) bool {
				return true
			})
			defer restoreIsTerminal()

			restoreGetTermSize := progress.MockGetTerminalSize(func() (int, int) {
				return 80, 24
			})
			defer restoreGetTermSize()

			pb, err := progress.New(tc.typ, progress.ProgressConfig{})
			if tc.expectedErr == "" {
				assert.NoError(t, err)
				assert.Equal(t, reflect.TypeOf(pb), reflect.TypeOf(tc.expected), fmt.Sprintf("[%v] %T not the expected %T", tc.typ, pb, tc.expected))
			} else {
				assert.EqualError(t, err, tc.expectedErr)
			}
		})
	}
}

func TestVerboseProgress(t *testing.T) {
	var buf bytes.Buffer
	restore := progress.MockOsStderr(&buf)
	defer restore()

	// verbose progress never generates progress output
	pbar, err := progress.NewVerboseProgressBar()
	assert.NoError(t, err)
	err = pbar.SetProgress(0, "set-progress", 1, 100)
	assert.NoError(t, err)
	assert.Equal(t, "", buf.String())

	// but it shows the messages
	pbar.SetPulseMsgf("pulse")
	assert.Equal(t, "pulse\n", buf.String())
	buf.Reset()

	pbar.SetMessagef("message")
	assert.Equal(t, "message\n", buf.String())
	buf.Reset()

	pbar.Start()
	assert.Equal(t, "", buf.String())
	pbar.Stop()
	assert.Equal(t, "", buf.String())
}

func TestDebugProgress(t *testing.T) {
	var buf bytes.Buffer
	restore := progress.MockOsStderr(&buf)
	defer restore()

	pbar, err := progress.NewDebugProgressBar()
	assert.NoError(t, err)
	err = pbar.SetProgress(0, "set-progress-msg", 1, 100)
	assert.NoError(t, err)
	assert.Equal(t, "[1 / 100] set-progress-msg\n", buf.String())
	buf.Reset()

	pbar.SetPulseMsgf("pulse-msg")
	assert.Equal(t, "pulse: pulse-msg\n", buf.String())
	buf.Reset()

	pbar.SetMessagef("some-message")
	assert.Equal(t, "msg: some-message\n", buf.String())
	buf.Reset()

	pbar.Start()
	assert.Equal(t, "Start progressbar\n", buf.String())
	buf.Reset()

	pbar.Stop()
	assert.Equal(t, "Stop progressbar\n", buf.String())
	buf.Reset()
}

func TestTermProgress(t *testing.T) {
	var buf bytes.Buffer
	restore := progress.MockOsStderr(&buf)
	defer restore()

	for _, tc := range []struct {
		name     string
		conf     progress.ProgressConfig
		expected []string
	}{
		{
			name: "default options",
			conf: progress.ProgressConfig{},
			expected: []string{
				"[1 / 6] set-progress-msg",
				"[|] pulse-msg\n",
			},
		},
		{
			name: "with message",
			conf: progress.ProgressConfig{
				WithMsg: true,
			},
			expected: []string{
				"[1 / 6] set-progress-msg",
				"[|] pulse-msg\n",
				"Message: some-message\n",
			},
		},
		{
			name: "with speed & bytes",
			conf: progress.ProgressConfig{
				Bytes: true,
				Speed: true,
			},
			expected: []string{
				"[1 B / 6 B] set-progress-msg",
				"p/s\n",
				"[|] pulse-msg\n",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			buf.Reset()

			pbar, err := progress.NewTerminalProgressBar(&tc.conf)
			assert.NoError(t, err)

			pbar.Start()
			pbar.SetPulseMsgf("pulse-msg")
			pbar.SetMessagef("some-message")
			err = pbar.SetProgress(0, "set-progress-msg", 0, 5)
			assert.NoError(t, err)
			pbar.Stop()
			assert.NoError(t, pbar.(*progress.TerminalProgressBar).Err())
			for _, exp := range tc.expected {
				assert.Contains(t, buf.String(), exp)
			}
			// check shutdown
			assert.Contains(t, buf.String(), progress.CURSOR_SHOW)
		})
	}
}

func TestTerminalTabProgress(t *testing.T) {
	osc := regexp.MustCompile(`\x1b\]9;4;[0-9;]+\x1b\\`)
	for _, tc := range []struct {
		name        string
		done, total int
		update      string
	}{
		{"overall progress", 1, 4, "\x1b]9;4;1;25\x1b\\"},
		{"zero progress", 0, 4, "\x1b]9;4;1;0\x1b\\"},
		{"unknown total", 0, 0, "\x1b]9;4;3;0\x1b\\"},
		{"complete", 4, 4, "\x1b]9;4;1;100\x1b\\"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			t.Cleanup(progress.MockOsStderr(&buf))

			pbar, err := progress.NewTerminalProgressBar(&progress.ProgressConfig{})
			require.NoError(t, err)
			require.NoError(t, pbar.SetProgress(0, "Overall", tc.done, tc.total))
			require.NoError(t, pbar.SetProgress(1, "Stage", 9, 10))
			pbar.Start()
			pbar.Stop()

			sequences := osc.FindAllString(buf.String(), -1)
			// Periodic redraws can add updates between startup and cleanup.
			require.GreaterOrEqual(t, len(sequences), 3)
			// Start shows an indeterminate indicator before the first render.
			assert.Equal(t, "\x1b]9;4;3;0\x1b\\", sequences[0])
			// The final render uses the overall progress counter.
			assert.Equal(t, tc.update, sequences[len(sequences)-2])
			// Stop clears the tab indicator after the final update.
			assert.Equal(t, "\x1b]9;4;0;0\x1b\\", sequences[len(sequences)-1])
		})
	}
}

func TestProgressNewAutoselect(t *testing.T) {
	for _, tc := range []struct {
		onTerm   bool
		expected any
	}{
		{false, &progress.VerboseProgressBar{}},
		{true, &progress.TerminalProgressBar{}},
	} {
		t.Run(fmt.Sprintf("term:%v", tc.onTerm), func(t *testing.T) {
			restoreIsTerminal := progress.MockIsattyIsTerminal(func(uintptr) bool {
				return tc.onTerm
			})
			defer restoreIsTerminal()

			restoreGetTermSize := progress.MockGetTerminalSize(func() (int, int) {
				if tc.onTerm {
					return 80, 24
				}
				return 0, 0
			})
			defer restoreGetTermSize()

			pb, err := progress.New("auto", progress.ProgressConfig{})
			assert.NoError(t, err)
			assert.Equal(t, reflect.TypeOf(pb), reflect.TypeOf(tc.expected), fmt.Sprintf("[%v] %T not the expected %T", tc.onTerm, pb, tc.expected))
		})
	}
}

func TestFileProgress(t *testing.T) {
	testDir := t.TempDir()
	progressFile := filepath.Join(testDir, "progress")

	pbar, err := progress.NewFileProgressBar(&progress.ProgressConfig{
		FilePath: progressFile,
	})
	assert.NoError(t, err)
	pbar.Start()
	_, err = os.Stat(progressFile)
	assert.True(t, os.IsNotExist(err))

	pbar.SetPulseMsgf("pulse-msg")
	_, err = os.Stat(progressFile)
	assert.True(t, os.IsNotExist(err))
	pbar.SetMessagef("some-message")
	_, err = os.Stat(progressFile)
	assert.True(t, os.IsNotExist(err))

	err = pbar.SetProgress(0, "set-progress-msg", 0, 5)
	assert.NoError(t, err)
	data, err := os.ReadFile(progressFile)
	assert.NoError(t, err)
	var item progress.FileProgressItem
	err = json.Unmarshal(data, &item)
	assert.NoError(t, err)
	assert.Equal(t, progress.FileProgressItem{
		Msg:   "set-progress-msg",
		Done:  0,
		Total: 5,
	}, item)

	err = pbar.SetProgress(1, "set-subprogress-msg", 0, 1)
	assert.NoError(t, err)
	data, err = os.ReadFile(progressFile)
	assert.NoError(t, err)
	item = progress.FileProgressItem{}
	err = json.Unmarshal(data, &item)
	assert.NoError(t, err)
	assert.Equal(t, progress.FileProgressItem{
		Msg:   "set-progress-msg",
		Done:  0,
		Total: 5,
		SubProgress: &progress.FileProgressItem{
			Msg:   "set-subprogress-msg",
			Done:  0,
			Total: 1,
		},
	}, item)

	// subprogress is cleared after the above progress increments done counter
	err = pbar.SetProgress(0, "set-2nd-progress-msg", 1, 5)
	assert.NoError(t, err)
	data, err = os.ReadFile(progressFile)
	assert.NoError(t, err)
	item = progress.FileProgressItem{}
	err = json.Unmarshal(data, &item)
	assert.NoError(t, err)
	assert.Equal(t, progress.FileProgressItem{
		Msg:   "set-2nd-progress-msg",
		Done:  1,
		Total: 5,
	}, item)
}
