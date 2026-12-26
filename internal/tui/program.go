package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime/debug"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
)

// Server is the server that the person named, or the one of this machine.
type Server interface {
	// Connect looks for the server again with each call, and both of its answers are safe to show on a terminal.
	Connect(ctx context.Context) (address string, err error)
}

// Panic can hold a secret in its text, so mask it before you print it.
type Panic struct {
	value any
	stack []byte
}

func (p *Panic) Error() string { return fmt.Sprintf("panic: %v\n\n%s", p.value, p.stack) }

func Run(ctx context.Context, server Server, input io.Reader, output io.Writer, environment []string) error {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	shown := tea.NewProgram(&program{ctx: ctx, stop: stop, server: server},
		tea.WithInput(input), tea.WithOutput(output), tea.WithEnvironment(environment),
		tea.WithColorProfile(colorsOf(environment)), tea.WithoutSignalHandler(), tea.WithFilter(pauses(ctx, input)),
	)
	// With tea.WithContext, an end right after a pause leaves the key modes of the terminal on.
	defer context.AfterFunc(ctx, func() { shown.Send(tea.Quit()) })()
	_, err := shown.Run()
	if broken, ok := errors.AsType[*Panic](context.Cause(ctx)); ok {
		return broken
	}
	return err
}

// Without this, the library runs tmux to find the colors, and it ignores a NO_COLOR such as yes.
func colorsOf(environment []string) colorprofile.Profile {
	colors := colorprofile.Env(environment)
	if slices.ContainsFunc(environment, func(entry string) bool {
		value, found := strings.CutPrefix(entry, "NO_COLOR=")
		return found && value != ""
	}) {
		return min(colors, colorprofile.ASCII)
	}
	return colors
}

type program struct {
	ctx           context.Context
	stop          context.CancelCauseFunc
	server        Server
	now           state
	width, height int
}

func (p *program) Init() tea.Cmd { return p.guarded(p.connect) }

func (p *program) connect() tea.Msg {
	address, err := p.server.Connect(p.ctx)
	if err != nil {
		return notConnected{err.Error()}
	}
	return connected{address}
}

func (p *program) Update(message tea.Msg) (after tea.Model, next tea.Cmd) {
	defer p.stopOnPanic()
	// The library draws the model also after a panic, so it is never nil.
	after = p
	if size, ok := message.(tea.WindowSizeMsg); ok {
		p.width, p.height = size.Width, size.Height
	}
	p.now, next = update(p.now, message)
	return after, p.guarded(next)
}

func (p *program) View() (shown tea.View) {
	defer p.stopOnPanic()
	shown.AltScreen = true
	shown.Content = view(p.now, p.width, p.height)
	return shown
}

func (p *program) guarded(command tea.Cmd) tea.Cmd {
	if command == nil {
		return nil
	}
	return func() tea.Msg {
		defer p.stopOnPanic()
		return command()
	}
}

// The library prints a panic to os.Stderr with each secret in it, so code that can hold one must not panic into it.
func (p *program) stopOnPanic() {
	if value := recover(); value != nil {
		p.stop(&Panic{value, debug.Stack()})
	}
}
