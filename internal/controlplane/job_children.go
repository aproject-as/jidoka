package controlplane

import (
	"context"
	"strings"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/apicall"
	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/insights"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

type jobViews struct {
	current  *current
	callers  apicall.Callers
	store    *jobstore.Store
	insights *insights.Insights
	identity *identity.Store
	engine   *engine.Engine
	serverID string
}

func (v jobViews) childJobs(ctx context.Context, parentID string) ([]*tsunev1.ChildJob, error) {
	linked, err := engine.LinkedJobs{Jobs: v.store}.Below(ctx, parentID, v.callers.Readable)
	if err != nil {
		return nil, err
	}
	children, ids := make([]record.Job, len(linked)), make([]string, len(linked))
	for index, child := range linked {
		children[index], ids[index] = child.Job, child.ID
	}
	members, err := v.mergers(ctx, children...)
	if err != nil {
		return nil, err
	}
	decisions, err := v.store.GateDecisions(ctx, ids...)
	if err != nil {
		return nil, err
	}
	var views []*tsunev1.ChildJob
	for _, child := range linked {
		history, err := v.store.RunsOf(ctx, child.ID)
		if err != nil {
			return nil, err
		}
		var runnerName, summary, gateStep, gateMessage string
		if len(history) > 0 {
			latestRun := &history[len(history)-1]
			runnerName = latestRun.Runner
			if latestRun.Report != nil {
				summary = strings.TrimSpace(latestRun.Report.Summary)
			}
		}
		if summary == "" && (child.State == jobs.Failed || child.State == jobs.Cancelled) {
			msg, err := v.store.LatestMessage(ctx, child.ID)
			if err != nil {
				return nil, err
			}
			summary = strings.TrimSpace(msg)
		}
		if child.State == jobs.Waiting && child.Gate != nil {
			gateStep = child.Gate.Step
			gateMessage = strings.TrimSpace(child.Gate.Message)
		}
		waitsForChecks := engine.WaitsForChecks(child.Job)
		view := &tsunev1.ChildJob{
			Id:             child.ID,
			Pipeline:       child.Agent,
			State:          jobStateOf(child.State, anyRunning(history)),
			WaitsForChecks: waitsForChecks,
			Title:          child.Title,
			Runner:         runnerName,
			TriggerOrigin:  child.Trigger,
			Summary:        summary,
			GateStep:       gateStep,
			GateMessage:    gateMessage,
			Repo:           child.Repo,
			ParentId:       child.ParentJobID,
			PullRequest:    v.pullRequestMessage(child.Job, members),
		}
		for _, later := range child.LaterJobs {
			view.Later = append(view.Later, &tsunev1.LaterJob{Repo: later.Repo, Title: later.Title, When: later.When, WillNotStart: later.WillNotStart})
		}
		steps, err := v.stepsOf(ctx, v.engine.FactoryForJob(ctx, child.Job, history), child.Job, history, decisions[child.ID])
		if err != nil {
			return nil, err
		}
		for _, step := range steps {
			view.Steps = append(view.Steps, &tsunev1.ChildStep{Name: step.Name, State: stepState(step.State), Duration: millis(step.DurationMillis), Error: step.Error})
		}
		views = append(views, view)
	}
	v.readChecks(ctx, children, func(index int, checks *tsunev1.ChecksSummary) { views[index].Checks = checks })
	return views, nil
}

func effectiveRunsOnFrom(loaded *factory.Factory, job record.Job) []string {
	var pipeline factory.Pipeline
	if loaded != nil {
		pipeline, _ = loaded.Pipeline(job.Agent)
	}
	return engine.EffectiveRunsOn(pipeline, job.RunsOn)
}

func (v jobViews) stepsOf(ctx context.Context, loaded *factory.Factory, job record.Job, history []record.Run, decisions map[string]jobs.GateDecision) ([]engine.StepState, error) {
	pipeline, _ := loaded.Pipeline(job.Agent)
	var names []string
	for _, step := range pipeline.Steps {
		names = append(names, step.Name)
	}
	var last record.Progress
	if count := len(history); count > 0 && len(history[count-1].Stages) == 0 {
		var err error
		if last, err = v.store.RunProgress(ctx, history[count-1].ID); err != nil {
			return nil, err
		}
	}
	return engine.StepsOf(names, job, history, last, decisions), nil
}

func pipelineStepsFrom(loaded *factory.Factory, name string, options contract.AgentOptions) []stepView {
	if loaded == nil {
		return []stepView{}
	}
	pipeline, ok := loaded.Pipeline(name)
	if !ok {
		return []stepView{}
	}
	return stepViews(loaded, pipeline.WithAgentOptions(options))
}

func truncateUTF8(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

type stepView struct {
	Name   string
	Agents []runnerv1.Agent
}

func stepViews(loaded *factory.Factory, pipeline factory.Pipeline) []stepView {
	steps := make([]stepView, 0, len(pipeline.Steps))
	for _, step := range pipeline.Steps {
		steps = append(steps, stepView{Name: step.Name, Agents: loaded.StepAgents(pipeline.EffectiveStep(step))})
	}
	return steps
}
