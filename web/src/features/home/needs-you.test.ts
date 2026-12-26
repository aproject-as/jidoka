import { expect, test } from "vitest";
import React from "react";
import { job, JobService, JobState, listJobs, me as meMessage, UserRole } from "@/testing/fixtures";
import { connectFailure, mockApi } from "@/testing/api";
import { active, buttonNamed, click, deferred, fakeTime, focus, isOff, pass, query, queryAll, render, setValue, soon } from "@/testing/dom";
import { inboxItems } from "@/shared/inbox";
import { HomePage } from "./home-page";
import { create } from "@bufbuild/protobuf";
import { OverBudgetSchema } from "@/gen/tsune/v1/jobs_pb";

const me = meMessage({ user: { githubLogin: "maya" } });

const gate = (id: string, since: string, runId = `run_of_${id}`) => job({ id, state: JobState.WAITING, createdBy: "deploy-bot", updatedAt: since, gate: { runId, step: "approve", waitingSince: since } });

const held = (id: string, since: string, waitsForChecks = false) => job({ id, state: JobState.PR_READY, updatedAt: since, pullRequest: { number: 7, stateChangedAt: since, waitsForChecks } });

test("a held push on Home shows what was found and is allowed after a look at it", async () => {
  const api = mockApi().on(JobService.method.rerunJob, () => ({})).on(JobService.method.listJobs, () => listJobs());
  const pushed = job({ id: "j_1", title: "Bump Go", state: JobState.FAILED, updatedAt: "2026-06-01T11:00:00Z", heldPush: { step: "publish", findings: ["changes protected path go.mod", "changes 140 files, over the limit of 100"] } });
  const fleet = { runners: [], loaded: true, error: "" };
  await render(React.createElement(HomePage, { inbox: { items: inboxItems([pushed], { me, role: UserRole.ADMIN }), loaded: true, error: "", retrying: false }, fleet }));
  const row = query('[data-inbox-push="j_1"]');
  expect(row.textContent).toMatch(/Push held/);
  expect(row.textContent).toMatch(/changes protected path go\.mod/);
  await click(buttonNamed("Allow this push", row));
  expect(api.calls(JobService.method.rerunJob), "nothing is allowed before the person confirms").toHaveLength(0);
  const dialog = query("[data-allow-push-dialog]", document.body);
  expect(dialog.textContent).toMatch(/changes 140 files, over the limit of 100/);
  await click(buttonNamed("Allow and run again", dialog));
  expect(api.calls(JobService.method.rerunJob).map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_1", fromStep: "publish", allowHeldPush: true }]]);
});

test("a gate on Home sends the decision, with the reason only when there is one", async () => {
  const api = mockApi().on(JobService.method.approveGate, () => ({})).on(JobService.method.denyGate, () => ({})).on(JobService.method.listJobs, () => listJobs());
  const waiting = [gate("t/1", "2026-06-01T11:00:00Z"), gate("j_2", "2026-06-01T11:30:00Z")];
  const fleet = { runners: [], loaded: true, error: "" };
  await render(React.createElement(HomePage, { inbox: { items: inboxItems(waiting, { me, role: UserRole.ADMIN }), loaded: true, error: "", retrying: false }, fleet }));
  const row = (id: string) => query(`[data-inbox-gate="${id}"]`);
  await click(buttonNamed("Approve", row("t/1")));
  await setValue(query<HTMLInputElement>("input", row("j_2")), "  not before the freeze  ");
  await click(buttonNamed("Deny", row("j_2")));
  expect(api.calls(JobService.method.approveGate).map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "t/1", runId: "run_of_t/1" }]]);
  expect(api.calls(JobService.method.denyGate).map(call => [call.http, call.wire])).toStrictEqual([["POST", { jobId: "j_2", reason: "not before the freeze", runId: "run_of_j_2" }]]);
  await setValue(query<HTMLInputElement>("input", row("t/1")), "   ");
  await click(buttonNamed("Approve", row("t/1")));
  expect(api.calls(JobService.method.approveGate).map(call => call.wire), "a reason of spaces is no reason").toStrictEqual([{ jobId: "t/1", runId: "run_of_t/1" }, { jobId: "t/1", runId: "run_of_t/1" }]);
});

test("a gate on Home names the run that the row shows, before and after the job reaches its next gate", async () => {
  fakeTime();
  const refusal = "the job ran again since you read this gate; read the gate again";
  const api = mockApi().on(JobService.method.listJobs, () => listJobs())
    .on(JobService.method.approveGate, ({ runId }) => runId === "run_1" ? connectFailure("failed_precondition", refusal) : {});
  const show = (runId: string, since: string) => render(React.createElement(HomePage, {
    inbox: { items: inboxItems([gate("j_1", since, runId)], { me, role: UserRole.ADMIN }), loaded: true, error: "", retrying: false },
    fleet: { runners: [], loaded: true, error: "" },
  }));
  const row = () => query('[data-inbox-gate="j_1"]');
  await show("run_1", "2026-06-01T11:00:00Z");
  await click(buttonNamed("Approve", row()));
  expect(query('[role="alert"]', row()).textContent).toMatch(/ran again since you read this gate/);

  await show("run_2", "2026-06-01T11:30:00Z");
  expect(query('[role="alert"]', row()).textContent, "the refusal stays when the row shows the next gate").toMatch(/ran again since you read this gate/);
  await pass(2000);
  await click(buttonNamed("Approve", row()));
  expect(api.calls(JobService.method.approveGate).map(call => call.wire)).toStrictEqual([{ jobId: "j_1", runId: "run_1" }, { jobId: "j_1", runId: "run_2" }]);
  expect(row().querySelector('[role="alert"]')).toBe(null);
});

test("a reason typed for one gate does not stay in the row at the next gate of the job", async () => {
  mockApi().on(JobService.method.listJobs, () => listJobs());
  const show = (runId: string) => render(React.createElement(HomePage, {
    inbox: { items: inboxItems([gate("j_1", "2026-06-01T11:00:00Z", runId)], { me, role: UserRole.ADMIN }), loaded: true, error: "", retrying: false },
    fleet: { runners: [], loaded: true, error: "" },
  }));
  const reason = () => query<HTMLInputElement>('[data-inbox-gate="j_1"] input');
  await show("run_1");
  await setValue(reason(), "The spec is fine");
  await show("run_1");
  expect(reason().value, "a new read of the same gate keeps it").toBe("The spec is fine");
  await show("run_2");
  expect(reason().value).toBe("");
});

const showGate = (item?: ReturnType<typeof gate>) => render(React.createElement(HomePage, {
  inbox: { items: inboxItems(item ? [item] : [], { me, role: UserRole.ADMIN }), loaded: true, error: "", retrying: false },
  fleet: { runners: [], loaded: true, error: "" },
}));
const gateRow = () => query('[data-inbox-gate="j_1"]');
const at = "2026-06-01T11:00:00Z";
const readable = (typed: string) => document.body.textContent?.includes(typed) || queryAll<HTMLInputElement>("input").some(field => field.value === typed);

for (const name of ["Approve", "Deny"]) {
  test(`${name} on Home loses the focus when the row shows the next gate of the job, and keeps it at the same gate`, async () => {
    mockApi().on(JobService.method.listJobs, () => listJobs());
    await showGate(gate("j_1", at, "run_1"));
    await focus(buttonNamed(name, gateRow()));
    await showGate(gate("j_1", at, "run_1"));
    expect(active(), "a new read of the same gate keeps the focus").toBe(buttonNamed(name, gateRow()));
    await showGate(gate("j_1", "2026-06-01T11:30:00Z", "run_2"));
    expect(queryAll("button", gateRow()).includes(active() as HTMLElement), "the next press of a key would decide a gate that the person did not read").toBe(false);
  });

  test(`${name} on Home names no run when the gate names none`, async () => {
    const api = mockApi().on(JobService.method.listJobs, () => listJobs()).on(JobService.method.approveGate, () => ({})).on(JobService.method.denyGate, () => ({}));
    await showGate(gate("j_1", at, ""));
    await click(buttonNamed(name, gateRow()));
    expect(api.writes()).toStrictEqual([[`JobService/${name}Gate`, { jobId: "j_1" }]]);
  });
}

test("the reason of a refused decision is still on Home when the row shows the next gate", async () => {
  mockApi().on(JobService.method.listJobs, () => listJobs())
    .on(JobService.method.approveGate, () => connectFailure("failed_precondition", "the job ran again since you read this gate; read the gate again"));
  await showGate(gate("j_1", at, "run_1"));
  await setValue(query<HTMLInputElement>("input", gateRow()), "Read it twice");
  await click(buttonNamed("Approve", gateRow()));
  await showGate(gate("j_1", "2026-06-01T11:30:00Z", "run_2"));
  expect(readable("Read it twice")).toBe(true);
});

test("a refusal on Home does not show at a gate that the job reaches after more work", async () => {
  mockApi().on(JobService.method.listJobs, () => listJobs())
    .on(JobService.method.approveGate, () => connectFailure("failed_precondition", "the job is not waiting at a gate"));
  await showGate(gate("j_1", at, "run_1"));
  await setValue(query<HTMLInputElement>("input", gateRow()), "Read it twice");
  await click(buttonNamed("Approve", gateRow()));
  expect(query('[role="alert"]', gateRow()).textContent).toMatch(/not waiting at a gate/);
  await showGate();
  await showGate(gate("j_1", "2026-06-01T11:30:00Z", "run_2"));
  expect(gateRow().querySelector('[role="alert"]')).toBe(null);
  expect(readable("Read it twice")).toBe(false);
});

const later = "2026-06-01T11:30:00Z";
const rowReason = () => query<HTMLInputElement>("input", gateRow());
const deciding = () => mockApi().on(JobService.method.listJobs, () => listJobs()).on(JobService.method.approveGate, () => ({})).on(JobService.method.denyGate, () => ({}));

for (const name of ["Approve", "Deny"]) {
  test(`${name} on Home counts only after a pause when the row goes to the next gate`, async () => {
    fakeTime();
    const api = deciding();
    await showGate(gate("j_1", at, "run_1"));
    await showGate(gate("j_1", later, "run_2"));
    expect(isOff(buttonNamed(name, gateRow()))).toBe(true);
    await click(buttonNamed(name, gateRow()));
    await pass(400);
    await showGate(gate("j_1", later, "run_2"));
    await click(buttonNamed(name, gateRow()));
    expect(api.writes(), "a new read of the gate does not end the pause").toStrictEqual([]);

    await pass(2000);
    expect(isOff(buttonNamed(name, gateRow()))).toBe(false);
    await focus(buttonNamed(name, gateRow()));
    expect(active()).toBe(buttonNamed(name, gateRow()));
    await click(buttonNamed(name, gateRow()));
    expect(api.writes()).toStrictEqual([[`JobService/${name}Gate`, { jobId: "j_1", runId: "run_2" }]]);
  });

  test(`${name} on Home has no pause at the first gate, at a new read of it, or after more work of the job`, async () => {
    fakeTime();
    deciding();
    await showGate(gate("j_1", at, "run_1"));
    expect(isOff(buttonNamed(name, gateRow()))).toBe(false);
    await showGate(gate("j_1", at, "run_1"));
    expect(isOff(buttonNamed(name, gateRow()))).toBe(false);
    await showGate();
    await showGate(gate("j_1", later, "run_2"));
    expect(isOff(buttonNamed(name, gateRow()))).toBe(false);
  });

  test(`the focus on ${name} stays in the row on Home when the next gate comes`, async () => {
    fakeTime();
    deciding();
    await showGate(gate("j_1", at, "run_1"));
    await focus(buttonNamed(name, gateRow()));
    await showGate(gate("j_1", later, "run_2"));
    expect(gateRow().contains(active())).toBe(true);
    await pass(2000);
    expect(gateRow().contains(active()), "the end of the pause keeps it there").toBe(true);
  });
}

test("a person can write a reason on Home during the pause, and its end keeps the text and the focus", async () => {
  fakeTime();
  deciding();
  await showGate(gate("j_1", at, "run_1"));
  await focus(rowReason());
  await showGate(gate("j_1", later, "run_2"));
  expect(active()).toBe(rowReason());
  expect(rowReason().disabled || rowReason().readOnly).toBe(false);
  await setValue(rowReason(), "Read it twice");
  await pass(2000);
  expect(rowReason().value).toBe("Read it twice");
  expect(active()).toBe(rowReason());
});

test("a refusal on Home and its reason go away when the row shows one more gate", async () => {
  deciding().on(JobService.method.approveGate, () => connectFailure("failed_precondition", "the job ran again since you read this gate; read the gate again"));
  await showGate(gate("j_1", at, "run_1"));
  await setValue(rowReason(), "Read it twice");
  await click(buttonNamed("Approve", gateRow()));
  await showGate(gate("j_1", later, "run_2"));
  expect(query('[role="alert"]', gateRow()).textContent).toMatch(/ran again/);
  await showGate(gate("j_1", "2026-06-01T11:45:00Z", "run_3"));
  expect(gateRow().querySelector('[role="alert"]')).toBe(null);
  expect(readable("Read it twice")).toBe(false);
});

test("a refusal on Home shows at once, also while the jobs are still being read again", async () => {
  fakeTime();
  const api = deciding().on(JobService.method.approveGate, () => connectFailure("failed_precondition", "the job is not waiting at a gate"));
  await showGate(gate("j_1", at, "run_1"));
  await pass(20);
  const slow = deferred<ReturnType<typeof listJobs>>();
  api.on(JobService.method.listJobs, () => slow.promise);
  await click(buttonNamed("Approve", gateRow()));
  await soon(() => expect(query('[role="alert"]', gateRow()).textContent).toMatch(/not waiting at a gate/));
  expect(buttonNamed("Approve", gateRow()).getAttribute("aria-busy")).toBe(null);
  slow.resolve(listJobs());
});

const showGates = (...items: ReturnType<typeof gate>[]) => render(React.createElement(HomePage, {
  inbox: { items: inboxItems(items, { me, role: UserRole.ADMIN }), loaded: true, error: "", retrying: false },
  fleet: { runners: [], loaded: true, error: "" },
}));
const rowOf = (id: string) => query(`[data-inbox-gate="${id}"]`);

for (const name of ["Approve", "Deny"]) {
  test(`${name} on Home counts for the job that moved up only after a pause`, async () => {
    fakeTime();
    const api = deciding();
    await showGates(gate("j_1", at, "run_1"), gate("j_2", later, "run_2"));
    await click(buttonNamed(name, rowOf("j_1")));
    await showGates(gate("j_2", later, "run_2"));
    expect(isOff(buttonNamed(name, rowOf("j_2")))).toBe(true);
    await click(buttonNamed(name, rowOf("j_2")));
    await pass(400);
    await click(buttonNamed(name, rowOf("j_2")));
    expect(api.writes().map(([, wire]) => wire.jobId)).toStrictEqual(["j_1"]);

    await pass(2000);
    await click(buttonNamed(name, rowOf("j_2")));
    expect(api.writes().map(([, wire]) => wire.jobId)).toStrictEqual(["j_1", "j_2"]);
  });
}

test("a new row on Home below the others brings no pause, and one that takes the place of a row does", async () => {
  fakeTime();
  deciding();
  const early = "2026-06-01T10:00:00Z";
  await showGates(gate("j_1", at, "run_1"));
  await showGates(gate("j_1", at, "run_1"), gate("j_2", later, "run_2"));
  expect(isOff(buttonNamed("Approve", rowOf("j_1")))).toBe(false);
  await showGates(gate("j_0", early, "run_0"), gate("j_1", at, "run_1"), gate("j_2", later, "run_2"));
  for (const id of ["j_0", "j_1", "j_2"]) expect(isOff(buttonNamed("Approve", rowOf(id)))).toBe(true);
});

const fields = { scope: "job", unit: "tokens", limit: 2_000_000, spent: 2_100_000, step: "implement" };
const over = create(OverBudgetSchema, fields);

const overBudget = (id: string, source: string, by: string) => job({ id, state: JobState.FAILED, source, createdBy: by, updatedAt: "2026-06-01T11:00:00Z", overBudget: fields });

test("Run again on a job over budget sends the raised budget", async () => {
  const api = mockApi().on(JobService.method.rerunJob, () => ({})).on(JobService.method.listJobs, () => listJobs());
  const nightly = overBudget("j_1", "schedule", "schedule");
  const fleet = { runners: [], loaded: true, error: "" };
  await render(React.createElement(HomePage, { inbox: { items: inboxItems([nightly], { me, role: UserRole.MEMBER }), loaded: true, error: "", retrying: false }, fleet }));
  const row = query('[data-inbox-budget="j_1"]');
  expect(row.textContent).toMatch(/Over budget/);
  expect(row.textContent).toMatch(/implement spent 2\.1M tokens of the job's 2M tokens\./);
  await click(buttonNamed("Run again with a higher budget", row));
  const dialog = query("[data-raise-budget-dialog]", document.body);
  expect((query("[data-budget-tokens]", dialog) as HTMLInputElement).value).toBe("4000000");
  await setValue(query("[data-budget-usd]", dialog) as HTMLInputElement, "12.5");
  await click(buttonNamed("Run again", dialog));
  expect(api.calls(JobService.method.rerunJob).map(call => call.wire)).toStrictEqual([{ jobId: "j_1", fromStep: "implement", budget: { tokens: "4000000", usd: 12.5 } }]);
});

test("each row of Home shows since when its job waits, and the last change when the server gives no time", async () => {
  mockApi().on(JobService.method.listJobs, () => listJobs());
  const rows = {
    gate: { state: JobState.WAITING, gate: { step: "approve", waitingSince: "2026-06-01T01:00:00Z" } },
    hold: { state: JobState.PR_READY, pullRequest: { number: 7, stateChangedAt: "2026-06-01T01:00:00Z" } },
    push: { state: JobState.FAILED, heldPush: { step: "publish", findings: ["changes protected path go.mod"] } },
    budget: { state: JobState.FAILED, overBudget: fields },
    failed: { state: JobState.FAILED },
  } satisfies Record<string, Parameters<typeof job>[0]>;
  const shown = async (times: { waitingSince?: string }) => {
    const jobs = Object.entries(rows).map(([kind, init]) => job({ id: `j_${kind}`, createdBy: "maya", updatedAt: "2026-06-01T11:00:00Z", ...times, ...init }));
    await render(React.createElement(HomePage, {
      inbox: { items: inboxItems(jobs, { me, role: UserRole.ADMIN }), loaded: true, error: "", retrying: false },
      fleet: { runners: [], loaded: true, error: "" },
    }));
    return Object.keys(rows).map(kind => [kind, Date.parse(query(`[data-inbox-${kind}="j_${kind}"] time`).getAttribute("datetime") ?? "")]);
  };
  const all = (time: string) => Object.keys(rows).map(kind => [kind, Date.parse(time)]);
  expect(await shown({ waitingSince: "2026-06-01T06:00:00Z" })).toStrictEqual(all("2026-06-01T06:00:00Z"));
  expect(await shown({})).toStrictEqual(all("2026-06-01T11:00:00Z"));
});
