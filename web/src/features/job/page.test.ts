import { expect, onTestFinished, test, vi } from "vitest";
import React, { act } from "react";
import type { LucideIcon } from "lucide-react";
import * as jobPage from "./page";
import { JobPage, JobView } from "./page";
import { numberedLines } from "./gate-change";
import { jobAndon, stepAndon } from "@/components/job-states";
import type { JobStateName } from "@/shared/jobs";
import type { StepStateName } from "@/shared/step-log";
import { create } from "@bufbuild/protobuf";
import { connectFailure, mockApi } from "@/testing/api";
import { active, buttonNamed, click, eventually, found, press, query, queryAll, render, selectTab, setValue, signedOut, staticHtml, visit, deferred } from "@/testing/dom";
import * as c from "@/testing/fixtures";
import { DiffSide, FileChangeKind, GetGateChangeResponseSchema, JobState, RunState, StepState, StepKind, GateDecision, HistoryKind, PullRequestState, MergeDecision, MergeRisk, UserRole, job, run, step, historyEntry, figures, child, pipelineStep, getJob, queueWait, runEvents, stepStarted, processOutput, at, utf8, type Friendly, type GetJobResponse, type PullRequestSchema, type RunEvent, type StepResult, type StepResultSchema } from "@/testing/fixtures";

const now = new Date().toISOString();
const baseJob = { id: "j_1", title: "Fix the toasts", repository: "owner/repo", pipeline: "default", createdAt: now, updatedAt: now };

const detail = (jobInit: Parameters<typeof job>[0] = {}, rest: Parameters<typeof getJob>[0] = {}) => getJob({ job: job({ ...baseJob, ...jobInit }), ...rest });
const pipelineOf = (...names: string[]) => names.map(name => pipelineStep({ name }));
const entry = (id: number, kind: HistoryKind, body: string, author = "tsune", createdAt = now) => historyEntry({ id: BigInt(id), kind, author, body, createdAt });
const ok = (state: StepState, name: string, duration?: number, extra: Friendly<typeof StepResultSchema> = {}) => step({ name, state, duration, ...extra });
const pullRequest = (number: number, init: Friendly<typeof PullRequestSchema> = {}) => ({ number, url: `https://github.com/owner/repo/pull/${number}`, state: PullRequestState.OPEN, stateChangedAt: now, ...init });

const staticView = (view: GetJobResponse, role?: UserRole) => staticHtml(React.createElement(JobView, { detail: view, role }));

const jobApi = (events: Record<string, RunEvent[]> = {}) => mockApi().on(RunService.method.listRunEvents, ({ runId }) => runEvents({ events: events[runId] ?? [] }));

const runsShown = () => queryAll("[data-runs] > li").map(item => item.querySelector("[data-run-line]") ? `${query("[data-run-line]", item).textContent} (closed)` : query("h2", item).textContent);
const stepRow = (name: string, scope: ParentNode = query("[data-runs]")) => query(`li[data-step="${name}"] > button`, scope);
const picked = () => query('[data-runs] li[data-step] > button[aria-current="true"]').closest("li")?.dataset.step;
const panel = () => query("[data-step-panel]");

test("a failed job says why first, before its runs, and a result's links can be clicked", async () => {
  const failed = staticView(detail({ state: JobState.FAILED }, {
    history: [entry(1, HistoryKind.REQUEST, "Fix it", "alice"), entry(2, HistoryKind.MESSAGE, "Tsune could not get a GitHub token from the GitHub App: not installed.")],
    runs: [run({ id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now })],
  }));
  const reason = /<section data-job-failure[^>]*>(.*?)<\/section>/.exec(failed);
  expect(reason, failed).toBeTruthy();
  expect(reason?.[1]).toMatch(/could not get a GitHub token from the GitHub App: not installed\.</);
  expect(failed.indexOf("data-job-failure") < failed.indexOf("data-runs"), "the reason comes before the runs").toBeTruthy();
  expect(failed.indexOf("data-job-failure") < failed.indexOf("data-step-panel"), "and before the step panel").toBeTruthy();

  const reported = staticView(detail({ state: JobState.FAILED }, {
    history: [entry(1, HistoryKind.MESSAGE, "The tests would not pass.")],
    runs: [
      run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, report: { summary: "An older result." } }),
      run({ id: "run_2", state: RunState.FAILED, startedAt: now, endedAt: now, report: { summary: "The tests would not pass." } }),
    ],
  }));
  expect(reported, reported).toMatch(/data-job-failure/);
  expect(reported.split("The tests would not pass.").length - 1, "the reason shows once in the panel and once in History").toBe(2);
  expect(reported, "a failed job shows no Result beside its reason").not.toMatch(/data-job-result/);
  expect(reported, "an earlier run's result does not show under the reason").not.toMatch(/An older result\./);

  const done = staticView(detail({ state: JobState.DONE }, {
    runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, report: { summary: "Merged: https://github.com/owner/repo/pull/642" } })],
  }));
  expect(done).toMatch(/Merged: <a data-slot="text-link" href="https:\/\/github.com\/owner\/repo\/pull\/642" target="_blank" rel="noreferrer"[^>]*>https:\/\/github.com\/owner\/repo\/pull\/642<svg/);
  expect(done, "a job that passed shows no failure").not.toMatch(/data-job-failure/);
});

test("a job with three runs shows all three, and the picked step's log and its run's changes", async () => {
  const patch = "From 1a2b3c Mon Sep 17 00:00:00 2001\nSubject: [PATCH] Use Postgres\n---\ndiff --git a/db.go b/db.go\n--- a/db.go\n+++ b/db.go\n@@ -1,2 +1,2 @@\n-driver := \"sqlite\"\n+driver := \"postgres\"\n+pool := 4\n-- \n2.47.1\n";
  const api = jobApi({
    run_1: [stepStarted("checkout", now), processOutput("Cloned owner/repo\n"), stepStarted("test", now), processOutput("--- FAIL: TestPool\n")],
    run_2: [stepStarted("checkout", now), processOutput("Restored the workspace\n"), stepStarted("test", now), processOutput("ok\n"), stepStarted("publish", now), processOutput("remote: Permission denied\n")],
    run_3: [stepStarted("checkout", now), processOutput("Restored again\n"), stepStarted("publish", now), processOutput("Opened #12\n")],
  }).on(RunService.method.getRunPatch, () => ({ patch: utf8(patch), fileName: "tsune-j_1-run_2.patch" }));
  const planned = pipelineOf("checkout", "test", "publish");
  const view = detail({ state: JobState.DONE, pullRequest: pullRequest(12, { state: PullRequestState.MERGED }) }, {
    steps: planned,
    runs: [
      run({ id: "run_1", state: RunState.FAILED, runner: "vm-1", failedStep: "test", hasCheckpoint: true, startedAt: now, endedAt: now, steps: [ok(StepState.SUCCEEDED, "checkout", 4000), ok(StepState.FAILED, "test", 9000, { error: "exit status 1" }), ok(StepState.SKIPPED, "publish")] }),
      run({ id: "run_2", state: RunState.FAILED, runner: "vm-2", resumeFromStep: "test", failedStep: "publish", hasCheckpoint: true, hasPatch: true, startedAt: now, endedAt: now, steps: [ok(StepState.SUCCEEDED, "checkout", 3000), ok(StepState.SUCCEEDED, "test", 8000), ok(StepState.FAILED, "publish", 2000, { error: "git push: permission denied" })] }),
      run({ id: "run_3", state: RunState.SUCCEEDED, runner: "vm-1", resumeFromStep: "publish", homeRepository: "acme/home", homeSha: "0123456789abcdef0123456789abcdef01234567", startedAt: now, endedAt: now, steps: [ok(StepState.SUCCEEDED, "checkout", 3000), ok(StepState.SKIPPED, "test", undefined, { resumed: true }), ok(StepState.SUCCEEDED, "publish", 5000)] }),
    ],
  });
  await render(React.createElement(JobView, { detail: view }));
  await eventually(() => query("[data-step-panel] [data-log]"));

  expect(runsShown(), "every run, newest first, the latest open").toStrictEqual(["Run 3", "Run 2Failed at publish (closed)", "Run 1Failed at test (closed)"]);
  expect(queryAll("[data-run='3'] li[data-step]").map(item => item.dataset.step), "a resumed run shows the steps it ran").toStrictEqual(["checkout", "publish"]);
  expect(query("[data-run='3'] [data-run-meta]").textContent).toMatch(/Resumed from publish/);
  expect(query("[data-run='3'] [data-run-home]").textContent, "which commit of the home repository it read").toBe("Read acme/home@0123456");
  expect(panel().textContent, "the latest run's last step shows first").toMatch(/Opened #12/);
  expect(api.calls(RunService.method.listRunEvents).map(call => call.request.runId), "only the open run's events are read").toStrictEqual(["run_3"]);

  await click(query('[data-run-line="2"]'));
  await eventually(() => expect(query("[data-step-panel] [data-log]").textContent).toMatch(/remote: Permission denied/));
  expect(runsShown()).toStrictEqual(["Run 3", "Run 2", "Run 1Failed at test (closed)"]);
  expect(picked()).toBe("publish");
  await eventually(() => expect(active(), "the keyboard moves on to the step the run opened on").toBe(stepRow("publish", query("[data-run='2']"))));
  expect(query("[data-step-note]").textContent).toBe("git push: permission denied");
  await click(stepRow("test", query("[data-run='2']")));
  expect(query("[data-step-panel] [data-log]").textContent).toBe("ok\n");

  expect(api.calls(RunService.method.getRunPatch)).toHaveLength(0);
  await selectTab("Changes");
  await eventually(() => query("[data-patch]"));
  expect(api.calls(RunService.method.getRunPatch).map(call => [call.http, call.wire])).toStrictEqual([["GET", { runId: "run_2" }]]);
  expect(query("[data-patch]").textContent).toBe(patch);
  expect(query("[data-patch-stat]").textContent, "the files and lines it changes, not git's signature").toBe("1 file+2−1");

  await click(stepRow("publish", query("[data-run='3']")));
  expect(query("[data-changes-none]").textContent).toBe("A run’s change shows here when it couldn’t push it. What this job pushed is in pull request #12 (opens in a new tab).");
  await click(query('[data-run-line="1"]'));
  await eventually(() => expect(picked()).toBe("test"));
  expect(runsShown()).toStrictEqual(["Run 3", "Run 2Failed at publish (closed)", "Run 1"]);
  await selectTab("Log");
  await eventually(() => expect(query("[data-step-panel] [data-log]").textContent).toBe("--- FAIL: TestPool\n"));
});

test("a failed read of a run's events says so, and Retry reads it again, as no timer does", async () => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  onTestFinished(() => { vi.useRealTimers(); });
  let failing = true;
  const api = mockApi().on(RunService.method.listRunEvents, () => failing ? connectFailure("internal", "the control plane is struggling") : runEvents({ events: [] }));
  const view = detail({ state: JobState.FAILED }, { runs: [run({ id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now })] });
  await render(React.createElement(JobView, { detail: view }));
  const banner = () => query("[data-step-panel] [data-slot=error-banner]");
  await eventually(() => expect(banner().textContent).toMatch(/the control plane is struggling/));
  await act(async () => { await vi.advanceTimersByTimeAsync(60_000); });
  expect(api.calls(RunService.method.listRunEvents), "nothing asks again on a timer").toHaveLength(1);

  failing = false;
  await click(buttonNamed("Retry", banner()));
  await eventually(() => expect(document.querySelector("[data-step-panel] [data-slot=error-banner]")).toBe(null));
  expect(api.calls(RunService.method.listRunEvents).map(call => call.wire), "it asks from the start again").toStrictEqual([{ runId: "run_1" }, { runId: "run_1" }]);
});

test("a run that failed before any step started says no steps ran", async () => {
  const api = jobApi();
  const fetched = vi.spyOn(globalThis, "fetch");
  const view = detail({ state: JobState.FAILED }, { runs: [run({ id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now })] });
  await render(React.createElement(JobView, { detail: view }));
  await eventually(() => expect(query("[data-run='1']").textContent).toContain("No steps ran."));
  expect(api.calls(RunService.method.listRunEvents).map(call => call.wire), "it asks for the run's events from the start, once").toStrictEqual([{ runId: "run_1" }]);
  expect(fetched, "and for nothing else").toHaveBeenCalledTimes(1);
  expect(panel().textContent).toMatch(/No steps ran\./);
  expect(document.body.textContent).not.toMatch(/Loading steps/);
});

test("a live job offers Cancel; an ended one Run again and Start one like this; a held pull request all three, each as the role allows", async () => {
  const mergeSteps = [ok(StepState.SUCCEEDED, "merge-gate", 12000), ok(StepState.SUCCEEDED, "merge", 1000)];
  const succeeded = (steps: StepResult[]) => run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, steps });
  const startLikeThis = /<a href="#\/new\?from=j_1"[^>]*><svg[^>]*lucide-copy-plus[^>]*>.*?<\/svg>Start one like this<\/a>/;

  for (const [name, view] of Object.entries({
    queued: detail({ state: JobState.QUEUED }, { runs: [run({ id: "run_1", state: RunState.QUEUED })] }),
    running: detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_1", state: RunState.RUNNING, startedAt: now })] }),
  })) {
    const html = staticView(view);
    expect(html, name).toMatch(/>Cancel job<\/button>/);
    expect(html, name).not.toMatch(/>Run again<\/button>/);
    expect(html, name).not.toMatch(/Start one like this/);
    expect(html, name).not.toMatch(/>Delete job<\/button>/);
  }

  const needsYouDetail = detail({ state: JobState.PR_READY, pullRequest: pullRequest(12) }, {
    steps: pipelineOf("merge-gate", "merge"),
    runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now, report: { summary: "Left open: merge gate requires human review." }, steps: mergeSteps })],
  });
  const needsYou = staticView(needsYouDetail, UserRole.ADMIN);
  expect(needsYou).toMatch(/data-slot="status-badge"[^>]*data-andon="attention"[^>]*><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs you<\/span>/);
  expect(needsYou).toMatch(/data-state="held"[^>]*>.*merge.*Held/);
  expect(needsYou).toMatch(/<dt[^>]*>Pull request<\/dt><dd[^>]*><a data-slot="badge" href="https:\/\/github.com\/owner\/repo\/pull\/12"[^>]*aria-label="Pull request #12, open">.*?<\/a><span[^>]*><time/);
  expect(needsYou).toMatch(startLikeThis);
  expect(needsYou).toMatch(/>Run again<\/button>/);
  expect(needsYou).toMatch(/>Cancel job<\/button>/);
  expect(needsYou).toMatch(/>Delete job<\/button>/);

  const needsYouMember = staticView(needsYouDetail, UserRole.MEMBER);
  expect(needsYouMember).toMatch(startLikeThis);
  expect(needsYouMember).toMatch(/>Run again<\/button>/);
  expect(needsYouMember).toMatch(/>Cancel job<\/button>/);
  expect(needsYouMember).not.toMatch(/>Delete job<\/button>/);

  const needsYouViewer = staticView(needsYouDetail, UserRole.VIEWER);
  expect(needsYouViewer).not.toMatch(/Start one like this/);
  expect(needsYouViewer).not.toMatch(/>Run again<\/button>/);
  expect(needsYouViewer).not.toMatch(/>Cancel job<\/button>/);
  expect(needsYouViewer).not.toMatch(/>Delete job<\/button>/);

  const waitingForCI = staticView(detail({ state: JobState.PR_READY, pullRequest: pullRequest(14, { waitsForChecks: true }) }, { steps: pipelineOf("merge-gate", "merge"), runs: [succeeded(mergeSteps)] }));
  expect(waitingForCI).toMatch(/data-slot="status-badge"[^>]*data-andon="running"[^>]*><svg[^>]*animate-spin-running[^>]*>.*?<\/svg>Waiting for CI<\/span>/);
  expect(waitingForCI, "auto-merging PR waiting on CI must not mark merge Held").not.toMatch(/data-state="held"/);
  expect(waitingForCI).not.toMatch(/Needs you/);
  expect(waitingForCI).toMatch(/>Cancel job<\/button>/);
  expect(waitingForCI).not.toMatch(/>Run again<\/button>/);
  expect(waitingForCI).not.toMatch(/>Delete job<\/button>/);

  const ended: Record<string, [JobState, RunState]> = { done: [JobState.DONE, RunState.SUCCEEDED], failed: [JobState.FAILED, RunState.FAILED], cancelled: [JobState.CANCELLED, RunState.CANCELLED] };
  for (const [name, [jobState, runState]] of Object.entries(ended)) {
    const endedDetail = detail({ state: jobState }, {
      steps: pipelineOf("merge"),
      runs: [run({ id: "run_1", state: runState, startedAt: now, endedAt: now, steps: [ok(StepState.SUCCEEDED, "merge", 1000)] })],
    });
    const asAdmin = staticView(endedDetail, UserRole.ADMIN);
    expect(asAdmin, `${name} admin shows Run again`).toMatch(/>Run again<\/button>/);
    expect(asAdmin, `${name} admin shows Start one like this`).toMatch(startLikeThis);
    expect(asAdmin, `${name} admin hides Cancel`).not.toMatch(/>Cancel job<\/button>/);
    expect(asAdmin, `${name} admin shows Delete`).toMatch(/>Delete job<\/button>/);

    const asMember = staticView(endedDetail, UserRole.MEMBER);
    expect(asMember, `${name} member shows Run again`).toMatch(/>Run again<\/button>/);
    expect(asMember, `${name} member hides Cancel`).not.toMatch(/>Cancel job<\/button>/);
    expect(asMember, `${name} member hides Delete`).not.toMatch(/>Delete job<\/button>/);

    const asViewer = staticView(endedDetail, UserRole.VIEWER);
    expect(asViewer, `${name} viewer hides Run again`).not.toMatch(/>Run again<\/button>/);
    expect(asViewer, `${name} viewer hides Start one like this`).not.toMatch(/Start one like this/);
    expect(asViewer, `${name} viewer hides Cancel`).not.toMatch(/>Cancel job<\/button>/);
    expect(asViewer, `${name} viewer hides Delete`).not.toMatch(/>Delete job<\/button>/);
  }

  const done = staticView(detail({ state: JobState.DONE }, { steps: pipelineOf("merge"), runs: [succeeded([ok(StepState.SUCCEEDED, "merge", 1000)])] }));
  expect(done).toMatch(/data-slot="status-badge"[^>]*data-andon="done"[^>]*><svg[^>]*lucide-check[^>]*>.*?<\/svg>Done<\/span>/);
  expect(done).not.toMatch(/data-state="held"/);
});

test("Cancel job asks in place, Escape backs out, and confirming cancels the job through CancelJob and refreshes, or shows an error", async () => {
  let failCancel = false;
  const view = detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_1", state: RunState.RUNNING, startedAt: now })] });
  const api = jobApi()
    .on(JobService.method.getJob, () => view)
    .on(JobService.method.cancelJob, () => failCancel ? connectFailure("failed_precondition", "job has already ended") : {});
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  await eventually(() => query("[data-job-actions]"));
  // The first read is the page's own load.
  const refreshes = () => api.calls(JobService.method.getJob).length - 1;

  const questionSelector = '[data-job-actions] [role="group"][aria-label="Cancel this job?"]';
  const question = () => document.querySelector(questionSelector);
  const cancelButton = () => buttonNamed("Cancel job", query("[data-job-actions]"));
  const cancels = () => api.calls(JobService.method.cancelJob);

  expect(cancelButton(), "expected a Cancel job button").toBeTruthy();
  await click(cancelButton());
  expect(question(), "Cancel job asks in place first").toBeTruthy();
  expect(query(questionSelector).textContent).toMatch(/Its runner stops the work/);
  expect(active().textContent, "focus moves to the way back").toBe("Keep");
  expect(cancels().length, "nothing is cancelled before the confirmation").toBe(0);

  await press(query(questionSelector), "Escape");
  expect(question(), "Escape backs out").toBe(null);
  expect(active(), "focus returns to Cancel job").toBe(cancelButton());
  expect(cancels().length).toBe(0);

  await click(cancelButton());
  await click(buttonNamed("Cancel job", query('[role="group"]')));
  expect(cancels().map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_1" }]]);
  await eventually(() => expect(refreshes(), "the job is read again").toBe(1));

  failCancel = true;
  await click(cancelButton());
  await click(buttonNamed("Cancel job", query('[role="group"]')));
  expect(query('[data-job-actions] [role="alert"]').textContent, "the server's words, without the code in front").toMatch(/^Job has already ended\.$/);
  expect(question(), "a failed cancel puts the button back").toBe(null);
  expect(active(), "and focus with it").toBe(cancelButton());
  expect(refreshes(), "a failed cancel changes nothing, so the job is not read again").toBe(1);
});

test("JobPage reads the job when its stream names a change, and a job that is not queued never on a timer", async () => {
  // The page's timers of the old poll are held, not run, until the test advances the clock.
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  onTestFinished(() => { vi.useRealTimers(); });
  const replies = [
    detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_1", state: RunState.RUNNING, startedAt: now })] }),
    detail({ state: JobState.DONE, pullRequest: pullRequest(12, { state: PullRequestState.MERGED }) }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] }),
    detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now }), run({ id: "run_2", state: RunState.QUEUED })] }),
  ];
  let next = 0;
  const api = jobApi()
    .on(JobService.method.getJob, () => replies[Math.min(next++, replies.length - 1)])
    .on(JobService.method.rerunJob, () => ({}));
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  const loads = () => api.calls(JobService.method.getJob).map(call => call.wire);
  const badge = () => query("[data-job-head] [data-slot=status-badge]").textContent;
  await eventually(() => expect(badge()).toMatch(/Running/));
  await eventually(() => expect(api.streams(JobService.method.watchJob)).toHaveLength(1));

  expect(loads(), "the page asks for the job by its ID").toStrictEqual([{ jobId: "j_1" }]);
  expect(api.calls(JobService.method.getJob)[0].http, "reading a job is a GET").toBe("GET");
  expect(api.calls(JobService.method.watchJob).map(call => call.wire), "and watches it, from now, by its ID").toStrictEqual([{ jobId: "j_1" }]);

  await act(async () => { await vi.advanceTimersByTimeAsync(10 * 60_000); });
  expect(loads().length, "nothing asks for a running job on a timer").toBe(1);

  api.streams(JobService.method.watchJob)[0].push({ seq: 2n, event: { seq: 2n, type: "job.completed" } });
  await eventually(() => expect(badge()).toMatch(/Merged/));
  expect(loads().length).toBe(2);

  await click(buttonNamed("Run again", query("[data-job-actions]")));
  expect(api.calls(JobService.method.rerunJob).map(call => call.wire)).toStrictEqual([{ jobId: "j_1" }]);
  expect(loads().length).toBe(3);
  expect(badge()).toMatch(/Running/);
  expect(runsShown()).toStrictEqual(["Run 2", "Run 1Succeeded (closed)"]);
});

test("JobPage reads a queued job again every 2 seconds, so why it waits stays current, until a runner takes it", async () => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  onTestFinished(() => { vi.useRealTimers(); });
  const queued = run({ id: "run_1", state: RunState.QUEUED });
  const replies = [
    detail({ state: JobState.QUEUED }, { runs: [queued], wait: queueWait({ case: "runnersBusy", value: { runners: ["mac-1"] } }) }),
    detail({ state: JobState.QUEUED }, { runs: [queued], wait: queueWait() }),
    detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_1", state: RunState.RUNNING, startedAt: now })] }),
  ];
  let next = 0;
  const api = jobApi().on(JobService.method.getJob, () => replies[Math.min(next++, replies.length - 1)]);
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  const loads = () => api.calls(JobService.method.getJob).length;
  await eventually(() => expect(query("[data-wait-reason]").dataset.waitReason).toBe("runnersBusy"));

  await act(async () => { await vi.advanceTimersByTimeAsync(2000); });
  await eventually(() => expect(query("[data-wait-clear]").textContent).toBe("Nothing holds it back. A runner takes it within seconds."));
  expect(loads(), "the queued job was asked for again after 2 seconds").toBe(2);

  await act(async () => { await vi.advanceTimersByTimeAsync(2000); });
  await eventually(() => expect(query("[data-job-head] [data-slot=status-badge]").textContent).toMatch(/Running/));
  expect(document.querySelector("[data-why-it-waits]"), "a running job does not wait").toBe(null);
  await act(async () => { await vi.advanceTimersByTimeAsync(60_000); });
  expect(loads(), "once a runner took it, nothing asks for it on a timer").toBe(3);
});

test("JobPage aborts the read of a job it leaves, and says what went wrong with a read that failed", async () => {
  let failing = true;
  const api = jobApi().on(JobService.method.getJob, () => failing ? connectFailure("not_found", "job not found") : detail({ state: JobState.DONE }));
  await render(React.createElement(JobPage, { jobID: "j_gone" }));
  await eventually(() => query("[data-slot=error-banner]"));
  expect(query("[data-slot=error-banner]").textContent).toMatch(/job not found/);
  expect(query("[data-slot=error-banner]").textContent, "the code is not part of what a person reads").not.toMatch(/\[not_found\]/);
  expect(api.calls(JobService.method.getJob)[0].signal, "the read can be aborted").toBeTruthy();
  failing = false;
  await render(React.createElement(JobPage, { key: "j_1", jobID: "j_1" }));
  await eventually(() => query("[data-job-head]"));
  expect(document.querySelector("[data-job-head]"), "the page shows the job it was given").toBeTruthy();
  expect(api.calls(JobService.method.getJob)[0].signal?.aborted, "leaving a job aborts its read").toBe(true);
});

test("a pull request held for a person comes first with the merge gate's risk and reason and the way to it; a verdict that let it merge sits under the step", async () => {
  const page = (overrides: Parameters<typeof job>[0]) => staticView(
    detail({ state: JobState.DONE, pullRequest: pullRequest(42, { state: PullRequestState.MERGED }), ...overrides }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] }),
  );

  const held = page({ state: JobState.PR_READY, pullRequest: pullRequest(42), mergeGate: { decision: MergeDecision.HUMAN_REVIEW, risk: MergeRisk.HIGH, reason: "Alters authentication token handling and session cookies." } });
  expect(held).toMatch(/<section data-merge-held="true" data-merge-gate="true" data-decision="human_review" data-risk="high" aria-labelledby="merge-held" class="[^"]*border-\(--status-attention\)/);
  expect(held).toMatch(/<h2 id="merge-held"[^>]*>Pull request #42 waits for a person<\/h2>/);
  expect(held).toMatch(/data-andon="attention" data-merge-decision="true"><svg[^>]*lucide-shield-alert[^>]*>.*?<\/svg>Human review<\/span>/);
  expect(held).toMatch(/<span data-slot="status-badge"[^>]*\brisk-badge" data-andon="attention" data-risk="high"[^>]*><svg[^>]*lucide-hand[^>]*>.*?<\/svg>High<\/span>/);
  expect(held).toMatch(/Alters authentication token handling and session cookies\./);
  expect(held).toMatch(/<a data-slot="text-link" href="https:\/\/github.com\/owner\/repo\/pull\/42"[^>]*>Review pull request #42<svg/);
  expect(held.indexOf("data-merge-held") < held.indexOf("data-step-panel"), "the decision comes before the step panel").toBeTruthy();
  expect(held, "a held pull request shows its verdict once").not.toMatch(/data-merge-gate="true" data-decision="human_review" data-risk="high">/);

  const noGate = page({ state: JobState.PR_READY, pullRequest: pullRequest(42) });
  expect(noGate, "a pipeline with no merge gate leaves its pull request to a person too").toMatch(/data-merge-held="true" aria-labelledby/);
  expect(noGate).not.toMatch(/data-merge-decision/);

  const approvedLow = page({ mergeGate: { decision: MergeDecision.APPROVE, risk: MergeRisk.LOW, reason: "Low-risk UI copy fix covered by unit tests." } });
  expect(approvedLow).toMatch(/<section aria-labelledby="[^"]+" class="[^"]*" data-merge-gate="true" data-decision="approve" data-risk="low">/);
  expect(approvedLow).toMatch(/<h2 id="[^"]+" class="[^"]*">Merge gate<\/h2>/);
  expect(approvedLow).toMatch(/data-andon="done" data-merge-decision="true"><svg[^>]*lucide-shield-check[^>]*>.*?<\/svg>Approved<\/span>/);
  expect(approvedLow).toMatch(/data-slot="badge" class="[^"]*\brisk-badge" data-risk="low"[^>]*>Low<\/span>/);
  expect(approvedLow).toMatch(/Low-risk UI copy fix covered by unit tests\./);
  expect(approvedLow.indexOf("data-step-panel") < approvedLow.indexOf("data-merge-gate"), "a verdict that let it merge sits under the step panel").toBeTruthy();
  expect(approvedLow).not.toMatch(/data-merge-held/);

  const mediumRisk = page({ mergeGate: { decision: MergeDecision.APPROVE, risk: MergeRisk.MEDIUM, reason: "Changes API response schema." } });
  expect(mediumRisk).toMatch(/data-merge-gate="true" data-decision="approve" data-risk="medium"/);
  expect(mediumRisk).toMatch(/data-slot="badge" class="[^"]*\brisk-badge" data-risk="medium"[^>]*>Medium<\/span>/);

  const reasonOnly = page({ mergeGate: { reason: "Held for manual verification." } });
  expect(reasonOnly).toMatch(/data-merge-gate="true"/);
  expect(reasonOnly).toMatch(/Held for manual verification\./);
  expect(reasonOnly).not.toMatch(/\brisk-badge\b/);
  expect(reasonOnly).not.toMatch(/data-merge-decision/);

  const absent = page({});
  expect(absent, "no merge gate, no verdict").not.toMatch(/data-merge-gate/);
  expect(absent).not.toMatch(/\brisk-badge\b/);
});

test("a failed job runs again from the picked step, after checkout and up to the one that failed, in the workspace it saved", async () => {
  const planned = pipelineOf("checkout", "implement", "review", "publish");
  const failedRun = (init: Parameters<typeof run>[0] = {}) => run({
    id: "run_1",
    state: RunState.FAILED,
    failedStep: "review",
    hasCheckpoint: true,
    startedAt: now,
    endedAt: now,
    steps: [ok(StepState.SUCCEEDED, "checkout"), ok(StepState.SUCCEEDED, "implement"), ok(StepState.FAILED, "review", undefined, { error: "exit 1" }), ok(StepState.SKIPPED, "publish")],
    ...init,
  });
  const view = detail({ state: JobState.FAILED }, { steps: planned, runs: [failedRun()] });
  const api = jobApi().on(JobService.method.getJob, () => view).on(JobService.method.rerunJob, () => ({}));
  await render(React.createElement(JobPage, { jobID: "j_1" }));
  await eventually(() => query("[data-step-panel]"));
  const refreshes = () => api.calls(JobService.method.getJob).length - 1;
  const rerunFrom = () => queryAll("[data-step-panel] button").find(button => button.textContent?.startsWith("Rerun from"))?.textContent;

  expect(picked(), "the step that failed shows first").toBe("review");
  expect(rerunFrom()).toBe("Rerun from review");
  expect(buttonNamed("Rerun from review").className, "it is the job's next move").toMatch(/bg-accent/);
  expect(buttonNamed("Run again", query("[data-job-actions]")).className, "so Run again steps back").not.toMatch(/bg-accent/);
  await click(buttonNamed("Rerun from review"));
  expect(api.calls(JobService.method.rerunJob).map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_1", fromStep: "review" }]]);
  await eventually(() => expect(refreshes(), "the job is read again").toBe(1));

  await click(stepRow("implement"));
  expect(rerunFrom()).toBe("Rerun from implement");
  await click(stepRow("checkout"));
  expect(rerunFrom(), "checkout is where every run starts").toBe(undefined);
  await click(stepRow("publish"));
  expect(rerunFrom(), "nothing after the step that failed was saved").toBe(undefined);

  await click(buttonNamed("Run again", query("[data-job-actions]")));
  expect(api.calls(JobService.method.rerunJob)[1].wire, "Run again names no step").toStrictEqual({ jobId: "j_1" });

  for (const [why, run] of [["it failed at checkout", failedRun({ failedStep: "checkout" })], ["it saved no checkpoint", failedRun({ hasCheckpoint: false })]] as const) {
    const html = staticView(detail({ state: JobState.FAILED }, { steps: planned, runs: [run] }));
    expect(html, why).not.toMatch(/Rerun from/);
    expect(html, why).toMatch(/>Run again<\/button>/);
  }
  const older = staticView(detail({ state: JobState.FAILED }, { steps: planned, runs: [failedRun(), failedRun({ id: "run_2", failedStep: "checkout", hasCheckpoint: false })] }));
  expect(older, "only the latest run's workspace is kept").not.toMatch(/Rerun from/);
});

test("a held push says what was found before anything else, and only someone who may run jobs can allow it", () => {
  const steps = pipelineOf("checkout", "implement", "publish");
  const heldRun = (hasCheckpoint: boolean) => run({ id: "run_1", state: RunState.FAILED, failedStep: "publish", hasCheckpoint, startedAt: now, endedAt: now, steps: [ok(StepState.SUCCEEDED, "checkout"), ok(StepState.SUCCEEDED, "implement"), ok(StepState.FAILED, "publish", undefined, { error: "Push held: changes protected path go.mod" })] });
  const page = (role: UserRole, hasCheckpoint = true) => staticView(detail({ state: JobState.FAILED, heldPush: { step: "publish", findings: ["changes protected path go.mod"] } }, { steps, runs: [heldRun(hasCheckpoint)], history: [entry(1, HistoryKind.MESSAGE, "Push held: changes protected path go.mod.")] }), role);
  const html = page(UserRole.MEMBER);
  expect(html).toMatch(/data-push-held/);
  expect(html, "the panel stands in for Why it failed").not.toMatch(/data-job-failure/);
  expect(html.indexOf("data-push-held") < html.indexOf("data-runs"), "the decision comes before the runs").toBe(true);
  expect(html).toMatch(/<li>changes protected path go\.mod<\/li>/);
  expect(html).toMatch(/Allow this push/);
  expect(html.match(/<button[^>]*bg-accent/g), "allowing it is the one next move").toHaveLength(1);
  expect(page(UserRole.VIEWER)).not.toMatch(/Allow this push/);
  expect(page(UserRole.MEMBER, false), "with no saved workspace there is nothing to push").not.toMatch(/Allow this push/);
});

test("JobView displays non-empty job inputs under job facts and omits empty ones", async () => {
  const page = (inputs?: Record<string, string>) => staticView(
    detail({ state: JobState.DONE, inputs }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] }),
  );

  const withInputs = page({ region: "us-east-1", environment: "staging", notes: "", repo: "owner/repo" });
  expect(withInputs).toMatch(/<dt[^>]*>Inputs<\/dt>/);
  expect(withInputs).toMatch(/<code[^>]*>environment<\/code><span>staging<\/span>/);
  expect(withInputs).toMatch(/<code[^>]*>region<\/code><span>us-east-1<\/span>/);
  expect(withInputs, "empty input value is omitted").not.toMatch(/<code[^>]*>notes<\/code>/);
  expect(withInputs, "built-in repo is omitted from Inputs").not.toMatch(/<code[^>]*>repo<\/code>/);

  expect(page({ notes: "" })).not.toMatch(/<dt[^>]*>Inputs<\/dt>/);
  expect(page(undefined)).not.toMatch(/<dt[^>]*>Inputs<\/dt>/);
});

test("the facts say the project, the pipeline with the way to it, the base branch only when set, and the labels while it does not wait", () => {
  const facts = (init: Parameters<typeof job>[0]) => staticView(detail({ state: JobState.DONE, ...init }, { runs: [] }));
  const plain = facts({});
  expect(plain).toMatch(/<dt[^>]*>Project<\/dt><dd[^>]*>owner\/repo<\/dd>/);
  expect(plain).toMatch(/<dt[^>]*>Pipeline<\/dt><dd[^>]*><a data-slot="text-link" href="#\/pipelines" class="[^"]*font-mono[^"]*">default<\/a><\/dd>/);
  expect(plain).not.toMatch(/<dt[^>]*>Base branch<\/dt>/);
  expect(facts({ baseBranch: "release/1.2" })).toMatch(/<dt[^>]*>Base branch<\/dt><dd[^>]*><code[^>]*>release\/1\.2<\/code><\/dd>/);
  expect(facts({ runsOn: ["gpu"] })).toMatch(/<dt[^>]*>Runs on<\/dt><dd[^>]*><span[^>]*data-runner-label="true">gpu<\/span>/);
});

test("admin Delete job asks in place, then calls DeleteJob and navigates to #/jobs, or shows an error", async () => {
  let failDelete = false;
  const api = jobApi().on(JobService.method.deleteJob, () => failDelete ? connectFailure("failed_precondition", "the job is still running") : {});
  const view = detail({ state: JobState.PR_READY, pullRequest: pullRequest(12) }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] });
  visit("#/jobs/j_1");
  await render(React.createElement(JobView, { detail: view, role: UserRole.ADMIN }));

  const question = '[data-job-actions] [role="group"][aria-label="Delete this job?"]';
  const deleteButton = () => queryAll("[data-job-actions] > button").find(element => element.textContent?.trim() === "Delete job");
  const confirmButton = () => queryAll(`${question} button`).find(element => element.textContent?.trim() === "Delete job");
  const cancelConfirmButton = () => queryAll(`${question} button`).find(element => element.textContent?.trim() === "Keep");

  expect(deleteButton(), "expected Delete button for admin on needs_you job").toBeTruthy();
  expect(confirmButton(), "confirmation is hidden until Delete is clicked").toBe(undefined);

  await click(found(deleteButton(), "Delete job button"));
  expect(confirmButton(), "expected the Delete job confirmation").toBeTruthy();
  expect(cancelConfirmButton(), "expected Keep to back out").toBeTruthy();
  expect(query(question).textContent).toMatch(/Its runs, logs and history go for good/);
  expect(api.calls(JobService.method.deleteJob).length).toBe(0);

  await click(found(cancelConfirmButton(), "Keep button"));
  expect(deleteButton(), "expected Delete button back after Keep").toBeTruthy();
  expect(confirmButton()).toBe(undefined);
  expect(api.calls(JobService.method.deleteJob).length).toBe(0);

  failDelete = true;
  await click(found(deleteButton(), "Delete job button"));
  await click(found(confirmButton(), "Delete job confirmation"));
  expect(query('[data-job-actions] [role="alert"]').textContent).toMatch(/The job is still running\./);
  expect(window.location.hash).toBe("#/jobs/j_1");

  failDelete = false;
  await click(found(deleteButton(), "Delete job button"));
  await click(found(confirmButton(), "Delete job confirmation"));
  expect(api.calls(JobService.method.deleteJob).map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_1" }], ["POST", { jobId: "j_1" }]]);
  expect(window.location.hash).toBe("#/jobs");
});

test("a waiting gate comes before the runs and the step panel, with its escaped details, timing, the step it waits at, totals, and nothing to decide for a viewer", async () => {
  const baseNow = Date.parse("2026-11-28T12:00:00Z");

  const future = new Date(Date.now() + 2 * 60 * 60 * 1000).toISOString();
  const view = detail({
    state: JobState.WAITING,
    gate: {
      step: "approve-spec",
      message: "Build this spec?",
      details: "# Spec\n<script>alert('xss')</script><img src=x onerror=alert(1)>",
      waitingSince: now,
      timeoutAt: future,
    },
  }, {
    figures: figures({ elapsed: 125_000, tokens: 42_000n, costUsd: 0.35 }), // 2m 5s, excluding wait time
    steps: pipelineOf("checkout", "spec", "approve-spec", "implement"),
    runs: [run({
      id: "run_1",
      state: RunState.WAITING,
      runner: "runner-1",
      startedAt: now,
      endedAt: now,
      steps: [
        ok(StepState.SUCCEEDED, "checkout", 5000),
        ok(StepState.SUCCEEDED, "spec", 120000, { tokens: 42000n, costUsd: 0.35, contextTokens: 6100n }),
        ok(StepState.WAITING, "approve-spec", undefined, { kind: StepKind.GATE }),
        ok(StepState.SKIPPED, "implement"),
      ],
    })],
  });

  const asAdmin = staticView(view, UserRole.ADMIN);
  expect(asAdmin).toMatch(/data-slot="status-badge"[^>]*data-andon="attention"><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs approval<\/span>/);
  expect(asAdmin, "the gate is edged in the attention colour").toMatch(/<section data-gate="true" aria-labelledby="job-gate" class="[^"]*border-\(--status-attention\)/);
  expect(asAdmin).toMatch(/<h2 id="job-gate"[^>]*>Gate<\/h2>/);
  expect(asAdmin).toMatch(/<code data-slot="code" class="[^"]*" data-gate-step="true">approve-spec<\/code>/);
  expect(asAdmin).toMatch(/Build this spec\?/);
  expect(asAdmin).toMatch(/<pre data-slot="code-block" class="[^"]*" data-gate-details="true" tabindex="0" aria-label="Gate details"># Spec\n&lt;script&gt;alert\(&#x27;xss&#x27;\)&lt;\/script&gt;&lt;img src=x onerror=alert\(1\)&gt;<\/pre>/);
  expect(asAdmin, "gate details must never render raw HTML").not.toMatch(/<script>/);
  expect(asAdmin).toMatch(/Paused <time dateTime=/);
  expect(asAdmin).toMatch(/Times out in <time dateTime=/);
  expect(asAdmin).toMatch(/>Approve<\/button>/);
  expect(asAdmin).toMatch(/>Deny<\/button>/);
  expect(asAdmin).toMatch(/aria-label="Reason"/);
  expect(asAdmin).toMatch(/>Cancel job<\/button>/);
  expect(asAdmin).not.toMatch(/>Run again<\/button>/);
  expect(asAdmin).not.toMatch(/>Delete job<\/button>/);
  const order = ["data-job-head", "data-job-facts", "data-gate=", "data-runs", "data-step-panel"].map(mark => asAdmin.indexOf(mark));
  expect(order, "the decision comes before the runs and the step panel, so it leads on a phone too").toStrictEqual([...order].sort((a, b) => a - b));

  expect(asAdmin).toMatch(/<li data-step="approve-spec" data-state="waiting"[^>]*>.*?data-step-time="true"[^>]*>Waiting<\/span>/);
  expect(asAdmin).toMatch(/<li data-step="implement" data-state="pending"/);
  expect(asAdmin).toMatch(/<li data-step="approve-spec"[^>]*><button type="button" aria-current="true"/);
  expect(asAdmin).toMatch(/data-run-status="true" class="text-\(--status-attention-fg\)">Waiting at <code[^>]*>approve-spec<\/code>/);

  expect(asAdmin).toMatch(/<dt[^>]*>Run time<\/dt><dd[^>]*><span[^>]*>2m 5s<\/span><\/dd>/);
  expect(asAdmin).toMatch(/<dt[^>]*>Spend<\/dt><dd[^>]*><span>42k tokens · \$0\.35<\/span><\/dd>/);
  expect(asAdmin).toMatch(/<span data-run-context="true"[^>]*title="What Tsune gives each agent before its task:[^"]*Estimated at 4 bytes a token\."[^>]*>~6\.1k context tokens<\/span>/);

  const asMember = staticView(view, UserRole.MEMBER);
  expect(asMember).toMatch(/>Approve<\/button>/);
  expect(asMember).toMatch(/>Deny<\/button>/);

  const asViewer = staticView(view, UserRole.VIEWER);
  expect(asViewer, "viewer still sees gate message and details").toMatch(/<section data-gate="true"/);
  expect(asViewer).toMatch(/Build this spec\?/);
  expect(asViewer, "viewer must not see Approve").not.toMatch(/>Approve<\/button>/);
  expect(asViewer, "viewer must not see Deny").not.toMatch(/>Deny<\/button>/);
  expect(asViewer, "viewer must not see reason input").not.toMatch(/aria-label="Reason"/);
  expect(asViewer, "viewer must not see Cancel").not.toMatch(/>Cancel job<\/button>/);
});

test("GatePanel submits Approve and Deny with optional reason and refreshes, or shows error", async () => {
  let failNext = false;
  const decide = () => failNext ? connectFailure("failed_precondition", "job is not waiting at a gate") : {};
  const view = detail({ state: JobState.WAITING, gate: { runId: "run_1", step: "approve-prod", message: "Promote to production?", details: "All smoke tests passed.", waitingSince: now } }, {
    runs: [run({ id: "run_1", state: RunState.WAITING, startedAt: now, endedAt: now, steps: [ok(StepState.WAITING, "approve-prod", undefined, { kind: StepKind.GATE })] })],
  });
  const api = jobApi().on(JobService.method.getJob, () => view).on(JobService.method.getGateChange, () => ({})).on(JobService.method.approveGate, decide).on(JobService.method.denyGate, decide);
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-gate]"));
  const refreshes = () => api.calls(JobService.method.getJob).length - 1;

  const reasonInput = () => query<HTMLTextAreaElement>('[data-gate] textarea[aria-label="Reason"]');
  const approveButton = () => buttonNamed("Approve", query("[data-gate]"));
  const denyButton = () => buttonNamed("Deny", query("[data-gate]"));
  const approvals = () => api.calls(JobService.method.approveGate);

  await setValue(reasonInput(), "Looks good, ship it");
  await click(approveButton());
  expect(approvals().map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_1", reason: "Looks good, ship it", runId: "run_1" }]]);
  await eventually(() => expect(refreshes(), "the job is read again").toBe(1));
  expect(reasonInput().value, "reason clears after successful decision").toBe("");

  await setValue(reasonInput(), "Hold until after freeze");
  await click(denyButton());
  expect(api.calls(JobService.method.denyGate).map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_1", reason: "Hold until after freeze", runId: "run_1" }]]);
  await eventually(() => expect(refreshes()).toBe(2));

  await click(approveButton());
  expect(approvals()[1].wire).toStrictEqual({ jobId: "j_1", runId: "run_1" });
  await eventually(() => expect(refreshes()).toBe(3));

  failNext = true;
  await click(denyButton());
  expect(query('[data-gate] [role="alert"]').textContent).toMatch(/^Job is not waiting at a gate\.$/);
  await eventually(() => expect(refreshes(), "a refused decision can mean that the page is old, so the job is read again").toBe(4));
});

const sha = "1a2b3c4d5e6f7a8b9c0d1a2b3c4d5e6f7a8b9c0d";
const gateChange = () => create(GetGateChangeResponseSchema, {
  runId: "run_1",
  commits: [{ sha, subject: "Load the config once", files: [{ path: "config.go", kind: FileChangeKind.MODIFIED, hunks: [{ oldStart: 10, newStart: 10, lines: [" data, err := read()", "-return err", "+return parse(<data>)"] }] }] }],
  uncommitted: [{ path: "logo.png", kind: FileChangeKind.ADDED, binary: true }],
});
const gated = (sendBackTo: string) => detail({ state: JobState.WAITING, gate: { runId: "run_1", step: "approve", message: "Go on?", waitingSince: now, sendBackTo } }, {
  runs: [run({ id: "run_1", state: RunState.WAITING, startedAt: now, endedAt: now, steps: [ok(StepState.WAITING, "approve", undefined, { kind: StepKind.GATE })] })],
});

test("a person reads the change at a gate, comments on its lines, and sends them all back at once", async () => {
  let failNext = true;
  const api = jobApi().on(JobService.method.getJob, () => gated("implement")).on(JobService.method.getGateChange, gateChange)
    .on(JobService.method.sendBackGate, () => failNext ? connectFailure("failed_precondition", "the job ran again since you read its change; read the change again") : {});
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-change-commit]"));
  expect(query("[data-change-commit]").textContent).toContain("Load the config once");
  expect(query("[data-change-commit]").textContent).toContain("return parse(<data>)");
  expect(query("[data-change-uncommitted]").textContent).toMatch(/Not committed.*logo\.png.*A binary file has no lines to show/);
  const sendBack = () => buttonNamed("Send back", query("[data-gate]"));
  expect(sendBack().disabled, "there is nothing to say yet").toBe(true);
  expect(query("[data-send-back-hint]").textContent).toMatch(/from implement, on this change/);

  const line = (label: string) => query<HTMLButtonElement>(`button[aria-label="${label}"]`);
  await click(line("Comment on line 11 before the change"));
  await setValue(query<HTMLTextAreaElement>('textarea[aria-label="Comment on line 11 before the change"]'), "Why did this go?");
  await click(line("Comment on line 11"));
  await setValue(query<HTMLTextAreaElement>('textarea[aria-label="Comment on line 11"]'), " Wrap the error. ");
  await click(line("Comment on line 10"));
  expect(query("[data-send-back-hint]").textContent, "an empty comment does not count").toMatch(/takes your 2 comments to implement/);
  await setValue(query<HTMLTextAreaElement>('[data-gate] textarea[aria-label="Reason"]'), "Two things.");
  await click(sendBack());
  const comments = [
    { commit: sha, path: "config.go", line: 11, side: "DIFF_SIDE_OLD", body: "Why did this go?" },
    { commit: sha, path: "config.go", line: 11, side: "DIFF_SIDE_NEW", body: "Wrap the error." },
  ];
  expect(api.calls(JobService.method.sendBackGate).map(call => call.wire)).toStrictEqual([{ jobId: "j_1", message: "Two things.", comments, runId: "run_1" }]);
  expect(query('[data-gate] [role="alert"]').textContent).toMatch(/read the change again/);
  expect(query<HTMLTextAreaElement>('textarea[aria-label="Comment on line 11"]').value, "a refused answer keeps the comments").toBe(" Wrap the error. ");

  await click(buttonNamed("Remove comment", query("[data-gate]")));
  failNext = false;
  await click(sendBack());
  expect(api.calls(JobService.method.sendBackGate)).toHaveLength(2);
});

test("a viewer reads the change at a gate with nothing to pick", async () => {
  jobApi().on(JobService.method.getJob, () => gated("implement")).on(JobService.method.getGateChange, gateChange);
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.VIEWER }));
  await eventually(() => query("[data-change-commit]"));
  expect(queryAll("[data-gate] button[data-line]")).toHaveLength(0);
  expect(query("[data-gate]").textContent).not.toMatch(/Send back|Pick a line/);
});

test("a gate with no step to go back to offers no Send back, and says when no file changed", async () => {
  jobApi().on(JobService.method.getJob, () => gated("")).on(JobService.method.getGateChange, () => create(GetGateChangeResponseSchema, { runId: "run_1" }));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-gate-change]"));
  expect(query("[data-gate-change]").textContent).toBe("No file changed before this gate.");
  expect(query("[data-gate]").textContent).not.toMatch(/Send back/);
});

test("a gate says when the workspace has no Git repository, and takes an answer", async () => {
  const api = jobApi().on(JobService.method.getJob, () => gated("")).on(JobService.method.approveGate, () => ({}))
    .on(JobService.method.getGateChange, () => create(GetGateChangeResponseSchema, { runId: "run_1", noRepository: true }));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-gate-change]"));
  expect(query("[data-gate-change]").textContent).toBe("This workspace has no Git repository, so the gate shows no files.");
  await click(inGate("Approve"));
  expect(api.calls(JobService.method.approveGate)).toHaveLength(1);
});

test("a gate whose saved change is gone says only what helps", async () => {
  jobApi().on(JobService.method.getJob, () => gated(""))
    .on(JobService.method.getGateChange, () => connectFailure("failed_precondition", "no saved checkpoint is available to resume from. Cancel the job and run it again."));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query('[data-gate] [data-slot="error-banner"]'));
  expect(query('[data-gate] [data-slot="error-banner"] p').textContent).toBe("no saved checkpoint is available to resume from. Cancel the job and run it again.");
  expect(isOff(inGate("Approve"))).toBe(true);
  expect(isOff(inGate("Deny"))).toBe(false);
});

const isOff = (button: HTMLButtonElement) => button.disabled || button.getAttribute("aria-disabled") === "true";
const inGate = (name: string) => buttonNamed(name, query("[data-gate]"));

test("a person approves a change only when it is on the page, and can deny it before", async () => {
  const loading = deferred<ReturnType<typeof gateChange>>();
  const api = jobApi().on(JobService.method.getJob, () => gated("")).on(JobService.method.getGateChange, () => loading.promise)
    .on(JobService.method.approveGate, () => ({})).on(JobService.method.denyGate, () => connectFailure("failed_precondition", "not now"));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-gate]"));
  expect(isOff(inGate("Approve")), "Approve is off while the change loads").toBe(true);
  await click(inGate("Approve"));
  expect(api.calls(JobService.method.approveGate)).toHaveLength(0);
  expect(isOff(inGate("Deny"))).toBe(false);
  await click(inGate("Deny"));
  expect(api.calls(JobService.method.denyGate)).toHaveLength(1);
  await act(async () => { loading.resolve(gateChange()); });
  await eventually(() => query("[data-change-commit]"));
  expect(isOff(inGate("Approve"))).toBe(false);
  await click(inGate("Approve"));
  expect(api.calls(JobService.method.approveGate)).toHaveLength(1);
});

test.each([
  ["the change does not load", () => connectFailure("unavailable", "the server is away")],
  ["the change is of another run", () => create(GetGateChangeResponseSchema, { ...gateChange(), runId: "run_0" })],
])("nobody approves a change that is not on the page, and the error says how to go on: %s", async (_, answer) => {
  let loads = false;
  const api = jobApi().on(JobService.method.getJob, () => gated("")).on(JobService.method.getGateChange, () => loads ? gateChange() : answer())
    .on(JobService.method.approveGate, () => ({}));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query('[data-gate] [data-slot="error-banner"]'));
  expect(isOff(inGate("Approve"))).toBe(true);
  expect(isOff(inGate("Deny"))).toBe(false);
  await click(inGate("Approve"));
  expect(api.calls(JobService.method.approveGate)).toHaveLength(0);
  const words = query('[data-gate] [data-slot="error-banner"] p').textContent;
  expect(words).toMatch(/approve/i);
  expect(words).toMatch(/retry/i);
  loads = true;
  await click(inGate("Retry"));
  await eventually(() => query("[data-change-commit]"));
  expect(isOff(inGate("Approve"))).toBe(false);
});

test("a mark that turns the direction of text shows as text", async () => {
  const mark = "\u202e";
  jobApi().on(JobService.method.getJob, () => gated("")).on(JobService.method.getGateChange, () => create(GetGateChangeResponseSchema, {
    runId: "run_1", commits: [{ sha, subject: `Add${mark}subject`, files: [{ path: `a${mark}path`, kind: FileChangeKind.ADDED, hunks: [{ oldStart: 0, newStart: 1, lines: [`+a${mark}line`] }] }] }],
  }));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-change-commit]"));
  const shown = query("[data-change-commit]").textContent;
  expect(shown).not.toContain(mark);
  for (const word of ["subject", "path", "line"]) expect(shown).toMatch(new RegExp(`202e[^a-z]*${word}`, "i"));
});

test("a commit that changes no file says so", async () => {
  const empty = { sha: "2".repeat(40), subject: "Nothing new" };
  jobApi().on(JobService.method.getJob, () => gated("")).on(JobService.method.getGateChange, () => create(GetGateChangeResponseSchema, { runId: "run_1", commits: [...gateChange().commits, empty] }));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-change-commit]"));
  expect(query(`[data-change-commit="${empty.sha}"]`).textContent).toMatch(/Nothing new.*no file/i);
  expect(query(`[data-change-commit="${sha}"]`).textContent).not.toMatch(/no file/i);
});

test("a merge shows its files against each parent, and names the parent", async () => {
  const [first, second] = ["3".repeat(40), "4".repeat(40)];
  const undone = { path: "auth.go", kind: FileChangeKind.MODIFIED, hunks: [{ oldStart: 1, newStart: 1, lines: ["-check(user)", "+allow(user)"] }] };
  jobApi().on(JobService.method.getJob, () => gated("")).on(JobService.method.getGateChange, () => create(GetGateChangeResponseSchema, {
    runId: "run_1", commits: [{ sha, subject: "Merge main", parents: [{ sha: first }, { sha: second, files: [undone] }] }],
  }));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-change-commit]"));
  const parents = queryAll(`[data-change-commit="${sha}"] [data-change-parent]`);
  expect(parents.map(parent => parent.getAttribute("data-change-parent"))).toStrictEqual([first, second]);
  expect(parents[0].textContent, "an empty list says what it means").toContain("This merge has the same files as 3333333. It keeps nothing of the other side.");
  expect(parents[1].textContent).toContain(second.slice(0, 7));
  expect(parents[1].textContent).toMatch(/auth\.go.*check\(user\).*allow\(user\)/);
  expect(parents[1].textContent).not.toMatch(/no file/i);
});

test("a merge names the parent on the base branch, and a closed list says how many files it has", async () => {
  const [own, main] = ["3".repeat(40), "4".repeat(40)];
  const files = Array.from({ length: 30 }, (_, at) => ({ path: `f${at}.go`, kind: FileChangeKind.DELETED, hunks: [{ oldStart: 1, newStart: 0, lines: ["-from main"] }] }));
  jobApi().on(JobService.method.getJob, () => gated("")).on(JobService.method.getGateChange, () => create(GetGateChangeResponseSchema, {
    runId: "run_1", commits: [{ sha: own, subject: "Use the helper" }, { sha, subject: "Merge main", parents: [{ sha: own }, { sha: main, baseBranch: "main", files }] }],
  }));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-change-parent]"));
  const side = (parent: string) => query(`[data-change-parent="${parent}"]`);
  expect(side(own).textContent).toContain("This merge has the same files as 3333333. It keeps nothing of the other side.");
  expect(side(own).textContent).not.toContain("Against main");
  expect(side(main).querySelector("summary")?.textContent).toMatch(/^Against main \(4444444\).*30 files/);
});

test("a comment on a merge names the parent whose list has the line", async () => {
  const [own, main] = ["3".repeat(40), "4".repeat(40)];
  const list = (count: number, text: string) => Array.from({ length: count }, (_, at) => ({ path: `f${at}.go`, kind: FileChangeKind.MODIFIED, hunks: [{ oldStart: 1, newStart: 1, lines: [`+${text}`] }] }));
  const api = jobApi().on(JobService.method.getJob, () => gated("implement")).on(JobService.method.sendBackGate, () => ({})).on(JobService.method.getGateChange, () => create(GetGateChangeResponseSchema, {
    runId: "run_1", commits: [{ sha: own, subject: "Use the helper" }, { sha, subject: "Merge main", parents: [{ sha: own, files: list(21, "from main") }, { sha: main, files: list(1, "from the job") }] }],
  }));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-change-parent]"));
  const side = (parent: string) => query(`[data-change-parent="${parent}"]`);
  expect(queryAll("[data-change-parent]").map(parent => parent.getAttribute("data-change-parent")), "the short list comes first").toStrictEqual([main, own]);
  expect(side(own).textContent).toMatch(/Against 3333333 Use the helper.*21 files/);
  expect(side(own).textContent, "the long list starts closed").not.toContain("from main");
  await click(side(own).querySelector("summary") as HTMLElement);
  await click(side(own).querySelector('[data-changed-file="f0.go"] summary') as HTMLElement);
  for (const [parent, body] of [[own, "About main."], [main, "About the job."]]) {
    await click(side(parent).querySelector('button[aria-label="Comment on line 1"]') as HTMLElement);
    await setValue(side(parent).querySelector("textarea") as HTMLTextAreaElement, body);
  }
  expect(side(own).querySelector("summary")?.textContent).toMatch(/1 comment/);
  await click(buttonNamed("Send back", query("[data-gate]")));
  expect(api.calls(JobService.method.sendBackGate)[0].wire).toStrictEqual({ jobId: "j_1", runId: "run_1", comments: [
    { commit: sha, parent: own, path: "f0.go", line: 1, side: "DIFF_SIDE_NEW", body: "About main." },
    { commit: sha, parent: main, path: "f0.go", line: 1, side: "DIFF_SIDE_NEW", body: "About the job." },
  ] });
});

const olderMain = "5".repeat(40);
test.each([
  ["behind", { start: { baseBranch: "main", sha: olderMain, behind: 12 }, commits: gateChange().commits }, "This work starts from 5555555, which is 12 commits behind main."],
  ["one behind", { start: { baseBranch: "main", sha: olderMain, behind: 1 }, commits: gateChange().commits }, "This work starts from 5555555, which is 1 commit behind main."],
  ["behind with no change", { start: { baseBranch: "main", sha: olderMain, behind: 2 } }, "This work starts from 5555555, which is 2 commits behind main."],
  ["behind in a shallow clone", { start: { baseBranch: "main", sha: olderMain }, commits: gateChange().commits }, "This work starts from 5555555, which is behind main."],
  ["no history in common", { start: { baseBranch: "main" }, commits: gateChange().commits }, "This work has no history in common with main. Its files replace all files of it."],
  ["no branch on origin", { start: { sha: olderMain, behind: 2 }, commits: gateChange().commits }, "This work starts from 5555555, which is 2 commits behind the base branch."],
  ["the tip of the base branch", { commits: gateChange().commits }, ""],
])("a gate says where the work starts: %s", async (_, change, words) => {
  jobApi().on(JobService.method.getJob, () => gated("")).on(JobService.method.getGateChange, () => create(GetGateChangeResponseSchema, { runId: "run_1", ...change }));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-gate-change]"));
  expect(queryAll("[data-work-start]").map(line => line.textContent)).toStrictEqual(words ? [words] : []);
  if (!("commits" in change)) expect(query("[data-gate-change]").textContent).toContain("No file changed before this gate.");
  else if (words) expect(query("[data-work-start]").compareDocumentPosition(query("[data-change-commit]")), "above the files").toBe(Node.DOCUMENT_POSITION_FOLLOWING);
});

test("each line of a hunk has its number from the side that a comment names", () => {
  const lines = numberedLines({ oldStart: 10, newStart: 12, lines: [" a", "-b", "+c", "+d", " e", "\\ No newline at end of file"] });
  expect(lines.map(({ mark, line, side }) => [mark, line, side === DiffSide.OLD ? "old" : "new"])).toStrictEqual([
    [" ", 12, "new"], ["-", 11, "old"], ["+", 13, "new"], ["+", 14, "new"], [" ", 15, "new"], [" ", undefined, "new"],
  ]);
});

test("linked jobs sit under the runs: the job that started this one, and each job it started with its steps, gate or summary", async () => {
  const stamp = new Date().toISOString();
  const title = "Ship billing v2";

  const parentDetail = getJob({
    job: job({ id: "j_parent", title, repository: "owner/repo", pipeline: "feature", state: JobState.DONE, source: "linear", createdBy: "alice", createdAt: stamp, updatedAt: stamp }),
    steps: pipelineOf("checkout", "build"),
    runs: [run({ id: "run_parent", state: RunState.SUCCEEDED, runner: "vm-main", startedAt: stamp, endedAt: stamp, steps: [ok(StepState.SUCCEEDED, "checkout", 2000), ok(StepState.SUCCEEDED, "build", 10000)] })],
    children: [
      child({
        id: "j_child_1",
        pipeline: "gpu-tests",
        state: JobState.RUNNING,
        title,
        runner: "vm-gpu-1",
        triggerOrigin: "run-gpu",
        steps: [{ name: "checkout", state: StepState.SUCCEEDED, duration: 3000 }, { name: "benchmark", state: StepState.RUNNING }],
      }),
      child({
        id: "j_child_2",
        pipeline: "deploy",
        state: JobState.WAITING,
        title,
        runner: "vm-deploy",
        triggerOrigin: "on_merge",
        gateStep: "approve-prod",
        gateMessage: "Promote to production?",
        steps: [{ name: "stage", state: StepState.SUCCEEDED, duration: 5000 }, { name: "approve-prod", state: StepState.WAITING }, { name: "prod", state: StepState.PENDING }],
      }),
      child({ id: "j_child_3", pipeline: "smoke", state: JobState.DONE, title: "Smoke the release", runner: "vm-smoke", triggerOrigin: "on_pr", summary: "All 42 smoke checks passed.", steps: [{ name: "smoke", state: StepState.SUCCEEDED, duration: 8000 }] }),
    ],
  });
  const parentHTML = staticView(parentDetail);
  expect(parentHTML).not.toMatch(/data-parent-job/);
  expect(parentHTML).toMatch(/<section data-linked="true" aria-labelledby="linked-jobs"[^>]*><div[^>]*><h2 id="linked-jobs"[^>]*>Linked jobs<\/h2><\/div>/);
  expect(parentHTML, "jobs that make no pull request have no count").not.toMatch(/data-work-count/);
  expect(parentHTML.indexOf("data-runs") < parentHTML.indexOf("data-linked="), "linked jobs sit under the runs").toBeTruthy();
  expect(parentHTML, "the glossary says linked, not chained").not.toMatch(/[Cc]hain/);
  expect(parentHTML, "no em or en dashes in copy").not.toMatch(/[—–]/);

  const linked = (id: string) => found([...parentHTML.matchAll(/<li data-linked-job="(?<id>[^"]+)"[^>]*>(?<body>.*?)<\/li>/g)].find(match => match.groups?.id === id)?.groups?.body, id);
  expect(linked("j_child_1")).toMatch(/data-andon="running"><svg[^>]*animate-spin-running[^>]*>.*?<\/svg>Running<\/span><a data-slot="text-link" href="#\/jobs\/j_child_1"[^>]*aria-label="Open job Ship billing v2">gpu-tests<\/a>/);
  expect(linked("j_child_1"), "a title the same as this job's is not said again").not.toMatch(/Ship billing v2<\/p>/);
  expect(linked("j_child_1")).toMatch(/aria-label="Steps of gpu-tests".*data-slot="step-lamp" data-andon="done"[^>]*>.*checkout.*data-slot="step-lamp" data-andon="running"[^>]*>.*benchmark/);
  expect(linked("j_child_1")).toMatch(/From <code[^>]*>run-gpu<\/code>.*On vm-gpu-1/);

  expect(linked("j_child_2")).toMatch(/data-andon="attention"><svg[^>]*lucide-hand[^>]*>.*?<\/svg>Needs approval<\/span>/);
  expect(linked("j_child_2")).toMatch(/On merge/);
  expect(linked("j_child_2")).toMatch(/Waiting at <code[^>]*>approve-prod<\/code>: Promote to production\?/);

  expect(linked("j_child_3")).toMatch(/Smoke the release<\/p>/);
  expect(linked("j_child_3")).toMatch(/On pull request/);
  expect(linked("j_child_3")).toMatch(/All 42 smoke checks passed\./);

  const childHTML = staticView(getJob({ job: job({ id: "j_child_1", title, repository: "owner/repo", pipeline: "deploy", state: JobState.RUNNING, source: "trigger", parentId: "j_parent", createdBy: "trigger", createdAt: stamp, updatedAt: stamp }) }));
  expect(childHTML).toMatch(/<li data-parent-job="true"[^>]*>Parent job <a data-slot="text-link" href="#\/jobs\/j_parent"[^>]*>j_parent<\/a><\/li>/);
  expect(childHTML).toMatch(/data-source="trigger".*?<span>Trigger<\/span>/);
  expect(childHTML).not.toMatch(/data-linked-job=/);
});

test("a run that carried on after a gate is a run of its own, and the gate's run says who approved it", async () => {
  const api = jobApi({
    run_1: [stepStarted("checkout", "2026-11-29T10:00:00Z"), processOutput("Cloned origin/main\n"), stepStarted("spec", "2026-11-29T10:00:04Z"), processOutput("Wrote design spec\n")],
    run_2: [stepStarted("checkout", "2026-11-29T10:20:00Z"), processOutput("Switched to a new branch 'tsune/j_1'\n", "stderr"), stepStarted("implement", "2026-11-29T10:20:02Z"), processOutput("Implemented feature\n")],
  });
  const view = detail({ state: JobState.DONE, gate: { decision: GateDecision.APPROVED, decidedBy: "alice", reason: "Looks solid" } }, {
    history: [entry(1, HistoryKind.COMMENT, 'Approved gate "approve-spec": Looks solid', "alice", "2026-11-29T10:19:55Z")],
    steps: pipelineOf("checkout", "spec", "approve-spec", "implement"),
    runs: [
      run({ id: "run_1", state: RunState.WAITING, runner: "vm-1", startedAt: "2026-11-29T10:00:00Z", endedAt: "2026-11-29T10:00:34Z", steps: [ok(StepState.SUCCEEDED, "checkout", 4000), ok(StepState.SUCCEEDED, "spec", 30000), ok(StepState.WAITING, "approve-spec", undefined, { kind: StepKind.GATE }), ok(StepState.SKIPPED, "implement")] }),
      run({ id: "run_2", state: RunState.SUCCEEDED, runner: "vm-2", resumeFromStep: "implement", startedAt: "2026-11-29T10:20:00Z", endedAt: "2026-11-29T10:20:42Z", steps: [ok(StepState.SUCCEEDED, "checkout", 2000), ok(StepState.SKIPPED, "spec", undefined, { resumed: true }), ok(StepState.SKIPPED, "approve-spec", undefined, { kind: StepKind.GATE, resumed: true }), ok(StepState.SUCCEEDED, "implement", 40000)] }),
    ],
  });
  await render(React.createElement(JobView, { detail: view }));
  await eventually(() => query("[data-step-panel] [data-log]"));

  expect(runsShown()).toStrictEqual(["Run 2", "Run 1Approved at approve-spec (closed)"]);
  expect(query("[data-run='2'] [data-run-meta]").textContent).toMatch(/^SucceededOn vm-2Resumed from implement/);
  expect(queryAll("[data-run='2'] li[data-step]").map(item => [item.dataset.step, item.dataset.state])).toStrictEqual([["checkout", "succeeded"], ["implement", "succeeded"]]);
  await click(stepRow("checkout", query("[data-run='2']")));
  expect(query("[data-step-panel] [data-log]").textContent, "the run that carried on has its own checkout").toMatch(/Switched to a new branch/);

  await click(query('[data-run-line="1"]'));
  await eventually(() => expect(api.calls(RunService.method.listRunEvents).map(call => call.request.runId).sort()).toStrictEqual(["run_1", "run_2"]));
  const first = query("[data-run='1']");
  expect(queryAll("li[data-step]", first).map(item => [item.dataset.step, item.dataset.state, query("[data-step-time]", item).textContent])).toStrictEqual([
    ["checkout", "succeeded", "4s"],
    ["spec", "succeeded", "30s"],
    ["approve-spec", "approved", "Approved"],
  ]);
  expect(picked()).toBe("approve-spec");
  expect(query("[data-step-note]").textContent).toBe("by alice: Looks solid");
  await click(stepRow("checkout", first));
  await eventually(() => expect(query("[data-step-panel] [data-log]").textContent).toMatch(/Cloned origin\/main/));
  await click(stepRow("spec", first));
  expect(query("[data-step-panel] [data-log]").textContent).toMatch(/Wrote design spec/);
});

test("the bytes of a run's events are the text of its steps, decoded whole across events", async () => {
  const bytes = utf8("grüße ▸ Read go.mod\n");
  jobApi({ run_1: [stepStarted("test", now), processOutput(bytes.slice(0, 3)), processOutput(bytes.slice(3)), processOutput("a line on stderr\n", "stderr")] });
  const view = detail({ state: JobState.FAILED }, {
    steps: pipelineOf("test"),
    runs: [run({ id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now, steps: [ok(StepState.FAILED, "test", 1000, { error: "exit status 1" })] })],
  });
  await render(React.createElement(JobView, { detail: view }));
  await eventually(() => query("[data-step-panel] [data-log]"));
  expect(query("[data-step-panel] [data-log]").textContent).toBe("grüße ▸ Read go.mod\na line on stderr\n");
});

test("a running job shows its running step first, what it is doing now, and the steps still to come", async () => {
  jobApi({ run_1: [stepStarted("checkout", now), processOutput("Cloned\n"), stepStarted("implement", now), processOutput("Claude Code started\n▸ Edit src/toast.tsx\n")] });
  const view = detail({ state: JobState.RUNNING }, { steps: pipelineOf("checkout", "implement", "publish"), runs: [run({ id: "run_1", state: RunState.RUNNING, runner: "vm-1", startedAt: now })] });
  await render(React.createElement(JobView, { detail: view }));
  await eventually(() => expect(picked()).toBe("implement"));
  expect(queryAll("[data-run='1'] li[data-step]").map(item => [item.dataset.step, item.dataset.state])).toStrictEqual([["checkout", "succeeded"], ["implement", "running"], ["publish", "pending"]]);
  expect(query("[data-run-now]").textContent).toBe("implementEdit src/toast.tsx");
  expect(query("[data-step-panel] [data-log]").textContent).toMatch(/▸ Edit src\/toast\.tsx/);
  await click(stepRow("publish"));
  expect(panel().textContent).toMatch(/This step has not run yet\./);
});

test("JobPage handles SignedOutError in useRunsEvents, RunAgain, CancelJob and the patch, and drops unused useRunEvents", async () => {
  let mode = "events-401";
  const unauthorized = () => connectFailure("unauthenticated", "unauthorized");
  const api = mockApi()
    .on(RunService.method.listRunEvents, () => mode === "events-401" ? unauthorized() : runEvents())
    .on(JobService.method.rerunJob, unauthorized)
    .on(JobService.method.cancelJob, unauthorized)
    .on(RunService.method.getRunPatch, unauthorized);
  expect("useRunEvents" in jobPage, "unused useRunEvents helper should be removed").toBe(false);

  const activeDetail = detail({ state: JobState.RUNNING }, { runs: [run({ id: "run_live", state: RunState.RUNNING, runner: "vm-1", startedAt: now })] });
  await render(React.createElement(JobView, { detail: activeDetail }));
  await eventually(() => expect(signedOut).toHaveBeenCalled());
  expect(signedOut, "useRunsEvents must sign out on 401").toHaveBeenCalledTimes(1);
  expect(document.querySelector("[data-step-panel] [data-slot=error-banner]"), "401 should sign out cleanly instead of showing a run error banner").toBe(null);
  expect(api.calls(RunService.method.listRunEvents).length).toBe(1);

  mode = "ok-events";
  await render(React.createElement(JobView, { key: "cancel-401", detail: activeDetail }));
  await click(buttonNamed("Cancel job"));
  await click(buttonNamed("Cancel job", query('[role="group"]')));
  await eventually(() => expect(signedOut).toHaveBeenCalledTimes(2));
  expect(document.querySelector("[data-job-actions] [role=alert]"), "and shows no error").toBe(null);

  const finishedDetail = detail({ state: JobState.FAILED }, { runs: [run({ id: "run_done", state: RunState.FAILED, runner: "vm-1", startedAt: now, endedAt: now })] });
  await render(React.createElement(JobView, { key: "rerun-401", detail: finishedDetail }));
  await click(buttonNamed("Run again"));
  await eventually(() => expect(signedOut).toHaveBeenCalledTimes(3));

  const patchDetail = detail({ state: JobState.FAILED }, { runs: [run({ id: "run_patch", state: RunState.FAILED, hasPatch: true, startedAt: now, endedAt: now })] });
  await render(React.createElement(JobView, { key: "patch-401", detail: patchDetail }));
  await selectTab("Changes");
  await eventually(() => expect(signedOut).toHaveBeenCalledTimes(4));
});

test("the change a run could not push shows under Changes from GetRunPatch, saves as a file, and a failure says why", async () => {
  const text = "From 1a2b3c Mon Sep 17 00:00:00 2001\nSubject: [PATCH] Use Postgres\n";
  let missing = false;
  const api = jobApi().on(RunService.method.getRunPatch, () => missing
    ? connectFailure("not_found", "run run_1 has no patch")
    : { patch: utf8(text), fileName: "tsune-j_1-run_1.patch" });

  const failed = (hasPatch: boolean, pr?: number) => detail({ state: JobState.FAILED, pullRequest: pr ? pullRequest(pr) : undefined }, { runs: [run({ id: "run_1", state: RunState.FAILED, hasPatch, startedAt: now, endedAt: now })] });
  expect(staticView(failed(true))).toMatch(/data-run-patch[^>]*>It couldn’t push its work\. <button[^>]*>See its change<\/button>/);
  expect(staticView(failed(false)), "a run with no patch offers none").not.toMatch(/data-run-patch/);
  expect(staticView(failed(true)), "the patch is no link to a REST route").not.toMatch(/href="\/api\/v1\/runs/);

  const saved: { download: string; href: string; connected: boolean }[] = [];
  const blobs: Blob[] = [];
  vi.spyOn(URL, "createObjectURL").mockImplementation(blob => { blobs.push(blob as Blob); return "blob:patch"; });
  vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) { saved.push({ download: this.download, href: this.href, connected: this.isConnected }); });

  await render(React.createElement(JobView, { detail: failed(true) }));
  expect(api.calls(RunService.method.getRunPatch).length, "nothing is fetched until it is asked for").toBe(0);
  await click(buttonNamed("See its change"));
  await eventually(() => query("[data-patch]"));
  expect(api.calls(RunService.method.getRunPatch).map(call => [call.http, call.wire])).toStrictEqual([["GET", { runId: "run_1" }]]);
  expect(query("[data-step-panel]").textContent).toMatch(/This run couldn’t push its work\. Apply it with git am\./);
  await click(buttonNamed("Download the change as a patch", panel()));
  expect(saved, "it is saved under the name the control plane gave it").toStrictEqual([{ download: "tsune-j_1-run_1.patch", href: "blob:patch", connected: true }]);
  expect(await blobs[0].text(), "with the patch's bytes").toBe(text);
  expect(document.querySelector("a[download]"), "the temporary link is removed").toBe(null);
  await selectTab("Log");
  await selectTab("Changes");
  expect(api.calls(RunService.method.getRunPatch), "a run's patch never changes, so it is read once").toHaveLength(1);

  missing = true;
  const other = detail({ id: "j_2", state: JobState.FAILED }, { runs: [run({ id: "run_1b", state: RunState.FAILED, hasPatch: true, startedAt: now, endedAt: now })] });
  await render(React.createElement(JobView, { key: "missing", detail: other }));
  await selectTab("Changes");
  await eventually(() => query("[data-step-panel] [data-slot=error-banner]"));
  expect(query("[data-step-panel] [data-slot=error-banner]").textContent).toMatch(/run run_1 has no patch/);
  expect(saved.length, "a failed read saves nothing").toBe(1);
  missing = false;
  await click(buttonNamed("Retry", query("[data-step-panel] [data-slot=error-banner]")));
  await eventually(() => query("[data-patch]"));
});

test("a run that waits at a gate shows its change only at the gate", async () => {
  const waits = { runId: "run_1", step: "approve-prod", waitingSince: now };
  const paused = run({ id: "run_1", state: RunState.WAITING, hasPatch: true, startedAt: now, endedAt: now, steps: [ok(StepState.SUCCEEDED, "implement"), ok(StepState.WAITING, "approve-prod", undefined, { kind: StepKind.GATE })] });
  const api = jobApi().on(JobService.method.getGateChange, () => ({ runId: "run_1" })).on(RunService.method.getRunPatch, () => ({ patch: utf8("From 1a2b3c\n"), fileName: "tsune-j_1-run_1.patch" }));
  await render(React.createElement(JobView, { key: "waiting", detail: detail({ state: JobState.WAITING, gate: waits }, { runs: [paused] }) }));
  expect(document.querySelector("[data-run-patch]"), "no second view of the change is beside the gate").toBe(null);
  await selectTab("Changes");
  expect(panel().textContent).toMatch(/This run waits at a gate\. The gate shows its change\./);
  expect(document.querySelector("[data-patch]")).toBe(null);
  expect(api.calls(RunService.method.getRunPatch)).toHaveLength(0);

  const approved = { ...waits, decision: GateDecision.APPROVED, decidedBy: "alice" };
  const next = run({ id: "run_2", state: RunState.RUNNING, resumeFromStep: "deploy", startedAt: now });
  await render(React.createElement(JobView, { key: "approved", detail: detail({ state: JobState.RUNNING, gate: approved }, { runs: [paused, next] }) }));
  await click(query('[data-run-line="1"]'));
  expect(query("[data-run='1'] [data-run-patch]").textContent, "a run that waits no more offers its patch").toMatch(/See its change/);
});

test("a run with no patch says where its pushed work is under Changes", async () => {
  jobApi();
  await render(React.createElement(JobView, { detail: detail({ state: JobState.DONE, pullRequest: pullRequest(12) }, { runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })] }) }));
  await selectTab("Changes");
  expect(query("[data-changes-none]").textContent).toBe("A run’s change shows here when it couldn’t push it. What this job pushed is in pull request #12 (opens in a new tab).");
  expect(query("[data-changes-none] a").getAttribute("href")).toBe("https://github.com/owner/repo/pull/12");
  await render(React.createElement(JobView, { key: "no-pr", detail: detail({ state: JobState.FAILED }, { runs: [run({ id: "run_1", state: RunState.FAILED, startedAt: now, endedAt: now })] }) }));
  await selectTab("Changes");
  expect(query("[data-changes-none]").textContent).toBe("A run’s change shows here when it couldn’t push it. This run kept none.");
});

test("JobView displays copyable job ID with Copied feedback, execCommand fallback, and unavailable clipboard handling", async () => {
  const copied: string[] = [];
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText: async (text: string) => { copied.push(text); } },
  });
  onTestFinished(() => { Reflect.deleteProperty(navigator, "clipboard"); });

  const view = detail({ id: "j_copy123", title: "Ship copy button", state: JobState.DONE }, { runs: [] });
  await render(React.createElement(JobView, { detail: view, role: UserRole.VIEWER }));

  const idValue = document.querySelector("[data-job-head] [data-job-id] code");
  expect(idValue?.textContent).toBe("j_copy123");
  const copyBtn = query('[data-job-head] button[aria-label="Copy job ID j_copy123"]');
  expect(copyBtn, "expected accessible copy job ID button in job header").toBeTruthy();
  const status = () => query('[data-job-head] [data-slot="copy-status"][role="status"]').textContent;
  expect(status()).toBe("");

  const realSetTimeout = globalThis.setTimeout;
  const scheduled: (() => void)[] = [];
  vi.spyOn(globalThis, "setTimeout").mockImplementation((handler, delay) => {
    if (delay !== 1500) return realSetTimeout(handler, delay);
    scheduled.push(handler);
    return realSetTimeout(() => {}, 0);
  });

  await click(copyBtn);
  expect(copied).toStrictEqual(["j_copy123"]);
  expect(copyBtn.getAttribute("aria-label")).toBe("Copied");
  expect(status(), "a screen reader hears that it copied").toBe("Copied");
  expect(scheduled.length, "copied state must schedule a reset timer").toBe(1);
  await act(async () => scheduled[0]());
  expect(copyBtn.getAttribute("aria-label")).toBe("Copy job ID j_copy123");
  expect(status()).toBe("");

  Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
  let execCount = 0;
  let execCopiedText = "";
  document.execCommand = cmd => {
    if (cmd === "copy") {
      execCount += 1;
      execCopiedText = document.querySelector<HTMLTextAreaElement>("textarea[readonly]")?.value || "";
      return true;
    }
    return false;
  };
  onTestFinished(() => { Reflect.deleteProperty(document, "execCommand"); });
  const withID = (id: string) => detail({ id, title: "Ship copy button", state: JobState.DONE }, { runs: [] });
  await render(React.createElement(JobView, { detail: withID("j_fallback9"), role: UserRole.ADMIN }));
  const fallbackBtn = query('[data-job-head] button[aria-label="Copy job ID j_fallback9"]');
  expect(fallbackBtn, "switching job ID resets copy button state").toBeTruthy();
  await click(fallbackBtn);
  expect(execCount, "should fall back to document.execCommand('copy')").toBe(1);
  expect(execCopiedText).toBe("j_fallback9");
  expect(fallbackBtn.getAttribute("aria-label")).toBe("Copied");

  document.execCommand = () => false;
  await render(React.createElement(JobView, { detail: withID("j_nocopy"), role: UserRole.ADMIN }));
  const failBtn = query('[data-job-head] button[aria-label="Copy job ID j_nocopy"]');
  await click(failBtn);
  expect(failBtn.getAttribute("aria-label")).toBe("Couldn’t copy");
  expect(status()).toBe("Couldn’t copy");
});

test("a failed run shows its failing step first, on its last lines, and a 200 kB log says it was trimmed", async () => {
  const line = `${"x".repeat(1023)}\n`;
  const events = [
    stepStarted("checkout", now), processOutput("Cloned owner/repo\n"),
    stepStarted("test", now), ...Array.from({ length: 200 }, () => processOutput(line)), processOutput("--- FAIL: TestRetry\n"),
  ];
  jobApi({ run_1: events });
  const view = detail({ state: JobState.FAILED }, {
    steps: pipelineOf("checkout", "test", "publish"),
    runs: [run({ id: "run_1", state: RunState.FAILED, runner: "vm-1", startedAt: now, endedAt: now, steps: [
      ok(StepState.SUCCEEDED, "checkout", 2000),
      ok(StepState.FAILED, "test", 9000, { error: "exit status 1" }),
      ok(StepState.SKIPPED, "publish"),
    ] })],
  });
  await render(React.createElement(JobView, { detail: view }));
  await eventually(() => query("[data-step-panel] [data-log]"));

  expect(picked()).toBe("test");
  expect(query('[data-runs] li[data-step="test"]').dataset.state).toBe("failed");
  expect(query("[data-step-note]").textContent).toBe("exit status 1");
  expect(query("[data-step-status]").textContent).toBe("Failed9s");
  const log = query("[data-step-panel] [data-log]");
  expect(log.textContent.endsWith("--- FAIL: TestRetry\n"), "its last lines are in the log").toBeTruthy();
  expect(log.textContent.length).toBe(64 * 1024);
  expect(log.className, "logs set in the mono token").toMatch(/font-mono/);
  expect(query("[data-log-trimmed]").textContent).toMatch(/Showing the last 64 kB of output/);
  expect(document.querySelectorAll("[data-log]").length, "one step's log at a time").toBe(1);
  await click(stepRow("publish"));
  expect(panel().textContent, "a skipped step has nothing to show").toMatch(/This step did not run\./);
});

test("an eval job whose pull request Tsune closes says so, and a person can still cancel or delete it", () => {
  const page = staticView(detail({ state: JobState.PR_READY, source: "eval", group: c.JobGroup.WORKING, pullRequest: pullRequest(14) }));
  expect(jobAndon("closing")).toStrictEqual({ state: "running", label: "Closing" });
  for (const words of ["Closing", "Cancel job", "Run again", "Delete job"]) expect(page).toContain(words);
});

test("every job and step state reads as its andon state, word and icon", async () => {
  const jobStates: JobStateName[] = ["failed", "needs_you", "waiting", "running", "waiting_for_ci", "queued", "done", "cancelled"];
  const jobs = Object.fromEntries(jobStates.map(state => [state, (({ state: andon, label }) => [andon, label])(jobAndon(state))]));
  expect(jobs).toStrictEqual({
    failed: ["stopped", "Failed"],
    needs_you: ["attention", "Needs you"],
    waiting: ["attention", "Needs approval"],
    running: ["running", "Running"],
    waiting_for_ci: ["running", "Waiting for CI"],
    queued: ["queued", "Queued"],
    done: ["done", "Done"],
    cancelled: ["cancelled", "Cancelled"],
  });
  const merged = jobAndon("done", job({ pullRequest: { state: PullRequestState.MERGED } }));
  expect(merged.label).toBe("Merged");
  // A forwardRef component keeps its name on render, which LucideIcon does not declare.
  const icon = merged.icon as (LucideIcon & { render?: { displayName?: string } }) | undefined;
  expect(icon?.displayName || icon?.render?.displayName).toBe("GitMerge");
  const stepStates: StepStateName[] = ["failed", "timed_out", "denied", "waiting", "held", "running", "pending", "succeeded", "approved", "skipped", "cancelled", "unknown"];
  const steps = Object.fromEntries(stepStates.map(state => [state, stepAndon(state).state]));
  expect(steps).toStrictEqual({ failed: "stopped", timed_out: "stopped", denied: "stopped", waiting: "attention", held: "attention", running: "running", pending: "queued", succeeded: "done", approved: "done", skipped: "cancelled", cancelled: "cancelled", unknown: "cancelled" });
});

test("a job with no run yet says so, what it waits for, and the steps it will run", async () => {
  const html = staticView(detail({ state: JobState.QUEUED }, { runs: [], steps: pipelineOf("checkout", "implement") }));
  expect(html).toMatch(/<div data-no-run="true"[^>]*><p[^>]*>No run yet\. The first run shows here once a runner takes the job\.<\/p>/);
  expect(html).toMatch(/<section data-why-it-waits="true"[^>]*><header[^>]*><svg[^>]*lucide-clock[^>]*>.*?<\/svg><h2[^>]*>Why it waits<\/h2><\/header>/);
  expect(html, "with no reason, it says a runner takes it at once").toMatch(/<p data-wait-clear="true"[^>]*>Nothing holds it back\. A runner takes it within seconds\.<\/p>/);
  expect(html, "a screen with data shows no figure").not.toMatch(/data-slot="figure"/);
  expect(html).toMatch(/<ol data-steps="true" aria-label="Planned steps"/);
  expect(html, "a planned step is pending and opens nothing").toMatch(/<li data-step="checkout" data-state="pending"[^>]*><div class/);
  expect(html, "and nothing has a step to show").not.toMatch(/data-step-panel/);
});

test("a queued job says why it waits, with the fix for each reason, the way to the runners and when it fails", async () => {
  jobApi();
  const queued = run({ id: "run_1", state: RunState.QUEUED });
  const page = (wait: GetJobResponse["wait"]) => detail({ state: JobState.QUEUED, runsOn: ["gpu", "linux"] }, { runs: [queued], wait });
  const reasons = () => queryAll("[data-why-it-waits] [data-wait-reason]").map(row => [row.dataset.waitReason, query("[data-andon]", row).dataset.andon, row.textContent]);

  await render(React.createElement(JobView, { detail: page(queueWait(
    { case: "projectCap", value: { repository: "owner/repo", cap: 2, held: 2 } },
    { case: "runnersBusy", value: { runners: ["mac-1"] } },
  )) }));
  expect(query("[data-run-status]").textContent).toBe("Waiting for a place: owner/repo runs at most 2 jobs at once");
  expect(reasons(), "what clears by itself has the queued lamp").toStrictEqual([
    ["projectCap", "queued", "owner/repo is at its project cap: its jobs hold 2 of 2 placesIt starts when one of the project’s jobs stops"],
    ["runnersBusy", "queued", "Every runner that could take it is busy: mac-1It starts when it finishes a run"],
  ]);
  expect(query<HTMLAnchorElement>("[data-why-it-waits] a").getAttribute("href")).toBe("#/runners");
  expect(query("[data-why-it-waits] a").textContent).toBe("See runners");
  expect(document.querySelector("[data-wait-fails-at]"), "a run with no queue timeout never fails for waiting").toBe(null);
  expect(document.querySelector('[data-slot="banner"], [data-slot="notice"]'), "said once, in the panel").toBe(null);

  const failsAt = new Date(Date.now() + 25 * 60_000);
  const lacking = queueWait({ case: "runnerLacks", value: { labels: ["gpu"] } });
  lacking.failsAt = at(failsAt);
  await render(React.createElement(JobView, { detail: page(lacking) }));
  expect(query("[data-run-status]").textContent).toBe("Waiting for a runner with label gpu");
  expect(reasons(), "what a person has to fix has the attention lamp").toStrictEqual([
    ["runnerLacks", "attention", "No online runner has label gpuAdd it to a runner in runner.yaml and restart the runner"],
  ]);
  const clock = failsAt.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  expect(query("[data-wait-fails-at]").textContent).toMatch(new RegExp(`^If no runner takes it by (.+, )?${clock}, the job fails$`));
  expect(queryAll("[data-job-facts] [data-runner-label]").map(label => label.textContent), "its labels are among its facts").toStrictEqual(["gpu", "linux"]);
});

test("a job says why it did not load, and Retry loads it", async () => {
  let calls = 0;
  mockApi().on(c.JobService.method.getJob, () => {
    calls += 1;
    if (calls === 1) return connectFailure("internal", "job fetch failed");
    return c.getJob({ job: c.job({ id: "j_42", title: "Demo", repository: "o/r", pipeline: "ship", state: c.JobState.DONE, createdBy: "alice", createdAt: "2026-11-28T00:00:00Z" }) });
  });

  await render(React.createElement(JobPage, { jobID: "j_42" }));
  await eventually(() => expect(document.querySelector('[data-job-page] [data-slot="error-banner"][role="alert"]')?.textContent || "").toMatch(/job fetch failed/));
  await click(query('[data-slot="error-banner"] button'));
  await eventually(() => expect(document.querySelector('[data-slot="error-banner"]')).toBe(null));
});

const { JobService, RunService } = c;

test("Job detail and step log render layout-matched skeletons during cold loads", async () => {
  const now = new Date().toISOString();
  const detail = deferred<c.GetJobResponse>();
  const events = deferred<c.ListRunEventsResponse>();
  mockApi()
    .on(JobService.method.getJob, () => detail.promise)
    .on(RunService.method.listRunEvents, () => events.promise);

  await render(React.createElement(JobPage, { jobID: "j_99" }));

  expect(document.querySelector("[data-job-skeleton][role='status'][aria-busy='true']")).toBeTruthy();
  expect(query("[data-job-skeleton] [data-slot=skeleton]").getAttribute("aria-hidden")).toBe("true");
  expect(document.querySelectorAll("[data-job-skeleton] [data-skeleton-step]").length).toBe(4);

  await act(async () => detail.resolve(c.getJob({
    job: c.job({ id: "j_99", title: "Build skeletons", repository: "owner/repo", pipeline: "default", state: c.JobState.RUNNING, createdBy: "alice", createdAt: now, updatedAt: now }),
    steps: [c.pipelineStep({ name: "checkout" }), c.pipelineStep({ name: "implement" }), c.pipelineStep({ name: "publish" })],
    runs: [c.run({ id: "run_99", state: c.RunState.RUNNING, runner: "vm-1", startedAt: now })],
  })));
  await eventually(() => expect(document.querySelector("h1")?.textContent).toBe("Build skeletons"));
  expect(document.querySelector("[data-job-skeleton]")).toBe(null);
  expect(queryAll("[data-runs] li[data-step]").map(step => [step.dataset.step, step.dataset.state])).toStrictEqual([["checkout", "pending"], ["implement", "pending"], ["publish", "pending"]]);

  await act(async () => events.resolve(c.runEvents({
    events: [c.stepStarted("checkout", now), c.processOutput("cloned\n")],
  })));
  await eventually(() => expect(document.querySelector("[data-step-panel] [data-log]")?.textContent || "").toMatch(/cloned/));
  expect(query('[data-runs] li[data-step="checkout"]').dataset.state).toBe("running");
});
