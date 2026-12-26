import { CircleDashed, GitMerge, Minus, Undo2, type LucideIcon } from "lucide-react";
import { PullRequestState, type Job } from "@/gen/tsune/v1/jobs_pb";
import type { JobStateName } from "@/shared/jobs";
import type { AndonState } from "@/components/ui/status";
import { stepTime, type RunOutcome, type StepStateName, type StepView } from "@/shared/step-log";

export function jobAndon(state: JobStateName, job?: Pick<Job, "pullRequest">): { state: AndonState; label: string; icon?: LucideIcon } {
  switch (state) {
    case "failed": return { state: "stopped", label: "Failed" };
    case "needs_you": return { state: "attention", label: "Needs you" };
    case "waiting": return { state: "attention", label: "Needs approval" };
    case "running": return { state: "running", label: "Running" };
    case "waiting_for_ci": return { state: "running", label: "Waiting for CI" };
    case "closing": return { state: "running", label: "Closing" };
    case "queued": return { state: "queued", label: "Queued" };
    case "done": return job?.pullRequest?.state === PullRequestState.MERGED
      ? { state: "done", label: "Merged", icon: GitMerge }
      : { state: "done", label: "Done" };
    default: return { state: "cancelled", label: "Cancelled" };
  }
}

// A skipped, pending or sent back step gets its own icon, so it does not read as
// cancelled or queued work.
const steps: Partial<Record<StepStateName, { state: AndonState; icon?: LucideIcon }>> = {
  failed: { state: "stopped" },
  timed_out: { state: "stopped" },
  denied: { state: "stopped" },
  waiting: { state: "attention" },
  held: { state: "attention" },
  running: { state: "running" },
  pending: { state: "queued", icon: CircleDashed },
  succeeded: { state: "done" },
  approved: { state: "done" },
  skipped: { state: "cancelled", icon: Minus },
  sent_back: { state: "cancelled", icon: Undo2 },
  cancelled: { state: "cancelled" },
};

export function stepAndon(state: StepStateName): { state: AndonState; icon?: LucideIcon } {
  return steps[state] || { state: "cancelled", icon: Minus };
}

export const stepWords: Record<StepStateName, string> = { succeeded: "Passed", approved: "Approved", held: "Held", waiting: "Waiting", running: "Running", failed: "Failed", denied: "Denied", sent_back: "Sent back", timed_out: "Timed out", cancelled: "Cancelled", skipped: "Skipped", pending: "Pending", unknown: "" };

export function stepStatusText(step: Pick<StepView, "state" | "kind" | "resumed" | "startedAt" | "durationMillis">, now: number, fallbackToWord = false): string {
  if (step.state === "approved") return "Approved";
  if (step.state === "denied") return "Denied";
  if (step.state === "sent_back") return "Sent back";
  if (step.state === "held") return "Held";
  if (step.state === "waiting") return "Waiting";
  if (step.state === "pending") return "Pending";
  if (step.state === "skipped") return step.resumed ? "Resumed" : "Skipped";
  if (step.state === "timed_out") return stepTime(step, now) || "Timed out";
  if (step.state === "cancelled") return stepTime(step, now) || "Cancelled";
  const timed = stepTime(step, now);
  return timed || (fallbackToWord ? stepWords[step.state] : "");
}

export function stepTone(state: StepStateName): string {
  const { state: andon } = stepAndon(state);
  if (andon === "stopped" || andon === "attention") return `text-(--status-${andon}-fg)`;
  if (state === "approved") return "text-(--status-done-fg)";
  return "text-text-tertiary";
}

const runs: Record<RunOutcome, { state: AndonState; icon?: LucideIcon }> = {
  queued: { state: "queued" },
  running: { state: "running" },
  waiting: { state: "attention" },
  approved: { state: "done" },
  succeeded: { state: "done" },
  failed: { state: "stopped" },
  denied: { state: "stopped" },
  timed_out: { state: "stopped" },
  interrupted: { state: "stopped" },
  cancelled: { state: "cancelled" },
  unknown: { state: "cancelled" },
  sent_back: { state: "cancelled", icon: Undo2 },
};

export function runAndon(outcome: RunOutcome): { state: AndonState; icon?: LucideIcon } {
  return runs[outcome];
}
