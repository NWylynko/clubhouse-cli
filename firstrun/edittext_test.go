package firstrun_test

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"pgregory.net/rapid"

	"github.com/nwylynko/clubhouse-cli/firstrun"
)

const (
	left, right         = "\x1b[D", "\x1b[C"
	home, end           = "\x1b[H", "\x1b[F"
	optLeft, optRight   = "\x1bb", "\x1bf"
	altLeft, altRight   = "\x1b[1;3D", "\x1b[1;3C"
	ctrlLeft, ctrlRight = "\x1b[1;5D", "\x1b[1;5C"
	backspace, del      = "\x7f", "\x1b[3~"
	ctrlA, ctrlE, ctrlU = "\x01", "\x05", "\x15"
	family, flag        = "👨‍👩‍👧", "🇳🇿"
)

func pasted(s string) string { return "\x1b[200~" + s + "\x1b[201~" }

func TestEveryTextFieldIsEditedWhereTheCursorIs(t *testing.T) {
	onlyHarness(t, "claude")
	fields := map[string]struct {
		goTo string
		got  func(firstrun.Plan) string
	}{
		"Initial Prompt":        {enter + enter, func(p firstrun.Plan) string { return p.Brief }},
		"Sync to a GitHub repo": {toTheEnd + up, func(p firstrun.Plan) string { return p.MirrorURL }},
	}
	for keys, want := range map[string]string{
		"a plnt" + left + left + "a":                                         "a plant",
		"ab" + left + left + left + "x" + right + "y" + right + right + "z":  "xaybz",
		"plant" + home + "a " + end + " app":                                 "a plant app",
		"plant" + ctrlA + "a " + ctrlE + " app":                              "a plant app",
		"one two three" + altLeft + altLeft + "x" + altRight + "y":           "one xtwoy three",
		"one two three" + optLeft + optLeft + "x" + optRight + "y":           "one xtwoy three",
		"one two three" + ctrlLeft + ctrlLeft + "x" + ctrlRight + "y":        "one xtwoy three",
		altLeft + altRight + "  " + altLeft + altLeft + "x":                  "x",
		"abcd" + left + left + backspace + del:                               "ad",
		"ab" + home + backspace + end + del + "c":                            "abc",
		"one three" + altLeft + pasted("two\r\n"):                            "one two three",
		"old" + left + ctrlU + "new":                                         "new",
		"go" + home + pasted("home") + pasted("delete") + "x":                "homedeletexgo",
		"a" + family + "b" + flag + left + left + backspace + "c":            "acb" + flag,
		"a" + family + "b" + home + right + right + "x" + left + left + del:  "axb",
		"e\u0301" + "日本" + left + left + "x" + left + left + "y" + end + "z": "ye\u0301x日本z",
	} {
		for name, field := range fields {
			p, out, err := fill(t, field.goTo+keys+startThis, firstrun.Detect(""), firstrun.Remembered{})
			if got := field.got(p); err != nil || got != want {
				t.Errorf("%s: %q gave %q, %v, want %q\n%s", name, keys, got, err, want, out)
			}
		}
	}
	p, _, err := fill(t, down+enter+"k7m2q"+home+right+"x"+end+backspace+"p"+enter, firstrun.Detect(""), firstrun.Remembered{})
	if err != nil || p.JoinPIN != "kx7m2p" {
		t.Errorf("JoinPIN = %q, %v, want the corrected kx7m2p", p.JoinPIN, err)
	}
}

// editing is the setup screen with the cursor at the end of a prompt.
func editing(t *testing.T, prompt string, width, height int) *slowScreen {
	t.Helper()
	agentsOnPath(t, map[string]string{"claude": loggedInClaude})
	p := firstrun.Guess("")
	p.Brief = prompt
	s := slowly(t, p, firstrun.Remembered{})
	s.send(tea.WindowSizeMsg{Width: width, Height: height})
	s.press(tea.KeyTab, tea.KeyTab)
	return s
}

// inColour makes the cursor visible in what the screen draws.
func inColour(t *testing.T) {
	t.Helper()
	lipgloss.SetColorProfile(termenv.ANSI)
	t.Cleanup(func() { lipgloss.SetColorProfile(termenv.Ascii) })
}

// cursor is what the cursor is on, and where it is on the screen.
func (s *slowScreen) cursor() (under string, x, y int) {
	s.t.Helper()
	found := 0
	for i, l := range strings.Split(s.m.View(), "\n") {
		if before, rest, ok := strings.Cut(l, "\x1b[7m"); ok {
			under, _, _ = strings.Cut(rest, "\x1b[0m")
			x, y = ansi.StringWidth(before), i
			found += strings.Count(l, "\x1b[7m")
		}
	}
	if found != 1 {
		s.t.Fatalf("%d cursors on the screen:\n%s", found, s.m.View())
	}
	return under, x, y
}

func (s *slowScreen) on(label string) bool {
	return strings.Contains(ansi.Strip(s.m.View()), "› "+label)
}

func TestUpAndDownMoveThroughAWrappedPromptAndThenLeaveIt(t *testing.T) {
	inColour(t)
	s := editing(t, "one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen", 50, 40)
	_, _, last := s.cursor()
	s.press(tea.KeyLeft, tea.KeyUp)
	_, x, y := s.cursor()
	if y != last-1 {
		t.Fatalf("up went from line %d to %d:\n%s", last, y, s.m.View())
	}
	s.press(tea.KeyUp, tea.KeyDown)
	if _, backX, backY := s.cursor(); backX != x || backY != y {
		t.Errorf("up and down again went from %d,%d to %d,%d", x, y, backX, backY)
	}
	s.press(tea.KeyHome)
	if _, x, atY := s.cursor(); x != 6 || atY != y {
		t.Errorf("home went to %d,%d, want the start of line %d", x, atY, y)
	}
	s.press(tea.KeyUp, tea.KeyUp)
	if !s.on("Helper Agents") {
		t.Errorf("up from the first line should go to the field before:\n%s", s.m.View())
	}
	s.press(tea.KeyTab, tea.KeyDown, tea.KeyDown, tea.KeyDown)
	if !s.on("Sync to a GitHub repo") {
		t.Errorf("down from the last line should go to the next field:\n%s", s.m.View())
	}
}

func TestTheCursorIsAlwaysOnTheScreenAndNeverGetsStuck(t *testing.T) {
	inColour(t)
	agentsOnPath(t, nil)
	bits := rapid.SampledFrom([]string{"a", "bc", "plant ", "  ", " ", "日本語", "👍🏽", family, flag, "❤️", "e\u0301", "https://example.com/a-long-path/", "."})
	moves := rapid.SampledFrom([]tea.KeyType{tea.KeyLeft, tea.KeyRight, tea.KeyCtrlLeft, tea.KeyCtrlRight, tea.KeyHome, tea.KeyEnd, tea.KeyBackspace, tea.KeyDelete, tea.KeyUp, tea.KeyDown})
	rapid.Check(t, func(r *rapid.T) {
		text := strings.Join(rapid.SliceOfN(bits, 1, 60).Draw(r, "text"), "")
		width, height := rapid.IntRange(30, 100).Draw(r, "width"), rapid.IntRange(24, 40).Draw(r, "height")
		p := firstrun.Guess("")
		p.Brief = text
		s := slowly(t, p, firstrun.Remembered{})
		s.send(tea.WindowSizeMsg{Width: width, Height: height})
		s.press(tea.KeyTab, tea.KeyTab)
		check := func(k tea.KeyType) {
			lines := strings.Split(s.m.View(), "\n")
			if len(lines) > height {
				r.Fatalf("%d lines in a terminal of %d after %v:\n%s", len(lines), height, k, s.m.View())
			}
			for _, l := range lines {
				if w := ansi.StringWidth(l); w > width {
					r.Fatalf("%d columns in a terminal of %d after %v: %q", w, width, k, l)
				}
			}
			if s.on("Initial Prompt") {
				s.cursor()
			}
		}
		for _, k := range rapid.SliceOfN(moves, 0, 20).Draw(r, "moves") {
			s.press(k)
			check(k)
			for s.on("Helper Agents") {
				s.press(tea.KeyTab)
			}
			if !s.on("Initial Prompt") {
				s.press(tea.KeyShiftTab)
			}
		}
		for _, way := range []struct {
			key tea.KeyType
			to  string
		}{{tea.KeyUp, "Helper Agents"}, {tea.KeyDown, "Sync to a GitHub repo"}} {
			for range len(text) + 1 {
				if s.on("Initial Prompt") {
					s.press(way.key)
					check(way.key)
				}
			}
			if !s.on(way.to) {
				r.Fatalf("%v never reached %s:\n%s", way.key, way.to, s.m.View())
			}
			s.press(tea.KeyTab)
		}
	})
}

func TestALongPromptScrollsInAShortTerminal(t *testing.T) {
	inColour(t)
	var words []string
	for _, a := range "abcdefghijklmnopqrstuvwxyz" {
		words = append(words, strings.Repeat(string(a), 30))
	}
	s := editing(t, strings.Join(words, " "), 50, 16)
	lacks(t, s.m.View(), words[0])
	wants(t, ansi.Strip(s.m.View()), words[25], "[ start session ]")
	s.press(tea.KeyHome)
	for range 25 {
		s.press(tea.KeyUp)
	}
	if under, _, _ := s.cursor(); under != "a" {
		t.Errorf("the cursor is on %q, want the first line:\n%s", under, s.m.View())
	}
	lacks(t, ansi.Strip(s.m.View()), words[25])
	s.send(tea.WindowSizeMsg{Width: 50, Height: 60})
	wants(t, ansi.Strip(s.m.View()), words[1], words[25])
}

func TestTheCursorCoversAWholeEmoji(t *testing.T) {
	inColour(t)
	s := editing(t, "日本 "+family+" app", 80, 40)
	s.press(tea.KeyCtrlLeft, tea.KeyCtrlLeft)
	if under, x, _ := s.cursor(); under != family || x != 26+5 {
		t.Errorf("the cursor is on %q at column %d, want the family after two wide letters and a space", under, x)
	}
}

func TestOnlyTheKeysOfASimpleTextBoxDoSomething(t *testing.T) {
	inColour(t)
	s := editing(t, "one two three", 80, 40)
	s.press(tea.KeyCtrlLeft)
	before := s.m.View()
	s.press(tea.KeyCtrlK, tea.KeyCtrlW, tea.KeyCtrlN, tea.KeyCtrlP, tea.KeyCtrlT, tea.KeyCtrlV, tea.KeyCtrlB, tea.KeyCtrlF,
		tea.KeyCtrlHome, tea.KeyCtrlEnd, tea.KeyPgUp, tea.KeyPgDown, tea.KeyInsert, tea.KeyF1, tea.KeyCtrlJ)
	if after := s.m.View(); after != before || len(s.held) != 2 {
		t.Errorf("a key that isn't for this screen did something; held: %v\n%s\n%s", s.held, before, after)
	}
	_, _, err := fill(t, enter+enter+"text"+left+"\x04", firstrun.Detect(""), firstrun.Remembered{})
	if !errors.Is(err, firstrun.ErrCancelled) {
		t.Errorf("ctrl+d should still cancel, got %v", err)
	}
}

func TestLateAnswersLeaveTheCursorWhereItIs(t *testing.T) {
	inColour(t)
	s := editing(t, "a plnt tracker", 80, 40)
	s.press(tea.KeyCtrlLeft, tea.KeyLeft, tea.KeyLeft, tea.KeyLeft)
	under, x, y := s.cursor()
	s.allAnswer()
	if u, nowX, nowY := s.cursor(); u != under || nowX != x || nowY != y {
		t.Errorf("the cursor went from %q at %d,%d to %q at %d,%d", under, x, y, u, nowX, nowY)
	}
	s.press("a")
	s.start()
	if p := s.mustStart(); p.Brief != "a plant tracker" {
		t.Errorf("the prompt is %q", p.Brief)
	}
}

func TestALongAddressCanBeCorrectedInTheMiddle(t *testing.T) {
	inColour(t)
	s := editing(t, "", 50, 40)
	s.press(tea.KeyTab, "https://github.com/someone/a-rather-long-repositry-name-that-wraps")
	_, _, last := s.cursor()
	for range len("ry-name-that-wraps") {
		s.press(tea.KeyLeft)
	}
	if _, _, y := s.cursor(); y > last {
		t.Errorf("the cursor went down from %d to %d", last, y)
	}
	s.press("o")
	s.press(tea.KeyEnter)
	s.allAnswer()
	s.press(tea.KeyEnter)
	if p := s.mustStart(); p.MirrorURL != "https://github.com/someone/a-rather-long-repository-name-that-wraps" {
		t.Errorf("the address is %q", p.MirrorURL)
	}
}
