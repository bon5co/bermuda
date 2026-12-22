// What each tab lists. Every function returns rows as { id, open, draw }, so the
// keyboard and the pointer walk the same list.

import { div } from "gpui-kit";
import { h_flex, v_flex } from "gpui-base";
import { button, icon, mark, para, row } from "./ui.js";
import { ago, agoLong, brief, count, fault, outcome, reason, runLine, schedule, took, when } from "./words.js";

export const TABS = [
  { id: "runs", label: "Runs", back: "Runs" },
  { id: "jobs", label: "Jobs", back: "Jobs" },
  { id: "threads", label: "Threads", back: "Threads" },
  { id: "checklists", label: "Checklists", tight: "Lists", back: "Checklists" },
  { id: "alog", label: "A.LOG", back: "A.LOG" },
  { id: "improve", label: "IMPROVE", back: "IMPROVE" },
];

function item(view, kind, id, draw) {
  const open = cx => view.show({ kind, id }, null, cx);
  return { id: `${kind}-${id}`, target: { kind, id }, open, draw: (t, focused, selected) => draw(t, { open, focused, selected }) };
}

const runs = view => view.snap.runs.map(run => item(view, "run", run.id, (t, state) => row(t, `run-${run.id}`, {
  ...state, glyph: mark(t, run.outcome), title: run.job_name, aside: ago(run.started_at), line: runLine(run),
  tone: run.outcome === "failed" ? t.ansi1 : t.muted,
})));

// With the scheduler stopped there is no next time, only a schedule.
export function jobLine(job, { generated_at, scheduler }) {
  const last = !job.last ? "never run" : job.last.outcome === "running" ? `running for ${took(job.last.started_at)}`
    : `${outcome(job.last.outcome).toLowerCase()} ${agoLong(job.last.started_at)}`;
  if (job.finished) return `Finished ${agoLong(job.last.started_at)}`;
  if (!job.enabled) return `Paused · ${last}`;
  const next = job.schedule === "manual" ? "Runs when asked"
    : job.next_run && scheduler.running ? `Next ${when(job.next_run, generated_at)}` : schedule(job.schedule);
  return `${next} · ${last}`;
}

export function runNow(t, view, job, id = `now-${job.id}`) {
  const busy = view.pending.has(`job:${job.id}`);
  const live = job.last?.outcome === "running";
  return button(t, id, busy ? "Starting" : live ? "Running" : "Run now", cx => view.runJob(job, cx),
    { busy: busy || live, name: `Run ${job.name} now` });
}

function jobs(view) {
  const { snap } = view;
  const one = job => item(view, "job", job.id, (t, state) => row(t, `job-${job.id}`, {
    ...state, glyph: mark(t, job.last?.outcome), title: job.name, line: jobLine(job, snap),
    dimmed: !job.enabled, extra: runNow(t, view, job),
  }));
  const flow = f => item(view, "flow", f.id, (t, state) => row(t, `flow-${f.id}`, {
    ...state, glyph: mark(t, f.error ? "broken" : f.last?.outcome), title: f.id,
    line: f.error ? `Can't run: ${fault(f.error).split("\n")[0]}` : [count(f.steps, "step"), f.about].filter(Boolean).join(" · "),
    tone: f.error ? t.ansi1 : t.muted,
  }));
  const current = snap.jobs.filter(job => !job.finished), finished = snap.jobs.filter(job => job.finished);
  return [
    ...current.map(one),
    ...(snap.flows.length ? [{ id: "head-flows", head: "Flows" }, ...snap.flows.map(flow)] : []),
    ...(finished.length ? [{ id: "head-finished", head: "Finished one-time jobs" }, ...finished.map(one)] : []),
  ];
}

const threads = view => view.snap.threads.map(thread => item(view, "thread", thread.id, (t, state) => row(t, `thread-${thread.id}`, {
  ...state, title: thread.id, aside: ago(thread.last_at),
  line: [count(thread.messages, "message"), thread.about].filter(Boolean).join(" · "),
})));

const waiting = list => {
  const who = [...new Set(list.open.filter(i => i.blocked_on).map(i => i.blocked_on))];
  return list.blocked ? `${list.blocked} waiting on ${who.join(", ")}` : null;
};

const checklists = view => view.snap.checklists.map(list => item(view, "checklist", list.name, (t, state) => row(t, `check-${list.name}`, {
  ...state, title: list.title || list.name, aside: ago(list.updated),
  line: [`${list.done} of ${list.total} done`, waiting(list), list.repo && `${list.repo} · ${list.branch}`].filter(Boolean).join(" · "),
  tone: list.blocked ? t.foreground : t.muted,
})));

const alog = view => view.snap.alog.map(entry => ({
  id: `alog-${entry.id}`,
  draw: (t, focused) => v_flex().id(`alog-${entry.id}`).w_full().max_w(760).flex_none().px(10).py(9).gap(3).rounded(8)
    .border_1().border_color(focused ? t.accent : "#00000000")
    .child(h_flex().w_full().gap(8).items_center()
      .child(div().flex_1().min_w(0).truncate().text_size(13).font_medium().text_color(t.foreground).child(entry.topic))
      .child(div().flex_none().text_size(11.5).text_color(t.muted).child(ago(entry.created))))
    .child(div().w_full().min_w(0).truncate().text_size(11.5).text_color(t.muted).child(`${entry.repo} · ${entry.branch}`))
    .child(para(t, entry.body)),
}));

const KIND = { discovery: "Discovery", mistake: "Mistake", recovery: "Recovery" };
export const lessonLine = one => [KIND[one.kind], one.repo, one.branch].filter(Boolean).join(" · ");

const improve = view => view.snap.improve.map(one => item(view, "lesson", one.id, (t, state) => row(t, `lesson-${one.id}`, {
  ...state, title: one.topic, aside: ago(one.created), line: lessonLine(one),
})));

export const LISTS = { runs, jobs, threads, checklists, alog, improve };

export const EMPTY = {
  runs: ["No runs yet", "A run shows up here when a job or a flow starts."],
  jobs: ["No jobs yet", "Add one: bermuda job add --id nightly --prompt 'Triage new reports' --cron '0 4 * * *'"],
  threads: ["No threads yet", "Start one: bermuda thread new widget"],
  checklists: ["Nothing open", "Start one: bermuda check new 'Ship the widget'"],
  alog: ["No updates yet", "Agents write here: bermuda alog write --topic 'Release' --body 'What changed'"],
  improve: ["No lessons yet", "Agents write here: bermuda improve write --kind recovery --topic 'Cache' --body 'What failed and what fixed it'"],
};

// The lists of a tab that can be cut, where that is not just the one it is named after,
// and what is in a list, where that is not its name.
export const CUT = { jobs: ["jobs", "flows"] };
export const WORD = { alog: "updates", improve: "lessons" };

// What waits on a person: an agent sitting at a question first, then parked runs,
// then checklist items with somebody's name on them. `key` is what Clear remembers a
// row by: the run, or the words of the item, since an item's number moves. An agent at
// a question has none. It is waiting this minute, so it can't be cleared away.
export function needsAll(view) {
  const { snap } = view;
  const asking = snap.runs.filter(run => run.outcome === "running" && view.terminalOf(run)?.status === "blocked");
  const parked = snap.runs.filter(run => run.needs_you)
    .sort((a, b) => Number(b.park_reason === "blocked") - Number(a.park_reason === "blocked"));
  return [
    ...asking.map(run => needRun(view, run, reason("blocked"))),
    ...parked.map(run => ({ ...needRun(view, run, runLine(run) + (run.earlier ? `, ${run.earlier + 1} times` : "")), key: `run:${run.id}` })),
    ...snap.checklists.flatMap(list => list.open.filter(i => i.blocked_on)
      .map(i => ({ ...needItem(view, list, i), key: `item:${list.name}:${i.text}` }))),
  ];
}

export const needs = view => needsAll(view).filter(one => !view.isCleared(one));
export const clearedCount = view => needsAll(view).filter(one => view.isCleared(one)).length;

export const needsCount = view => view.snap.needs_you - clearedCount(view)
  + view.snap.runs.filter(run => run.outcome === "running" && view.terminalOf(run)?.status === "blocked").length;

const needRow = (t, id, { glyph, title, aside, line, action, open, focused }) =>
  h_flex().id(id).w_full().min_h(48).flex_none().px(10).py(6).gap(8).items_center().rounded(8)
    .border_1().border_color(focused ? t.accent : "#00000000")
    .cursor_pointer().hover(s => s.bg(t.blocked + "1c")).on_click((_e, cx) => { open(cx); cx.notify(); })
    .child(h_flex().size(18).flex_none().items_center().justify_center().child(icon(glyph, 14).text_color(t.blocked)))
    .child(v_flex().flex_1().min_w(0).gap(1)
      .child(h_flex().w_full().gap(8).items_center()
        .child(div().min_w(0).truncate().text_size(13).font_medium().text_color(t.foreground).child(title))
        .when(Boolean(aside), el => el.child(div().flex_none().text_size(11.5).text_color(t.muted).child(aside))))
      .child(div().w_full().min_w(0).text_size(12).line_height("17px").text_color(t.foreground).child(brief(line, 100))))
    .when(Boolean(action), el => el.child(action));

function needRun(view, run, line) {
  const open = cx => view.show({ kind: "run", id: run.id }, "runs", cx);
  return { id: `need-${run.id}`, open, draw: (t, focused) => needRow(t, `need-${run.id}`, {
    glyph: run.park_reason === "blocked" || run.outcome === "running" ? "person" : "pause",
    title: run.job_name, aside: ago(run.started_at), line, open, focused,
    action: view.mainAction(t, run, "need"),
  }) };
}

function needItem(view, list, i) {
  const open = cx => view.show({ kind: "checklist", id: list.name }, "checklists", cx);
  const id = `need-${list.name}-${i.index}`;
  return { id, open, draw: (t, focused) => needRow(t, id, {
    glyph: "person", title: i.text, line: `Waiting on ${i.blocked_on}${i.why ? `: ${i.why}` : ""}`, open, focused,
    action: button(t, `${id}-view`, "View list", open),
  }) };
}
