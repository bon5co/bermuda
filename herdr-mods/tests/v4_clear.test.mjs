import test from "node:test";
import assert from "node:assert/strict";
import { aRun, byId, cx, open, press, read, snapshot, texts } from "./mod-harness.mjs";

const parked = (id, job) => aRun(id, job, "parked", { needs_you: true, park_reason: "no_result" });
const list = (...texts) => ({ name: "ship", title: "Ship", repo: "acme/widget", branch: "main", done: 0, total: texts.length,
  blocked: texts.length, updated: new Date().toISOString(), open: texts.map((text, index) => ({ index: index + 1, text, blocked_on: "sam" })) });
const waiting = over => snapshot({ needs_you: 2, runs: [parked("nightly-1", "nightly")], checklists: [list("approve it")], ...over });
const fresh = () => { APP.shared = {}; APP.terminals = []; };

test("Clear empties the box, runs nothing, and can be taken back", async () => {
  fresh();
  const view = await open(1200, waiting());
  assert.ok(texts(view).includes("2 need you"));
  const before = APP.execs.length, asked = APP.hcs.length;
  press(view, "needs-clear");
  assert.equal(byId(view, "needs"), undefined);
  assert.ok(texts(view).includes("2 cleared"));
  assert.equal(APP.execs.length, before, "clearing asked bermuda to do something");
  assert.equal(APP.hcs.length, asked);
  press(view, "needs-again");
  assert.ok(texts(view).includes("2 need you"));
});

test("what is new since shows up, also in another pane", async () => {
  fresh();
  press(await open(1200, waiting()), "needs-clear");
  const view = await open(1200, waiting());
  assert.equal(byId(view, "needs"), undefined, "another pane still shows it");
  await read(view, waiting({ needs_you: 3, runs: [parked("nightly-2", "nightly")], checklists: [list("pay for it", "approve it")] }));
  assert.ok(texts(view).includes("2 need you"));
  assert.ok(byId(view, "need-nightly-2") && byId(view, "need-ship-1"));
  assert.equal(byId(view, "need-ship-2"), undefined, "a cleared item came back because its number moved");
});

test("an agent sitting at a question can't be cleared", async () => {
  fresh();
  APP.terminals = [{ address: "t7", state: "live", status: "blocked", labels: { "bermuda.run": "triage-1" } }];
  const view = await open(1200, snapshot({ runs: [aRun("triage-1", "triage", "running", { terminal: "hc:t7" })] }));
  assert.ok(texts(view).includes("1 needs you"));
  assert.equal(byId(view, "needs-clear"), undefined);
  view.command("clear", cx);
  assert.ok(texts(view).includes("1 needs you"));
});

test("with nothing waiting and nothing cleared there is no box", async () => {
  fresh();
  const view = await open(1200, snapshot({}));
  assert.equal(byId(view, "needs"), undefined);
  assert.equal(byId(view, "cleared"), undefined);
});
