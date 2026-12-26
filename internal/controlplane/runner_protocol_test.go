package controlplane_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/runs"
)

func TestARunnerIsGivenNoRunWhenNoneIsQueued(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	if run := p.NewRunner(t, "runner-1").Look(t); run != nil {
		t.Fatalf("run = %+v", run)
	}
}

func TestAHelloRecordsTheRunnerAndItsRunIsNamedAfterItsToken(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := p.StartJob(t, planetest.NewJob("k"))
	run := p.NewRunner(t, "runner-1").Next(t)
	if listed := p.Job(t, job.Id).Runs; len(listed) != 1 || listed[0].Id != run.RunID || listed[0].Runner != "runner-1" {
		t.Fatalf("runs = %v", listed)
	}
	fleet := planetest.Must(t, p.Operator.Runners.ListRunners, &tsunev1.ListRunnersRequest{})
	if len(fleet.Runners) != 1 || fleet.Runners[0].Name != "runner-1" || !slices.Equal(fleet.Runners[0].Harnesses, []string{"steps"}) {
		t.Fatalf("runners = %v", fleet.Runners)
	}
}

func TestARunnerThatDoesNotSayItsIsolationGetsOnlyJobsThatNeedNone(t *testing.T) {
	work := []runnerv1.Step{{Name: "work", Run: "echo hi"}}
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(
		factory.Pipeline{Name: "sealed", Isolation: runnerv1.IsolationProcess, Steps: work},
		factory.Pipeline{Name: "default", Steps: work},
	)})
	for _, pipeline := range []string{"sealed", "default"} {
		request := planetest.NewJob(pipeline)
		request.Pipeline = pipeline
		p.Queued(t, p.StartJob(t, request).Id)
	}
	ask := func(runner *planetest.Runner, hello string) *runnerv1.RunRequest {
		t.Helper()
		answer := p.WithToken(runner.Token).Post(t, planetest.ExchangePath, []byte(`{"hello":`+hello+`,"messages":[{"ready":{}}]}`))
		var response runnerv1.ExchangeResponse
		if err := json.Unmarshal([]byte(answer.Body), &response); err != nil || answer.Status != http.StatusOK {
			t.Fatalf("exchange with hello %s = %d: %s", hello, answer.Status, answer.Body)
		}
		for _, message := range response.Messages {
			if message.Run != nil {
				return message.Run
			}
		}
		return nil
	}

	first := p.NewRunner(t, "runner-1")
	if run := ask(first, `{"harnesses":["steps"]}`); run == nil || run.Pipeline != "default" {
		t.Fatalf("a runner that does not say its isolation got %+v, want the default pipeline's run", run)
	}
	if run := ask(first, `{"harnesses":["steps"],"isolation":"titanium"}`); run != nil {
		t.Fatalf("a runner with an unknown isolation got %+v, want nothing", run)
	}
	if run := ask(p.NewRunner(t, "sandboxed"), `{"harnesses":["steps"],"isolation":"process"}`); run == nil || run.Pipeline != "sealed" {
		t.Fatalf("a runner with process isolation got %+v, want the sealed pipeline's run", run)
	}
}

func TestARunCarriesNoSecrets(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	p.StartJob(t, planetest.NewJob("k"))
	runner := p.NewRunner(t, "runner-1")
	body, err := json.Marshal(runner.Next(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), runner.Token) || strings.Contains(strings.ToLower(string(body)), "gh_token") {
		t.Fatalf("run carries a secret: %s", body)
	}
}

func TestAHeartbeatEventsAndACompletionCarryARunToItsEnd(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := p.StartJob(t, planetest.NewJob("k"))
	runner := p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	if runner.Heartbeat(t, run.RunID) {
		t.Fatal("the heartbeat of a running run was answered with a cancel")
	}
	event, _ := json.Marshal(runnerv1.RunEvent{Sequence: 1, Type: "agent.message"})
	if ack := runner.SendEvents(t, run.RunID, event); ack != (runnerv1.Ack{RunID: run.RunID, Of: runnerv1.AckEvents, Cursor: 1}) {
		t.Fatalf("events ack = %+v", ack)
	}
	completion := runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}}
	if ack := runner.Report(t, run.RunID, completion); ack != (runnerv1.Ack{RunID: run.RunID, Of: runnerv1.AckCompletion}) {
		t.Fatalf("completion ack = %+v", ack)
	}
	p.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_DONE)

	if !runner.Heartbeat(t, run.RunID) {
		t.Fatal("the heartbeat of an ended run was not answered with a cancel")
	}
	for name, ack := range map[string]runnerv1.Ack{
		"completion": runner.Report(t, run.RunID, completion),
		"events":     runner.SendEvents(t, run.RunID, event),
	} {
		if ack.Error == "" || ack.Retry {
			t.Fatalf("%s after the end = %+v, want it refused for good", name, ack)
		}
	}
}

func TestAResultThatArrivesAgainChangesNothing(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := p.StartJob(t, planetest.NewJob("k"))
	runner := p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	runner.Complete(t, run.RunID, runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}, Tokens: new(int64(1200)), Cost: new(1.5)})
	before := p.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_DONE)
	if len(before.Runs) != 1 || before.Runs[0].GetTokens() != 1200 {
		t.Fatalf("runs = %+v", before.Runs)
	}

	for name, again := range map[string]runnerv1.Completion{
		"the same result": {State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}, Tokens: new(int64(1200)), Cost: new(1.5)},
		"another result":  {State: string(runs.Failed), Error: "lint failed", Tokens: new(int64(9000)), Cost: new(9.0)},
	} {
		if ack := runner.Report(t, run.RunID, again); ack.Error == "" || ack.Retry {
			t.Errorf("%s = %+v, want it refused for good", name, ack)
		}
		if after := p.Job(t, job.Id); !proto.Equal(before, after) {
			t.Errorf("%s changed the job from\n%v\nto\n%v", name, before, after)
		}
	}
}

func TestAResultThatArrivesSeveralTimesAtOnceIsTakenOnce(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := p.StartJob(t, planetest.NewJob("k"))
	runner := p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	completion := runnerv1.Completion{RunID: run.RunID, State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}, Tokens: new(int64(1200))}

	var taken atomic.Int64
	var sending sync.WaitGroup
	for range 8 {
		sending.Go(func() {
			answers, err := runner.Exchange(t, runnerv1.RunnerMessage{Completion: &completion})
			if err != nil || len(answers) != 1 || answers[0].Ack == nil {
				t.Errorf("answers = %+v, err = %v, want one ack", answers, err)
				return
			}
			if answers[0].Ack.Error == "" {
				taken.Add(1)
			}
		})
	}
	sending.Wait()
	if taken.Load() != 1 {
		t.Fatalf("the result was taken %d times, want once", taken.Load())
	}
	done := p.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_DONE)
	if len(done.Runs) != 1 || done.Runs[0].GetTokens() != 1200 {
		t.Fatalf("runs = %+v", done.Runs)
	}
}

func TestARunnerMessageThatCannotSucceedIsRefusedForGood(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "runner-1")
	if !runner.Heartbeat(t, "run_missing") {
		t.Fatal("the heartbeat of an unknown run was not answered with a cancel")
	}
	p.StartJob(t, planetest.NewJob("k"))
	run := runner.Next(t)
	if ack := runner.Report(t, run.RunID, runnerv1.Completion{State: "exploded"}); ack.Error == "" || ack.Retry {
		t.Fatalf("a completion in an unknown state = %+v", ack)
	}
	gap, _ := json.Marshal(runnerv1.RunEvent{Sequence: 9, Type: "x"})
	if ack := runner.SendEvents(t, run.RunID, gap); ack.Error == "" || ack.Retry {
		t.Fatalf("events after a gap = %+v", ack)
	}
	huge := json.RawMessage(`{"sequence":1,"type":"x","data":"` + strings.Repeat("a", runnerv1.MaxRunEventBatchBytes) + `"}`)
	if ack := runner.SendEvents(t, run.RunID, huge); ack.Error == "" || ack.Retry {
		t.Fatalf("events larger than a batch may be = %+v", ack)
	}
	if answer := p.WithToken(runner.Token).Post(t, planetest.ExchangePath, map[string]any{"messages": []any{map[string]any{"completion": "not an object"}}}); answer.Status != http.StatusBadRequest {
		t.Fatalf("a malformed message = %d: %s", answer.Status, answer.Body)
	}
	for _, message := range []runnerv1.RunnerMessage{{}, {Hello: &runner.Hello}, {Ready: &runnerv1.Ready{}, Heartbeat: &runnerv1.Heartbeat{RunID: run.RunID}}} {
		if _, err := runner.Exchange(t, message); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("message %+v: err = %v", message, err)
		}
	}
}

func TestAHeartbeatOfACancelledRunIsAnsweredWithACancel(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := p.StartJob(t, planetest.NewJob("k"))
	runner := p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	planetest.Must(t, p.Operator.Jobs.CancelJob, &tsunev1.CancelJobRequest{JobId: job.Id})
	if !runner.Heartbeat(t, run.RunID) {
		t.Fatal("the heartbeat of a cancelled run was not answered with a cancel")
	}
}

func TestAnExchangeWaitsForARunAndAnswersOnceOneIsQueued(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "runner-1")
	answered := make(chan *runnerv1.RunRequest, 1)
	go func() { answered <- runner.Ask(t, soon) }()
	select {
	case run := <-answered:
		t.Fatalf("answered before a run was queued: %+v", run)
	case <-time.After(2 * aMoment):
	}
	job := p.StartJob(t, planetest.NewJob("k"))
	select {
	case run := <-answered:
		if run == nil || run.JobID != job.Id {
			t.Fatalf("run = %+v, want one of job %s", run, job.Id)
		}
	case <-time.After(beforeTheNextLook):
		t.Fatal("the queue did not wake the exchange")
	}
}

func TestAnExchangeWaitsNoLongerThanItAskedTo(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "runner-1")
	start := time.Now()
	if run := runner.Ask(t, 50*time.Millisecond); run != nil {
		t.Fatalf("run = %+v, want none", run)
	}
	if waited := time.Since(start); waited < 50*time.Millisecond || waited > soon {
		t.Fatalf("waited %v, want about 50ms", waited)
	}
}

func TestARunnerIsRefusedWhenItClaimsMoreThanItsFirstHello(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "laptop")
	runner.Hello.Labels = []string{"linux"}
	if _, err := runner.Exchange(t); err != nil {
		t.Fatal(err)
	}
	runner.Hello.Labels = []string{"deploy", "linux"}
	_, err := runner.Exchange(t)
	if planetest.CodeOf(err) != connect.CodePermissionDenied || !strings.Contains(err.Error(), `label "deploy"`) || !strings.Contains(err.Error(), "Runners page") {
		t.Fatalf("err = %v", err)
	}
}

func TestAnOlderRunnerIsToldToUpdate(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.WithToken(p.NewRunner(t, "runner-1").Token)
	for _, call := range []string{"Exchange", "RefreshToken"} {
		answer := runner.Post(t, "/api/tsune.runner.v1.RunnerProtocol/"+call, struct{}{})
		var refusal struct{ Code, Message string }
		if err := json.Unmarshal([]byte(answer.Body), &refusal); err != nil || answer.Status < http.StatusBadRequest || refusal.Code != connect.CodeFailedPrecondition.String() || !strings.Contains(refusal.Message, "Update Tsune on the host of the runner") {
			t.Errorf("%s = %d %s, want a failed precondition that says what to update", call, answer.Status, answer.Body)
		}
	}
	for _, call := range []string{"Connect", "Exchange"} {
		if answer := p.Anyone().Post(t, "/api/tsune.runner.v1.RunnerProtocol/"+call, struct{}{}); answer.Status != http.StatusUnauthorized {
			t.Errorf("%s without a token = %d %s", call, answer.Status, answer.Body)
		}
	}
}

func TestARunnerThatIsOnlineDuringAnUpdateIsToldToUpdate(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	handler := p.Server.Handler(controlplane.RoleAll)
	var updated atomic.Bool
	server := startHTTP2(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if updated.Load() {
			r.URL.Path = strings.Replace(r.URL.Path, runnerv1.ServicePath, "/tsune.runner.v1.RunnerProtocol/", 1)
		}
		handler.ServeHTTP(w, r)
	}))
	log := logOfARunner(t, server.URL, p.NewRunner(t, "runner-1").Token)
	next := func(want string) {
		t.Helper()
		var seen []string
		for log.Scan() {
			if seen = append(seen, log.Text()); strings.Contains(log.Text(), want) {
				return
			}
		}
		t.Fatalf("no line has %q:\n%s", want, strings.Join(seen, "\n"))
	}
	next("connected to the control plane")
	updated.Store(true)
	server.CloseClientConnections()
	next("Update Tsune on the host of the runner")
}
