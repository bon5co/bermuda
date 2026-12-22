// The Bermuda board as a pane: what ran, what is running, what is stuck on you.

import { View, div } from "gpui-kit";
import { h_flex, v_flex, Input, InputState, ScrollHandle, TextView } from "gpui-base";
import { checking, focused, home, nextCommand, panes, props, run, setShared, settings, shared, spaces, terminals, theme, window } from "herdr";
import { Client, INSTALL, NotFound, PATH_KEY, candidates, chosenPath, said, tooOld } from "./client.js";
import { CUT, EMPTY, LISTS, TABS, WORD, clearedCount, needs, needsAll, needsCount } from "./lists.js";
import { detail } from "./details.js";
import { button, empty, heading, icon, iconButton, more, para } from "./ui.js";
import { count } from "./words.js";

const POLL = 5000;         // while the pane is on screen
const ASIDE = 30000;       // while its tab is not the one shown
const WIDE = 760;          // list and details side by side from here
const KEYS = { up: "prev", down: "next", k: "prev", j: "next", enter: "open", escape: "back",
  left: "left", right: "right", tab: "other",
  1: "runs", 2: "jobs", 3: "threads", 4: "checklists", 5: "alog", 6: "improve" };
const CLEARED = "bermuda.cleared"; // what was cleared from the needs-you box, kept by the app
const ANSWERS = ["left", "right", "other"]; // keys that mean something only to an open question

// The time of reading changes on every read; nothing else means nothing to draw.
const withoutTime = text => text.replace(/"generated_at":"[^"]*",?/, "");
const same = (a, b) => a?.kind === b?.kind && a?.id === b?.id;

const canResume = r => r.is_flow && ["parked", "failed"].includes(r.outcome);
const canClose = r => r.is_flow && r.space_open && r.outcome !== "running";

// Another machine's terminals are listed with its name in front, "vps/t7".
const isHere = address => Boolean(address) && !String(address).includes("/");

export default class Bermuda extends View {
  init(_props, cx) {
    this.client = new Client();
    this.phase = "loading";
    this.snap = null;
    this.pending = new Map();   // what was asked for and has not shown up yet
    this.failures = [];
    this.logs = new Map();      // thread id -> its messages
    this.lessons = new Map();   // lesson id -> its whole text
    this.tab = TABS.find(tab => tab.id === localStorage.getItem("tab"))?.id ?? "runs";
    this.handle = cx.focus_handle();
    this.keepKey = cx.focus_handle();  // the two answers to "close this space?"
    this.closeKey = cx.focus_handle();
    this.mark = "keep";
    this.scroll = ScrollHandle.new();
    this.path = InputState.new({ placeholder: "~/bin/bermuda", value: shared(PATH_KEY) ?? "" });
    this.path.on("submit", (_e, cx) => this.usePath(this.path.value(), cx));
    this.path.on("focus", (_e, cx) => { this.typing = true; cx.notify(); });
    this.path.on("blur", (_e, cx) => { this.typing = false; cx.notify(); });
    if (checking()) return;
    this.refresh(cx);
    this.client.sweep().catch(() => {});
    cx.timer.every(1000, cx => this.tick(cx));
    cx.spawn(async cx => {
      for (;;) {
        const name = await nextCommand();
        cx.notify(); // Ends the loop of a build that was replaced, before it acts on what it last knew.
        this.command(name, cx);
      }
    });
  }

  // ---- reading

  // A pane in a tab that is not shown keeps its timers, so it reads less often there.
  aside() {
    const mine = panes().filter(pane => pane.mod === "bermuda");
    const shown = spaces().find(space => space.active)?.tabs.find(tab => tab.active)?.id;
    return mine.length > 0 && !mine.some(pane => pane.tab === shown);
  }

  tick(cx) {
    if (window()?.visible === false) { this.hidden = true; return; }
    if (Date.now() - (this.readAt ?? 0) >= (this.aside() ? ASIDE : POLL)) this.refresh(cx);
  }

  refresh(cx) {
    if (this.reading) { this.again = true; return; }
    this.reading = true;
    this.readAt = Date.now();
    cx.spawn(async cx => {
      const before = [this.phase, this.error, this.minute].join();
      let changed = false;
      try {
        const result = await this.client.call(["board", "--json"]);
        if (result.code === 0) {
          const text = withoutTime(result.stdout);
          changed = text !== this.text;
          if (changed) this.take(JSON.parse(result.stdout));
          this.text = text;
          this.snapAt = Date.now();
          this.phase = "ready";
          this.error = null;
        } else if (tooOld(result)) {
          this.phase = "old";
        } else {
          this.error = said(result);
          this.phase = this.snap ? "ready" : "error";
        }
      } catch (error) {
        if (error instanceof NotFound) this.phase = "missing";
        else {
          this.error = error instanceof SyntaxError ? "bermuda answered something this pane can't read." : String(error.message ?? error);
          this.phase = this.snap ? "ready" : "error";
        }
      } finally {
        this.reading = false;
        this.readAt = Date.now();
        this.minute = Math.floor(Date.now() / 60000);
      }
      this.readLog(cx);
      if (changed || before !== [this.phase, this.error, this.minute].join()) cx.notify();
      if (this.again) { this.again = false; this.refresh(cx); }
    });
  }

  take(snap) {
    // A bermuda from before these were in the snapshot.
    snap.improve ??= [];
    snap.totals.improve ??= 0;
    for (const list of snap.checklists) { list.ticked ??= []; list.dropped ??= []; }
    this.snap = snap;
    for (const [key, { since, known }] of this.pending) {
      const [what, id] = [key.slice(0, key.indexOf(":")), key.slice(key.indexOf(":") + 1)];
      const seen = what === "job" ? snap.runs.some(r => r.job === id && !known.has(r.id) && Date.parse(r.started_at) >= since - 1500)
        : what === "resume" ? snap.runs.some(r => r.id === id && r.outcome === "running")
        : what === "start" && snap.scheduler.running;
      if (seen) this.pending.delete(key);
    }
    if (this.confirming && !this.asked) this.withdraw(); // The run went on, or its space is closed.
  }

  soon(cx) { for (const ms of [400, 1500, 3000]) cx.timer.after(ms, cx => this.refresh(cx)); }

  threadShown() {
    const { shown } = this;
    if (!shown) return null;
    if (shown.kind === "thread") return shown.id;
    return shown.kind === "run" ? this.snap.runs.find(r => r.id === shown.id)?.thread : null;
  }

  // The thread on screen, read again only once something was said in it.
  readLog(cx) {
    this.readLesson(cx);
    const id = this.threadShown();
    if (!id || this.phase !== "ready") return;
    const size = this.snap.threads.find(thread => thread.id === id)?.messages ?? "closed";
    const old = this.logs.get(id);
    if (old?.reading || (old && old.size === size && !old.error)) return;
    const log = { ...(old ?? {}), size, reading: true };
    this.logs.set(id, log);
    cx.spawn(async cx => {
      try {
        const result = await this.client.call(["thread", "log", "--thread", id, "--json", "--limit", "50", "--since", "168h"]);
        if (result.code !== 0) throw new Error(said(result));
        log.messages = (JSON.parse(result.stdout) ?? []).map(m => ({ who: m.By.Name, kind: m.Kind, at: m.CreatedAt,
          body: m.Body || m.Resource })).reverse();
        log.error = null;
      } catch (error) { log.error = String(error.message ?? error); }
      log.reading = false;
      cx.notify();
    });
  }

  // The snapshot cuts long texts. A lesson has no limit, so the one shown is read whole.
  readLesson(cx) {
    const { shown } = this;
    const one = shown?.kind === "lesson" && this.phase === "ready" && this.snap.improve.find(x => x.id === shown.id);
    if (!one || !one.body.endsWith("…")) return;
    const old = this.lessons.get(one.id);
    if (old?.reading || old?.of === one.body) return;
    const kept = { ...(old ?? {}), of: one.body, reading: true };
    this.lessons.set(one.id, kept);
    cx.spawn(async cx => {
      try {
        const result = await this.client.call(["improve", "read", one.id, "--json"]);
        if (result.code !== 0) throw new Error(said(result));
        kept.body = JSON.parse(result.stdout).body;
        kept.error = null;
      } catch (error) { kept.error = String(error.message ?? error); }
      kept.reading = false;
      cx.notify();
    });
  }

  lesson(one) {
    const kept = this.lessons.get(one.id);
    return { body: kept?.of === one.body && kept.body ? kept.body : one.body, error: kept?.error };
  }

  log(id) { const log = this.logs.get(id); return log?.messages || log?.error ? log : null; }

  // ---- where a run is

  runOf(target) { return target?.kind === "run" ? this.snap.runs.find(r => r.id === target.id) ?? null : null; }

  terminalsIn(r) {
    const live = terminals().filter(one => one.state === "live" && isHere(one.address));
    return live.filter(one => {
      const of = one.labels?.["bermuda.run"] ?? "";
      return of === r.id || of.startsWith(`${r.id}-`) || `hc:${one.address}` === r.terminal
        || (Boolean(r.space) && one.labels?.["bermuda.space"] === r.space);
    });
  }

  terminalOf(r) {
    const all = this.terminalsIn(r), own = all.filter(one => one.labels?.["bermuda.run"]);
    return own.find(one => one.status === "blocked") ?? own.at(-1) ?? all[0] ?? null;
  }

  whereNote(r) {
    if (r.outcome !== "running" && !r.needs_you) return null;
    if (r.terminal && !r.terminal.startsWith("hc:")) return "This run is in the herdr TUI, not in this window.";
    return r.needs_you && !r.is_flow && !this.terminalOf(r) ? "Its terminal is closed." : null;
  }

  goTo(r) {
    const terminal = this.terminalOf(r)?.address;
    if (!terminal) return;
    if (panes().some(pane => pane.terminal === terminal)) run("pane.focus", { terminal });
    else run("terminal.keep", { terminal, place: "tab" });
  }

  goButton(t, r, prefix, primary) {
    const terminal = this.terminalOf(r)?.address;
    if (!terminal) return null;
    const label = panes().some(pane => pane.terminal === terminal) ? "Go to agent" : "Open terminal";
    return button(t, `${prefix}-go-${r.id}`, label, () => this.goTo(r), { primary, name: `${label}: ${r.job_name}` });
  }

  resumeButton(t, r, prefix, primary) {
    if (!canResume(r)) return null;
    const busy = this.pending.has(`resume:${r.id}`);
    return button(t, `${prefix}-resume-${r.id}`, busy ? "Resuming" : "Resume", cx => this.resumeRun(r, cx), { primary, busy, name: `Resume ${r.job_name}` });
  }

  againButton(t, r, prefix, primary) {
    const job = this.snap.jobs.find(one => one.id === r.job);
    if (!job || r.outcome === "running") return null;
    const busy = this.pending.has(`job:${job.id}`) || job.last?.outcome === "running";
    return button(t, `${prefix}-again-${r.id}`, busy ? "Starting" : "Run again", cx => this.runJob(job, cx), { primary, busy, name: `Run ${job.name} again` });
  }

  // The one thing to do about a run that needs somebody.
  mainAction(t, r, prefix) {
    const waiting = r.outcome === "running" || r.park_reason === "blocked";
    return (waiting && this.goButton(t, r, prefix, true)) || this.resumeButton(t, r, prefix, true)
      || this.goButton(t, r, prefix, true) || this.againButton(t, r, prefix, true);
  }

  runActions(t, r) {
    const go = this.goButton(t, r, "detail", r.outcome === "running" || r.park_reason === "blocked");
    const resume = this.resumeButton(t, r, "detail", !(go && r.park_reason === "blocked"));
    const closing = this.pending.has(`close:${r.id}`);
    // Pressing it leaves the keyboard on a button that is no longer there.
    const ask = cx => { this.askClose(r, cx); this.handle.focus(); };
    const close = canClose(r) && this.asked?.id !== r.id
      ? button(t, `detail-close-${r.id}`, closing ? "Closing" : "Close space", ask, { busy: closing, name: `Close the space of ${r.job_name}` }) : null;
    return [go, resume, r.is_flow ? null : this.againButton(t, r, "detail", r.needs_you && !go), close].filter(Boolean);
  }

  // ---- doing

  fail(title, message, cx) {
    this.failures = [...this.failures.filter(f => f.title !== title), { title, message: message.replaceAll(home(), "~") }].slice(-3);
    cx.notify();
  }

  // Marks what was asked for, does it, and says so if it went wrong. Nothing here
  // holds up the pane. The mark is this one's own: a launch can still be ending when
  // the same job is started again.
  act(key, title, cx, work) {
    if (this.pending.has(key)) return;
    const mark = { since: Date.now(), known: new Set(this.snap?.runs.map(r => r.id)) };
    this.pending.set(key, mark);
    this.failures = this.failures.filter(f => f.title !== title);
    this.soon(cx);
    cx.spawn(async cx => {
      let message = null;
      try { message = await work(); }
      catch (error) { message = error instanceof NotFound ? "bermuda is no longer where it was." : String(error.message ?? error); }
      if (this.pending.get(key) === mark) this.pending.delete(key);
      if (message) this.fail(title, message, cx);
      this.refresh(cx);
      cx.notify();
    });
    cx.notify();
  }

  short(args) {
    return async () => { const result = await this.client.call(args); return result.code === 0 ? null : said(result); };
  }

  runJob(job, cx) {
    this.act(`job:${job.id}`, `Couldn't run ${job.name}`, cx, () => this.client.launch(["job", "run", job.id], this.snap));
  }

  // A job knows its folder. A flow started by hand ran where it was called, and only
  // its agents' terminals still say where that was. Bermuda runs on this computer, so
  // the folder of a terminal on another one is no folder for it.
  resumeRun(r, cx) {
    this.withdraw();
    const at = focused();
    const folder = terminals().find(one => isHere(one.address) && one.labels?.["bermuda.run"]?.startsWith(`${r.id}-`))?.cwd
      ?? (isHere(at?.terminal) ? at.cwd : null) ?? spaces().find(space => space.active && !space.machine)?.folder;
    this.act(`resume:${r.id}`, `Couldn't resume ${r.job_name}`, cx, () => this.client.launch(["flow", "resume", r.id], this.snap, folder || home()));
  }

  // Closing ends terminals, so it asks; with none open there is nothing to ask about.
  askClose(r, cx) {
    if (!this.terminalsIn(r).length) { this.closeRun(r, cx); return; }
    this.withdraw();
    this.confirming = r.id;
  }

  // The run the open question is about. A question nobody can see is not open, and
  // neither is one about a space that can no longer be closed.
  get asked() {
    const r = this.confirming && this.shown?.id === this.confirming ? this.runOf(this.shown) : null;
    return r && canClose(r) ? r : null;
  }

  // Which answer Enter gives: "keep" until it is moved. The keyboard can also be on one
  // of the two buttons itself, and then it is that one.
  get marked() {
    return this.keepKey.is_focused() ? "keep" : this.closeKey.is_focused() ? "close" : this.mark;
  }

  moveMark(name) {
    const next = name === "left" ? "keep" : name === "right" ? "close" : this.marked === "keep" ? "close" : "keep";
    this.takeKeyboardBack();
    this.mark = next;
  }

  takeKeyboardBack() { if (this.keepKey.is_focused() || this.closeKey.is_focused()) this.handle.focus(); }

  // Takes the question away with nothing closed. Its own controls are the only yes;
  // moving on to something else is a no.
  withdraw() {
    this.takeKeyboardBack();
    this.confirming = null;
    this.mark = "keep";
  }

  closeRun(r, cx) {
    this.withdraw();
    this.act(`close:${r.id}`, `Couldn't close the space of ${r.job_name}`, cx, this.short(["flow", "close", r.id]));
  }

  start(cx) { this.act("start:", "Couldn't start the scheduler", cx, this.short(["start"])); }

  usePath(path, cx) {
    setShared(PATH_KEY, path.trim() || null);
    this.phase = "loading";
    this.handle.focus();
    this.refresh(cx);
    cx.notify();
  }

  // ---- what is on screen, worked out from state alone: a key can come before the
  // frame that the last one asked for, and a covered window draws none at all.

  get ready() { return this.phase === "ready" && Boolean(this.snap); }

  get room() {
    const zoom = settings().zoom || 1;
    return { width: (this.size?.width ?? 420 * zoom) / zoom, height: (this.size?.height ?? 700 * zoom) / zoom };
  }

  get wide() { return this.room.width >= WIDE && this.tab !== "alog"; }

  // What the details side shows: what was picked, else the row that was first when
  // there was a side to fill. It stays that one, not the first row: a run that starts
  // later is news for the list, and must not slide under a button or a key.
  get shown() {
    if (!this.ready) return null;
    if (this.detail || !this.wide) return this.detail;
    return this.first ??= LISTS[this.tab](this).find(one => one.open)?.target ?? null;
  }

  // The needs-you rows that fit, all of them once asked for.
  needsShown() {
    const all = needs(this), fit = Math.max(1, Math.min(5, Math.floor(this.room.height * 0.4 / 50)));
    const folds = all.length > fit + 1;
    return { all, folds, rows: folds && !this.allNeeds ? all.slice(0, fit) : all };
  }

  // Clearing hides a row here and changes nothing in Bermuda. What is new since, a job's
  // next parked run included, shows up as ever. Keys of rows that are gone are dropped.
  isCleared(one) { return Boolean(one.key) && (shared(CLEARED) ?? []).includes(one.key); }

  clearNeeds() {
    this.withdraw();
    setShared(CLEARED, needsAll(this).map(one => one.key).filter(Boolean));
    this.allNeeds = false;
    this.cursor = null;
  }

  // Every row the keyboard can stand on, top to bottom.
  walk() {
    if (!this.ready || (this.detail && !this.wide)) return [];
    const rows = LISTS[this.tab](this).map((one, index) => ({ ...one, index })).filter(one => !one.head);
    return [...this.needsShown().rows, ...rows];
  }

  // ---- moving around

  pick(tab) {
    this.tab = tab;
    this.putAway();
    this.cursor = null;
    localStorage.setItem("tab", tab);
  }

  show(target, tab, cx) {
    if (tab && tab !== this.tab) this.pick(tab);
    if (!same(target, this.detail)) this.withdraw();
    this.detail = target;
    this.readLog(cx);
  }

  // Nothing picked. The details start over on the row that is first now.
  putAway() {
    this.withdraw();
    this.detail = null;
    this.first = null;
  }

  command(name, cx) {
    const { shown } = this, walk = this.walk(), r = this.runOf(shown);
    if (TABS.some(tab => tab.id === name)) { this.pick(name); this.readLog(cx); }
    else switch (name) {
      case "focus": this.handle.focus(); break;
      case "refresh": this.refresh(cx); break;
      case "next": case "prev": {
        this.withdraw();
        const at = walk.findIndex(one => one.id === this.cursor);
        const row = walk[at < 0 ? 0 : Math.min(walk.length - 1, Math.max(0, at + (name === "next" ? 1 : -1)))];
        this.cursor = row?.id ?? null;
        if (row?.index !== undefined) this.scroll.scroll_to_item(row.index);
        break;
      }
      case "left": case "right": case "other": if (this.asked) this.moveMark(name); break;
      case "open":
        if (!this.asked) walk.find(one => one.id === this.cursor)?.open?.(cx);
        else if (this.marked === "close") this.closeRun(r, cx);
        else this.withdraw();
        break;
      case "back":
        if (this.asked) this.withdraw();
        else if (this.detail) this.putAway();
        else if (this.cursor) this.cursor = null;
        else this.putAway();
        break;
      case "run": {
        const id = shown?.kind === "job" ? shown.id : r?.job;
        const job = this.ready && this.snap.jobs.find(one => one.id === id);
        if (job && job.last?.outcome !== "running") this.runJob(job, cx);
        break;
      }
      case "go": if (r) this.goTo(r); break;
      case "resume": if (r && canResume(r)) this.resumeRun(r, cx); break;
      case "close": if (r && canClose(r)) this.askClose(r, cx); break;
      case "clear": if (this.ready) this.clearNeeds(); break;
      case "uncleared": setShared(CLEARED, null); break;
      case "start": if (this.ready && !this.snap.scheduler.running) this.start(cx); break;
    }
  }

  key(event, cx) {
    if (this.typing) return;
    const { control, alt, platform } = event.modifiers ?? {};
    const name = !control && !alt && !platform && KEYS[event.key];
    if (!name || (ANSWERS.includes(name) && !this.asked)) return;
    // Enter belongs to the button the keyboard is on, if it is on one. Moving the
    // outline brings the keyboard back from there.
    if (event.key === "enter" && !this.handle.is_focused()) return;
    if (name === "next" || name === "prev") this.handle.focus();
    this.command(name, cx);
    cx.stop_propagation();
    cx.notify();
  }

  // ---- drawing

  banner(t, id, glyph, tone, title, message, action) {
    return h_flex().id(id).flex_none().w_full().px(14).py(9).gap(8).items_center().border_b(1).border_color(t.border).bg(t.raised)
      .child(h_flex().size(18).flex_none().self_start().items_center().justify_center().child(icon(glyph, 14).text_color(tone)))
      .child(v_flex().flex_1().min_w(0)
        .child(div().w_full().min_w(0).text_size(12.5).line_height("18px").font_medium().text_color(t.foreground).child(title))
        .when(Boolean(message), el => el.child(div().w_full().min_w(0).text_size(12).line_height("17px").text_color(t.muted).child(message))))
      .when(Boolean(action), el => el.child(action));
  }

  banners(t) {
    const { snap } = this, starting = this.pending.has("start:");
    return [
      ...this.failures.map((f, i) => this.banner(t, `failure-${i}`, "cross", t.ansi1, f.title, f.message,
        iconButton(t, `failure-close-${i}`, "cross", "Dismiss", () => { this.failures = this.failures.filter(one => one !== f); }))),
      ...(this.error && snap ? [this.banner(t, "stale", "alert", t.ansi1, "Can't read bermuda right now",
        `${this.error}\nShowing what it said at ${this.clockAt()}. Trying again every ${POLL / 1000} seconds.`)] : []),
      ...(snap && !snap.scheduler.running ? [this.banner(t, "stopped", "alert", t.blocked, "Scheduler stopped", "Jobs won't start on their own.",
        button(t, "start", starting ? "Starting" : "Start", cx => this.start(cx), { primary: true, busy: starting, name: "Start the scheduler" }))] : []),
      ...(snap?.errors.length ? [this.banner(t, "unread", "alert", t.ansi1, `${count(snap.errors.length, "file")} can't be read in full`, snap.errors.slice(0, 3).join("\n"))] : []),
    ];
  }

  clockAt() {
    const at = new Date(this.snapAt), two = n => String(n).padStart(2, "0");
    return `${two(at.getHours())}:${two(at.getMinutes())}`;
  }

  // Above the tabs in every one of them. It gives way only to the room there is.
  needsBox(t, compact) {
    const total = needsCount(this), hidden = compact ? 0 : clearedCount(this);
    const again = hidden ? h_flex().id("cleared").flex_none().px(10).py(4).gap(8).items_center()
      .child(div().flex_1().min_w(0).truncate().text_size(12).text_color(t.muted).child(`${hidden} cleared`))
      .child(button(t, "needs-again", "Show again", () => setShared(CLEARED, null), { name: `Show the ${hidden} cleared again` })) : null;
    if (!total) return again && again.mx(10).mt(6);
    const title = `${total} ${total === 1 ? "needs" : "need"} you`;
    const box = v_flex().id("needs").flex_none().mx(10).mt(10).p(4).rounded(10).border_1().border_color(t.blocked).bg(t.blocked + "14");
    const head = h_flex().h(28).flex_none().px(10).gap(8).items_center()
      .child(div().flex_1().min_w(0).truncate().text_size(13).font_semibold().text_color(t.foreground).child(title));
    if (compact) return box.cursor_pointer().hover(s => s.bg(t.blocked + "24"))
      .on_click((_e, cx) => { this.putAway(); cx.notify(); }).child(head.child(div().flex_none().text_size(12).text_color(t.foreground).child("Show")));
    const { all, folds, rows: shown } = this.needsShown(), limit = Math.round(this.room.height * 0.5);
    const clearable = all.some(one => one.key);
    const listed = shown.length === all.length ? more(t, all.length, total, "shown here") : [];
    const rows = v_flex().id("needs-rows").w_full().children(shown.map(one => one.draw(t, this.lit(one))));
    return box.child(head.when(clearable, el => el.child(button(t, "needs-clear", "Clear", () => this.clearNeeds(), { name: "Clear what needs you" }))))
      .child(shown.length * 50 > limit ? rows.h(limit).overflow_y_scrollbar().mode("hover") : rows)
      .when(folds, el => el.child(h_flex().px(6).py(4)
        .child(button(t, "needs-more", this.allNeeds ? "Show fewer" : `Show ${all.length - shown.length} more`, () => { this.allNeeds = !this.allNeeds; }))))
      .children(listed)
      .children(again ? [again] : []);
  }

  lit(one) { return one.id === this.cursor && this.handle.is_focused(); }

  tabs(t, width) {
    const tight = width < 440;
    const { version, scheduler } = this.snap;
    return h_flex().flex_none().h(44).px(tight ? 6 : 10).gap(tight ? 0 : 2).items_center().role("tab_list")
      .children(TABS.map(({ id, label, tight: short }, i) => {
        const on = this.tab === id;
        return div().id(`tab-${id}`).role("tab").set_position(i + 1, TABS.length).aria_selected(on).flex_none().h(28).px(tight ? 6 : 10).flex().items_center().rounded(7)
          .text_size(12.5).when(on, el => el.bg(t.selected).font_medium()).text_color(on ? t.foreground : t.muted)
          .cursor_pointer().hover(s => s.bg(on ? t.selected : t.hover).text_color(t.foreground))
          .on_click((_e, cx) => { this.pick(id); this.readLog(cx); cx.notify(); }).accessibility_label(label).child(tight && short ? short : label);
      }))
      .child(div().flex_1())
      .when(scheduler.running && width >= 520, el => el.child(div().min_w(0).truncate().px(6).text_size(11.5).text_color(t.muted)
        .child(width >= 640 ? `Scheduler on · ${version}` : "Scheduler on")));
  }

  list(t, rows) {
    const { snap, tab, shown } = this;
    return v_flex().id(`list-${tab}`).flex_1().min_h(0).min_w(0).px(4).pb(10).gap(1).overflow_y_scrollbar().mode("hover").track_scroll(this.scroll)
      .children(rows.length ? rows.map(one => one.head ? heading(t, one.head) : one.draw(t, this.lit(one), Boolean(shown) && same(one.target, shown))) : [empty(t, ...EMPTY[tab])])
      .children((CUT[tab] ?? [tab]).flatMap(what => more(t, snap[what].length, snap.totals[what], WORD[what] ?? what)));
  }

  details(t, back) {
    return v_flex().id(`detail-${this.shown.kind}-${this.shown.id}`).flex_1().min_h(0).min_w(0).pb(16).overflow_y_scrollbar().mode("hover")
      .when(back, el => el.child(h_flex().flex_none().px(14).pt(10).child(button(t, "back", `Back to ${TABS.find(tab => tab.id === this.tab).label}`, () => this.putAway()))))
      .children(detail(t, this));
  }

  // Before there is anything to show, or when there is no bermuda to ask.
  page(t, children) {
    return v_flex().id("page").flex_1().min_h(0).p(18).gap(12).overflow_y_scrollbar().mode("hover").children(children.filter(Boolean));
  }

  code(t, id, text) {
    return div().w_full().max_w(560).flex_none().px(12).py(9).rounded(8).border_1().border_color(t.border)
      .child(TextView.markdown(id, `\`${text}\``).selectable(true));
  }

  absent(t) {
    const big = text => div().w_full().min_w(0).text_size(15).line_height("21px").font_semibold().text_color(t.foreground).child(text);
    const retry = button(t, "again", "Check again", cx => { this.phase = "loading"; this.refresh(cx); }, { primary: true });
    const short = path => path.replace(home(), "~");
    switch (this.phase) {
      case "loading": return this.page(t, [h_flex().gap(8).items_center().text_size(12.5).text_color(t.muted).child(icon("spinner", 13).spin(900)).child("Reading the board")]);
      case "error": return this.page(t, [big("Bermuda can't read its records"), para(t, this.error ?? "", t.foreground), h_flex().child(retry)]);
      case "old": return this.page(t, [big("This bermuda is too old for the pane"), para(t, "It needs 4.0.0 or newer. Update it in a terminal:", t.muted), this.code(t, "update", INSTALL), h_flex().child(retry)]);
      default: {
        const own = chosenPath(), fixed = Boolean(props()?.bermuda);
        return this.page(t, [
          big(own ? `There is no bermuda at ${short(own)}` : "Bermuda isn't installed"),
          !own && para(t, "Install it in a terminal (needs Go), then check again:", t.muted),
          !own && this.code(t, "install", INSTALL),
          h_flex().gap(8).child(retry).when(Boolean(own) && !fixed, el => el.child(button(t, "usual", "Look in the usual places", cx => { this.path.set_value(""); this.usePath("", cx); }))),
          !fixed && v_flex().w_full().max_w(560).pt(8).gap(6)
            .child(para(t, own ? "Use another path" : "Installed somewhere else? Give its path.", t.muted))
            .child(h_flex().w_full().gap(8).items_center()
              .child(div().flex_1().min_w(0).child(Input.new(this.path).h(30).px(10).rounded(8).border_1().border_color(this.typing ? t.accent : t.input).bg(t.raised).text_size(12.5).text_color(t.foreground)))
              .child(button(t, "use-path", "Use this path", cx => this.usePath(this.path.value(), cx)))),
          !own && para(t, `Looked on the PATH and for ${candidates().slice(1).map(short).join(" and ")}`, t.muted),
        ]);
      }
    }
  }

  board(t, width) {
    const { wide } = this, compact = !wide && Boolean(this.detail);
    const rows = LISTS[this.tab](this), box = this.needsBox(t, compact);
    if (compact) return [box, this.details(t, true)];
    if (!wide || !rows.length) return [box, this.tabs(t, width), this.list(t, rows)];
    return [box, this.tabs(t, width), h_flex().flex_1().min_h(0).w_full().items_start().border_t(1).border_color(t.border)
      .child(v_flex().w(Math.round(Math.min(460, width * 0.44))).h_full().min_h(0).flex_none().pt(4).child(this.list(t, rows)))
      .child(v_flex().flex_1().min_w(0).h_full().min_h(0).border_l(1).border_color(t.border)
        .when(Boolean(this.shown), el => el.child(this.details(t, false))))];
  }

  render(cx) {
    const t = theme(), { ready } = this;
    if (this.hidden && window()?.visible) { this.hidden = false; this.refresh(cx); }
    return v_flex().id("bermuda").size_full().min_h(0).overflow_hidden().bg(t.surface).text_color(t.foreground).text_size(13)
      .on_size_change((size, cx) => { this.size = size; cx.notify(); })
      .track_focus(this.handle).on_key_down((event, cx) => this.key(event, cx))
      .children(ready ? this.banners(t) : [])
      .children((ready ? this.board(t, this.room.width) : [this.absent(t)]).filter(Boolean));
  }
}
