package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/internal/terminaltest"
)

func TestWrongUseEndsBeforeTheFirstScreen(t *testing.T) {
	for name, test := range map[string]struct {
		arrange func(t *testing.T) (args []string)
		says    string
	}{
		"a wrong --url": {func(*testing.T) []string { return []string{"--url", "nowhere", "--token", secretToken} }, `invalid control plane URL "nowhere"`},
		"a wrong TSUNE_URL": {func(t *testing.T) []string {
			t.Setenv(urlEnv, "ftp://127.0.0.1")
			t.Setenv(tokenEnv, secretToken)
			return nil
		}, "invalid control plane URL"},
		"a --config that does not exist": {func(t *testing.T) []string {
			return []string{"--config", filepath.Join(t.TempDir(), "config.yaml")}
		}, "does not exist"},
		"a --config that is a folder": {func(t *testing.T) []string { return []string{"--config", t.TempDir()} }, "is a folder"},
	} {
		t.Run(name, func(t *testing.T) {
			ownTerminal(t)
			program := openProgram(t, 200, 40, test.arrange(t)...)
			code, left := program.wantEnd(t)
			if seen := program.SeenAll(t); code != 2 || len(left.Modes) > 0 || !strings.Contains(seen, "tsune: ") || !strings.Contains(seen, test.says) {
				t.Errorf("code = %d and the terminal shows %q, want 2 and only %q", code, seen, test.says)
			}
		})
	}
}

func TestAWordOrAnUnknownTerminalGetsTheHelp(t *testing.T) {
	for name, test := range map[string]struct {
		term string
		args []string
	}{
		"a word after --": {"xterm-256color", []string{"--", "word"}},
		"an empty TERM":   {"", nil},
	} {
		t.Run(name, func(t *testing.T) {
			ownTerminal(t)
			t.Setenv("TERM", test.term)
			help := runCommand(t, "--help").stdout
			program := openProgram(t, 200, 100, test.args...)
			code, _ := program.wantEnd(t)
			if seen := strings.TrimPrefix(program.SeenAll(t), beforeTheProgram+"\n"); code != 0 || seen != help {
				t.Errorf("code = %d and the terminal shows %q, want 0 and the help", code, seen)
			}
		})
	}
}

func TestTheServerCannotShowTheTokenOfTheFile(t *testing.T) {
	ownTerminal(t)
	server := serveAnswers(t, nil, refuseWith(connect.CodeInternal, "the token "+secretToken+" is odd"))
	program := openProgram(t, 80, 24, "--config", writeStateFiles(t, server.URL, secretToken))
	program.wantSoon(t, "the reason", func(shown terminaltest.Display) bool {
		return strings.Contains(shown.Text(), "the token *** is odd")
	})
	program.quit(t)
}
