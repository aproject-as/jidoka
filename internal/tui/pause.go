//go:build darwin || linux

package tui

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/unix"
)

const timeToStop = 300 * time.Millisecond

func pauses(ctx context.Context, input io.Reader) func(tea.Model, tea.Msg) tea.Msg {
	return func(_ tea.Model, message tea.Msg) tea.Msg {
		// The pause of the library waits forever when the kernel drops the SIGTSTP, because no shell can bring the program back.
		if _, ok := message.(tea.SuspendMsg); ok {
			return tea.Exec(pause{ctx, input}, nil)()
		}
		return message
	}
}

type pause struct {
	ctx   context.Context
	input io.Reader
}

func (p pause) Run() error {
	// Without a handler for SIGCONT, macOS can lose a SIGTERM that comes during the stop.
	continued := make(chan os.Signal, 1)
	signal.Notify(continued, syscall.SIGCONT)
	defer signal.Stop(continued)
	for {
		if err := syscall.Kill(0, syscall.SIGTSTP); err != nil {
			return err
		}
		// The process stops during this sleep, if it can stop.
		time.Sleep(timeToStop)
		// After bg, it stops again, because the library does not try again to take a terminal that it could not get.
		if p.ctx.Err() != nil || p.hasTerminal() {
			return nil
		}
	}
}

func (p pause) hasTerminal() bool {
	terminal, ok := p.input.(interface{ Fd() uintptr })
	if !ok {
		return true
	}
	group, err := unix.IoctlGetInt(int(terminal.Fd()), unix.TIOCGPGRP)
	return err != nil || group == unix.Getpgrp()
}

func (pause) SetStdin(io.Reader)  {}
func (pause) SetStdout(io.Writer) {}
func (pause) SetStderr(io.Writer) {}
