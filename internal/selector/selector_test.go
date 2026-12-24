//go:build !windows

package selector

import (
	"bytes"
	"strings"
	"testing"
)

func TestActionConfirmationWaitsForEnter(t *testing.T) {
	state := newPickerState([]Candidate{{Name:"agent"}})
	state.actions = []Action{{Key:'d', Label:"delete", Confirm:true}}
	state.selected[0] = true
	for _, cancel := range []key{{kind:keyEnter}, {kind:keyEscape}} {
		state.handle(key{kind:keyRune, rune:'d'})
		state.handle(cancel)
		if state.mode != modePicking || !state.selected[0] { t.Fatal("cancel changed selection") }
	}
	state.handle(key{kind:keyRune, rune:'d'})
	state.handle(key{kind:keyRune, rune:'n'})
	state.handle(key{kind:keyBackspace})
	state.handle(key{kind:keyRune, rune:'Y'})
	if state.mode != modeConfirming || string(state.confirmation) != "Y" { t.Fatal("choice unavailable for review") }
	state.handle(key{kind:keyEnter})
	if state.mode != modeConfirmed { t.Fatal("explicit confirmation lost") }
}

func TestApplicationSearchFiltersAndConfirmsOriginalCandidate(t *testing.T) {
	apps := []Candidate{
		{Name:"com.example.other", Path:"0", Detail:"janus"},
		{Name:"dev.janus.demo", Path:"1"},
		{Name:"dev.test", Path:"2"},
		{Name:"com.Janus.jkfq", Path:"3"},
	}
	state := newSinglePickerState(apps, Prompt{Title:"Select application", Searchable:true})
	renderList := func() string {
		t.Helper()
		var output bytes.Buffer
		if err := renderPicker(&output, state, 100, 24); err != nil { t.Fatal(err) }
		return output.String()
	}
	if !strings.Contains(renderList(), "[/] search") { t.Fatal("missing shortcut") }
	state.handle(key{kind:keyRune, rune:' '})
	for _, r := range "/JANUS" { state.handle(key{kind:keyRune, rune:r}) }
	view := renderList()
	if !strings.Contains(view, "/JANUS") || !strings.Contains(view, "Matches 2/4") || strings.Contains(view, "example.other") {
		t.Fatalf("wrong filtered view: %q", view)
	}
	for _, r := range ".jkfqx" { state.handle(key{kind:keyRune, rune:r}) }
	state.handle(key{kind:keyDown})
	state.handle(key{kind:keyEnter})
	if state.mode != modePicking || state.selectedCount() != 0 || !strings.Contains(renderList(), "No matches") {
		t.Fatal("empty search submitted a hidden selection")
	}
	state.handle(key{kind:keyBackspace})
	if len(state.candidates) != 1 || state.candidates[0].Path != "3" { t.Fatal("backspace or literal shortcut keys failed") }
	for range ".jkfq" { state.handle(key{kind:keyBackspace}) }
	state.handle(key{kind:keyDown})
	state.handle(key{kind:keyEnter})
	chosen := state.selectedCandidates()
	if state.mode != modeConfirming || len(chosen) != 1 || chosen[0] != apps[3] { t.Fatal("filtered index mapped to the wrong application") }
}

func TestApplicationSearchEscapeAndOptIn(t *testing.T) {
	apps := []Candidate{{Name:"dev.demo", Disabled:true}, {Name:"dev.sample"}}
	state := newSinglePickerState(apps, Prompt{Searchable:true})
	state.handle(key{kind:keyDown})
	state.handle(key{kind:keyRune, rune:' '})
	for _, r := range "/demo" { state.handle(key{kind:keyRune, rune:r}) }
	state.handle(key{kind:keyEnter})
	if state.mode != modePicking || state.selectedCount() != 0 { t.Fatal("disabled app accepted") }
	state.handle(key{kind:keyEscape})
	if state.mode != modePicking || state.search != nil || len(state.candidates) != 2 || state.cursor != 1 || !state.selected[1] {
		t.Fatal("escape did not restore the original list, cursor and selection")
	}
	state.handle(key{kind:keyEscape})
	if state.mode != modeCancelled { t.Fatal("second escape did not cancel") }
	other := newSinglePickerState(apps, Prompt{Title:"Select database"})
	other.handle(key{kind:keyRune, rune:'/'})
	if other.search != nil { t.Fatal("unexpected search on another selector") }
}

func TestConvenKeysAndLayout(t *testing.T) {
	state := newSinglePickerState([]Candidate{{Name:"Phone", Path:"serial-1", Detail:"android"}, {Name:"Builder", Path:"terminal:2", Detail:"terminal · alice@host:22"}}, Prompt{Title:"Select device", EmptySelectionNotice:"Select one device before confirming."})
	state.handle(key{kind:keyEnter})
	if state.mode != modePicking || state.notice == "" { t.Fatal("empty selection accepted") }
	state.handle(key{kind:keyRune, rune:'f'})
	state.handle(key{kind:keyRune, rune:'j'})
	var output bytes.Buffer
	if err := renderPicker(&output, state, 120, 24); err != nil { t.Fatal(err) }
	for _, text := range []string{"Select device\r\n\r\n", "  [✔︎] Phone  serial-1 · android", "> [ ] Builder  terminal:2 · terminal · alice@host:22", "Showing 1-2 of 2 · selected 1", "[f/Space] selection · [Enter] confirm · [q/Esc] quit"} {
		if !strings.Contains(output.String(), text) { t.Fatalf("missing %q in %q",text,output.String()) }
	}
	state.handle(key{kind:keyRune, rune:'F'})
	if state.selected[0] || !state.selected[1] || state.cursor != 0 { t.Fatal("single selection or circular movement changed") }
	state.handle(key{kind:keyEnter})
	if state.mode != modeConfirming || state.selectedCandidates()[0].Path != "terminal:2" { t.Fatal("Enter did not submit selected device") }
}

func TestInstallMultiSelectionUsesConvenKeys(t *testing.T) {
	state := newPickerStateWithOptions([]Candidate{{Name:"Android", Path:"a"}, {Name:"iPhone", Path:"b"}}, Prompt{Title:"Select devices to install"}, selectionMany)
	state.handle(key{kind:keyRune, rune:'F'})
	state.handle(key{kind:keyRune, rune:'f'})
	if state.selectedCount() != 2 { t.Fatal("multi-selection did not preserve both devices") }
	var output bytes.Buffer
	if err := renderPicker(&output, state, 120, 24); err != nil { t.Fatal(err) }
	if !strings.Contains(output.String(), "[f/Space|A] selection") { t.Fatal("missing multi-select controls") }
	state.handle(key{kind:keyEnter})
	if state.mode != modeConfirming || len(state.selectedCandidates()) != 2 { t.Fatal("selection not submitted") }
}

func TestDisabledDevicesCannotBeSelectedIndividuallyOrWithSelectAll(t *testing.T) {
	state := newPickerStateWithOptions([]Candidate{{Name:"Offline", Disabled:true}, {Name:"Online"}, {Name:"iPhone"}}, Prompt{}, selectionMany)
	state.handle(key{kind:keyRune, rune:'f'})
	if state.selectedCount() != 0 || state.notice == "" { t.Fatal("disabled device selected") }
	state.handle(key{kind:keyRune, rune:'A'})
	if state.selected[0] || state.selectedCount() != 2 { t.Fatal("select all included disabled device") }
	state.handle(key{kind:keyRune, rune:'A'})
	if state.selectedCount() != 0 { t.Fatal("deselect all failed") }
}

func TestSpaceTogglesSelection(t *testing.T) {
	state := newSinglePickerState([]Candidate{{Name:"Online"}, {Name:"Offline", Disabled:true}}, Prompt{})
	state.handle(key{kind:keyRune, rune:' '})
	if state.selectedCount() != 1 { t.Fatal("space did not select") }
	state.handle(key{kind:keyRune, rune:' '})
	if state.selectedCount() != 0 { t.Fatal("space did not deselect") }
	state.handle(key{kind:keyDown})
	state.handle(key{kind:keyRune, rune:' '})
	if state.selectedCount() != 0 { t.Fatal("space selected unavailable device") }
}

func TestCircularNavigationAndViewport(t *testing.T) {
	for _,cardinality := range []selectionCardinality{selectionOne, selectionMany} {
		state := newPickerStateWithOptions([]Candidate{{Name:"First"}, {Name:"Middle"}, {Name:"Last", Disabled:true}}, Prompt{}, cardinality)
		state.handle(key{kind:keyRune, rune:'f'})
		state.handle(key{kind:keyUp})
		if state.cursor != 2 || !state.selected[0] { t.Fatal("up did not wrap or changed selection") }
		state.handle(key{kind:keyRune, rune:'f'})
		if state.selected[2] || state.notice == "" { t.Fatal("wrapped disabled candidate became selectable") }
		var output bytes.Buffer
		if err := renderPicker(&output, state, 80, 8); err != nil { t.Fatal(err) }
		if !strings.Contains(output.String(), "> [-] Last") || !strings.Contains(output.String(), "Showing 3-3 of 3") { t.Fatal("viewport did not follow wrapped cursor",output.String()) }
		state.handle(key{kind:keyDown})
		if state.cursor != 0 || state.notice != "" { t.Fatal("down did not wrap or clear notice") }
		output.Reset()
		if err := renderPicker(&output, state, 80, 8); err != nil { t.Fatal(err) }
		if !strings.Contains(output.String(), "Showing 1-1 of 3") { t.Fatal("viewport did not return to first item") }
		state.handle(key{kind:keyRune, rune:'k'})
		state.handle(key{kind:keyRune, rune:'j'})
		if state.cursor != 0 { t.Fatal("j/k did not use circular navigation") }
	}
	for _,candidates := range [][]Candidate{nil, {{Name:"Only"}}} {
		state := newPickerState(candidates)
		state.handle(key{kind:keyUp}); state.handle(key{kind:keyDown})
		if state.cursor != 0 { t.Fatal("empty/single candidate cursor changed") }
	}
}
