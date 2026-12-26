package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"unicode/utf8"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/platform/mask"
	"github.com/LeonBerner/tsune/internal/platform/termtext"
	"github.com/LeonBerner/tsune/internal/tui"
)

func showsProgram(words []string, stdin, stdout any) bool {
	kind := os.Getenv("TERM")
	return len(words) == 0 && kind != "" && kind != "dumb" && isTerminal(stdin) && isTerminal(stdout)
}

func runProgram(ctx context.Context, options *commandOptions, flags serverFlags) error {
	flags.token = cmp.Or(strings.TrimSpace(flags.token), strings.TrimSpace(os.Getenv(tokenEnv)))
	// Each program that starts from here gets the environment of this process.
	if err := os.Unsetenv(tokenEnv); err != nil {
		return err
	}
	if _, err := findControlPlane(options, flags); kindIs(err, usage) {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGHUP)
	defer stop()
	server := &serverOfPerson{options: options, flags: flags}
	server.token.Store(flags.token)
	err := tui.Run(ctx, server, options.stdin, options.stdout, os.Environ())
	if broken, ok := errors.AsType[*tui.Panic](err); ok {
		return &failure{kind: failed, err: fmt.Errorf("the terminal interface broke: %s", server.masked(broken.Error()))}
	}
	if ctx.Err() != nil {
		return &failure{kind: interrupted, err: ctx.Err()}
	}
	return err
}

func kindIs(err error, kind failureKind) bool {
	known, ok := errors.AsType[*failure](err)
	return ok && known.kind == kind
}

type serverOfPerson struct {
	options *commandOptions
	flags   serverFlags
	token   atomic.Value
}

func (s *serverOfPerson) Connect(ctx context.Context) (address string, err error) {
	plane, err := findControlPlane(s.options, s.flags)
	if err == nil {
		s.token.Store(plane.token)
		err = plane.checkRevision(ctx, anyRevision)
	}
	if err == nil {
		me := newClient(plane, operatorCallTimeout, tsunev1connect.NewIdentityServiceClient)
		_, err = me.GetMe(ctx, connect.NewRequest(&tsunev1.GetMeRequest{}))
	}
	if err != nil {
		return "", errors.New(startOfReason(s.masked(errorText(err))))
	}
	return termtext.VisibleControls(plane.shown()), nil
}

func (s *serverOfPerson) masked(text string) string {
	token, _ := s.token.Load().(string)
	return mask.MaskSecrets(text, token)
}

const (
	mostReason    = 4 << 10
	reasonCutMark = "…"
)

func startOfReason(text string) string {
	if len(text) <= mostReason {
		return text
	}
	end := mostReason - len(reasonCutMark)
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + reasonCutMark
}
