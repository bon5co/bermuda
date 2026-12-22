# The scheduler

The daemon evaluates schedules on a short tick and launches whatever is due.

```bash
bermuda ensure                             # start it if it is not running, then return
bermuda daemon --tick 5s --concurrency 4   # run it in the foreground
bermuda daemon --detach                    # start it in the background and return
```

The daemon takes an advisory file lock, so **only one ever runs** per store. A second
start prints the holder's PID and exits cleanly. The lock is held by the kernel
and released on exit or crash, so a killed daemon cannot wedge it.

Closing the Herdr app's window changes nothing: herdr-core runs the terminals, and
the scheduler starts agents through it with or without a window. The one thing that
stops everything is the machine going down. Fires missed while nothing was running
are resolved by each job's `--catchup` policy on next start.

Overlap is skipped by default: a job whose run outlasts its interval will not
stack up a second agent. Catchup replay is bounded so long downtime cannot
enqueue thousands of runs.

Shutdown lets running jobs finish. The signal stops the sweep and stops a
backlog part-way through, but a run already started keeps its own context and
its own timeout — killing an agent mid-turn is what produces a run that is
neither done nor parked.

### Stopping it

```bash
bermuda stop     # stops the pair, and remembers that you did
bermuda start    # undoes it
```

The stop is written down because it has to outlive everything that would undo
it: the daemon and the sentinel revive each other within five seconds, and the
board and `bermuda ensure` start them too. Only `bermuda start` clears it.

### After an upgrade

The board watches its own binary and re-execs when it changes, so a board left
open always shows the current build. The scheduler does not. `bermuda ensure`
compares the build it is running with the one on disk and replaces it, once no run
is in flight. It only does that for a scheduler started from the same path; one
started from another copy of the binary is left alone, and `bermuda stop` followed
by `bermuda start` moves it over.

## Keeping the scheduler alive

Bermuda runs two processes that watch each other:

- **daemon** — evaluates schedules and launches runs
- **sentinel** — does nothing but watch the daemon

Each holds its own lock and revives the other when that lock goes free, so
killing either one leaves a survivor that restores the pair. The sentinel is
deliberately tiny: it opens no database and evaluates no schedules, so the bugs
that could take down the scheduler are absent from the process whose job is to
restart it.

Three things start them, and all of them are no-ops when the pair is already up,
because the locks decide:

1. `bermuda ensure` or `bermuda start`
2. an open board, on its refresh tick
3. either process, watching the other every 5s

There are no unit files and no system supervisor, which leaves one case uncovered:
after a reboot nothing is running and nothing starts it. Run `bermuda ensure`, open
a board, or have your system run `bermuda ensure` at login.

The board header shows **scheduler stopped** whenever no daemon holds the lock.

## What it does in the Herdr app

Bermuda confines itself to what it creates. It changes no setting of the app, no
layout, and no terminal it did not start:

- each run is one herdr-core terminal, started in the background. It opens no tab
  and takes no focus. With [a board open](board.md#in-the-herdr-apps-sidebar) it is
  listed under the board
- the terminal carries labels saying what it is: `bermuda.run`, `bermuda.job`,
  `bermuda.agent`, a title and a state. `hc get <terminal>` prints them
- Bermuda ends a terminal only if it carries `bermuda.run` or `bermuda.owned`, the
  marks it puts on what it started
- the spaces it makes for runs and [flows](flows.md#a-run-gets-its-own-space-and-the-steps-share-its-thread)
  are records it keeps in herdr-core, not spaces in your window

---

[← back to the README](../README.md)
