//go:build darwin || linux

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sys/unix"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	"github.com/LeonBerner/tsune/internal/terminaltest"
)

const (
	columns, rows    = 100, 30
	beforeTheProgram = "$ tsune"
	interruptedCode  = "130"
)

// The shell owns the terminal, so that the terminal stays when the program ends.
const runInShell = `
echo '` + beforeTheProgram + `'
stty -g >before
sh -c 'echo $$ >pid; exec "$0"' "$0"
echo $? >code
stty -g >after
`

const runDirectly = `
echo '` + beforeTheProgram + `'
echo $$ >pid
exec "$0"
`

const shortWait = 5 * time.Second

type programInShell struct {
	*terminaltest.Person
	directory string
	ended     chan struct{}
	failure   error
}

func servePerson(t *testing.T) (url string) {
	t.Helper()
	return serveCommands(t, revision.Client(), func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer hidden-token" {
			refuseWith(connect.CodeUnauthenticated)(w, r)
			return
		}
		// An empty body is a valid answer of each method.
		w.Header().Set("Content-Type", r.Header.Get("Content-Type"))
	})
}

func shellCommand(t *testing.T, script, url string, more ...string) *exec.Cmd {
	t.Helper()
	binary := buildBinary(t)
	shell := exec.CommandContext(t.Context(), "/bin/sh", "-c", script, binary)
	shell.Dir = t.TempDir()
	shell.Env = append([]string{
		"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "TERM=xterm-256color", "TSUNE_URL=" + url, "TSUNE_TOKEN=hidden-token", asShellEnv + "=" + binary,
	}, more...)
	shell.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	return shell
}

func startInShell(t *testing.T, script, url string, more ...string) *programInShell {
	t.Helper()
	shell := shellCommand(t, script, url, more...)
	person := terminaltest.Sit(t)
	terminaltest.SetSize(t, person.Terminal, columns, rows)
	shell.Stdin, shell.Stdout, shell.Stderr = person.Terminal, person.Terminal, person.Terminal
	if err := shell.Start(); err != nil {
		t.Fatal(err)
	}
	p := &programInShell{Person: person, directory: shell.Dir, ended: make(chan struct{})}
	go func() {
		defer close(p.ended)
		p.failure = shell.Wait()
	}()
	t.Cleanup(func() {
		if process := p.process(); process > 0 {
			_ = syscall.Kill(process, syscall.SIGKILL)
		}
		_ = shell.Process.Kill()
		<-p.ended
	})
	return p
}

func (p *programInShell) wrote(name string) string {
	body, _ := os.ReadFile(filepath.Join(p.directory, name))
	return strings.TrimSpace(string(body))
}

func (p *programInShell) process() int {
	process, _ := strconv.Atoi(p.wrote("pid"))
	return process
}

func wantSoon(t *testing.T, what string, seen func() string, matches func() bool) {
	t.Helper()
	wantWithin(t, 20*time.Second, what, seen, matches)
}

func wantWithin(t *testing.T, limit time.Duration, what string, seen func() string, matches func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); !matches(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no sign of %s:\n%s", what, seen())
		}
	}
}

func (p *programInShell) wantServer(t *testing.T, url string, from int) {
	t.Helper()
	wantSoon(t, "the server "+url, p.Seen, func() bool {
		if code := p.wrote("code"); code != "" {
			t.Fatalf("the program ended with code %s before it showed the server:\n%s", code, p.Seen())
		}
		return shows(p.Bytes()[from:], url)
	})
}

func shows(output, text string) bool {
	shown := terminaltest.Replay(output, columns, rows)
	return slices.Contains(shown.StillOn, "mode 1049 is true") && strings.Contains(shown.Text(), text)
}

func (p *programInShell) wantEnd(t *testing.T) {
	t.Helper()
	select {
	case <-p.ended:
		if p.failure != nil {
			t.Errorf("the shell: %v", p.failure)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("the program did not end:\n%s", p.Seen())
	}
	if before, after := p.wrote("before"), p.wrote("after"); before == "" || before != after {
		t.Errorf("the settings of the terminal are %q, want the ones before the program: %q", after, before)
	}
}

func (p *programInShell) wantEndWithin(t *testing.T, limit time.Duration, want string) {
	t.Helper()
	select {
	case <-p.ended:
	case <-time.After(limit):
		t.Fatalf("the program did not end in %s:\n%s", limit, p.Seen())
	}
	code := p.wrote("code")
	if code == "" {
		code = "0"
		if ended, failed := errors.AsType[*exec.ExitError](p.failure); failed {
			code = strconv.Itoa(ended.ExitCode())
		}
	}
	if code != want {
		t.Errorf("the program ends with %s, want %s", code, want)
	}
	requireCleanTerminal(t, p.AllBytes(t))
	if before, after := p.wrote("before"), p.wrote("after"); before != after {
		t.Errorf("the settings of the terminal are %q, want the ones before the program: %q", after, before)
	}
}

func requireCleanTerminal(t *testing.T, output string) terminaltest.Display {
	t.Helper()
	left := terminaltest.Replay(output, columns, rows)
	if len(left.StillOn) > 0 || len(left.Unknown) > 0 || left.Lines[0] != beforeTheProgram {
		t.Errorf("the program leaves on %q, writes the unknown sequences %q, and leaves this text:\n%s", left.StillOn, left.Unknown, left.Text())
	}
	return left
}

func TestASignalGivesTheTerminalBack(t *testing.T) {
	for name, signal := range map[string]syscall.Signal{
		"SIGTERM": syscall.SIGTERM, "SIGINT": syscall.SIGINT, "a hangup": syscall.SIGHUP,
	} {
		t.Run(name, func(t *testing.T) {
			url := servePerson(t)
			program := startInShell(t, runInShell, url)
			program.wantServer(t, url, 0)
			if err := syscall.Kill(program.process(), signal); err != nil {
				t.Fatal(err)
			}
			program.wantEnd(t)
			requireCleanTerminal(t, program.AllBytes(t))
			if code := program.wrote("code"); code != interruptedCode {
				t.Errorf("the program ends with %s, want %s", code, interruptedCode)
			}
		})
	}
}

func TestTheProgramEndsWhenItsTerminalGoesAway(t *testing.T) {
	url := servePerson(t)
	for name, test := range map[string]struct{ script, keys string }{
		"under sh":                       {runInShell, ""},
		"after Ctrl+Z under sh":          {runInShell, "\x1a"},
		"after Ctrl+Z without any shell": {runDirectly, "\x1a"},
	} {
		t.Run(name, func(t *testing.T) {
			screen, terminal := terminaltest.Open(t)
			terminaltest.SetSize(t, terminal, columns, rows)
			shell := shellCommand(t, test.script, url)
			shell.Stdin, shell.Stdout, shell.Stderr = terminal, terminal, terminal
			if err := shell.Start(); err != nil {
				t.Fatal(err)
			}
			program := &programInShell{directory: shell.Dir, ended: make(chan struct{})}
			go func() {
				defer close(program.ended)
				program.failure = shell.Wait()
			}()
			end := func() {
				if process := program.process(); process > 0 {
					_ = syscall.Kill(process, syscall.SIGKILL)
				}
				_ = shell.Process.Kill()
			}
			// The test reads in this goroutine, because a close during a read does not take the terminal away.
			watchdog := time.AfterFunc(20*time.Second, end)
			t.Cleanup(func() {
				watchdog.Stop()
				end()
				<-program.ended
			})
			if err := terminal.Close(); err != nil {
				t.Fatal(err)
			}
			var output strings.Builder
			for !shows(output.String(), url) {
				part := make([]byte, 4<<10)
				count, err := screen.Read(part)
				output.Write(part[:count])
				if err != nil {
					t.Fatalf("the program ended before it showed the server: %v\n%s", err, output.String())
				}
			}
			if test.keys != "" {
				if _, err := screen.WriteString(test.keys); err != nil {
					t.Fatal(err)
				}
				time.Sleep(shortWait)
			}
			watchdog.Stop()
			if err := screen.Close(); err != nil {
				t.Fatal(err)
			}
			wantWithin(t, shortWait, "the end of the program", output.String, func() bool {
				return errors.Is(syscall.Kill(program.process(), 0), syscall.ESRCH)
			})
		})
	}
}

func TestCtrlZWithNoShellThatCanGoOnKeepsTheProgramAlive(t *testing.T) {
	url := servePerson(t)
	for shell, script := range map[string]string{"under sh": runInShell, "without any shell": runDirectly} {
		for ending, test := range map[string]struct {
			end  func(t *testing.T, program *programInShell)
			code string
		}{
			"q":       {func(t *testing.T, program *programInShell) { program.Type(t, "q") }, "0"},
			"SIGTERM": {terminate, interruptedCode},
		} {
			t.Run(shell+", then "+ending, func(t *testing.T) {
				program := startInShell(t, script, url)
				program.wantServer(t, url, 0)
				for range 2 {
					program.Type(t, "\x1a")
					for deadline := time.Now().Add(time.Second); shows(program.Bytes(), url) && time.Now().Before(deadline); {
						time.Sleep(time.Millisecond)
					}
					wantWithin(t, shortWait, "the screen after Ctrl+Z", program.Seen, func() bool { return shows(program.Bytes(), url) })
				}
				test.end(t, program)
				program.wantEndWithin(t, shortWait, test.code)
			})
		}
	}
}

func TestAReasonOfOneLongWordDoesNotHoldTheProgram(t *testing.T) {
	word := strings.Repeat("x", 1<<20)
	url := serveCommands(t, revision.Client(), func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": connect.CodeInternal.String(), "message": word})
	})
	for name, test := range map[string]struct {
		end  func(t *testing.T, program *programInShell)
		code string
	}{
		"q":       {func(t *testing.T, program *programInShell) { program.Type(t, "q") }, "0"},
		"SIGTERM": {terminate, interruptedCode},
	} {
		t.Run(name, func(t *testing.T) {
			program := startInShell(t, runInShell, url)
			shown := func() bool { return shows(program.Bytes(), "xxxxxxxxxx") }
			for deadline := time.Now().Add(shortWait); !shown() && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
			if !shown() {
				t.Errorf("the program does not show the start of the reason:\n%s", program.Seen())
			}
			test.end(t, program)
			program.wantEndWithin(t, 2*time.Second, test.code)
		})
	}
}

func terminate(t *testing.T, program *programInShell) {
	t.Helper()
	if err := syscall.Kill(program.process(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
}

const (
	asShellEnv = "TSUNE_TEST_AS_SHELL"
	paused     = "=== the shell has the terminal ==="
)

func TestAsAShellHelper(t *testing.T) {
	binary := os.Getenv(asShellEnv)
	if binary == "" {
		t.Skip("only a helper of the test below")
	}
	// This does for one job what an interactive shell does, because sh does not go on in a script when a job stops.
	signal.Ignore(syscall.SIGTTOU)
	giveTerminalTo := func(group int) {
		if err := unix.IoctlSetPointerInt(0, unix.TIOCSPGRP, group); err != nil {
			t.Fatal(err)
		}
	}
	note := func(name, text string) {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	settings := func(name string) {
		stty := exec.Command("stty", "-g")
		stty.Stdin = os.Stdin
		body, err := stty.Output()
		if err != nil {
			t.Fatal(err)
		}
		note(name, string(body))
	}
	settings("before")
	fmt.Println(beforeTheProgram)
	job := exec.Command(binary)
	job.Stdin, job.Stdout, job.Stderr = os.Stdin, os.Stdout, os.Stderr
	job.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Foreground: true, Ctty: 0}
	if err := job.Start(); err != nil {
		t.Fatal(err)
	}
	note("pid", strconv.Itoa(job.Process.Pid))
	var status syscall.WaitStatus
	if _, err := syscall.Wait4(job.Process.Pid, &status, syscall.WUNTRACED, nil); err != nil {
		t.Fatal(err)
	}
	giveTerminalTo(syscall.Getpgrp())
	if status.Stopped() {
		settings("paused")
		fmt.Println(paused)
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
			t.Fatal(err)
		}
		giveTerminalTo(job.Process.Pid)
		if err := syscall.Kill(-job.Process.Pid, syscall.SIGCONT); err != nil {
			t.Fatal(err)
		}
		if _, err := syscall.Wait4(job.Process.Pid, &status, 0, nil); err != nil {
			t.Fatal(err)
		}
		giveTerminalTo(syscall.Getpgrp())
	}
	settings("after")
	note("code", strconv.Itoa(status.ExitStatus()))
	os.Exit(0)
}

func TestCtrlZPausesTheProgramAndTheShellBringsItBack(t *testing.T) {
	url := servePerson(t)
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program := startInShell(t, `"$HELPER" -test.run '^TestAsAShellHelper$' `, url, "HELPER="+helper)
	program.wantServer(t, url, 0)
	program.Type(t, "\x1a")
	wantSoon(t, "the shell", program.Seen, func() bool { return strings.Contains(program.Bytes(), paused) })
	output := program.Bytes()
	at := strings.Index(output, paused)
	requireCleanTerminal(t, output[:at])
	if before, now := program.wrote("before"), program.wrote("paused"); before == "" || now != before {
		t.Errorf("the settings of the terminal are %q during the pause, want the ones before the program: %q", now, before)
	}
	time.Sleep(time.Second)
	state, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(program.process())).CombinedOutput()
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(state)), "T") {
		t.Errorf("the state of the program is %q (%v) one second into the pause, want T", state, err)
	}
	if more := strings.TrimSpace(program.Bytes()[at+len(paused):]); more != "" {
		t.Errorf("the paused program writes %q", more)
	}

	program.Type(t, "\n")
	program.wantServer(t, url, at)
	program.Type(t, "q")
	program.wantEnd(t)
	requireCleanTerminal(t, program.AllBytes(t))
	if code := program.wrote("code"); code != "0" {
		t.Errorf("the program ends with %s, want 0", code)
	}
}

func TestNoOtherProgramGetsTheTokenOfTheProgram(t *testing.T) {
	url := servePerson(t)
	tools := t.TempDir()
	// A library asks tmux for its colors, and it can do this before main starts.
	record := "#!/bin/sh\nenv >>" + filepath.Join(tools, "environment") + "\n"
	if err := os.WriteFile(filepath.Join(tools, "tmux"), []byte(record), 0o755); err != nil {
		t.Fatal(err)
	}
	program := startInShell(t, runInShell, url,
		"PATH="+tools+":"+os.Getenv("PATH"), "TMUX=/nowhere/tmux,1,0", "TERM=tmux-256color", "GODEBUG=http2debug=0")
	program.wantServer(t, url, 0)

	shown, err := exec.Command("ps", "eww", "-p", strconv.Itoa(program.process())).CombinedOutput()
	if err != nil {
		t.Fatalf("ps: %v: %s", err, shown)
	}
	if !strings.Contains(string(shown), "GODEBUG=") {
		t.Fatalf("ps shows no environment at all, so this test proves nothing:\n%s", shown)
	}
	if strings.Contains(string(shown), "hidden-token") {
		t.Errorf("another process reads the token:\n%s", shown)
	}
	program.Type(t, "q")
	program.wantEnd(t)
	requireCleanTerminal(t, program.AllBytes(t))
	if given, err := os.ReadFile(filepath.Join(tools, "environment")); err == nil && strings.Contains(string(given), "hidden-token") {
		t.Errorf("tmux got the token:\n%s", given)
	}
}

func TestPlainTsuneInAPipePrintsTheHelp(t *testing.T) {
	url := servePerson(t)
	binary := buildBinary(t)
	run := func(args ...string) (stdout, stderr string) {
		t.Helper()
		command := exec.CommandContext(t.Context(), binary, args...)
		command.Dir = t.TempDir()
		command.Env = []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "TERM=xterm-256color", "TSUNE_URL=" + url, "TSUNE_TOKEN=hidden-token"}
		var out, errOut strings.Builder
		command.Stdout, command.Stderr = &out, &errOut
		requireExitCode(t, command.Run(), errOut.String(), 0)
		return out.String(), errOut.String()
	}
	help, _ := run("--help")
	stdout, stderr := run()
	if stdout != help || stderr != "" || !strings.Contains(help, "Available Commands:") || strings.Contains(stdout, "\x1b") {
		t.Errorf("stdout = %q, stderr = %q; want the help: %q", stdout, stderr, help)
	}
}
