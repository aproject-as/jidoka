package engine_test

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/runs"
)

type randomJob struct {
	*rand.Rand
	t         *testing.T
	pipeline  []string
	job       jobs.Job
	history   []record.Run
	decisions map[string]jobs.GateDecision
	latest    map[string]jobs.GateDecision
	stands    map[string]bool
	gate      string
	story     []string
}

func (r *randomJob) happens(format string, args ...any) {
	r.t.Helper()
	r.story = append(r.story, fmt.Sprintf(format, args...))
	for _, step := range engine.StepsOf(r.pipeline, record.Job{Job: r.job}, r.history, record.Progress{}, r.decisions) {
		decision := r.latest[step.Name]
		notStarted := step.State == "pending" || step.State == "skipped"
		switch {
		case step.State == "approved" && decision != jobs.Approved,
			decision == jobs.SentBack && !notStarted,
			decision != jobs.SentBack && r.stands[step.Name] && step.State != string(decision):
			r.t.Fatalf("%s shows %q, and its decision is %q, after:\n%s", step.Name, step.State, decision, strings.Join(r.story, "\n"))
		}
	}
}

func (r *randomJob) changePipeline() {
	at := 1 + r.IntN(len(r.pipeline)-1)
	step, others := r.pipeline[at], slices.Delete(slices.Clone(r.pipeline), at, at+1)
	switch change := r.IntN(9); {
	case change == 0 && len(others) > 3:
		r.pipeline = others
	case change == 1:
		r.pipeline = slices.Insert(slices.Clone(r.pipeline), at, fmt.Sprintf("new-%d", len(r.story)))
	case change == 2:
		r.pipeline = slices.Insert(others, 1+r.IntN(len(others)), step)
	default:
		return
	}
	if count := len(r.history); len(r.history[count-1].Stages) == 0 {
		afterItsGate := count > 1 && r.history[count-2].Status == runs.Waiting
		maps.DeleteFunc(r.stands, func(name string, _ bool) bool { return !afterItsGate || name != r.gate })
	}
	r.happens("the pipeline is %v", r.pipeline)
}

func (r *randomJob) run(from string) (runs.State, string) {
	order, first := r.pipeline, max(0, slices.Index(r.pipeline, from))
	r.history = append(r.history, record.Run{ID: fmt.Sprintf("run_%d", len(r.history)+1), Status: runs.Queued, ResumeFromStep: from})
	run := &r.history[len(r.history)-1]
	r.job.State = jobs.Working
	maps.DeleteFunc(r.stands, func(name string, _ bool) bool { return !slices.Contains(order[:first], name) })
	r.happens("%s starts from %q", run.ID, from)
	end := func(status runs.State, state jobs.State, step string, stages []runnerv1.StageResult) (runs.State, string) {
		run.Status, run.Stages, r.job.State = status, stages, state
		r.happens("%s is %s at %q", run.ID, status, step)
		return status, step
	}
	if r.IntN(10) == 0 {
		return end(runs.Cancelled, jobs.Cancelled, "", nil)
	}
	run.Status = runs.Running
	stages := make([]runnerv1.StageResult, len(order))
	for index, name := range order {
		stages[index] = runnerv1.StageResult{Name: name, State: runnerv1.StageSkipped}
		if index > 0 && index < first {
			stages[index].Outcome = runnerv1.StageOutcomeResumed
		}
	}
	if from != "" && first == 0 {
		return end(runs.Failed, jobs.Failed, "", stages)
	}
	for index, name := range order {
		if index > 0 && index < first {
			continue
		}
		dice := r.IntN(20)
		switch {
		case dice == 0:
			return end(runs.Interrupted, jobs.Working, name, nil)
		case strings.HasPrefix(name, "gate"):
			stages[index].State = runnerv1.StageWaiting
			r.gate, r.job.Gate = name, &jobs.Gate{Run: run.ID, Step: name}
			delete(r.latest, name)
			return end(runs.Waiting, jobs.Waiting, name, stages)
		case dice < 3:
			stages[index].State = "failed"
			return end(runs.Failed, jobs.Failed, name, stages)
		}
		stages[index].State = "succeeded"
	}
	return end(runs.Succeeded, jobs.Done, "", stages)
}

func (r *randomJob) decide(decision jobs.GateDecision) {
	r.decisions[r.job.Gate.Run], r.latest[r.gate] = decision, decision
	r.job.Gate = &jobs.Gate{Decision: decision}
	r.stands[r.gate] = true
}

func (r *randomJob) next(status runs.State, step, from string) (string, bool) {
	at := slices.Index(r.pipeline, step)
	switch {
	case status == runs.Interrupted:
		return from, true
	case status == runs.Failed && at > 0:
		r.job.Gate = nil
		return r.pipeline[1+r.IntN(at)], true
	case status != runs.Waiting:
		return "", false
	case at > 0 && at+1 < len(r.pipeline) && r.IntN(2) == 0:
		r.decide(jobs.Approved)
		return r.pipeline[at+1], true
	case at > 1 && r.IntN(3) > 0:
		r.decide(jobs.SentBack)
		return r.pipeline[1+r.IntN(at-1)], true
	case at > 0 && r.IntN(2) == 0:
		r.job.State = jobs.Cancelled
		r.happens("a person cancels it")
		r.job.Gate = nil
		return r.pipeline[1+r.IntN(at)], true
	}
	r.decide(jobs.Denied)
	r.job.State = jobs.Cancelled
	r.happens("a person denies it")
	return "", false
}

func TestStepsOfRandomJobsShowEachDecisionAsItIs(t *testing.T) {
	for seed := range uint64(20000) {
		r := &randomJob{
			Rand: rand.New(rand.NewPCG(seed, 1)), t: t, pipeline: []string{"checkout", "plan", "check", "gate-1", "build", "gate-2", "deploy"},
			decisions: map[string]jobs.GateDecision{}, latest: map[string]jobs.GateDecision{}, stands: map[string]bool{},
		}
		for from, goes := "", true; goes && len(r.history) < 6; {
			status, step := r.run(from)
			r.changePipeline()
			from, goes = r.next(status, step, from)
		}
	}
}
