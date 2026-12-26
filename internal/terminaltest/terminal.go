//go:build darwin || linux

// Package terminaltest gives a test a terminal, so that a command can ask a person a question.
package terminaltest

import (
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Open returns both sides: the test reads and types at the screen, and the command gets the terminal.
func Open(t testing.TB) (screen, terminal *os.File) {
	t.Helper()
	screen, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = screen.Close() })
	name, err := unlock(int(screen.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	terminal, err = os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = terminal.Close() })
	return screen, terminal
}

// Person sees all that a command writes to the terminal, and can type an answer.
type Person struct {
	Terminal *os.File
	screen   *os.File
	left     chan struct{}
	mu       sync.Mutex
	seen     strings.Builder
}

func Sit(t testing.TB) *Person {
	t.Helper()
	screen, terminal := Open(t)
	person := &Person{Terminal: terminal, screen: screen, left: make(chan struct{})}
	go func() {
		defer close(person.left)
		_, _ = io.Copy(person, screen)
	}()
	return person
}

func (p *Person) Write(text []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen.Write(text)
}

func (p *Person) Seen() string { return strings.ReplaceAll(p.Bytes(), "\r\n", "\n") }

// Bytes is all that the terminal got, for Replay.
func (p *Person) Bytes() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seen.String()
}

// SeenAll is for a command that ended. Its last output can still be on the way to the screen.
func (p *Person) SeenAll(t testing.TB) string {
	t.Helper()
	return strings.ReplaceAll(p.AllBytes(t), "\r\n", "\n")
}

// AllBytes is to Bytes what SeenAll is to Seen.
func (p *Person) AllBytes(t testing.TB) string {
	t.Helper()
	const mark = "=== the command ended ==="
	timeout := time.After(10 * time.Second)
	if _, err := p.Terminal.WriteString(mark); err != nil {
		// macOS takes the terminal away when the program that owned it ends.
		select {
		case <-p.left:
		case <-timeout:
			t.Fatal("the terminal did not end")
		}
		return p.Bytes()
	}
	for {
		if seen, _, found := strings.Cut(p.Bytes(), mark); found {
			return seen
		}
		select {
		case <-timeout:
			t.Fatal("the terminal shows nothing more")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func SetSize(t testing.TB, terminal *os.File, columns, rows int) {
	t.Helper()
	size := &unix.Winsize{Col: uint16(columns), Row: uint16(rows)}
	if err := unix.IoctlSetWinsize(int(terminal.Fd()), unix.TIOCSWINSZ, size); err != nil {
		t.Fatal(err)
	}
}

func (p *Person) Type(t testing.TB, keys string) {
	t.Helper()
	if _, err := p.screen.WriteString(keys); err != nil {
		t.Fatal(err)
	}
}
