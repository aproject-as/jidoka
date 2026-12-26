package engine_test

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/runs"
)

var (
	gatedSteps   = []string{"checkout", "plan", "approve", "apply", "verify"}
	mergingSteps = []string{"checkout", "implement", "publish", "merge-gate", "merge"}
)

func resultsOf(t *testing.T, steps string) []runnerv1.StageResult {
	t.Helper()
	var results []runnerv1.StageResult
	for _, step := range strings.Fields(steps) {
		name, state, ok := strings.Cut(step, ":")
		if !ok {
			t.Fatalf("step %q has no state", step)
		}
		result := runnerv1.StageResult{Name: name, Kind: "step", State: state}
		if state == runnerv1.StageOutcomeResumed {
			result.State, result.Outcome = runnerv1.StageSkipped, runnerv1.StageOutcomeResumed
		}
		results = append(results, result)
	}
	return results
}

func working(gate jobs.GateDecision) jobs.Job {
	return decided(jobs.Working, gate)
}

func decided(state jobs.State, decision jobs.GateDecision) jobs.Job {
	return jobs.Job{State: state, Gate: &jobs.Gate{Decision: decision}}
}

func decisionsOf(job jobs.Job, history []record.Run, earlier map[string]jobs.GateDecision) map[string]jobs.GateDecision {
	decisions := map[string]jobs.GateDecision{}
	last := ""
	for _, run := range history {
		if run.Status == runs.Waiting {
			decisions[run.ID], last = earlier[run.ID], run.ID
		}
	}
	if job.Gate != nil {
		decisions[last] = job.Gate.Decision
	}
	maps.DeleteFunc(decisions, func(_ string, decision jobs.GateDecision) bool { return decision == "" })
	return decisions
}

type stepsCase struct {
	job     jobs.Job
	history []record.Run
	step    string
	want    string
}

func checkSteps(t *testing.T, pipeline []string, cases map[string]stepsCase) {
	t.Helper()
	checkDecidedSteps(t, pipeline, nil, cases)
}

func checkDecidedSteps(t *testing.T, pipeline []string, earlier map[string]jobs.GateDecision, cases map[string]stepsCase) {
	t.Helper()
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			var got []string
			running := 0
			decisions := decisionsOf(test.job, test.history, earlier)
			for _, step := range engine.StepsOf(pipeline, record.Job{Job: test.job}, test.history, record.Progress{Step: test.step}, decisions) {
				shown := step.Name + ":" + step.State
				if step.RunID != "" {
					shown += "@" + strings.TrimPrefix(step.RunID, "run_")
				}
				got = append(got, shown)
				if step.State == "running" {
					running++
				}
			}
			if !slices.Equal(got, strings.Fields(test.want)) {
				t.Errorf("steps = %s\nwant    %s", strings.Join(got, " "), test.want)
			}
			if running > 1 {
				t.Errorf("%d steps run at once", running)
			}
		})
	}
}

func TestStepsOfAJobInItsFirstRun(t *testing.T) {
	first := func(status runs.State, steps string) []record.Run {
		return []record.Run{{ID: "run_1", Status: status, Stages: resultsOf(t, steps)}}
	}
	pending := "checkout:pending plan:pending approve:pending apply:pending verify:pending"
	checkSteps(t, gatedSteps, map[string]stepsCase{
		"no run yet":                {jobs.Job{State: jobs.Working}, nil, "", pending},
		"in the queue":              {jobs.Job{State: jobs.Working}, first(runs.Queued, ""), "", pending},
		"with a runner and no step": {jobs.Job{State: jobs.Working}, first(runs.Running, ""), "", pending},
		"at its first step": {jobs.Job{State: jobs.Working}, first(runs.Running, ""), "checkout",
			"checkout:running@1 plan:pending approve:pending apply:pending verify:pending"},
		"at a later step": {jobs.Job{State: jobs.Working}, first(runs.Running, ""), "plan",
			"checkout:succeeded@1 plan:running@1 approve:pending apply:pending verify:pending"},
		"at a gate that its runner still saves": {jobs.Job{State: jobs.Working}, first(runs.Running, ""), "approve",
			"checkout:succeeded@1 plan:succeeded@1 approve:running@1 apply:pending verify:pending"},
		"with results, which win over the progress": {jobs.Job{State: jobs.Failed}, first(runs.Failed, "checkout:succeeded plan:failed approve:skipped apply:skipped verify:skipped"), "plan",
			"checkout:succeeded@1 plan:failed@1 approve:skipped apply:skipped verify:skipped"},
		"failed, and a retry waits": {jobs.Job{State: jobs.Working}, first(runs.Failed, "checkout:succeeded plan:failed approve:skipped apply:skipped verify:skipped"), "plan",
			"checkout:succeeded@1 plan:failed@1 approve:pending apply:pending verify:pending"},
		"out of time": {jobs.Job{State: jobs.Failed}, first(runs.TimedOut, "checkout:succeeded plan:timed_out approve:skipped apply:skipped verify:skipped"), "plan",
			"checkout:succeeded@1 plan:timed_out@1 approve:skipped apply:skipped verify:skipped"},
		"cancelled in the queue": {jobs.Job{State: jobs.Cancelled}, first(runs.Cancelled, ""), "",
			"checkout:skipped plan:skipped approve:skipped apply:skipped verify:skipped"},
		"cancelled while its runner still works": {jobs.Job{State: jobs.Cancelled}, first(runs.Running, ""), "plan",
			"checkout:succeeded@1 plan:running@1 approve:pending apply:pending verify:pending"},
		"cancelled after its runner stopped": {jobs.Job{State: jobs.Cancelled}, first(runs.Cancelled, "checkout:succeeded plan:cancelled approve:skipped apply:skipped verify:skipped"), "plan",
			"checkout:succeeded@1 plan:cancelled@1 approve:skipped apply:skipped verify:skipped"},
	})
}

func TestStepsOfAJobAtItsGate(t *testing.T) {
	atGate := []record.Run{{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded approve:waiting apply:skipped verify:skipped")}}
	ended := func(decision jobs.GateDecision) jobs.Job {
		return decided(jobs.Cancelled, decision)
	}
	checkSteps(t, gatedSteps, map[string]stepsCase{
		"a person has to decide":                   {jobs.Job{State: jobs.Waiting, Gate: &jobs.Gate{Step: "approve"}}, atGate, "approve", "checkout:succeeded@1 plan:succeeded@1 approve:waiting@1 apply:pending verify:pending"},
		"approved, before the next run":            {working(jobs.Approved), atGate, "approve", "checkout:succeeded@1 plan:succeeded@1 approve:approved@1 apply:pending verify:pending"},
		"approved, then cancelled before that run": {ended(jobs.Approved), atGate, "approve", "checkout:succeeded@1 plan:succeeded@1 approve:approved@1 apply:skipped verify:skipped"},
		"denied":                         {ended(jobs.Denied), atGate, "approve", "checkout:succeeded@1 plan:succeeded@1 approve:denied@1 apply:skipped verify:skipped"},
		"out of time":                    {ended(jobs.TimedOut), atGate, "approve", "checkout:succeeded@1 plan:succeeded@1 approve:timed_out@1 apply:skipped verify:skipped"},
		"cancelled":                      {jobs.Job{State: jobs.Cancelled}, atGate, "approve", "checkout:succeeded@1 plan:succeeded@1 approve:cancelled@1 apply:skipped verify:skipped"},
		"sent back, before the next run": {working(jobs.SentBack), atGate, "approve", "checkout:succeeded@1 plan:succeeded@1 approve:pending apply:pending verify:pending"},
		"sent back, then cancelled before that run":      {ended(jobs.SentBack), atGate, "approve", "checkout:succeeded@1 plan:succeeded@1 approve:skipped apply:skipped verify:skipped"},
		"cancelled, then run again, before the next run": {jobs.Job{State: jobs.Working}, atGate, "approve", "checkout:succeeded@1 plan:succeeded@1 approve:pending apply:pending verify:pending"},
	})
}

func TestStepsOfARunThatGoesOnFromAnEarlierOne(t *testing.T) {
	atGate := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded approve:waiting apply:skipped verify:skipped")}
	failed := record.Run{ID: "run_1", Status: runs.Failed, FailedStep: "apply", Stages: resultsOf(t, "checkout:succeeded plan:succeeded approve:succeeded apply:failed verify:skipped")}
	next := func(first record.Run, status runs.State, from, steps string) []record.Run {
		return []record.Run{first, {ID: "run_2", Status: status, ResumeFromStep: from, Stages: resultsOf(t, steps)}}
	}
	lost := record.Run{ID: "run_2", Status: runs.Interrupted, ResumeFromStep: "apply"}
	checkDecidedSteps(t, gatedSteps, map[string]jobs.GateDecision{"run_1": jobs.SentBack}, map[string]stepsCase{
		"approved, in the queue": {working(jobs.Approved), next(atGate, runs.Queued, "apply", ""), "",
			"checkout:succeeded@1 plan:succeeded@1 approve:approved@1 apply:pending verify:pending"},
		"approved, at the checkout of its new workspace": {working(jobs.Approved), next(atGate, runs.Running, "apply", ""), "checkout",
			"checkout:running@2 plan:succeeded@1 approve:approved@1 apply:pending verify:pending"},
		"approved, at the step after the gate": {working(jobs.Approved), next(atGate, runs.Running, "apply", ""), "apply",
			"checkout:succeeded@1 plan:succeeded@1 approve:approved@1 apply:running@2 verify:pending"},
		"approved, and done": {jobs.Job{State: jobs.Done, Gate: working(jobs.Approved).Gate}, next(atGate, runs.Succeeded, "apply", "checkout:succeeded plan:resumed approve:resumed apply:succeeded verify:succeeded"), "verify",
			"checkout:succeeded@1 plan:succeeded@1 approve:approved@1 apply:succeeded@2 verify:succeeded@2"},
		"approved, and its checkout failed": {jobs.Job{State: jobs.Failed, Gate: working(jobs.Approved).Gate}, next(atGate, runs.Failed, "apply", "checkout:failed plan:resumed approve:resumed apply:skipped verify:skipped"), "checkout",
			"checkout:failed@2 plan:succeeded@1 approve:approved@1 apply:skipped verify:skipped"},
		"approved, cancelled in the queue": {jobs.Job{State: jobs.Cancelled, Gate: working(jobs.Approved).Gate}, next(atGate, runs.Cancelled, "apply", ""), "",
			"checkout:succeeded@1 plan:succeeded@1 approve:approved@1 apply:skipped verify:skipped"},
		"sent back, in the queue": {working(jobs.SentBack), next(atGate, runs.Queued, "plan", ""), "",
			"checkout:succeeded@1 plan:pending approve:pending apply:pending verify:pending"},
		"sent back, at the checkout of its new workspace": {working(jobs.SentBack), next(atGate, runs.Running, "plan", ""), "checkout",
			"checkout:running@2 plan:pending approve:pending apply:pending verify:pending"},
		"sent back, at the step that it went back to": {working(jobs.SentBack), next(atGate, runs.Running, "plan", ""), "plan",
			"checkout:succeeded@1 plan:running@2 approve:pending apply:pending verify:pending"},
		"sent back, and at the gate again": {jobs.Job{State: jobs.Waiting, Gate: &jobs.Gate{Step: "approve"}}, next(atGate, runs.Waiting, "plan", "checkout:succeeded plan:succeeded approve:waiting apply:skipped verify:skipped"), "approve",
			"checkout:succeeded@1 plan:succeeded@2 approve:waiting@2 apply:pending verify:pending"},
		"run again from the failed step, in the queue": {jobs.Job{State: jobs.Working}, next(failed, runs.Queued, "apply", ""), "",
			"checkout:succeeded@1 plan:succeeded@1 approve:succeeded@1 apply:pending verify:pending"},
		"run again from the failed step, at that step": {jobs.Job{State: jobs.Working}, next(failed, runs.Running, "apply", ""), "apply",
			"checkout:succeeded@1 plan:succeeded@1 approve:succeeded@1 apply:running@2 verify:pending"},
		"run again from the failed step, and done": {jobs.Job{State: jobs.Done}, next(failed, runs.Succeeded, "apply", "checkout:succeeded plan:resumed approve:resumed apply:succeeded verify:succeeded"), "verify",
			"checkout:succeeded@1 plan:succeeded@1 approve:succeeded@1 apply:succeeded@2 verify:succeeded@2"},
		"run again from the first step": {jobs.Job{State: jobs.Working}, []record.Run{failed, {ID: "run_2", Status: runs.Running}}, "checkout",
			"checkout:running@2 plan:pending approve:pending apply:pending verify:pending"},
		"the runner of the next run was lost, and another run is in the queue": {working(jobs.Approved), []record.Run{atGate, lost, {ID: "run_3", Status: runs.Queued, ResumeFromStep: "apply"}}, "",
			"checkout:succeeded@1 plan:succeeded@1 approve:approved@1 apply:pending verify:pending"},
		"the runner of the next run was lost, and another run works": {working(jobs.Approved), []record.Run{atGate, lost, {ID: "run_3", Status: runs.Running, ResumeFromStep: "apply"}}, "apply",
			"checkout:succeeded@1 plan:succeeded@1 approve:approved@1 apply:running@3 verify:pending"},
	})
}

func TestStepsOfAJobWithTwoGates(t *testing.T) {
	pipeline := []string{"checkout", "spec", "approve-spec", "implement", "approve-prod", "deploy"}
	first := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded spec:succeeded approve-spec:waiting implement:skipped approve-prod:skipped deploy:skipped")}
	second := record.Run{ID: "run_2", Status: runs.Waiting, ResumeFromStep: "implement", Stages: resultsOf(t, "checkout:succeeded spec:resumed approve-spec:resumed implement:succeeded approve-prod:waiting deploy:skipped")}
	checkDecidedSteps(t, pipeline, map[string]jobs.GateDecision{"run_1": jobs.Approved}, map[string]stepsCase{
		"at the second": {jobs.Job{State: jobs.Waiting, Gate: &jobs.Gate{Step: "approve-prod"}}, []record.Run{first, second}, "approve-prod",
			"checkout:succeeded@1 spec:succeeded@1 approve-spec:approved@1 implement:succeeded@2 approve-prod:waiting@2 deploy:pending"},
		"denied at the second": {jobs.Job{State: jobs.Cancelled, Gate: &jobs.Gate{Decision: jobs.Denied}}, []record.Run{first, second}, "approve-prod",
			"checkout:succeeded@1 spec:succeeded@1 approve-spec:approved@1 implement:succeeded@2 approve-prod:denied@2 deploy:skipped"},
		"past the first": {jobs.Job{State: jobs.Working, Gate: &jobs.Gate{Decision: jobs.Approved}}, []record.Run{first, {ID: "run_2", Status: runs.Running, ResumeFromStep: "implement"}}, "implement",
			"checkout:succeeded@1 spec:succeeded@1 approve-spec:approved@1 implement:running@2 approve-prod:pending deploy:pending"},
		"past both": {jobs.Job{State: jobs.Working, Gate: &jobs.Gate{Decision: jobs.Approved}}, []record.Run{first, second, {ID: "run_3", Status: runs.Running, ResumeFromStep: "deploy"}}, "deploy",
			"checkout:succeeded@1 spec:succeeded@1 approve-spec:approved@1 implement:succeeded@2 approve-prod:approved@2 deploy:running@3"},
	})
}

func TestStepsOfAJobWithAMergeGateRun(t *testing.T) {
	opened := record.Run{ID: "run_1", Status: runs.Succeeded, Stages: resultsOf(t, "checkout:succeeded implement:succeeded publish:succeeded")}
	judges := func(id string, status runs.State, steps string) record.Run {
		return record.Run{ID: id, Status: status, Head: "abc1234", Stages: resultsOf(t, steps)}
	}
	merged := judges("run_2", runs.Succeeded, "checkout:succeeded merge-gate:succeeded merge:succeeded")
	broken := judges("run_2", runs.Failed, "checkout:succeeded merge-gate:failed merge:skipped")
	review := func(watch string) jobs.Job { return jobs.Job{State: jobs.PRReady, Shipping: watch} }
	checkSteps(t, mergingSteps, map[string]stepsCase{
		"before the merge gate run": {jobs.Job{State: jobs.Working}, []record.Run{opened}, "publish",
			"checkout:succeeded@1 implement:succeeded@1 publish:succeeded@1 merge-gate:pending merge:pending"},
		"in the queue": {jobs.Job{State: jobs.Working}, []record.Run{opened, judges("run_2", runs.Queued, "")}, "",
			"checkout:succeeded@1 implement:succeeded@1 publish:succeeded@1 merge-gate:pending merge:pending"},
		"at its checkout": {jobs.Job{State: jobs.Working}, []record.Run{opened, judges("run_2", runs.Running, "")}, "checkout",
			"checkout:running@2 implement:succeeded@1 publish:succeeded@1 merge-gate:pending merge:pending"},
		"at the merge gate": {jobs.Job{State: jobs.Working}, []record.Run{opened, judges("run_2", runs.Running, "")}, "merge-gate",
			"checkout:succeeded@1 implement:succeeded@1 publish:succeeded@1 merge-gate:running@2 merge:pending"},
		"failed": {jobs.Job{State: jobs.Failed}, []record.Run{opened, broken}, "merge-gate",
			"checkout:succeeded@1 implement:succeeded@1 publish:succeeded@1 merge-gate:failed@2 merge:skipped"},
		"failed at its checkout": {jobs.Job{State: jobs.Failed}, []record.Run{opened, judges("run_2", runs.Failed, "checkout:failed merge-gate:skipped merge:skipped")}, "checkout",
			"checkout:failed@2 implement:succeeded@1 publish:succeeded@1 merge-gate:skipped merge:skipped"},
		"failed, and a second one is in the queue": {jobs.Job{State: jobs.Working}, []record.Run{opened, broken, judges("run_3", runs.Queued, "")}, "",
			"checkout:succeeded@1 implement:succeeded@1 publish:succeeded@1 merge-gate:pending merge:pending"},
		"failed, and a second one is at the merge gate": {jobs.Job{State: jobs.Working}, []record.Run{opened, broken, judges("run_3", runs.Running, "")}, "merge-gate",
			"checkout:succeeded@1 implement:succeeded@1 publish:succeeded@1 merge-gate:running@3 merge:pending"},
		"its runner was lost": {jobs.Job{State: jobs.Failed}, []record.Run{opened, judges("run_2", runs.Interrupted, "")}, "merge-gate",
			"checkout:succeeded@1 implement:succeeded@1 publish:succeeded@1 merge-gate:unknown@2 merge:skipped"},
		"the pull request waits for its checks": {review(`{"head":"abc"}`), []record.Run{opened, merged}, "merge",
			"checkout:succeeded@1 implement:succeeded@1 publish:succeeded@1 merge-gate:succeeded@2 merge:succeeded@2"},
		"a person has to merge": {review(`{"head":"abc","hold":"A person decides"}`), []record.Run{opened, merged}, "merge",
			"checkout:succeeded@1 implement:succeeded@1 publish:succeeded@1 merge-gate:succeeded@2 merge:held@2"},
		"an eval job, whose pull request Tsune closes": {jobs.Job{State: jobs.PRReady, Eval: true}, []record.Run{opened, merged}, "merge",
			"checkout:succeeded@1 implement:succeeded@1 publish:succeeded@1 merge-gate:succeeded@2 merge:succeeded@2"},
		"the watch is not valid": {review(`{"head":1}`), []record.Run{opened, merged}, "merge",
			"checkout:succeeded@1 implement:succeeded@1 publish:succeeded@1 merge-gate:succeeded@2 merge:held@2"},
		"merged": {jobs.Job{State: jobs.Done}, []record.Run{opened, merged}, "merge",
			"checkout:succeeded@1 implement:succeeded@1 publish:succeeded@1 merge-gate:succeeded@2 merge:succeeded@2"},
		"a person runs the job again from its first step": {jobs.Job{State: jobs.Working}, []record.Run{opened, merged, {ID: "run_3", Status: runs.Running}}, "implement",
			"checkout:succeeded@3 implement:running@3 publish:pending merge-gate:pending merge:pending"},
	})
}

func TestStepsOfAJobWhoseRunnerWasLost(t *testing.T) {
	lost := record.Run{ID: "run_1", Status: runs.Interrupted}
	atGate := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded approve:waiting apply:skipped verify:skipped")}
	resumed := []record.Run{atGate, {ID: "run_2", Status: runs.Interrupted, ResumeFromStep: "apply"}}
	approved := &jobs.Gate{Decision: jobs.Approved}
	checkSteps(t, gatedSteps, map[string]stepsCase{
		"nobody knows how the steps that started ended": {jobs.Job{State: jobs.Failed}, []record.Run{lost}, "plan",
			"checkout:unknown@1 plan:unknown@1 approve:skipped apply:skipped verify:skipped"},
		"before its first step": {jobs.Job{State: jobs.Failed}, []record.Run{lost}, "",
			"checkout:skipped plan:skipped approve:skipped apply:skipped verify:skipped"},
		"the retry waits": {jobs.Job{State: jobs.Working}, []record.Run{lost}, "plan",
			"checkout:unknown@1 plan:unknown@1 approve:pending apply:pending verify:pending"},
		"the retry is in the queue": {jobs.Job{State: jobs.Working}, []record.Run{lost, {ID: "run_2", Status: runs.Queued}}, "",
			"checkout:pending plan:pending approve:pending apply:pending verify:pending"},
		"the retry works": {jobs.Job{State: jobs.Working}, []record.Run{lost, {ID: "run_2", Status: runs.Running}}, "checkout",
			"checkout:running@2 plan:pending approve:pending apply:pending verify:pending"},
		"after a gate, what an earlier run did stays": {jobs.Job{State: jobs.Failed, Gate: approved}, resumed, "apply",
			"checkout:succeeded@1 plan:succeeded@1 approve:approved@1 apply:unknown@2 verify:skipped"},
		"after a gate, at the checkout of its new workspace": {jobs.Job{State: jobs.Failed, Gate: approved}, resumed, "checkout",
			"checkout:unknown@2 plan:succeeded@1 approve:approved@1 apply:skipped verify:skipped"},
		"a person cancelled it first": {jobs.Job{State: jobs.Cancelled}, []record.Run{lost}, "plan",
			"checkout:unknown@1 plan:unknown@1 approve:skipped apply:skipped verify:skipped"},
	})
}

func TestStepsOfAPipelineThatChanged(t *testing.T) {
	works := []record.Run{{ID: "run_1", Status: runs.Running}}
	done := []record.Run{{ID: "run_1", Status: runs.Succeeded, Stages: resultsOf(t, "checkout:succeeded build:succeeded")}}
	t.Run("the steps of the run are not in the pipeline", func(t *testing.T) {
		checkSteps(t, []string{"checkout", "compile"}, map[string]stepsCase{
			"at such a step": {jobs.Job{State: jobs.Working}, works, "build", "build:running@1"},
			"ended":          {jobs.Job{State: jobs.Done}, done, "build", "checkout:succeeded@1 build:succeeded@1"},
		})
	})
	t.Run("the pipeline is gone", func(t *testing.T) {
		checkSteps(t, nil, map[string]stepsCase{
			"no run":  {jobs.Job{State: jobs.Working}, nil, "", ""},
			"at work": {jobs.Job{State: jobs.Working}, works, "build", "build:running@1"},
			"ended":   {jobs.Job{State: jobs.Done}, done, "build", "checkout:succeeded@1 build:succeeded@1"},
		})
	})
	t.Run("the pipeline has a new step", func(t *testing.T) {
		checkSteps(t, []string{"checkout", "lint", "build"}, map[string]stepsCase{
			"ended": {jobs.Job{State: jobs.Done}, done, "build", "checkout:succeeded@1 lint:skipped build:succeeded@1"},
		})
	})
}

func TestStepsOfGivesEachStepItsTimeAndItsError(t *testing.T) {
	at := func(minute int) time.Time { return time.Date(2026, 12, 26, 10, minute, 0, 0, time.UTC) }
	started := at(30)
	pipeline := []string{"checkout", "plan", "approve", "apply"}
	first := record.Run{ID: "run_1", Status: runs.Waiting, Stages: []runnerv1.StageResult{
		{Name: "checkout", State: "succeeded", StartedAt: at(1), DurationMillis: 4000},
		{Name: "plan", State: "succeeded", StartedAt: at(2), DurationMillis: 30000},
		{Name: "approve", Kind: "gate", State: runnerv1.StageWaiting},
		{Name: "apply", State: runnerv1.StageSkipped},
	}}
	second := func(status runs.State, stages ...runnerv1.StageResult) []record.Run {
		return []record.Run{first, {ID: "run_2", Status: status, ResumeFromStep: "apply", Stages: stages}}
	}
	planned := engine.StepState{Name: "plan", State: "succeeded", StartedAt: at(2), DurationMillis: 30000, RunID: "run_1"}
	cloned := engine.StepState{Name: "checkout", State: "succeeded", StartedAt: at(1), DurationMillis: 4000, RunID: "run_1"}
	approved := engine.StepState{Name: "approve", State: "approved", RunID: "run_1"}
	for name, test := range map[string]struct {
		job     jobs.Job
		history []record.Run
		last    record.Progress
		want    []engine.StepState
	}{
		"only the step that works has a time in a first run": {
			jobs.Job{State: jobs.Working}, []record.Run{{ID: "run_1", Status: runs.Running}}, record.Progress{Step: "plan", StepStartedAt: &started, Action: "Run go test ./..."},
			[]engine.StepState{{Name: "checkout", State: "succeeded", RunID: "run_1"}, {Name: "plan", State: "running", StartedAt: started, RunID: "run_1"}, {Name: "approve", State: "pending"}, {Name: "apply", State: "pending"}},
		},
		"a step whose event had no time": {
			jobs.Job{State: jobs.Working}, []record.Run{{ID: "run_1", Status: runs.Running}}, record.Progress{Step: "checkout"},
			[]engine.StepState{{Name: "checkout", State: "running", RunID: "run_1"}, {Name: "plan", State: "pending"}, {Name: "approve", State: "pending"}, {Name: "apply", State: "pending"}},
		},
		"the step that works keeps no time of an earlier run": {
			working(jobs.Approved), second(runs.Running), record.Progress{Step: "checkout", StepStartedAt: &started},
			[]engine.StepState{{Name: "checkout", State: "running", StartedAt: started, RunID: "run_2"}, planned, approved, {Name: "apply", State: "pending"}},
		},
		"the steps of an earlier run keep their times": {
			working(jobs.Approved), second(runs.Running), record.Progress{Step: "apply", StepStartedAt: &started},
			[]engine.StepState{cloned, planned, approved, {Name: "apply", State: "running", StartedAt: started, RunID: "run_2"}},
		},
		"a second checkout that passed changes nothing, and a failure has its error": {
			jobs.Job{State: jobs.Failed, Gate: working(jobs.Approved).Gate},
			second(runs.Failed,
				runnerv1.StageResult{Name: "checkout", State: "succeeded", StartedAt: at(29), DurationMillis: 9000},
				runnerv1.StageResult{Name: "plan", State: runnerv1.StageSkipped, Outcome: runnerv1.StageOutcomeResumed},
				runnerv1.StageResult{Name: "approve", Kind: "gate", State: runnerv1.StageSkipped, Outcome: runnerv1.StageOutcomeResumed},
				runnerv1.StageResult{Name: "apply", State: "failed", StartedAt: at(30), DurationMillis: 5000, Error: "command exited with status 1"},
			), record.Progress{},
			[]engine.StepState{cloned, planned, approved, {Name: "apply", State: "failed", StartedAt: at(30), DurationMillis: 5000, Error: "command exited with status 1", RunID: "run_2"}},
		},
		"the step at which a runner was lost keeps its start": {
			jobs.Job{State: jobs.Failed, Gate: working(jobs.Approved).Gate}, second(runs.Interrupted), record.Progress{Step: "apply", StepStartedAt: &started},
			[]engine.StepState{cloned, planned, approved, {Name: "apply", State: "unknown", StartedAt: started, RunID: "run_2"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			decisions := decisionsOf(test.job, test.history, nil)
			if got := engine.StepsOf(pipeline, record.Job{Job: test.job}, test.history, test.last, decisions); !slices.Equal(got, test.want) {
				t.Errorf("steps = %+v\nwant    %+v", got, test.want)
			}
		})
	}
}

func TestStepsOfAJobThatGoesBackOverMoreThanOneStep(t *testing.T) {
	atGate := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded check:succeeded approve:waiting apply:skipped")}
	checkSteps(t, []string{"checkout", "plan", "check", "approve", "apply"}, map[string]stepsCase{
		"before the next run": {working(jobs.SentBack), []record.Run{atGate}, "approve",
			"checkout:succeeded@1 plan:succeeded@1 check:succeeded@1 approve:pending apply:pending"},
		"at the step that it went back to": {working(jobs.SentBack), []record.Run{atGate, {ID: "run_2", Status: runs.Running, ResumeFromStep: "plan"}}, "plan",
			"checkout:succeeded@1 plan:running@2 check:pending approve:pending apply:pending"},
	})
}

func TestStepsOfAJobWhoseMergeHasNoWatch(t *testing.T) {
	merged := record.Run{ID: "run_1", Status: runs.Succeeded, Stages: resultsOf(t, "work:succeeded merge:succeeded")}
	checkSteps(t, []string{"work", "merge"}, map[string]stepsCase{
		"a person has to merge": {jobs.Job{State: jobs.PRReady}, []record.Run{merged}, "merge", "work:succeeded@1 merge:held@1"},
	})
}

func TestStepsOfARunAfterACheckoutThatFailed(t *testing.T) {
	atGate := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded approve:waiting apply:skipped verify:skipped")}
	failed := record.Run{ID: "run_2", Status: runs.Failed, ResumeFromStep: "apply", Stages: resultsOf(t, "checkout:failed plan:resumed approve:resumed apply:skipped verify:skipped")}
	next := func(status runs.State) []record.Run {
		return []record.Run{atGate, failed, {ID: "run_3", Status: status, ResumeFromStep: "apply"}}
	}
	checkSteps(t, gatedSteps, map[string]stepsCase{
		"in the queue": {working(jobs.Approved), next(runs.Queued), "",
			"checkout:pending plan:succeeded@1 approve:approved@1 apply:pending verify:pending"},
		"past its checkout": {working(jobs.Approved), next(runs.Running), "apply",
			"checkout:succeeded@3 plan:succeeded@1 approve:approved@1 apply:running@3 verify:pending"},
	})
}

func TestStepsOfAPipelineThatChangedAtAGate(t *testing.T) {
	atGate := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded approve:waiting apply:skipped")}
	checkSteps(t, []string{"checkout", "approve", "deploy"}, map[string]stepsCase{
		"at the new step": {working(jobs.Approved), []record.Run{atGate, {ID: "run_2", Status: runs.Running, ResumeFromStep: "deploy"}}, "deploy",
			"checkout:succeeded@1 approve:approved@1 apply:pending deploy:running@2"},
	})
}

func TestStepsOfAJobAtItsGateAgainHaveTheTimesOfTheSecondRun(t *testing.T) {
	at := func(minute int) time.Time { return time.Date(2026, 12, 26, 10, minute, 0, 0, time.UTC) }
	run := func(id, from string, minute int) record.Run {
		return record.Run{ID: id, Status: runs.Waiting, ResumeFromStep: from, Stages: []runnerv1.StageResult{
			{Name: "plan", State: "succeeded", StartedAt: at(minute), DurationMillis: 1000},
			{Name: "approve", Kind: "gate", State: runnerv1.StageWaiting, StartedAt: at(minute + 1), DurationMillis: 10},
		}}
	}
	waits := record.Job{Job: jobs.Job{State: jobs.Waiting, Gate: &jobs.Gate{Step: "approve"}}}
	want := []engine.StepState{{Name: "plan", State: "succeeded", StartedAt: at(20), DurationMillis: 1000, RunID: "run_2"}, {Name: "approve", State: runnerv1.StageWaiting, RunID: "run_2"}}
	if got := engine.StepsOf([]string{"plan", "approve"}, waits, []record.Run{run("run_1", "", 1), run("run_2", "plan", 20)}, record.Progress{}, map[string]jobs.GateDecision{"run_1": jobs.SentBack}); !slices.Equal(got, want) {
		t.Errorf("steps = %+v\nwant    %+v", got, want)
	}
}

func TestStepsOfAJobSentBackToAStepThatItsPipelineLost(t *testing.T) {
	atGate := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded approve:waiting apply:skipped verify:skipped")}
	sentBack := &jobs.Gate{Decision: jobs.SentBack}
	next := func(status runs.State, from, steps string) []record.Run {
		return []record.Run{atGate, {ID: "run_2", Status: status, ResumeFromStep: from, Stages: resultsOf(t, steps)}}
	}
	checkSteps(t, []string{"checkout", "approve", "apply", "verify"}, map[string]stepsCase{
		"failed at that step": {jobs.Job{State: jobs.Failed, Gate: sentBack}, next(runs.Failed, "plan", "checkout:succeeded plan:failed approve:skipped apply:skipped verify:skipped"), "plan",
			"checkout:succeeded@1 plan:failed@2 approve:skipped apply:skipped verify:skipped"},
		"cancelled in the queue": {jobs.Job{State: jobs.Cancelled, Gate: sentBack}, next(runs.Cancelled, "plan", ""), "",
			"checkout:succeeded@1 plan:skipped approve:skipped apply:skipped verify:skipped"},
		"the runner was lost at that step": {jobs.Job{State: jobs.Failed, Gate: sentBack}, next(runs.Interrupted, "plan", ""), "plan",
			"checkout:succeeded@1 plan:unknown@2 approve:skipped apply:skipped verify:skipped"},
		"failed at a step that only the second run had": {jobs.Job{State: jobs.Failed, Gate: sentBack}, next(runs.Failed, "design", "checkout:succeeded design:failed approve:skipped apply:skipped verify:skipped"), "design",
			"checkout:succeeded@1 plan:succeeded@1 approve:skipped apply:skipped verify:skipped design:failed@2"},
	})
}

func TestStepsOfAJobSentBackOverAStepThatItsPipelineLost(t *testing.T) {
	atGate := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded check:succeeded approve:waiting apply:skipped")}
	next := func(status runs.State) []record.Run {
		return []record.Run{atGate, {ID: "run_2", Status: status, ResumeFromStep: "plan"}}
	}
	checkSteps(t, []string{"checkout", "plan", "approve", "apply"}, map[string]stepsCase{
		"in the queue": {working(jobs.SentBack), next(runs.Queued), "",
			"checkout:succeeded@1 plan:pending check:pending approve:pending apply:pending"},
		"at the step that it went back to": {working(jobs.SentBack), next(runs.Running), "plan",
			"checkout:succeeded@1 plan:running@2 check:pending approve:pending apply:pending"},
	})
}

func TestStepsOfARunThatStartsAfterAStepThatIsNew(t *testing.T) {
	pipeline := []string{"checkout", "plan", "lint", "approve", "apply", "verify"}
	atGate := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded approve:waiting apply:skipped verify:skipped")}
	failed := record.Run{ID: "run_1", Status: runs.Failed, FailedStep: "apply", Stages: resultsOf(t, "checkout:succeeded plan:succeeded approve:succeeded apply:failed verify:skipped")}
	next := func(first record.Run, status runs.State) []record.Run {
		return []record.Run{first, {ID: "run_2", Status: status, ResumeFromStep: "apply"}}
	}
	checkSteps(t, pipeline, map[string]stepsCase{
		"approved, at the step after the gate": {working(jobs.Approved), next(atGate, runs.Running), "apply",
			"checkout:succeeded@1 plan:succeeded@1 lint:pending approve:approved@1 apply:running@2 verify:pending"},
		"approved, at a later step": {working(jobs.Approved), next(atGate, runs.Running), "verify",
			"checkout:succeeded@1 plan:succeeded@1 lint:pending approve:approved@1 apply:succeeded@2 verify:running@2"},
		"approved, and its runner was lost": {jobs.Job{State: jobs.Failed, Gate: working(jobs.Approved).Gate}, next(atGate, runs.Interrupted), "verify",
			"checkout:succeeded@1 plan:succeeded@1 lint:skipped approve:approved@1 apply:unknown@2 verify:unknown@2"},
		"run again from the failed step": {jobs.Job{State: jobs.Working}, next(failed, runs.Running), "verify",
			"checkout:succeeded@1 plan:succeeded@1 lint:pending approve:succeeded@1 apply:succeeded@2 verify:running@2"},
	})
}

func TestStepsOfAMergeGateRunAfterAStepThatIsNew(t *testing.T) {
	opened := record.Run{ID: "run_1", Status: runs.Succeeded, Stages: resultsOf(t, "checkout:succeeded implement:succeeded publish:succeeded")}
	judges := func(status runs.State) []record.Run {
		return []record.Run{opened, {ID: "run_2", Status: status, Head: "abc1234"}}
	}
	checkSteps(t, []string{"checkout", "implement", "lint", "publish", "merge-gate", "merge"}, map[string]stepsCase{
		"at the merge": {jobs.Job{State: jobs.Working}, judges(runs.Running), "merge",
			"checkout:succeeded@1 implement:succeeded@1 lint:pending publish:succeeded@1 merge-gate:succeeded@2 merge:running@2"},
		"its runner was lost": {jobs.Job{State: jobs.Failed}, judges(runs.Interrupted), "merge",
			"checkout:succeeded@1 implement:succeeded@1 lint:skipped publish:succeeded@1 merge-gate:unknown@2 merge:unknown@2"},
	})
}

func TestStepsOfAnAutomatedJobAtAGateWithNoTimeout(t *testing.T) {
	pipeline := []string{"checkout", "spec", "approve-spec", "implement", "approve-prod", "deploy"}
	first := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded spec:succeeded approve-spec:waiting implement:skipped approve-prod:skipped deploy:skipped")}
	second := record.Run{ID: "run_2", Status: runs.Failed, FailedStep: "approve-prod", ResumeFromStep: "implement", Stages: resultsOf(t, "checkout:succeeded spec:resumed approve-spec:resumed implement:succeeded approve-prod:waiting deploy:skipped")}
	stopped := first
	stopped.Status, stopped.FailedStep = runs.Failed, "approve-spec"
	checkSteps(t, pipeline, map[string]stepsCase{
		"at its first gate": {jobs.Job{State: jobs.Failed, Automation: true}, []record.Run{stopped}, "approve-spec",
			"checkout:succeeded@1 spec:succeeded@1 approve-spec:failed@1 implement:skipped approve-prod:skipped deploy:skipped"},
		"at the second, after a person approved the first": {jobs.Job{State: jobs.Failed, Automation: true, Gate: &jobs.Gate{Decision: jobs.Approved}}, []record.Run{first, second}, "approve-prod",
			"checkout:succeeded@1 spec:succeeded@1 approve-spec:approved@1 implement:succeeded@2 approve-prod:failed@2 deploy:skipped"},
	})
}

func TestStepsOfAJobKeepTheResultOfAStepThatOnlyALaterRunHad(t *testing.T) {
	atGate := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded approve:waiting apply:skipped")}
	failed := record.Run{ID: "run_2", Status: runs.Failed, FailedStep: "plan", ResumeFromStep: "design", Stages: resultsOf(t, "checkout:succeeded design:succeeded plan:failed approve:skipped apply:skipped")}
	checkDecidedSteps(t, []string{"checkout", "design", "plan", "approve", "apply"}, map[string]jobs.GateDecision{"run_1": jobs.SentBack}, map[string]stepsCase{
		"run again from the step after it": {jobs.Job{State: jobs.Working}, []record.Run{atGate, failed, {ID: "run_3", Status: runs.Running, ResumeFromStep: "plan"}}, "plan",
			"checkout:succeeded@1 design:succeeded@2 plan:running@3 approve:pending apply:pending"},
	})
}

func TestStepsOfAJobSentBackOverAStepThatOnlyOneRunHad(t *testing.T) {
	pipeline := []string{"checkout", "plan", "approve", "apply", "approve-prod", "deploy"}
	run := func(id, from, steps string) record.Run {
		return record.Run{ID: id, Status: runs.Waiting, ResumeFromStep: from, Stages: resultsOf(t, steps)}
	}
	back := record.Run{ID: "run_3", Status: runs.Running, ResumeFromStep: "plan"}
	checkSteps(t, pipeline, map[string]stepsCase{
		"the first": {working(jobs.SentBack), []record.Run{
			run("run_1", "", "checkout:succeeded plan:succeeded check:succeeded approve:waiting apply:skipped approve-prod:skipped deploy:skipped"),
			run("run_2", "apply", "checkout:succeeded plan:resumed approve:resumed apply:succeeded approve-prod:waiting deploy:skipped"), back,
		}, "plan", "checkout:succeeded@1 plan:running@3 check:pending approve:pending apply:pending approve-prod:pending deploy:pending"},
		"the second": {working(jobs.SentBack), []record.Run{
			run("run_1", "", "checkout:succeeded plan:succeeded approve:waiting apply:skipped approve-prod:skipped deploy:skipped"),
			run("run_2", "plan", "checkout:succeeded plan:succeeded check:succeeded approve:waiting apply:skipped approve-prod:skipped deploy:skipped"), back,
		}, "plan", "checkout:succeeded@1 plan:running@3 approve:pending apply:pending approve-prod:pending deploy:pending check:pending"},
	})
}

func TestStepsOfAJobWhosePipelineLaterMovedItsGate(t *testing.T) {
	atGate := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded approve:waiting apply:skipped verify:skipped")}
	approved := working(jobs.Approved).Gate
	next := func(status runs.State, steps string) []record.Run {
		return []record.Run{atGate, {ID: "run_2", Status: status, ResumeFromStep: "apply", Stages: resultsOf(t, steps)}}
	}
	checkSteps(t, []string{"checkout", "plan", "apply", "approve", "verify"}, map[string]stepsCase{
		"approved, and done": {jobs.Job{State: jobs.Done, Gate: approved}, next(runs.Succeeded, "checkout:succeeded plan:resumed approve:resumed apply:succeeded verify:succeeded"), "verify",
			"checkout:succeeded@1 plan:succeeded@1 apply:succeeded@2 approve:approved@1 verify:succeeded@2"},
		"approved, and cancelled in the queue": {jobs.Job{State: jobs.Cancelled, Gate: approved}, next(runs.Cancelled, ""), "",
			"checkout:succeeded@1 plan:succeeded@1 apply:skipped approve:approved@1 verify:skipped"},
	})
}

func TestStepsOfAMergeGateRunAfterThePipelineLostAStep(t *testing.T) {
	opened := record.Run{ID: "run_1", Status: runs.Succeeded, Stages: resultsOf(t, "checkout:succeeded implement:succeeded lint:succeeded publish:succeeded")}
	judges := func(status runs.State) []record.Run {
		return []record.Run{opened, {ID: "run_2", Status: status, Head: "abc1234"}}
	}
	checkSteps(t, mergingSteps, map[string]stepsCase{
		"in the queue": {jobs.Job{State: jobs.Working}, judges(runs.Queued), "",
			"checkout:succeeded@1 implement:succeeded@1 lint:succeeded@1 publish:succeeded@1 merge-gate:pending merge:pending"},
		"at the merge": {jobs.Job{State: jobs.Working}, judges(runs.Running), "merge",
			"checkout:succeeded@1 implement:succeeded@1 lint:succeeded@1 publish:succeeded@1 merge-gate:succeeded@2 merge:running@2"},
	})
}

func TestStepsOfAJobCancelledWhileItsRunnerReachedAGate(t *testing.T) {
	pipeline := []string{"checkout", "spec", "approve-spec", "implement", "approve-prod", "deploy"}
	first := func(status runs.State) record.Run {
		return record.Run{ID: "run_1", Status: status, Stages: resultsOf(t, "checkout:succeeded spec:succeeded approve-spec:waiting implement:skipped approve-prod:skipped deploy:skipped")}
	}
	second := record.Run{ID: "run_2", Status: runs.Cancelled, ResumeFromStep: "implement", Stages: resultsOf(t, "checkout:succeeded spec:resumed approve-spec:resumed implement:succeeded approve-prod:waiting deploy:skipped")}
	checkSteps(t, pipeline, map[string]stepsCase{
		"the first": {jobs.Job{State: jobs.Cancelled}, []record.Run{first(runs.Cancelled)}, "",
			"checkout:succeeded@1 spec:succeeded@1 approve-spec:cancelled@1 implement:skipped approve-prod:skipped deploy:skipped"},
		"the second, after a person approved the first": {jobs.Job{State: jobs.Cancelled, Gate: &jobs.Gate{Decision: jobs.Approved}}, []record.Run{first(runs.Waiting), second}, "",
			"checkout:succeeded@1 spec:succeeded@1 approve-spec:approved@1 implement:succeeded@2 approve-prod:cancelled@2 deploy:skipped"},
	})
}

func TestStepsOfANextRunWithAnotherPipeline(t *testing.T) {
	atGate := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded approve:waiting apply:skipped")}
	next := func(status runs.State, from string) []record.Run {
		return []record.Run{atGate, {ID: "run_2", Status: status, ResumeFromStep: from}}
	}
	checkSteps(t, []string{"checkout", "design", "plan", "approve", "apply"}, map[string]stepsCase{
		"sent back to a new step, and cancelled in the queue": {jobs.Job{State: jobs.Cancelled, Gate: working(jobs.SentBack).Gate}, next(runs.Cancelled, "design"), "",
			"checkout:succeeded@1 design:skipped plan:skipped approve:skipped apply:skipped"},
	})
	checkSteps(t, []string{"checkout", "plan", "apply", "approve"}, map[string]stepsCase{
		"its gate comes later, and has its approval until the run stops there again": {working(jobs.Approved), next(runs.Running, "apply"), "apply",
			"checkout:succeeded@1 plan:succeeded@1 apply:running@2 approve:approved@1"},
	})
	checkSteps(t, []string{"checkout", "approve", "deploy"}, map[string]stepsCase{
		"its runner was lost at a new step": {jobs.Job{State: jobs.Failed, Gate: working(jobs.Approved).Gate}, next(runs.Interrupted, "deploy"), "deploy",
			"checkout:succeeded@1 plan:succeeded@1 approve:approved@1 apply:skipped deploy:unknown@2"},
	})
}

func TestStepsOfAGateHaveItsDecision(t *testing.T) {
	next := func(first string, status runs.State, from string) []record.Run {
		return []record.Run{{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, first)}, {ID: "run_2", Status: status, ResumeFromStep: from}}
	}
	const moved = "checkout:succeeded plan:succeeded approve:waiting check:skipped apply:skipped"
	checkSteps(t, []string{"checkout", "plan", "check", "approve", "apply"}, map[string]stepsCase{
		"sent back to a step that moved before it, and cancelled": {decided(jobs.Cancelled, jobs.SentBack), next(moved, runs.Cancelled, "check"), "",
			"checkout:succeeded@1 plan:succeeded@1 check:skipped approve:skipped apply:skipped"},
		"sent back to a step that moved before it, and lost": {decided(jobs.Failed, jobs.SentBack), next(moved, runs.Interrupted, "check"), "check",
			"checkout:succeeded@1 plan:succeeded@1 check:unknown@2 approve:skipped apply:skipped"},
		"approved before that step moved, and cancelled": {decided(jobs.Cancelled, jobs.Approved), next(moved, runs.Cancelled, "check"), "",
			"checkout:succeeded@1 plan:succeeded@1 check:skipped approve:approved@1 apply:skipped"},
		"approved before that step moved, and lost": {decided(jobs.Failed, jobs.Approved), next(moved, runs.Interrupted, "check"), "check",
			"checkout:succeeded@1 plan:succeeded@1 check:unknown@2 approve:approved@1 apply:skipped"},
	})
	const plain = "checkout:succeeded plan:succeeded approve:waiting apply:skipped"
	checkSteps(t, []string{"checkout", "design", "plan", "approve", "apply"}, map[string]stepsCase{
		"sent back to a new step": {working(jobs.SentBack), next(plain, runs.Queued, "design"), "",
			"checkout:succeeded@1 design:pending plan:pending approve:pending apply:pending"},
	})
	checkSteps(t, []string{"checkout", "plan", "approve", "apply"}, map[string]stepsCase{
		"sent back to a new step that the pipeline lost, and cancelled": {decided(jobs.Cancelled, jobs.SentBack), next(plain, runs.Cancelled, "design"), "",
			"checkout:succeeded@1 plan:succeeded@1 approve:skipped apply:skipped"},
		"sent back to a new step that the pipeline lost, and lost": {decided(jobs.Failed, jobs.SentBack), next(plain, runs.Interrupted, "design"), "design",
			"checkout:succeeded@1 plan:succeeded@1 approve:skipped apply:skipped design:unknown@2"},
	})
}

func TestStepsOfADecidedGateAfterARerun(t *testing.T) {
	const gateFirst, applyFirst = "checkout:succeeded plan:succeeded approve:waiting apply:skipped verify:skipped", "checkout:succeeded plan:succeeded apply:succeeded approve:waiting verify:skipped"
	const failedAtApply, failedAtPlan = "checkout:succeeded plan:resumed approve:resumed apply:failed verify:skipped", "checkout:succeeded plan:failed approve:skipped apply:skipped verify:skipped"
	again := func(first, from, second string) []record.Run {
		return []record.Run{
			{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, first)},
			{ID: "run_2", Status: runs.Failed, ResumeFromStep: from, Stages: resultsOf(t, second)},
			{ID: "run_3", Status: runs.Queued, ResumeFromStep: from},
		}
	}
	reran := jobs.Job{State: jobs.Working}
	approved, sentBack := map[string]jobs.GateDecision{"run_1": jobs.Approved}, map[string]jobs.GateDecision{"run_1": jobs.SentBack}
	checkDecidedSteps(t, gatedSteps, approved, map[string]stepsCase{
		"approved": {reran, again(gateFirst, "apply", failedAtApply), "", "checkout:succeeded@1 plan:succeeded@1 approve:approved@1 apply:pending verify:pending"},
		"approved, and then done again": {reran, slices.Concat(again(gateFirst, "apply", failedAtApply)[:2], []record.Run{{ID: "run_3", Status: runs.Queued, ResumeFromStep: "plan"}}), "",
			"checkout:succeeded@1 plan:pending approve:pending apply:pending verify:pending"},
		"approved, and then done again, and cancelled": {jobs.Job{State: jobs.Cancelled}, slices.Concat(again(gateFirst, "apply", failedAtApply)[:2], []record.Run{{ID: "run_3", Status: runs.Cancelled, ResumeFromStep: "plan"}}), "",
			"checkout:succeeded@1 plan:skipped approve:skipped apply:skipped verify:skipped"},
		"approved after the pipeline moved it to the front": {reran, again(applyFirst, "apply", failedAtApply), "", "checkout:succeeded@1 plan:succeeded@1 approve:approved@1 apply:pending verify:pending"},
	})
	checkSteps(t, gatedSteps, map[string]stepsCase{
		"cancelled at it, and then done again": {reran, slices.Delete(again(gateFirst, "approve", ""), 1, 2), "", "checkout:succeeded@1 plan:succeeded@1 approve:pending apply:pending verify:pending"},
	})
	checkDecidedSteps(t, gatedSteps, sentBack, map[string]stepsCase{
		"sent back": {reran, again(gateFirst, "plan", failedAtPlan), "", "checkout:succeeded@1 plan:pending approve:pending apply:pending verify:pending"},
	})
	checkDecidedSteps(t, []string{"checkout", "plan", "approve", "build", "apply", "verify"}, approved, map[string]stepsCase{
		"approved, with a new step after it": {reran, again(gateFirst, "build", "checkout:succeeded plan:resumed approve:resumed build:failed apply:skipped verify:skipped"), "",
			"checkout:succeeded@1 plan:succeeded@1 approve:approved@1 build:pending apply:pending verify:pending"},
	})
	checkDecidedSteps(t, []string{"checkout", "plan", "apply", "approve", "verify"}, approved, map[string]stepsCase{
		"approved, and then the pipeline moved it to the end": {reran, again(gateFirst, "apply", failedAtApply), "", "checkout:succeeded@1 plan:succeeded@1 apply:pending approve:approved@1 verify:pending"},
	})
}

func TestStepsOfAnEarlierGate(t *testing.T) {
	const first = "checkout:succeeded spec:succeeded approve-spec:waiting implement:skipped approve-prod:skipped deploy:skipped"
	atSecond := func(from, steps string) []record.Run {
		return []record.Run{{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, first)}, {ID: "run_2", Status: runs.Waiting, ResumeFromStep: from, Stages: resultsOf(t, steps)}}
	}
	waits := jobs.Job{State: jobs.Waiting, Gate: &jobs.Gate{Run: "run_2", Step: "approve-prod"}}
	const second = "checkout:succeeded spec:resumed approve-spec:resumed implement:succeeded approve-prod:waiting deploy:skipped"
	checkDecidedSteps(t, []string{"checkout", "spec", "approve-spec", "implement", "approve-prod", "deploy"}, map[string]jobs.GateDecision{"run_1": jobs.Approved}, map[string]stepsCase{
		"with the pipeline of its runs": {waits, atSecond("implement", second), "",
			"checkout:succeeded@1 spec:succeeded@1 approve-spec:approved@1 implement:succeeded@2 approve-prod:waiting@2 deploy:pending"},
		"after the pipeline lost the step that the run went on from": {waits, atSecond("design", "checkout:succeeded spec:resumed approve-spec:resumed design:succeeded implement:succeeded approve-prod:waiting deploy:skipped"), "",
			"checkout:succeeded@1 spec:succeeded@1 approve-spec:approved@1 implement:succeeded@2 approve-prod:waiting@2 deploy:pending design:succeeded@2"},
	})
	checkDecidedSteps(t, []string{"checkout", "spec", "implement", "approve-spec", "approve-prod", "deploy"}, map[string]jobs.GateDecision{"run_1": jobs.Approved}, map[string]stepsCase{
		"after the pipeline moved it": {waits, atSecond("implement", second), "",
			"checkout:succeeded@1 spec:succeeded@1 implement:succeeded@2 approve-spec:approved@1 approve-prod:waiting@2 deploy:pending"},
	})
}

func TestStepsOfAPipelineThatHadAnotherOrderInAnEarlierRun(t *testing.T) {
	run := func(id string, status runs.State, from, steps string) record.Run {
		return record.Run{ID: id, Status: status, ResumeFromStep: from, Stages: resultsOf(t, steps)}
	}
	first := run("run_1", runs.Waiting, "", "checkout:succeeded plan:succeeded apply:succeeded approve:waiting verify:skipped")
	second := run("run_2", runs.Waiting, "plan", "checkout:succeeded plan:succeeded approve:waiting apply:skipped verify:skipped")
	failed := run("run_3", runs.Failed, "apply", "checkout:succeeded plan:resumed approve:resumed apply:failed verify:skipped")
	const want = "checkout:succeeded@1 plan:succeeded@2 approve:approved@2 apply:pending verify:pending"
	checkDecidedSteps(t, gatedSteps, map[string]jobs.GateDecision{"run_1": jobs.SentBack, "run_2": jobs.Approved}, map[string]stepsCase{
		"approved, in the queue":         {working(jobs.Approved), []record.Run{first, second, run("run_3", runs.Queued, "apply", "")}, "", want},
		"approved, failed and run again": {jobs.Job{State: jobs.Working}, []record.Run{first, second, failed, run("run_4", runs.Queued, "apply", "")}, "", want},
	})
	checkDecidedSteps(t, []string{"checkout", "check", "plan", "approve", "apply"}, map[string]jobs.GateDecision{"run_1": jobs.SentBack}, map[string]stepsCase{
		"sent back to a step after one that passed": {working(jobs.SentBack), []record.Run{
			run("run_1", runs.Waiting, "", "checkout:succeeded plan:succeeded check:succeeded approve:waiting apply:skipped"),
			run("run_2", runs.Waiting, "check", "checkout:succeeded check:succeeded plan:succeeded approve:waiting apply:skipped"),
			run("run_3", runs.Running, "plan", ""),
		}, "plan", "checkout:succeeded@1 check:succeeded@2 plan:running@3 approve:pending apply:pending"},
	})
}

func TestStepsOfARerunFromBeforeADecidedGate(t *testing.T) {
	const atGate = "checkout:succeeded plan:succeeded approve:waiting apply:skipped verify:skipped"
	from := func(step string) []record.Run {
		return []record.Run{{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, atGate)}, {ID: "run_2", Status: runs.Queued, ResumeFromStep: step}}
	}
	for _, decision := range []jobs.GateDecision{jobs.Denied, jobs.TimedOut} {
		checkDecidedSteps(t, gatedSteps, map[string]jobs.GateDecision{"run_1": decision}, map[string]stepsCase{
			string(decision) + ", from the step before it": {jobs.Job{State: jobs.Working}, from("plan"), "", "checkout:succeeded@1 plan:pending approve:pending apply:pending verify:pending"},
			string(decision) + ", from the step before it, and cancelled": {jobs.Job{State: jobs.Cancelled}, slices.Concat(from("plan")[:1], []record.Run{{ID: "run_2", Status: runs.Cancelled, ResumeFromStep: "plan"}}), "",
				"checkout:succeeded@1 plan:skipped approve:skipped apply:skipped verify:skipped"},
			string(decision) + ", from the gate": {jobs.Job{State: jobs.Working}, from("approve"), "", "checkout:succeeded@1 plan:succeeded@1 approve:pending apply:pending verify:pending"},
		})
	}
}

func TestStepsOfAnApprovedJobThatWasCancelledAndRunAgainFromBeforeItsGate(t *testing.T) {
	atGate := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded approve:waiting apply:skipped verify:skipped")}
	checkDecidedSteps(t, gatedSteps, map[string]jobs.GateDecision{"run_1": jobs.Approved}, map[string]stepsCase{
		"in the queue": {jobs.Job{State: jobs.Working}, []record.Run{atGate, {ID: "run_2", Status: runs.Queued, ResumeFromStep: "plan"}}, "",
			"checkout:succeeded@1 plan:pending approve:pending apply:pending verify:pending"},
		"and failed": {jobs.Job{State: jobs.Failed}, []record.Run{atGate, {ID: "run_2", Status: runs.Failed, ResumeFromStep: "plan", Stages: resultsOf(t, "checkout:succeeded plan:failed approve:skipped apply:skipped verify:skipped")}}, "",
			"checkout:succeeded@1 plan:failed@2 approve:skipped apply:skipped verify:skipped"},
	})
}

func TestStepsOfARunThatGoesOnBehindAGateThatNobodyDecided(t *testing.T) {
	atGate := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded approve:waiting apply:skipped verify:skipped")}
	checkSteps(t, gatedSteps, map[string]stepsCase{
		"in the queue": {jobs.Job{State: jobs.Working}, []record.Run{atGate, {ID: "run_2", Status: runs.Queued, ResumeFromStep: "apply"}}, "",
			"checkout:succeeded@1 plan:succeeded@1 approve:pending apply:pending verify:pending"},
		"and failed": {jobs.Job{State: jobs.Failed}, []record.Run{atGate, {ID: "run_2", Status: runs.Failed, ResumeFromStep: "apply", Stages: resultsOf(t, "checkout:succeeded plan:resumed approve:resumed apply:failed verify:skipped")}}, "",
			"checkout:succeeded@1 plan:succeeded@1 approve:skipped apply:failed@2 verify:skipped"},
	})
}

func TestStepsOfARunHaveTheOrderOfItsPipeline(t *testing.T) {
	first := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded check:succeeded approve:waiting apply:skipped")}
	checkSteps(t, []string{"checkout", "check", "plan", "approve", "apply"}, map[string]stepsCase{
		"sent back to a step that moved to the front": {working(jobs.SentBack), []record.Run{first, {ID: "run_2", Status: runs.Running, ResumeFromStep: "check"}}, "check",
			"checkout:succeeded@1 check:running@2 plan:pending approve:pending apply:pending"},
		"and ended there": {jobs.Job{State: jobs.Failed}, []record.Run{first, {ID: "run_2", Status: runs.Failed, ResumeFromStep: "check", Stages: resultsOf(t, "checkout:succeeded check:failed plan:skipped approve:skipped apply:skipped")}}, "",
			"checkout:succeeded@1 check:failed@2 plan:skipped approve:skipped apply:skipped"},
		"and lost its runner there, so only the order of the first run is known": {decided(jobs.Failed, jobs.SentBack), []record.Run{first, {ID: "run_2", Status: runs.Interrupted, ResumeFromStep: "check"}}, "check",
			"checkout:succeeded@1 check:unknown@2 plan:succeeded@1 approve:skipped apply:skipped"},
	})
}

func TestStepsOfAJobKeepAnApprovalWhenItsRunnerWasLost(t *testing.T) {
	first := record.Run{ID: "run_1", Status: runs.Waiting, Stages: resultsOf(t, "checkout:succeeded plan:succeeded apply:succeeded approve:waiting verify:skipped")}
	lost, next := record.Run{ID: "run_2", Status: runs.Interrupted, ResumeFromStep: "apply"}, record.Run{ID: "run_3", Status: runs.Queued, ResumeFromStep: "apply"}
	checkSteps(t, []string{"checkout", "plan", "apply", "approve", "verify"}, map[string]stepsCase{
		"after its pipeline changed and changed back": {working(jobs.Approved), []record.Run{first, lost, next}, "",
			"checkout:succeeded@1 plan:succeeded@1 apply:pending approve:approved@1 verify:pending"},
	})
}
