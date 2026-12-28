package content

import (
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Piece is a part of a text that is still being written.
type Piece struct {
	Field Field
	Text  string
}

// StreamReader finds the texts in the AI's JSON while it arrives. A piece can
// end anywhere, also in the middle of a letter or an escape code.
//
// It doesn't check the JSON, so its texts are only for showing progress. What
// is saved always comes from Parse. The zero value is ready to use.
type StreamReader struct {
	open []container

	inString  bool
	isKey     bool
	field     Field // Empty for a string that isn't one of the texts.
	key       []rune
	letter    []byte // The start of a letter that isn't complete yet.
	inEscape  bool
	escape    []byte // The start of an escape code, without the backslash.
	surrogate rune   // The first half of an escaped emoji.
}

// container is an object or list that isn't closed yet.
type container struct {
	list     bool
	afterKey bool
	key      string
}

// Read takes the next piece of JSON and returns the texts in it.
func (r *StreamReader) Read(data []byte) []Piece {
	var pieces []Piece
	var text []rune
	var field Field
	flush := func() {
		if len(text) > 0 {
			pieces = append(pieces, Piece{field, string(text)})
			text = text[:0]
		}
	}
	emit := func(letter rune) {
		switch {
		case r.isKey:
			r.key = append(r.key, letter)
		case r.field != "":
			if r.field != field {
				flush()
				field = r.field
			}
			text = append(text, letter)
		}
	}
	for _, b := range data {
		if r.inString {
			r.readString(b, emit)
		} else {
			r.readStructure(b)
		}
	}
	flush()
	return pieces
}

func (r *StreamReader) readStructure(b byte) {
	switch b {
	case '{', '[':
		r.open = append(r.open, container{list: b == '['})
		return
	}
	if len(r.open) == 0 {
		return
	}
	top := &r.open[len(r.open)-1]
	switch b {
	case '}', ']':
		r.open = r.open[:len(r.open)-1]
	case ':':
		top.afterKey = true
	case ',':
		top.afterKey = false
	case '"':
		r.inString = true
		r.isKey = !top.list && !top.afterKey
		r.field = r.currentField()
		r.key, r.letter = r.key[:0], r.letter[:0]
	}
}

// currentField says which text a value belongs to.
func (r *StreamReader) currentField() Field {
	if len(r.open) > 2 {
		return "" // Before the loop, which would be slow for thousands of levels.
	}
	for _, c := range r.open {
		if c.list {
			return ""
		}
	}
	switch len(r.open) {
	case 1:
		switch r.open[0].key {
		case "sms":
			return FieldSMS
		case "first_name_fallback":
			return FieldFallback
		}
	case 2:
		if r.open[0].key != "email" {
			return ""
		}
		switch r.open[1].key {
		case "subject":
			return FieldSubject
		case "body":
			return FieldBody
		}
	}
	return ""
}

func (r *StreamReader) readString(b byte, emit func(rune)) {
	switch {
	case r.inEscape:
		r.readEscape(b, emit)
	case b == '\\':
		r.inEscape = true
	case b == '"':
		r.endSurrogate(emit)
		r.inString = false
		if r.isKey {
			r.open[len(r.open)-1].key = string(r.key)
		}
	default:
		r.endSurrogate(emit)
		r.letter = append(r.letter, b)
		if utf8.FullRune(r.letter) {
			letter, _ := utf8.DecodeRune(r.letter)
			r.letter = r.letter[:0]
			emit(letter)
		}
	}
}

func (r *StreamReader) readEscape(b byte, emit func(rune)) {
	r.escape = append(r.escape, b)
	if r.escape[0] == 'u' && len(r.escape) < len("u0000") {
		return
	}
	code := string(r.escape)
	r.escape, r.inEscape = r.escape[:0], false

	if code[0] != 'u' {
		r.endSurrogate(emit)
		if i := strings.IndexByte("bfnrt", code[0]); i >= 0 {
			emit(rune("\b\f\n\r\t"[i]))
		} else {
			emit(rune(code[0])) // A quote or a slash.
		}
		return
	}
	letter := utf8.RuneError
	if n, err := strconv.ParseUint(code[1:], 16, 16); err == nil {
		letter = rune(n)
	}
	if joined := utf16.DecodeRune(r.surrogate, letter); joined != utf8.RuneError {
		r.surrogate = 0
		emit(joined)
		return
	}
	r.endSurrogate(emit)
	if utf16.IsSurrogate(letter) {
		r.surrogate = letter
		return
	}
	emit(letter)
}

// endSurrogate shows a sign for half an emoji that never got its other half.
func (r *StreamReader) endSurrogate(emit func(rune)) {
	if r.surrogate != 0 {
		r.surrogate = 0
		emit(utf8.RuneError)
	}
}
