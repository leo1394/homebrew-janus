//go:build !windows

// Adapted from homebrew-conven; see LICENSE.conven.
package selector

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/leo1394/homebrew-janus/internal/terminal"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

var (
	ErrNoCandidates = errors.New("selector: no candidates")
	ErrNotTerminal   = errors.New("selector: input is not a terminal")
)

var servicePrompt = Prompt{
	Title:                "Select local services",
	ConfirmationLabel:    "Convening local services",
	EmptySelectionNotice: "Select at least one service before confirming.",
}

const (
	selectorEnterScreen    = "\x1b[?1049h\x1b[?25l\x1b[2J\x1b[H"
	selectorLeaveScreen    = "\x1b[0m\x1b[?1049l\x1b[?25h"
)


func Select(ctx context.Context, in *os.File, out io.Writer, candidates []Candidate) (names []string, confirmed bool, err error) {
	selected, confirmed, err := selectCandidates(ctx, in, out, servicePrompt, selectionMany, candidates)
	if err != nil || !confirmed {
		return nil, confirmed, err
	}
	names = make([]string, 0, len(selected))
	for _, candidate := range selected {
		names = append(names, candidate.Name)
	}
	return names, true, nil
}

func SelectMany(ctx context.Context, in *os.File, out io.Writer, prompt Prompt, candidates []Candidate) ([]Candidate, bool, error) {
	return selectCandidates(ctx, in, out, prompt, selectionMany, candidates)
}

func SelectOne(ctx context.Context, in *os.File, out io.Writer, prompt Prompt, candidates []Candidate) (Candidate, bool, error) {
	selected, confirmed, err := selectCandidates(ctx, in, out, prompt, selectionOne, candidates)
	if err != nil || !confirmed {
		return Candidate{}, confirmed, err
	}
	if len(selected) != 1 {
		return Candidate{}, false, errors.New("selector: single selection did not produce exactly one candidate")
	}
	return selected[0], true, nil
}

func selectCandidates(ctx context.Context, in *os.File, out io.Writer, prompt Prompt, cardinality selectionCardinality, candidates []Candidate) (selected []Candidate, confirmed bool, err error) {
	return runPicker(ctx, in, out, newPickerStateWithOptions(candidates, prompt, cardinality))
}

func SelectAction(ctx context.Context, in *os.File, out io.Writer, prompt Prompt, candidates []Candidate, actions []Action) ([]Candidate, rune, error) {
	state := newPickerStateWithOptions(candidates, prompt, selectionMany)
	state.actions = actions
	for i, candidate := range candidates {
		state.selected[i] = candidate.Checked && !candidate.Disabled
	}
	selected, ok, err := runPicker(ctx, in, out, state)
	if !ok || err != nil {
		return nil, 0, err
	}
	return selected, state.action.Key, nil
}

func runPicker(ctx context.Context, in *os.File, out io.Writer, state *pickerState) (selected []Candidate, confirmed bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if in == nil {
		return nil, false, ErrNotTerminal
	}
	if out == nil {
		return nil, false, errors.New("selector: output is nil")
	}
	if len(state.candidates) == 0 {
		return nil, false, ErrNoCandidates
	}

	fd := int(in.Fd())
	if !term.IsTerminal(fd) {
		return nil, false, ErrNotTerminal
	}
	outputFile, outputIsFile := out.(*os.File)
	if !outputIsFile || !term.IsTerminal(int(outputFile.Fd())) {
		return nil, false, ErrNotTerminal
	}

	restoreInputSource := selectorInputSource()
	defer restoreInputSource()

	previousState, rawErr := term.MakeRaw(fd)
	if rawErr != nil {
		return nil, false, fmt.Errorf("selector: enable raw terminal input: %w", rawErr)
	}
	defer func() {
		restoreErr := term.Restore(fd, previousState)
		if restoreErr != nil {
			selected = nil
			confirmed = false
			err = errors.Join(err, fmt.Errorf("selector: restore terminal: %w", restoreErr))
		}
	}()
	screenActive := false
	defer func() {
		if screenActive {
			if _, leaveErr := io.WriteString(out, selectorLeaveScreen); leaveErr != nil {
				selected = nil
				confirmed = false
				err = errors.Join(err, fmt.Errorf("selector: leave alternate screen: %w", leaveErr))
			}
		}
	}()
	screenActive = true
	if _, err := io.WriteString(out, selectorEnterScreen); err != nil {
		return nil, false, fmt.Errorf("selector: enter alternate screen: %w", err)
	}

	reader := bufio.NewReader(in)
	for {
		width, height := terminalSize(fd)
		if renderErr := render(out, state, width, height); renderErr != nil {
			return nil, false, renderErr
		}

		input, readErr := readKeyContext(ctx, reader, fd)
		if readErr != nil {
			return nil, false, fmt.Errorf("selector: read input: %w", readErr)
		}
		state.handle(input)

		switch state.mode {
		case modeConfirming:
			if len(state.actions) > 0 {
				continue
			}
			fallthrough
		case modeConfirmed:
			if _, err := io.WriteString(out, selectorLeaveScreen); err != nil {
				return nil, false, fmt.Errorf("selector: leave alternate screen: %w", err)
			}
			screenActive = false
			return state.selectedCandidates(), true, nil
		case modeCancelled:
			return nil, false, nil
		}
	}
}

func readKeyContext(ctx context.Context, reader *bufio.Reader, fd int) (key, error) {
	for {
		if err := ctx.Err(); err != nil {
			return key{}, err
		}
		ready, err := waitForInput(reader, fd, 100*time.Millisecond)
		if err != nil {
			return key{}, err
		}
		if ready {
			return readKey(reader, fd)
		}
	}
}

func terminalSize(fd int) (int, int) {
	width, height, err := term.GetSize(fd)
	if err != nil || width < 20 || height < 8 {
		return 100, 24
	}
	return width, height
}

func render(out io.Writer, state *pickerState, width int, height int) error {
	if _, err := io.WriteString(out, "\x1b[2J\x1b[H"); err != nil {
		return fmt.Errorf("selector: render: %w", err)
	}

	return renderPicker(out, state, width, height)
}

func renderPicker(out io.Writer, state *pickerState, width int, height int) error {
	style := terminal.New(out)
	searchLine := ""
	if state.search != nil {
		query := state.search.query
		if limit := max(0, width-3); len(query) > limit {
			query = query[len(query)-limit:]
		}
		searchLine = "/" + string(query) + "▏"
	}
	if _, err := fmt.Fprintf(out, "%s\r\n%s\r\n", state.prompt.Title, searchLine); err != nil {
		return fmt.Errorf("selector: render: %w", err)
	}

	rowLimit := height - 7
	if rowLimit < 1 {
		rowLimit = 1
	}
	start := 0
	if state.cursor >= rowLimit {
		start = state.cursor - rowLimit + 1
	}
	if start+rowLimit > len(state.candidates) {
		start = len(state.candidates) - rowLimit
		if start < 0 {
			start = 0
		}
	}
	end := start + rowLimit
	if end > len(state.candidates) {
		end = len(state.candidates)
	}

	for index := start; index < end; index++ {
		candidate := state.candidates[index]
		cursor := " "
		if index == state.cursor {
			cursor = ">"
		}
		mark := " "
		if candidate.Disabled { mark = "-" }
		if state.selected[index] {
			mark = "✔︎"
		}
		metadata := candidateMetadata(candidate)
		name := candidate.Name
		if candidate.ShowAvailability { name = "● " + name }
		line := fmt.Sprintf("%s [%s] %s", cursor, mark, name)
		if metadata != "" {
			line += "  " + metadata
		}
		if candidate.Disabled && candidate.DisabledReason != "" {
			line = style.Failure(clip(line, width))
		} else if state.selected[index] {
			if candidate.Tag != "" {
				line += " · " + candidate.Tag
			}
			line = clip(line, width)
			line = style.Selection(line, index == state.cursor)
		} else if index == state.cursor {
			if candidate.Tag != "" { line += " · " + candidate.Tag }
			line = style.Focus(clip(line, width))
		} else {
			line = renderUnselectedCandidateLine(style, line, candidate.Tag, width)
			if candidate.ShowAvailability {
				dot := style.Success("●")
				if candidate.Disabled { dot = style.Warning("●") }
				line = strings.Replace(line, "●", dot, 1)
			}
		}
		if _, err := fmt.Fprintf(out, "%s\r\n", line); err != nil {
			return fmt.Errorf("selector: render: %w", err)
		}
	}

	selectedCount := style.Success(fmt.Sprintf("%d", state.selectedCount()))
	status := fmt.Sprintf("Showing %d-%d of %d · selected %s", start+1, end, len(state.candidates), selectedCount)
	if state.search != nil {
		status = fmt.Sprintf("Matches %d/%d · showing %d-%d", len(state.candidates), len(state.search.all), start+1, end)
		if len(state.candidates) == 0 {
			status = "No matches"
		}
	}
	if _, err := fmt.Fprintf(out, "\r\n%s\r\n", status); err != nil {
		return fmt.Errorf("selector: render: %w", err)
	}
	controls := "[f/Space|A] selection · [Enter] confirm · [q/Esc] quit\r\n"
	if state.cardinality == selectionOne {
		controls = "[f/Space] selection · [Enter] confirm · [q/Esc] quit\r\n"
		if state.prompt.Searchable {
			controls = "[/] search · " + controls
		}
		if state.search != nil {
			controls = "[↑/↓] move · [Enter] choose · [Backspace] edit · [Esc] clear search\r\n"
		}
	}
	if len(state.actions) > 0 {
		controls = "[Space] select · [A] all"
		for _, action := range state.actions {
			controls += fmt.Sprintf(" · [%c] %s", action.Key, action.Label)
		}
		controls += " · [q/Esc] quit\r\n"
		if state.mode == modeConfirming {
			controls = style.Warning(fmt.Sprintf("%s %d selected? [y/N] (Enter to submit) ", state.action.Label, state.selectedCount())) + string(state.confirmation) + "\r\n"
		}
	}
	if _, err := io.WriteString(out, controls); err != nil {
		return fmt.Errorf("selector: render: %w", err)
	}
	if state.notice != "" {
		notice := style.Failure(state.notice)
		if strings.HasPrefix(state.notice, "Warning: ") { notice = style.Warning(state.notice) }
		if _, err := fmt.Fprintf(out, "%s\r\n", notice); err != nil {
			return fmt.Errorf("selector: render: %w", err)
		}
	}
	return nil
}

func candidateMetadata(candidate Candidate) string {
	parts := make([]string, 0, 2)
	if candidate.Path != "" {
		parts = append(parts, candidate.Path)
	}
	if candidate.Detail != "" {
		parts = append(parts, candidate.Detail)
	}
	return strings.Join(parts, " · ")
}

func renderUnselectedCandidateLine(style terminal.Style, line string, tag string, width int) string {
	if tag == "" {
		return clip(line, width)
	}
	suffix := " · " + tag
	baseWidth := width - utf8.RuneCountInString(suffix)
	if baseWidth < 2 {
		return clip(line+suffix, width)
	}
	return clip(line, baseWidth) + " · " + style.Warning(tag)
}

func clip(value string, width int) string {
	if width < 2 || utf8.RuneCountInString(value) <= width {
		return value
	}
	runes := []rune(value)
	return string(runes[:width-1]) + "…"
}

func readKey(reader *bufio.Reader, fd int) (key, error) {
	value, err := reader.ReadByte()
	if err != nil {
		return key{}, err
	}

	switch value {
	case '\r', '\n':
		return key{kind: keyEnter}, nil
	case 0x03, 0x1b:
		if value == 0x1b {
			return readEscapeSequence(reader, fd)
		}
		return key{kind: keyEscape, rune: 0x03}, nil
	case 0x08, 0x7f:
		return key{kind: keyBackspace}, nil
	}

	if value < utf8.RuneSelf {
		return key{kind: keyRune, rune: rune(value)}, nil
	}
	if err := reader.UnreadByte(); err != nil {
		return key{}, err
	}
	decoded, _, err := reader.ReadRune()
	if err != nil {
		return key{}, err
	}
	return key{kind: keyRune, rune: decoded}, nil
}

func readEscapeSequence(reader *bufio.Reader, fd int) (key, error) {
	ready, err := waitForInput(reader, fd, 30*time.Millisecond)
	if err != nil {
		return key{}, err
	}
	if !ready {
		return key{kind: keyEscape}, nil
	}
	prefix, err := reader.ReadByte()
	if err != nil {
		return key{}, err
	}
	if prefix != '[' && prefix != 'O' {
		return key{kind: keyEscape}, nil
	}
	ready, err = waitForInput(reader, fd, 30*time.Millisecond)
	if err != nil {
		return key{}, err
	}
	if !ready {
		return key{kind: keyEscape}, nil
	}
	direction, err := reader.ReadByte()
	if err != nil {
		return key{}, err
	}
	switch direction {
	case 'A':
		return key{kind: keyUp}, nil
	case 'B':
		return key{kind: keyDown}, nil
	default:
		return key{kind: keyEscape}, nil
	}
}

func waitForInput(reader *bufio.Reader, fd int, timeout time.Duration) (bool, error) {
	if reader.Buffered() > 0 {
		return true, nil
	}
	if fd < 0 {
		return false, nil
	}

	descriptors := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for {
		count, err := unix.Poll(descriptors, int(timeout/time.Millisecond))
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return false, err
		}
		if count == 0 {
			return false, nil
		}
		if descriptors[0].Revents&unix.POLLNVAL != 0 {
			return false, errors.New("selector: terminal input descriptor is invalid")
		}
		return descriptors[0].Revents&(unix.POLLIN|unix.POLLHUP) != 0, nil
	}
}
