// Package tui has the screens of the terminal interface.
package tui

import (
	"iter"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type state struct{ address, reason string }

type connected struct{ address string }

type notConnected struct{ reason string }

func update(before state, message tea.Msg) (state, tea.Cmd) {
	switch message := message.(type) {
	case connected:
		return state{address: message.address}, nil
	case notConnected:
		return state{reason: message.reason}, nil
	case tea.KeyPressMsg:
		switch message.String() {
		case "q", "ctrl+c":
			return before, tea.Quit
		case "ctrl+z":
			return before, tea.Suspend
		}
	}
	return before, nil
}

const (
	leastWidth = 20
	margin     = 3
	ruleLines  = 2
	moreMark   = "…"
)

func view(now state, width, height int) string {
	room := height - ruleLines
	if width < leastWidth || room < 1 {
		return tooSmall(width)
	}
	columns := width - 2*margin
	body, all := firstLines(now.line(), columns, room)
	if !all {
		if now.reason == "" || room < 2 {
			return tooSmall(width)
		}
		last := len(body) - 1
		start, _ := startOf(body[last], columns-1)
		body[last] = start + moreMark
	}
	free := room - len(body)
	above := min(free/2, 1)
	lines := append([]string{rule("Tsune", width)}, make([]string, above)...)
	for _, line := range body {
		lines = append(lines, strings.Repeat(" ", margin)+line)
	}
	lines = append(lines, make([]string, free-above)...)
	return strings.Join(append(lines, rule("q quit", width)), "\n")
}

func (s state) line() string {
	switch {
	case s.address != "":
		return "Connected to " + s.address
	case s.reason != "":
		return "Not connected: " + s.reason
	}
	return "Tsune looks for the server."
}

func tooSmall(width int) string { return ansi.Truncate("Window too small", width, "") }

func rule(label string, width int) string {
	line := ansi.NewStyle().ForegroundColor(ansi.BrightBlack)
	rest := width - margin - ansi.StringWidth(label) - 1
	return line.Styled(strings.Repeat("─", margin-1)) + " " + label + " " + line.Styled(strings.Repeat("─", rest))
}

func firstLines(text string, width, most int) (lines []string, all bool) {
	for line := range wrapped(text, width) {
		if len(lines) == most {
			return lines, false
		}
		lines = append(lines, line)
	}
	return lines, true
}

func wrapped(text string, width int) iter.Seq[string] {
	return func(yield func(string) bool) {
		for paragraph := range strings.SplitSeq(text, "\n") {
			indent := ""
			// The commands indent each later line of the server, so that it does not look like a line of Tsune.
			if strings.HasPrefix(paragraph, "  ") {
				indent = "  "
			}
			line, left := indent, width-len(indent)
			for word := range strings.FieldsSeq(paragraph) {
				if line != indent {
					if start, used := startOf(word, left-1); start == word {
						line, left = line+" "+word, left-1-used
						continue
					}
					if !yield(line) {
						return
					}
					line, left = indent, width-len(indent)
				}
				start, used := startOf(word, left)
				for len(start) < len(word) {
					if !yield(line + start) {
						return
					}
					word = word[len(start):]
					start, used = startOf(word, left)
				}
				line, left = line+start, left-used
			}
			if !yield(line) {
				return
			}
		}
	}
}

func startOf(text string, columns int) (start string, used int) {
	end := 0
	// It stops at the last column that fits, because a word of a server can have a megabyte.
	for end < len(text) {
		cluster, width := ansi.FirstGraphemeCluster(text[end:], ansi.GraphemeWidth)
		if used+width > columns {
			break
		}
		end, used = end+len(cluster), used+width
	}
	return text[:end], used
}
