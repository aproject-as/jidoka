// Package engine moves jobs through their states and hands runs to runners.
package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/factory/live"
	"github.com/LeonBerner/tsune/internal/fleet"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/metrics"
	"github.com/LeonBerner/tsune/internal/runs"
	"github.com/LeonBerner/tsune/internal/ship"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

const tickInterval = time.Second

var ErrInvalidCompletion = errors.New("invalid run completion")

var ErrPermanentTrigger = errors.New("permanent trigger failure")

func BotEmail(handle string) string { return handle + "@users.noreply.github.com" }

// TriggerStarter is idempotent: the same SourceKey gives the job the first call made.
type TriggerStarter func(ctx context.Context, trigger record.Trigger) (record.Job, bool, error)

// New needs Store and Access, and a nil pointer in any interface here counts as absent.
type Options struct {
	Store Store
	// Without Snapshots, a run uses the factory of the moment that it is claimed,
	// and no eval job can run.
	Snapshots *factory.Store
	// Without Fleet, Wait does not say what the runners lack.
	Fleet *fleet.Store
	// Live is asked at each use. A run keeps the factory, the run timeout and the
	// handle that it was queued with. All else applies to every run at once.
	Live live.Reader
	// Without Saved, only config.yaml has projects.
	Saved         live.Saved
	NotifyWebhook string
	// Without Trigger, Traces, or the forges and trackers of Live, what the outbox
	// holds for them stays there unsent.
	Trigger      TriggerStarter
	Traces       SpanExporter
	MayStartJobs func(ctx context.Context, login string) (bool, error)
	// An error from Writer stops work on every comment until a later look. Without
	// Writer, nobody reads a comment that says stop, so Tsune merges nothing itself.
	Writer     func(ctx context.Context, repo forge.RepoRef, account forge.Account, jobID string, commands bool) (ship.Writer, error)
	Access     Access
	PublicURL  string
	PRInterval time.Duration
	// Recheck is the longest a job waits for a look at it. Zero is LeaseDuration.
	Recheck time.Duration
	// JobChanged hears of each job that must be looked at again. NewDurable sets it.
	JobChanged func(jobID string)
	Metrics    metrics.Meter
	Log        io.Writer
}

type Engine struct {
	Options
	mu       sync.RWMutex
	current  *runConfig
	configs  configCache
	measured measured
	wake     chan struct{}
	comments commentReads
	// lostEvalPRs has the eval jobs whose pull request Tsune did not find, so that the log says it once.
	lostEvalPRs sync.Map
	warm        warmReads
}

func New(options Options) (*Engine, error) {
	options.Store = present(options.Store)
	options.Live = present(options.Live)
	options.Saved = present(options.Saved)
	options.Traces = present(options.Traces)
	options.Metrics = present(options.Metrics)
	options.Access = present(options.Access)
	if options.Store == nil {
		return nil, errors.New("the engine needs a store")
	}
	if options.Access == nil {
		return nil, errors.New("the engine needs Access, which says who may write")
	}
	if options.Log == nil {
		options.Log = io.Discard
	}
	if options.Live == nil {
		options.Live = &live.Settings{}
	}
	options.Recheck = cmp.Or(options.Recheck, LeaseDuration)
	if options.Metrics != nil && options.Metrics != metrics.Discard {
		options.Store.Observe(measureWork(options.Metrics))
	}
	return &Engine{Options: options, measured: measure(options.Metrics), wake: make(chan struct{}, 1)}, nil
}

func present[T any](option T) T {
	if value := reflect.ValueOf(option); value.Kind() == reflect.Pointer && value.IsNil() {
		var absent T
		return absent
	}
	return option
}

func (e *Engine) now() time.Time { return e.Store.Now() }

// An eval job's pull request never merges, whatever its project says. Only a
// person merges a forked job's, so two pull requests for the same work never
// both merge by themselves. autoMerges is asked at each claim, hand-off and
// look, so turning it off stops a pull request that already waits for its checks.
func (e *Engine) autoMerges(ctx context.Context, job record.Job) (bool, error) {
	if job.Eval || job.ForkOf != "" || e.Writer == nil {
		return false, nil
	}
	project, err := e.project(ctx, job.Repo)
	return project.AutoMerge, err
}

func (e *Engine) forges() forge.Forges { return e.Live.Settings().Forges }

func (e *Engine) projects(ctx context.Context) (factory.Projects, error) {
	return e.Live.Settings().AllProjects(ctx, e.Saved)
}

func (e *Engine) project(ctx context.Context, repo string) (factory.Project, error) {
	projects, err := e.projects(ctx)
	project, _ := projects.Of(repo)
	return project, err
}

func (e *Engine) projectCaps(ctx context.Context) (record.ProjectCaps, error) {
	projects, err := e.projects(ctx)
	if err != nil {
		return nil, err
	}
	caps := record.ProjectCaps{}
	for _, project := range projects {
		if project.MaxRunningJobs != nil {
			caps.Set(project.Repo, *project.MaxRunningJobs)
		}
	}
	return caps, nil
}

func (e *Engine) currentFactory() *factory.Factory {
	return e.currentConfig().factory
}

// In serve, delivery has its own loop, so a slow target cannot delay leases.
func (e *Engine) serve(ctx context.Context) {
	delivered := make(chan struct{})
	go func() { e.runDeliveries(ctx); close(delivered) }()
	defer func() { <-delivered }()
	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := e.ExpireLeases(ctx); err != nil && ctx.Err() == nil {
				fmt.Fprintf(e.Log, "tsune: engine: %v\n", err)
			}
		}
	}
}

type cannotRunError struct{ reason string }

func (e *cannotRunError) Error() string { return e.reason }

func (e *Engine) advance(ctx context.Context, job record.Job) error {
	err := e.queueNextRun(ctx, job)
	if cannot, ok := errors.AsType[*cannotRunError](err); ok {
		return e.cannotRun(ctx, job.ID, cannot.reason)
	}
	return err
}

// Any server can call queueNextRun, so it returns a cannotRunError and leaves
// it to the leader to fail the job.
func (e *Engine) queueNextRun(ctx context.Context, job record.Job) error {
	if _, waits := e.waitsToRetry(job); waits {
		return nil
	}
	cfg := e.currentConfig()
	var err error
	if job.Eval {
		// An eval job runs every time with the candidate factory it was made for.
		if cfg, err = e.configByHash(ctx, job.FactorySnapshot); err != nil {
			if reason := candidateLost(err); reason != "" {
				return &cannotRunError{reason}
			}
			return err
		}
	}
	pipeline, ok := cfg.factory.Pipeline(job.Agent)
	if !ok {
		return &cannotRunError{missingPipelineMessage(job.Agent)}
	}
	var snapshot record.Snapshot
	if cfg.hash != "" && e.Snapshots != nil {
		snapshot = e.Snapshots.ForRun(cfg.hash, cfg.body)
	}
	_, err = e.Store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, snapshot, e.queueTimeout(pipeline))
	if errors.Is(err, jobs.ErrNotWorking) || errors.Is(err, jobs.ErrNoRunDue) {
		return nil
	}
	return err
}

func missingPipelineMessage(pipeline string) string {
	return fmt.Sprintf("Pipeline %q is not in the factory.", pipeline)
}

// A job's labels only add to its pipeline's, so whoever starts a job cannot
// move it to runners the pipeline does not name.
func EffectiveRunsOn(pipeline factory.Pipeline, jobRunsOn []string) []string {
	labels := slices.Concat(pipeline.RunsOn, jobRunsOn)
	slices.Sort(labels)
	return slices.Compact(labels)
}

// Complete and Heartbeat take the word of whoever calls them, so the caller
// checks that the run belongs to its runner.
func (e *Engine) Complete(ctx context.Context, runID string, completion runnerv1.Completion) error {
	runStatus := runs.State(completion.State)
	if !runStatus.Reportable() {
		return fmt.Errorf("%w: unknown state %q", ErrInvalidCompletion, completion.State)
	}
	if len(completion.Patch) > runnerv1.MaxPatchBytes {
		return fmt.Errorf("%w: the patch is larger than %d bytes", ErrInvalidCompletion, runnerv1.MaxPatchBytes)
	}
	if completion.Checkpoint != nil && completion.Checkpoint.SizeBytes() > runnerv1.MaxPatchBytes {
		return fmt.Errorf("%w: the checkpoint is larger than %d bytes", ErrInvalidCompletion, runnerv1.MaxPatchBytes)
	}
	if len(completion.GateDetails) > runnerv1.MaxControlFileBytes {
		return fmt.Errorf("%w: gate details is larger than %d bytes", ErrInvalidCompletion, runnerv1.MaxControlFileBytes)
	}
	if completion.Change != nil {
		if err := completion.Change.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidCompletion, err)
		}
	}
	if completion.Route != nil {
		if err := completion.Route.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidCompletion, err)
		}
	}
	if err := runnerv1.ValidateReviews(completion.Reviews); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidCompletion, err)
	}
	if completion.CheckCause != nil {
		if err := completion.CheckCause.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidCompletion, err)
		}
	}
	if completion.Holdout != nil {
		if err := completion.Holdout.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidCompletion, err)
		}
	}
	if completion.PushHeld != nil {
		if err := completion.PushHeld.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidCompletion, err)
		}
	}
	if completion.UsageLimit != nil {
		if err := completion.UsageLimit.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidCompletion, err)
		}
	}
	if completion.OverBudget != nil {
		if err := completion.OverBudget.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidCompletion, err)
		}
	}
	for _, trig := range completion.Triggers {
		// A trigger step with from that found no jobs reports only its name.
		if strings.TrimSpace(trig.Step) == "" {
			return fmt.Errorf("%w: a trigger's step is required", ErrInvalidCompletion)
		}
	}
	loadedRun, err := e.Store.Run(ctx, runID)
	if err != nil {
		return err
	}
	cfg := e.configForRun(ctx, loadedRun)
	runFac := cfg.factory
	protocolBroken := false
	loadedJob, err := e.Store.Job(ctx, loadedRun.JobID)
	if err != nil {
		return err
	}
	var gateStepName string
	var gate *runnerv1.Gate
	if runStatus == runs.Waiting {
		gateStepName = waitingGateStep(completion)
		gate = lookupGateIn(runFac, loadedJob.Agent, gateStepName)
		if reason := unapprovable(loadedRun, gateStepName, gate, completion.Checkpoint); reason != "" {
			fmt.Fprintf(e.Log, "tsune: job %s run %s does not wait at a gate: %s\n", loadedJob.ID, runID, reason)
			failAt(gateStepName, reason, &completion)
			runStatus, protocolBroken = runs.Failed, true
		}
	}
	// Linked jobs start only from a run that went on past its trigger steps,
	// and only while the job still waits for it.
	var stepTriggers []record.Trigger
	var refused *refusedTrigger
	if len(completion.Triggers) > 0 && (runStatus == runs.Succeeded || runStatus == runs.Waiting) && loadedRun.Status == runs.Running && !loadedRun.CancelRequested && loadedJob.State == jobs.Working {
		stepTriggers, refused, err = e.resolveTriggers(ctx, runFac, loadedJob, loadedRun, runStatus, gateStepName, completion.Triggers)
		if err != nil {
			return err
		}
		if refused != nil {
			fmt.Fprintf(e.Log, "tsune: job %s run %s starts no linked jobs: step %s: %s\n", loadedJob.ID, runID, refused.step, refused.reason)
			failAt(refused.step, refused.reason, &completion)
			runStatus = runs.Failed
		}
	}
	reason := completion.Error
	report := completion.Report
	if report != nil {
		if err := report.Validate(); err != nil {
			reason, report = err.Error(), nil
		}
	}
	var pr *forge.PR
	if runStatus != runs.Waiting {
		pr, err = e.findPR(ctx, runID)
		if err != nil {
			return err
		}
	}
	var remainingTimeoutMillis *int64
	if loadedRun.Head != "" {
		// A merge gate run starts over at its head, so nothing resumes from it.
		completion.Checkpoint = nil
	}
	if loadedRun.Head == "" || !loadedJob.Eval {
		// Only an eval job's merge gate run runs held-out tests: any other
		// run's holdout.json came from a step the eval tries.
		completion.Holdout = nil
	}
	if runStatus == runs.Waiting {
		remainingTimeoutMillis = e.remainingBudgetMillisFor(cfg, loadedRun, loadedJob)
	}
	var reviews *jobs.Reviews
	if pr != nil && pr.Merged {
		mergedAt := pr.ChangedAt
		if mergedAt.IsZero() {
			mergedAt = e.now()
		}
		if reviews, err = e.readReviews(ctx, runID, pr.Number, mergedAt); err != nil {
			return err
		}
	}
	runReport := report
	if runStatus == runs.Succeeded {
		runReport = reached(report, pr)
	}
	failedStep := completion.FailedStep
	if runStatus == runs.Failed || runStatus == runs.TimedOut {
		if failedStep == "" && completion.Checkpoint != nil {
			failedStep = completion.Checkpoint.FailedStep
		}
		if failedStep == "" {
			for _, stage := range completion.Stages {
				if state := runs.State(stage.State); state == runs.Failed || state == runs.TimedOut {
					failedStep = stage.Name
					break
				}
			}
		}
	}
	var onMergeTriggers []record.Trigger
	if pr != nil && pr.Merged && runStatus == runs.Succeeded && loadedRun.Status == runs.Running && !loadedRun.CancelRequested && loadedJob.State == jobs.Working {
		onMergeTriggers = e.resolveOnMerge(ctx, runFac, loadedJob, pr.MergeSHA)
	}
	if pr != nil && !pr.Merged && !pr.Closed && runStatus == runs.Succeeded && loadedRun.Status == runs.Running && !loadedRun.CancelRequested && loadedJob.State == jobs.Working {
		// A later run with the pull request still open asks for these again,
		// and their source keys start each once.
		stepTriggers = append(stepTriggers, e.laterTriggers(ctx, runFac, loadedJob, nil)...)
	}
	ending := jobs.Ending{Report: report, Reason: reason, PatchSaved: len(completion.Patch) > 0, Reviews: reviews, Retry: e.retryPolicies(runFac, loadedJob.Agent)}
	if refused != nil || protocolBroken {
		// The next run would be refused for the same reason.
		ending.Retry[jobs.RunFailed] = jobs.RetryPolicy{}
	}
	if runStatus == runs.Failed && completion.PushHeld != nil {
		ending.PushHeld = &jobs.PushHeld{Step: failedStep, Findings: completion.PushHeld.Findings}
	}
	if runStatus == runs.Failed && completion.UsageLimit != nil {
		ending.UsageLimit = limitOf(*completion.UsageLimit)
		ending.FailedStep, ending.Checkpoint = failedStep, completion.Checkpoint != nil
		ending.TimeoutLeft = e.remainingBudgetMillisFor(cfg, loadedRun, loadedJob)
	}
	ending.Spent = runs.Spend(contract.SpendOf(completion.Tokens, completion.Cost))
	pipeline, _ := runFac.Pipeline(loadedJob.Agent)
	if ending.OverBudget, err = runOverBudget(completion, jobBudget(loadedJob, pipeline), loadedJob.Spent); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidCompletion, err)
	}
	if runStatus == runs.Waiting {
		ending.Gate = &jobs.Pause{Step: gateStepName, Message: gate.Message, Details: completion.GateDetails, Timeout: time.Duration(gate.TimeoutMillis) * time.Millisecond}
		ending.TimeoutLeft = remainingTimeoutMillis
	}
	if pr != nil {
		ending.PR = &jobs.PR{Number: pr.Number, Closed: pr.Closed, Merged: pr.Merged, OpenedAt: pr.OpenedAt, ChangedAt: pr.ChangedAt}
		if loadedJob.IssueNumber != 0 {
			ending.PRLink = e.forges().PRURL(loadedJob.Repo, pr.Number)
		}
	}
	if completion.CheckCause != nil && runStatus == runs.Succeeded && loadedRun.Head == "" && pr != nil && !pr.Closed && !pr.Merged {
		// The run ended on its agent's cause and pushed nothing, so the head
		// the merge gate judged is still the head.
		ending.Diagnosis = diagnose(loadedJob, *completion.CheckCause, e.forges().PRURL(loadedJob.Repo, pr.Number))
	}
	if runStatus == runs.Succeeded && loadedRun.Head == "" && pr != nil && !pr.Closed && !pr.Merged && ending.Diagnosis == nil {
		if ending.MergeGateHead, err = e.mergeGateHead(ctx, runFac, loadedJob, pr.Number); err != nil {
			return err
		}
	}
	// Only a merge gate run hands its pull request over: a run that started
	// fresh at the head it judged.
	if completion.Ship != nil && loadedRun.Head != "" {
		if handed := handedOverShip(runFac, loadedJob.Agent, completion.Ship, loadedRun.Head); handed != nil {
			watch, err := e.startWatch(ctx, loadedJob, *handed)
			if err != nil {
				return err
			}
			ending.Handover = &jobs.Handover{Watch: watch, MergeGate: mergeGateOf(*handed)}
		}
	}
	ending.StepTriggers, ending.MergeTriggers = len(stepTriggers) > 0, len(onMergeTriggers) > 0
	_, moved, err := e.Store.CompleteRun(ctx, record.Completion{RunID: runID, Status: runStatus, Report: runReport, Tokens: completion.Tokens, Cost: completion.Cost, Stages: completion.Stages, Patch: completion.Patch, FailedStep: failedStep, Checkpoint: completion.Checkpoint, Change: completion.Change, Route: completion.Route, Reviews: completion.Reviews, Holdout: completion.Holdout}, ending, stepTriggers, onMergeTriggers)
	if moved {
		e.changed(loadedJob.ID)
	}
	if err == nil && completion.Warm != "" {
		e.logWarm(runID, completion.Warm)
	}
	return err
}

func pipelineStepIndex(steps []runnerv1.Step, name string) int {
	for i, step := range steps {
		if step.Name == name {
			return i
		}
	}
	return -1
}

// resolveTriggers ignores a report that does not match the pipeline, as a
// runner's mistake.
func (e *Engine) resolveTriggers(ctx context.Context, fac *factory.Factory, parent record.Job, run record.Run, runStatus runs.State, gateStepName string, triggers []runnerv1.TriggerRequest) ([]record.Trigger, *refusedTrigger, error) {
	if len(triggers) == 0 {
		return nil, nil, nil
	}
	if fac == nil {
		fmt.Fprintf(e.Log, "tsune: ignoring triggers for job %s run %s: factory is not configured\n", parent.ID, run.ID)
		return nil, nil, nil
	}
	pipeline, ok := fac.Pipeline(parent.Agent)
	if !ok {
		fmt.Fprintf(e.Log, "tsune: ignoring triggers for job %s run %s: parent pipeline %q not found\n", parent.ID, run.ID, parent.Agent)
		return nil, nil, nil
	}
	// A run may report only the trigger steps it carries out.
	part, ok := runPart(pipeline, run)
	if !ok {
		fmt.Fprintf(e.Log, "tsune: ignoring triggers for job %s run %s: pipeline %q has no merge gate run\n", parent.ID, run.ID, parent.Agent)
		return nil, nil, nil
	}
	minStepIdx := 0
	if run.ResumeFromStep != "" {
		minStepIdx = pipelineStepIndex(part.Steps, run.ResumeFromStep)
		if minStepIdx < 0 {
			fmt.Fprintf(e.Log, "tsune: ignoring triggers for job %s run %s: resume step %q not in pipeline %q\n", parent.ID, run.ID, run.ResumeFromStep, parent.Agent)
			return nil, nil, nil
		}
	}
	maxStepIdx := len(part.Steps)
	for i := minStepIdx; i < len(part.Steps); i++ {
		if part.Steps[i].Gate != nil {
			maxStepIdx = i
			break
		}
	}
	if runStatus == runs.Waiting {
		gateIdx := pipelineStepIndex(part.Steps, gateStepName)
		if gateStepName == "" || gateIdx < minStepIdx || gateIdx >= len(part.Steps) || part.Steps[gateIdx].Gate == nil {
			fmt.Fprintf(e.Log, "tsune: ignoring triggers for job %s run %s: waiting gate step %q not declared in pipeline %q\n", parent.ID, run.ID, gateStepName, parent.Agent)
			return nil, nil, nil
		}
		if gateIdx != maxStepIdx {
			fmt.Fprintf(e.Log, "tsune: ignoring triggers for job %s run %s: waiting gate step %q skipped earlier gate %q in pipeline %q\n", parent.ID, run.ID, gateStepName, part.Steps[maxStepIdx].Name, parent.Agent)
			return nil, nil, nil
		}
	}
	allowed := make(map[string]*runnerv1.Trigger)
	for _, step := range part.Steps[minStepIdx:maxStepIdx] {
		if step.Trigger != nil {
			allowed[step.Name] = step.Trigger
		}
	}

	var promptLoaded bool
	prompt := parent.Title
	parentURL := e.JobURL(parent.ID)
	seen := make(map[string]struct{}, len(triggers))
	var pending []record.Trigger
	for _, trig := range triggers {
		if _, dup := seen[trig.Step]; dup {
			continue
		}
		seen[trig.Step] = struct{}{}
		declared, ok := allowed[trig.Step]
		if !ok {
			fmt.Fprintf(e.Log, "tsune: ignoring unauthorized trigger step %q for job %s run %s (pipeline %q)\n", trig.Step, parent.ID, run.ID, parent.Agent)
			continue
		}
		if declared.From != "" {
			linked, refused, err := e.linkedTriggers(ctx, fac, parent, run, declared, trig)
			if refused != nil || err != nil {
				return nil, refused, err
			}
			pending = append(pending, linked...)
			continue
		}
		if trig.Pipeline != declared.Pipeline || !maps.Equal(trig.Vars, declared.Vars) {
			fmt.Fprintf(e.Log, "tsune: ignoring mismatched trigger step %q for job %s run %s (got pipeline %q, want %q)\n", trig.Step, parent.ID, run.ID, trig.Pipeline, declared.Pipeline)
			continue
		}
		targetPipeline, ok := fac.Pipeline(declared.Pipeline)
		if !ok {
			fmt.Fprintf(e.Log, "tsune: ignoring trigger step %q for job %s run %s: target pipeline %q not found\n", trig.Step, parent.ID, run.ID, declared.Pipeline)
			continue
		}
		if !promptLoaded {
			prompt = e.Store.Request(ctx, parent)
			promptLoaded = true
		}
		childVars := buildChildVars(parent.Vars, targetPipeline, declared.Vars)
		pending = append(pending, record.Trigger{
			SourceKey:   "trigger:" + run.ID + ":" + trig.Step,
			ParentJobID: parent.ID,
			Pipeline:    declared.Pipeline,
			Repo:        parent.Repo,
			Prompt:      prompt,
			Vars:        childVars,
			SourceURL:   parentURL,
			CreatedBy:   record.OriginTrigger,
			ActsFor:     parent.ActsFor,
		})
	}
	return pending, nil, nil
}

// JobURL links to a job in the web app. It is empty with no public URL.
func (e *Engine) JobURL(jobID string) string {
	if base := strings.TrimRight(strings.TrimSpace(e.PublicURL), "/"); base != "" {
		return base + "/#/jobs/" + url.PathEscape(jobID)
	}
	return ""
}

func buildChildVars(parentVars map[string]string, targetPipeline factory.Pipeline, overrideVars map[string]string) map[string]string {
	childVars := make(map[string]string)
	for name, value := range parentVars {
		if _, hasInput := targetPipeline.Inputs[name]; hasInput {
			childVars[name] = value
		}
	}
	maps.Copy(childVars, overrideVars)
	if len(childVars) == 0 {
		return nil
	}
	return childVars
}

func lookupGateIn(fac *factory.Factory, pipelineName, stepName string) *runnerv1.Gate {
	if stepName == "" || fac == nil {
		return nil
	}
	pipeline, ok := fac.Pipeline(pipelineName)
	if !ok {
		return nil
	}
	for _, step := range pipeline.Steps {
		if step.Name == stepName && step.Gate != nil {
			copied := *step.Gate
			return &copied
		}
	}
	return nil
}

func (e *Engine) remainingBudgetMillisFor(cfg *runConfig, run record.Run, job record.Job) *int64 {
	if run.StartedAt == nil {
		return nil
	}
	var budget int64
	if job.RemainingTimeoutMillis != nil {
		budget = *job.RemainingTimeoutMillis
	} else {
		timeout := cfg.runTimeout
		if cfg.factory != nil {
			if pipeline, ok := cfg.factory.Pipeline(job.Agent); ok && pipeline.Timeout > 0 {
				timeout = pipeline.Timeout
			}
		}
		budget = timeout.Milliseconds()
		if budget <= 0 {
			return nil
		}
	}
	elapsed := max(e.now().Sub(*run.StartedAt).Milliseconds(), 0)
	remaining := max(budget-elapsed, 0)
	return &remaining
}

func (e *Engine) cannotRun(ctx context.Context, jobID, reason string) error {
	return e.Store.CannotRun(ctx, jobID, reason)
}

func (e *Engine) refuse(ctx context.Context, runID, reason string) error {
	job, moved, err := e.Store.CompleteRun(ctx, record.Completion{RunID: runID, Status: runs.Failed}, jobs.Ending{Refused: reason}, nil, nil)
	if moved {
		e.changed(job.ID)
	}
	return err
}

func (e *Engine) setShipping(ctx context.Context, listed record.Job, shipped record.Shipped) error {
	_, _, err := e.Store.SetShipping(ctx, listed, shipped)
	return err
}

// A step that opens or merges a pull request reports no change, because only
// the control plane can see what became of it.
func reached(report *runnerv1.Report, pr *forge.PR) *runnerv1.Report {
	if report == nil || report.Outcome != runnerv1.OutcomeNoChange || pr == nil {
		return report
	}
	labelled := *report
	switch {
	case pr.Merged:
		labelled.Outcome = runnerv1.OutcomeMerged
	case !pr.Closed:
		labelled.Outcome = runnerv1.OutcomePRReady
	}
	return &labelled
}

// findPR returns an error to the runner, which retries, so a passing forge
// failure cannot lose a report.
func (e *Engine) findPR(ctx context.Context, runID string) (*forge.PR, error) {
	if e.forges() == nil {
		return nil, nil
	}
	run, err := e.Store.Run(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.Kind != record.KindAgent || run.Status != runs.Running {
		return nil, nil
	}
	job, err := e.Store.Job(ctx, run.JobID)
	if err != nil {
		return nil, err
	}
	pr, err := e.lookUpPR(ctx, job)
	if err != nil || pr == nil {
		return nil, err
	}
	// Every run of a job reuses the same branch, so an older merged or closed
	// pull request can still be found on it.
	if (pr.Closed || pr.Merged) && pr.Number != job.PRNumber && pr.Number <= job.PreviousPRNumber {
		return nil, nil
	}
	return pr, nil
}

func (e *Engine) readReviews(ctx context.Context, runID string, number int, mergedAt time.Time) (*jobs.Reviews, error) {
	if e.forges() == nil {
		return nil, nil
	}
	run, err := e.Store.Run(ctx, runID)
	if err != nil {
		return nil, err
	}
	job, err := e.Store.Job(ctx, run.JobID)
	if err != nil {
		return nil, err
	}
	reviews, err := e.humanReviews(ctx, job.Repo, number, mergedAt)
	if err != nil {
		return nil, err
	}
	return &reviews, nil
}
