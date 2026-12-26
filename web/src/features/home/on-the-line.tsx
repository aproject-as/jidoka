import { GitMerge } from "lucide-react";
import { Code } from "@/components/ui/code";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusIcon } from "@/components/ui/status-icon";
import { StepLamp } from "@/components/ui/step-lamp";
import { TextLink } from "@/components/ui/text-link";
import { PullRequestState, type Job } from "@/gen/tsune/v1/jobs_pb";
import { AgentBadges } from "@/components/agent-badge";
import { jobAndon } from "@/components/job-states";
import { PRChip } from "@/components/pr-chip";
import { elapsed } from "@/shared/relative-time";
import type { Doing, LineRow, Section, ShippedRow } from "./home";
import { HomeSection, JobTitle, Meta, Rows, RowsSkeleton, StateWord } from "./section";

const rowFrame = "relative flex gap-3 px-4 py-3 hover:bg-background-hover";

function DoingNow({ job, doing, now }: { job: Job; doing: Doing; now: number }) {
  if (doing.kind === "checks" || doing.kind === "closes") return <span className="relative z-10"><PRChip job={job} /></span>;
  if (doing.kind === "waiting") return <span>{doing.reason}</span>;
  return <span className="flex min-w-0 flex-wrap items-center gap-2">
    <Code>{doing.step}</Code>
    <AgentBadges agents={doing.agents} step={doing.step} compact />
    {doing.startedAt && <span className="tabular-nums">{elapsed(doing.startedAt, now)}</span>}
  </span>;
}

function LineJob({ row, now }: { row: LineRow; now: number }) {
  const { job, state, doing, lamps, loading } = row;
  const andon = jobAndon(state, job);
  return <div role="listitem" data-home-line={job.id} aria-busy={loading || undefined} className={rowFrame}>
    <StatusIcon state={andon.state} className="mt-0.5" />
    <div className="flex min-w-0 flex-1 flex-col gap-2">
      <div className="flex min-w-0 flex-col gap-1">
        <JobTitle job={job} at={job.createdAt} now={now} stretched />
        <Meta>{[<StateWord key="state" state={andon.state}>{andon.label}</StateWord>, job.repository, doing && <DoingNow key="doing" job={job} doing={doing} now={now} />]}</Meta>
      </div>
      {loading && <Skeleton className="max-w-80" />}
      {lamps && lamps.length > 0 && <ul aria-label={`Steps of ${job.title || job.id}`} className="flex flex-wrap gap-x-4 gap-y-1">
        {lamps.map(lamp => <li key={lamp.name} className="flex"><StepLamp state={lamp.state} label={lamp.name} /></li>)}
      </ul>}
    </div>
  </div>;
}

export function OnTheLine({ section, loaded, now }: { section: Section<LineRow>; loaded: boolean; now: number }) {
  const more = section.total - section.rows.length;
  return <HomeSection id="home-on-the-line" title="On the line" count={loaded ? section.total : undefined} action={<TextLink href="#/jobs">All jobs</TextLink>}>
    {!loaded && <RowsSkeleton label="Loading the line" />}
    {loaded && !section.total && <p className="text-sm text-text-secondary">Nothing is running or waiting for a runner.</p>}
    {section.rows.length > 0 && <Rows label="On the line">
      {section.rows.map(row => <LineJob key={row.job.id} row={row} now={now} />)}
    </Rows>}
    {more > 0 && <TextLink href="#/jobs" className="self-start text-sm">{more} more on the line</TextLink>}
  </HomeSection>;
}

function ShippedJob({ row, now }: { row: ShippedRow; now: number }) {
  const { job, at, elapsed: ran, spend, loading } = row;
  const merged = job.pullRequest?.state === PullRequestState.MERGED;
  return <div role="listitem" data-home-shipped={job.id} aria-busy={loading || undefined} className={rowFrame}>
    <StatusIcon state="done" icon={merged ? GitMerge : undefined} label={merged ? "Merged" : "Done"} className="mt-0.5" />
    <div className="flex min-w-0 flex-1 flex-col gap-1">
      <JobTitle job={job} at={at} now={now} stretched />
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1">
        <Meta>{[job.repository, ran && <span key="ran" className="tabular-nums">{ran}</span>, spend && <span key="spend" className="tabular-nums">{spend}</span>]}</Meta>
        {job.pullRequest && <span className="relative z-10"><PRChip job={job} /></span>}
      </div>
    </div>
  </div>;
}

export function ShippedToday({ section, loaded, now }: { section: Section<ShippedRow>; loaded: boolean; now: number }) {
  const more = section.total - section.rows.length;
  return <HomeSection id="home-shipped-today" title="Shipped today" count={loaded ? section.total : undefined}>
    {!loaded && <RowsSkeleton label="Loading what shipped today" />}
    {loaded && !section.total && <p className="text-sm text-text-secondary">No job has merged or finished today.</p>}
    {section.rows.length > 0 && <Rows label="Shipped today">
      {section.rows.map(row => <ShippedJob key={row.job.id} row={row} now={now} />)}
    </Rows>}
    {more > 0 && <TextLink href="#/jobs" className="self-start text-sm">{more} more shipped today</TextLink>}
  </HomeSection>;
}
