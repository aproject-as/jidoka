import type { MessageInitShape } from "@bufbuild/protobuf";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { UserRole, type GetMeResponse } from "@/gen/tsune/v1/identity_pb";
import { JobListView, JobState, type Job, type ListJobsRequestSchema } from "@/gen/tsune/v1/jobs_pb";
import { groupOf } from "./jobs";
import { timestampMillis } from "./timestamp";

export const inboxRequest: MessageInitShape<typeof ListJobsRequestSchema> = { view: JobListView.INBOX };

export function canDecideGates(role: UserRole | undefined): boolean {
  return role !== UserRole.VIEWER;
}

type Me = Pick<GetMeResponse, "identity"> | null | undefined;

export function viewerHandle(me: Me): string {
  const identity = me?.identity;
  if (identity?.case === "user") return identity.value.githubLogin;
  if (identity?.case === "tokenName") return identity.value;
  return "";
}

export type InboxItem = { kind: "gate" | "hold" | "push" | "budget" | "failed"; job: Job; since: Timestamp | undefined };

function byAutomation(job: Job): boolean {
  return job.source === "schedule" || job.source === "trigger";
}

const since = (job: Job) => job.waitingSince ?? job.updatedAt;

export function inboxItems(list: Job[] = [], { me, role }: { me?: Me; role?: UserRole } = {}): InboxItem[] {
  const handle = viewerHandle(me);
  const decides = canDecideGates(role);
  const asks = decides ? list.filter(job => groupOf(job) === "needs_person") : [];
  const gates: InboxItem[] = asks.filter(job => job.state === JobState.WAITING).map(job => ({ kind: "gate", job, since: since(job) }));
  const holds: InboxItem[] = asks.filter(job => job.state === JobState.PR_READY).map(job => ({ kind: "hold", job, since: since(job) }));
  const failures = list.filter(job => job.state === JobState.FAILED);
  const pushes: InboxItem[] = decides
    ? failures.filter(job => job.heldPush).map(job => ({ kind: "push", job, since: since(job) }))
    : [];
  const overBudget = (job: Job) => decides && !job.heldPush && job.overBudget !== undefined && (byAutomation(job) || (Boolean(handle) && job.createdBy === handle));
  const budgets: InboxItem[] = failures.filter(overBudget).map(job => ({ kind: "budget", job, since: since(job) }));
  const failed: InboxItem[] = handle
    ? failures
      .filter(job => job.createdBy === handle && !(decides && job.heldPush) && !overBudget(job))
      .map(job => ({ kind: "failed", job, since: since(job) }))
    : [];
  const at = (item: InboxItem) => timestampMillis(item.since) || 0;
  const oldestFirst = (a: InboxItem, b: InboxItem) => at(a) - at(b);
  return [...gates.sort(oldestFirst), ...holds.sort(oldestFirst), ...pushes.sort(oldestFirst), ...budgets.sort(oldestFirst), ...failed.sort((a, b) => at(b) - at(a))];
}
