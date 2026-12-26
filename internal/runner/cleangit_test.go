package runner

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestACheckpointOnAFullDiskGivesAnError(t *testing.T) {
	workspace := prepare(t, stepsRequest())
	runTestShell(t, workspace.Directory, "git clone --quiet '"+seedRemote(t, "", "")+"' .\necho x > x\n"+commitAll)
	base, err := noteBase(workspace, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := saveCheckpoint(workspace, base, "last")
	if err != nil {
		t.Fatal(err)
	}

	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	const full = "No space left on device"
	bin := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nfor word; do\n  if [ \"$word\" = init ]; then echo '%s' >&2; exit 128; fi\ndone\nexec '%s' \"$@\"\n", full, git)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	for name, use := range map[string]func() error{
		"save": func() error {
			checkpoint, err := saveCheckpoint(workspace, base, "last")
			if checkpoint != nil {
				t.Errorf("the checkpoint = %+v, want none", checkpoint)
			}
			return err
		},
		"restore": func() error { return restoreCheckpoint(t.Context(), workspace, saved, "", nil) },
	} {
		t.Run(name, func(t *testing.T) {
			temporary := t.TempDir()
			workspace.Environment = append(workspace.Environment, "TMPDIR="+temporary)
			defer func() {
				if cause := recover(); cause != nil {
					t.Errorf("it panics: %v", cause)
				}
				if left, err := filepath.Glob(filepath.Join(temporary, "tsune-checkpoint-*")); err != nil || len(left) > 0 {
					t.Errorf("the folders %q stay, err = %v", left, err)
				}
			}()
			if err := use(); err == nil || !strings.Contains(err.Error(), full) {
				t.Errorf("err = %v, want %q", err, full)
			}
		})
	}
}
