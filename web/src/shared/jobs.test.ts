import { expect, test } from "vitest";
import { historyEntry, HistoryKind, job, JobGroup, JobState, MergeDecision, MergeRisk, PullRequestState, runner, runnerJob } from "@/testing/fixtures";
import { failureReason, formatDuration, isFinished, jobsAtOnce, jobState, linkParts, mergeGate, mergeGateDecision, mergeGateRisk, noPullRequest, prChip, prLink, prState, prSummary, runningJobs, sourceLabel, stateLabels } from "./jobs";

test("job states read as the UI's job states, keeping waiting and pr_ready distinct from done", () => {
  expect(jobState(job({ state: JobState.QUEUED }))).toBe("queued");
  expect(jobState(job({ state: JobState.RUNNING }))).toBe("running");
  expect(jobState(job({ state: JobState.WAITING }))).toBe("waiting");
  expect(jobState(job({ state: JobState.PR_READY, pullRequest: { number: 4 } }))).toBe("needs_you");
  expect(jobState(job({ state: JobState.PR_READY, pullRequest: { number: 4, waitsForChecks: true } }))).toBe("waiting_for_ci");
  expect(jobState(job({ state: JobState.PR_READY, source: "eval", group: JobGroup.WORKING, pullRequest: { number: 4 } })), "Tsune closes the pull request of an eval job").toBe("closing");
  expect(jobState(job({ state: JobState.DONE }))).toBe("done");
  expect(jobState(job({ state: JobState.CANCELLED }))).toBe("cancelled");
  expect(jobState(job({ state: JobState.FAILED }))).toBe("failed");
  expect(jobState(job({ state: JobState.UNSPECIFIED }))).toBe("failed");
  expect(stateLabels.waiting).toBe("Needs approval");
  expect(stateLabels.waiting_for_ci).toBe("Waiting for CI");
  expect(stateLabels.closing).toBe("Closing");
  expect(stateLabels.needs_you).toBe("Needs you");
  expect(isFinished("waiting")).toBe(false);
  expect(isFinished("waiting_for_ci")).toBe(false);
  expect(isFinished("needs_you")).toBe(true);
  expect(isFinished("queued")).toBe(false);
  expect(isFinished("running")).toBe(false);
});

test("helpers", () => {
  expect(prLink(job({ pullRequest: { number: 4, url: "https://github.com/owner/repo/pull/4" } }))).toBe("https://github.com/owner/repo/pull/4");
  expect(prLink(job({ pullRequest: { number: 4, url: "https://codeberg.org/o/n/pulls/4" } }))).toBe("https://codeberg.org/o/n/pulls/4");
  expect(prLink(job({ pullRequest: { number: 4 } }))).toBe("");
  expect(prLink(job())).toBe("");
  expect(formatDuration(5088)).toBe("5s");
  expect(formatDuration(125000)).toBe("2m 5s");
  expect(formatDuration(undefined)).toBe("");
});

test("each running job carries the step it is on and its last action", () => {
  const job = runnerJob({ jobId: "j_1", step: "work", action: "Run go test ./..." });
  const found = runningJobs([runner({ jobs: [job] }), runner({ jobs: [{ jobId: "j_2" }] }), runner()]);
  expect(found.get("j_1")).toBe(job);
  expect([...found.keys()]).toStrictEqual(["j_1", "j_2"]);
});

test("a job's pull request says whether it is open, merged or closed", () => {
  const pr = (state: PullRequestState) => job({ pullRequest: { number: 4, state } });
  expect(prState(pr(PullRequestState.OPEN))).toBe("Open");
  expect(prState(pr(PullRequestState.MERGED))).toBe("Merged");
  expect(prState(pr(PullRequestState.CLOSED))).toBe("Closed");
  expect(prState(pr(PullRequestState.UNSPECIFIED))).toBe("");
  expect(prState(job())).toBe("");
  expect(prSummary(pr(PullRequestState.MERGED))).toBe("#4 · Merged");
  expect(prSummary(pr(PullRequestState.UNSPECIFIED))).toBe("#4");
  expect(prSummary(job())).toBe("");
});

test("a job that ended without a pull request has none, not none yet", () => {
  expect(noPullRequest("queued")).toBe("None yet");
  expect(noPullRequest("running")).toBe("None yet");
  expect(noPullRequest("waiting")).toBe("None yet");
  expect(noPullRequest("needs_you")).toBe("None");
  expect(noPullRequest("done")).toBe("None");
  expect(noPullRequest("failed")).toBe("None");
  expect(noPullRequest("cancelled")).toBe("None");
});

test("a failed job's reason is the last thing Tsune said", () => {
  const history = [
    historyEntry({ kind: HistoryKind.REQUEST, body: "Fix it" }),
    historyEntry({ kind: HistoryKind.MESSAGE, body: "https://github.com/owner/repo/pull/4" }),
    historyEntry({ kind: HistoryKind.COMMENT, body: "Try again" }),
    historyEntry({ kind: HistoryKind.MESSAGE, body: "Pipeline \"gone\" is not in the factory." }),
    historyEntry({ kind: HistoryKind.COMMENT, body: "Hm" }),
  ];
  expect(failureReason(history)).toBe("Pipeline \"gone\" is not in the factory.");
  expect(failureReason([historyEntry({ kind: HistoryKind.REQUEST, body: "Fix it" })])).toBe("");
  expect(failureReason()).toBe("");
});

test("a project's cap says how many of its jobs run at once", () => {
  expect(jobsAtOnce(1)).toBe("1 job at once");
  expect(jobsAtOnce(12)).toBe("12 jobs at once");
});

test("links in text are split out so they can be clicked", () => {
  expect(linkParts("Merged: https://github.com/owner/repo/pull/642")).toStrictEqual([{ text: "Merged: " }, { href: "https://github.com/owner/repo/pull/642" }]);
  expect(linkParts("See https://example.com/a. Then http://example.com/b, and done")).toStrictEqual([
    { text: "See " }, { href: "https://example.com/a" }, { text: ". Then " }, { href: "http://example.com/b" }, { text: ", and done" },
  ]);
  expect(linkParts("(https://example.com/x)")).toStrictEqual([{ text: "(" }, { href: "https://example.com/x" }, { text: ")" }]);
  expect(linkParts("no links here, javascript:alert(1)")).toStrictEqual([{ text: "no links here, javascript:alert(1)" }]);
  expect(linkParts("")).toStrictEqual([]);
});

test("a job's source has a label", () => {
  expect(sourceLabel("linear")).toBe("Linear");
  expect(sourceLabel("api")).toBe("API");
  expect(sourceLabel("web")).toBe("Web");
  expect(sourceLabel("schedule")).toBe("Schedule");
  expect(sourceLabel("trigger")).toBe("Trigger");
  expect(sourceLabel("eval")).toBe("Eval");
  expect(sourceLabel("asana"), "a tracker added later shows its name").toBe("Asana");
  expect(sourceLabel("")).toBe("Unknown");
});

test("a job's pull request chip has its number, state and link", () => {
  expect(prChip(job({ pullRequest: { number: 4, state: PullRequestState.MERGED, url: "https://github.com/owner/repo/pull/4" } }))).toStrictEqual({ number: 4, state: "merged", label: "Merged", href: "https://github.com/owner/repo/pull/4" });
  expect(prChip(job({ pullRequest: { number: 4, url: "https://github.com/owner/repo/pull/4" } }))).toStrictEqual({ number: 4, state: "", label: "", href: "https://github.com/owner/repo/pull/4" });
  expect(prChip(job())).toBe(null);
});

test("merge gate helpers name risk levels, decisions, and absent verdicts", () => {
  expect(mergeGateRisk(job({ mergeGate: { risk: MergeRisk.LOW } }))).toStrictEqual({ level: "low", label: "Low" });
  expect(mergeGateRisk(job({ mergeGate: { risk: MergeRisk.MEDIUM } }))).toStrictEqual({ level: "medium", label: "Medium" });
  expect(mergeGateRisk(job({ mergeGate: { risk: MergeRisk.HIGH } }))).toStrictEqual({ level: "high", label: "High" });
  expect(mergeGateRisk(job({ mergeGate: { risk: MergeRisk.UNSPECIFIED } }))).toBe(null);
  expect(mergeGateRisk(job())).toBe(null);

  expect(mergeGateDecision(job({ mergeGate: { decision: MergeDecision.APPROVE } }))).toStrictEqual({ value: "approve", label: "Approved" });
  expect(mergeGateDecision(job({ mergeGate: { decision: MergeDecision.HUMAN_REVIEW } }))).toStrictEqual({ value: "human_review", label: "Human review" });
  expect(mergeGateDecision(job({ mergeGate: { decision: MergeDecision.UNSPECIFIED } }))).toBe(null);
  expect(mergeGateDecision(job())).toBe(null);

  expect(mergeGate(job({ mergeGate: { decision: MergeDecision.HUMAN_REVIEW, risk: MergeRisk.HIGH, reason: "  Touches auth middleware. " } }))).toStrictEqual({
    decision: { value: "human_review", label: "Human review" },
    risk: { level: "high", label: "High" },
    reason: "Touches auth middleware.",
  });
  expect(mergeGate(job({ mergeGate: { risk: MergeRisk.MEDIUM } }))).toStrictEqual({ decision: null, risk: { level: "medium", label: "Medium" }, reason: "" });
  expect(mergeGate(job({ mergeGate: { reason: "Held by policy." } }))).toStrictEqual({ decision: null, risk: null, reason: "Held by policy." });
  expect(mergeGate(job())).toBe(null);
  expect(mergeGate(job({ mergeGate: { reason: "  " } }))).toBe(null);
});
