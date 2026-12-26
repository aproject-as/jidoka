//go:build darwin || linux

package terminaltest

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Display is what a terminal shows and does after a program wrote to it.
type Display struct {
	Lines []string
	// StillOn names what the program changed and did not give back.
	StillOn []string
	// Modes has each private mode that the program ever turned on, such as "1049" for the alternate screen.
	Modes []string
	// Unknown has the sequences that Replay cannot read, so that a test does not trust a wrong screen.
	Unknown []string
}

func (d Display) Text() string { return strings.Join(d.Lines, "\n") }

const (
	alternateScreen = "1049"
	shownCursor     = "25"
	wrapsLines      = "7"
)

// Each character takes one cell, so a test with wide characters needs another way.
type emulator struct {
	columns, rows    int
	x, y             int
	savedX, savedY   int
	top, bottom      int
	cells, main      [][]rune
	last             rune
	on               map[string]bool
	ever             map[string]bool
	keyboards        int
	otherKeys, style bool
	keypad, insert   bool
	unknown          []string
}

func blank(columns, rows int) [][]rune {
	cells := make([][]rune, rows)
	for y := range cells {
		cells[y] = slices.Repeat([]rune{' '}, columns)
	}
	return cells
}

// Replay reads the bytes as a terminal of this size does.
func Replay(output string, columns, rows int) Display {
	e := &emulator{
		columns: columns, rows: rows, bottom: rows - 1, cells: blank(columns, rows),
		on: map[string]bool{shownCursor: true, wrapsLines: true}, ever: map[string]bool{},
	}
	for len(output) > 0 {
		output = output[e.step(output):]
	}
	display := Display{Modes: slices.Sorted(maps.Keys(e.ever)), Unknown: e.unknown, StillOn: e.stillOn()}
	for _, line := range e.cells {
		display.Lines = append(display.Lines, strings.TrimRight(string(line), " "))
	}
	return display
}

func (e *emulator) stillOn() []string {
	var left []string
	for _, mode := range slices.Sorted(maps.Keys(e.on)) {
		if usual := mode == shownCursor || mode == wrapsLines; e.on[mode] != usual {
			left = append(left, fmt.Sprintf("mode %s is %t", mode, e.on[mode]))
		}
	}
	for what, on := range map[string]bool{
		"the keys of the keyboard protocol": e.keyboards != 0, "the codes of other keys": e.otherKeys, "a style": e.style,
		"the keys of the keypad": e.keypad, "the insert mode": e.insert, "a part of the screen that scrolls": e.top != 0 || e.bottom != e.rows-1,
	} {
		if on {
			left = append(left, what)
		}
	}
	slices.Sort(left)
	return left
}

func (e *emulator) step(output string) (used int) {
	if output[0] != '\x1b' {
		r, size := utf8.DecodeRuneInString(output)
		e.put(r)
		return size
	}
	if len(output) == 1 {
		return e.strange(output)
	}
	switch output[1] {
	case '[':
		end := strings.IndexFunc(output[2:], func(r rune) bool { return r >= '@' && r <= '~' })
		if end < 0 {
			return e.strange(output)
		}
		sequence := output[:end+3]
		if !e.control(sequence[2:end+2], sequence[end+2]) {
			e.strange(sequence)
		}
		return len(sequence)
	case ']', 'P', '_', '^', 'X':
		end := strings.Index(output, "\x1b\\")
		if bell := strings.IndexByte(output, '\a'); output[1] == ']' && bell >= 0 && (end < 0 || bell < end) {
			return bell + 1
		}
		if end < 0 {
			return e.strange(output)
		}
		return end + 2
	case '7':
		e.savedX, e.savedY = e.x, e.y
	case '8':
		e.x, e.y = e.savedX, e.savedY
	case 'D':
		e.down()
	case 'E':
		e.x = 0
		e.down()
	case 'M':
		if e.y == e.top {
			e.scroll(e.top, -1)
		} else {
			e.moveTo(e.x, e.y-1)
		}
	case '=', '>':
		e.keypad = output[1] == '='
	default:
		return e.strange(output[:2])
	}
	return 2
}

func (e *emulator) strange(sequence string) int {
	e.unknown = append(e.unknown, sequence)
	return len(sequence)
}

func (e *emulator) put(r rune) {
	switch r {
	case '\r':
		e.x = 0
	case '\n', '\v', '\f':
		e.down()
	case '\b':
		e.moveTo(min(e.x, e.columns-1)-1, e.y)
	case '\t':
		e.moveTo((e.x/8+1)*8, e.y)
	case '\a', 0:
	default:
		if unicode.IsControl(r) || r == utf8.RuneError {
			e.strange(string(r))
			return
		}
		if e.x >= e.columns {
			e.x = 0
			e.down()
		}
		if e.insert {
			e.shift(1)
		}
		e.cells[e.y][e.x], e.last = r, r
		// The cursor waits beside the last column, and only the next character wraps.
		if e.x++; e.x >= e.columns && !e.on[wrapsLines] {
			e.x = e.columns - 1
		}
	}
}

func (e *emulator) moveTo(x, y int) {
	e.x, e.y = min(max(x, 0), e.columns-1), min(max(y, 0), e.rows-1)
}

func (e *emulator) down() {
	if e.y == e.bottom {
		e.scroll(e.top, 1)
	} else if e.y < e.rows-1 {
		e.y++
	}
}

func (e *emulator) scroll(from, lines int) {
	part := e.cells[from : e.bottom+1]
	count := min(max(lines, -lines), len(part))
	if lines > 0 {
		copy(part, part[count:])
		copy(part[len(part)-count:], blank(e.columns, count))
		return
	}
	copy(part[count:], slices.Clone(part[:len(part)-count]))
	copy(part, blank(e.columns, count))
}

func (e *emulator) shift(count int) {
	line := e.cells[e.y]
	x := min(e.x, e.columns-1)
	if count > 0 {
		e.cells[e.y] = slices.Insert(line, x, slices.Repeat([]rune{' '}, count)...)[:e.columns]
		return
	}
	count = min(-count, e.columns-x)
	e.cells[e.y] = append(slices.Delete(line, x, x+count), slices.Repeat([]rune{' '}, count)...)
}

func (e *emulator) erase(y, from, to int) {
	for x := max(from, 0); x < min(to, e.columns); x++ {
		e.cells[y][x] = ' '
	}
}

func (e *emulator) control(parameters string, final byte) (known bool) {
	kind := strings.Map(func(r rune) rune {
		if r >= '0' && r <= ';' {
			return -1
		}
		return r
	}, parameters)
	number := func(at, otherwise int) int {
		fields := strings.Split(strings.TrimLeft(parameters, "?<=>"), ";")
		if at < len(fields) {
			if value, err := strconv.Atoi(fields[at]); err == nil && value > 0 {
				return value
			}
		}
		return otherwise
	}
	if kind != "" {
		return e.private(parameters, kind, final, number)
	}
	count := number(0, 1)
	switch final {
	case 'A':
		e.moveTo(e.x, e.y-count)
	case 'B', 'e':
		e.moveTo(e.x, e.y+count)
	case 'C', 'a':
		e.moveTo(e.x+count, e.y)
	case 'D':
		e.moveTo(min(e.x, e.columns-1)-count, e.y)
	case 'E':
		e.moveTo(0, e.y+count)
	case 'F':
		e.moveTo(0, e.y-count)
	case 'G', '`':
		e.moveTo(count-1, e.y)
	case 'd':
		e.moveTo(e.x, count-1)
	case 'H', 'f':
		e.moveTo(number(1, 1)-1, count-1)
	case 'I':
		e.moveTo((e.x/8+count)*8, e.y)
	case 'Z':
		e.moveTo(((e.x+7)/8-count)*8, e.y)
	case 'J', 'K':
		part := number(0, 0)
		if part > 2 {
			return part == 3 && final == 'J'
		}
		for y := range e.rows {
			switch {
			case y == e.y && part == 0:
				e.erase(y, e.x, e.columns)
			case y == e.y && part == 1:
				e.erase(y, 0, e.x+1)
			case y == e.y, final == 'J' && (part == 2 || part == 0 && y > e.y || part == 1 && y < e.y):
				e.erase(y, 0, e.columns)
			}
		}
	case 'X':
		e.erase(e.y, e.x, e.x+count)
	case '@':
		e.shift(count)
	case 'P':
		e.shift(-count)
	case 'L', 'M':
		if e.y < e.top || e.y > e.bottom {
			return true
		}
		if final == 'L' {
			count = -count
		}
		e.scroll(e.y, count)
	case 'S':
		e.scroll(e.top, count)
	case 'T':
		e.scroll(e.top, -count)
	case 'b':
		for range count {
			e.put(e.last)
		}
	case 'r':
		e.top, e.bottom = count-1, min(number(1, e.rows), e.rows)-1
		e.moveTo(0, 0)
	case 'm':
		e.style = strings.Trim(parameters, "0;") != ""
	case 'h', 'l':
		if parameters != "4" {
			return false
		}
		e.insert = final == 'h'
	case 'c', 'n':
	default:
		return false
	}
	return true
}

func (e *emulator) private(parameters, kind string, final byte, number func(at, otherwise int) int) (known bool) {
	switch kind + string(final) {
	case "?h", "?l":
		for mode := range strings.SplitSeq(parameters[1:], ";") {
			e.set(mode, final == 'h')
		}
	case ">u":
		e.keyboards++
	case "<u":
		// A terminal ignores a program that gives back more than it took.
		e.keyboards = max(e.keyboards-number(0, 1), 0)
	case ">m":
		e.otherKeys = number(1, 0) != 0
	case "?u", "=u", "?$p", "?W", ">q", ">c", "?n":
	default:
		return false
	}
	return true
}

func (e *emulator) set(mode string, on bool) {
	if was := e.on[mode]; mode == alternateScreen && was != on {
		if on {
			e.main, e.cells = e.cells, blank(e.columns, e.rows)
			e.savedX, e.savedY = e.x, e.y
		} else {
			e.cells = e.main
			e.x, e.y = e.savedX, e.savedY
		}
	}
	e.on[mode] = on
	if on {
		e.ever[mode] = true
	}
}
