// Loads the real mod (herdr-mods/bermuda/mods/bermuda/main.js) with stand-ins for
// "gpui-kit", "gpui-base" and "herdr", and drives it the way the app does.
// MOD_DIR picks another copy to test. Needs node 22.15 or newer, and no packages.
import { registerHooks } from "node:module";
import { fileURLToPath, pathToFileURL } from "node:url";
import { resolve } from "node:path";

const DIR = resolve(process.env.MOD_DIR ?? fileURLToPath(new URL("../bermuda/mods/bermuda", import.meta.url)));

globalThis.APP = {
  now: { snapshot: null }, execs: [], hcs: [], ran: [], terminals: [], panes: [], spaces: [],
  focused: null, visible: true, props: {}, shared: {}, hc: null, exec: null,
};

const KIT = `
class El {
  constructor(kind) { this.kind = kind; this.kids = []; this.on = {}; this.is = {}; }
}
const chain = kind => new Proxy(new El(kind), { get(el, key, self) {
  if (key in el || typeof key === "symbol") return el[key];
  if (key === "child") return one => { el.kids.push(one); return self; };
  if (key === "children") return many => { el.kids.push(...many); return self; };
  if (key === "when") return (yes, then) => yes ? then(self) : self;
  if (key.startsWith("on_")) return handler => { el.on[key] = handler; return self; };
  return (...args) => { if (typeof args[0] !== "function") el.is[key] = args.length ? args[0] : true; return self; };
} });
export class View {}
export const div = () => chain("div"), h_flex = div, v_flex = div;
export const svg = path => chain("svg:" + path);
export const Button = { new: id => chain("button").id(id) };
export const Input = { new: () => chain("input") };
export const InputState = { new: ({ value }) => ({ text: value, on() {}, value() { return this.text; }, set_value(v) { this.text = v; } }) };
export const ScrollHandle = { new: () => ({ scroll_to_item() {} }) };
export const TextView = { markdown: () => chain("text") };
`;
const HERDR = `
const A = globalThis.APP;
export const checking = () => false, home = () => "/h", props = () => A.props, focused = () => A.focused;
export const panes = () => A.panes, spaces = () => A.spaces, terminals = () => A.terminals;
export const settings = () => ({ zoom: 1 }), window = () => ({ platform: "macos", visible: A.visible });
export const shared = key => A.shared[key], setShared = (key, value) => { A.shared[key] = value; };
export const theme = () => new Proxy({}, { get: (_, name) => String(name) });
export const run = (name, args) => { A.ran.push([name, args]); };
export const nextCommand = () => new Promise(() => {});
export const exec = async (cmd, args, opts) => { A.execs.push(args); return A.exec(args, opts); };
export const hc = async args => { A.hcs.push(args); return A.hc(args); };
`;
registerHooks({
  resolve(name, context, next) {
    if (name === "gpui-kit" || name === "gpui-base") return { url: "stub:kit", shortCircuit: true, format: "module" };
    if (name === "herdr") return { url: "stub:herdr", shortCircuit: true, format: "module" };
    return next(name, context);
  },
  load(url, context, next) {
    if (url === "stub:kit") return { source: KIT, format: "module", shortCircuit: true };
    if (url === "stub:herdr") return { source: HERDR, format: "module", shortCircuit: true };
    return next(url, url.startsWith("file:") ? { ...context, format: "module" } : context);
  },
});
const store = {};
globalThis.localStorage = { getItem: key => store[key] ?? null, setItem: (key, value) => { store[key] = value; } };

const { default: Bermuda } = await import(pathToFileURL(resolve(DIR, "main.js")).href);

export const settle = async () => { for (let i = 0; i < 50; i++) await new Promise(r => setImmediate(r)); };

// One thing has the keyboard at a time. A pane that was just opened has it itself: the
// first handle it makes is its own.
let holder = null;
function focusHandle() {
  const handle = { focus() { holder = handle; }, is_focused: () => holder === handle };
  holder ??= handle;
  return handle;
}

export const cx = {
  notify() {}, stop_propagation() {},
  focus_handle: focusHandle,
  spawn: fn => { fn(cx); },
  timer: { every() {}, after() {} }, // refreshes are asked for by the test
};

export const snapshot = over => ({
  schema: 1, generated_at: new Date().toISOString(), version: "v4.0.0", bin: "/h/go/bin/bermuda", state_dir: "/h/.bermuda",
  fresh: false, scheduler: { running: true, stopped: false }, backend: { name: "hc" }, needs_you: 0,
  runs: [], jobs: [], flows: [], threads: [], checklists: [], alog: [], improve: [],
  totals: { jobs: 0, flows: 0, threads: 0, checklists: 0, alog: 0, improve: 0 }, errors: [], ...over,
});

export const aRun = (id, job, outcome, over = {}) => ({ id, job, job_name: job, trigger: "scheduled", outcome,
  started_at: new Date().toISOString(), ended_at: null, is_flow: false, space_open: false, needs_you: false, ...over });
export const aJob = (id, last) => ({ id, name: id, schedule: "manual", enabled: true, favorite: false, finished: false, model: "opus", next_run: null, last });

// A pane of the given width, showing the snapshot.
export async function open(width, snap) {
  APP.execs.length = APP.hcs.length = APP.ran.length = 0;
  APP.now.snapshot = snap;
  holder = null;
  delete store.tab; // the tab the last pane was left on
  APP.exec = args => ({ code: 0, stdout: args.includes("--json") && args.includes("board") ? JSON.stringify(APP.now.snapshot) : "[]", stderr: "" });
  const view = new Bermuda();
  view.init({}, cx);
  view.size = { width, height: 900 };
  await settle();
  return view;
}
export async function read(view, snap) { APP.now.snapshot = snap; view.refresh(cx); await settle(); }
export const key = (view, name) => view.key({ key: name, modifiers: {} }, cx);

// What is drawn: every element, depth first.
export function drawn(view) {
  const all = [];
  const walk = one => { if (one && typeof one === "object") { all.push(one); (one.kids ?? []).forEach(walk); } };
  walk(view.render(cx));
  return all;
}
export const byId = (view, id) => drawn(view).find(el => el.is.id === id);
export const press = (view, id) => byId(view, id).on.on_click({}, cx);
export const texts = view => drawn(view).flatMap(el => el.kids).filter(kid => typeof kid === "string");
export const launches = () => APP.hcs.filter(args => args[0] === "run").map(args => args.slice(args.indexOf("/h/go/bin/bermuda") + 1).join(" "));
