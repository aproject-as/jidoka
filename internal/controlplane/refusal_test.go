package controlplane_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/identity"
)

type withToken struct {
	token string
	next  http.RoundTripper
}

func (w withToken) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	if w.token != "" {
		request.Header.Set("Authorization", "Bearer "+w.token)
	}
	return w.next.RoundTrip(request)
}

func overVersion(t *testing.T, version string) http.RoundTripper {
	t.Helper()
	protocols := new(http.Protocols)
	protocols.SetHTTP1(version == "HTTP/1.1")
	protocols.SetUnencryptedHTTP2(version == "HTTP/2")
	transport := &http.Transport{Protocols: protocols}
	t.Cleanup(transport.CloseIdleConnections)
	return transport
}

func reasonOf(t *testing.T, err error) (connect.Code, string) {
	t.Helper()
	var refused *connect.Error
	if !errors.As(err, &refused) {
		t.Fatalf("the call ended with %v, want a refusal", err)
	}
	return refused.Code(), refused.Message()
}

func TestEachProtocolSaysWhyACallIsRefused(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	callers := map[string]struct {
		token string
		code  connect.Code
	}{
		"no token":            {"", connect.CodeUnauthenticated},
		"an unknown token":    {"wrong", connect.CodeUnauthenticated},
		"a token of a runner": {p.NewRunner(t, "runner-1").Token, connect.CodePermissionDenied},
	}
	protocols := map[string][]connect.ClientOption{
		"Connect":           nil,
		"Connect with JSON": {connect.WithProtoJSON()},
		"gRPC":              {connect.WithGRPC()},
		"gRPC-web":          {connect.WithGRPCWeb()},
	}
	for who, caller := range callers {
		_, err := planetest.Call(t, p.WithToken(caller.token).Jobs.ListJobs, &tsunev1.ListJobsRequest{})
		code, reason := reasonOf(t, err)
		if code != caller.code || reason == "" {
			t.Fatalf("%s is refused with %v and %q, want %v and a reason", who, code, reason, caller.code)
		}
		for _, version := range []string{"HTTP/1.1", "HTTP/2"} {
			transport := overVersion(t, version)
			for protocol, options := range protocols {
				t.Run(who+", "+protocol+" over "+version, func(t *testing.T) {
					client := tsunev1connect.NewJobServiceClient(&http.Client{Transport: withToken{caller.token, transport}}, p.URL+"/api", options...)
					_, list := client.ListJobs(t.Context(), connect.NewRequest(&tsunev1.ListJobsRequest{}))
					_, all := planetest.Watch(t, client.WatchJobs, &tsunev1.WatchJobsRequest{}).End()
					_, one := planetest.Watch(t, client.WatchJob, &tsunev1.WatchJobRequest{JobId: "j_0123456789abcdef"}).End()
					for method, err := range map[string]error{"ListJobs": list, "WatchJobs": all, "WatchJob": one} {
						if gotCode, got := reasonOf(t, err); gotCode != code || got != reason {
							t.Errorf("%s is refused with %v and %q, want %v and %q", method, gotCode, got, code, reason)
						}
					}
				})
			}
		}
	}
}

func TestTheStreamOfARunnerSaysWhyItIsRefused(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	for who, test := range map[string]struct {
		token string
		code  connect.Code
	}{
		"an unknown token":    {"wrong", connect.CodeUnauthenticated},
		"a token of a person": {p.HostToken(t, "reader", identity.ScopeRead).Token, connect.CodePermissionDenied},
	} {
		runner := p.RunnerWith("runner-1", test.token)
		_, err := runner.Exchange(t)
		code, reason := reasonOf(t, err)
		if code != test.code {
			t.Fatalf("%s: a call is refused with %v, want %v", who, err, test.code)
		}
		if gotCode, got := reasonOf(t, runner.Connect(t, runnerv1.RunnerMessage{Hello: &runner.Hello}).End()); gotCode != code || got != reason {
			t.Errorf("%s: the stream is refused with %v and %q, want %v and %q", who, gotCode, got, code, reason)
		}
	}
}

func TestARefusedStreamAnswersInTheFormOfItsProtocol(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	ask := func(t *testing.T, contentType string) (*http.Response, []byte) {
		t.Helper()
		request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, p.URL+"/api"+tsunev1connect.JobServiceWatchJobsProcedure, bytes.NewReader([]byte{0, 0, 0, 0, 0}))
		if err != nil {
			t.Fatal(err)
		}
		if contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		answer, err := p.WithToken("wrong").HTTP.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer answer.Body.Close()
		body, err := io.ReadAll(answer.Body)
		if err != nil {
			t.Fatal(err)
		}
		return answer, body
	}
	type refusal struct{ Code, Message string }
	want := refusal{"unauthenticated", "invalid token"}

	for _, contentType := range []string{"application/connect+json", "application/connect+proto"} {
		t.Run(contentType, func(t *testing.T) {
			answer, body := ask(t, contentType)
			if answer.StatusCode != http.StatusOK || answer.Header.Get("Content-Type") != contentType {
				t.Fatalf("the answer is %d of the type %q, want 200 of the type of the request", answer.StatusCode, answer.Header.Get("Content-Type"))
			}
			if len(body) < 5 || body[0] != 2 || int(binary.BigEndian.Uint32(body[1:5])) != len(body)-5 {
				t.Fatalf("the body is %q, want one frame that ends the stream", body)
			}
			var end struct{ Error refusal }
			if err := json.Unmarshal(body[5:], &end); err != nil || end.Error != want {
				t.Errorf("the stream ends with %s, %v, want %+v", body[5:], err, want)
			}
		})
	}
	for _, contentType := range []string{"application/grpc", "application/grpc+proto", "application/grpc-web", "application/grpc-web+proto"} {
		t.Run(contentType, func(t *testing.T) {
			answer, body := ask(t, contentType)
			if answer.StatusCode != http.StatusOK || answer.Header.Get("Content-Type") != contentType || len(body) != 0 {
				t.Fatalf("the answer is %d of the type %q with the body %q, want 200 of the type of the request and no body", answer.StatusCode, answer.Header.Get("Content-Type"), body)
			}
			status, message := answer.Trailer.Get("Grpc-Status"), answer.Trailer.Get("Grpc-Message")
			if status == "" {
				status, message = answer.Header.Get("Grpc-Status"), answer.Header.Get("Grpc-Message")
			}
			if status != "16" || message != want.Message {
				t.Errorf("the status is %q with %q, want 16 with %q", status, message, want.Message)
			}
		})
	}
	for _, contentType := range []string{"application/json", "text/plain", ""} {
		t.Run("no stream, "+contentType, func(t *testing.T) {
			answer, body := ask(t, contentType)
			var got refusal
			if err := json.Unmarshal(body, &got); err != nil || got != want || answer.StatusCode != http.StatusUnauthorized || answer.Header.Get("Content-Type") != "application/json" {
				t.Errorf("the answer is %d: %s, want 401 with %+v as JSON", answer.StatusCode, body, want)
			}
		})
	}
}
