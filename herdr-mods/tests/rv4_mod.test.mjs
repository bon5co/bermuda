import test from "node:test";
import assert from "node:assert/strict";
import { aJob, aRun, byId, cx, drawn, key, launches, open, read, settle, snapshot } from "./mod-harness.mjs";

const forever = () => new Promise(() => {});
const started = { code: 0, stdout: '{"address":"t50"}', stderr: "" };

// RECIPE.md: "run, go, resume and close act on the details shown." With nothing
// picked the details side follows the first row, so a run that starts between
// reading and pressing changes what the press does.
test("a run that starts does not change which job 'run' runs", async () => {
  APP.hc = args => args[0] === "run" ? started : forever();
  const jobs = [aJob("backup", { run: "backup-1", outcome: "failed", started_at: new Date().toISOString() }),
    aJob("deploy", { run: "deploy-1", outcome: "done", started_at: new Date().toISOString() })];
  const view = await open(1200, snapshot({ jobs, runs: [aRun("backup-1", "backup", "failed")] }));
  assert.equal(view.shown.id, "backup-1", "the details on screen are backup's");
  await read(view, snapshot({ jobs, runs: [aRun("deploy-1", "deploy", "done"), aRun("backup-1", "backup", "failed")] }));
  view.command("run", cx);
  await settle();
  assert.deepEqual(launches(), ["job run backup"]);
});

// Close space was pressed and asks. The person thinks better of it, moves the
// outline to another run and presses Enter, which "opens" the outlined row.
test("Enter on another outlined row opens it and closes nothing", async () => {
  APP.hc = () => forever();
  APP.terminals = [{ address: "t7", state: "live", labels: { "bermuda.run": "triage-1-fix", "bermuda.space": "hc:vs-1" } }];
  const runs = [aRun("triage-1", "triage", "parked", { is_flow: true, space: "hc:vs-1", space_open: true, park_reason: "blocked" }), aRun("backup-1", "backup", "done")];
  const view = await open(1200, snapshot({ runs }));
  view.show({ kind: "run", id: "triage-1" }, "runs", cx);
  view.command("close", cx);
  assert.equal(view.confirming, "triage-1", "it asks");
  key(view, "down"); key(view, "down");
  assert.equal(view.cursor, "run-backup-1", "the outline is on backup-1");
  key(view, "enter");
  await settle();
  APP.terminals = [];
  assert.deepEqual(APP.execs.filter(args => args.includes("close")), [], "flow close was run");
  assert.equal(view.shown.id, "backup-1");
});

// The job's first run has ended and been read as done while "bermuda job run" is
// still on its way out; the person presses again. The first launch ending must not
// clear the mark of the second.
test("a launch that ends does not unmark the next launch of the same job", async () => {
  const ends = [];
  let n = 0;
  APP.hc = args => args[0] === "run" ? { code: 0, stdout: JSON.stringify({ address: "t" + ++n }), stderr: "" }
    : args[0] === "wait" ? new Promise(done => ends.push(() => done({ code: 0, stdout: '{"ended":true,"exit_code":0}', stderr: "" })))
    : { code: 0, stdout: "{}", stderr: "" };
  const at = () => new Date().toISOString();
  const view = await open(400, snapshot({ jobs: [aJob("deploy", null)] }));
  const press = async () => { view.pick("jobs"); byId(view, "now-deploy").on.on_click({}, cx); await settle(); };
  await press();
  const one = snapshot({ jobs: [aJob("deploy", { run: "deploy-1", outcome: "done", started_at: at() })], runs: [aRun("deploy-1", "deploy", "done")] });
  await read(view, one);
  await press();
  assert.equal(launches().length, 2, "the second press starts the second run");
  ends[0]();
  await settle();
  assert.equal(byId(view, "now-deploy").is.disabled, true, "the second launch is under way, and its button can be pressed again");
});

// The focused terminal can be on another machine; its folder is not one here.
test("Resume does not start in a folder of another machine", async () => {
  APP.hc = args => args[0] === "run" ? started : forever();
  APP.terminals = [{ address: "vps/t7", state: "live", cwd: "/srv/app", labels: {} }];
  APP.focused = { space: "s1", tab: "b1", pane: "p1", terminal: "vps/t7", cwd: "/srv/app" };
  APP.spaces = [{ id: "s1", active: true, machine: "vps", folder: "/srv/app", tabs: [] }];
  const view = await open(400, snapshot({ runs: [aRun("triage-1", "triage", "parked", { is_flow: true, park_reason: "step_failed" })] }));
  view.show({ kind: "run", id: "triage-1" }, "runs", cx);
  view.command("resume", cx);
  await settle();
  APP.focused = null; APP.spaces = []; APP.terminals = [];
  const args = APP.hcs.find(one => one[0] === "run");
  assert.notEqual(args[args.indexOf("--cwd") + 1], "/srv/app");
});

// RECIPE.md: "A list that was cut says how many there are." The snapshot lists 100
// flows and gives the number of all of them in totals.flows.
test("a list of flows that was cut says how many there are", async () => {
  APP.hc = () => forever();
  const flows = Array.from({ length: 100 }, (_, i) => ({ id: "flow-" + i, steps: 2, last: null }));
  const view = await open(400, snapshot({ flows, totals: { jobs: 0, flows: 130, threads: 0, checklists: 0, alog: 0 } }));
  view.pick("jobs");
  const text = drawn(view).flatMap(el => el.kids).filter(kid => typeof kid === "string");
  assert.ok(text.some(line => line.includes("130")), "nothing on the Jobs tab says there are 130 flows");
});
