// The few parts every section is drawn with.

import { div, svg } from "gpui-kit";
import { Button, h_flex, v_flex } from "gpui-base";

export const icon = (name, size = 14) => svg(`mods/bermuda/${name}.svg`).size(size).flex_none();

// Shape says it as well as color: a check, a cross, two bars, a turning ring.
export function mark(t, outcome, size = 14) {
  const slot = h_flex().size(18).flex_none().items_center().justify_center();
  switch (outcome) {
    case "running": return slot.child(icon("spinner", size).text_color(t.working).spin(900));
    case "done": return slot.child(icon("check", size).text_color(t.muted));
    case "failed": return slot.child(icon("cross", size).text_color(t.ansi1));
    case "parked": return slot.child(icon("pause", size).text_color(t.blocked));
    case "broken": return slot.child(icon("alert", size).text_color(t.ansi1));
    default: return slot.child(icon("dot", size).text_color(t.muted));
  }
}

// `keys` is a focus handle, for a button somebody has to be able to tell has the keyboard.
export function button(t, id, label, action, { primary = false, busy = false, name = label, keys = null } = {}) {
  return Button.new(id).flex_none().h(28).px(11).rounded(7).border_1()
    .border_color(primary && !busy ? t.solid : t.input).bg(primary && !busy ? t.solid : t.raised)
    .text_color(primary && !busy ? t.solid_foreground : busy ? t.muted : t.foreground)
    .text_size(12).font_medium().accessibility_label(name).disabled(busy)
    .focus(el => el.border_color(t.accent))
    .when(Boolean(keys), el => el.track_focus(keys))
    .when(!busy, el => el.cursor_pointer().hover(s => s.opacity(0.86)))
    // A press on a button inside a row must not reach the row as well.
    .on_click((_event, cx) => { cx.stop_propagation(); action(cx); cx.notify(); })
    .child(h_flex().gap(6).items_center().justify_center()
      .when(busy, el => el.child(icon("spinner", 11).spin(900))).child(label));
}

export function iconButton(t, id, glyph, name, action) {
  return Button.new(id).flex_none().size(28).rounded(7).border_1().border_color("#00000000").text_color(t.muted)
    .accessibility_label(name).tooltip(name).cursor_pointer()
    .focus(el => el.border_color(t.accent)).hover(s => s.bg(t.hover).text_color(t.foreground))
    .on_click((_event, cx) => { cx.stop_propagation(); action(cx); cx.notify(); })
    .child(h_flex().size_full().items_center().justify_center().child(icon(glyph, 14)));
}

// A list row: a mark, a name with its age, and one line about it.
export function row(t, id, { glyph, title, aside, line, tone, extra, selected, focused, dimmed, open }) {
  return h_flex().id(id).w_full().min_h(46).flex_none().px(10).py(6).gap(8).items_center().rounded(8)
    .border_1().border_color(focused ? t.accent : "#00000000")
    .when(Boolean(selected), el => el.bg(t.selected))
    .when(Boolean(open), el => el.cursor_pointer().hover(s => s.bg(selected ? t.selected : t.hover)).on_click((_e, cx) => { open(cx); cx.notify(); }))
    .when(Boolean(glyph), el => el.child(glyph))
    .child(v_flex().flex_1().min_w(0).gap(1)
      .child(h_flex().w_full().gap(8).items_center()
        .child(div().flex_1().min_w(0).truncate().text_size(13).text_color(dimmed ? t.muted : t.foreground).child(title))
        .when(Boolean(aside), el => el.child(div().flex_none().text_size(11.5).text_color(t.muted).child(aside))))
      .when(Boolean(line), el => el.child(div().w_full().min_w(0).truncate().text_size(12)
        // The marks carry the color; on a selected row colored text would fall under 4.5:1.
        .text_color(selected && tone && tone !== t.muted ? t.foreground : tone ?? t.muted).child(line))))
    .when(Boolean(extra), el => el.child(extra));
}

export const heading = (t, text) => div().flex_none().px(10).pt(12).pb(4).text_size(11.5).font_medium().text_color(t.muted).child(text);

export const para = (t, text, color = t.foreground) => div().w_full().min_w(0).text_size(12.5).line_height("19px").text_color(color).child(text);

// An empty list says what would fill it.
export const empty = (t, title, how) => v_flex().w_full().px(10).py(18).gap(5)
  .child(div().text_size(13).text_color(t.foreground).child(title))
  .when(Boolean(how), el => el.child(para(t, how, t.muted)));

// Under a list that was cut: how much of it this is.
export const more = (t, shown, total, what) => shown < total
  ? [div().flex_none().px(10).py(8).text_size(11.5).text_color(t.muted).child(`${shown} of ${total} ${what}`)] : [];
