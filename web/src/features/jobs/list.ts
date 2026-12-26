import { JobState, type Job } from "@/gen/tsune/v1/jobs_pb";
import { timestampMillis } from "@/shared/timestamp";
import { groupOf, jobState, sourceLabel, stateLabels, sourceLabels, type GroupId, type JobStateName } from "@/shared/jobs";

type Order = (a: Job, b: Job) => number;

const since = (job: Job) => timestampMillis(job.state === JobState.WAITING ? job.gate?.waitingSince ?? job.updatedAt : job.updatedAt) || 0;
const created = (job: Job) => timestampMillis(job.createdAt) || 0;
const byId: Order = (a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
const lineRank: Partial<Record<JobStateName, number>> = { running: 0, waiting_for_ci: 1, closing: 2, queued: 3 };

const longestWaiting: Order = (a, b) => since(a) - since(b) || byId(a, b);
const latest: Order = (a, b) => since(b) - since(a) || byId(a, b);
const nextOnTheLine: Order = (a, b) => (lineRank[jobState(a)] ?? 0) - (lineRank[jobState(b)] ?? 0) || created(a) - created(b) || byId(a, b);

export const groups: readonly { id: GroupId; label: string; order: Order }[] = [
  { id: "needs_person", label: "Needs a person", order: longestWaiting },
  { id: "failed", label: "Failed", order: latest },
  { id: "on_the_line", label: "On the line", order: nextOnTheLine },
  { id: "finished", label: "Finished", order: latest },
];

export type Group = { id: GroupId; label: string; jobs: Job[] };

export function groupJobs(jobs: Job[]): Group[] {
  return groups
    .map(({ id, label, order }) => ({ id, label, jobs: jobs.filter(job => groupOf(job) === id).sort(order) }))
    .filter(group => group.jobs.length > 0);
}

export type ViewContext = { me: string };

type View = { id: string; label: string; matches: (job: Job, context: ViewContext) => boolean };

export const views = [
  { id: "all", label: "All", matches: () => true },
  { id: "mine", label: "Started by me", matches: (job, { me }) => me !== "" && job.createdBy === me },
  { id: "needs_person", label: "Needs a person", matches: job => groupOf(job) === "needs_person" },
  { id: "on_the_line", label: "On the line", matches: job => groupOf(job) === "on_the_line" },
  { id: "failed", label: "Failed", matches: job => groupOf(job) === "failed" },
  { id: "automations", label: "From automations", matches: job => job.source === "schedule" },
] as const satisfies readonly View[];

export type ViewId = (typeof views)[number]["id"];

const viewIds = new Set<string>(views.map(view => view.id));

function viewOf(id: ViewId): View {
  return views.find(view => view.id === id) ?? views[0];
}

const stateOrder: JobStateName[] = ["waiting", "needs_you", "failed", "running", "waiting_for_ci", "closing", "queued", "done", "cancelled"];

type Facet = {
  id: string;
  label: string;
  any: string;
  valueOf: (job: Job) => string;
  name?: (value: string) => string;
  order?: (values: string[]) => string[];
};

export const facets = [
  { id: "project", label: "Project", any: "Any project", valueOf: job => job.repository },
  { id: "pipeline", label: "Pipeline", any: "Any pipeline", valueOf: job => job.pipeline },
  { id: "source", label: "Source", any: "Any source", valueOf: job => job.source, name: sourceLabel, order: orderSources },
  { id: "harness", label: "Harness", any: "Any harness", valueOf: job => job.options?.harness ?? "" },
  { id: "startedBy", label: "Started by", any: "Anyone", valueOf: job => job.createdBy },
  { id: "state", label: "State", any: "Any state", valueOf: job => jobState(job), name: value => stateLabels[value as JobStateName] ?? value, order: values => stateOrder.filter(state => values.includes(state)) },
] as const satisfies readonly Facet[];

export type FacetId = (typeof facets)[number]["id"];

export type Filters = Partial<Record<FacetId, string>>;

export function matchesFilters(job: Job, filters: Filters): boolean {
  return facets.every(facet => !filters[facet.id] || facet.valueOf(job) === filters[facet.id]);
}

export function hasFilters(filters: Filters): boolean {
  return facets.some(facet => Boolean(filters[facet.id]));
}

function sameFilters(a: Filters, b: Filters): boolean {
  return facets.every(facet => (a[facet.id] ?? "") === (b[facet.id] ?? ""));
}

export type Option = { value: string; label: string };

export type Choices = Partial<Record<FacetId, string[]>>;

export function facetOptions(jobs: Job[], id: FacetId, chosen = "", choices: Choices = {}): Option[] {
  const facet: Facet = facets.find(item => item.id === id) ?? facets[0];
  const values = [...new Set([...jobs.map(facet.valueOf), ...(choices[id] ?? []), chosen].filter(Boolean))];
  const ordered = facet.order ? facet.order(values) : values.sort((a, b) => a.localeCompare(b));
  return ordered.map(value => ({ value, label: facet.name?.(value) ?? value }));
}

export function joinJobs(older: Job[], newer: Job[]): Job[] {
  return [...new Map([...older, ...newer].map(job => [job.id, job])).values()];
}

export type ListState = { view: ViewId; filters: Filters };

export type SavedView = ListState & { id: string; label: string };

export function matchesState(job: Job, { view, filters }: ListState, context: ViewContext): boolean {
  return viewOf(view).matches(job, context) && matchesFilters(job, filters);
}

export type Tab = { id: string; label: string; count: number; saved: boolean };

export function stateOfTab(id: string, state: ListState, saved: SavedView[]): ListState {
  const view = saved.find(item => item.id === id);
  if (view) return { view: view.view, filters: view.filters };
  return viewIds.has(id) ? { view: id as ViewId, filters: state.filters } : state;
}

export function tabsOf(jobs: Job[], state: ListState, saved: SavedView[], context: ViewContext): Tab[] {
  const count = (shown: ListState) => jobs.filter(job => matchesState(job, shown, context)).length;
  return [
    ...views.map(view => ({ id: view.id, label: view.label, count: count(stateOfTab(view.id, state, saved)), saved: false })),
    ...saved.map(view => ({ id: view.id, label: view.label, count: count(view), saved: true })),
  ];
}

export function currentTab(state: ListState, saved: SavedView[]): string {
  return saved.find(view => view.view === state.view && sameFilters(view.filters, state.filters))?.id ?? state.view;
}

export function suggestedLabel({ view, filters }: ListState): string {
  const values = facets.flatMap(facet => {
    const value = filters[facet.id];
    if (!value) return [];
    const named: Facet = facet;
    return [named.name?.(value) ?? value];
  });
  return [...(view === "all" ? [] : [viewOf(view).label]), ...values].join(", ");
}

export const endedPage = 50;
export const endedMost = 200;

export type Kept = ListState & { selected: string; ended: number };

export const freshList: Kept = { view: "all", filters: {}, selected: "", ended: endedPage };

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);

function readJson(text: string | null): unknown {
  if (!text) return undefined;
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}

function filtersOf(value: unknown): Filters {
  if (!isRecord(value)) return {};
  const filters: Filters = {};
  for (const facet of facets) {
    const chosen = value[facet.id];
    if (typeof chosen === "string" && chosen) filters[facet.id] = chosen;
  }
  return filters;
}

const viewIdOf = (value: unknown): ViewId => (typeof value === "string" && viewIds.has(value) ? value as ViewId : "all");

export function parseKept(text: string | null): Kept {
  const value = readJson(text);
  if (!isRecord(value)) return freshList;
  const ended = typeof value.ended === "number" && Number.isInteger(value.ended) ? Math.min(endedMost, Math.max(endedPage, value.ended)) : endedPage;
  return {
    view: viewIdOf(value.view),
    filters: filtersOf(value.filters),
    selected: typeof value.selected === "string" ? value.selected : "",
    ended,
  };
}

export function parseSavedViews(text: string | null): SavedView[] {
  const value = readJson(text);
  if (!Array.isArray(value)) return [];
  return value.flatMap(item => {
    if (!isRecord(item) || typeof item.id !== "string" || !item.id || typeof item.label !== "string" || !item.label.trim()) return [];
    const filters = filtersOf(item.filters);
    if (!hasFilters(filters)) return [];
    return [{ id: item.id, label: item.label.trim(), view: viewIdOf(item.view), filters }];
  });
}

const sourceOrder = Object.keys(sourceLabels);

export function orderSources(sources: string[] = []): string[] {
  const found = new Set(sources.filter(Boolean));
  const rank = (source: string) => sourceOrder.includes(source) ? sourceOrder.indexOf(source) : sourceOrder.length;
  return [...found].sort((a, b) => rank(a) - rank(b) || a.localeCompare(b));
}
