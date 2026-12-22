// One run, job, flow, thread or checklist, in full.

import { div } from "gpui-kit";
import { h_flex, v_flex } from "gpui-base";
import { button, heading, icon, mark, para, row } from "./ui.js";
import { jobLine, lessonLine, runNow } from "./lists.js";
import { ago, agoLong, count, fault, lower, outcome, progress, reason, runLine, schedule, took, when } from "./words.js";

const block = (...children) => v_flex().w_full().flex_none().px(14).pt(12).gap(6).children(children.filter(Boolean));
const label = (t, text) => div().flex_none().text_size(11.5).font_medium().text_color(t.muted).child(text);

function facts(t, pairs) {
  return v_flex().w_full().gap(3).children(pairs.filter(([, value]) => value).map(([name, value]) =>
    h_flex().w_full().gap(10).items_start().text_size(12.5).line_height("19px")
      .child(div().w(72).flex_none().text_color(t.muted).child(name))
      .child(div().flex_1().min_w(0).text_color(t.foreground).child(value))));
}

const title = (t, text, line, glyph, tone = t.muted) => v_flex().w_full().gap(3)
  .child(div().w_full().min_w(0).text_size(15).line_height("21px").font_semibold().text_color(t.foreground).child(text))
  .when(Boolean(line), el => el.child(h_flex().w_full().gap(4).items_start()
    .when(Boolean(glyph), row => row.child(glyph))
    .child(div().flex_1().min_w(0).text_size(12.5).line_height("18px").text_color(tone).child(line))));

function run(t, view, id) {
  const { snap } = view;
  const r = snap.runs.find(one => one.id === id);
  if (!r) return gone(t, "This run is no longer in the list", `See it with: bermuda run show ${id}`);
  const at = r.steps?.find(s => s.outcome !== "done"), steps = Boolean(r.steps?.length);
  const says = r.outcome === "parked" ? `Parked${at ? ` at ${at.id}` : ""}: ${lower(reason(r.park_reason))}`
    : r.outcome === "running" && steps ? `Running, ${progress(r)}` : outcome(r.outcome);
  // A flow's own note mostly counts the steps, which are listed below it.
  const note = steps && /^\d+\/\d+ steps/.test(r.note ?? "") ? null : r.note;
  const tone = r.outcome === "failed" ? t.ansi1 : r.outcome === "parked" ? t.foreground : t.muted;
  const buttons = view.runActions(t, r);
  return [
    block(title(t, r.job_name, says, mark(t, r.outcome), tone),
      buttons.length > 0 && h_flex().w_full().flex_wrap().gap(8).pt(4).children(buttons),
      view.asked?.id === r.id && closeQuestion(t, view, r),
      view.whereNote(r) && para(t, view.whereNote(r), t.muted)),
    note && block(label(t, "Note"), para(t, note)),
    block(facts(t, [
      ["Started", `${when(r.started_at, snap.generated_at)}, ${r.trigger === "scheduled" ? "on schedule" : "by hand"}`],
      [r.ended_at ? "Took" : "Going for", took(r.started_at, r.ended_at)],
      ["Input", r.input],
      ["Before this", r.earlier ? `Parked ${count(r.earlier, "more time")}` : null],
      ["Run", r.id],
    ])),
    steps && block(label(t, "Steps"), v_flex().w_full().gap(6).children(r.steps.map(s => step(t, s))),
      r.steps_total && para(t, `And ${r.steps_total - r.steps.length} more`, t.muted)),
    r.thread && messages(t, view, r.thread, "What the steps told each other"),
  ];
}

const step = (t, s) => h_flex().w_full().gap(6).items_start()
  .child(mark(t, s.outcome))
  .child(v_flex().flex_1().min_w(0)
    .child(h_flex().w_full().gap(8).items_center()
      .child(div().flex_1().min_w(0).truncate().text_size(12.5).text_color(s.outcome === "pending" ? t.muted : t.foreground).child(s.id))
      .child(div().flex_none().text_size(11.5).text_color(t.muted).child(s.ended_at || s.outcome === "running" ? took(s.started_at, s.ended_at) : outcome(s.outcome))))
    .when(Boolean(s.park_reason), el => el.child(para(t, reason(s.park_reason))))
    .when(Boolean(s.note), el => el.child(para(t, s.note, t.muted))));

function closeQuestion(t, view, r) {
  const open = view.terminalsIn(r).length;
  return v_flex().w_full().p(12).gap(10).rounded(8).border_1().border_color(t.input).bg(t.raised)
    .child(para(t, `Close the space of ${r.job_name} and end ${open === 1 ? "its terminal" : `its ${open} terminals`}? The run stays parked and can still be resumed.`))
    .child(h_flex().gap(8)
      .child(button(t, "close-keep", "Keep open", () => view.withdraw(), { primary: view.marked === "keep", keys: view.keepKey }))
      .child(button(t, "close-yes", "Close space", cx => view.closeRun(r, cx), { primary: view.marked === "close", keys: view.closeKey })));
}

function messages(t, view, id, name) {
  const log = view.log(id);
  const body = !log ? [para(t, "Reading the thread…", t.muted)]
    : log.error ? [para(t, log.error, t.ansi1)]
    : !log.messages.length ? [para(t, "Nothing said in the last 7 days.", t.muted)]
    : log.messages.map(m => v_flex().w_full().gap(1).pb(6)
      .child(h_flex().w_full().gap(6).items_center().text_size(11.5).text_color(t.muted)
        .child(div().min_w(0).truncate().font_medium().child(m.who)).child(div().flex_none().child(m.kind === "note" ? "" : m.kind))
        .child(div().flex_1()).child(div().flex_none().child(ago(m.at))))
      .child(para(t, m.body)));
  return block(name && label(t, name), v_flex().w_full().gap(2).children(body));
}

function job(t, view, id) {
  const { snap } = view;
  const j = snap.jobs.find(one => one.id === id);
  if (!j) return gone(t, "This job was removed", null);
  const mine = snap.runs.filter(r => r.job === id);
  return [
    block(title(t, j.name, jobLine(j, snap)), h_flex().pt(4).child(runNow(t, view, j, "detail-run-now"))),
    j.description && block(para(t, j.description)),
    block(facts(t, [["Schedule", schedule(j.schedule)], ["Flow", j.flow], ["Model", j.model], ["Job", j.id]])),
    v_flex().w_full().flex_none().px(4).pt(4).child(heading(t, "Recent runs"))
      .children(mine.length ? mine.map(r => row(t, `of-job-${r.id}`, { glyph: mark(t, r.outcome), title: when(r.started_at, snap.generated_at),
        aside: ago(r.started_at), line: runLine(r), open: cx => view.show({ kind: "run", id: r.id }, "runs", cx) }))
        : [div().px(10).child(para(t, j.last ? `None of the newest runs. Last one ${agoLong(j.last.started_at)}.` : "Never run.", t.muted))]),
  ];
}

function flow(t, view, id) {
  const f = view.snap.flows.find(one => one.id === id);
  if (!f) return gone(t, "This flow was removed", null);
  const last = f.last && view.snap.runs.find(r => r.id === f.last.run);
  return [
    block(title(t, f.id, f.error ? "Can't run until its file is fixed" : count(f.steps, "step"), f.error && mark(t, "broken"), f.error ? t.ansi1 : t.muted)),
    f.error && block(label(t, "What is wrong"), para(t, fault(f.error)), para(t, `Fix it: bermuda flow edit ${f.id}`, t.muted)),
    f.about && block(para(t, f.about)),
    !f.error && block(facts(t, [["Input", f.input || "None"], ["Start it", `bermuda flow run ${f.id}${f.input ? " --input '…'" : ""}`]])),
    last && v_flex().w_full().flex_none().px(4).pt(4).child(heading(t, "Last run"))
      .child(row(t, "flow-last", { glyph: mark(t, last.outcome), title: when(last.started_at, view.snap.generated_at), aside: ago(last.started_at),
        line: runLine(last), open: cx => view.show({ kind: "run", id: last.id }, "runs", cx) })),
    // Its last run can be older than the runs listed.
    f.last && !last && block(label(t, "Last run"), para(t, `${outcome(f.last.outcome)} ${agoLong(f.last.started_at)}`), para(t, `See it: bermuda run show ${f.last.run}`, t.muted)),
  ];
}

function thread(t, view, id) {
  const one = view.snap.threads.find(x => x.id === id);
  return [
    block(title(t, id, one ? [count(one.messages, "message"), one.about].filter(Boolean).join(" · ") : "Closed")),
    messages(t, view, id),
  ];
}

function checklist(t, view, id) {
  const list = view.snap.checklists.find(one => one.name === id);
  if (!list) return gone(t, "Nothing is open on this checklist any more", null);
  const items = [...list.open, ...list.ticked.map(i => ({ ...i, box: "box-checked" })),
    ...list.dropped.map(i => ({ ...i, box: "box-dropped" }))].sort((a, b) => a.index - b.index);
  const left = list.total - list.open.length - list.ticked.length;
  return [
    block(title(t, list.title || list.name, `${list.done} of ${list.total} done`),
      list.repo && facts(t, [["Repo", list.repo], ["Branch", list.branch]])),
    block(v_flex().w_full().gap(8).children(items.map(i => checkItem(t, i))),
      left > 0 && para(t, `And ${left} more`, t.muted)),
  ];
}

// The page as it is written: a box for each item, ticked, dropped or empty.
const checkItem = (t, i) => h_flex().id(`item-${i.index}`).w_full().gap(6).items_start()
  .child(h_flex().size(18).flex_none().items_center().justify_center()
    .child(icon(i.box ?? "box", 14).text_color(i.blocked_on ? t.blocked : t.muted)))
  .child(v_flex().flex_1().min_w(0).child(para(t, i.box ? `${i.text}${i.box === "box-dropped" ? " (dropped)" : ""}` : i.text, i.box ? t.muted : t.foreground))
    .when(Boolean(i.blocked_on), el => el.child(para(t, `Waiting on ${i.blocked_on}${i.why ? `: ${i.why}` : ""}`, t.muted))));

const gone = (t, what, how) => [block(title(t, what), how && para(t, how, t.muted))];

function lesson(t, view, id) {
  const one = view.snap.improve.find(x => x.id === id);
  if (!one) return gone(t, "This lesson is no longer in the list", `Read it with: bermuda improve read ${id}`);
  const full = view.lesson(one);
  return [
    block(title(t, one.topic, `${lessonLine(one)} · ${agoLong(one.created)}`)),
    block(para(t, full.body), full.error && para(t, full.error, t.ansi1)),
  ];
}

const KINDS = { run, job, flow, thread, checklist, lesson };

export const detail = (t, view) => KINDS[view.shown.kind](t, view, view.shown.id).filter(Boolean);
