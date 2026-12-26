import { expect, test } from "@playwright/test";
import { loadScenario, respond } from "./fixtures.js";
import { open, viewports } from "./app.js";

const fixtures = loadScenario("factory");
const refused = { code: "failed_precondition", message: "the job ran again since you read this gate; read the gate again" };
const secondGate = { runId: "run_gate_2", step: "approve-publish", waitingSince: "2026-06-01T11:52:00Z" };

// The control plane of a job that already waits at its second gate, once the page shows the first.
async function movedOn(page, { listed } = {}) {
  const decided = [];
  let moved = false;
  await page.route(url => url.pathname.startsWith("/api/tsune.v1.JobService/") && !url.pathname.includes("/Watch"), async route => {
    const request = route.request();
    const { pathname } = new URL(request.url());
    const send = (status, body) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
    if (/\/(Approve|Deny)Gate$/.test(pathname)) {
      const { jobId, runId } = request.postDataJSON();
      decided.push(`${jobId} ${runId}`);
      moved = true;
      return listed || runId === "run_gate_2" ? send(200, {}) : send(400, refused);
    }
    const { status, body } = respond(fixtures, request.method(), request.url(), request.postData() ?? undefined);
    const answer = structuredClone(body);
    if (listed && answer.jobs?.some(job => job.id === "j_gate")) answer.jobs = listed(answer.jobs, moved);
    if (!listed && moved) {
      if (pathname.endsWith("/GetGateChange")) return send(200, { ...answer, runId: "run_gate_2" });
      for (const job of [answer.job, ...(answer.jobs ?? [])]) if (job?.id === "j_gate") Object.assign(job, { waitingSince: secondGate.waitingSince, gate: { ...job.gate, ...secondGate } });
    }
    return send(status, answer);
  });
  return decided;
}

// Moves the clock of the page until the check holds, so that no test depends on the speed of the machine.
async function until(page, check) {
  await expect(async () => {
    await page.clock.runFor(20);
    await check();
  }).toPass({ intervals: [20] });
}

async function hold(page) {
  await page.clock.install();
  await page.clock.pauseAt(Date.now() + 60_000);
}

const middle = async button => {
  await button.scrollIntoViewIfNeeded();
  const { x, y, width, height } = await button.boundingBox();
  return [x + width / 2, y + height / 2];
};

const places = {
  "the job page": { hash: "#/jobs/j_gate", gate: "[data-gate]" },
  Home: { hash: "#/home", gate: '[data-inbox-gate="j_gate"]' },
};

for (const [viewport, size] of Object.entries(viewports)) {
  test.describe(viewport, () => {
    test.use({ viewport: size });

    for (const [name, { hash, gate }] of Object.entries(places)) {
      test(`a second click on ${name} does not decide the gate that replaced the first`, async ({ page }) => {
        const decided = await opened(page, hash);
        const approve = page.locator(gate).getByRole("button", { name: "Approve" });
        const point = await middle(approve);
        await page.mouse.click(...point);
        await until(page, async () => {
          await expect(page.locator(gate)).toContainText("approve-publish", { timeout: 1 });
          expect(await page.evaluate(([x, y]) => document.elementFromPoint(x, y)?.closest("button")?.textContent, point), "the button of the next gate stands in the same place").toBe("Approve");
        });
        await page.mouse.click(...point);
        await page.clock.runFor(300);
        await page.mouse.click(...point);
        expect(decided).toEqual(["j_gate run_gate_1"]);

        await page.clock.runFor(2000);
        await expect(approve).toBeEnabled();
        await approve.click();
        await until(page, () => expect(decided).toEqual(["j_gate run_gate_1", "j_gate run_gate_2"]));
      });

      test(`the keyboard stays at the gate on ${name} when the next one comes, and on no button`, async ({ page }) => {
        const decided = await opened(page, hash);
        await page.locator(gate).getByRole("button", { name: "Approve" }).focus();
        await page.keyboard.press("Enter");
        await until(page, () => expect(page.locator(gate)).toContainText("approve-publish", { timeout: 1 }));
        await page.keyboard.press("Enter");
        await page.clock.runFor(2000);
        await page.keyboard.press("Enter");
        const focused = await page.evaluate(selector => ({ inside: Boolean(document.querySelector(selector)?.contains(document.activeElement)), tag: document.activeElement?.tagName }), gate);
        expect(focused.inside).toBe(true);
        expect(focused.tag).not.toBe("BUTTON");
        expect(decided).toEqual(["j_gate run_gate_1"]);
      });
    }

    test("a second click on Home does not decide the gate of the job that moved up", async ({ page }) => {
      const other = job => ({ ...job, id: "j_other", title: "Backfill the supplier region column before the EU split", waitingSince: "2026-06-01T11:30:00Z", gate: { ...job.gate, runId: "run_other_1", waitingSince: "2026-06-01T11:30:00Z" } });
      const listed = (jobs, moved) => jobs.flatMap(job => job.id !== "j_gate" ? [job] : moved ? [other(job)] : [job, other(job)]);
      const decided = await opened(page, "#/home", { listed });
      const point = await middle(page.locator('[data-inbox-gate="j_gate"]').getByRole("button", { name: "Approve" }));
      await page.mouse.click(...point);
      await until(page, () => expect(page.locator('[data-inbox-gate="j_gate"]')).toHaveCount(0, { timeout: 1 }));
      const approve = page.locator('[data-inbox-gate="j_other"]').getByRole("button", { name: "Approve" });
      expect(await middle(approve), "the next row stands in the same place").toEqual(point);
      await page.mouse.click(...point);
      await page.clock.runFor(300);
      await page.mouse.click(...point);
      expect(decided).toEqual(["j_gate run_gate_1"]);

      await page.clock.runFor(2000);
      await page.mouse.click(...point);
      await until(page, () => expect(decided).toEqual(["j_gate run_gate_1", "j_other run_other_1"]));
    });
  });
}

async function opened(page, hash, options) {
  await open(page, hash);
  const decided = await movedOn(page, options);
  await page.reload();
  await expect(page.getByRole("button", { name: "Approve" }).first()).toBeVisible();
  await hold(page);
  return decided;
}
