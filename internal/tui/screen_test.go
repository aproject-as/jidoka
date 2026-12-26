package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	cutMark = "…"
	address = "http://127.0.0.1:4711"
	reason  = "no control plane runs from /home/octo/.tsune; run tsune start, name the settings file of another control plane with --config, " +
		"or pass --url and --token (or set TSUNE_URL and TSUNE_TOKEN)"
)

var longPath = "read /home/" + strings.Repeat("folder/", 20) + "config.yaml"

func after(t *testing.T, messages ...tea.Msg) state {
	t.Helper()
	var now state
	for _, message := range messages {
		next, command := update(now, message)
		if command != nil {
			t.Fatalf("the message %#v starts a command, want only a new state", message)
		}
		now = next
	}
	return now
}

func situations(t *testing.T) map[string]state {
	t.Helper()
	return map[string]state{
		"no answer yet": {},
		"connected":     after(t, connected{address}),
		"not connected": after(t, notConnected{reason}),
	}
}

func shown(now state, width, height int) string {
	return ansi.Strip(view(now, width, height))
}

func joined(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r >= '─' && r <= '╿' {
			return -1
		}
		return r
	}, text)
}

func says(now state, width, height int, text string) bool {
	return strings.Contains(joined(shown(now, width, height)), joined(text))
}

func pressed(code rune, modifier tea.KeyMod) tea.KeyPressMsg {
	key := tea.KeyPressMsg{Code: code, Mod: modifier}
	if modifier == 0 && unicode.IsPrint(code) {
		key.Text = string(code)
	}
	return key
}

func TestAConnectedScreenNamesTheServerOnOneLine(t *testing.T) {
	now := after(t, connected{address})
	for _, size := range [][2]int{{80, 24}, {40, 10}, {200, 60}} {
		lines := strings.Split(shown(now, size[0], size[1]), "\n")
		if !slices.ContainsFunc(lines, func(line string) bool { return strings.Contains(line, address) }) {
			t.Errorf("%d by %d shows %q, want one line with %s", size[0], size[1], lines, address)
		}
	}
}

func TestAScreenWithNoServerGivesTheWholeReason(t *testing.T) {
	now := after(t, notConnected{reason})
	for _, size := range [][2]int{{80, 24}, {60, 20}, {200, 60}} {
		if !says(now, size[0], size[1], reason) {
			t.Errorf("%d by %d shows this, want all of %q:\n%s", size[0], size[1], reason, shown(now, size[0], size[1]))
		}
	}
}

func TestAScreenWithNoAnswerYetClaimsNothing(t *testing.T) {
	waiting := shown(state{}, 80, 24)
	if joined(waiting) == "" {
		t.Error("the screen is empty, want it to say that Tsune looks for the server")
	}
	for name, now := range situations(t) {
		if name != "no answer yet" && shown(now, 80, 24) == waiting {
			t.Errorf("%q shows the same screen as no answer yet:\n%s", name, waiting)
		}
	}
}

func TestTheLastAnswerReplacesTheOneBefore(t *testing.T) {
	up, down := connected{address}, notConnected{reason}
	if now := after(t, down, up); !says(now, 80, 24, address) || says(now, 80, 24, "tsune start") {
		t.Errorf("a server that came back shows:\n%s", shown(now, 80, 24))
	}
	if now := after(t, up, down); !says(now, 80, 24, reason) || says(now, 80, 24, address) {
		t.Errorf("a server that went away shows:\n%s", shown(now, 80, 24))
	}
}

func TestEachScreenEndsWithQAndCtrlC(t *testing.T) {
	for name, now := range situations(t) {
		for _, key := range []tea.KeyPressMsg{pressed('q', 0), pressed('c', tea.ModCtrl)} {
			_, command := update(now, key)
			if command == nil {
				t.Errorf("%s: %s does nothing, want the end", name, key)
				continue
			}
			if message := command(); message != tea.Quit() {
				t.Errorf("%s: %s gives %#v, want the end", name, key, message)
			}
		}
	}
}

func TestCtrlZPausesEachScreen(t *testing.T) {
	for name, now := range situations(t) {
		_, command := update(now, pressed('z', tea.ModCtrl))
		if command == nil {
			t.Errorf("%s: Ctrl+Z does nothing, want a pause", name)
			continue
		}
		if message := command(); message != tea.Suspend() {
			t.Errorf("%s: Ctrl+Z gives %#v, want a pause", name, message)
		}
	}
}

func TestNothingElseEndsOrChangesAScreen(t *testing.T) {
	for name, before := range situations(t) {
		for _, message := range []tea.Msg{
			pressed('c', 0),
			pressed('z', 0),
			pressed('x', 0),
			pressed('q', tea.ModAlt),
			pressed(tea.KeyEnter, 0),
			pressed(tea.KeyEscape, 0),
			tea.PasteMsg{Content: "q"},
			tea.ResumeMsg{},
			tea.FocusMsg{},
			tea.WindowSizeMsg{Width: 10, Height: 5},
		} {
			now, command := update(before, message)
			if command != nil {
				t.Errorf("%s: %#v starts a command, want nothing", name, message)
			}
			if got, want := view(now, 80, 24), view(before, 80, 24); got != want {
				t.Errorf("%s: %#v changes the screen from\n%s\nto\n%s", name, message, want, got)
			}
		}
	}
}

func TestEachSizeShowsTheTextOrTheStartOfTheReasonOrThatTheWindowIsTooSmall(t *testing.T) {
	for name, answer := range map[string]struct {
		message tea.Msg
		text    string
	}{
		"connected":                    {connected{address}, address},
		"a long reason":                {notConnected{reason}, reason},
		"a reason of more lines":       {notConnected{"the server refuses:\n  one\n\n  two"}, "the server refuses: one two"},
		"a reason with a long word":    {notConnected{longPath}, longPath},
		"a reason in wide characters":  {notConnected{"ファイル 設定 を読めません 👩‍💻"}, "ファイル 設定 を読めません"},
		"a reason with joined accents": {notConnected{"le de\u0301po\u0302t n'existe pas"}, "le de\u0301po\u0302t n'existe pas"},
	} {
		t.Run(name, func(t *testing.T) {
			now := after(t, answer.message)
			for width := range 90 {
				for height := range 30 {
					requireFit(t, now, width, height, answer.text)
				}
			}
			for _, size := range [][2]int{{80, 24}, {400, 200}} {
				if !says(now, size[0], size[1], answer.text) {
					t.Errorf("%d by %d does not show the text:\n%s", size[0], size[1], shown(now, size[0], size[1]))
				}
			}
		})
	}
}

func requireFit(t *testing.T, now state, width, height int, text string) {
	t.Helper()
	screen := shown(now, width, height)
	lines := strings.Split(screen, "\n")
	problem := ""
	for _, line := range lines {
		if ansi.StringWidth(line) > width {
			problem = fmt.Sprintf("the line %q is too wide", line)
		}
	}
	switch {
	case len(lines) > max(height, 1):
		problem = fmt.Sprintf("it has %d lines", len(lines))
	case width == 0 || height == 0 || problem != "":
	case says(now, width, height, text):
	case now.reason != "" && startOfReason(now, width, height) != "":
	case now.reason != "" && width >= 20 && height >= 6:
		problem = "it does not show the start of the reason and the mark " + cutMark
	case len(lines) > 1:
		problem = "it shows a part of the text and no mark"
	case width >= 20 && !strings.Contains(screen, "small"):
		problem = "it does not say that the window is too small"
	case strings.TrimSpace(screen) == "":
		problem = "it is empty"
	}
	if problem != "" {
		t.Fatalf("%d by %d: %s:\n%s", width, height, problem, screen)
	}
}

func startOfReason(now state, width, height int) string {
	_, after, _ := strings.Cut(joined(shown(now, width, height)), joined("Not connected:"))
	start, _, marked := strings.Cut(after, cutMark)
	if !marked || !strings.HasPrefix(joined(now.reason), start) {
		return ""
	}
	return start
}

func TestAReasonThatDoesNotFitFillsTheWindow(t *testing.T) {
	for name, long := range map[string]string{
		"many words":    strings.Repeat("the server refuses ", 500),
		"many lines":    strings.Repeat("the server refuses all of the calls of this person\n  ", 200),
		"one long word": strings.Repeat("refuses", 1500),
	} {
		t.Run(name, func(t *testing.T) {
			now := after(t, notConnected{long})
			requireFit(t, now, 80, 24, long)
			if start := startOfReason(now, 80, 24); len(start) < 500 {
				t.Errorf("80 by 24 shows %d characters of the reason, want 500 or more:\n%s", len(start), shown(now, 80, 24))
			}
		})
	}
}

func TestAReasonThatFitsHasNoMark(t *testing.T) {
	now := after(t, notConnected{reason})
	if screen := shown(now, 80, 24); strings.Contains(screen, cutMark) {
		t.Errorf("the screen says that the reason is cut, but all of it is there:\n%s", screen)
	}
}

func TestOneVeryLongWordDoesNotHoldTheScreen(t *testing.T) {
	now := after(t, notConnected{strings.Repeat("x", 1<<20)})
	drawn := make(chan string, 1)
	go func() { drawn <- shown(now, 80, 24) }()
	select {
	case screen := <-drawn:
		if len(strings.Split(screen, "\n")) > 24 {
			t.Error("the screen has more than 24 lines")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the screen is not ready after 10 seconds")
	}
}
