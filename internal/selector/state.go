// Adapted from homebrew-conven; see LICENSE.conven.
package selector

import (
	"strings"
	"unicode"
)

type Candidate struct {
	Name   string
	Path   string
	Detail string
	Tag    string
	ShowAvailability bool
	Checked bool
	Disabled bool
	DisabledReason string
}

type Prompt struct {
	Title                string
	ConfirmationLabel    string
	EmptySelectionNotice string
	Searchable           bool
}

type Action struct {
	Key     rune
	Label   string
	Confirm bool
}

type pickerMode uint8

const (
	modePicking pickerMode = iota
	modeConfirming
	modeConfirmed
	modeCancelled
)

type keyKind uint8

const (
	keyRune keyKind = iota
	keyUp
	keyDown
	keyEnter
	keyEscape
	keyBackspace
)

type key struct {
	kind keyKind
	rune rune
}

type selectionCardinality uint8

const (
	selectionMany selectionCardinality = iota
	selectionOne
)

type pickerState struct {
	actions      []Action
	action       Action
	candidates   []Candidate
	cursor       int
	selected     []bool
	mode         pickerMode
	confirmation []rune
	notice       string
	prompt       Prompt
	cardinality  selectionCardinality
	search       *pickerSearch
}

type pickerSearch struct {
	all      []Candidate
	selected []bool
	cursor   int
	query    []rune
}

func newPickerState(candidates []Candidate) *pickerState {
	return newPickerStateWithOptions(candidates, servicePrompt, selectionMany)
}

func newSinglePickerState(candidates []Candidate, prompt Prompt) *pickerState {
	return newPickerStateWithOptions(candidates, prompt, selectionOne)
}

func newPickerStateWithOptions(candidates []Candidate, prompt Prompt, cardinality selectionCardinality) *pickerState {
	return &pickerState{
		candidates:  candidates,
		selected:    make([]bool, len(candidates)),
		mode:        modePicking,
		prompt:      prompt,
		cardinality: cardinality,
	}
}

func (s *pickerState) handle(input key) {
	if len(s.actions) > 0 && s.handleAction(input) {
		return
	}
	if s.mode == modeConfirming {
		s.handleConfirmation(input)
		return
	}
	if s.mode != modePicking {
		return
	}
	if s.search != nil {
		s.handleSearch(input)
		return
	}

	switch input.kind {
	case keyUp:
		s.move(-1)
	case keyDown:
		s.move(1)
	case keyEnter:
		if s.selectedCount() == 0 {
			s.notice = s.prompt.EmptySelectionNotice
			return
		}
		s.mode = modeConfirming
		s.notice = ""
	case keyEscape:
		s.mode = modeCancelled
	case keyRune:
		s.handlePickerRune(input.rune)
	}
}

func (s *pickerState) handleAction(input key) bool {
	if s.mode == modeConfirming {
		if input.kind == keyEnter && len(s.confirmation) == 0 {
			s.mode = modeCancelled
		} else {
			s.handleConfirmation(input)
		}
		if s.mode == modeCancelled {
			s.mode = modePicking
			s.action = Action{}
			s.confirmation = nil
		}
		return true
	}
	if input.kind == keyEnter {
		s.toggleCurrent()
		return true
	}
	for _, action := range s.actions {
		if input.kind != keyRune || input.rune != action.Key {
			continue
		}
		if action.Confirm && s.selectedCount() == 0 {
			s.notice = s.prompt.EmptySelectionNotice
			return true
		}
		s.notice = ""
		s.action = action
		s.mode = modeConfirmed
		if action.Confirm {
			s.mode = modeConfirming
		}
		return true
	}
	return false
}

func (s *pickerState) handlePickerRune(value rune) {
	switch value {
	case '/':
		if s.prompt.Searchable && s.cardinality == selectionOne {
			s.search = &pickerSearch{all: s.candidates, selected: s.selected, cursor: s.cursor}
			s.candidates = make([]Candidate, 0, len(s.candidates))
			s.selected = make([]bool, len(s.search.all))
			s.filterCandidates()
		}
	case 'j':
		s.move(1)
	case 'k':
		s.move(-1)
	case 'f', ' ':
		s.toggleCurrent()
	case 'F':
		s.toggleCurrent()
		s.move(1)
	case 'A':
		if s.cardinality == selectionMany {
			s.toggleAll()
		}
	case 'q':
		s.mode = modeCancelled
	}
}

func (s *pickerState) handleSearch(input key) {
	search := s.search
	switch input.kind {
	case keyEscape:
		if input.rune == 0x03 {
			s.mode = modeCancelled
			return
		}
		s.candidates, s.selected, s.cursor = search.all, search.selected, search.cursor
		s.search, s.notice = nil, ""
	case keyUp:
		s.move(-1)
	case keyDown:
		s.move(1)
	case keyBackspace:
		if len(search.query) > 0 {
			search.query = search.query[:len(search.query)-1]
			s.filterCandidates()
		}
	case keyRune:
		if unicode.IsPrint(input.rune) && len(search.query) < 256 {
			search.query = append(search.query, input.rune)
			s.filterCandidates()
		}
	case keyEnter:
		s.toggleCurrent()
		if s.selectedCount() == 1 {
			s.mode = modeConfirming
		}
	}
}

func (s *pickerState) filterCandidates() {
	query := strings.ToLower(string(s.search.query))
	s.candidates = s.candidates[:0]
	for _, candidate := range s.search.all {
		if strings.Contains(strings.ToLower(candidate.Name), query) {
			// Keep Path intact so confirming a filtered row returns its original ID.
			s.candidates = append(s.candidates, candidate)
		}
	}
	s.selected = s.selected[:len(s.candidates)]
	s.cursor, s.notice = 0, ""
}

func (s *pickerState) handleConfirmation(input key) {
	switch input.kind {
	case keyEscape:
		s.mode = modeCancelled
	case keyBackspace:
		if len(s.confirmation) > 0 {
			s.confirmation = s.confirmation[:len(s.confirmation)-1]
		}
	case keyEnter:
		answer := string(s.confirmation)
		if asciiEqualFold(answer, "y") || asciiEqualFold(answer, "yes") {
			s.mode = modeConfirmed
			return
		}
		if asciiEqualFold(answer, "n") || asciiEqualFold(answer, "no") {
			s.mode = modeCancelled
			return
		}
		s.confirmation = nil
	case keyRune:
		if len(s.confirmation) < 4 {
			answer := strings.ToLower(string(s.confirmation) + string(input.rune))
			if strings.HasPrefix("yes", answer) || strings.HasPrefix("no", answer) {
				s.confirmation = append(s.confirmation, input.rune)
			} else {
				s.confirmation = append(s.confirmation, '?')
			}
		}
	}
}

func asciiEqualFold(value string, expected string) bool {
	if len(value) != len(expected) {
		return false
	}
	for index := 0; index < len(value); index++ {
		character := value[index]
		if character >= 'A' && character <= 'Z' {
			character += 'a' - 'A'
		}
		if character != expected[index] {
			return false
		}
	}
	return true
}

func (s *pickerState) move(delta int) {
	if len(s.candidates) == 0 {
		return
	}
	next := (s.cursor + delta) % len(s.candidates)
	if next < 0 {
		next += len(s.candidates)
	}
	s.cursor = next
	s.notice = ""
}

func (s *pickerState) toggleCurrent() {
	if len(s.candidates) == 0 {
		return
	}
	if s.candidates[s.cursor].Disabled { s.notice = "Warning: " + s.candidates[s.cursor].Name + " is not connected and cannot be selected."; if s.candidates[s.cursor].DisabledReason!="" { s.notice=s.candidates[s.cursor].DisabledReason }; return }
	wasSelected := s.selected[s.cursor]
	if s.cardinality == selectionOne {
		for index := range s.selected {
			s.selected[index] = false
		}
	}
	s.selected[s.cursor] = !wasSelected
	s.notice = ""
}

func (s *pickerState) toggleAll() {
	available := 0
	for _, candidate := range s.candidates { if !candidate.Disabled { available++ } }
	selectAll := s.selectedCount() != available
	for index := range s.selected {
		s.selected[index] = selectAll && !s.candidates[index].Disabled
	}
	s.notice = ""
}

func (s *pickerState) selectedCount() int {
	count := 0
	for _, selected := range s.selected {
		if selected {
			count++
		}
	}
	return count
}

func (s *pickerState) selectedNames() []string {
	names := make([]string, 0, s.selectedCount())
	for index, selected := range s.selected {
		if selected {
			names = append(names, s.candidates[index].Name)
		}
	}
	return names
}

func (s *pickerState) selectedCandidates() []Candidate {
	candidates := make([]Candidate, 0, s.selectedCount())
	for index, selected := range s.selected {
		if selected {
			candidates = append(candidates, s.candidates[index])
		}
	}
	return candidates
}
