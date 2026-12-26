package controlplane_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/runs"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

var (
	stepsStartedAt = time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	eventsAt       = time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
)

func progressOf(page *tsunev1.GetJobResponse) string {
	var steps []string
	for _, step := range page.Progress {
		steps = append(steps, step.Name+":"+strings.ToLower(strings.TrimPrefix(step.State.String(), "STEP_STATE_")))
	}
	return strings.Join(steps, " ")
}

func wantProgress(t *testing.T, when string, page *tsunev1.GetJobResponse, want string) {
	t.Helper()
	if got := progressOf(page); got != want {
		t.Fatalf("%s: progress = %q\nwant %q", when, got, want)
	}
}

func ranSteps(completion runnerv1.Completion, steps ...string) runnerv1.Completion {
	completion.Stages = nil
	for index, step := range steps {
		name, state, _ := strings.Cut(step, ":")
		stage := runnerv1.StageResult{Name: name, Kind: "step", State: state}
		switch state {
		case runnerv1.StageOutcomeResumed:
			stage.State, stage.Outcome = runnerv1.StageSkipped, runnerv1.StageOutcomeResumed
		case runnerv1.StageSkipped, runnerv1.StageWaiting:
		default:
			stage.StartedAt, stage.DurationMillis = stepsStartedAt.Add(time.Duration(index)*time.Minute), 5000
		}
		completion.Stages = append(completion.Stages, stage)
	}
	return completion
}

func pausedAfterTheSpec() runnerv1.Completion {
	return ranSteps(pausedAtTheSpec("Go?"), "checkout:succeeded", "spec:succeeded", "approve-spec:waiting", "implement:skipped", "publish:skipped")
}

func TestGetJobSaysWhichStepWorksWhileARunWorks(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	runner := p.NewRunner(t, "runner-1")
	job := p.StartJob(t, planetest.NewJob("works")).Id
	const pending = "checkout:pending spec:pending approve-spec:pending implement:pending publish:pending"
	wantProgress(t, "in the queue", p.Job(t, job), pending)
	run := runner.Next(t).RunID
	wantProgress(t, "with a runner and no step", p.Job(t, job), pending)

	sendEvents(t, runner, run, stepEvent(1, "checkout"), outputEvent(2, "stdout", "Cloning\n"), stepEvent(3, "spec"), outputEvent(4, "stdout", contract.ActionPrefix+"Read .env\nno new line"))
	page := p.Job(t, job)
	wantProgress(t, "at its second step", page, "checkout:succeeded spec:running approve-spec:pending implement:pending publish:pending")
	for index, want := range []*tsunev1.StepProgress{
		{Name: "checkout", State: tsunev1.StepState_STEP_STATE_SUCCEEDED, RunId: run},
		{Name: "spec", State: tsunev1.StepState_STEP_STATE_RUNNING, StartedAt: timestamppb.New(eventsAt), RunId: run},
	} {
		if !proto.Equal(page.Progress[index], want) {
			t.Errorf("step = %v, want %v and nothing that the step printed", page.Progress[index], want)
		}
	}
	if len(page.Runs) != 1 || len(page.Runs[0].Steps) != 0 {
		t.Errorf("runs = %v, want one run with no results before it ends", page.Runs)
	}
}

func TestGetJobKeepsTheStepsBeforeAGate(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	runner := p.NewRunner(t, "runner-1")
	job := p.StartJob(t, planetest.NewJob("gate")).Id
	first := runner.Next(t).RunID
	runner.Complete(t, first, pausedAfterTheSpec())
	wantProgress(t, "at the gate", p.WaitForState(t, job, tsunev1.JobState_JOB_STATE_WAITING), "checkout:succeeded spec:succeeded approve-spec:waiting implement:pending publish:pending")

	planetest.Must(t, p.Operator.Jobs.ApproveGate, &tsunev1.ApproveGateRequest{JobId: job})
	wantProgress(t, "after the approval", p.Job(t, job), "checkout:succeeded spec:succeeded approve-spec:approved implement:pending publish:pending")
	resumed := runner.Next(t)
	sendEvents(t, runner, resumed.RunID, stepEvent(1, "checkout"))
	page := p.Job(t, job)
	wantProgress(t, "at the checkout of the next run", page, "checkout:running spec:succeeded approve-spec:approved implement:pending publish:pending")
	if implement := page.Progress[3]; implement.RunId != "" {
		t.Errorf("implement = %v, want no run before it starts", implement)
	}
	if step := page.Progress[0]; step.RunId != resumed.RunID || !step.StartedAt.AsTime().Equal(eventsAt) || step.Duration != nil {
		t.Errorf("checkout = %v, want the next run and its start, and no time that it took before", step)
	}

	runner.Complete(t, resumed.RunID, ranSteps(planetest.Succeeded("Built."), "checkout:succeeded", "spec:resumed", "approve-spec:resumed", "implement:succeeded", "publish:succeeded"))
	page = p.WaitForState(t, job, tsunev1.JobState_JOB_STATE_DONE)
	wantProgress(t, "at the end", page, "checkout:succeeded spec:succeeded approve-spec:approved implement:succeeded publish:succeeded")
	ran := func(run, name string, state tsunev1.StepState, minute int) *tsunev1.StepProgress {
		return &tsunev1.StepProgress{RunId: run, Name: name, State: state, StartedAt: timestamppb.New(stepsStartedAt.Add(time.Duration(minute) * time.Minute)), Duration: durationpb.New(5 * time.Second)}
	}
	for index, want := range []*tsunev1.StepProgress{
		ran(first, "checkout", tsunev1.StepState_STEP_STATE_SUCCEEDED, 0), ran(first, "spec", tsunev1.StepState_STEP_STATE_SUCCEEDED, 1),
		{Name: "approve-spec", State: tsunev1.StepState_STEP_STATE_APPROVED, RunId: first}, ran(resumed.RunID, "implement", tsunev1.StepState_STEP_STATE_SUCCEEDED, 3),
	} {
		if !proto.Equal(page.Progress[index], want) {
			t.Errorf("step = %v, want %v", page.Progress[index], want)
		}
	}
}

func TestGetJobStartsTheStepsAgainWhenAPersonSendsTheJobBack(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	runner := p.NewRunner(t, "runner-1")
	job := p.StartJob(t, planetest.NewJob("back")).Id
	first := runner.Next(t).RunID
	runner.Complete(t, first, pausedAfterTheSpec())
	p.WaitForState(t, job, tsunev1.JobState_JOB_STATE_WAITING)
	planetest.Must(t, p.Operator.Jobs.SendBackGate, &tsunev1.SendBackGateRequest{JobId: job, Message: "Say why.", RunId: first})
	p.Queued(t, job)
	wantProgress(t, "in the queue again", p.Job(t, job), "checkout:succeeded spec:pending approve-spec:pending implement:pending publish:pending")

	again := runner.Next(t).RunID
	sendEvents(t, runner, again, stepEvent(1, "checkout"), stepEvent(2, "spec"))
	wantProgress(t, "at the step that it went back to", p.Job(t, job), "checkout:succeeded spec:running approve-spec:pending implement:pending publish:pending")
	runner.Complete(t, again, pausedAfterTheSpec())
	wantProgress(t, "at the gate again", p.WaitForState(t, job, tsunev1.JobState_JOB_STATE_WAITING), "checkout:succeeded spec:succeeded approve-spec:waiting implement:pending publish:pending")
}

func TestGetJobShowsTheStepAtWhichAPersonCancelledTheJob(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	runner := p.NewRunner(t, "runner-1")
	job := p.StartJob(t, planetest.NewJob("cancelled")).Id
	run := runner.Next(t).RunID
	sendEvents(t, runner, run, stepEvent(1, "checkout"), stepEvent(2, "spec"))
	planetest.Must(t, p.Operator.Jobs.CancelJob, &tsunev1.CancelJobRequest{JobId: job})
	wantProgress(t, "until the runner stops", p.Job(t, job), "checkout:succeeded spec:running approve-spec:pending implement:pending publish:pending")
	runner.Complete(t, run, ranSteps(runnerv1.Completion{State: string(runs.Cancelled), FailedStep: "spec", Error: "run cancelled"}, "checkout:succeeded", "spec:cancelled", "approve-spec:skipped", "implement:skipped", "publish:skipped"))
	wantProgress(t, "after it", p.Job(t, job), "checkout:succeeded spec:cancelled approve-spec:skipped implement:skipped publish:skipped")

	queued := p.StartJob(t, planetest.NewJob("cancelled in the queue")).Id
	planetest.Must(t, p.Operator.Jobs.CancelJob, &tsunev1.CancelJobRequest{JobId: queued})
	wantProgress(t, "in the queue", p.Job(t, queued), "checkout:skipped spec:skipped approve-spec:skipped implement:skipped publish:skipped")
}

func TestGetJobSaysThatNobodyKnowsHowTheStepsOfALostRunnerEnded(t *testing.T) {
	clock := planetest.NewClock(time.Now())
	pipeline := gated()
	pipeline.Retry.RunnerLost.Backoff = new(100 * time.Millisecond)
	p := planetest.Start(t, planetest.Options{Clock: clock, Factory: planetest.Pipelines(pipeline), Intervals: controlplane.Intervals{Lease: 20 * time.Millisecond}})
	runner := p.NewRunner(t, "runner-1")
	job := p.StartJob(t, planetest.NewJob("lost")).Id
	loses := func(count int) *tsunev1.GetJobResponse {
		t.Helper()
		run := runner.Next(t).RunID
		sendEvents(t, runner, run, stepEvent(1, "checkout"), stepEvent(2, "spec"))
		wantProgress(t, "before the runner is lost", p.Job(t, job), "checkout:succeeded spec:running approve-spec:pending implement:pending publish:pending")
		clock.Advance(11 * time.Minute)
		for deadline := time.Now().Add(soon); ; time.Sleep(5 * time.Millisecond) {
			page := p.Job(t, job)
			if len(page.Runs) == count && page.Runs[count-1].State == tsunev1.RunState_RUN_STATE_INTERRUPTED {
				return page
			}
			if time.Now().After(deadline) {
				t.Fatalf("runs = %v, want the last of %d interrupted", page.Runs, count)
			}
		}
	}
	for count := 1; count <= 2; count++ {
		wantProgress(t, "while the retry waits", loses(count), "checkout:unknown spec:unknown approve-spec:pending implement:pending publish:pending")
		clock.Advance(time.Minute)
		p.Queued(t, job)
		wantProgress(t, "with the retry in the queue", p.Job(t, job), "checkout:pending spec:pending approve-spec:pending implement:pending publish:pending")
	}
	loses(3)
	wantProgress(t, "after the last retry", p.WaitForState(t, job, tsunev1.JobState_JOB_STATE_FAILED), "checkout:unknown spec:unknown approve-spec:skipped implement:skipped publish:skipped")
}

func TestGetJobKeepsTheStepsBeforeTheMergeGateRun(t *testing.T) {
	p := planetest.Start(t, judging(planetest.Options{}))
	job := p.StartJob(t, planetest.NewJob("merge")).Id
	p.GitHub.SetBranchPR("tsune/"+job, 7, "OPEN", false)
	runner := p.NewRunner(t, "runner-1")
	runner.Complete(t, runner.Next(t).RunID, ranSteps(planetest.Succeeded("Opened PR #7."), "checkout:succeeded", "build:succeeded"))
	p.Queued(t, job)
	wantProgress(t, "in the queue", p.Job(t, job), "checkout:succeeded build:succeeded merge:pending")

	judges := runner.Next(t)
	sendEvents(t, runner, judges.RunID, stepEvent(1, "checkout"), stepEvent(2, "merge"))
	wantProgress(t, "at the merge", p.Job(t, job), "checkout:succeeded build:succeeded merge:running")
	held := highRisk
	held.Head = judges.HeadSHA
	completion := ranSteps(planetest.Succeeded(heldReport), "checkout:succeeded", "merge:succeeded")
	completion.Ship = &held
	runner.Complete(t, judges.RunID, completion)
	wantProgress(t, "for a person", p.WaitForState(t, job, tsunev1.JobState_JOB_STATE_PR_READY), "checkout:succeeded build:succeeded merge:held")
}

type parentAndLinked struct {
	*planetest.Plane
	parent, linked string
	runner         *planetest.Runner
}

func startsDeploy() factory.Pipeline {
	return factory.Pipeline{Name: "default", Steps: []runnerv1.Step{{Name: "build", Run: "true"}, {Name: "start-deploy", Trigger: &runnerv1.Trigger{Pipeline: "deploy"}}}}
}

func newParentAndLinked(t *testing.T) parentAndLinked {
	t.Helper()
	deploy := gated()
	deploy.Name = "deploy"
	return newParentAndLinkedTo(t, deploy)
}

func newParentAndLinkedTo(t *testing.T, deploy factory.Pipeline) parentAndLinked {
	t.Helper()
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(startsDeploy(), deploy)})
	runner := p.NewRunner(t, "runner-1")
	id := p.StartJob(t, planetest.NewJob("parent")).Id
	started := planetest.Succeeded("Built.")
	started.Triggers = []runnerv1.TriggerRequest{{Step: "start-deploy", Pipeline: "deploy"}}
	runner.Complete(t, runner.Next(t).RunID, started)
	return parentAndLinked{p, id, p.WaitForChildren(t, id, 1)[0].Id, runner}
}

func (at parentAndLinked) wantSameSteps(t *testing.T, p *planetest.Plane, when, want string) {
	t.Helper()
	page := p.Job(t, at.linked)
	wantProgress(t, when, page, want)
	var own []*tsunev1.ChildStep
	for _, step := range page.Progress {
		own = append(own, &tsunev1.ChildStep{Name: step.Name, State: step.State, Duration: step.Duration, Error: step.Error})
	}
	if under := p.Job(t, at.parent).Children[0].Steps; !slices.EqualFunc(under, own, func(a, b *tsunev1.ChildStep) bool { return proto.Equal(a, b) }) {
		t.Errorf("%s: the parent shows %v, want what the job itself shows, %v", when, under, own)
	}
}

func TestALinkedJobHasTheSameStepsUnderItsParent(t *testing.T) {
	at := newParentAndLinked(t)
	same := func(when, want string) {
		t.Helper()
		at.wantSameSteps(t, at.Plane, when, want)
	}
	same("in the queue", "checkout:pending spec:pending approve-spec:pending implement:pending publish:pending")
	at.runner.Complete(t, at.runner.Next(t).RunID, pausedAfterTheSpec())
	at.WaitForState(t, at.linked, tsunev1.JobState_JOB_STATE_WAITING)
	same("at the gate", "checkout:succeeded spec:succeeded approve-spec:waiting implement:pending publish:pending")
	planetest.Must(t, at.Operator.Jobs.ApproveGate, &tsunev1.ApproveGateRequest{JobId: at.linked})
	resumed := at.runner.Next(t).RunID
	sendEvents(t, at.runner, resumed, stepEvent(1, "checkout"))
	same("at the checkout of the next run", "checkout:running spec:succeeded approve-spec:approved implement:pending publish:pending")
	failed := ranSteps(runnerv1.Completion{State: string(runs.Failed), FailedStep: "implement"}, "checkout:succeeded", "spec:resumed", "approve-spec:resumed", "implement:failed", "publish:skipped")
	failed.Stages[3].Error = "command exited with status 1"
	at.runner.Complete(t, resumed, failed)
	at.WaitForState(t, at.linked, tsunev1.JobState_JOB_STATE_FAILED)
	same("after a failure", "checkout:succeeded spec:succeeded approve-spec:approved implement:failed publish:skipped")
	if got := at.Job(t, at.linked).Progress[3].Error; got != "command exited with status 1" {
		t.Errorf("error = %q, want why the step failed", got)
	}
}

func TestALinkedJobShowsNoApprovalAfterItsPipelineLostTheStepThatItWentBackTo(t *testing.T) {
	at := newParentAndLinked(t)
	first := at.runner.Next(t).RunID
	at.runner.Complete(t, first, pausedAfterTheSpec())
	at.WaitForState(t, at.linked, tsunev1.JobState_JOB_STATE_WAITING)
	planetest.Must(t, at.Operator.Jobs.SendBackGate, &tsunev1.SendBackGateRequest{JobId: at.linked, Message: "Say why.", RunId: first})
	at.runner.Complete(t, at.runner.Next(t).RunID, ranSteps(runnerv1.Completion{State: string(runs.Failed), FailedStep: "spec"}, "checkout:succeeded", "spec:failed", "approve-spec:skipped", "implement:skipped", "publish:skipped"))
	at.WaitForState(t, at.linked, tsunev1.JobState_JOB_STATE_FAILED)
	const want = "checkout:succeeded spec:failed approve-spec:skipped implement:skipped publish:skipped"
	at.wantSameSteps(t, at.Plane, "with the pipeline of its runs", want)

	changed := gated()
	changed.Name, changed.SendBackTo = "deploy", nil
	changed.Steps = slices.DeleteFunc(changed.Steps, func(step runnerv1.Step) bool { return step.Name == "spec" })
	at.wantSameSteps(t, at.Beside(t, planetest.Options{Factory: planetest.Pipelines(startsDeploy(), changed)}), "with the pipeline of now", want)
}

func TestGetJobReadsNoEventOfARun(t *testing.T) {
	at := newParentAndLinked(t)
	sendEvents(t, at.runner, at.runner.Next(t).RunID, stepEvent(1, "checkout"), outputEvent(2, "stdout", "Cloning\n"), stepEvent(3, "spec"))
	if _, err := at.Stores.Database.Pool().ExecContext(t.Context(), `ALTER TABLE run_activity_events RENAME TO run_activity_events_moved`); err != nil {
		t.Fatal(err)
	}
	const want = "checkout:succeeded spec:running approve-spec:pending implement:pending publish:pending"
	wantProgress(t, "of the job", at.Job(t, at.linked), want)
	children := at.Job(t, at.parent).Children
	if len(children) != 1 || len(children[0].Steps) != 5 || children[0].Steps[1].State != tsunev1.StepState_STEP_STATE_RUNNING {
		t.Errorf("children = %v, want the job at its second step", children)
	}
}

func withTwoGates(name string) factory.Pipeline {
	return factory.Pipeline{
		Name:       name,
		SendBackTo: map[string]string{"approve-spec": "spec", "approve-prod": "implement"},
		Steps: []runnerv1.Step{
			{Name: "checkout", Run: "true"}, {Name: "spec", Run: "true"}, {Name: "approve-spec", Gate: &runnerv1.Gate{Message: "Build this spec?"}},
			{Name: "implement", Run: "true"}, {Name: "approve-prod", Gate: &runnerv1.Gate{Message: "Deploy it?"}}, {Name: "deploy", Run: "true"},
		},
	}
}

func withItsSpecGateLater(pipeline factory.Pipeline) factory.Pipeline {
	pipeline.Steps = slices.Clone(pipeline.Steps)
	pipeline.Steps[2], pipeline.Steps[3] = pipeline.Steps[3], pipeline.Steps[2]
	return pipeline
}

func stoppedAt(step, state string, steps ...string) runnerv1.Completion {
	completion := runnerv1.Completion{State: state, Checkpoint: &runnerv1.Checkpoint{FailedStep: step, HeadSHA: "1111111", Patch: []byte("patch")}}
	if state == string(runs.Waiting) {
		completion.GateStep = step
	} else {
		completion.FailedStep = step
	}
	return ranSteps(completion, steps...)
}

func approveThenSendBackThenRunAgain(t *testing.T, p *planetest.Plane, runner *planetest.Runner, job string) {
	t.Helper()
	runner.Complete(t, runner.Next(t).RunID, stoppedAt("approve-spec", string(runs.Waiting), "checkout:succeeded", "spec:succeeded", "approve-spec:waiting", "implement:skipped", "approve-prod:skipped", "deploy:skipped"))
	p.WaitForState(t, job, tsunev1.JobState_JOB_STATE_WAITING)
	planetest.Must(t, p.Operator.Jobs.ApproveGate, &tsunev1.ApproveGateRequest{JobId: job})
	second := runner.Next(t).RunID
	runner.Complete(t, second, stoppedAt("approve-prod", string(runs.Waiting), "checkout:succeeded", "spec:resumed", "approve-spec:resumed", "implement:succeeded", "approve-prod:waiting", "deploy:skipped"))
	p.WaitForState(t, job, tsunev1.JobState_JOB_STATE_WAITING)
	planetest.Must(t, p.Operator.Jobs.SendBackGate, &tsunev1.SendBackGateRequest{JobId: job, Message: "Do it again.", RunId: second})
	runner.Complete(t, runner.Next(t).RunID, stoppedAt("implement", string(runs.Failed), "checkout:succeeded", "spec:resumed", "approve-spec:resumed", "implement:failed", "approve-prod:skipped", "deploy:skipped"))
	p.WaitForState(t, job, tsunev1.JobState_JOB_STATE_FAILED)
	planetest.Must(t, p.Operator.Jobs.RerunJob, &tsunev1.RerunJobRequest{JobId: job, FromStep: "implement"})
}

const (
	approvedThenSentBack      = "checkout:succeeded spec:succeeded approve-spec:approved implement:pending approve-prod:pending deploy:pending"
	approvedThenSentBackMoved = "checkout:succeeded spec:succeeded implement:pending approve-spec:approved approve-prod:pending deploy:pending"
)

func TestGetJobShowsTheDecisionOfEachGateAfterARerun(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(withTwoGates("default"))})
	runner := p.NewRunner(t, "runner-1")
	job := p.StartJob(t, planetest.NewJob("two gates")).Id
	approveThenSendBackThenRunAgain(t, p, runner, job)
	wantProgress(t, "with the pipeline of its runs", p.Job(t, job), approvedThenSentBack)
	moved := p.Beside(t, planetest.Options{Factory: planetest.Pipelines(withItsSpecGateLater(withTwoGates("default")))})
	wantProgress(t, "after the pipeline moved a gate", moved.Job(t, job), approvedThenSentBackMoved)
}

func TestALinkedJobShowsTheDecisionOfEachGateUnderItsParent(t *testing.T) {
	at := newParentAndLinkedTo(t, withTwoGates("deploy"))
	approveThenSendBackThenRunAgain(t, at.Plane, at.runner, at.linked)
	at.wantSameSteps(t, at.Plane, "with the pipeline of its runs", approvedThenSentBack)
	moved := at.Beside(t, planetest.Options{Factory: planetest.Pipelines(startsDeploy(), withItsSpecGateLater(withTwoGates("deploy")))})
	at.wantSameSteps(t, moved, "after the pipeline moved a gate", approvedThenSentBackMoved)
}
