package firstrun

import (
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/rivo/uniseg"
)

var (
	boxLeft      = key.NewBinding(key.WithKeys("left"))
	boxRight     = key.NewBinding(key.WithKeys("right"))
	boxWordLeft  = key.NewBinding(key.WithKeys("alt+left", "ctrl+left", "alt+b"))
	boxWordRight = key.NewBinding(key.WithKeys("alt+right", "ctrl+right", "alt+f"))
	boxBackspace = key.NewBinding(key.WithKeys("backspace", "alt+backspace"))
	boxDelete    = key.NewBinding(key.WithKeys("delete"))
	boxHome      = key.NewBinding(key.WithKeys("home", "ctrl+a"))
	boxEnd       = key.NewBinding(key.WithKeys("end", "ctrl+e"))
	boxClear     = key.NewBinding(key.WithKeys("ctrl+u"))
)

var lineBreaks = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ")

// textBox is a text field that wraps. Its positions count runes.
type textBox struct {
	input textinput.Model
	width int
	// column is where up and down aim for when the rows between are shorter.
	column int
}

func newTextBox(value string) *textBox {
	b := &textBox{input: textinput.New()}
	b.input.KeyMap = textinput.KeyMap{
		CharacterBackward: boxLeft, CharacterForward: boxRight, WordBackward: boxWordLeft, WordForward: boxWordRight,
		DeleteCharacterBackward: boxBackspace, DeleteCharacterForward: boxDelete,
	}
	b.input.Cursor.SetMode(cursor.CursorStatic)
	b.input.Focus()
	b.set(value)
	return b
}

func (b *textBox) value() string { return b.input.Value() }

func (b *textBox) set(s string) {
	b.input.SetValue(lineBreaks.Replace(s))
	b.input.CursorEnd()
}

func (b *textBox) press(k tea.KeyMsg) {
	b.column = 0
	if k.Type == tea.KeySpace {
		k.Type, k.Runes = tea.KeyRunes, []rune(" ")
	}
	if k.Type == tea.KeyRunes && !(len(k.Runes) == 1 && key.Matches(k, boxWordLeft, boxWordRight)) {
		// As a paste, a typed "home" can't be taken for the Home key.
		k = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(lineBreaks.Replace(string(k.Runes))), Paste: true}
	}
	rows := b.rows()
	row, offset := b.cursorIn(rows)
	before, after := b.beside()
	times := 1
	switch {
	case key.Matches(k, boxClear):
		b.set("")
		return
	case key.Matches(k, boxHome):
		b.input.SetCursor(b.input.Position() - offset)
		return
	case key.Matches(k, boxEnd):
		b.input.SetCursor(b.input.Position() - offset + lastIn(rows, row))
		return
	case key.Matches(k, boxLeft, boxBackspace):
		times = before
	case key.Matches(k, boxRight, boxDelete):
		times = after
	}
	for range times {
		b.input, _ = b.input.Update(k)
	}
}

// beside is how many runes the letters before and after the cursor have: an
// emoji can have several.
func (b *textBox) beside() (before, after int) {
	r, at := []rune(b.value()), b.input.Position()
	for g := uniseg.NewGraphemes(string(r[:at])); g.Next(); {
		before = len(g.Runes())
	}
	if g := uniseg.NewGraphemes(string(r[at:])); g.Next() {
		after = len(g.Runes())
	}
	return before, after
}

// rows are the lines the text wraps to. Together they are the whole text. A
// space at the end of one may be a column past the width.
func (b *textBox) rows() []string {
	var rows []string
	s := b.value()
	start, word, used := 0, 0, 0
	for g := uniseg.NewGraphemes(s); g.Next(); {
		from, to := g.Positions()
		space, room := g.Str() == " ", b.width
		if space {
			room++
		}
		for used+g.Width() > room && from > start {
			cut := from
			if word > start && !space {
				cut = word
			}
			rows = append(rows, s[start:cut])
			start, used = cut, uniseg.StringWidth(s[cut:from])
		}
		used += g.Width()
		if space {
			word = to
		}
	}
	rows = append(rows, s[start:])
	if used > b.width {
		rows = append(rows, "")
	}
	return rows
}

// cursorIn is the row the cursor is on, and how many runes into it.
func (b *textBox) cursorIn(rows []string) (row, offset int) {
	at := b.input.Position()
	for i, r := range rows[:len(rows)-1] {
		n := len([]rune(r))
		if at < n {
			return i, at
		}
		at -= n
	}
	return len(rows) - 1, at
}

// lastIn is the last place for the cursor in a row. After its last letter is
// already the next row, except at the end of the text.
func lastIn(rows []string, row int) int {
	n := len([]rune(rows[row]))
	if row == len(rows)-1 {
		return n
	}
	last := 0
	for g := uniseg.NewGraphemes(rows[row]); g.Next(); {
		last = len(g.Runes())
	}
	return n - last
}

// upDown moves between rows, and says false when there is none that way.
func (b *textBox) upDown(d int) bool {
	rows := b.rows()
	row, offset := b.cursorIn(rows)
	to := row + d
	if to < 0 || to >= len(rows) {
		return false
	}
	b.column = max(b.column, uniseg.StringWidth(string([]rune(rows[row])[:offset])))
	at, x, last := 0, 0, lastIn(rows, to)
	for g := uniseg.NewGraphemes(rows[to]); at < last && g.Next() && x+g.Width() <= b.column; x += g.Width() {
		at += len(g.Runes())
	}
	b.input.SetCursor(len([]rune(strings.Join(rows[:to], ""))) + at)
	return true
}

// draw is the rows with the cursor in them, and the row it is on.
func (b *textBox) draw() (rows []string, cursorRow int) {
	rows = b.rows()
	row, offset := b.cursorIn(rows)
	r := []rune(rows[row])
	under, rest := " ", ""
	if offset < len(r) {
		under, rest, _, _ = uniseg.FirstGraphemeClusterInString(string(r[offset:]), -1)
	}
	rows[row] = string(r[:offset]) + formCursor.Render(under) + rest
	return rows, row
}
