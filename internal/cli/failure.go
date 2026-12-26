package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	"github.com/LeonBerner/tsune/internal/platform/termtext"
	"github.com/LeonBerner/tsune/internal/runner"
)

// docs/commands.md has the same table.
type failureKind struct {
	name     string
	exitCode int
}

var (
	failed      = failureKind{"failed", 1}
	usage       = failureKind{"usage", 2}
	notFound    = failureKind{"not_found", 3}
	refused     = failureKind{"refused", 4}
	unreachable = failureKind{"unreachable", 5}
	unavailable = failureKind{"unavailable", 5}
	notAllowed  = failureKind{"not_allowed", 6}
	oldRevision = failureKind{"revision", 7}
	interrupted = failureKind{"interrupted", 130}
)

func kindOfAnswer(code connect.Code) failureKind {
	switch code {
	case connect.CodeInvalidArgument, connect.CodeOutOfRange:
		return usage
	case connect.CodeNotFound:
		return notFound
	case connect.CodeFailedPrecondition, connect.CodeAlreadyExists, connect.CodeAborted:
		return refused
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded, connect.CodeResourceExhausted, connect.CodeCanceled:
		return unavailable
	case connect.CodeUnauthenticated, connect.CodePermissionDenied:
		return notAllowed
	case connect.CodeUnimplemented:
		return oldRevision
	}
	return failed
}

type failure struct {
	kind       failureKind
	err        error
	fromServer bool
	// noPlane is for a check of the revision that got an error, because a control plane answers that check for everybody.
	noPlane bool
}

func (f *failure) Error() string { return f.err.Error() }
func (f *failure) Unwrap() error { return f.err }

func wrongUse(err error) error { return &failure{kind: usage, err: err} }

func kindOf(ctx context.Context, command *cobra.Command, started bool, err error) failureKind {
	if _, broke := errors.AsType[*runner.RuntimeError](err); broke {
		return failed
	}
	// A pipeline depends on the codes of the commands of a step, and none of them has --json.
	if command.HasParent() && command.Flags().Lookup(jsonFlag) == nil {
		return usage
	}
	if errors.Is(ctx.Err(), context.Canceled) && (errors.Is(err, context.Canceled) || errors.Is(err, os.ErrDeadlineExceeded)) {
		return interrupted
	}
	if known, ok := errors.AsType[*failure](err); ok {
		return known.kind
	}
	if started {
		return failed
	}
	return usage
}

// leftBehind is an error after which something exists or may exist. Ctrl+C keeps the note too.
type leftBehind struct {
	err  error
	note string
}

func (l *leftBehind) Error() string { return l.err.Error() + ". " + l.note }
func (l *leftBehind) Unwrap() error { return l.err }

func interruptedText(err error) string {
	if left, ok := errors.AsType[*leftBehind](err); ok {
		return "interrupted. " + left.note
	}
	return "interrupted"
}

// lostAnswer adds a note to an error that leaves open if the control plane did the work.
func lostAnswer(ctx context.Context, err error, note string) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return &leftBehind{ctx.Err(), note}
	}
	known, ok := errors.AsType[*failure](err)
	if !ok || known.kind != failed && known.kind.exitCode != unavailable.exitCode {
		return err
	}
	return &failure{kind: known.kind, err: &leftBehind{err, note}, fromServer: known.fromServer}
}

func canWorkLater(err error) (kind failureKind, can bool) {
	if known, ok := errors.AsType[*failure](err); ok && known.kind.exitCode == unavailable.exitCode {
		return known.kind, true
	}
	return unreachable, errors.Is(err, errNoControlPlane)
}

func errorText(err error) string {
	text := termtext.VisibleControls(err.Error())
	if known, ok := errors.AsType[*failure](err); ok && known.fromServer {
		// A line of the server must not look like one of this program.
		text = strings.ReplaceAll(text, "\n", "\n  ")
	}
	return text
}

type errorJSON struct {
	Error errorFields `json:"error"`
}

type errorFields struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	ExitCode int    `json:"exitCode"`
}

func printError(stderr io.Writer, kind failureKind, err error, asJSON bool) {
	if asJSON {
		if line, encodeErr := encodeJSON(errorJSON{errorFields{kind.name, err.Error(), kind.exitCode}}, ""); encodeErr == nil {
			_, _ = io.WriteString(stderr, line)
			return
		}
	}
	fmt.Fprintf(stderr, "tsune: %s\n", errorText(err))
}

func FailToStart(args []string, stderr io.Writer, err error) int {
	printError(stderr, failed, err, asksForJSON(args))
	return failed.exitCode
}

func wantsJSON(command *cobra.Command, args []string, flagsRead bool) bool {
	if flag := command.Flags().Lookup(jsonFlag); flag != nil && flag.Changed {
		return flag.Value.String() == "true"
	}
	if flagsRead && command.Flags().Parsed() {
		return false
	}
	return asksForJSON(args)
}

func asksForJSON(args []string) bool {
	asked := false
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if name, value, given := strings.Cut(arg, "="); name == "--"+jsonFlag {
			asked, _ = strconv.ParseBool(value)
			asked = asked || !given
		}
	}
	return asked
}
