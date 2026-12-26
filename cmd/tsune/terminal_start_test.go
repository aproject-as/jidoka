//go:build darwin || linux

package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

const tooLarge = "tsune: the environment is too large to hide from other processes"

var largeVariable = "LARGE=" + strings.Repeat("x", 100<<10)

func TestTheHelpTakesALargeEnvironment(t *testing.T) {
	for name, script := range map[string]string{
		"in a pipe":                `"$0" | cat`,
		"--help on a terminal":     `"$0" --help`,
		"a word after --":          `"$0" -- word`,
		"a terminal with no moves": `TERM=dumb "$0"`,
	} {
		t.Run(name, func(t *testing.T) {
			program := startInShell(t, script+"\necho the end", "http://127.0.0.1:1", largeVariable)
			wantSoon(t, "the end", program.Seen, func() bool { return strings.Contains(program.Seen(), "the end") })
			if seen := program.Seen(); !strings.Contains(seen, "Available Commands:") || strings.Contains(seen, tooLarge) {
				t.Errorf("the terminal shows %q, want the help", seen)
			}
		})
	}
}

func TestTheProgramRefusesAnEnvironmentThatItCannotHide(t *testing.T) {
	program := startInShell(t, runInShell, "http://127.0.0.1:1", largeVariable)
	program.wantEnd(t)
	left := requireCleanTerminal(t, program.AllBytes(t))
	if code := program.wrote("code"); code != "1" || len(left.Modes) > 0 || !strings.HasPrefix(left.Lines[1], tooLarge) {
		t.Errorf("the program ends with %s and shows this, want 1 and %q:\n%s", code, tooLarge, left.Text())
	}
}

func TestAPausedProgram(t *testing.T) {
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	stopped := func(program *programInShell) bool {
		state, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(program.process())).Output()
		return err == nil && strings.HasPrefix(strings.TrimSpace(string(state)), "T")
	}
	for name, test := range map[string]struct {
		signal syscall.Signal
		meets  func(t *testing.T, program *programInShell)
		end    func(t *testing.T, program *programInShell, url string, from int)
		code   string
	}{
		"stops again after bg, and fg brings it back": {syscall.SIGCONT, func(t *testing.T, program *programInShell) {
			wantSoon(t, "a program in the background", program.Seen, func() bool { return !stopped(program) })
			wantSoon(t, "the next stop", program.Seen, func() bool { return stopped(program) })
		}, func(t *testing.T, program *programInShell, url string, from int) {
			program.wantServer(t, url, from)
			program.Type(t, "q")
		}, "0"},
		"ends with fg after a SIGTERM": {
			syscall.SIGTERM, func(*testing.T, *programInShell) {}, func(*testing.T, *programInShell, string, int) {}, interruptedCode,
		},
	} {
		t.Run(name, func(t *testing.T) {
			url := servePerson(t)
			program := startInShell(t, `"$HELPER" -test.run '^TestAsAShellHelper$' `, url, "HELPER="+helper)
			program.wantServer(t, url, 0)
			program.Type(t, "\x1a")
			wantSoon(t, "the shell", program.Seen, func() bool { return strings.Contains(program.Bytes(), paused) })
			at := strings.Index(program.Bytes(), paused) + len(paused)
			if err := syscall.Kill(program.process(), test.signal); err != nil {
				t.Fatal(err)
			}
			test.meets(t, program)
			if more := strings.TrimSpace(program.Bytes()[at:]); more != "" {
				t.Errorf("the program writes %q while the shell has the terminal", more)
			}

			program.Type(t, "\n")
			test.end(t, program, url, at)
			program.wantEnd(t)
			requireCleanTerminal(t, program.AllBytes(t))
			if code := program.wrote("code"); code != test.code {
				t.Errorf("the program ends with %s, want %s", code, test.code)
			}
		})
	}
}
