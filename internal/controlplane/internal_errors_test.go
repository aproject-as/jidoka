package controlplane_test

import (
	"net/http"
	"strings"
	"testing"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
)

func breaks(t *testing.T, p *planetest.Plane, table string) {
	t.Helper()
	if _, err := p.Stores.Database.Pool().ExecContext(t.Context(), `ALTER TABLE `+table+` RENAME TO `+table+`_moved`); err != nil {
		t.Fatal(err)
	}
}

func TestAFailureOnTheControlPlanesSideIsLoggedNotAnswered(t *testing.T) {
	const list = "/api/tsune.v1.JobService/ListJobs"
	p := planetest.Start(t, planetest.Options{}).Beside(t, planetest.Options{})

	breaks(t, p, "jobs")
	if answer := p.Operator.Post(t, list, map[string]any{}); answer.Status != http.StatusInternalServerError || strings.Contains(answer.Body, "jobs") || !strings.Contains(answer.Body, `"internal error"`) {
		t.Fatalf("a failed call answered %d: %s", answer.Status, answer.Body)
	}
	if !strings.Contains(p.Log.String(), "ListJobs") || !strings.Contains(p.Log.String(), "jobs") {
		t.Fatalf("log = %s, want the store's error", p.Log)
	}

	p.Log.Forget()
	breaks(t, p, "tokens")
	if answer := p.Operator.Post(t, list, map[string]any{}); answer.Status != http.StatusInternalServerError || strings.Contains(answer.Body, "tokens") || !strings.Contains(answer.Body, "internal error") {
		t.Fatalf("a failed token check answered %d: %s", answer.Status, answer.Body)
	}
	if !strings.Contains(p.Log.String(), "tokens") {
		t.Fatalf("log = %s, want the token check's error", p.Log)
	}
}

func TestAFailedCheckOfARunnerTokenIsLoggedNotAnswered(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "runner-1")
	breaks(t, p, "tokens")
	for procedure, call := range map[string]func() error{
		runnerv1.ExchangeProcedure: func() error {
			_, err := runner.Exchange(t)
			return err
		},
		runnerv1.RefreshTokenProcedure: func() error {
			_, err := runner.RefreshToken(t, "run_0123456789abcdef01234567")
			return err
		},
		runnerv1.ConnectProcedure: func() error {
			return runner.Connect(t, runnerv1.RunnerMessage{Hello: &runner.Hello}).End()
		},
	} {
		p.Log.Forget()
		if code, reason := reasonOf(t, call()); code != connect.CodeInternal || reason != "internal error" {
			t.Errorf("%s is refused with %v and %q, want an internal error with no detail", procedure, code, reason)
		}
		if log := p.Log.String(); !strings.Contains(log, procedure+" failed") || !strings.Contains(log, "tokens") {
			t.Errorf("after %s the log has %q, want the call and the error of the database", procedure, log)
		}
	}
}
