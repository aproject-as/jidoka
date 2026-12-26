import { expect, test } from "vitest";
import React from "react";
import { JobPage, JobView } from "./page";
import { connectFailure, mockApi } from "@/testing/api";
import { buttonNamed, click, eventually, query, render, staticHtml } from "@/testing/dom";
import { JobGroup, JobService, JobState, MergeDecision, MergeRisk, PullRequestState, RunService, RunState, UserRole, getJob, job, run, runEvents } from "@/testing/fixtures";

const now = new Date().toISOString();
const hold = "Left open: Tripwire: modifies CI workflow .github/workflows/ci.yml. https://github.com/owner/repo/pull/42";

const held = (init: Parameters<typeof job>[0] = {}) => getJob({
  job: job({
    id: "j_1",
    title: "Run the linter in CI",
    repository: "owner/repo",
    pipeline: "default",
    state: JobState.PR_READY,
    createdAt: now,
    updatedAt: now,
    pullRequest: { number: 42, url: "https://github.com/owner/repo/pull/42", state: PullRequestState.OPEN, stateChangedAt: now },
    mergeGate: { decision: MergeDecision.APPROVE, risk: MergeRisk.LOW, reason: "Adds one lint step." },
    ...init,
  }),
  runs: [run({ id: "run_1", state: RunState.SUCCEEDED, startedAt: now, endedAt: now })],
  hold,
});

const serve = (view = held()) => mockApi()
  .on(RunService.method.listRunEvents, () => runEvents({ events: [] }))
  .on(JobService.method.getJob, () => view);
const dialog = () => query("[data-merge-dialog]");
const mergeShown = (view: ReturnType<typeof held>, role: UserRole) => staticHtml(React.createElement(JobView, { detail: view, role })).includes("data-merge-button");

test("Merge is on a pull request the merge gate held, for whoever may run jobs", () => {
  expect(mergeShown(held(), UserRole.MEMBER)).toBe(true);
  expect(mergeShown(held(), UserRole.VIEWER), "a viewer reads only").toBe(false);
  expect(mergeShown(held({ mergeGate: undefined }), UserRole.ADMIN), "no merge gate judged it, so it merges on the forge").toBe(false);
  expect(mergeShown(held({ source: "eval" }), UserRole.ADMIN), "an eval job's pull request is never merged").toBe(false);
  expect(mergeShown(held({ pullRequest: { number: 42, waitsForChecks: true } }), UserRole.ADMIN), "Tsune merges one that waits for its checks").toBe(false);
});

test("the page of an eval job asks nobody to look at its pull request, because Tsune closes it", () => {
  const page = (init: Parameters<typeof job>[0]) => staticHtml(React.createElement(JobView, { detail: held({ mergeGate: undefined, ...init }), role: UserRole.ADMIN }));
  const asked = page({ source: "web", group: JobGroup.NEEDS_PERSON });
  expect(asked).toContain("data-merge-held");
  expect(asked).toContain("Needs you");

  const replay = page({ source: "eval", group: JobGroup.WORKING });
  expect(replay).not.toContain("data-merge-held");
  expect(replay).not.toContain("waits for a person");
  expect(replay).not.toContain("Needs you");
  expect(replay, "the pull request stays on the page").toContain("https://github.com/owner/repo/pull/42");
});

test("Merge shows why the pull request waits and the merge gate's verdict, then merges it from Tsune", async () => {
  const api = serve().on(JobService.method.mergePullRequest, () => ({ job: held().job }));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-merge-held]"));
  await click(buttonNamed("Merge", query("[data-merge-held]")));

  await eventually(() => expect(query("[data-merge-hold]", dialog()).textContent).toBe(`${hold} (opens in a new tab)`));
  expect(query("h2", dialog()).textContent).toBe("Merge pull request #42");
  expect(query<HTMLAnchorElement>("[data-merge-hold] a", dialog()).href, "its links can be followed").toBe("https://github.com/owner/repo/pull/42");
  expect(query("[data-merge-decision]", dialog()).textContent).toBe("Approved");
  expect(api.calls(JobService.method.mergePullRequest), "nothing merges before the person says so").toStrictEqual([]);

  await click(buttonNamed("Merge pull request", dialog()));
  expect(api.calls(JobService.method.mergePullRequest).map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_1" }]]);
  await eventually(() => expect(document.querySelector("[data-merge-dialog]")).toBe(null));
});

test("a merge the forge refuses keeps the dialog open with the forge's reason", async () => {
  serve().on(JobService.method.mergePullRequest, () => connectFailure("failed_precondition", "GitHub refused to merge pull request #42: At least 1 approving review is required by reviewers with write access"));
  await render(React.createElement(JobPage, { jobID: "j_1", role: UserRole.MEMBER }));
  await eventually(() => query("[data-merge-held]"));
  await click(buttonNamed("Merge", query("[data-merge-held]")));
  await eventually(() => query("[data-merge-hold]", dialog()));
  await click(buttonNamed("Merge pull request", dialog()));

  await eventually(() => expect(query("[data-slot=error-banner]", dialog()).textContent).toMatch(/^Couldn’t merge\. GitHub refused to merge pull request #42: At least 1 approving review is required by reviewers with write access\./));
  expect(buttonNamed("Merge pull request", dialog()).disabled, "the person may try again once the forge allows it").toBe(false);
});
