import test from "node:test";
import assert from "node:assert/strict";
import { aJob, aRun, byId, cx, key, launches, open, press, read, settle, snapshot, texts } from "./mod-harness.mjs";

const forever = () => new Promise(() => {});
const started = { code: 0, stdout: '{"address":"t50"}', stderr: "" };
const closes = () => APP.execs.filter(args => args.includes("close")).map(args => args.at(-1));

// ---- the details follow a run, not a position

const failed = aRun("backup-1", "backup", "failed"), newer = aRun("deploy-1", "deploy", "done");
const two = [aJob("backup", { run: "backup-1", outcome: "failed", started_at: failed.started_at }), aJob("deploy", null)];

test("a newer run goes into the list and not into the details", async () => {
  APP.hc = args => args[0] === "run" ? started : forever();
  const view = await open(1200, snapshot({ jobs: two, runs: [failed] }));
  await read(view, snapshot({ jobs: two, runs: [newer, failed] }));
  assert.ok(byId(view, "run-deploy-1"), "the list has the new run");
  assert.ok(byId(view, "detail-run-backup-1"), "the details are still backup's");
  press(view, "detail-again-backup-1");
  await settle();
  assert.deepEqual(launches(), ["job run backup"]);
});

test("every tab keeps the details it opened with", async () => {
  APP.hc = () => forever();
  const thread = (id, at) => ({ id, about: "", messages: 1, last_at: at });
  const view = await open(1200, snapshot({ threads: [thread("widget", "2026-12-22T04:00:00Z"), thread("gadget", "2026-12-22T03:00:00Z")] }));
  view.command("threads", cx);
  await settle();
  assert.equal(view.shown.id, "widget");
  await read(view, snapshot({ threads: [thread("gadget", "2026-12-22T05:00:00Z"), thread("widget", "2026-12-22T04:00:00Z")] }));
  assert.equal(view.shown.id, "widget", "somebody wrote in gadget, and the reader is thrown out of widget");
});

test("a run that left the list is said to be gone, and nothing takes its place", async () => {
  APP.hc = args => args[0] === "run" ? started : forever();
  const view = await open(1200, snapshot({ jobs: two, runs: [failed] }));
  await read(view, snapshot({ jobs: two, runs: [newer] }));
  assert.equal(view.shown.id, "backup-1");
  assert.ok(texts(view).includes("This run is no longer in the list"));
  view.command("run", cx);
  await settle();
  assert.deepEqual(launches(), []);
});

test("Escape drops the outline first, and then goes back to the first row", async () => {
  APP.hc = () => forever();
  const view = await open(1200, snapshot({ jobs: two, runs: [failed] }));
  await read(view, snapshot({ jobs: two, runs: [newer, failed] }));
  key(view, "down");
  key(view, "escape");
  assert.equal(view.cursor, null);
  assert.equal(view.shown.id, "backup-1", "dropping the outline changed the details");
  key(view, "escape");
  assert.equal(view.shown.id, "deploy-1");
  key(view, "down"); key(view, "down"); key(view, "enter");
  assert.equal(view.shown.id, "backup-1", "picked with the keyboard");
  key(view, "escape");
  assert.equal(view.shown.id, "deploy-1");
});

// ---- the question before a space is closed

const triage = over => aRun("triage-1", "triage", "parked", { is_flow: true, space: "hc:vs-1", space_open: true, park_reason: "blocked", ...over });
const inSpace = [{ address: "t7", state: "live", labels: { "bermuda.run": "triage-1-fix", "bermuda.space": "hc:vs-1" } }];

async function asked(t, width = 1200, runs = [triage(), aRun("backup-1", "backup", "done")]) {
  APP.hc = () => forever();
  APP.terminals = inSpace;
  t.after(() => { APP.terminals = []; });
  const view = await open(width, snapshot({ runs }));
  view.show({ kind: "run", id: "triage-1" }, "runs", cx);
  press(view, "detail-close-triage-1");
  assert.ok(byId(view, "close-keep") && byId(view, "close-yes"), "it asks");
  return view;
}
const open_ = view => Boolean(byId(view, "close-keep"));
// What a person sees as the marked answer.
const markedOn = view => ["close-keep", "close-yes"].filter(id => byId(view, id).is.bg === "solid").join();

test("Enter on a fresh question keeps the space open", async t => {
  const view = await asked(t);
  assert.equal(markedOn(view), "close-keep");
  key(view, "enter");
  await settle();
  assert.equal(open_(view), false, "the question is answered");
  assert.deepEqual(closes(), []);
});

for (const move of ["right", "tab"]) test(`${move} moves the mark, and Enter then closes`, async t => {
  const view = await asked(t);
  key(view, move);
  assert.equal(markedOn(view), "close-yes");
  key(view, "enter");
  await settle();
  assert.deepEqual(closes(), ["triage-1"]);
});

test("left and a second tab bring the mark back", async t => {
  const view = await asked(t);
  key(view, "right"); key(view, "left");
  assert.equal(markedOn(view), "close-keep");
  key(view, "tab"); key(view, "tab");
  assert.equal(markedOn(view), "close-keep");
  key(view, "enter");
  await settle();
  assert.deepEqual(closes(), []);
});

test("asking again does not answer, and starts at Keep open", async t => {
  const view = await asked(t);
  key(view, "right");
  view.command("close", cx);
  await settle();
  assert.equal(open_(view), true);
  assert.equal(markedOn(view), "close-keep");
  assert.deepEqual(closes(), []);
});

const away = {
  "moving the outline": view => key(view, "down"),
  "picking another row": view => press(view, "run-backup-1"),
  "Escape": view => key(view, "escape"),
  "Keep open": view => press(view, "close-keep"),
  "another tab": view => { key(view, "2"); key(view, "1"); view.show({ kind: "run", id: "triage-1" }, "runs", cx); },
  "a resume": view => view.command("resume", cx),
};
for (const [what, act] of Object.entries(away)) test(`${what} withdraws the question`, async t => {
  const view = await asked(t);
  key(view, "right");
  act(view);
  view.show({ kind: "run", id: "triage-1" }, "runs", cx);
  await settle();
  assert.equal(open_(view), false);
  key(view, "enter");
  await settle();
  assert.deepEqual(closes(), []);
});

test("going back in a narrow pane withdraws the question", async t => {
  for (const way of ["back", "needs"]) {
    const view = await asked(t, 400, [triage({ needs_you: true })].concat(aRun("backup-1", "backup", "done")));
    view.snap.needs_you = 1;
    press(view, way);
    view.show({ kind: "run", id: "triage-1" }, "runs", cx);
    assert.equal(open_(view), false, way);
  }
});

test("a run that went on is not asked about any more", async t => {
  const view = await asked(t);
  key(view, "right");
  await read(view, snapshot({ runs: [triage({ outcome: "running" })] }));
  await read(view, snapshot({ runs: [triage()] }));
  assert.equal(open_(view), false);
});

// The app gives Enter to a button that has the keyboard by itself. The pane must not
// give it a second meaning on the way up.
test("Enter on a button is that button's alone", async t => {
  const view = await asked(t);
  key(view, "down"); // an outline to open
  press(view, "detail-close-triage-1");
  view.keepKey.focus();
  assert.equal(markedOn(view), "close-keep");
  key(view, "enter");
  assert.equal(open_(view), true, "the pane answered for the button");
  view.closeKey.focus();
  assert.equal(markedOn(view), "close-yes", "the mark is where the keyboard is");
  key(view, "left");
  assert.equal(markedOn(view), "close-keep");
  assert.equal(view.handle.is_focused(), true);
  key(view, "enter");
  await settle();
  assert.equal(open_(view), false);
  assert.deepEqual(closes(), []);
});

test("left, right and tab are not taken when nothing is asked", async () => {
  APP.hc = () => forever();
  const view = await open(1200, snapshot({ runs: [failed] }));
  let taken = 0;
  for (const name of ["left", "right", "tab"]) view.key({ key: name, modifiers: {} }, { ...cx, stop_propagation() { taken++; } });
  assert.equal(taken, 0);
});

// ---- one mark for each launch

// Seconds after the first run was read as done, the same job is started again. What the
// next read holds is still the first run.
test("the run of the last launch is not taken for the run of this one", async () => {
  APP.hc = args => args[0] === "run" ? started : forever();
  const at = () => new Date().toISOString();
  const view = await open(400, snapshot({ jobs: [aJob("deploy", null)] }));
  view.pick("jobs");
  press(view, "now-deploy");
  await settle();
  const after = n => snapshot({ version: "v4." + n, jobs: [aJob("deploy", { run: "deploy-1", outcome: "done", started_at: at() })], runs: [aRun("deploy-1", "deploy", "done")] });
  await read(view, after(1));
  press(view, "now-deploy");
  await settle();
  await read(view, after(2));
  assert.equal(byId(view, "now-deploy").is.disabled, true, "nothing of the second launch has shown up, and it can be pressed again");
  assert.equal(launches().length, 2);
});

// ---- the folder of a resume

async function resumedIn(t, { focused = null, spaces = [], terminals = [] }) {
  APP.hc = args => args[0] === "run" ? started : forever();
  Object.assign(APP, { focused, spaces, terminals });
  t.after(() => Object.assign(APP, { focused: null, spaces: [], terminals: [] }));
  const view = await open(400, snapshot({ runs: [aRun("triage-1", "triage", "parked", { is_flow: true, park_reason: "step_failed" })] }));
  view.show({ kind: "run", id: "triage-1" }, "runs", cx);
  view.command("resume", cx);
  await settle();
  const args = APP.hcs.find(one => one[0] === "run");
  return args[args.indexOf("--cwd") + 1];
}

test("Resume runs where the flow's own agents ran, on this computer only", async t => {
  const labels = { "bermuda.run": "triage-1-fix" };
  assert.equal(await resumedIn(t, { terminals: [{ address: "vps/t2", state: "live", cwd: "/srv/app", labels }, { address: "t3", state: "live", cwd: "/w/widget", labels }] }), "/w/widget");
  assert.equal(await resumedIn(t, { terminals: [{ address: "vps/t2", state: "live", cwd: "/srv/app", labels }] }), "/h");
});

test("Resume falls back to the focused terminal, then to the shown space", async t => {
  const here = { space: "s1", tab: "b1", pane: "p1", terminal: "t7", cwd: "/w/widget" };
  assert.equal(await resumedIn(t, { focused: here }), "/w/widget");
  // The pane itself has the keyboard: there is no terminal to ask.
  assert.equal(await resumedIn(t, { focused: { ...here, terminal: null, cwd: null }, spaces: [{ id: "s1", active: true, folder: "/w/space", tabs: [] }] }), "/w/space");
});

// ---- a list that was cut says so

test("every list that was cut says how many there are", async () => {
  APP.hc = () => forever();
  const totals = { runs: 61, jobs: 62, flows: 63, threads: 64, checklists: 65, alog: 66 };
  const cut = snapshot({ totals, needs_you: 67,
    runs: [aRun("backup-1", "backup", "parked", { needs_you: true })], jobs: [aJob("backup", null)], flows: [{ id: "triage", steps: 2, last: null }],
    threads: [{ id: "widget", messages: 0, last_at: null }], checklists: [{ name: "a", title: "A", done: 0, total: 1, blocked: 0, open: [] }],
    alog: [{ id: "1", repo: "acme/widget", branch: "main", topic: "t", body: "b", created: "2026-12-22T04:00:00Z" }] });
  const view = await open(400, cut);
  for (const [tab, lines] of Object.entries({ runs: ["1 of 61 runs"], jobs: ["1 of 62 jobs", "1 of 63 flows"], threads: ["1 of 64 threads"],
    checklists: ["1 of 65 checklists"], alog: ["1 of 66 updates"] })) {
    view.pick(tab);
    for (const line of [...lines, "67 need you", "1 of 67 shown here"]) assert.ok(texts(view).includes(line), `${tab}: no "${line}"`);
  }
});

test("a run with more steps than are listed says so", async () => {
  APP.hc = () => forever();
  const steps = Array.from({ length: 40 }, (_, i) => ({ id: "s" + i, kind: "run", outcome: i < 3 ? "done" : "pending" }));
  const view = await open(1200, snapshot({ runs: [aRun("long-1", "long", "running", { is_flow: true, steps, steps_total: 45 })] }));
  assert.ok(texts(view).includes("Running, 3 of 45 · s3"));
  assert.ok(texts(view).includes("And 5 more"));
});

test("a flow whose last run is not listed still says how it went", async () => {
  APP.hc = () => forever();
  const view = await open(1200, snapshot({ flows: [{ id: "triage", steps: 2, last: { run: "triage-9", outcome: "done", started_at: "2026-12-01T04:00:00Z" } }] }));
  view.pick("jobs");
  assert.ok(texts(view).some(line => line.startsWith("Done ") && line.endsWith(" ago")));
  assert.ok(texts(view).includes("See it: bermuda run show triage-9"));
});
