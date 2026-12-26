import { expect, test } from "vitest";
import { automation, figures, GateDecision, getJob, HistoryKind, job, JobGroup, JobListView, JobState, knownHarnesses, me as meMessage, pipelineStep, PullRequestState, queueWait, run, runner, runnerJob, RunState, setupPage, stats, StepKind, StepState, UserRole } from "@/testing/fixtures";
import { detailIds, fleetFigures, headline, homeJobs, homeSections, lampsOf, lineRequest, shownRows, upNext, weekFigures, handsFreeMerges } from "./home";
import { inboxItems } from "@/shared/inbox";
import { setupProblems } from "@/shared/setup";

const now = Date.parse("2026-06-01T12:00:00Z");

const me = meMessage({ user: { githubLogin: "maya" } });

const line = [
  job({ id: "j_queued_old", state: JobState.QUEUED, createdAt: "2026-06-01T10:00:00Z" }),
  job({ id: "j_ci", state: JobState.PR_READY, createdAt: "2026-06-01T09:00:00Z", pullRequest: { number: 2056, waitsForChecks: true } }),
  job({ id: "j_held", state: JobState.PR_READY, createdAt: "2026-06-01T08:00:00Z", pullRequest: { number: 1287 } }),
  job({ id: "j_running_new", state: JobState.RUNNING, createdAt: "2026-06-01T11:30:00Z" }),
  job({ id: "j_queued_new", state: JobState.QUEUED, createdAt: "2026-06-01T11:00:00Z" }),
  job({ id: "j_running_old", state: JobState.RUNNING, createdAt: "2026-06-01T07:00:00Z" }),
  job({ id: "j_merged_today", state: JobState.DONE, updatedAt: "2026-06-01T11:50:00Z", pullRequest: { number: 2041, state: PullRequestState.MERGED, stateChangedAt: "2026-06-01T09:14:00Z" } }),
  job({ id: "j_done_today", state: JobState.DONE, updatedAt: "2026-06-01T10:30:00Z" }),
  job({ id: "j_merged_yesterday", state: JobState.DONE, updatedAt: "2026-06-01T10:00:00Z", pullRequest: { number: 1283, state: PullRequestState.MERGED, stateChangedAt: "2026-05-31T10:00:00Z" } }),
];

test("Home reads every job on the line, uncapped, and the jobs that ended well last", () => {
  expect(lineRequest).toStrictEqual({ view: JobListView.BOARD, states: [JobState.QUEUED, JobState.RUNNING, JobState.PR_READY, JobState.DONE], doneLimit: 50 });
});

test("the line runs from the jobs a runner holds, to those waiting for CI, to those waiting for a runner, the oldest first", () => {
  const { onTheLine } = homeJobs({ line, now });
  expect(onTheLine.rows.map(item => item.job.id), "a pull request held for a person is in Needs you, not on the line").toStrictEqual(["j_running_old", "j_running_new", "j_ci", "j_queued_old", "j_queued_new"]);
  expect(onTheLine.total).toBe(5);
});

test("a job that the server says needs a person is not on the line, because Needs you has it", () => {
  const asks = job({ id: "j_asks", state: JobState.PR_READY, group: JobGroup.NEEDS_PERSON, pullRequest: { number: 7, waitsForChecks: true } });
  const { onTheLine } = homeJobs({ line: [...line, asks], now });
  expect(onTheLine.rows.map(item => item.job.id)).toStrictEqual(["j_running_old", "j_running_new", "j_ci", "j_queued_old", "j_queued_new"]);
  expect(onTheLine.total).toBe(5);
});

test("an eval job whose pull request Tsune closes is on the line, before the jobs that wait for a runner", () => {
  const replay = job({ id: "j_replay", state: JobState.PR_READY, source: "eval", group: JobGroup.WORKING, pullRequest: { number: 9 } });
  const jobs = homeJobs({ line: [...line, replay], now });
  expect(jobs.onTheLine.rows.map(item => [item.job.id, item.state]).slice(2, 5)).toStrictEqual([["j_ci", "waiting_for_ci"], ["j_replay", "closing"], ["j_queued_old", "queued"]]);
  expect(homeSections(jobs).onTheLine.rows[3].doing).toStrictEqual({ kind: "closes", pullRequest: 9 });
});

test("a job in a state that this web app does not know is not on the line", () => {
  const unknown = job({ id: "j_unknown", state: 99 as JobState, group: JobGroup.WORKING });
  expect(homeJobs({ line: [unknown], now }).onTheLine.total).toBe(0);
});

test("shipped today is what ended well on today's date, by when its pull request merged, the newest first", () => {
  const { shippedToday } = homeJobs({ line, now });
  expect(shippedToday.rows.map(item => item.id), "a job merged yesterday and touched today did not ship today").toStrictEqual(["j_done_today", "j_merged_today"]);
});

test("a long line lists the first jobs and still counts them all", () => {
  const many = Array.from({ length: shownRows + 3 }, (_, index) => job({ id: `j_${index}`, state: JobState.QUEUED, createdAt: new Date(now - (100 - index) * 60_000).toISOString() }));
  const { onTheLine } = homeJobs({ line: many, now });
  expect(onTheLine.rows).toHaveLength(shownRows);
  expect(onTheLine.rows[0].job.id, "the job that has waited longest").toBe("j_0");
  expect(onTheLine.total).toBe(shownRows + 3);
});

test("Needs you is the inbox, and Home reads the runs of each failure, each job on the line and each job it shipped", () => {
  const inbox = inboxItems([
    job({ id: "j_gate", state: JobState.WAITING, gate: { step: "approve", waitingSince: "2026-06-01T11:00:00Z" } }),
    job({ id: "j_failed", state: JobState.FAILED, createdBy: "maya", updatedAt: "2026-06-01T11:00:00Z" }),
    line[2],
  ], { me, role: UserRole.ADMIN });
  const jobs = homeJobs({ inbox, line, now });
  expect(jobs.needsYou.map(item => [item.kind, item.job.id])).toStrictEqual([["gate", "j_gate"], ["hold", "j_held"], ["failed", "j_failed"]]);
  expect(detailIds(jobs)).toStrictEqual(["j_failed", "j_running_old", "j_running_new", "j_ci", "j_queued_old", "j_queued_new", "j_done_today", "j_merged_today"]);
});

test("each setup check that found a problem waits on the person before any job, and a feature that is only off does not", () => {
  const setup = setupProblems(setupPage({ checks: [
    { name: "GitHub", ok: true, required: true },
    { name: "Runner", ok: false, required: true, detail: "No runner has connected yet." },
    { name: "Linear", ok: false, required: false, detail: "Off. This is optional." },
    { name: "Agents", ok: false, required: false, warning: true, detail: "No online runner can run these pipelines." },
  ] }));
  const inbox = inboxItems([job({ id: "j_gate", state: JobState.WAITING, gate: { step: "approve" } })], { me, role: UserRole.ADMIN });
  const jobs = homeJobs({ setup, inbox, now });
  const { needsYou } = homeSections(jobs);
  expect(needsYou.map(row => row.kind === "setup" ? `setup ${row.check.name}` : `${row.kind} ${row.job.id}`)).toStrictEqual(["setup Runner", "setup Agents", "gate j_gate"]);
  expect(detailIds(jobs), "a setup problem has no job to read").toStrictEqual([]);
});

const planned = ["checkout", "implement", "publish", "merge-gate", "merge"].map(name => pipelineStep({ name }));

test("a running job's lamps light the step its runner is on, with the steps before it passed and the rest dark", () => {
  const detail = getJob({ job: job({ id: "j_1", state: JobState.RUNNING }), steps: planned, runs: [run({ id: "r_1", state: RunState.RUNNING })] });
  const holding = runnerJob({ jobId: "j_1", step: "implement" });
  expect(lampsOf(detail, holding)).toStrictEqual([
    { name: "checkout", state: "done" },
    { name: "implement", state: "running" },
    { name: "publish", state: "queued" },
    { name: "merge-gate", state: "queued" },
    { name: "merge", state: "queued" },
  ]);
  expect(lampsOf(detail).map(lamp => lamp.state), "before a runner reports a step, every step is still to run").toStrictEqual(["queued", "queued", "queued", "queued", "queued"]);
});

test("a job resumed after a gate keeps the steps its first run passed, and lights the gate approved", () => {
  const steps = ["checkout", "implement", "approve", "publish"].map(name => pipelineStep({ name }));
  const detail = getJob({
    job: job({ id: "j_1", state: JobState.RUNNING, gate: { step: "approve", decision: GateDecision.APPROVED } }),
    steps,
    runs: [
      run({ id: "r_1", state: RunState.WAITING, steps: [{ name: "checkout" }, { name: "implement" }, { name: "approve", kind: StepKind.GATE, state: StepState.WAITING }] }),
      run({ id: "r_2", state: RunState.RUNNING, resumeFromStep: "publish" }),
    ],
  });
  expect(lampsOf(detail, runnerJob({ jobId: "j_1", step: "publish" })).map(lamp => [lamp.name, lamp.state])).toStrictEqual([
    ["checkout", "done"], ["implement", "done"], ["approve", "done"], ["publish", "running"],
  ]);
});

test("each row says what its job is doing, where it failed and what it cost", () => {
  const failedJob = job({ id: "j_failed", state: JobState.FAILED, createdBy: "maya", updatedAt: "2026-06-01T11:00:00Z" });
  const inbox = inboxItems([failedJob], { me, role: UserRole.ADMIN });
  const jobs = homeJobs({ inbox, line, now });
  const details = new Map([
    ["j_failed", getJob({ job: failedJob, runs: [run({ state: RunState.FAILED, failedStep: "test", steps: [{ name: "checkout" }, { name: "test", state: StepState.FAILED, error: "2 of 214 tests failed\nin internal/invoices" }] })] })],
    ["j_queued_old", getJob({ job: line[0], wait: queueWait({ case: "runnerLacks", value: { harnesses: ["codex"] } }) })],
    ["j_merged_today", getJob({ job: line[6], figures: figures({ costUsd: 1.7, elapsed: 586_900 }) })],
    ["j_done_today", getJob({ job: line[7], figures: figures({ tokens: 232_400n }) })],
  ]);
  const running = new Map([["j_running_old", runnerJob({ jobId: "j_running_old", step: "implement", stepStartedAt: "2026-06-01T11:47:00Z", agents: [{ name: "implement", options: { harness: "claude", model: "opus" } }] })]]);
  const { needsYou, onTheLine, shippedToday } = homeSections(jobs, { details, loading: new Set(["j_running_new"]), running, harnesses: knownHarnesses });

  expect(needsYou[0]).toMatchObject({ kind: "failed", failure: { step: "test", reason: "2 of 214 tests failed" }, loading: false });
  const doing = Object.fromEntries(onTheLine.rows.map(row => [row.job.id, row.doing]));
  expect(doing.j_running_old).toMatchObject({ kind: "step", step: "implement", agents: [{ options: { harness: "claude", model: "opus" } }] });
  expect(doing.j_running_new, "a job no runner reports yet says nothing it does not know").toBe(undefined);
  expect(doing.j_ci).toStrictEqual({ kind: "checks", pullRequest: 2056 });
  expect(doing.j_queued_old).toStrictEqual({ kind: "waiting", reason: "Waiting for a runner with Codex" });
  expect(doing.j_queued_new, "before its runs are read, a queued job waits for any runner").toStrictEqual({ kind: "waiting", reason: "Waiting for a runner" });
  expect(onTheLine.rows.find(row => row.job.id === "j_running_new")).toMatchObject({ loading: true, lamps: undefined });
  expect(shippedToday.rows.map(row => [row.job.id, row.elapsed, row.spend])).toStrictEqual([["j_done_today", "", "232k tokens"], ["j_merged_today", "9m 46s", "$1.70"]]);
});

test("a queued job held back by its project's cap says so", () => {
  const capped = job({ id: "j_capped", state: JobState.QUEUED, repository: "acme/api" });
  const detail = getJob({ job: capped, wait: queueWait({ case: "projectCap", value: { repository: "acme/api", cap: 2, held: 2 } }) });
  const { onTheLine } = homeSections(homeJobs({ line: [capped], now }), { details: new Map([["j_capped", detail]]) });
  expect(onTheLine.rows[0].doing).toStrictEqual({ kind: "waiting", reason: "Waiting for a place: acme/api runs at most 2 jobs at once" });
});

test("a failure without a failed step says what Tsune said about it", () => {
  const failedJob = job({ id: "j_1", state: JobState.FAILED, createdBy: "maya", updatedAt: "2026-06-01T11:00:00Z" });
  const detail = getJob({ job: failedJob, history: [{ kind: HistoryKind.MESSAGE, body: "No runner took the job within 24h" }] });
  const { needsYou } = homeSections(homeJobs({ inbox: inboxItems([failedJob], { me, role: UserRole.ADMIN }), now }), { details: new Map([["j_1", detail]]) });
  expect(needsYou[0]).toMatchObject({ failure: { step: "", reason: "No runner took the job within 24h" } });
});

test("the headline counts the jobs and setup problems that need the person, and the jobs on the line", () => {
  expect(headline(3, 4)).toBe("3 jobs need you, 4 are on the line");
  expect(headline(1, 1)).toBe("1 job needs you, 1 is on the line");
  expect(headline(2, 0)).toBe("2 jobs need you, none are on the line");
  expect(headline(0, 4)).toBe("4 jobs on the line, none need you");
  expect(headline(0, 1)).toBe("1 job on the line, none need you");
  expect(headline(0, 0)).toBe("No jobs on the line, none need you");
  expect(headline(0, 0, 3)).toBe("3 setup problems need you, no jobs are on the line");
  expect(headline(0, 1, 1)).toBe("1 setup problem needs you, 1 job is on the line");
  expect(headline(2, 4, 1)).toBe("2 jobs and 1 setup problem need you, 4 are on the line");
});

test("with more in the inbox than Home shows, the headline does not claim to know how many jobs need the person", () => {
  expect(headline(200, 4, 0, true)).toBe("At least 200 jobs need you, 4 are on the line");
  expect(headline(0, 4, 0, true)).toBe("4 jobs on the line");
  expect(headline(0, 4, 1, true)).toBe("1 setup problem needs you, 4 jobs are on the line");
});

test("the fleet says how many runners hold a job, of how many, and which stopped answering", () => {
  const seen = new Date(now - 5_000).toISOString();
  const runners = [
    runner({ name: "build-01", lastContact: seen, online: true, jobs: [{ jobId: "j_1" }] }),
    runner({ name: "build-02", lastContact: seen, online: true }),
    runner({ name: "gpu-01", lastContact: "2026-05-30T17:48:12Z" }),
  ];
  expect(fleetFigures(runners)).toStrictEqual({ busy: 1, total: 3, notResponding: ["gpu-01"] });
});

test("the week is merges without a person, success rate, median time to merge and spend", () => {
  const week = stats({ successRate: 0.86, costUsd: 312, hasCost: true, cycle: { merged: 10, reviewed: 3, toMerge: { median: 38 * 60_000 } } });
  expect(weekFigures(week)).toStrictEqual({ handsFree: "70%", successRate: "86%", timeToMerge: "38m 0s", spend: "$312.00" });
  expect(weekFigures(stats()), "a week with nothing in it says so instead of zero").toStrictEqual({ handsFree: "None yet", successRate: "None yet", timeToMerge: "None yet", spend: "None yet" });
});

test("up next is the automations a schedule starts soonest, and none that only run by hand", () => {
  const automations = [
    automation({ name: "weekly-deps", nextDue: "2026-06-08T09:00:00Z" }),
    automation({ name: "by-hand" }),
    automation({ name: "nightly-e2e", nextDue: "2026-06-02T02:00:00Z" }),
    automation({ name: "triage", nextDue: "2026-06-05T09:00:00Z" }),
    automation({ name: "docs-sync", nextDue: "2026-06-09T09:00:00Z" }),
  ];
  expect(upNext(automations).map(item => item.name)).toStrictEqual(["nightly-e2e", "triage", "weekly-deps"]);
});

test("a merge without a person is one no person reviewed", () => {
  expect(handsFreeMerges({ merged: 4, reviewed: 1 })).toStrictEqual({ merged: 4, auto: 3, rate: 0.75 });
  expect(handsFreeMerges({ merged: 3, reviewed: 0 })).toStrictEqual({ merged: 3, auto: 3, rate: 1 });
  expect(Number.isNaN(handsFreeMerges({ merged: 0, reviewed: 0 }).rate)).toBe(true);
});
