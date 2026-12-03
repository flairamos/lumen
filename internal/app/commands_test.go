package app

import (
	"strings"
	"testing"

	"gioui.org/io/key"
)

func TestParseKeyChord(t *testing.T) {
	cases := []struct {
		in   string
		text string
		name key.Name
		mods key.Modifiers
	}{
		{"Ctrl+S", "Ctrl+S", "S", key.ModCtrl},
		{"Shift+Alt+F", "Alt+Shift+F", "F", key.ModAlt | key.ModShift},
		{"Ctrl+Shift+[", "Ctrl+Shift+[", "[", key.ModCtrl | key.ModShift},
		{"F12", "F12", "F12", 0},
		{"Space", "Space", key.NameSpace, 0},
		{"Enter", "Enter", key.NameEnter, 0},
	}
	for _, tc := range cases {
		chord, ok := parseKeyChord(tc.in)
		if !ok {
			t.Fatalf("parseKeyChord(%q) failed", tc.in)
		}
		if chord.text != tc.text || chord.name != tc.name || chord.mods != tc.mods {
			t.Errorf("parseKeyChord(%q) = %q/%q/%v, want %q/%q/%v",
				tc.in, chord.text, chord.name, chord.mods, tc.text, tc.name, tc.mods)
		}
	}
	for _, bad := range []string{"", "Ctrl", "Ctrl+", "Hyper+X"} {
		if _, ok := parseKeyChord(bad); ok {
			t.Errorf("parseKeyChord(%q) should fail", bad)
		}
	}
}

func TestEventChordCandidatesMapShiftedBracket(t *testing.T) {
	ke := key.Event{Name: "{", Modifiers: key.ModCtrl | key.ModShift}
	got := eventChordCandidates(ke)
	want := map[string]bool{"Ctrl+Shift+{": true, "Ctrl+Shift+[": true}
	for _, chord := range got {
		delete(want, chord)
	}
	if len(want) != 0 {
		t.Fatalf("missing chords %v; got %v", want, got)
	}
}

func TestKeymapOverrideReplacesDefaultsAndUnbinds(t *testing.T) {
	a := &App{settings: Settings{Keybindings: map[string]string{
		"file.save":    "Ctrl+Shift+S",
		"file.saveAll": "",
	}}}
	a.cmds = newCommandRegistry()
	_ = a.cmds.add(Command{ID: "file.save", Keys: []string{"Ctrl+S"}})
	_ = a.cmds.add(Command{ID: "file.saveAll", Keys: []string{"Ctrl+Alt+S"}})
	a.rebuildKeymap()

	if got := a.keymap.byKey["Ctrl+Shift+S"]; got != "file.save" {
		t.Errorf("override chord maps to %q, want file.save", got)
	}
	if _, ok := a.keymap.byKey["Ctrl+S"]; ok {
		t.Error("overridden default Ctrl+S is still bound")
	}
	if _, ok := a.keymap.byKey["Ctrl+Alt+S"]; ok {
		t.Error("empty override should unbind the command")
	}
}

func TestBuiltinKeymapUsesExactModifiers(t *testing.T) {
	a := &App{settings: defaultSettings()}
	a.initCommands()
	if got := a.keymap.byKey["Ctrl+S"]; got != "file.save" {
		t.Errorf("Ctrl+S -> %q, want file.save", got)
	}
	if got := a.keymap.byKey["Ctrl+Alt+S"]; got != "file.saveAll" {
		t.Errorf("Ctrl+Alt+S -> %q, want file.saveAll", got)
	}
	if got := a.keymap.byKey["Ctrl+Alt+K"]; got != "view.keys" {
		t.Errorf("Ctrl+Alt+K -> %q, want view.keys", got)
	}
	// Regression: ModShortcutAlt is Ctrl on Windows, so the old filter made
	// Ctrl+K open the shortcut list. Exact matching keeps Ctrl+K unbound.
	if _, ok := a.keymap.byKey["Ctrl+K"]; ok {
		t.Error("Ctrl+K must not be bound to the shortcut list")
	}
	if _, ok := a.keymap.byKey["Ctrl+Q"]; ok {
		t.Error("Ctrl+Q must not alias the Ctrl+Shift+Q quality check")
	}
}

func TestRegisterCommandRejectsDuplicateID(t *testing.T) {
	a := &App{settings: defaultSettings()}
	if err := a.RegisterCommand(Command{ID: "test.one", Run: func() {}}); err != nil {
		t.Fatalf("first registration: %v", err)
	}
	if err := a.RegisterCommand(Command{ID: "test.one", Run: func() {}}); err == nil {
		t.Fatal("duplicate command id was accepted")
	}
}

func TestEventChordTextPrefersBasePunctuation(t *testing.T) {
	ke := key.Event{Name: "{", Modifiers: key.ModCtrl | key.ModShift}
	if got := eventChordText(ke); got != "Ctrl+Shift+[" {
		t.Fatalf("eventChordText = %q, want Ctrl+Shift+[", got)
	}
}

func TestKeyHelpGroupsCarryCommandIDs(t *testing.T) {
	a := &App{settings: defaultSettings()}
	a.initCommands()
	found := ""
	for _, group := range a.keyHelpGroups() {
		for _, row := range group.Rows {
			if row.ID == "file.save" {
				found = row.Keys
			}
		}
	}
	if found != "Ctrl+S" {
		t.Fatalf("file.save row keys = %q, want Ctrl+S", found)
	}
}

func TestEffectiveKeysAreSorted(t *testing.T) {
	a := &App{settings: defaultSettings()}
	if err := a.RegisterCommand(Command{ID: "test.multi", Keys: []string{"F9", "Ctrl+9"}}); err != nil {
		t.Fatal(err)
	}
	keys := a.effectiveKeys("test.multi")
	if len(keys) != 2 || keys[0] != "Ctrl+9" || keys[1] != "F9" {
		t.Fatalf("effectiveKeys = %v, want [Ctrl+9 F9]", keys)
	}
}

func TestCommandSearchDoesNotToggleOnRepeat(t *testing.T) {
	a := newHeadlessApp()
	a.commandSearch()
	if !a.showSidebar || a.sidebarTab != 1 {
		t.Fatalf("first search: sidebar=%v tab=%d", a.showSidebar, a.sidebarTab)
	}
	// Auto-repeat sends the shortcut again before key-up. The sidebar must stay
	// open instead of toggling closed on the second invocation.
	a.commandSearch()
	if !a.showSidebar || a.sidebarTab != 1 {
		t.Fatalf("repeated search: sidebar=%v tab=%d", a.showSidebar, a.sidebarTab)
	}
}

func TestParseKeyChordPlus(t *testing.T) {
	for _, s := range []string{"Ctrl++", "Ctrl+plus", "Ctrl+Shift++"} {
		chord, ok := parseKeyChord(s)
		if !ok || chord.name != "+" {
			t.Errorf("parseKeyChord(%q) = (%v,%v), want plus key", s, chord, ok)
		}
		if !strings.Contains(chord.text, "+") {
			t.Errorf("parseKeyChord(%q).text = %q", s, chord.text)
		}
	}
}
