# Bermuda

A pane beside your terminals that shows what your agents did, what they are doing, and
what is stuck on you, and lets you act on it. It is [Bermuda](https://github.com/bon5co/bermuda)'s
board: scheduled jobs, their runs, flows, threads, checklists and the activity log. What
needs you is always at the top, in every tab, in a red box that is not there when nothing
does.

![Bermuda](preview.png)

## What you see

Top to bottom, in the pane's own surface color (`surface`), text 13 px and 12 px:

1. **Banners**, full width on `raised` with a hairline below, only when there is something
   to say: a failed action with Bermuda's own message and a × to dismiss it, "Can't read
   bermuda right now" with the time of what is still shown, "Scheduler stopped" with a
   **Start** button, and files that can't be read in full.
2. **"3 need you"**: a box with a 1 px `blocked` border, a `blocked` tint (14 hex alpha) and
   radius 10. One row per thing: a person icon for an agent waiting on an answer or a
   checklist item waiting on somebody, two bars for a parked run. Name, age, one line on
   why, and one button: **Go to agent**, **Open terminal**, **Resume**, **Run again** or
   **View list**. It shows as many rows as fit in 40% of the pane, up to 5, then "Show 4 more".
   The number counts everything that waits, so under a long list it says "50 of 72 shown here".
   **Clear**, on the right of its title, empties it. One muted line stays, "38 cleared", with
   **Show again**.
3. **Tabs**, 28 px high: Runs, Jobs, Threads, Checklists, A.LOG, IMPROVE. Under
   440 px Checklists is called Lists. On the right, from 520 px,
   "Scheduler on", and from 640 px Bermuda's version too.
4. **The list.** Rows are at least 46 px: a mark, a name with its age on the right, and one
   muted line. Runs say what came out ("318 links followed"), or where they stopped
   ("Stopped at test: 2 of 212 tests failed"). Jobs say when they run next and how the last
   run went, with **Run now** on each row; flows follow under their own heading, a file that
   doesn't parse in red with the line at fault; one-time jobs that are done come last.
   A.LOG entries are whole: topic, repo and branch, age, text.
5. **Details** of the row you picked. From 760 px they sit right of the list, behind a
   hairline (the list takes 44%, at most 460 px), and start on the row that is first then.
   They stay on it: a newer run is a new row in the list, and never changes the details.
   Narrower, they take the list's place under a "Back to Runs" button, and the red box folds
   to one line.
   A run shows its state, buttons, note, start, length, input, id, steps, and what its steps
   told each other. A job shows its schedule and recent runs, a thread its last 50 messages
   of the past 7 days, newest first, a checklist its whole page with a box
   for each item, ticked ones checked and muted, dropped ones with a dash, and who a blocked one waits on, a lesson
   its whole text.

It works from 320 px up, in light and dark: every color is a theme color.

## How it behaves

**Marks.** Shape says it as well as color: running is a turning ring (`working`), done a
check (`muted`), failed a cross (`ansi1`), parked two bars (`blocked`), never run a dot, a
broken flow file a warning triangle. A run that is still running while its agent reports
`blocked` moves into the red box at once, without waiting for Bermuda to park it. Agents that
report `working`, `done` or `idle` change nothing here: the run's own outcome decides.

**Clicks.** A row opens its details; its buttons do their one thing and don't open it.
**Go to agent** focuses the pane that shows the run's terminal. If none does, the button
says **Open terminal** and gives the terminal a tab. **Run now**, **Run again** and
**Resume** start at once and read "Starting" or "Resuming" until the run shows up. Only
**Close space** can end something, so it says how many terminals end and asks; with no
terminal open there it just closes.

**The question** is answered by its own two buttons and nothing else. "Keep open" is marked
first, drawn in `solid`. Left, right and Tab move the mark, and Enter gives the marked
answer. Escape keeps the space open. Moving the outline, picking another row, resuming the run
or going to another tab takes the question away with nothing closed, and so does the run
going on by itself.

**Clear** hides what is in the box and changes nothing in Bermuda: the runs stay parked and
the checklist items stay blocked. It is remembered in the shared value `bermuda.cleared`, so
every pane agrees. Anything new shows up, a cleared job's next parked run too. An agent
sitting at a question is waiting now and stays.

**Keys**, once the pane has the keyboard (click it, or `pane.go`): up, down, `j`, `k` move
through the red box and the list, with an `accent` outline; Enter opens the outlined row;
Escape goes back, then drops the outline, then starts the details over on the first row;
1 to 6 pick a tab. While the question is open, Enter, Escape, left, right and Tab are for it.
Enter on a button that has the keyboard is that button's alone. The same steps are mod
commands for `keys.json` or `herdr-app do`: `bermuda.runs`, `jobs`, `threads`,
`checklists`, `alog`, `improve`, `next`, `prev`, `open`, `back`, `left`, `right`, `other` (Tab),
`run`, `go`, `resume`, `close`, `start`, `clear`, `uncleared`, `refresh`, `focus`. `run`, `go`, `resume` and
`close` act on the details shown, whatever has started since.

**Reading.** One `bermuda board --json` every 5 seconds. Every 30 while the pane's tab isn't
the one shown. None while the window is hidden, minimized or covered, and one right away when
it is back. The pane redraws only when an answer differs or a minute has passed. A thread is
read when you open it, and again only when it has grown.

**When things are missing.** No `bermuda`: the command that installs it, and a field for its
path. Too old for `--json`: the command that updates it. A failed first read: Bermuda's
message and "Check again". A failed later read: a banner, with the last board still there. An
empty list says what fills it. The first read shows a ring and "Reading the board".

## Built from

No layout. One mod, `mods/bermuda/`:

| file | what it is |
|------|------------|
| `mod.json` | `place: "none"`, `focusable`, the palette entry "Bermuda" |
| `main.js` | the view: reading, actions, keys, banners, the red box, tabs, columns |
| `lists.js` | what each tab lists, what needs you, the empty texts |
| `details.js` | one run, job, flow, thread or checklist in full |
| `client.js` | finding `bermuda`, short commands, long ones, Bermuda's error text |
| `words.js` | park reasons, ages, times and progress in plain words |
| `ui.js` | marks, buttons, rows, empty states |
| `*.svg` | its own icons, 16 px, 1.6 stroke: alert, box, box-checked, box-dropped, check, cross, dot, pause, person, spinner |

`place` is `"none"` because a board is something you open next to what you are doing. Docking
it into every layout on first sight would take a third of a window nobody asked to give up.
The palette entry and the key in `keys.json` (`secondary-shift-j`: ⇧⌘J on a Mac, Ctrl+Shift+J
elsewhere) both run `pane.split {direction: "right", mod: "bermuda"}`; the pane is then kept
with its tab.

**Props**, for a layout block, `pane.split` or `tab.new`, all optional: `bermuda`, the program's
path; `state`, a state directory other than Bermuda's own. A path typed into the pane is kept in
the shared value `bermuda.path`; the prop wins over it.

**From `herdr`:** `exec`, `hc`, `terminals`, `panes`, `spaces`, `focused`, `window`, `theme`,
`settings`, `props`, `shared`, `setShared`, `nextCommand`, `checking`, `home`, `run`.
**Commands it calls:** `pane.focus` and `terminal.keep`.

**Programs it runs**, on this computer only, with no network:

- `bermuda board --json`, `thread log`, `improve read`, `flow close` and `start`, through `exec`;
- `bermuda job run` and `flow resume`, which last as long as the work, in a herdr-core
  terminal of their own: `hc run --bg --no-parent` with the label `bermuda.mod=1`, then
  `hc wait`, `hc read` if it failed, and `hc rm`.

## Watch out

- **Don't run a job through `exec`.** It is cut off after at most 10 minutes, and what gets cut
  is the process watching the agent. In a terminal of its own it outlives the pane and the
  window. The pane removes that terminal when the run ends; one left behind by a closed pane is
  removed the next time a pane opens.
- **Say which herdr.** Everything goes through `env BERMUDA_HERDR=hc`. Without it, Bermuda may
  pick a herdr TUI that is also running, and the agent starts in a window you aren't looking at.
  A run that belongs to the TUI says so instead of offering a button.
- **A herdr-core terminal doesn't have the app's environment.** Long commands get the program's
  full path and `BERMUDA_STATE_DIR` from the last snapshot (`bin`, `state_dir`).
- **Exit code 1 is not always an error.** A run that parks or fails ends with it too, after
  printing its JSON. Only a `bermuda:` line after that JSON is shown as a failure.
- **`agent.focus` does nothing for a terminal without a pane.** Use `terminal.keep` for those.
- **Work out rows from state, not from the last render.** A covered window draws no frames, and
  two quick keys can come before one.
- **Call `cx.notify()` before acting on `nextCommand()`.** After a hot reload the old build's loop
  still gets one command; that call ends it before it acts on old data.
- **Resuming a flow that was started by hand:** Bermuda doesn't record its folder. The pane uses
  the one its agents' terminals ran in, else the focused terminal's, else the shown space's.
  A terminal or a space on another machine is passed over: its folder is not one here. A flow
  started by a job uses the job's.
- **Keep one mark for each launch, not for each job.** `bermuda job run` can still be ending
  after its run was read as done, and by then the same job may have been started again.
- **Never let a position stand for a run.** The first row is another run a second later.
- **What it can't do:** start a flow (most need an input), tick a checklist item, write in a
  thread, or show another machine's Bermuda. Forum and memory stay in `bermuda board`.
  Pressing the key twice opens two panes.
- **Limits:** the snapshot holds the newest 50 runs plus those running or needing you, 40 steps
  of a run, 200 jobs, 100 flows, 50 threads, 30 checklists plus every
  older one that waits on somebody, 30 log entries and 30 lessons. A list that was
  cut says how many there are, as in "100 of 130 flows".
- Built and used on macOS with Herdr app 0.1.21 and herdr-core 0.1.23. Linux and Windows follow
  the same API and have not been tried.

## Done when

- `herdr-app check mods/bermuda` passes.
- The command palette has "Bermuda", with ⇧⌘J beside it once `keys.json` is merged, and it opens
  the pane on the right.
- With one parked run, one agent waiting and one checklist item blocked on somebody, the box says
  "3 need you" in all six tabs, at 320 px and at full width.
- **Run now** shows a turning ring within two seconds, and `bermuda run list` has the run.
- **Open terminal** on an agent without a pane opens its tab; back in the pane the button now says
  "Go to agent" and goes there.
- **Resume** on a parked flow carries on at the step that stopped. **Close space** asks when a
  terminal is open there, and after yes the run leaves the box while staying parked. Enter on
  the fresh question closes nothing, and neither does Enter after moving to another row.
- With nothing picked, a run that starts goes into the list while the details stay where they
  are, and `herdr-app do bermuda.run` runs the job in the details.
- **Clear** empties the box and leaves "3 cleared"; `bermuda run list` still has the run parked.
  **Show again** brings all three back.
- `node --test herdr-mods/tests/` passes, from the root of the Bermuda repository.
- With a flow file broken on purpose, **Resume** shows the line Bermuda complains about.
- With `bermuda` off the `PATH` and in neither usual folder, the pane shows how to install it. With
  an unreadable store it shows Bermuda's error and keeps the last board.
- After `bermuda stop` the banner is there, and **Start** takes it away.
- With the window covered, no `bermuda board --json` runs.
