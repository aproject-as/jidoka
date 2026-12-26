package engine

import (
	"slices"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/runs"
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
	return nil
}

// StepStates says how far a job is in the steps of its pipeline. Started has the
// steps of its last run while that run has no results yet.
func StepStates(pipeline []string, job record.Job, history []record.Run, started []string) []StepState {
	if len(history) == 0 {
		if len(pipeline) == 0 {
			return nil
		}
		steps := make([]StepState, 0, len(pipeline))
		for _, name := range pipeline {
			steps = append(steps, StepState{Name: name, State: "pending"})
		}
		return steps
	}

	start := len(history) - 1
	for start > 0 && history[start].ResumeFromStep != "" && history[start-1].Status == runs.Waiting {
		start--
	}
	group := history[start:]

	order := make([]string, 0)
	seen := make(map[string]StepState)
	put := func(step StepState) {
		if _, ok := seen[step.Name]; !ok {
			order = append(order, step.Name)
		}
		seen[step.Name] = step
	}

	for idx, run := range group {
		isContinuation := idx > 0 && run.ResumeFromStep != ""
		isLast := idx == len(group)-1
		going := run.Status == runs.Running || run.Status == runs.Queued
		if isContinuation {
			// A run that resumes before the gate was sent back, so it runs those
			// steps again.
			gate := slices.IndexFunc(order, func(name string) bool { return seen[name].State == runnerv1.StageWaiting })
			if back := slices.Index(order, run.ResumeFromStep); back >= 0 && back < gate {
				for _, name := range order[back:] {
					delete(seen, name)
				}
				order = order[:back]
			}
			for name, existing := range seen {
				if existing.State == runnerv1.StageWaiting {
					existing.State = string(jobs.Approved)
					seen[name] = existing
				}
			}
		}

		if len(run.Stages) > 0 {
			for _, stage := range run.Stages {
				if isContinuation {
					if stage.Name == "checkout" && seen["checkout"].State == "succeeded" {
						continue
					}
					if stage.State == runnerv1.StageSkipped && stage.Outcome == runnerv1.StageOutcomeResumed {
						continue
					}
					if stage.State == runnerv1.StageSkipped {
						if prev, ok := seen[stage.Name]; ok && (prev.State == "succeeded" || prev.State == string(jobs.Approved)) {
							continue
						}
					}
				}
				put(StepState{
					Name:           stage.Name,
					State:          stage.State,
					DurationMillis: stage.DurationMillis,
					Error:          stage.Error,
				})
			}
		} else if isLast && len(started) > 0 {
			for sIdx, name := range started {
				if isContinuation && name == "checkout" && seen["checkout"].State == "succeeded" {
					continue
				}
				stepState := "unknown"
				if going {
					if sIdx == len(started)-1 {
						stepState = "running"
					} else {
						stepState = "succeeded"
					}
				}
				put(StepState{Name: name, State: stepState})
			}
		}

		if isContinuation && isLast && going && len(run.Stages) == 0 {
			for name, existing := range seen {
				if existing.State == runnerv1.StageSkipped {
					existing.State = "pending"
					seen[name] = existing
				}
			}
		}
	}

	latestRun := group[len(group)-1]
	going := latestRun.Status == runs.Running || latestRun.Status == runs.Queued
	resumingAfterGate := job.State == jobs.Working && job.Gate != nil && (job.Gate.Decision == jobs.Approved || job.Gate.Decision == jobs.SentBack)

	gateResolved := false
	for _, name := range order {
		existing := seen[name]
		if existing.State == runnerv1.StageWaiting {
			if job.State == jobs.Waiting {
				gateResolved = true
				continue
			}
			switch {
			case job.Gate != nil && job.Gate.Decision == jobs.Approved:
				existing.State = string(jobs.Approved)
				if resumingAfterGate {
					gateResolved = true
				}
			case job.Gate != nil && job.Gate.Decision == jobs.SentBack && job.State == jobs.Working:
				existing.State = "pending"
				gateResolved = true
			case job.Gate != nil && job.Gate.Decision == jobs.Denied:
				existing.State = string(jobs.Denied)
			case job.Gate != nil && job.Gate.Decision == jobs.TimedOut:
				existing.State = string(jobs.TimedOut)
			default:
				existing.State = "cancelled"
			}
			seen[name] = existing
		} else if gateResolved && existing.State == runnerv1.StageSkipped {
			existing.State = "pending"
			seen[name] = existing
		}
	}

	if job.State == jobs.PRReady && !WaitsForChecks(job) {
		if mergeStep, ok := seen["merge"]; ok && mergeStep.State == "succeeded" {
			mergeStep.State = "held"
			seen["merge"] = mergeStep
		}
	}

	planned := make(map[string]bool, len(pipeline))
	for _, name := range pipeline {
		planned[name] = true
	}
	allInPipeline := true
	for _, name := range order {
		if !planned[name] {
			allInPipeline = false
			break
		}
	}

	if len(pipeline) == 0 || (len(order) > 0 && !allInPipeline) {
		steps := make([]StepState, 0, len(order))
		for _, name := range order {
			steps = append(steps, seen[name])
		}
		return steps
	}

	unreached := runnerv1.StageSkipped
	if going || job.State == jobs.Waiting || resumingAfterGate {
		unreached = "pending"
	}
	steps := make([]StepState, 0, len(pipeline))
	for _, name := range pipeline {
		if existing, ok := seen[name]; ok {
			steps = append(steps, existing)
		} else {
			steps = append(steps, StepState{Name: name, State: unreached})
		}
	}
	return steps
}
