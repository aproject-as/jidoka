package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestOnlyTheseCommandsHideTheirEnvironment(t *testing.T) {
	hide := []string{"tsune", "tsune start", "tsune runner", "tsune runner start", "tsune runner check", "tsune eval start"}
	seen := 0
	var check func(command *cobra.Command)
	check = func(command *cobra.Command) {
		path := command.CommandPath()
		want := slices.Contains(hide, path)
		if want {
			seen++
		}
		words := strings.Fields(path)[1:]
		for _, args := range [][]string{
			words,
			slices.Concat([]string{"--config", "start"}, words),
			slices.Concat([]string{"--config=runner"}, words),
			slices.Concat(words, []string{"--config", "settings.yaml", "--help"}),
			slices.Concat(words, []string{"--", "-x"}),
		} {
			if got := hidesEnvironment(args); got != want {
				t.Errorf("tsune %s hides its environment: %t, want %t", strings.Join(args, " "), got, want)
			}
		}
		for _, sub := range command.Commands() {
			check(sub)
		}
	}
	check(rootForTests())
	if seen != len(hide) {
		t.Errorf("found %d of the commands %q", seen, hide)
	}
}

func TestAWordOfAPersonDoesNotHideTheEnvironment(t *testing.T) {
	for text, want := range map[string]bool{
		"runner --config runner.yaml start": true,
		"--config runner.yaml runner start": true,
		"start --role api":                  true,
		"job start runner":                  false,
		"job list --source runner":          false,
		"job show start":                    false,
		"token create runner":               false,
		"nope start":                        false,
		"":                                  true,
		"--url http://127.0.0.1:1":          true,
		"--url http://127.0.0.1:1 job list": false,
	} {
		if got := hidesEnvironment(strings.Fields(text)); got != want {
			t.Errorf("tsune %s hides its environment: %t, want %t", text, got, want)
		}
	}
}
