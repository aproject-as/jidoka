package engine

import (
	"slices"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/runs"
)

const (
	checkout = "checkout"

	stepPending   = "pending"
	stepRunning   = "running"
	stepSucceeded = "succeeded"
	stepFailed    = "failed"
	stepCancelled = "cancelled"
	stepHeld      = "held"
	stepUnknown   = "unknown"
)

type StepState struct {
	Name           string
	State          string
	DurationMillis int64
	Error          string
	StartedAt      time.Time
	RunID          string
}

// StepsOf reads last, the progress of the job's last run, only while that run has no results.
// Each of the decisions has the ID of the run that stopped at the gate.
func StepsOf(pipeline []string, job record.Job, history []record.Run, last record.Progress, decisions map[string]jobs.GateDecision) []StepState {
	history = runsSinceTheFirstStep(history)
	started := startedSteps{}
	for index, run := range history {
		if index > 0 {
			started.beginRun(pipeline, history[:index+1], decisions)
		}
		started.addResults(run)
	}
	var latest record.Run
	if len(history) > 0 {
		latest = history[len(history)-1]
	}
	if len(history) == 0 || len(latest.Stages) > 0 {
		last = record.Progress{}
	}
	if last.Step != "" {
		started.addProgress(pipeline, history, last)
	}
	started.addDecisions(decisions)
	started.addJobState(job)

	notStarted := runnerv1.StageSkipped
	if going(latest) || job.State.InTurn() {
		notStarted = stepPending
	}
	var steps []StepState
	for _, name := range shownSteps(pipeline, history, last.Step) {
		step, ok := started[name]
		if !ok {
			step = StepState{Name: name, State: notStarted}
		}
		steps = append(steps, step)
	}
	return steps
}

func runsSinceTheFirstStep(history []record.Run) []record.Run {
	first, lastMergeGate := 0, -1
	for index, run := range history {
		switch {
		case run.Head != "":
			lastMergeGate = index
		case run.ResumeFromStep == "":
			first = index
		}
	}
	var counted []record.Run
	for index, run := range history {
		if index >= first && (run.Head == "" || index == lastMergeGate) {
			counted = append(counted, run)
		}
	}
	return counted
}

func going(run record.Run) bool {
	return run.Status == runs.Queued || run.Status == runs.Running
}

func shownSteps(pipeline []string, history []record.Run, current string) []string {
	reported := reportedSteps(history...)
	lost := func(name string) bool { return !slices.Contains(pipeline, name) }
	switch {
	case current != "" && lost(current):
		return union(reported, []string{current})
	case !slices.ContainsFunc(reported, lost):
		return pipeline
	case going(history[len(history)-1]):
		return union(reported, pipeline)
	case current != "":
		return union(reported, []string{current})
	}
	return reported
}

// The first order that has both steps counts, but a decision is a recorded fact, so any order can keep it.
func doesAgain(name, from string, decided bool, orders ...[]string) bool {
	again, known := false, false
	for _, order := range orders {
		at, first := slices.Index(order, name), slices.Index(order, from)
		switch {
		case at < 0 || first < 0:
			continue
		case decided && at < first:
			return false
		case !known:
			again, known = at >= first, true
		}
	}
	return again
}

func ownSteps(pipeline []string, history []record.Run) []string {
	run, earlier := history[len(history)-1], history[:len(history)-1]
	if run.ResumeFromStep != "" {
		return stepsFrom(pipeline, run.ResumeFromStep)
	}
	own := pipeline
	if run.Head != "" {
		// Nothing here names the first step of a merge gate run, so it is the one after the reported steps.
		reported := reportedSteps(earlier...)
		for index, name := range pipeline {
			if slices.Contains(reported, name) {
				own = pipeline[index+1:]
			}
		}
	}
	return own
}

func reportedSteps(history ...record.Run) []string {
	var names []string
	for _, run := range history {
		for _, stage := range run.Stages {
			names = union(names, []string{stage.Name})
		}
	}
	return names
}

func stepsFrom(order []string, name string) []string {
	if at := slices.Index(order, name); at >= 0 {
		return order[at:]
	}
	return nil
}

func union(names, others []string) []string {
	all := slices.Clone(names)
	for _, name := range others {
		if !slices.Contains(all, name) {
			all = append(all, name)
		}
	}
	return all
}

type startedSteps map[string]StepState

func (s startedSteps) beginRun(pipeline []string, history []record.Run, decisions map[string]jobs.GateDecision) {
	run, previous := history[len(history)-1], history[len(history)-2]
	order := reportedSteps(run)
	if going(run) {
		order = pipeline
	}
	s.addDecisions(decisions)
	for name, step := range s {
		decided := step.State == string(decisions[step.RunID])
		switch {
		case step.State == runnerv1.StageWaiting:
			delete(s, name)
		// With no order of its own, a run after an approval goes on behind the gate, and a run from the same step as the one before does no more again.
		case step.RunID == previous.ID && step.State == string(jobs.Approved) && len(order) == 0,
			step.RunID != previous.ID && run.ResumeFromStep == previous.ResumeFromStep:
			continue
		case doesAgain(name, run.ResumeFromStep, decided, order, reportedSteps(runOf(step, history)), pipeline):
			delete(s, name)
		}
	}
	if s[checkout].State != stepSucceeded {
		delete(s, checkout)
	}
}

func runOf(step StepState, history []record.Run) record.Run {
	return history[slices.IndexFunc(history, func(run record.Run) bool { return run.ID == step.RunID })]
}

func (s startedSteps) addResults(run record.Run) {
	for _, stage := range run.Stages {
		checkedOutBefore := stage.Name == checkout && stage.State == stepSucceeded && s[checkout].State == stepSucceeded
		switch {
		case stage.State == runnerv1.StageSkipped || checkedOutBefore:
			continue
		case stage.State == runnerv1.StageWaiting:
			s[stage.Name] = StepState{Name: stage.Name, State: gateState(run.Status), RunID: run.ID}
		default:
			s[stage.Name] = StepState{Name: stage.Name, State: stage.State, DurationMillis: stage.DurationMillis, Error: stage.Error, StartedAt: stage.StartedAt, RunID: run.ID}
		}
	}
}

func gateState(stopped runs.State) string {
	switch stopped {
	case runs.Waiting:
		return runnerv1.StageWaiting
	case runs.Cancelled:
		return stepCancelled
	}
	return stepFailed
}

func (s startedSteps) addProgress(pipeline []string, history []record.Run, last record.Progress) {
	run := history[len(history)-1]
	passed, current := stepUnknown, stepUnknown
	if going(run) {
		passed, current = stepSucceeded, stepRunning
	}
	own := ownSteps(pipeline, history)
	for _, name := range pipeline[:max(0, slices.Index(pipeline, last.Step))] {
		_, known := s[name]
		if !known && (name == checkout || slices.Contains(own, name)) {
			s[name] = StepState{Name: name, State: passed, RunID: run.ID}
		}
	}
	step := StepState{Name: last.Step, State: current, RunID: run.ID}
	if last.StepStartedAt != nil {
		step.StartedAt = *last.StepStartedAt
	}
	s[last.Step] = step
}

func (s startedSteps) addDecisions(decisions map[string]jobs.GateDecision) {
	for name, step := range s {
		decision := decisions[step.RunID]
		switch {
		case step.State != runnerv1.StageWaiting || decision == "":
			continue
		case decision == jobs.SentBack:
			delete(s, name)
		default:
			step.State = string(decision)
			s[name] = step
		}
	}
}

func (s startedSteps) addJobState(job record.Job) {
	for name, step := range s {
		switch {
		case step.State != runnerv1.StageWaiting || job.State == jobs.Waiting:
			continue
		case job.State == jobs.Working:
			delete(s, name)
		default:
			step.State = stepCancelled
			s[name] = step
		}
	}
	if merge := s["merge"]; merge.State == stepSucceeded && job.State == jobs.PRReady && job.Group(WaitsForChecks(job)) == jobs.GroupNeedsPerson {
		merge.State = stepHeld
		s["merge"] = merge
	}
}
