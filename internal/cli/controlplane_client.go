package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/strictyaml"
)

// The variables of an operator's command that name a control plane and hold its
// token.
const (
	urlEnv   = "TSUNE_URL"
	tokenEnv = "TSUNE_TOKEN"
)

var operatorCallTimeout = 30 * time.Second

var clientRevision = revision.Client()

type controlPlane struct{ url, token, tokenFile, configPath string }

type serverFlags struct{ url, token string }

func (f *serverFlags) add(command *cobra.Command, tokenKind string) {
	flags := command.Flags()
	if command.HasSubCommands() {
		flags = command.PersistentFlags()
	}
	flags.StringVar(&f.url, "url", "", "control plane URL (default $TSUNE_URL or the control plane that runs from ~/.tsune or from the directory of --config)")
	flags.StringVar(&f.token, "token", "", tokenKind+" (default $TSUNE_TOKEN or the token in state/commands.token). "+
		"The process list of this machine shows a token on the command line, so prefer TSUNE_TOKEN")
}

func newClient[T any](plane controlPlane, timeout time.Duration, create func(connect.HTTPClient, string, ...connect.ClientOption) T) T {
	return create(httpClient(timeout), plane.url+"/api", connect.WithInterceptors(planeCalls{plane}))
}

// commandTransport pings a quiet HTTP/2 connection, because a dead one stays in the pool and each new call uses it again.
var commandTransport = sync.OnceValue(func() http.RoundTripper {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.HTTP2 = &http.HTTP2Config{SendPingTimeout: 30 * time.Second, PingTimeout: 15 * time.Second}
	return transport
})

// httpClient follows no redirect, because the token is only for the address that the person gave.
func httpClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: commandTransport(), Timeout: timeout, CheckRedirect: func(next *http.Request, before []*http.Request) error {
		to, from := next.URL, before[0].URL
		if to.Scheme == from.Scheme && to.Host == from.Host {
			return errors.New("it redirects to another page on the same host, and a command follows no redirect. A proxy in front of it possibly needs a sign-in")
		}
		return fmt.Errorf("it redirects to %s://%s, and a command follows no redirect. If your control plane is at that address, give its full URL with --url or TSUNE_URL. If not, a proxy in front of it possibly needs a sign-in", to.Scheme, to.Host)
	}}
}

// planeCalls gives each call the token, and each error its kind.
type planeCalls struct{ plane controlPlane }

func (c planeCalls) sign(header http.Header) { header.Set("Authorization", "Bearer "+c.plane.token) }

func (c planeCalls) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, request connect.AnyRequest) (connect.AnyResponse, error) {
		c.sign(request.Header())
		response, err := next(ctx, request)
		if err != nil {
			return nil, c.plane.failed(err)
		}
		return response, nil
	}
}

func (c planeCalls) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		stream := next(ctx, spec)
		c.sign(stream.RequestHeader())
		return planeStream{stream, c.plane}
	}
}

func (planeCalls) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

type planeStream struct {
	connect.StreamingClientConn
	plane controlPlane
}

func (s planeStream) Send(message any) error { return s.failed(s.StreamingClientConn.Send(message)) }

func (s planeStream) Receive(message any) error {
	return s.failed(s.StreamingClientConn.Receive(message))
}

func (s planeStream) CloseRequest() error { return s.failed(s.StreamingClientConn.CloseRequest()) }

func (s planeStream) failed(err error) error {
	if err == nil || errors.Is(err, io.EOF) {
		return err
	}
	return s.plane.failed(err)
}

func (p controlPlane) shown() string { return withoutPassword(p.url) }

func withoutPassword(target string) string {
	if parsed, err := url.Parse(target); err == nil && parsed.Host != "" {
		if parsed.User == nil {
			return target
		}
		parsed.User = nil
		return parsed.String()
	}
	at := strings.LastIndex(target, "@")
	if at < 0 {
		return target
	}
	scheme, _, found := strings.Cut(target[:at], "://")
	if !found {
		return target[at+1:]
	}
	return scheme + "://" + target[at+1:]
}

func parseControlPlaneURL(target string) (*url.URL, error) {
	parsed, err := url.Parse(target)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, wrongUse(fmt.Errorf("invalid control plane URL %q", withoutPassword(target)))
	}
	return parsed, nil
}

func (p controlPlane) failed(err error) *failure {
	code := connect.CodeOf(err)
	answer, _ := errors.AsType[*connect.Error](err)
	switch {
	case !connect.IsWireError(err) && code == connect.CodeUnimplemented:
		return &failure{kind: oldRevision, err: fmt.Errorf("the server at %s does not know this call, so update the server, or the URL is not that of a control plane", p.shown())}
	case !connect.IsWireError(err) && (code == connect.CodeUnauthenticated || code == connect.CodePermissionDenied):
		return &failure{kind: notAllowed, err: fmt.Errorf("%s answers with %s and not as a control plane, so a proxy in front of it can need a sign-in", p.shown(), answer.Message())}
	case !connect.IsWireError(err):
		return &failure{kind: unreachable, err: fmt.Errorf("could not reach control plane at %s: %w", p.shown(), err)}
	case p.tokenFile != "" && code == connect.CodeUnauthenticated:
		return &failure{kind: notAllowed, err: replaceCommandsToken(unusableToken{p.tokenFile, "holds a token that the control plane refuses"}, "tsune start"+configFlag(p.configPath))}
	}
	return &failure{kind: kindOfAnswer(code), err: errors.New(cmp.Or(answer.Message(), code.String())), fromServer: true}
}

// anyRevision is for a command that works with each server that this program accepts.
const anyRevision int32 = 0

func (p controlPlane) checkRevision(ctx context.Context, needs int32) error {
	asking := tsunev1connect.NewServerServiceClient(httpClient(operatorCallTimeout), p.url+"/api")
	response, err := asking.GetServer(ctx, connect.NewRequest(&tsunev1.GetServerRequest{}))
	if connect.CodeOf(err) == connect.CodeUnimplemented {
		return &failure{kind: oldRevision, noPlane: true, err: fmt.Errorf("the server at %s reports no API revision, but this client has revision %d, so update the server, or the URL is not that of a control plane", p.shown(), clientRevision.Revision)}
	}
	if err != nil {
		failed := p.failed(err)
		failed.noPlane = true
		return failed
	}
	server := revision.Side{Revision: response.Msg.ApiRevision, OldestAccepted: response.Msg.OldestClientRevision}
	client := clientRevision
	client.OldestAccepted = max(client.OldestAccepted, needs)
	switch revision.Check(client, server) {
	case revision.UpdateServer:
		return &failure{kind: oldRevision, err: fmt.Errorf("the server at %s has API revision %d, but this client has revision %d and needs a server of revision %d or later, so update the server",
			p.shown(), server.Revision, client.Revision, client.OldestAccepted)}
	case revision.UpdateClient:
		return &failure{kind: oldRevision, err: fmt.Errorf("the server at %s has API revision %d and needs a client of revision %d or later, but this client has revision %d, so update the client",
			p.shown(), server.Revision, server.OldestAccepted, client.Revision)}
	}
	return nil
}

func missingConfig(configPath string) error {
	if configPath == "" {
		return nil
	}
	if link := strictyaml.BrokenLink(configPath); link != nil {
		return fmt.Errorf("%w: %w", errNoControlPlane, link)
	}
	if _, err := os.Stat(configPath); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: --config names %s, which does not exist", errNoControlPlane, configPath)
	}
	return nil
}

func dialControlPlane(ctx context.Context, options *commandOptions, flags serverFlags, needs int32) (controlPlane, error) {
	plane, err := findControlPlane(options, flags)
	if err != nil {
		return controlPlane{}, err
	}
	return plane, plane.checkRevision(ctx, needs)
}

func findControlPlane(options *commandOptions, flags serverFlags) (controlPlane, error) {
	target := cmp.Or(strings.TrimSpace(flags.url), strings.TrimSpace(os.Getenv(urlEnv)))
	token := cmp.Or(strings.TrimSpace(flags.token), strings.TrimSpace(os.Getenv(tokenEnv)))
	var local string
	if target == "" || token == "" {
		var err error
		if local, err = readControlPlaneURL(options.configPath); err != nil {
			switch {
			case target != "":
				return controlPlane{}, &failure{kind: notAllowed, err: fmt.Errorf("found no token for %s: %w", withoutPassword(target), err)}
			case errors.Is(err, errNoControlPlane):
				if missing := missingConfig(options.configPath); missing != nil {
					return controlPlane{}, wrongUse(missing)
				}
				return controlPlane{}, &failure{kind: unreachable, err: err}
			}
			return controlPlane{}, err
		}
	}
	target = cmp.Or(target, local)
	if _, err := parseControlPlaneURL(target); err != nil {
		return controlPlane{}, err
	}
	plane := controlPlane{url: strings.TrimRight(target, "/"), token: token, configPath: options.configPath}
	if token == "" {
		var err error
		if plane.token, plane.tokenFile, err = tokenOfThisMachine(options.configPath, target, local); err != nil {
			return controlPlane{}, &failure{kind: notAllowed, err: err}
		}
	}
	return plane, nil
}

func tokenOfThisMachine(configPath, target, local string) (token, path string, err error) {
	if path, err = statePath(configPath, commandsTokenFile); err != nil {
		return "", "", err
	}
	if !sameLoopbackAddress(target, local) {
		return "", "", fmt.Errorf("found no token for %s; %s is only for the control plane that runs beside it, at its loopback address. Pass --token or set TSUNE_TOKEN", withoutPassword(target), path)
	}
	token, err = readCommandsToken(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", "", fmt.Errorf("%s does not exist; tsune start%s makes it when the database is SQLite. For another control plane, make a token with tsune token create, then pass --token or set TSUNE_TOKEN", path, configFlag(configPath))
	}
	return token, path, replaceCommandsToken(err, "tsune start"+configFlag(configPath))
}
