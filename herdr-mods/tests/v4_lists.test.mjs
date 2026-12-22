import test from "node:test";
import assert from "node:assert/strict";
import { cx, drawn, key, open, press, settle, snapshot, texts } from "./mod-harness.mjs";

const icons = view => drawn(view).filter(el => el.kind?.startsWith("svg:")).map(el => el.kind.replace(/.*\//, ""));
const list = { name: "ship", title: "Ship widget 1.8", done: 1, total: 3, blocked: 1, updated: null,
  open: [{ index: 3, text: "ship it", blocked_on: "sam" }, { index: 1, text: "build it" }], ticked: [{ index: 2, text: "test it" }],
  dropped: [{ index: 4, text: "print it" }] };

test("a checklist is the page: a box for each item in its order, ticked or not", async () => {
  APP.shared = {};
  const view = await open(1200, snapshot({ checklists: [list] }));
  view.command("checklists", cx);
  const said = texts(view).filter(text => ["build it", "test it", "ship it"].includes(text)).slice(-3);
  assert.deepEqual(said, ["build it", "test it", "ship it"]);
  assert.ok(texts(view).includes("print it (dropped)"));
  assert.deepEqual(icons(view).filter(name => name.startsWith("box")), ["box.svg", "box-checked.svg", "box.svg", "box-dropped.svg"]);
});

test("IMPROVE has a tab, and a long lesson is read whole", async () => {
  APP.shared = {};
  const lesson = { id: "l1", kind: "recovery", repo: "acme/widget", branch: "main", topic: "Cache", body: "Clear…", created: new Date().toISOString() };
  const view = await open(1200, snapshot({ improve: [lesson] }));
  const plain = APP.exec;
  APP.exec = (args, opts) => args.includes("improve") ? { code: 0, stdout: JSON.stringify({ body: "Clear it first." }), stderr: "" } : plain(args, opts);
  key(view, "6");
  await settle();
  assert.ok(texts(view).includes("Clear it first."));
  assert.ok(texts(view).some(text => text.startsWith("Recovery · acme/widget · main")));
});

test("a bermuda whose snapshot has neither still works", async () => {
  const old = snapshot({ checklists: [{ ...list, ticked: undefined, dropped: undefined }] });
  delete old.improve; delete old.totals.improve;
  const view = await open(1200, old);
  press(view, "tab-checklists");
  assert.ok(texts(view).includes("And 1 more"));
  press(view, "tab-improve");
  assert.ok(texts(view).includes("No lessons yet"));
});
