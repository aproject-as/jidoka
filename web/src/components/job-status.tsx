import { StatusBadge } from "@/components/ui/badge";
import type { AndonState } from "@/components/ui/status";
import type { Job } from "@/gen/tsune/v1/jobs_pb";
import { stateLabels, type JobStateName } from "@/shared/jobs";

const andonOf: Record<JobStateName, AndonState> = {
  failed: "stopped",
  needs_you: "attention",
  waiting: "attention",
  running: "running",
  waiting_for_ci: "running",
  closing: "running",
  queued: "queued",
  done: "done",
  cancelled: "cancelled",
};

export function gateTitle(job: Job | undefined): string {
  const gate = job?.gate;
  if (gate?.message) return gate.step ? `Gate (${gate.step}): ${gate.message}` : `Gate: ${gate.message}`;
  return gate?.step ? `Gate: ${gate.step}` : "Waiting for gate approval";
}

export function JobStatus({ state, job }: { state: JobStateName; job?: Job }) {
  return <StatusBadge state={andonOf[state] || "stopped"} data-state={state} title={state === "waiting" ? gateTitle(job) : undefined}>
    {stateLabels[state] || state}
  </StatusBadge>;
}
