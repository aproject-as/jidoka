//go:build darwin || linux

package terminaltest

import (
	"slices"
	"strings"
	"testing"
)

func TestReplayShowsWhatATerminalShows(t *testing.T) {
	for name, test := range map[string]struct{ output, want string }{
		"lines":                         {"one\r\ntwo", "one|two||"},
		"a line feed keeps the column":  {"one\ntwo", "one|   two||"},
		"a long line wraps":             {"0123456789ab", "0123456789|ab||"},
		"the last column does not wrap": {"0123456789\rx", "x123456789|||"},
		"the last line scrolls":         {"1\r\n2\r\n3\r\n4\r\n5", "2|3|4|5"},
		"a move":                        {"\x1b[2;3Hx\x1b[Ay\x1b[4dz\x1b[2Gw", "   y|  x|| w  z"},
		"moves back":                    {"abc\b\bx\x1b[2Dy", "yxc|||"},
		"tabs":                          {"\tx\x1b[Zy", "        y|||"},
		"an erased part of a line":      {"abcdef\x1b[4G\x1b[K\x1b[1K", "|||"},
		"erased characters":             {"abcdef\x1b[2G\x1b[2X", "a  def|||"},
		"an erased screen":              {"one\r\ntwo\x1b[2J\x1b[Hx", "x|||"},
		"erased below":                  {"1\r\n2\r\n3\x1b[2;1H\x1b[J", "1|||"},
		"characters come in and go":     {"abcd\x1b[2G\x1b[2@xy\x1b[1P", "axycd|||"},
		"lines come in and go":          {"1\r\n2\r\n3\x1b[1;1H\x1b[2L\x1b[4;1H\x1b[M", "||1|"},
		"a part of the screen scrolls":  {"1\r\n2\r\n3\r\n4\x1b[2;3r\x1b[3;1H\n\x1b[r", "1|3||4"},
		"a repeated character":          {"-\x1b[3b", "----|||"},
		"text of a title":               {"\x1b]2;a title\ax\x1b]2;b\x1b\\y\x1bP1$r\x1b\\z", "xyz|||"},
		"questions to the terminal":     {"x\x1b[?2026$p\x1b[?u\x1b[c\x1b[?5W", "x|||"},
		"the screen before":             {"$ x\r\n\x1b[?1049h\x1b[Hinside\x1b[?1049l$", "$ x|$||"},
	} {
		got := Replay(test.output, 10, 4)
		if strings.Join(got.Lines, "|") != test.want || len(got.Unknown) > 0 || len(got.StillOn) > 0 {
			t.Errorf("%s: %+v, want the lines %q", name, got, test.want)
		}
	}
}

func TestReplayNamesWhatAProgramLeavesOn(t *testing.T) {
	for output, want := range map[string]string{
		"\x1b[?1049h":              "mode 1049 is true",
		"\x1b[?25l":                "mode 25 is false",
		"\x1b[?2004h":              "mode 2004 is true",
		"\x1b[?1002;1006h":         "mode 1002 is true,mode 1006 is true",
		"\x1b[>1u\x1b[>1u\x1b[<u":  "the keys of the keyboard protocol",
		"\x1b[>4;2m":               "the codes of other keys",
		"\x1b[1;31mred":            "a style",
		"\x1b=":                    "the keys of the keypad",
		"\x1b[4h":                  "the insert mode",
		"\x1b[2;3r":                "a part of the screen that scrolls",
		"\x1b[?1000h\x1b[?1000l":   "",
		"\x1b[>4;2m\x1b[>4m":       "",
		"\x1b[>1u\x1b[<1u\x1b[<1u": "",
		"\x1b[31mred\x1b[m":        "",
	} {
		if got := strings.Join(Replay(output, 10, 4).StillOn, ","); got != want {
			t.Errorf("%q leaves %q, want %q", output, got, want)
		}
	}
}

func TestReplayRemembersEachModeAndEachSequenceThatItCannotRead(t *testing.T) {
	got := Replay("\x1b[?1000h\x1b[?1000l\x1b[?2004h\x1b[5~\x1b[", 10, 4)
	if !slices.Equal(got.Modes, []string{"1000", "2004"}) || !slices.Equal(got.Unknown, []string{"\x1b[5~", "\x1b["}) {
		t.Errorf("modes = %q, unknown = %q", got.Modes, got.Unknown)
	}
}
