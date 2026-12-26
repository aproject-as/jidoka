package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode"

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	"github.com/LeonBerner/tsune/internal/terminaltest"
)

const (
	beforeTheProgram = "$ tsune"
	leavesTheScreen  = "\x1b[?1049l"
)

type programOnTerminal struct {
	*terminaltest.Person
	columns, rows int
	settings      string
	stop          context.CancelFunc
	done          chan int
}

func ownTerminal(t *testing.T) (folder string) {
	t.Helper()
	folder = newMachine(t)
	for _, name := range []string{
		"NO_COLOR", "CLICOLOR", "CLICOLOR_FORCE", "COLORTERM", "COLUMNS", "LINES", "GOOGLE_CLOUD_SHELL", "SSH_TTY", "STY",
		"TEA_DEBUG", "TEA_TRACE", "TERM_PROGRAM", "TMUX", "TTY_FORCE", "WT_SESSION",
	} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TERM", "xterm-256color")
	return folder
}

func settingsOf(t *testing.T, terminal *os.File) string {
	t.Helper()
	command := exec.CommandContext(t.Context(), "stty", "-g")
	command.Stdin = terminal
	settings, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("stty: %v: %s", err, settings)
	}
	return string(settings)
}

func openProgram(t *testing.T, columns, rows int, args ...string) *programOnTerminal {
	t.Helper()
	p := &programOnTerminal{Person: terminaltest.Sit(t), columns: columns, rows: rows, done: make(chan int, 1)}
	terminaltest.SetSize(t, p.Terminal, columns, rows)
	if _, err := p.Terminal.WriteString(beforeTheProgram + "\n"); err != nil {
		t.Fatal(err)
	}
	p.settings = settingsOf(t, p.Terminal)
	ctx, cancel := context.WithCancel(t.Context())
	p.stop = cancel
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		p.done <- Execute(ctx, args, p.Terminal, p.Terminal, p.Terminal, "test")
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(20 * time.Second):
			t.Error("the program goes on after its context ended")
		}
	})
	return p
}

func (p *programOnTerminal) display() terminaltest.Display {
	return terminaltest.Replay(p.Bytes(), p.columns, p.rows)
}

func (p *programOnTerminal) wantSoon(t *testing.T, what string, matches func(shown terminaltest.Display) bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !matches(p.display()); time.Sleep(10 * time.Millisecond) {
		select {
		case code := <-p.done:
			p.done <- code
			t.Fatalf("the program ended with code %d before it showed %s:\n%s", code, what, p.AllBytes(t))
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("the program does not show %s:\n%s", what, p.display().Text())
		}
	}
}

func (p *programOnTerminal) wantFirstScreen(t *testing.T) {
	t.Helper()
	p.wantSoon(t, "a first screen", func(shown terminaltest.Display) bool {
		return slices.Contains(shown.Modes, "1049") && unwrapped(shown.Text()) != ""
	})
}

func (p *programOnTerminal) wantText(t *testing.T, text string) {
	t.Helper()
	p.wantSoon(t, text, func(shown terminaltest.Display) bool {
		return slices.Contains(shown.Modes, "1049") && strings.Contains(unwrapped(shown.Text()), unwrapped(text))
	})
}

func (p *programOnTerminal) wantEnd(t *testing.T) (code int, left terminaltest.Display) {
	t.Helper()
	select {
	case code = <-p.done:
		p.done <- code
	case <-time.After(20 * time.Second):
		t.Fatalf("the program did not end:\n%s", p.display().Text())
	}
	output := p.AllBytes(t)
	left = terminaltest.Replay(output, p.columns, p.rows)
	if len(left.StillOn) > 0 || len(left.Unknown) > 0 {
		t.Errorf("the program leaves this on: %q, and it writes the unknown sequences %q", left.StillOn, left.Unknown)
	}
	if settings := settingsOf(t, p.Terminal); settings != p.settings {
		t.Errorf("the settings of the terminal are %q, want the ones before the program: %q", settings, p.settings)
	}
	if mouse := slices.DeleteFunc(slices.Clone(left.Modes), func(mode string) bool {
		return !slices.Contains([]string{"9", "1000", "1001", "1002", "1003", "1005", "1006", "1015", "1016"}, mode)
	}); len(mouse) > 0 {
		t.Errorf("the program took the mouse with the modes %q", mouse)
	}
	if strings.Contains(output, secretToken) {
		t.Errorf("the terminal got the token:\n%q", output)
	}
	return code, left
}

func (p *programOnTerminal) quit(t *testing.T) {
	t.Helper()
	p.endWith(t, "q")
}

func (p *programOnTerminal) endWith(t *testing.T, keys string) {
	t.Helper()
	p.Type(t, keys)
	if code, left := p.wantEnd(t); code != 0 || strings.TrimSpace(left.Text()) != beforeTheProgram {
		t.Errorf("the program ends with code %d and leaves this, want 0 and only what was there before:\n%s", code, left.Text())
	}
}

func unwrapped(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r >= '─' && r <= '╿' {
			return -1
		}
		return r
	}, text)
}

func servePerson(t *testing.T) *recordingServer {
	t.Helper()
	return serveAnswers(t, nil, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+secretToken {
			refuseWith(connect.CodeUnauthenticated, "invalid token")(w, r)
			return
		}
		// An empty body is a valid answer of each method.
		w.Header().Set("Content-Type", r.Header.Get("Content-Type"))
	})
}

func TestTheProgramSaysToWhichServerItIsConnected(t *testing.T) {
	for name, find := range map[string]func(t *testing.T, folder, url string) (args []string){
		"the flags": func(_ *testing.T, _, url string) []string {
			return []string{"--url", url, "--token", secretToken}
		},
		"the variables": func(t *testing.T, _, url string) []string {
			t.Setenv(urlEnv, url)
			t.Setenv(tokenEnv, secretToken)
			return nil
		},
		"the server of this machine": func(t *testing.T, folder, url string) []string {
			lockFile(t, writeConfigFile(t, folder, "state/control-plane.json", fmt.Sprintf("{\"url\":%q}\n", url)), syscall.LOCK_EX)
			writeConfigFile(t, folder, "state/commands.token", secretToken+"\n")
			return nil
		},
		"the server beside --config": func(t *testing.T, _, url string) []string {
			return []string{"--config", writeStateFiles(t, url, secretToken)}
		},
		"an address with a password": func(_ *testing.T, _, url string) []string {
			return []string{"--url", strings.Replace(url, "://", "://octo:private-password@", 1), "--token", secretToken}
		},
	} {
		t.Run(name, func(t *testing.T) {
			folder := ownTerminal(t)
			server := servePerson(t)
			program := openProgram(t, 80, 24, find(t, folder, server.URL)...)
			program.wantSoon(t, server.URL+" on one line", func(shown terminaltest.Display) bool {
				return slices.ContainsFunc(shown.Lines, func(line string) bool { return strings.Contains(line, server.URL) })
			})
			program.quit(t)
			if strings.Contains(program.Bytes(), "private-password") {
				t.Errorf("the terminal got the password of the address:\n%q", program.Bytes())
			}
			calls := server.seen()
			if calls[0].path != getServerPath || strings.HasPrefix(calls[0].authorization, "Bearer") {
				t.Errorf("the first call is %+v, want the question for the revision with no token", calls[0])
			}
			if !slices.ContainsFunc(calls, func(call apiCall) bool { return call.authorization == "Bearer "+secretToken }) {
				t.Errorf("the calls are %+v, want one that proves that the server takes the token", calls)
			}
		})
	}
}

func TestTheProgramGivesTheReasonOfTheCommands(t *testing.T) {
	stopped := httptest.NewServer(http.NotFoundHandler())
	stopped.Close()
	with := func(url string) []string { return []string{"--url", url, "--token", secretToken} }
	for name, test := range map[string]struct {
		arrange func(t *testing.T) (args []string)
		says    string
	}{
		"no server": {func(*testing.T) []string { return nil }, "tsune start"},
		"no server beside --config": {func(t *testing.T) []string {
			return []string{"--config", writeStateFiles(t, "", "")}
		}, "tsune start --config"},
		"a server that is too old": {func(t *testing.T) []string {
			return with(serveServer(t, atRevision(revision.Side{Revision: 20, OldestAccepted: 10})).URL)
		}, "update the server"},
		"a server that is too new": {func(t *testing.T) []string {
			return with(serveServer(t, atRevision(revision.Side{Revision: 60, OldestAccepted: 50})).URL)
		}, "update the client"},
		"a refused token": {func(t *testing.T) []string {
			return []string{"--url", servePerson(t).URL, "--token", "another"}
		}, "invalid token"},
		"a refused token of the file": {func(t *testing.T) []string {
			return []string{"--config", writeStateFiles(t, servePerson(t).URL, "another")}
		}, "commands.token"},
		"no token": {func(t *testing.T) []string {
			return []string{"--url", servePerson(t).URL}
		}, "found no token"},
		"a redirect": {func(t *testing.T) []string {
			return with(httptestServer(t, http.RedirectHandler("http://127.0.0.1:1/elsewhere", http.StatusFound)))
		}, "it redirects to http://127.0.0.1:1"},
		"nothing listens": {func(*testing.T) []string { return with(stopped.URL) }, "could not reach control plane"},
		"a server that writes to the terminal": {func(t *testing.T) []string {
			return with(serveAnswers(t, nil, refuseWith(connect.CodeUnauthenticated, hostile+"\x1b[?1000h\ntsune: merged")).URL)
		}, `\x1b[?1000h`},
	} {
		t.Run(name, func(t *testing.T) {
			folder := ownTerminal(t)
			useClientRevision(t, revision.Side{Revision: 40, OldestAccepted: 30})
			args := test.arrange(t)
			command := runCommand(t, append([]string{"job", "list"}, args...)...)
			requireTextError(t, command, command.code)
			reason := strings.TrimPrefix(command.stderr, "tsune: ")
			if !strings.Contains(reason, test.says) {
				t.Fatalf("the command says %q, so this test proves nothing about %q", reason, test.says)
			}

			program := openProgram(t, 100, 40, args...)
			program.wantText(t, reason)
			program.quit(t)
			wantAbsent(t, folder)
		})
	}
}

func TestQAndCtrlCEndTheProgramAlsoWhileTheServerGivesNoAnswer(t *testing.T) {
	for name, keys := range map[string]string{"q": "q", "Ctrl+C": "\x03"} {
		t.Run(name, func(t *testing.T) {
			ownTerminal(t)
			asked := make(chan struct{}, 1)
			hung := recordCalls(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				select {
				case asked <- struct{}{}:
				default:
				}
				<-r.Context().Done()
			}))
			timeout := operatorCallTimeout
			operatorCallTimeout = time.Hour
			t.Cleanup(func() { operatorCallTimeout = timeout })
			program := openProgram(t, 80, 24, "--url", hung.URL, "--token", secretToken)
			program.wantFirstScreen(t)
			select {
			case <-asked:
			case <-time.After(20 * time.Second):
				t.Fatal("the program does not ask the server")
			}
			program.endWith(t, keys)
		})
	}
}

func TestAChangeOfTheSizeDrawsTheScreenAgain(t *testing.T) {
	ownTerminal(t)
	server := servePerson(t)
	program := openProgram(t, 80, 24, "--url", server.URL, "--token", secretToken)
	program.wantText(t, server.URL)
	resize := func(columns, rows int, what string, matches func(text string) bool) {
		t.Helper()
		before := len(program.Bytes())
		program.columns, program.rows = columns, rows
		terminaltest.SetSize(t, program.Terminal, columns, rows)
		program.wantSoon(t, what, func(terminaltest.Display) bool {
			// The kernel sends this only to a program that owns its terminal, and this one shares a process with the test.
			if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
				t.Fatal(err)
			}
			return matches(terminaltest.Replay(program.Bytes()[before:], columns, rows).Text())
		})
	}
	resize(24, 1, "that the window is too small", func(text string) bool { return strings.Contains(text, "small") })
	resize(100, 30, "the server again", func(text string) bool { return strings.Contains(text, server.URL) })
	program.quit(t)
}

var colorCode = regexp.MustCompile(`\x1b\[(?:[0-9:]*;)*(?:3[0-8]|4[0-8]|9[0-7]|10[0-7])[0-9;:]*m`)

func TestNoColorTurnsOffTheColorsWithAnyValue(t *testing.T) {
	for name, test := range map[string]struct {
		environment map[string]string
		color       bool
	}{
		"nothing":                    {nil, true},
		"an empty NO_COLOR":          {map[string]string{"NO_COLOR": ""}, true},
		"NO_COLOR=1":                 {map[string]string{"NO_COLOR": "1"}, false},
		"NO_COLOR=yes":               {map[string]string{"NO_COLOR": "yes"}, false},
		"NO_COLOR=0":                 {map[string]string{"NO_COLOR": "0"}, false},
		"NO_COLOR=false":             {map[string]string{"NO_COLOR": "false"}, false},
		"NO_COLOR and forced colors": {map[string]string{"NO_COLOR": "yes", "CLICOLOR_FORCE": "1", "COLORTERM": "truecolor"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			ownTerminal(t)
			for name, value := range test.environment {
				t.Setenv(name, value)
			}
			server := servePerson(t)
			program := openProgram(t, 80, 24, "--url", server.URL, "--token", secretToken)
			program.wantText(t, server.URL)
			program.quit(t)
			if found := colorCode.FindString(program.Bytes()); (found != "") != test.color {
				t.Errorf("the first color is %q, want a color: %t", found, test.color)
			}
		})
	}
}

const panicText = "the test broke this"

func TestAPanicGivesTheTerminalBackAndShowsNoToken(t *testing.T) {
	for name, arrange := range map[string]func(t *testing.T, folder string, drawn <-chan struct{}) (args []string){
		"in a call to the server": func(t *testing.T, _ string, drawn <-chan struct{}) []string {
			works := commandTransport
			commandTransport = func() http.RoundTripper { return panicsWithTheToken{works(), drawn} }
			t.Cleanup(func() { commandTransport = works })
			return []string{"--url", servePerson(t).URL, "--token", secretToken}
		},
		"before the program finds the server, with --token": func(t *testing.T, folder string, drawn <-chan struct{}) []string {
			panicInSearch(t, folder, drawn)
			return []string{"--token", secretToken}
		},
		"before the program finds the server, with TSUNE_TOKEN": func(t *testing.T, folder string, drawn <-chan struct{}) []string {
			panicInSearch(t, folder, drawn)
			t.Setenv(tokenEnv, secretToken)
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			folder := ownTerminal(t)
			drawn := make(chan struct{})
			args := arrange(t, folder, drawn)
			person := terminaltest.Sit(t)
			errorOutput := os.Stderr
			t.Cleanup(func() { os.Stderr = errorOutput })
			// A library can write its report of a panic past the writer that Execute gets.
			os.Stderr = person.Terminal

			program := openProgram(t, 80, 24, args...)
			program.wantFirstScreen(t)
			close(drawn)
			code, _ := program.wantEnd(t)

			if code != 1 {
				t.Errorf("code = %d, want 1", code)
			}
			output := program.AllBytes(t)
			at := strings.LastIndex(output, leavesTheScreen)
			if at < 0 {
				t.Fatalf("the program did not leave the alternate screen:\n%q", output)
			}
			report := output[at+len(leavesTheScreen):] + person.SeenAll(t)
			if !strings.Contains(report, panicText) {
				t.Errorf("the terminal shows this after a panic, want %q in it:\n%s", panicText, report)
			}
			if strings.Contains(report, secretToken) {
				t.Errorf("the report of a panic shows the token:\n%s", report)
			}
		})
	}
}

type panicsWithTheToken struct {
	next  http.RoundTripper
	drawn <-chan struct{}
}

func (p panicsWithTheToken) RoundTrip(request *http.Request) (*http.Response, error) {
	if token := request.Header.Get("Authorization"); token != "" {
		<-p.drawn
		panic(errors.New(panicText + " with " + token))
	}
	return p.next.RoundTrip(request)
}

func panicInSearch(t *testing.T, folder string, drawn <-chan struct{}) {
	t.Helper()
	lockFile(t, writeConfigFile(t, folder, "state/control-plane.json", "{\"url\":\"http://127.0.0.1:1\"}\n"), syscall.LOCK_EX)
	works := flock
	flock = func(file *os.File, how int) error {
		// The command also looks for the server before the first screen.
		if strings.Contains(string(debug.Stack()), "/internal/tui.") {
			<-drawn
			panic(errors.New(panicText + " with " + secretToken))
		}
		return works(file, how)
	}
	t.Cleanup(func() { flock = works })
}

func TestAReasonBeforeTheServerIsFoundShowsNoToken(t *testing.T) {
	ownTerminal(t)
	config := writeConfigFile(t, filepath.Join(t.TempDir(), secretToken), "config.yaml", "")
	program := openProgram(t, 200, 40, "--config", config, "--token", secretToken)
	program.wantText(t, "no control plane runs from")
	program.quit(t)
}

func TestTheConnectedProgramHasNoTokenInItsEnvironment(t *testing.T) {
	ownTerminal(t)
	server := servePerson(t)
	t.Setenv(urlEnv, server.URL)
	t.Setenv(tokenEnv, secretToken)
	program := openProgram(t, 80, 24)
	program.wantText(t, server.URL)
	if _, found := os.LookupEnv(tokenEnv); found {
		t.Errorf("the environment of the connected program still has %s", tokenEnv)
	}
	program.quit(t)
}

func TestTheProgramKeepsAtMostFourKilobytesOfAReason(t *testing.T) {
	const most, cutMark = 4 << 10, "…"
	for name, test := range map[string]struct {
		message string
		cut     bool
	}{
		"a reason below the limit":    {strings.Repeat("word ", 700) + "end", false},
		"many words":                  {strings.Repeat("word ", 2000) + "end", true},
		"one long word":               {strings.Repeat("x", 10_000) + "end", true},
		"characters of several bytes": {strings.Repeat("漢", 4000) + "end", true},
	} {
		t.Run(name, func(t *testing.T) {
			ownTerminal(t)
			server := serveAnswers(t, nil, refuseWith(connect.CodeInternal, test.message))
			program := openProgram(t, 200, 100, "--url", server.URL, "--token", secretToken)
			program.wantText(t, "Not connected:")
			program.quit(t)
			output := program.Bytes()
			last := terminaltest.Replay(output[:strings.LastIndex(output, leavesTheScreen)], program.columns, program.rows).Text()
			_, seen, _ := strings.Cut(unwrapped(last), unwrapped("Not connected:"))
			whole := unwrapped(test.message)
			kept, _, marked := strings.Cut(seen, cutMark)
			switch {
			case marked != test.cut:
				t.Errorf("the screen has the mark %s: %t, want %t:\n%s", cutMark, marked, test.cut, last)
			case !test.cut && !strings.HasPrefix(seen, whole):
				t.Errorf("the screen does not show all of the reason:\n%s", last)
			case test.cut && (!strings.HasPrefix(whole, kept) || len(kept) > most || len(kept) < most/2):
				t.Errorf("the screen shows %d bytes before the mark, want the start of the reason with at most %d:\n%s", len(kept), most, last)
			}
		})
	}
}

func TestTheCutOfAReasonShowsNoPartOfTheToken(t *testing.T) {
	ownTerminal(t)
	token := secretToken + strings.Repeat("0123456789", 20)
	server := serveAnswers(t, nil, refuseWith(connect.CodeInternal, strings.Repeat(token+" ", 100)))
	program := openProgram(t, 200, 100, "--url", server.URL, "--token", token)
	program.wantText(t, "Not connected: ***")
	program.quit(t)
}

func TestTsuneWithoutATerminalPrintsTheHelp(t *testing.T) {
	help := func(t *testing.T) string {
		t.Helper()
		got := runCommand(t, "--help")
		if got.code != 0 || !strings.Contains(got.stdout, "Available Commands:") {
			t.Fatalf("got %+v, want the help", got)
		}
		return got.stdout
	}
	for name, test := range map[string]struct{ input, output, dumb bool }{
		"nothing is a terminal":           {false, false, false},
		"the output goes to a program":    {true, false, false},
		"the input comes from a program":  {false, true, false},
		"a terminal that can only print":  {true, true, true},
		"no terminal and a dumb terminal": {false, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			ownTerminal(t)
			if test.dumb {
				t.Setenv("TERM", "dumb")
			}
			server := servePerson(t)
			t.Setenv(urlEnv, server.URL)
			t.Setenv(tokenEnv, secretToken)
			person := terminaltest.Sit(t)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			input, err := os.Open(os.DevNull)
			if err != nil {
				t.Fatal(err)
			}
			defer input.Close()
			output, err := os.Create(filepath.Join(t.TempDir(), "output"))
			if err != nil {
				t.Fatal(err)
			}
			defer output.Close()
			if test.input {
				input = person.Terminal
			}
			if test.output {
				output = person.Terminal
			}

			code := Execute(ctx, nil, input, output, output, "test")

			var printed string
			if test.output {
				printed = person.SeenAll(t)
			} else if body, err := os.ReadFile(output.Name()); err != nil {
				t.Fatal(err)
			} else {
				printed = string(body)
				if seen := person.SeenAll(t); seen != "" {
					t.Errorf("the terminal got %q, want nothing", seen)
				}
			}
			if want := help(t); code != 0 || printed != want {
				t.Errorf("code = %d, output = %q; want 0 and the help: %q", code, printed, want)
			}
			if calls := server.seen(); len(calls) != 0 {
				t.Errorf("the server got %+v, want no call", calls)
			}
		})
	}
}

func TestOnlyPlainTsuneStartsTheProgram(t *testing.T) {
	for _, args := range [][]string{
		{"--help"}, {"-h"}, {"help"}, {"version"}, {"help", "job"}, {"job"}, {"nosuch"}, {"--nosuch"}, {"--url", "http://127.0.0.1:1", "nosuch"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			ownTerminal(t)
			piped := runCommand(t, args...)
			program := openProgram(t, 200, 100, args...)
			code, left := program.wantEnd(t)
			seen := strings.TrimPrefix(program.SeenAll(t), beforeTheProgram+"\n")
			if code != piped.code || seen != piped.stdout+piped.stderr {
				t.Errorf("code = %d and the terminal shows %q, want the same as in a pipe: %+v", code, seen, piped)
			}
			if len(left.Modes) > 0 || strings.Contains(seen, "\x1b") {
				t.Errorf("the terminal got %q, want only text", seen)
			}
			wrong := slices.ContainsFunc(args, func(arg string) bool { return strings.Contains(arg, "nosuch") })
			if want := map[bool]int{false: 0, true: 2}[wrong]; code != want {
				t.Errorf("code = %d, want %d", code, want)
			}
			if wrong && !strings.HasPrefix(seen, "tsune: unknown ") {
				t.Errorf("the terminal shows %q, want the wrong name", seen)
			}
		})
	}
}

func TestTheFlagsOfPlainTsuneAreForNoCommand(t *testing.T) {
	root := rootForTests()
	for name, says := range map[string]string{"url": urlEnv, "token": "process list"} {
		flag := root.Flags().Lookup(name)
		if flag == nil || !strings.Contains(flag.Usage, says) {
			t.Errorf("plain tsune has the flag --%s as %+v, want one whose help says %q", name, flag, says)
		}
		if root.PersistentFlags().Lookup(name) != nil {
			t.Errorf("each command inherits --%s from plain tsune", name)
		}
	}
	got := runCommand(t, "version", "--url", "http://127.0.0.1:1")
	requireTextError(t, got, 2)
	if !strings.Contains(got.stderr, "unknown flag: --url") {
		t.Errorf("tsune version --url says %q, want that it has no such flag", got.stderr)
	}
}
