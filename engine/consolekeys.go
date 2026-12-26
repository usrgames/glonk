package engine

import (
	"unicode/utf16"
	"unicode/utf8"
)

// consoleRecord is one record of a Windows console's input, an INPUT_RECORD, laid out as the
// KEY_EVENT_RECORD it holds when kind is consoleKey. The others are not read. This is not in
// tty_windows.go so that it is tested on every system.
type consoleRecord struct {
	kind   uint16
	_      uint16
	down   int32
	repeat uint16 // how many times this one record stands for
	key    uint16
	_      uint16 // the scan code
	char   uint16 // one unit of UTF-16, or 0
	_      uint32 // the modifiers
}

const (
	consoleKey    = 0x01 // KEY_EVENT
	consoleKeyAlt = 0x12 // VK_MENU
)

// consoleText turns the records of a console into the bytes a terminal sends elsewhere. In the mode that
// raw mode puts the console in, a key and an answer of the terminal's both come as those characters, a
// record for each unit of UTF-16. half is the first half of a character that takes two, whose second half
// may only come with the next read.
type consoleText struct{ half rune }

// read returns what records typed, in UTF-8. Half a character without the other half is dropped.
func (t *consoleText) read(records []consoleRecord) []byte {
	var b []byte
	for _, r := range records {
		// A character comes with the key that goes down, but for one typed as Alt and its number, as
		// some pastes are: that one comes with Alt when it is let go.
		if r.kind != consoleKey || r.char == 0 || (r.down == 0 && r.key != consoleKeyAlt) {
			continue
		}
		for range r.repeat {
			c, half := rune(r.char), t.half
			t.half = 0
			if whole := utf16.DecodeRune(half, c); whole != utf8.RuneError {
				b = utf8.AppendRune(b, whole)
			} else if utf16.IsSurrogate(c) {
				t.half = c
			} else {
				b = utf8.AppendRune(b, c)
			}
		}
	}
	return b
}
