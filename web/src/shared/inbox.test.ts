import { expect, test } from "vitest";
import { job, JobGroup, JobListView, JobState, me as meMessage, UserRole } from "@/testing/fixtures";
import { canDecideGates, inboxItems, inboxRequest, viewerHandle } from "./inbox";
import { create } from "@bufbuild/protobuf";
import { timestampISO } from "./timestamp";
import { OverBudgetSchema } from "@/gen/tsune/v1/jobs_pb";

const me = meMessage({ user: { githubLogin: "maya" } });
const tokenMe = (name: string) => meMessage({ tokenName: name });
const gate = (id: string, since: string) => job({ id, state: JobState.WAITING, createdBy: "deploy-bot", updatedAt: since, gate: { step: "approve", waitingSince: since } });
const failed = (id: string, by: string, at: string) => job({ id, state: JobState.FAILED, createdBy: by, updatedAt: at });

const held = (id: string, since: string, waitsForChecks = false) => job({ id, state: JobState.PR_READY, updatedAt: since, pullRequest: { number: 7, stateChangedAt: since, waitsForChecks } });

test("the inbox asks the server for its inbox, with no rule of its own", () => {
  expect(inboxRequest).toStrictEqual({ view: JobListView.INBOX });
});

test("the inbox holds every gate, then every pull request held for a person, longest waiting first, then my failed jobs, newest first", () => {
  const jobs = [
    failed("j_old_mine", "maya", "2026-05-31T09:00:00Z"),
    held("j_held_new", "2026-06-01T09:00:00Z"),
    gate("j_gate_new", "2026-06-01T11:00:00Z"),
    held("j_checks", "2026-06-01T07:00:00Z", true),
    failed("j_theirs", "omar", "2026-06-01T11:30:00Z"),
    failed("j_new_mine", "maya", "2026-06-01T10:00:00Z"),
    held("j_held_old", "2026-06-01T06:00:00Z"),
    gate("j_gate_old", "2026-06-01T08:00:00Z"),
  ];
  const items = inboxItems(jobs, { me, role: UserRole.ADMIN });
  expect(items.map(item => [item.kind, item.job.id]), "a pull request that waits for its checks waits on no one").toStrictEqual([
    ["gate", "j_gate_old"], ["gate", "j_gate_new"], ["hold", "j_held_old"], ["hold", "j_held_new"], ["failed", "j_new_mine"], ["failed", "j_old_mine"],
  ]);
});

test("a pull request is in the inbox when the server says that it needs a person", () => {
  const ready = (id: string, waitsForChecks: boolean, group: JobGroup) => job({ id, state: JobState.PR_READY, updatedAt: "2026-06-01T09:00:00Z", pullRequest: { number: 7, waitsForChecks }, group });
  const items = inboxItems([ready("j_working", false, JobGroup.WORKING), ready("j_asks", true, JobGroup.NEEDS_PERSON)], { me, role: UserRole.ADMIN });
  expect(items.map(item => [item.kind, item.job.id])).toStrictEqual([["hold", "j_asks"]]);
});

test("a held push waits on everyone who may run jobs, and stays its starter's failure for a viewer", () => {
  const push = (id: string, by: string, at: string) => job({ id, state: JobState.FAILED, createdBy: by, updatedAt: at, heldPush: { step: "publish", findings: ["changes protected path go.mod"] } });
  const jobs = [
    failed("j_mine", "maya", "2026-06-01T10:00:00Z"),
    push("j_push_new", "maya", "2026-06-01T11:00:00Z"),
    push("j_push_old", "nightly", "2026-06-01T09:00:00Z"),
    held("j_held", "2026-06-01T11:30:00Z"),
  ];
  const kinds = (role: UserRole) => inboxItems(jobs, { me, role }).map(item => [item.kind, item.job.id]);
  expect(kinds(UserRole.MEMBER)).toStrictEqual([["hold", "j_held"], ["push", "j_push_old"], ["push", "j_push_new"], ["failed", "j_mine"]]);
  expect(kinds(UserRole.VIEWER)).toStrictEqual([["failed", "j_push_new"], ["failed", "j_mine"]]);
});

test("the server decides how long a failure stays in the inbox", () => {
  const items = inboxItems([failed("j_new", "maya", "2026-06-01T11:00:00Z"), failed("j_old", "maya", "2020-01-01T00:00:00Z")], { me, role: UserRole.ADMIN });
  expect(items.map(item => item.job.id)).toStrictEqual(["j_new", "j_old"]);
});

test("a viewer cannot decide gates, so neither gates nor held pull requests wait on them", () => {
  expect(canDecideGates(UserRole.VIEWER)).toBe(false);
  for (const role of [UserRole.ADMIN, UserRole.MEMBER]) expect(canDecideGates(role), String(role)).toBe(true);
  expect(inboxItems([gate("j_gate", "2026-06-01T11:00:00Z"), held("j_held", "2026-06-01T11:00:00Z")], { me, role: UserRole.VIEWER })).toStrictEqual([]);
});

test("a token's failures are found by the token's name", () => {
  expect(viewerHandle(tokenMe("ci-bot"))).toBe("ci-bot");
  expect(viewerHandle(null)).toBe("");
  const items = inboxItems([failed("j_1", "ci-bot", "2026-06-01T11:00:00Z")], { me: tokenMe("ci-bot"), role: UserRole.ADMIN });
  expect(items.map(item => item.kind)).toStrictEqual(["failed"]);
  expect(inboxItems([failed("j_1", "", "2026-06-01T11:00:00Z")], { me: null, role: UserRole.ADMIN }), "nobody signed in owns an anonymous job").toStrictEqual([]);
});

const fields = { scope: "job", unit: "tokens", limit: 2_000_000, spent: 2_100_000, step: "implement" };
const over = create(OverBudgetSchema, fields);

const overBudget = (id: string, source: string, by: string) => job({ id, state: JobState.FAILED, source, createdBy: by, updatedAt: "2026-06-01T11:00:00Z", overBudget: fields });

test("an automation's job over budget waits on every member and admin, and a person's on them", () => {
  const jobs = [overBudget("j_nightly", "schedule", "schedule"), overBudget("j_linked", "trigger", "trigger"), overBudget("j_mine", "web", "maya"), overBudget("j_theirs", "web", "omar")];
  const kinds = (role: UserRole) => inboxItems(jobs, { me, role }).map(item => [item.kind, item.job.id]);
  for (const role of [UserRole.ADMIN, UserRole.MEMBER]) {
    expect(kinds(role), String(role)).toStrictEqual([["budget", "j_nightly"], ["budget", "j_linked"], ["budget", "j_mine"]]);
  }
  expect(kinds(UserRole.VIEWER), "a viewer cannot run it again, so it is their failure").toStrictEqual([["failed", "j_mine"]]);
});

const early = "2026-06-01T06:00:00Z";
const late = "2026-06-01T11:00:00Z";
const iso = (time: Parameters<typeof timestampISO>[0]) => timestampISO(time)?.replace(".000Z", "Z");

const kindsThatWait = {
  gate: { state: JobState.WAITING, gate: { step: "approve", waitingSince: "2026-06-01T01:00:00Z" } },
  hold: { state: JobState.PR_READY, pullRequest: { number: 7, stateChangedAt: "2026-06-01T01:00:00Z" } },
  push: { state: JobState.FAILED, heldPush: { step: "publish", findings: ["changes protected path go.mod"] } },
  budget: { state: JobState.FAILED, overBudget: fields },
  failed: { state: JobState.FAILED },
} satisfies Record<string, Parameters<typeof job>[0]>;

const timesShown = (times: { waitingSince?: string }) => Object.values(kindsThatWait).flatMap(init =>
  inboxItems([job({ id: "j_1", createdBy: "maya", updatedAt: late, ...times, ...init })], { me, role: UserRole.ADMIN }).map(item => [item.kind, iso(item.since)]));

test("each item of the inbox has the time that the server gives", () => {
  expect(timesShown({ waitingSince: early })).toStrictEqual(Object.keys(kindsThatWait).map(kind => [kind, early]));
});

test("each item of the inbox has the time of its last change when the server gives no time", () => {
  expect(timesShown({})).toStrictEqual(Object.keys(kindsThatWait).map(kind => [kind, late]));
});

test("the pull request of an eval job is no item of the inbox, because Tsune closes it", () => {
  const replay = job({ id: "j_replay", createdBy: "maya", updatedAt: late, source: "eval", group: JobGroup.WORKING, ...kindsThatWait.hold });
  expect(inboxItems([replay], { me, role: UserRole.ADMIN })).toStrictEqual([]);
});

test("the inbox orders each kind by the time that the server gives, and not by the last change", () => {
  for (const [kind, init] of Object.entries(kindsThatWait)) {
    const older = job({ id: "j_older", createdBy: "maya", updatedAt: late, waitingSince: early, ...init });
    const newer = job({ id: "j_newer", createdBy: "maya", updatedAt: early, waitingSince: late, ...init });
    const ids = inboxItems([newer, older], { me, role: UserRole.ADMIN }).map(item => item.job.id);
    expect(ids, kind).toStrictEqual(kind === "failed" ? ["j_newer", "j_older"] : ["j_older", "j_newer"]);
  }
});
