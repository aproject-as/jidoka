import type { MessageInitShape } from "@bufbuild/protobuf";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import type { Automation } from "@/gen/tsune/v1/automations_pb";
import type { GetStatsRequestSchema, GetStatsResponse } from "@/gen/tsune/v1/insights_pb";
import { JobListView, JobState, PullRequestState, type GetJobResponse, type Job, type ListJobsRequestSchema } from "@/gen/tsune/v1/jobs_pb";
import type { AgentRef, Runner, RunnerJob } from "@/gen/tsune/v1/runners_pb";
import type { SetupCheck } from "@/gen/tsune/v1/setup_pb";
import type { AndonState } from "@/components/ui/status";
import { durationMillis, timestampMillis } from "@/shared/timestamp";
import { formatMillis, formatPercent, formatSpend, formatTokens, formatUSD } from "@/shared/stats";
import type { InboxItem } from "@/shared/inbox";
import { failureReason, formatDuration, groupOf, jobState } from "@/shared/jobs";
import { stepAndon } from "@/components/job-states";
import type { Harnesses } from "@/shared/harnesses";
import { waitLine } from "@/shared/wait";
import { titleOf } from "@/shared/new-job";
import { runnerState } from "@/shared/runners";
import { jobSteps } from "@/shared/step-log";
import type { BudgetFields } from "@/shared/budget";

// doneLimit is enough to hold a day's jobs.
export const lineRequest: MessageInitShape<typeof ListJobsRequestSchema> = {
  view: JobListView.BOARD,
  states: [JobState.QUEUED, JobState.RUNNING, JobState.PR_READY, JobState.DONE],
  doneLimit: 50,
};

export const statsRequest: MessageInitShape<typeof GetStatsRequestSchema> = { days: 7 };

export const shownRows = 10;

export type Section<Row> = { rows: Row[]; total: number };

export type LineState = "running" | "waiting_for_ci" | "closing" | "queued";
const lineOrder: LineState[] = ["running", "waiting_for_ci", "closing", "queued"];

export type HomeJobs = { setup: SetupCheck[]; needsYou: InboxItem[]; onTheLine: Section<{ job: Job; state: LineState }>; shippedToday: Section<Job> };

function lineState(job: Job): LineState | undefined {
  if (groupOf(job) !== "on_the_line") return undefined;
  const state = jobState(job);
  return lineOrder.find(each => each === state);
}

function shippedAt(job: Job): Timestamp | undefined {
  const pullRequest = job.pullRequest;
  if (pullRequest?.state === PullRequestState.MERGED && pullRequest.stateChangedAt) return pullRequest.stateChangedAt;
  return job.updatedAt;
}

function sameDay(a: number, b: number): boolean {
  return Number.isFinite(a) && new Date(a).toDateString() === new Date(b).toDateString();
}

function section<T>(all: T[]): Section<T> {
  return { rows: all.slice(0, shownRows), total: all.length };
}

export function homeJobs({ setup = [], inbox = [], line = [], now = Date.now() }: { setup?: SetupCheck[]; inbox?: InboxItem[]; line?: Job[]; now?: number }): HomeJobs {
  const created = (job: Job) => timestampMillis(job.createdAt) || 0;
  const onTheLine = line
    .flatMap(job => {
      const state = lineState(job);
      return state ? [{ job, state }] : [];
    })
    .sort((a, b) => lineOrder.indexOf(a.state) - lineOrder.indexOf(b.state) || created(a.job) - created(b.job));
  const shipped = (job: Job) => timestampMillis(shippedAt(job));
  const shippedToday = line
    .filter(job => job.state === JobState.DONE && sameDay(shipped(job), now))
    .sort((a, b) => shipped(b) - shipped(a));
  return { setup, needsYou: inbox, onTheLine: section(onTheLine), shippedToday: section(shippedToday) };
}

export function detailIds({ needsYou, onTheLine, shippedToday }: HomeJobs): string[] {
  return [...needsYou.filter(item => item.kind === "failed").map(item => item.job.id), ...onTheLine.rows.map(({ job }) => job.id), ...shippedToday.rows.map(job => job.id)];
}

export type Failure = { step: string; reason: string };

export type NeedsYouRow =
  | { kind: "setup"; check: SetupCheck }
  | { kind: "gate" | "hold" | "push" | "budget"; job: Job; since?: Timestamp }
  | { kind: "failed"; job: Job; since?: Timestamp; failure?: Failure; loading: boolean };

export type Lamp = { name: string; state: AndonState };

export type Doing =
  | { kind: "step"; step: string; agents: AgentRef[]; startedAt?: Timestamp }
  | { kind: "checks"; pullRequest: number }
  | { kind: "closes"; pullRequest: number }
  | { kind: "waiting"; reason: string };

export type LineRow = { job: Job; state: LineState; doing?: Doing; lamps?: Lamp[]; loading: boolean };

export type ShippedRow = { job: Job; at?: Timestamp; elapsed: string; spend: string; loading: boolean };

export type HomeSections = { needsYou: NeedsYouRow[]; onTheLine: Section<LineRow>; shippedToday: Section<ShippedRow> };

export type Details = { details?: ReadonlyMap<string, GetJobResponse>; loading?: ReadonlySet<string>; running?: ReadonlyMap<string, RunnerJob>; harnesses?: Harnesses };

const firstLine = (text = "") => text.trim().split("\n")[0].trim();

export function failureOf(detail: GetJobResponse): Failure {
  const run = detail.runs.at(-1);
  const step = run?.failedStep || run?.report?.failedStep || "";
  const error = run?.steps.find(result => result.name === step)?.error;
  return { step, reason: firstLine(error || run?.report?.summary || failureReason(detail.history)) };
}

export function lampsOf(detail: GetJobResponse, holding?: RunnerJob): Lamp[] {
  return jobSteps(detail, holding).map(step => ({ name: step.name, state: stepAndon(step.state).state }));
}

function doingOf(job: Job, state: LineState, harnesses: Harnesses, detail?: GetJobResponse, holding?: RunnerJob): Doing | undefined {
  if (state === "waiting_for_ci") return { kind: "checks", pullRequest: job.pullRequest?.number ?? 0 };
  if (state === "closing") return { kind: "closes", pullRequest: job.pullRequest?.number ?? 0 };
  if (state === "queued") return { kind: "waiting", reason: waitLine(detail?.wait, harnesses) };
  if (!holding?.step) return undefined;
  return { kind: "step", step: holding.step, agents: holding.agents, startedAt: holding.stepStartedAt };
}

function spendOf(detail: GetJobResponse | undefined): string {
  const figures = detail?.figures;
  if (figures?.costUsd !== undefined) return formatUSD(figures.costUsd);
  return figures?.tokens ? `${formatTokens(Number(figures.tokens))} tokens` : "";
}

export function homeSections(jobs: HomeJobs, { details = new Map(), loading = new Set(), running = new Map(), harnesses = [] }: Details = {}): HomeSections {
  const needsYou = [...jobs.setup.map((check): NeedsYouRow => ({ kind: "setup", check })), ...jobs.needsYou.map((item): NeedsYouRow => {
    if (item.kind !== "failed") return { kind: item.kind, job: item.job, since: item.since };
    const detail = details.get(item.job.id);
    return { kind: "failed", job: item.job, since: item.since, failure: detail && failureOf(detail), loading: loading.has(item.job.id) };
  })];
  const onTheLine = jobs.onTheLine.rows.map(({ job, state }): LineRow => {
    const detail = details.get(job.id);
    const holding = running.get(job.id);
    return { job, state, doing: doingOf(job, state, harnesses, detail, holding), lamps: detail && lampsOf(detail, holding), loading: loading.has(job.id) };
  });
  const shippedToday = jobs.shippedToday.rows.map((job): ShippedRow => {
    const detail = details.get(job.id);
    return { job, at: shippedAt(job), elapsed: formatDuration(durationMillis(detail?.figures?.elapsed)), spend: spendOf(detail), loading: loading.has(job.id) };
  });
  return {
    needsYou,
    onTheLine: { rows: onTheLine, total: jobs.onTheLine.total },
    shippedToday: { rows: shippedToday, total: jobs.shippedToday.total },
  };
}

export function automationName(prompt: string, limit = 40): string {
  const words = titleOf(prompt).toLowerCase().split(/[^a-z0-9_]+/).filter(Boolean);
  let name = "";
  for (const word of words) {
    const longer = name ? `${name}-${word}` : word;
    if (longer.length > limit) break;
    name = longer;
  }
  return name || (words[0] ?? "").slice(0, limit);
}

export function headline(needsYou: number, onTheLine: number, setup = 0, more = false): string {
  const jobs = (count: number) => `${count} ${count === 1 ? "job" : "jobs"}`;
  const problems = (count: number) => `${count} setup ${count === 1 ? "problem" : "problems"}`;
  if (!needsYou && !setup) return `${onTheLine ? jobs(onTheLine) : "No jobs"} on the line${more ? "" : ", none need you"}`;
  const waiting = [needsYou && jobs(needsYou), setup && problems(setup)].filter(Boolean).join(" and ");
  const are = onTheLine === 1 ? "is" : "are";
  const line = needsYou
    ? (onTheLine ? `${onTheLine} ${are} on the line` : "none are on the line")
    : `${onTheLine ? jobs(onTheLine) : "no jobs"} ${are} on the line`;
  return `${more && needsYou ? "At least " : ""}${waiting} ${needsYou + setup === 1 ? "needs" : "need"} you, ${line}`;
}

export type FleetFigures = { busy: number; total: number; notResponding: string[] };

export function fleetFigures(runners: Runner[] = []): FleetFigures {
  const states = runners.map(runner => ({ name: runner.name, state: runnerState(runner) }));
  return {
    busy: states.filter(runner => runner.state === "busy").length,
    total: runners.length,
    notResponding: states.filter(runner => runner.state === "offline").map(runner => runner.name),
  };
}

export type WeekFigures = { handsFree: string; successRate: string; timeToMerge: string; spend: string };

export function weekFigures(stats: GetStatsResponse): WeekFigures {
  return {
    handsFree: formatPercent(handsFreeMerges(stats.cycle).rate),
    successRate: formatPercent(stats.successRate),
    timeToMerge: formatMillis(durationMillis(stats.cycle?.toMerge?.median)),
    spend: formatSpend({ costUsd: stats.costUsd, hasCost: stats.hasCost, costUnknown: stats.costUnknown, tokens: Number(stats.tokens) }),
  };
}

export function upNext(automations: Automation[] = [], count = 3): Automation[] {
  return automations
    .filter(automation => automation.nextDue)
    .sort((a, b) => timestampMillis(a.nextDue) - timestampMillis(b.nextDue))
    .slice(0, count);
}

export const noBudget: BudgetFields = { tokens: "", usd: "" };

export function handsFreeMerges(cycle: { merged?: number; reviewed?: number } | undefined = {}): { merged: number; auto: number; rate: number } {
  const merged = cycle?.merged || 0;
  const reviewed = Math.min(Math.max(cycle?.reviewed || 0, 0), merged);
  const auto = merged - reviewed;
  return { merged, auto, rate: merged > 0 ? auto / merged : NaN };
}
