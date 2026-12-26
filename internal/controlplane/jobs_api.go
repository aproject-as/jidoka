package controlplane

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/apicall"
	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/insights"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
	"github.com/LeonBerner/tsune/internal/orchestrator"
	"github.com/LeonBerner/tsune/internal/runs"
	"github.com/LeonBerner/tsune/internal/sources"
)

type jobAPI struct {
	jobViews
	actions      engine.PersonActions
	merge        engine.PersonMerge
	intake       *sources.Intake
	orchestrator orchestrator.Orchestrator
	feed         *feed
	auditLog     *apicall.AuditLog
}

func (a jobAPI) CreateJob(ctx context.Context, request *connect.Request[tsunev1.CreateJobRequest]) (*connect.Response[tsunev1.CreateJobResponse], error) {
	msg := request.Msg
	caller, _ := apicall.CallerFrom(ctx)
	if _, reserved := msg.Inputs["repo"]; reserved {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(`%w: inputs must not include "repo"; use repository`, sources.ErrInvalidRequest))
	}
	actsFor, err := a.callers.ActsFor(ctx)
	if err != nil {
		return nil, apicall.Error(err)
	}
	var record record.Job
	var created bool
	switch work := msg.Work.(type) {
	case *tsunev1.CreateJobRequest_IssueNumber:
		record, created, err = a.intake.Assign(ctx, sources.AssignRequest{
			Key:          msg.Key,
			Repo:         msg.Repository,
			BaseBranch:   msg.BaseBranch,
			Pipeline:     msg.Pipeline,
			IssueNumber:  int(work.IssueNumber),
			Title:        msg.Title,
			Inputs:       msg.Inputs,
			AgentOptions: optionsOf(msg.Options),
			RunsOn:       msg.RunsOn,
			ActsFor:      actsFor,
		}, caller.Name)
	case *tsunev1.CreateJobRequest_Prompt:
		vars := make(map[string]string, len(msg.Inputs)+1)
		for name, value := range msg.Inputs {
			vars[name] = value
		}
		vars["repo"] = msg.Repository
		record, created, err = a.intake.Run(ctx, sources.RunRequest{
			Key:          msg.Key,
			Pipeline:     msg.Pipeline,
			BaseBranch:   msg.BaseBranch,
			Vars:         vars,
			Prompt:       work.Prompt,
			Title:        msg.Title,
			AgentOptions: optionsOf(msg.Options),
			RunsOn:       msg.RunsOn,
			Origin:       requestOrigin(request.Header()),
			ActsFor:      actsFor,
		}, caller.Name)
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%w: send either prompt or issue_number", sources.ErrInvalidRequest))
	}
	if err != nil {
		return nil, apicall.Error(err)
	}
	if created {
		a.auditLog.Succeeded(ctx, request, "job.started", record.ID)
	} else if _, err := a.callers.ReadableJob(ctx, record.ID); err != nil {
		// The key is another job's, which may be in another repository.
		return nil, err
	}
	job, err := a.jobFor(ctx, record)
	if err != nil {
		return nil, apicall.Error(err)
	}
	return connect.NewResponse(&tsunev1.CreateJobResponse{Job: job, Created: created}), nil
}

func requestOrigin(header http.Header) string {
	if strings.HasPrefix(header.Get("Authorization"), "Bearer ") {
		return record.OriginAPI
	}
	return record.OriginWeb
}

func (a jobAPI) ListJobs(ctx context.Context, request *connect.Request[tsunev1.ListJobsRequest]) (*connect.Response[tsunev1.ListJobsResponse], error) {
	msg := request.Msg
	filter := record.JobFilter{Repo: msg.Repository, Source: msg.Source}
	for _, state := range msg.States {
		name, ok := jobStates.name(state)
		if !ok {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("states: %s is not a job state", state))
		}
		filter.States = append(filter.States, string(name))
	}
	if msg.Sort == tsunev1.JobSort_JOB_SORT_UPDATED {
		filter.Sort = "updated"
	}
	for field, value := range map[string]int32{"limit": msg.Limit, "done_limit": msg.DoneLimit} {
		if value < 0 || value > record.MaxJobLimit {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s must be from 1 to %d, or 0 for the default", field, record.MaxJobLimit))
		}
	}
	if msg.Offset < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("offset must not be negative"))
	}
	if msg.IdPrefix != "" {
		prefix, err := jobs.ParseIDPrefix(msg.IdPrefix)
		if err != nil {
			return nil, apicall.Invalid("id_prefix: %w", err)
		}
		filter.IDPrefix = prefix
	}
	readable, err := a.callers.ReadableJobRepos(ctx, msg.Repository)
	if err != nil {
		return nil, apicall.Error(err)
	}
	filter.Limit, filter.Offset = int(msg.Limit), int(msg.Offset)
	var page record.JobPage
	switch msg.View {
	case tsunev1.JobListView_JOB_LIST_VIEW_BOARD:
		doneLimit := int(msg.DoneLimit)
		if doneLimit == 0 {
			doneLimit = record.DefaultBoardDoneLimit
		}
		page, err = a.store.ListBoardJobs(ctx, filter, readable, doneLimit)
	case tsunev1.JobListView_JOB_LIST_VIEW_INBOX:
		page, err = a.store.ListInboxJobs(ctx, filter, readable)
	default:
		page, err = a.store.ListJobsPage(ctx, filter, readable)
	}
	if err != nil {
		return nil, apicall.Error(err)
	}
	if filter.IDPrefix != "" && page.Total == 0 && readable.Incomplete() {
		return nil, connect.NewError(connect.CodeUnavailable, fmt.Errorf("found no job that starts with %s, but a forge did not answer about some repositories. Try again in a minute", filter.IDPrefix))
	}
	running, err := a.store.RunningJobIDs(ctx)
	if err != nil {
		return nil, apicall.Error(err)
	}
	loaded := a.current.Settings().Factory
	response := &tsunev1.ListJobsResponse{
		Total:   int32(page.Total),
		Limit:   int32(page.Limit),
		Offset:  int32(page.Offset),
		HasMore: page.HasMore,
		Counts: &tsunev1.JobCounts{
			Queued:      int32(page.Counts.Queued),
			Running:     int32(page.Counts.Running),
			Waiting:     int32(page.Counts.Waiting),
			Done:        int32(page.Counts.Done),
			Failed:      int32(page.Counts.Failed),
			NeedsPerson: int32(page.Counts.NeedsPerson),
			Cancelled:   int32(page.Counts.Cancelled),
		},
		Sources: page.Sources,
	}
	if page.DoneTotal != nil {
		response.DoneTotal = new(int32(*page.DoneTotal))
	}
	if page.DoneLimit != nil {
		response.DoneLimit = new(int32(*page.DoneLimit))
	}
	members, err := a.mergers(ctx, page.Jobs...)
	if err != nil {
		return nil, apicall.Error(err)
	}
	for _, record := range page.Jobs {
		response.Jobs = append(response.Jobs, a.jobMessage(record, jobStateOf(record.State, running[record.ID]), effectiveRunsOnFrom(loaded, record), members))
	}
	return connect.NewResponse(response), nil
}

func (a jobAPI) GetJob(ctx context.Context, request *connect.Request[tsunev1.GetJobRequest]) (*connect.Response[tsunev1.GetJobResponse], error) {
	id := request.Msg.GetJobId()
	record, err := a.callers.ReadableJob(ctx, id)
	if err != nil {
		return nil, err
	}
	entries, err := a.store.Entries(ctx, id)
	if err != nil {
		return nil, apicall.Error(err)
	}
	history, err := a.store.RunsOf(ctx, id)
	if err != nil {
		return nil, apicall.Error(err)
	}
	figures, err := a.insights.JobFigures(ctx, id)
	if err != nil {
		return nil, apicall.Error(err)
	}
	children, err := a.childJobs(ctx, id)
	if err != nil {
		return nil, apicall.Error(err)
	}
	deliveries, err := a.store.Deliveries(ctx, id)
	if err != nil {
		return nil, apicall.Error(err)
	}
	if deliveries, err = engine.HideTriggerErrors(ctx, deliveries, a.callers.Readable); err != nil {
		return nil, apicall.Error(err)
	}
	members, err := a.mergers(ctx, record)
	if err != nil {
		return nil, apicall.Error(err)
	}
	compared, err := a.comparedJobs(ctx, record)
	if err != nil {
		return nil, apicall.Error(err)
	}
	startCommit, err := a.intake.StartCommit(ctx, record)
	if err != nil {
		return nil, apicall.Error(err)
	}
	loaded := a.engine.FactoryForJob(ctx, record, history)
	decisions, err := a.store.GateDecisions(ctx, record.ID)
	if err != nil {
		return nil, apicall.Error(err)
	}
	steps, err := a.stepsOf(ctx, loaded, record, history, decisions[record.ID])
	if err != nil {
		return nil, apicall.Error(err)
	}
	response := &tsunev1.GetJobResponse{
		Job:         a.jobMessage(record, jobStateOf(record.State, anyRunning(history)), effectiveRunsOnFrom(loaded, record), members),
		Figures:     figuresMessage(figures),
		Steps:       pipelineSteps(pipelineStepsFrom(loaded, record.Agent, record.AgentOptions)),
		Children:    children,
		Hold:        engine.HoldOf(record, entries),
		Compared:    compared,
		StartCommit: startCommit,
		Progress:    stepProgress(steps),
	}
	if gate := response.Job.Gate; gate != nil {
		gate.SendBackTo = a.actions.SendBackStep(record)
		shown, err := a.actions.GateTriggers(ctx, record)
		if err != nil {
			return nil, apicall.Error(err)
		}
		gate.Triggers = gateTriggers(shown)
	}
	for _, entry := range entries {
		response.History = append(response.History, &tsunev1.HistoryEntry{
			Id:            entry.ID,
			Kind:          historyKinds.value(entry.Kind, tsunev1.HistoryKind_HISTORY_KIND_UNSPECIFIED),
			Author:        entry.Author,
			Body:          entry.Body,
			CreatedAt:     timestamp(entry.CreatedAt),
			ConsumedByRun: entry.ConsumedByRun,
		})
	}
	for _, run := range history {
		response.Runs = append(response.Runs, runMessage(run))
	}
	for _, delivery := range deliveries {
		if message := deliveryMessage(delivery); message != nil {
			response.Deliveries = append(response.Deliveries, message)
		}
	}
	if response.Job.State == tsunev1.JobState_JOB_STATE_QUEUED {
		wait, err := a.engine.Wait(ctx, record)
		if err != nil {
			return nil, apicall.Error(err)
		}
		response.Wait = queueWait(wait)
	}
	return connect.NewResponse(response), nil
}

func queueWait(wait engine.Wait) *tsunev1.QueueWait {
	message := &tsunev1.QueueWait{FailsAt: timestampPointer(wait.FailsAt)}
	for _, reason := range wait.Reasons {
		sent := &tsunev1.WaitReason{}
		switch reason := reason.(type) {
		case engine.NoRunnerOnline:
			sent.Reason = &tsunev1.WaitReason_NoRunnerOnline{NoRunnerOnline: &tsunev1.NoRunnerOnline{}}
		case engine.RunnerLacks:
			sent.Reason = &tsunev1.WaitReason_RunnerLacks{RunnerLacks: &tsunev1.RunnerLacks{Harnesses: reason.Harnesses, Labels: reason.Labels, Isolation: neededIsolation(reason.Isolation)}}
		case engine.ProjectCap:
			sent.Reason = &tsunev1.WaitReason_ProjectCap{ProjectCap: &tsunev1.ProjectCap{Repository: reason.Repo, Cap: int32(reason.Cap), Held: int32(reason.Held)}}
		case engine.RunnersBusy:
			sent.Reason = &tsunev1.WaitReason_RunnersBusy{RunnersBusy: &tsunev1.RunnersBusy{Runners: reason.Runners}}
		case engine.RetryBackoff:
			sent.Reason = &tsunev1.WaitReason_RetryBackoff{RetryBackoff: &tsunev1.RetryBackoff{RetryAt: timestamp(reason.At)}}
		case engine.UsageLimit:
			sent.Reason = &tsunev1.WaitReason_UsageLimit{UsageLimit: &tsunev1.UsageLimit{Harness: reason.Harness, RetryAt: timestamp(reason.At)}}
		case engine.CandidateUnread:
			sent.Reason = &tsunev1.WaitReason_CandidateUnread{CandidateUnread: &tsunev1.CandidateUnread{}}
		}
		message.Reasons = append(message.Reasons, sent)
	}
	return message
}

func (a jobAPI) finishJobAction(ctx context.Context, request connect.AnyRequest, action, id string, record record.Job, err error) (*tsunev1.Job, error) {
	if err != nil {
		return nil, apicall.LookupError("job", id, err)
	}
	a.auditLog.Succeeded(ctx, request, action, record.ID)
	job, err := a.jobFor(ctx, record)
	if err != nil {
		return nil, apicall.Error(err)
	}
	return job, nil
}

func (a jobAPI) jobAction(ctx context.Context, request connect.AnyRequest, action, id string, act func(by string, actsFor jobs.ActsFor) (record.Job, error)) (*tsunev1.Job, error) {
	caller, _ := apicall.CallerFrom(ctx)
	actsFor, err := a.callers.ActsFor(ctx)
	if err != nil {
		return nil, apicall.Error(err)
	}
	record, err := act(caller.Name, actsFor)
	return a.finishJobAction(ctx, request, action, id, record, err)
}

func (a jobAPI) CancelJob(ctx context.Context, request *connect.Request[tsunev1.CancelJobRequest]) (*connect.Response[tsunev1.CancelJobResponse], error) {
	id := request.Msg.GetJobId()
	caller, _ := apicall.CallerFrom(ctx)
	if _, err := a.callers.ReadableJob(ctx, id); err != nil {
		return nil, err
	}
	record, err := a.orchestrator.Cancel(ctx, id, caller.Name)
	job, err := a.finishJobAction(ctx, request, "job.cancelled", id, record, err)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&tsunev1.CancelJobResponse{Job: job}), nil
}

func (a jobAPI) RerunJob(ctx context.Context, request *connect.Request[tsunev1.RerunJobRequest]) (*connect.Response[tsunev1.RerunJobResponse], error) {
	msg, fromStep := request.Msg, strings.TrimSpace(request.Msg.GetFromStep())
	budget, err := budgetFromAPI("budget", msg.GetBudget())
	if err != nil {
		return nil, err
	}
	var rerun string
	job, err := a.jobAction(ctx, request, "job.rerun", msg.GetJobId(), func(by string, actsFor jobs.ActsFor) (record.Job, error) {
		record, err := a.actions.Rerun(ctx, msg.GetJobId(), by, actsFor, record.Again{FromStep: fromStep, AllowHeldPush: msg.GetAllowHeldPush(), Budget: budget})
		rerun = record.ID
		return record, err
	})
	if rerun != "" && msg.GetAllowHeldPush() {
		a.auditLog.Succeeded(ctx, request, "job.push_allowed", rerun, slog.String("step", fromStep))
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&tsunev1.RerunJobResponse{Job: job}), nil
}

func (a jobAPI) ReplyJob(ctx context.Context, request *connect.Request[tsunev1.ReplyJobRequest]) (*connect.Response[tsunev1.ReplyJobResponse], error) {
	job, err := a.jobAction(ctx, request, "job.replied", request.Msg.GetJobId(), func(by string, actsFor jobs.ActsFor) (record.Job, error) {
		return a.actions.Reply(ctx, request.Msg.GetJobId(), by, actsFor, request.Msg.GetMessage())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&tsunev1.ReplyJobResponse{Job: job}), nil
}

func (a jobAPI) ApproveGate(ctx context.Context, request *connect.Request[tsunev1.ApproveGateRequest]) (*connect.Response[tsunev1.ApproveGateResponse], error) {
	job, err := a.jobAction(ctx, request, "gate.approved", request.Msg.GetJobId(), func(by string, actsFor jobs.ActsFor) (record.Job, error) {
		return a.actions.Approve(ctx, request.Msg.GetJobId(), by, actsFor, engine.GateAnswer{Reason: request.Msg.GetReason(), Run: request.Msg.GetRunId()})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&tsunev1.ApproveGateResponse{Job: job}), nil
}

func (a jobAPI) DenyGate(ctx context.Context, request *connect.Request[tsunev1.DenyGateRequest]) (*connect.Response[tsunev1.DenyGateResponse], error) {
	job, err := a.jobAction(ctx, request, "gate.denied", request.Msg.GetJobId(), func(by string, actsFor jobs.ActsFor) (record.Job, error) {
		return a.actions.Deny(ctx, request.Msg.GetJobId(), by, actsFor, engine.GateAnswer{Reason: request.Msg.GetReason(), Run: request.Msg.GetRunId()})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&tsunev1.DenyGateResponse{Job: job}), nil
}

func (a jobAPI) DeleteJob(ctx context.Context, request *connect.Request[tsunev1.DeleteJobRequest]) (*connect.Response[tsunev1.DeleteJobResponse], error) {
	id := request.Msg.GetJobId()
	if err := a.store.DeleteJob(ctx, id); err != nil {
		return nil, apicall.LookupError("job", id, err)
	}
	a.auditLog.Succeeded(ctx, request, "job.deleted", id)
	return connect.NewResponse(&tsunev1.DeleteJobResponse{}), nil
}

func (v jobViews) jobFor(ctx context.Context, record record.Job) (*tsunev1.Job, error) {
	history, err := v.store.RunsOf(ctx, record.ID)
	if err != nil {
		return nil, err
	}
	members, err := v.mergers(ctx, record)
	if err != nil {
		return nil, err
	}
	return v.jobMessage(record, jobStateOf(record.State, anyRunning(history)), effectiveRunsOnFrom(v.engine.FactoryForJob(ctx, record, history), record), members), nil
}

func anyRunning(history []record.Run) bool {
	for _, run := range history {
		if run.Status == runs.Running {
			return true
		}
	}
	return false
}

func (v jobViews) jobMessage(record record.Job, state tsunev1.JobState, runsOn []string, members map[string]string) *tsunev1.Job {
	waitsForChecks := engine.WaitsForChecks(record)
	job := &tsunev1.Job{
		Id:         record.ID,
		Title:      record.Title,
		State:      state,
		Repository: record.Repo,
		BaseBranch: record.BaseBranch,
		Pipeline:   record.Agent,
		Options:    optionsToAPI(record.AgentOptions),
		Inputs:     record.Vars,
		RunsOn:     runsOn,
		Source:     record.Origin,
		SourceUrl:  record.SourceURL,
		CreatedBy:  record.CreatedBy,
		CreatedAt:  timestamp(record.CreatedAt),
		UpdatedAt:  timestamp(record.UpdatedAt),
		ParentId:   record.ParentJobID,
		ForkedFrom: record.ForkOf,
		ServerId:   v.serverID,
		Group:      jobGroups.value(jobs.GroupOf(record.State, waitsForChecks), tsunev1.JobGroup_JOB_GROUP_UNSPECIFIED),
	}
	job.WaitingSince = timestampPointer(record.WaitsSince(waitsForChecks))
	if gate := record.Gate; gate != nil {
		job.Gate = &tsunev1.Gate{
			RunId:        gate.Run,
			Step:         gate.Step,
			Message:      gate.Message,
			Details:      gate.Details,
			WaitingSince: timestampPointer(gate.WaitingSince),
			TimeoutAt:    timestampPointer(gate.TimeoutAt),
			DecidedBy:    gate.DecidedBy,
			DecidedAt:    timestampPointer(gate.DecidedAt),
			Decision:     gateDecisions.value(gate.Decision, tsunev1.GateDecision_GATE_DECISION_UNSPECIFIED),
			Reason:       gate.Reason,
		}
	}
	job.PullRequest = v.pullRequestMessage(record, members)
	if record.MergeGateDecision != "" || record.MergeGateRisk != "" || record.MergeGateReason != "" {
		job.MergeGate = &tsunev1.MergeGate{
			Decision: mergeDecisions.value(strings.ToLower(strings.TrimSpace(record.MergeGateDecision)), tsunev1.MergeDecision_MERGE_DECISION_UNSPECIFIED),
			Risk:     mergeRisks.value(strings.ToLower(strings.TrimSpace(record.MergeGateRisk)), tsunev1.MergeRisk_MERGE_RISK_UNSPECIFIED),
			Reason:   record.MergeGateReason,
		}
	}
	if held := record.PushHeld; held != nil {
		job.HeldPush = &tsunev1.HeldPush{Step: held.Step, Findings: held.Findings}
	}
	if over := record.OverBudget; over != nil {
		job.OverBudget = &tsunev1.OverBudget{Scope: over.Scope, Unit: over.Unit, Limit: over.Limit, Spent: over.Spent, Step: over.Step}
	}
	job.Budget = budgetToAPI(record.Budget)
	return job
}

func mergedBy(job jobs.Job, members map[string]string) string {
	switch job.MergedBy {
	case jobs.MergedByTsune:
		return "tsune"
	case jobs.MergedByPerson:
		return members[job.MergedByUser]
	}
	return ""
}

func (v jobViews) mergers(ctx context.Context, records ...record.Job) (map[string]string, error) {
	if !slices.ContainsFunc(records, func(record record.Job) bool { return record.MergedByUser != "" }) {
		return nil, nil
	}
	users, err := v.identity.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	return memberNames(users), nil
}

func memberNames(users []identity.User) map[string]string {
	names := make(map[string]string, len(users))
	for _, user := range users {
		name := user.GitHubLogin()
		if name == "" {
			name = user.Email
		}
		names[user.ID] = name
	}
	return names
}

func runMessage(run record.Run) *tsunev1.Run {
	message := &tsunev1.Run{
		Id:              run.ID,
		State:           runStates.value(run.Status, tsunev1.RunState_RUN_STATE_UNSPECIFIED),
		Harness:         run.Harness,
		Runner:          run.Runner,
		Tokens:          run.Tokens,
		CostUsd:         run.Cost,
		HasPatch:        run.Patch,
		HasCheckpoint:   run.Checkpoint,
		FailedStep:      run.FailedStep,
		ResumeFromStep:  run.ResumeFromStep,
		CancelRequested: run.CancelRequested,
		StartedAt:       timestampPointer(run.StartedAt),
		EndedAt:         timestampPointer(run.EndedAt),
		HeadSha:         run.Head,
		HomeRepository:  run.Home.Repo,
		HomeSha:         run.Home.SHA,
	}
	if report := run.Report; report != nil {
		message.Report = &tsunev1.RunReport{Outcome: report.Outcome, Summary: report.Summary, FailedStep: report.FailedStep}
	}
	message.Route = routeMessage(run.Route)
	for _, stage := range run.Stages {
		message.Steps = append(message.Steps, &tsunev1.StepResult{
			Name:          stage.Name,
			Kind:          stepKinds.value(stage.Kind, tsunev1.StepKind_STEP_KIND_UNSPECIFIED),
			State:         stepState(stage.State),
			Resumed:       stage.Outcome == runnerv1.StageOutcomeResumed,
			Tokens:        stage.Tokens,
			CostUsd:       stage.Cost,
			CostUnknown:   stage.CostUnknown,
			Duration:      millis(stage.DurationMillis),
			Error:         stage.Error,
			Agents:        agentRefs(stage.Agents),
			ContextTokens: jobstore.ContextTokens(stage.Agents),
			Repeats:       toolRepeats(stage.Agents),
		})
	}
	return message
}

func stepProgress(steps []engine.StepState) []*tsunev1.StepProgress {
	var progress []*tsunev1.StepProgress
	for _, step := range steps {
		progress = append(progress, &tsunev1.StepProgress{Name: step.Name, State: stepState(step.State), StartedAt: timestamp(step.StartedAt), Duration: millis(step.DurationMillis), Error: step.Error, RunId: step.RunID})
	}
	return progress
}

func routeMessage(route *runnerv1.Route) *tsunev1.RunRoute {
	if route == nil {
		return nil
	}
	message := &tsunev1.RunRoute{Playbook: route.Playbook, PlaybookTitle: route.PlaybookTitle, Reason: route.Reason, Checks: route.Checks, Invalid: route.Invalid}
	for _, principle := range route.Principles {
		message.Principles = append(message.Principles, &tsunev1.RoutePrinciple{Name: principle.Name, Title: principle.Title})
	}
	return message
}

// The runner's report is untrusted.
func toolRepeats(agents []runnerv1.Agent) []*tsunev1.ToolRepeat {
	var repeats []*tsunev1.ToolRepeat
	for _, agent := range agents {
		for _, repeat := range agent.Repeats[:min(len(agent.Repeats), runnerv1.MaxToolRepeats)] {
			repeats = append(repeats, &tsunev1.ToolRepeat{Tool: repeat.Name, Count: int32(min(max(repeat.Count, 0), math.MaxInt32)), Failed: repeat.Failed})
		}
	}
	return repeats
}

func millis(milliseconds int64) *durationpb.Duration {
	if milliseconds <= 0 {
		return nil
	}
	return durationpb.New(time.Duration(milliseconds) * time.Millisecond)
}

func figuresMessage(figures insights.Figures) *tsunev1.JobFigures {
	message := &tsunev1.JobFigures{
		FeedbackRounds: int32(figures.FeedbackRounds),
		Tokens:         figures.Tokens,
		CostUsd:        figures.Cost,
		Elapsed:        durationpb.New(figures.Elapsed),
		Merged:         figures.Merged,
	}
	if figures.HumanCommits != nil {
		message.HumanCommits = new(int32(*figures.HumanCommits))
	}
	return message
}

func pipelineSteps(steps []stepView) []*tsunev1.PipelineStep {
	message := make([]*tsunev1.PipelineStep, 0, len(steps))
	for _, step := range steps {
		message = append(message, &tsunev1.PipelineStep{Name: step.Name, Agents: agentRefs(step.Agents)})
	}
	return message
}

func deliveryMessage(d record.Delivery) *tsunev1.Delivery {
	givenUp := d.DeliveredAt != nil && d.LastError != ""
	if d.DeliveredAt != nil && !givenUp {
		return nil
	}
	message := &tsunev1.Delivery{
		Kind:      d.Kind,
		Attempts:  int32(d.Attempts),
		LastError: d.LastError,
		CreatedAt: timestamp(d.CreatedAt),
		GivenUp:   givenUp,
	}
	if !givenUp {
		message.NextAttemptAt = timestamp(d.NextAttemptAt)
	}
	return message
}
