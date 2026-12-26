import { HistoryKind, JobGroup, JobState, MergeDecision, MergeRisk, PullRequestState, type HistoryEntry, type Job } from "@/gen/tsune/v1/jobs_pb";
import type { Runner, RunnerJob } from "@/gen/tsune/v1/runners_pb";

export type JobStateName = "queued" | "running" | "waiting" | "waiting_for_ci" | "closing" | "needs_you" | "done" | "failed" | "cancelled";

export const stateLabels: Record<JobStateName, string> = {
  queued: "Queued",
  running: "Running",
  waiting: "Needs approval",
  waiting_for_ci: "Waiting for CI",
  closing: "Closing",
  needs_you: "Needs you",
  done: "Done",
  failed: "Failed",
  cancelled: "Cancelled",
};

export function stateName(state: JobState, waitsForChecks = false): JobStateName {
  switch (state) {
    case JobState.QUEUED: return "queued";
    case JobState.RUNNING: return "running";
    case JobState.WAITING: return "waiting";
    case JobState.PR_READY: return waitsForChecks ? "waiting_for_ci" : "needs_you";
    case JobState.DONE: return "done";
    case JobState.CANCELLED: return "cancelled";
    default: return "failed";
  }
}

export function jobState(job: Pick<Job, "state" | "group" | "pullRequest"> | undefined): JobStateName {
  const name = stateName(job?.state ?? JobState.UNSPECIFIED, job?.pullRequest?.waitsForChecks);
  return name === "needs_you" && job?.group === JobGroup.WORKING ? "closing" : name;
}

export type GroupId = "needs_person" | "failed" | "on_the_line" | "finished";

export function groupOf(job: Pick<Job, "group">): GroupId {
  switch (job.group) {
    case JobGroup.FAILED: return "failed";
    case JobGroup.WORKING: return "on_the_line";
    case JobGroup.ENDED: return "finished";
    default: return "needs_person";
  }
}

export function mergesFromTsune(job: Pick<Job, "state" | "group" | "pullRequest" | "mergeGate" | "source"> | undefined): boolean {
  return jobState(job) === "needs_you" && Boolean(job?.pullRequest?.number) && Boolean(job?.mergeGate?.decision) && job?.source !== "eval";
}

export function isFinished(state: JobStateName): boolean {
  return state === "needs_you" || state === "closing" || state === "done" || state === "failed" || state === "cancelled";
}

const prStateLabels: Partial<Record<PullRequestState, string>> = {
  [PullRequestState.OPEN]: "Open",
  [PullRequestState.MERGED]: "Merged",
  [PullRequestState.CLOSED]: "Closed",
};

export type WithPullRequest = Pick<Job, "pullRequest">;

export function prState(job: WithPullRequest | undefined): string {
  return job?.pullRequest ? prStateLabels[job.pullRequest.state] ?? "" : "";
}

export function prSummary(job: WithPullRequest | undefined): string {
  const pullRequest = job?.pullRequest;
  if (!pullRequest) return "";
  const state = prState(job);
  return state ? `#${pullRequest.number} · ${state}` : `#${pullRequest.number}`;
}

export function noPullRequest(state: JobStateName): string {
  return isFinished(state) ? "None" : "None yet";
}

export function prLink(job: WithPullRequest | undefined): string {
  return job?.pullRequest?.url ?? "";
}

export function runningJobs(runners: Pick<Runner, "jobs">[] = []): Map<string, RunnerJob> {
  return new Map(runners.flatMap(runner => runner.jobs.map(job => [job.jobId, job] as const)));
}

export function formatDuration(milliseconds: number | undefined): string {
  if (milliseconds === undefined || !Number.isFinite(milliseconds) || milliseconds < 0) return "";
  const seconds = Math.floor(milliseconds / 1000);
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`;
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`;
}

export function failureReason(history: Pick<HistoryEntry, "kind" | "body">[] = []): string {
  return history.findLast(entry => entry.kind === HistoryKind.MESSAGE)?.body || "";
}

export function jobsAtOnce(cap: number): string {
  return `${cap} ${cap === 1 ? "job" : "jobs"} at once`;
}

const linkPattern = /https?:\/\/[^\s<>"]+/g;
export type LinkPart = { text: string; href?: undefined } | { href: string; text?: undefined };
export function linkParts(text = ""): LinkPart[] {
  const parts: LinkPart[] = [];
  let at = 0;
  for (const match of text.matchAll(linkPattern)) {
    const href = match[0].replace(/[.,;:!?)\]}'"]+$/, "");
    if (match.index > at) parts.push({ text: text.slice(at, match.index) });
    parts.push({ href });
    at = match.index + href.length;
  }
  if (at < text.length) parts.push({ text: text.slice(at) });
  return parts;
}

export const sourceLabels: Record<string, string> = {
  web: "Web",
  api: "API",
  schedule: "Schedule",
  trigger: "Trigger",
  eval: "Eval",
  linear: "Linear",
  jira: "Jira",
  github: "GitHub",
  forgejo: "Forgejo",
  slack: "Slack",
};

export function sourceLabel(source: string | undefined): string {
  if (!source) return "Unknown";
  return sourceLabels[source] || source.charAt(0).toUpperCase() + source.slice(1);
}

export function prChip(job: WithPullRequest | undefined): { number: number; state: "open" | "merged" | "closed" | ""; label: string; href: string } | null {
  const pullRequest = job?.pullRequest;
  if (!pullRequest) return null;
  const state = ({ [PullRequestState.OPEN]: "open", [PullRequestState.MERGED]: "merged", [PullRequestState.CLOSED]: "closed" } as Record<number, "open" | "merged" | "closed">)[pullRequest.state] ?? "";
  return { number: pullRequest.number, state, label: prState(job), href: prLink(job) };
}

const mergeRiskLabels: Partial<Record<MergeRisk, { level: "low" | "medium" | "high"; label: string }>> = {
  [MergeRisk.LOW]: { level: "low", label: "Low" },
  [MergeRisk.MEDIUM]: { level: "medium", label: "Medium" },
  [MergeRisk.HIGH]: { level: "high", label: "High" },
};

const mergeDecisionLabels: Partial<Record<MergeDecision, { value: "approve" | "human_review"; label: string }>> = {
  [MergeDecision.APPROVE]: { value: "approve", label: "Approved" },
  [MergeDecision.HUMAN_REVIEW]: { value: "human_review", label: "Human review" },
};

type WithMergeGate = Pick<Job, "mergeGate">;

export function mergeGateRisk(job: WithMergeGate | undefined) {
  return mergeRiskLabels[job?.mergeGate?.risk ?? MergeRisk.UNSPECIFIED] ?? null;
}

export function mergeGateDecision(job: WithMergeGate | undefined) {
  return mergeDecisionLabels[job?.mergeGate?.decision ?? MergeDecision.UNSPECIFIED] ?? null;
}

export function mergeGate(job: WithMergeGate | undefined) {
  const decision = mergeGateDecision(job);
  const risk = mergeGateRisk(job);
  const reason = job?.mergeGate?.reason.trim() ?? "";
  if (!decision && !risk && !reason) return null;
  return { decision, risk, reason };
}
