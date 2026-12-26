package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/LeonBerner/tsune/internal/step/contract"
)

const environmentFD = "TSUNE_ENVIRONMENT_FD"

// shownEnvironment are the variables that stay where other processes can read
// them. The Go runtime reads all but the last before any code here runs. The
// last is the mark by which a runner finds what its steps left running. None
// holds a secret.
var shownEnvironment = []string{"GODEBUG", "GOGC", "GOMAXPROCS", "GOMEMLIMIT", "GOTRACEBACK", "GORACE", "GOCOVERDIR", contract.ProcessOwnerEnv}

// Each command below these names hides its environment too.
var hiddenEnvironment = []string{"start", "runner", "eval start"}

// The kernel shows other processes of the user the environment a process started with, and on macOS
// the sandbox cannot prevent it. So this process starts over as itself, with the same PID, and
// takes its environment through a pipe.
func HideEnvironment(args []string) error {
	if descriptor := os.Getenv(environmentFD); descriptor != "" {
		return takeEnvironment(descriptor)
	}
	if !hidesEnvironment(args) || !startsWork(args) {
		return nil
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	// syscall.Pipe leaves the read end open across the exec.
	var pipe [2]int
	if err := syscall.Pipe(pipe[:]); err != nil {
		return fmt.Errorf("hide the environment: %w", err)
	}
	environment := os.Environ()
	// No one reads until this process is gone, so a write must not wait.
	if err := syscall.SetNonblock(pipe[1], true); err != nil {
		return fmt.Errorf("hide the environment: %w", err)
	}
	for body := []byte(strings.Join(environment, "\x00")); len(body) > 0; {
		written, err := syscall.Write(pipe[1], body)
		if errors.Is(err, syscall.EAGAIN) {
			return errors.New("the environment is too large to hide from other processes, over 64 KiB; start tsune with fewer variables")
		}
		if err != nil && !errors.Is(err, syscall.EINTR) {
			return fmt.Errorf("hide the environment: %w", err)
		}
		body = body[max(written, 0):]
	}
	_ = syscall.Close(pipe[1])
	shown := slices.DeleteFunc(slices.Clone(environment), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return !slices.Contains(shownEnvironment, name)
	})
	return fmt.Errorf("hide the environment: %w", syscall.Exec(executable, os.Args, append(shown, environmentFD+"="+strconv.Itoa(pipe[0]))))
}

func hidesEnvironment(args []string) bool {
	command, _, err := newRootCommand(&commandOptions{}).Find(args)
	if !command.HasParent() {
		return err == nil
	}
	path := command.CommandPath() + " "
	return slices.ContainsFunc(hiddenEnvironment, func(hidden string) bool { return strings.HasPrefix(path, "tsune "+hidden+" ") })
}

// Plain tsune that prints only the help must also work with an environment that is too large to hide.
func startsWork(args []string) bool {
	root := newRootCommand(&commandOptions{})
	if command, _, _ := root.Find(args); command.HasParent() {
		return true
	}
	return root.ParseFlags(args) == nil && showsProgram(root.Flags().Args(), os.Stdin, os.Stdout)
}

// takeEnvironment reads the environment HideEnvironment wrote. os.Setenv
// changes only this process's own copy, never what the kernel shows.
func takeEnvironment(descriptor string) error {
	number, err := strconv.Atoi(descriptor)
	if err != nil {
		return fmt.Errorf("%s: %w", environmentFD, err)
	}
	pipe := os.NewFile(uintptr(number), "environment")
	if pipe == nil {
		return fmt.Errorf("%s: %d is not open", environmentFD, number)
	}
	defer pipe.Close()
	body, err := io.ReadAll(pipe)
	if err != nil {
		return fmt.Errorf("%s: %w", environmentFD, err)
	}
	os.Clearenv()
	for entry := range strings.SplitSeq(string(body), "\x00") {
		if name, value, ok := strings.Cut(entry, "="); ok && name != "" {
			if err := os.Setenv(name, value); err != nil {
				return err
			}
		}
	}
	return nil
}
