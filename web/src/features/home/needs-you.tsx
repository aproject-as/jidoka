import type { ChangeEvent } from "react";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { Check, GitPullRequest, LoaderCircle, X } from "lucide-react";
import { Badge, StatusBadge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Code } from "@/components/ui/code";
import { EmptyState } from "@/components/ui/empty-state";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { cn, focusRing } from "@/components/class-names";
import { StatusIcon } from "@/components/ui/status-icon";
import { TextLink } from "@/components/ui/text-link";
import type { UserRole } from "@/gen/tsune/v1/identity_pb";
import type { Job } from "@/gen/tsune/v1/jobs_pb";
import type { SetupCheck } from "@/gen/tsune/v1/setup_pb";
import { gateKey, useFocusAtNextGate, usePauseAfterReplacement } from "@/shared/next-gate";
import { timestampISO } from "@/shared/timestamp";
import { canDecideGates } from "@/shared/inbox";
import { formatCountdown } from "@/shared/relative-time";
import { AllowPushButton, Findings } from "@/components/job/allow-push";
import { MergeButton } from "@/components/job/merge-button";
import { RaiseBudgetButton } from "@/components/job/raise-budget";
import { overBudgetLine } from "@/shared/budget";
import { useGateDecision } from "@/api/use-gate-decision";
import { mergeGateRisk, mergesFromTsune } from "@/shared/jobs";
import { checkLink } from "./check-link";
import type { NeedsYouRow } from "./home";
import { HomeSection, JobTitle, Meta, Rows, RowsSkeleton, StateWord } from "./section";

type JobRowProps = { job: Job; since?: Timestamp; now: number };

function GateRow({ job, since, now, paused }: JobRowProps & { paused: boolean }) {
  const gate = job.gate;
  const runId = gate?.runId ?? "";
  const { reason, setReason, decide, busy, error } = useGateDecision(job.id, runId, paused);
  const off = paused || Boolean(busy);
  const row = useFocusAtNextGate<HTMLDivElement>(gateKey(gate));
  const countdown = formatCountdown(gate?.timeoutAt, now);
  const timeoutAt = timestampISO(gate?.timeoutAt);
  const titleId = `inbox-gate-${job.id}`;
  const reasonId = `inbox-reason-${job.id}`;

  return <div role="listitem" data-inbox-gate={job.id} className="flex gap-3 px-4 py-3">
    <StatusIcon state="attention" className="mt-0.5" />
    <div {...row} role="group" aria-labelledby={titleId} className={cn("flex min-w-0 flex-1 flex-col gap-2", focusRing)}>
      <div className="flex min-w-0 flex-col gap-1">
        <JobTitle job={job} id={titleId} at={since} now={now} />
        <Meta>{[<StateWord key="state" state="attention">Needs approval</StateWord>, job.repository, job.pipeline, job.createdBy && `by ${job.createdBy}`]}</Meta>
      </div>
      {(gate?.step || gate?.message) && <p className="max-w-(--size-prose) text-sm text-pretty text-text-primary">
        {gate?.step && <Code className="mr-2">{gate.step}</Code>}
        {gate?.message}
      </p>}
      <div className="flex flex-wrap items-center gap-2">
        <label htmlFor={reasonId} className="sr-only">Reason for {job.title || job.id}</label>
        <Input id={reasonId} className="h-(--size-element-sm) text-sm sm:max-w-72" value={reason} onChange={(event: ChangeEvent<HTMLInputElement>) => setReason(event.target.value)} placeholder="Optional reason" disabled={Boolean(busy)} />
        <div data-decides className="contents">
          <Button size="sm" onClick={() => decide("approve")} aria-disabled={off || undefined} aria-busy={busy === "approve" || undefined} aria-describedby={titleId}>
            {busy === "approve" ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <Check aria-hidden="true" />}
            {busy === "approve" ? "Approving" : "Approve"}
          </Button>
          <Button size="sm" onClick={() => decide("deny")} aria-disabled={off || undefined} aria-busy={busy === "deny" || undefined} aria-describedby={titleId}>
            {busy === "deny" ? <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" /> : <X aria-hidden="true" />}
            {busy === "deny" ? "Denying" : "Deny"}
          </Button>
        </div>
        {countdown && <span className="ml-auto text-xs text-text-tertiary tabular-nums">
          {countdown === "Timed out" ? countdown : <>Times out in <time dateTime={timeoutAt} title={timeoutAt}>{countdown}</time></>}
        </span>}
      </div>
      {error && <p role="alert" className="text-sm text-(--status-stopped-fg)">{error}</p>}
    </div>
  </div>;
}

function HoldRisk({ job }: { job: Job }) {
  const risk = mergeGateRisk(job);
  if (!risk) return null;
  if (risk.level === "high") return <StatusBadge state="attention" data-risk={risk.level}>High risk</StatusBadge>;
  return <Badge data-risk={risk.level}>{risk.label} risk</Badge>;
}

function HoldRow({ job, since, now }: JobRowProps) {
  const pullRequest = job.pullRequest;
  const reason = job.mergeGate?.reason.trim();
  const merges = mergesFromTsune(job);
  return <div role="listitem" data-inbox-hold={job.id} className="flex gap-3 px-4 py-3">
    <StatusIcon state="attention" className="mt-0.5" />
    <div className="flex min-w-0 flex-1 flex-col gap-2">
      <div className="flex min-w-0 flex-col gap-1">
        <JobTitle job={job} at={since} now={now} />
        <Meta>{[<StateWord key="state" state="attention">Needs review</StateWord>, job.repository, job.pipeline, <HoldRisk key="risk" job={job} />]}</Meta>
      </div>
      <p className="max-w-(--size-prose) text-sm text-pretty text-text-primary">
        {reason || `Pull request #${pullRequest?.number} waits for a person to merge it.`}
      </p>
      {(pullRequest?.url || merges) && <div className="flex flex-wrap items-center gap-2">
        {pullRequest?.url && <Button asChild size="sm">
          <a href={pullRequest.url} target="_blank" rel="noreferrer">
            <GitPullRequest aria-hidden="true" />
            Review pull request #{pullRequest.number}
            <span className="sr-only"> (opens in a new tab)</span>
          </a>
        </Button>}
        {merges && <MergeButton job={job} />}
      </div>}
    </div>
  </div>;
}

function PushRow({ job, since, now }: JobRowProps) {
  const push = job.heldPush;
  if (!push) return null;
  return <div role="listitem" data-inbox-push={job.id} className="flex gap-3 px-4 py-3">
    <StatusIcon state="attention" className="mt-0.5" />
    <div className="flex min-w-0 flex-1 flex-col gap-2">
      <div className="flex min-w-0 flex-col gap-1">
        <JobTitle job={job} at={since} now={now} />
        <Meta>{[<StateWord key="state" state="attention">Push held</StateWord>, job.repository, job.pipeline, job.createdBy && `by ${job.createdBy}`]}</Meta>
      </div>
      <Findings push={push} className="text-sm" />
      <div className="flex flex-wrap items-center gap-2"><AllowPushButton job={job} push={push} /></div>
    </div>
  </div>;
}

function BudgetRow({ job, since, now }: JobRowProps) {
  const over = job.overBudget;
  if (!over) return null;
  return <div role="listitem" data-inbox-budget={job.id} className="flex gap-3 px-4 py-3">
    <StatusIcon state="attention" className="mt-0.5" />
    <div className="flex min-w-0 flex-1 flex-col gap-2">
      <div className="flex min-w-0 flex-col gap-1">
        <JobTitle job={job} at={since} now={now} />
        <Meta>{[<StateWord key="state" state="attention">Over budget</StateWord>, job.repository, job.pipeline, job.createdBy && `by ${job.createdBy}`]}</Meta>
      </div>
      <p className="max-w-(--size-prose) text-sm text-pretty text-text-primary">{overBudgetLine(over)}</p>
      <div className="flex flex-wrap items-center gap-2"><RaiseBudgetButton job={job} over={over} fromStep={over.step} /></div>
    </div>
  </div>;
}

function FailedRow({ row, now }: { row: Extract<NeedsYouRow, { kind: "failed" }>; now: number }) {
  const { job, failure, loading } = row;
  return <div role="listitem" data-inbox-failed={job.id} aria-busy={loading || undefined} className="flex gap-3 px-4 py-3">
    <StatusIcon state="stopped" className="mt-0.5" />
    <div className="flex min-w-0 flex-1 flex-col gap-2">
      <div className="flex min-w-0 flex-col gap-1">
        <JobTitle job={job} at={row.since} now={now} />
        <Meta>{[<StateWord key="state" state="stopped">Failed</StateWord>, job.repository, job.pipeline]}</Meta>
      </div>
      {loading && <Skeleton className="max-w-96" />}
      {failure && (failure.step || failure.reason) && <p className="max-w-(--size-prose) text-sm text-pretty break-words text-text-primary">
        {failure.step && <Code className="mr-2">{failure.step}</Code>}
        {failure.reason}
      </p>}
    </div>
  </div>;
}

function SetupRow({ check }: { check: SetupCheck }) {
  const [href, label] = checkLink(check.name);
  return <div role="listitem" data-inbox-setup={check.name} className="flex gap-3 px-4 py-3">
    <StatusIcon state="attention" className="mt-0.5" />
    <div className="flex min-w-0 flex-1 flex-col gap-2">
      <div className="flex min-w-0 flex-col gap-1">
        <p className="min-w-0 truncate font-medium text-text-primary">{check.name}</p>
        <Meta>{[<StateWord key="state" state="attention">{check.required ? "Needs setting up" : "Needs a look"}</StateWord>]}</Meta>
      </div>
      <p className="max-w-(--size-prose) text-sm text-pretty break-words text-text-primary">
        {check.detail}{check.fix && ` ${check.fix}`}
      </p>
      {(href || check.link) && <div className="flex flex-wrap items-center gap-3">
        {href && <Button asChild size="sm"><a href={href}>{label}</a></Button>}
        {check.link && <TextLink href={check.link} external className="text-sm">Read how</TextLink>}
      </div>}
    </div>
  </div>;
}

function Row({ row, now, paused }: { row: NeedsYouRow; now: number; paused: boolean }) {
  if (row.kind === "setup") return <SetupRow check={row.check} />;
  if (row.kind === "failed") return <FailedRow row={row} now={now} />;
  if (row.kind === "gate") return <GateRow job={row.job} since={row.since} now={now} paused={paused} />;
  if (row.kind === "push") return <PushRow job={row.job} since={row.since} now={now} />;
  if (row.kind === "budget") return <BudgetRow job={row.job} since={row.since} now={now} />;
  return <HoldRow job={row.job} since={row.since} now={now} />;
}

function Empty({ role }: { role?: UserRole }) {
  const action = <Button asChild><a href="#/jobs">Open jobs</a></Button>;
  if (!canDecideGates(role)) {
    return <EmptyState title="Nothing waits on you" figure="needs-you" action={action}>
      Gates wait for an operator or an admin to decide them, and a viewer reads jobs without starting them. Jobs lists everything that runs.
    </EmptyState>;
  }
  return <EmptyState title="Nothing waits on you" figure="needs-you" action={action}>
    Jobs paused at a gate you can approve, pull requests held for a person to merge, held pushes, jobs over budget, and jobs you started that failed this week show up here.
  </EmptyState>;
}

const rowKey = (row: NeedsYouRow) => row.kind === "setup" ? `setup:${row.check.name}` : row.job.id;

export function NeedsYou({ rows, loaded, more = false, role, now }: { rows: NeedsYouRow[]; loaded: boolean; more?: boolean; role?: UserRole; now: number }) {
  const paused = usePauseAfterReplacement(rows.map(row => `${row.kind}:${rowKey(row)}:${row.kind === "gate" ? gateKey(row.job.gate) : ""}`));
  return <HomeSection id="home-needs-you" title="Needs you" count={loaded ? rows.length : undefined}>
    {!loaded && <RowsSkeleton label="Loading what needs you" />}
    {loaded && !rows.length && !more && <Empty role={role} />}
    {rows.length > 0 && <Rows label="Needs you">
      {rows.map(row => <Row key={rowKey(row)} row={row} now={now} paused={paused} />)}
    </Rows>}
    {more && <p data-inbox-more className="text-sm text-text-secondary">More jobs can need you than Home shows. To find the rest, <TextLink href="#/jobs">open Jobs</TextLink> and choose a project.</p>}
  </HomeSection>;
}
