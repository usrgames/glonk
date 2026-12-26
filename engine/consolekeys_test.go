package engine

import (
	"slices"
	"testing"
	"unicode/utf16"
	"unsafe"
)

// down is the record of a key that goes down and types c, as the console hands over what is typed and
// what a terminal answers.
func down(c uint16, repeat uint16) consoleRecord {
	return consoleRecord{kind: consoleKey, down: 1, repeat: repeat, char: c}
}

// typed is s as the console hands it over: a record for each unit of UTF-16.
func typed(s string) []consoleRecord {
	var records []consoleRecord
	for _, c := range utf16.Encode([]rune(s)) {
		records = append(records, down(c, 1))
	}
	return records
}

func TestConsoleTextIsWhatTheRecordsTyped(t *testing.T) {
	altUp := consoleRecord{kind: consoleKey, key: consoleKeyAlt, repeat: 1, char: 'é'}
	for _, tt := range []struct {
		name    string
		records []consoleRecord
		want    string
	}{
		{"letters", typed("wasd"), "wasd"},
		{"an answer to the probe", typed("\x1b[?0u\x1b[?61;4c"), "\x1b[?0u\x1b[?61;4c"},
		{"Ctrl+Z and what comes after it", typed("\x1ab"), "\x1ab"},
		{"beyond ASCII, and beyond one unit", typed("é世🎮"), "é世🎮"},
		{"one record for a key held", []consoleRecord{down('w', 3)}, "www"},
		{"one record for two equal digits of an answer", slices.Concat(typed("\x1b["), []consoleRecord{down('1', 2)}, typed("~")), "\x1b[11~"},
		{"Alt and a number, typed as Alt is let go", []consoleRecord{altUp}, "é"},
		{"another key let go", []consoleRecord{down('a', 1), {kind: consoleKey, key: 'A', repeat: 1, char: 'a'}}, "a"},
		{"a key that types nothing", []consoleRecord{{kind: consoleKey, down: 1, repeat: 1, key: consoleKeyAlt}}, ""},
		{"the mouse, the window and the focus", []consoleRecord{{kind: 2, down: 1, repeat: 1, char: 'x'}, {kind: 4, down: 1, repeat: 1, char: 'x'}, {kind: 16, down: 1, repeat: 1, char: 'x'}}, ""},
		{"a first half alone", []consoleRecord{down(0xd83c, 1), down('a', 1)}, "a"},
		{"a second half alone", []consoleRecord{down(0xdfae, 1), down('a', 1)}, "a"},
		{"a second half twice", []consoleRecord{down(0xd83c, 1), down(0xdfae, 1), down(0xdfae, 1)}, "🎮"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var text consoleText
			if got := string(text.read(tt.records)); got != tt.want {
				t.Errorf("wanted %q, got %q", tt.want, got)
			}
		})
	}
}

func TestConsoleTextJoinsACharacterSplitOverTwoReads(t *testing.T) {
	var text consoleText
	records := typed("a🎮b")
	first, second := string(text.read(records[:2])), string(text.read(records[2:]))
	if first != "a" || second != "🎮b" {
		t.Errorf("wanted %q and then %q, got %q and then %q", "a", "🎮b", first, second)
	}
}

// Windows writes the records, so their layout is not Go's to choose.
func TestConsoleRecordIsLaidOutAsWindowsHasIt(t *testing.T) {
	var r consoleRecord
	got := [...]uintptr{unsafe.Sizeof(r), unsafe.Offsetof(r.down), unsafe.Offsetof(r.repeat), unsafe.Offsetof(r.key), unsafe.Offsetof(r.char)}
	if want := [...]uintptr{20, 4, 8, 10, 14}; got != want {
		t.Errorf("wanted a record of %v bytes and offsets, got %v", want, got)
	}
}
