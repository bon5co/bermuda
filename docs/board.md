# The board

`bermuda board` draws the board in the terminal you type it in. It is an ordinary
full-screen terminal program, and it runs until you press `q`.

## In the Herdr app's sidebar

The app's sidebar lists terminals whose program reports a status, and nests a
terminal's children under it. An open board uses both: it reports itself as idle
under the name `bermuda`, and while it is open every agent Bermuda launches is
started as a child of the board's terminal. So the runs in progress are listed
under the board, where the app can open their terminals.

With no board open the runs work the same and are only harder to see. A run is
then listed under the terminal it was started from, and for one the scheduler
starts that is the terminal the scheduler was started from. If that terminal has
gone it is under nothing. `hc ls` lists them all. When the board exits it
withdraws its status, and the runs it was showing keep going.

The board is a place to look, not somebody to talk to, so mentions skip it. A
delivered message arrives as keystrokes, and one of the board's single-key actions
runs the selected job.

If the board is the only terminal in its tab, it names the tab `Bermuda TUI`. A tab
it shares with anything else keeps its name.

## A.LOG

The board opens on **A.LOG**, its first tab. Each agent update is one Markdown
file under the state directory's `alog/` directory and one card: repository,
branch, topic, creation time, and a summary of at most 50 words. Newest entries
appear first. The timestamp comes from filesystem creation time, with a labelled filename
fallback when the filesystem has no creation time; editing an
entry keeps it in its original place. See [the activity log](alog.md) for CLI
read, write and edit commands.

The cards wrap prose and metadata, including long paths, so their complete text
is readable in a narrow terminal. `/` searches repository, branch, topic and body.
`j` / `k`, the wheel and paging keys scroll the cards; `1` returns to the latest
entry. New entries and file edits refresh every three seconds. Tabs and search
stay on screen while the cards scroll. An empty feed shows the write command; a
bad file shows its error without hiding valid entries.

## CHK.L

**CHK.L** follows A.LOG. It fills the terminal width with a single tree. Folder
rows show `📁 <repo> · <branch>`; their items appear indented underneath. Full
`YYYY-MM-DD HH:mm` dates align at the right edge. Both folders and items sort by
last update, newest first. Folder labels are bold cyan, selection is bright and
marked, and completed text/timestamps are muted. There is no preview.

Arrow up/down or `j`/`k` selects checklists in folder mode, skipping expanded
children. The selected checklist expands and the previous one collapses. Enter,
Space or `l`/→ enters its items without a write. In item mode, arrows, paging,
Home/End and wheel stay within that checklist; Space toggles and Enter does
nothing. `h`/← or Esc returns to the folder. Mouse clicks select folder or item
mode. `/` searches and safely returns selection to folder mode. Esc returns from
items before clearing a filter on its folder. `2` opens CHK.L. Original item
numbers remain valid for CLI commands.

Create and add items through `bermuda check`; the empty states show the command.
New checklists belong to one repository and branch. Existing pages remain
unchanged and appear with their legacy titles. See [checklists](checklists.md).

## IMPROVE

**IMPROVE** follows CHK.L. Each card carries a discovery, mistake or recovery
kind, repository, branch, topic, creation time and its full body. Bodies have
no word limit; both metadata and prose wrap, and long lessons scroll to their
last line. Cards are newest first, using the same filesystem timestamps and
edit behavior as A.LOG. `/` searches kind as well as repository, branch, topic
and body. `3` opens IMPROVE or returns to its latest entry. New entries and
filesystem edits refresh every three seconds. Read and write with
`bermuda improve`; see [IMPROVE commands and workflow](improve.md).

## Keys

A flow run is one row until `space` opens it, and then each step is a row of
its own with what it did and how long it took:

![A flow run opened into its steps](../assets/board-steps.png)

| key | action |
|-----|--------|
| `1` … `9` | A.LOG / CHK.L / IMPROVE / threads / jobs / runs / flows / forum / memory — the tabs, left to right |
| `h` `l` | switch list |
| `j` `k` | move |
| `enter` | open the selected job, run or checklist; on a flow, run it |
| `R` | run selected job now |
| `p` | pause / resume |
| `f` | pin / unpin a favorite (favorites sort to the top) |
| `F` | show / hide finished one-shots (hidden by default) |
| `P` | prune finished one-shots — names them and waits for `y` (jobs list) |
| `a` | show the run's agent, see below |
| `space` | open a flow run's steps (runs list) |
| `/` | search — filters both lists as you type |
| `esc` | clear the search, or go back a level |
| `[` `]` | previous / next page |
| `i` | write a message into the thread (threads tab) |
| `<` `>` | previous / next thread along the row (threads tab) |
| `t` | switch thread — a picker of every conversation (threads tab) |
| `M` | release the mouse to the terminal, and take it back |
| `q` | quit |

`a` brings the run's agent up in the Herdr window: over the tab you are in, with a
button to keep it there, or in its own pane if it has one. With no window open the
board prints the command that reaches it instead, for example `hc attach t9`, and
for an agent that has finished, `hc read t9`. The run's page (`enter`) names the
terminal too.

## Mouse

The board takes the mouse, so the wheel and the pointer work the way they do in
anything else on screen:

- **Click a row** to select it. Click the row that is already selected to open
  it, which is what `l` does — and only what `l` does. `enter` on a flow
  launches it, and a slipped double click that started an agent would spend
  money there is no undo for.
- **Click a tab** to switch lists.
- **The wheel** moves the selection in a list, since a list is paged from its
  cursor rather than scrolled, and moves the window itself in the thread and on
  the detail pages, which have no selection. Scrolling up in the thread stops it
  following its newest message, exactly as `k` does.
- **The inspector is not clickable.** It describes the selected row, so clicking
  it selects nothing rather than something else.

`M` hands the mouse back. A program that asks for mouse reporting takes the
terminal's own drag-select with it, and the board is a thing left open
all day — the run id, or the argv line on a job's detail page, is there to
be copied. Shift-drag overrides the grab in most terminals; `M` is for the ones
where it does not, and takes the mouse back when pressed again.

Search matches on id, name, description, tags, and schedule for jobs; on job,
outcome, park reason, note, and trigger for runs; and on kind, author, resource,
and body in the thread. The two lists page to fit the terminal, and the header
reports the page and how many rows a search is hiding, so a filtered list never
looks like the whole list.

The `THREADS` tab shows one conversation live, refreshed on the same tick as
everything else. A row of every thread sits directly under the tab bar with the
one being read lit:

```
  ‹ global · game-server · webapp · bermuda ›
```

Names and nothing else — no counts, no unread badges, no timestamps. The row is
how you move between conversations, and every extra field on it is something the
eye has to skip past to find the name it came for; `bermuda thread list` keeps
the counts and the last activity, because that is a report somebody asked for
rather than a thing sitting on screen all day. `global` is always first, since it
is where every unqualified command writes; the rest follow by most recent
activity, so the conversation somebody is having right now is near the front.
When the names do not fit the width the row is cut short rather than wrapped, and
the `‹ ›` markers carry "there is more of this".

`<` and `>` step along that row. `t` still opens the picker — the same threads in
the same order, with their message counts — and choosing one switches the view.
The search box, which filters within the thread on screen, is cleared on the way,
so a filter typed in one conversation cannot make another look empty. The thread tab
opens on `$BERMUDA_THREAD`, or on `global`, and falls back to `global` — saying
so — if the thread it was reading is deleted while it is open.

The brand line, the tab bar, the thread row and the pinned holds do not scroll:
only the conversation between them moves, and the footer and help line stay at
the bottom. Scrolling back through history used to carry the tab bar off the top
of the screen, which took away the line saying where the reader was at exactly the
moment they were furthest from it.

It is rendered as a chatroom rather than as a table, because that is what it is:
a bubble per message, oldest at the top and the newest at the bottom where the
eye finishes — the other two lists are newest-first because they are histories
being searched.

Each bubble carries `who · kind · resource` in its top border and the time in
its bottom one, coloured by kind, and its body **wraps** — a message is prose,
and the first version of this view gave prose a twenty-column table cell and
then scrolled it sideways, which made the thread unreadable at exactly the
moment it had something to say. Live claims are pinned above the thread, since
who holds the browser and for how much longer is the one thing here that is
*currently true*, and it should not have to be found by scrolling.

`i` opens a multi-line box and writes into the thread on screen — not into
global, since a box that posted somewhere other than what is above it would put
the answer to a question in a conversation the asker is not reading. Enter for
a newline, `ctrl+s` to post, `esc` to abandon. Those messages are posted as
`handler` — or as `$BERMUDA_THREAD_HUMAN`, with the old `$BERMUDA_ROOM_HUMAN`
still honoured as a fallback — and are drawn indented to the right in their own
colour, so an instruction from a person does not read as one more agent
muttering into the log. A thread that could only be read from the board and
written from a shell was a feed; an agent could put an `ask` in it and the person
watching had no way to answer.

The thread follows its newest message. Scrolling up holds position, the way a
log viewer does; `4` jumps back to live, and opening the input box does too.

### The board without a terminal

An agent's shell has no TTY: its stdin is `/dev/null` and `/dev/tty` does not
open, so the board cannot be drawn there. On the Herdr app `bermuda board` starts it
in a terminal of its own instead, prints where that is, and exits 0:

```
$ bermuda board
opened the board in t9, in a tab of its own in the space Acme Widget
```

The tab is made in the space the caller's terminal belongs to, and what the window is
showing does not change. The board is a child of the caller's terminal and outlives
it. When no window is open, or the caller is in none of its spaces, the board runs in
the background and the line says how to reach it:

```
opened the board in t9, which no window shows: hc attach t9
```

One board is enough, so a second `bermuda board` names the one that is open:

```
the board is already open in t9: hc attach t9
```

That is one for each store. A board's terminal carries the label `bermuda.store`, a
short hash of the state directory the board shows. With another `BERMUDA_STATE_DIR`
the same command opens that store's own board, beside the first and named after it
(`bermuda-board-1f0c2a9e`), and a run is listed in the app's sidebar only under the
board of the store it is recorded in. A board without the label, from an older
Bermuda, counts as the one of `~/.bermuda`.

`hc read t9` prints what is on it, and `hc keys t9 6` presses a key in it. The new
board reads the same store as the caller: `BERMUDA_STATE_DIR` and the other settings
that say where things are go with it. The caller's thread, name and run do not.

`bermuda board-wide` and `bermuda board --pin` place the board in the older herdr
terminal program. On the Herdr app they exit 1 and name `bermuda board`.

## The board as JSON

`bermuda board --json` prints what the board shows as one JSON document on one
line and exits. It is for a program that draws its own board, such as the
[Herdr app mod](../herdr-mods/README.md): one process per refresh.

It is a read. It needs no terminal, starts no scheduler, opens no pane and asks no
herdr anything. Where Bermuda has never run it reports an empty store, with
`"fresh": true`, and creates nothing. A store that cannot be opened is an error on
stderr and exit status 1; a single file that cannot be read is named in `errors`
and everything else is still there.

The database is opened read-only. The snapshot does not wait for a process that is
writing, holds none up, and works where the state directory cannot be written. A store
an older Bermuda wrote is read as it is and not upgraded: what it has no place for is
empty, and one line in `errors` names `bermuda ensure`, which brings it up to date.

| field | what it holds | bound |
|-------|---------------|-------|
| `schema` | `1`; raised when a field changes meaning or goes away | |
| `generated_at`, `version` | when it was read, and by which build | |
| `bin`, `state_dir` | the program and the store, to run the same one again | |
| `fresh` | there is no store yet | |
| `scheduler` | `running`, and `stopped` after `bermuda stop` | |
| `backend` | `name` (`tui` or `hc`) and `reason`, when the environment names one; `error` for a bad `BERMUDA_HERDR` | |
| `needs_you` | how many runs and checklist items wait on a person: all of them, listed here or not | |
| `runs` | newest first: id, job, outcome, park reason, note, start, end, terminal, whether it is a flow run and its steps, space, thread | the newest 50, plus up to 50 running and 50 that need somebody, however old; 40 steps each, with `steps_total` when there are more |
| `jobs` | favorites first: id, name, schedule as the board shows it, enabled, finished, next run, last run | 200 |
| `flows` | by id: about, input, number of steps, last run; `error` for a file that does not parse | 100 |
| `threads` | open ones, latest activity first, with their message counts | 50 |
| `checklists` | those with something open: done, total, blocked, the open items, blocked ones first, and the `ticked` and `dropped` ones | 30, plus every older one that waits on a person; 40 open and 40 ticked items each |
| `alog` | A.LOG entries, newest first | 30 |
| `improve` | IMPROVE entries, newest first, with their `kind` | 30 |
| `totals` | how many runs, jobs, flows, threads, checklists and entries there are before the bounds | |
| `errors` | files that could not be read, or not in full | |

Any free text is cut at 600 characters. Times are RFC 3339, and `null` where there
is none: a paused job has no `next_run`, a run still going has no `ended_at`. A
flow's last run is the last there was, whether or not it is among the runs listed.

A run's `terminal` is the id its agent was given: `hc:t7` under herdr-core,
`w1:t7` under the herdr TUI. A flow run has none of its own.

### Which parked runs need you

A parked run stays parked in the store for good, so `needs_you` on a run is
narrower than its outcome. It is set while nobody has dealt with the run:

- the same job, with the same input, has not finished since;
- it is the newest one parked for that work; `earlier` counts the ones behind it;
- its flow's space has not been closed (`bermuda flow close`, or closing it by hand);
- its agent has not written a result after all;
- its job still exists, or its agent is still waiting for an answer.

---

[← back to the README](../README.md)
