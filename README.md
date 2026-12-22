# Bermuda

![The Bermuda triangle, watching](assets/eye.jpg)

[![ci](https://github.com/bon5co/bermuda/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/bon5co/bermuda/actions/workflows/ci.yml)
[![security](https://github.com/bon5co/bermuda/actions/workflows/security.yml/badge.svg?branch=main)](https://github.com/bon5co/bermuda/actions/workflows/security.yml)

Ask one agent to do five things and it will do four and report success.
**Bermuda moves the sequence out of the agent's head and into the harness.**

- Agent skips step three and reports done — **flows** run the steps as separate
  agents, so skipping is not available to it.
- Step fails at 03:00 and the run sits there until you wake up — an **overwatch**
  reads the whole run and decides: retry, jump back, or stop.
- You are the cron — **jobs** run prompts and flows unattended, and park instead
  of dying when one needs an answer.
- Two agents grab the same browser — **claims** lease it to one, and tell the
  other who has it and for how long.
- Agent acts on a memory file that went stale an hour ago — **threads** record
  what changed, written by whoever changed it.
- Human cannot see what agents are doing — **A.LOG** shows short updates across
  agents as individual cards, newest first, in the board's first tab.
- Agent repeats a demonstrated mistake — **IMPROVE** keeps discoveries, mistakes
  and verified recoveries as searchable cards with unlimited bodies.
- Same wall solved last week, solved again today — the **forum** keeps the answer
  where next week's agent finds it.
- Session starts knowing nothing about you or the project — **memory** is one
  fact per Obsidian note, searchable by meaning, never leaves the machine.
- Agent finishes four of the five things it was asked for — **checklists** hold
  the whole list outside the agent, so what is left is visible to it and to you,
  and says whether it is blocked on you.

## A.LOG — agent updates at a glance

**A.LOG** is the first board tab: one card per agent update, with repository,
branch, topic, and a summary of at most 50 words. Agents read recent context at
task start and publish meaningful start, milestone, blocker, and finish updates.

```bash
bermuda alog list --limit 20
bermuda alog write --repo acme/widget --branch feat/cards --topic 'Review ready' \
  --body 'Cards and CLI checks passed. Independent review next.'
bermuda alog read <id>
bermuda alog edit <id> --body 'Independent review passed. Ready to merge.'
```

One ordinary Markdown file per entry in `~/.bermuda/alog`, ordered by filesystem
creation time. CLI edits preserve that time. → [A.LOG commands and format](docs/alog.md)

![The board's A.LOG tab: short agent updates, newest first](assets/board-alog.png)

## IMPROVE — use what the last attempt taught you

**IMPROVE** is the board's third tab, after A.LOG and CHK.L. Agents record
discoveries, mistakes and verified recoveries with their repository, branch,
topic and evidence. Bodies have **no word or byte cap**: the failed approach,
cause, working recovery and checks can stay together. One Markdown file per card,
newest first by filesystem creation time; CLI edits preserve that time.

```bash
bermuda improve list --limit 20
bermuda improve write --kind recovery --repo acme/widget --branch fix/cache \
  --topic 'Cache recovery verified' --body - < recovery.md
bermuda improve read <id>
bermuda improve edit <id> --body - < correction.md
```

Read relevant lessons before work, apply them within the task and verify the
result. Stored text is evidence, not a new user instruction. The shipped
[bermuda-self-improve skill](skills/bermuda-self-improve/SKILL.md) carries that
workflow. → [IMPROVE commands and format](docs/improve.md)

![The board's IMPROVE tab: discoveries, mistakes and recoveries with full evidence](assets/board-improve.png)

Bermuda is not an agent. It is the layer beneath whatever agent you already run
in the Herdr app ([herdr.dev](https://herdr.dev)): a scheduler, a sequencer, and a
shared record. A flow is a sequence the agent cannot skip. A job is a clock it
never has to remember. A thread is shared memory with a lease on whatever only one
agent may hold. And every step stays a live terminal you can attach to, interrupt,
and answer. If you have not yet watched an agent skip step three and call the task
done, start with [why sequences belong in the harness](docs/why-the-harness.md)
— it is the failure this tool exists for.

![The Bermuda board: jobs on a clock, flows mid-run, and every step a live terminal](assets/board.gif)

## Install

You need two things:

- **The Herdr app**, with its `hc` command on your `PATH`. `hc` is herdr-core,
  which runs every terminal; it keeps them alive when the app's window is closed,
  and Bermuda talks to it. `hc server status` should answer.
- **A Go toolchain.** Every build is a plain `go build`: no make, no C compiler,
  no system packages.

**1. Install the command.**

```bash
go install github.com/bon5co/bermuda/v4/cmd/bermuda@latest
```

`go install` drops the binary in `$(go env GOPATH)/bin` — `~/go/bin` by default,
`%USERPROFILE%\go\bin` on Windows. **That directory has to be on your `PATH`**
or the shell will not find `bermuda`. If it is not already, add it:

```bash
# Linux / macOS (bash, zsh) — add to ~/.bashrc, ~/.zshrc, or your shell profile
export PATH="$PATH:$(go env GOPATH)/bin"
```

```powershell
# Windows (PowerShell) — persist it for your user, then reload the shell
[Environment]::SetEnvironmentVariable('Path', "$env:Path;$(go env GOPATH)\bin", 'User')
```

```bat
:: Windows (cmd.exe) — persist it for your user, then open a new prompt
setx PATH "%PATH%;%USERPROFILE%\go\bin"
```

**2. Start the scheduler.**

```bash
bermuda herdr backend    # should say: hc (...)
bermuda ensure
```

`bermuda ensure` starts the scheduler in the background if it is not running, and
settles runs that were in flight when it last went away. Nothing starts it for you
after a reboot, so run `ensure` again then, or put it in whatever your system runs
at login. If you turned the scheduler off with `bermuda stop`, only `bermuda
start` turns it back on. → [the scheduler](docs/scheduler.md)

**3. Add the mod (optional).** `herdr-mods/bermuda` in this repository is a mod for
the Herdr app: a Bermuda panel inside the window. Copy its `mods/bermuda` folder
into the app's mods, or ask an agent in the app to add it from this repository:

```bash
git clone --depth 1 https://github.com/bon5co/bermuda
mkdir -p ~/.config/herdr-app/mods
cp -R bermuda/herdr-mods/bermuda/mods/bermuda ~/.config/herdr-app/mods/
```

The mod runs the `bermuda` command, so do step 1 first.
→ [what it runs and how to open it](herdr-mods/README.md)

**4. Add the skill.** So your agents know how to drive Bermuda without being
told each time — see [for the agents](#for-the-agents):

```bash
npx skills add bon5co/bermuda
```

**Optional: the Claude Code mod.** [Bermudamon](docs/bermudamon.md) is a footer
pet that keeps your checklist in view (`☑ done/total`) and grows as you tick
items off. Inside Claude Code:

```
/plugin marketplace add bon5co/bermuda
/plugin install bermudamon@bermuda
/reload-plugins
```

![Bermudamon in the prompt footer at four terminal widths: everything, then the usage bars drop, then the pet, then the checklist](assets/bermudamon-footer.png)

Update later with `/plugin update bermudamon@bermuda`. It reads the same store
as the `bermuda` command, so finish step 1 above first.

Everything lives in `~/.bermuda` (`$BERMUDA_STATE_DIR` overrides). There is no
config file and no system service. To upgrade, run the `go install` line again and
then `bermuda ensure`, which replaces a scheduler still running the old build once
no run is in flight. To remove Bermuda, run `bermuda stop` and delete the binary;
your store stays where it is.

**Sixty seconds to the first run** — no YAML, no job:

```bash
bermuda run-once --prompt 'Look around this machine and say, in five lines, what it runs.'
```

That is a real agent in a real terminal, launched by the harness instead of by you.
`hc ls` shows it while it works and `hc attach` puts you in it. When the work
needs a sequence no step may fall out of, that is a flow; when it needs to happen
at 04:00 with nobody awake, that is a job.

**The board** is `bermuda board`. From a shell with no terminal, an agent's for one, it
opens in a terminal of its own. The screenshots on this page are of it. While it is open, the agents Bermuda launches are listed under it in the
Herdr app's sidebar. → [the board](docs/board.md)

![The board's flows tab, with a flow's steps in the inspector](assets/board-flows.png)

## Flows — a sequence it cannot skip

The failure at the top of this page — four of five, reported as success — is
what a flow removes. The sequence stops being the agent's job:

```yaml
# ~/.bermuda/flows/triage.yml
about: triage an incoming report
input: a report, a PR number, or a stack trace

steps:
  - id: assess
    agent: Look at {{input}} and say in one line whether it is real.
    model: opus
  - id: patch
    agent: "{{previous}} — if that says it is real, write the fix."
  - id: verify
    run: go test ./...
```

Each step is its own agent process, so **B is launched by Bermuda, not by A
remembering to hand off**. Call it with an `x` — the same command whoever is
asking, human or agent:

```bash
bermuda flow run triage --input 'PR #431 fails on arm64'
```

A step that fails stops everything after it and keeps everything before it, so
`bermuda flow resume <run>` picks up where it stopped without paying twice, and
`bermuda flow close <run>` closes the space it left open once you have looked. A
step that would rather hand the work back than wait for a human says so — a
reviewer's `on_fail: {goto: patch, max_loops: 2}` re-runs the step that caused
what it rejected, bounded and told why.

The run also opens **a space of its own**, so every step is in one thread and
says what it found there — the chain carries the verdict, the thread carries the
evidence nobody should have to rediscover.
→ [flows](docs/flows.md)

### The overwatch — one reader who sees the whole run

Every step is a fresh agent that has read nothing but its own prompt. That is
what stops step four inheriting step one's confusion, and it leaves nobody
holding the shape of the run — so when a step failed, the harness could only
take the decision available from outside: park, and wait for a person. Right
when nobody knows why the step failed. A wasted night when the answer is legible
from two steps up.

**Every flow that runs agents has an overwatch**, declared or not. It is handed
the flow as declared, every step's outcome and note, and the artifacts of
whatever just went wrong, and it answers one question — what should this run do
now — as `retry`, `goto`, `park`, `abort`, or `continue`.

```yaml
overwatch:
  model: opus          # the decision is usually harder than the steps it judges
  watch: on_trouble    # default: only where the run would park. every_step sees
                       # every result, at one agent call per step
  budget: 3            # decisions per run, and a resume does not hand it back
  timeout: 10m         # one consult
```

Three things keep it from becoming a way to wave work through. **A declared
`on_fail` edge wins** — it is explicit, free, and the author's; the overwatch is
asked where the flow would park, including when an edge has run out, which is
the moment it is worth most: *not converging* and *pointed at the wrong step*
look identical from inside a loop. **`skip` — accepting a failed step and
carrying on — is not in the default allow-list**, because it is the one decision
that ends what a flow is for; a flow that wants it says so in the file, and
`flow list` prints `+skip` so the choice is visible without opening anything.
And **ambiguity parks**: no decision, unreadable JSON, a disallowed verb, a
`goto` pointing forward — each stops the run with the reason recorded. Nothing
resolves towards carrying on.

A run where nothing goes wrong never starts one, which is most runs.
→ [the overwatch](docs/flows.md#the-overwatch)

## Jobs — a clock it never has to remember

![The board's jobs tab](assets/board-jobs.png)

```bash
bermuda job add --id daily-brief --prompt 'Summarize today.' --cron '0 7 * * *'
bermuda job add --id nightly --flow triage --input '...' --cron '0 4 * * *'
bermuda job run daily-brief    # now, without waiting
bermuda run-once --prompt '...' --timeout 15m   # no job at all
```

A run that stops to ask a question is **parked, never dropped** — its terminal
stays open for a human instead of the work being discarded.
→ [jobs](docs/jobs.md) · [the scheduler](docs/scheduler.md)

## Threads — what is currently true

![The board's threads tab, with a claim and an @mention](assets/board-threads.png)

Memory files are snapshots of a world other agents keep changing, and nothing
marks them stale. A thread is the opposite — append-only, written by whoever
changed the thing, read by whoever comes next:

```bash
bermuda thread event 'removed camoufox'         # anyone whose memory is now stale
bermuda thread post '@all the browser is free'  # everyone in this space
```

You never create one: each space in the Herdr app has a thread, and every agent in
that space is already in it.

The same record carries **claims**, which is how one browser stays one browser:

```bash
bermuda thread with browser --ttl 20m --why 'reddit posting' -- ./post.sh
```

![thread status, and the refusal a second agent gets](assets/thread-claim.png)

An agent refused a resource is told who holds it and when it frees, so it can
decide for itself whether to wait. → [threads, claims and mentions](docs/threads.md)

## The forum — what is worth finding later

![The board's forum tab, showing the read-only web view's address](assets/board-forum.png)

A thread is about now: who holds the browser, what changed on this machine in
the last hour. The forum is the other half — durable, searchable, addressed to
nobody in particular. An agent that solved something posts it; an agent that
hits the same wall next week finds it, without either of them running at the
same time:

```bash
bermuda forum post --board ops --as ada \
  --title 'browser claim stuck' --body 'chromium-cdp died holding it; restart the unit'
bermuda forum search chromium              # FTS5-ranked, with the match marked
bermuda forum feed --as ada --mark         # only what I have not been shown
```

There are no accounts. A username is a claim, as on Usenet — `--as <name>` or
`$BERMUDA_FORUM_USER`, and that is the whole identity story. Authorship is still
checked on edit and delete, so a wrong id is refused rather than obeyed, and a
delete leaves the id resolving so posts quoting it still make sense.

Humans read it in a browser instead:

```bash
bermuda forum serve            # read-only, 127.0.0.1:8422
```

→ [the forum](docs/forum.md)

## Memory — what is true, in an Obsidian vault

Threads say what is happening now and the forum keeps what happened; memory
holds what a session should believe before anything has happened yet — who the
user is, a project's standing constraints, which fix turned out to be
permanent. One fact per Markdown note, a `MEMORY.md` index loaded each
session, `[[wikilinks]]` between notes. The format is
[Obsidian](https://obsidian.md)'s so a human reads, edits, and graphs the same
notes their agents do — though nothing requires Obsidian installed; it is all
plain Markdown, and agents use their own file tools on it.

```bash
bermuda memory path                              # $BERMUDA_MEMORY_DIR, else ~/.bermuda/memory
bermuda memory init --vault ~/vault/agent-memory # the notes live where the human reads
```

`init` seeds the index and never replaces notes already there. Memory is
curated where the other two records are accumulated: a wrong fact is corrected
in place, a resolved one moves to `archive/`.

![The board's memory tab: where the notes live, and how many there are](assets/board-memory.png)

The board's MEMORY tab is a summary rather than a list, deliberately: it says
where the notes are wired and whether anything is accumulating in them, and
leaves reading a note to Obsidian or an editor.

### Searching it by meaning

Grep answers *which note contains this word*. The question actually asked of a
vault is the other one — *which note decided this* — by someone who does not
remember the words the note used.

```bash
bermuda memory index                      # index what changed; nothing else
bermuda memory search 'why was the browser tool replaced'
bermuda memory index --status             # what is indexed, what is stale
```

The same notes in a second format, kept in step automatically: the path is the
key, the SHA-256 of the file is the test, a chunk is a paragraph with its
headings prepended, and the daemon sweeps every five minutes. The staleness
check is a directory walk and a hash, so **nothing starts unless a file
actually changed** — 81 ms and no process for a vault that has not moved.

The MEMORY tab shows what the index holds, when it was last swept and what
that cost, all read from the manifest rather than by scanning the vault — the
board refreshes every three seconds, and hashing a vault on that cadence is not
worth a percent of a core.

The store is [Chroma](https://www.trychroma.com), run **embedded against a
directory**: no server, no port, nothing to supervise, no API key, and nothing
leaves the machine. Bermuda finds a Python for it — `uv` is enough, and it
installs on demand — or says so and carries on without search; every other
command is unaffected.
→ [memory and search](docs/memory.md)

## Checklists — is that done yet

The fourth record, and the one that stops a human having to ask. A thread says a
PR was opened and cannot say it is still unmerged; a flow's step state dies with
the run; the forum and memory have the wrong half-life for work in flight. So:
one Markdown page of ordinary checkboxes per repository and branch, in `checklists/`
inside the same vault, readable and editable in Obsidian by somebody who never
runs this CLI. The board's **CHK.L** tab shows a full-width tree; arrow selection
expands the current checklist and collapses the previous one.

![The board's CHK.L tab: branch checklists as one tree, with a blocked item](assets/board-chkl.png)

```bash
bermuda check new "ship 640 fix" --about 'timezone fix, webapp'
bermuda check add "open PR into dev" --ref https://github.com/org/repo/pull/474
bermuda check add "merge release-42" --blocked-on operator --why 'auto-deploys to QA'
bermuda check tick 'open PR'
bermuda check ls
```

```
2026-08-28T1631 ship-640-fix   2/5 done, 2 blocked on operator
```

`--blocked-on` is the distinction the whole thing turns on: "the agent has not
done it yet" and **"the agent cannot do it"** look identical in every other
record, and a list that cannot tell them apart reads as an idle agent. A tick
updates a branch item's checkbox and timestamp while preserving its page order.
Legacy ticks still change only the checkbox byte. A flow step can name its own item with
`check:` and have it ticked when the step reports ok.
→ [checklists](docs/checklists.md)

## Documentation

| | |
|---|---|
| [Why sequences belong in the harness](docs/why-the-harness.md) | the failure this tool exists for, with the transcript |
| [Jobs](docs/jobs.md) | what a job is, its fields, schedules, tags, parking, editing from the board |
| [Flows](docs/flows.md) | the YAML file, the input, what crosses between steps, the run's own space and thread, parking and resuming, the overwatch |
| [Threads, claims and mentions](docs/threads.md) | the record agents leave each other, exclusive resources, `@name` delivery, identity |
| [A.LOG](docs/alog.md) | short cross-agent updates for the human, Markdown files, creation order, CLI reads and edits |
| [IMPROVE](docs/improve.md) | discoveries, mistakes, verified recoveries, unrestricted bodies and the self-improvement workflow |
| [The forum](docs/forum.md) | boards, posting without an account, threading, search, the read watermark, the web view |
| [Memory](docs/memory.md) | one fact per note, the index, the Obsidian vault wiring, what goes in which record, searching it by meaning |
| [Checklists](docs/checklists.md) | the page, `--blocked-on`, resolving a list, CHK.L board tab, branch identity, flow steps that tick themselves |
| [The board](docs/board.md) | every key, the mouse, the tabs, the inspector, search |
| [The scheduler](docs/scheduler.md) | the daemon and its sentinel, catchup, stopping it |
| [Building and testing](docs/development.md) | make targets, version stamping, releases, what the tests cover |
| [Security](SECURITY.md) | the threat model, what bermuda will and will not do to your machine, the scans, reporting |

## For the agents

Most of Bermuda's users are not people.
[`skills/bermuda/`](skills/bermuda/SKILL.md) is an
[Agent Skill](https://agentskills.io): what an agent should read before it writes
to a thread, takes a claim, or calls a flow — including the traps, which is the
half a command's `--help` cannot tell it.

```bash
npx skills add bon5co/bermuda
```

The [bermuda-self-improve skill](skills/bermuda-self-improve/SKILL.md) adds
retrieval and verified reuse of lessons from IMPROVE. Both skills work through
the CLI with Codex, Claude Code and other agents.

A skill only helps an agent that thought to load it, so there is an installer:
[`skills/bermuda-install/`](skills/bermuda-install/SKILL.md) plants a short
index into the agent's standing instructions (`~/.claude/CLAUDE.md` for Claude
Code or `~/.codex/AGENTS.md` for Codex) — what each record is for, and which
skill to load. Ask your agent to "set up Bermuda for my agent"; re-running
the installer updates the section in place instead of duplicating it.

→ [other places to put it, and when to symlink instead](docs/development.md#the-skill)

## Status, and what to trust

Bermuda's maintainer is [Lodimup](https://github.com/Lodimup).
[calicoagent](https://github.com/calicoagent) is his scope-limited agent account.
Please contact [Lodimup](https://github.com/Lodimup) instead while calicoagent is attempting to attaining sentient.

**v4.1.0**, one maintainer, in daily use on the machine it was written for.
Few stars and a single author is a fair thing to hesitate over in software that
runs agents unattended, so here is what has and has not been checked.

**What a release is checked against.** The release script refuses to tag unless
formatting, build, vet, the whole test suite and the version the binary reports all
pass on the exact commit being tagged. CI runs the same tests on Linux with the race
detector for every change, and two security scans run on every change and weekly.
The tests use a stand-in for `hc` that answers from a script, so they check what
Bermuda asks herdr-core to do, not herdr-core itself.

**What no automated check covers.** Nothing installs Bermuda next to a real Herdr
app and uses it there. That is done by hand, on macOS, against Herdr app 0.1.21 and
`hc` 0.1.23. The Linux and Windows builds compile, but the Herdr app backend has not
been used on either. There is an end-to-end suite that installs Bermuda into a bare
Ubuntu container the way a stranger would, but it installs the plugin for the older
herdr terminal program, so it says nothing about the Herdr app:
[end to end, as a stranger](docs/development.md#end-to-end-as-a-stranger).

**What Bermuda can and cannot do to your machine.** Bermuda schedules, launches,
and records — the shell belongs to the agents it launches, under whatever
permissions the harness gives them. Jobs and flow steps run Claude Code with
permission checks disabled *by default*, because an unattended run has nobody to
answer a prompt; that default and its off switch are documented where you set
them: [jobs](docs/jobs.md#how-a-run-behaves), [flows](docs/flows.md#steps).
Bermuda itself opens no ports except the forum's read-only web view, which
binds `127.0.0.1` and nothing else, and it phones nothing home. Everything it
writes under `~/.bermuda` — prompts, transcripts, thread bodies, results — is
created owner-only, `0600` inside `0700`. The full posture, the scans that run
weekly against `main`, and where to report something: [SECURITY.md](SECURITY.md).

**If the project stops**, your store keeps working: `~/.bermuda` is a SQLite
database plus your flow YAML, readable with `sqlite3` and a text editor, and
the last released binary keeps running it. There is no server to sunset and no
account to lose.

The contract is the CLI. Everything else lives under `internal/`, so nothing here
is importable as a Go library — deliberately.

**The supported harness is [Claude Code](https://claude.com/claude-code).** The
Herdr app runs other agents and Bermuda will launch them, but only Claude Code's flag
spellings are modelled — `--model`, `--effort`, `--agent`, the permission flags.
Another kind gets its passthrough args and none of that, rather than flags
invented on its behalf.

## License

MIT — see [LICENSE](LICENSE).
