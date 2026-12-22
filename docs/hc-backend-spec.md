# hc backend: bermuda on herdr-app / herdr-core (SPEC)

Status: authoritative for the hc-backend run (2026-12-21). Orchestrator: bm-orch.
Scope: every bermuda feature that talks to Herdr, except the board TUI's own herdr calls
(board pinning, board sidebar presence, plugin panes), which stay TUI-only. The board itself
keeps working as a TUI program in any terminal.

## 0. Measured facts this spec rests on (herdr-app 0.1.21, hc 0.1.23, herdr TUI 0.9.5)

- herdr-app does not read herdr-plugin.toml; it has no plugin system.
- Terminals started by herdr-core carry only HC_TERMINAL_ID (e.g. "t7"), HC_SCOPE and
  HC_TERMINAL_SOCKET. No HERDR_PANE_ID / HERDR_TAB_ID / HERDR_WORKSPACE_ID.
- `hc ls --json`, `hc get <t> --json`, `hc run`, `hc send`, `hc wait`, `hc read`, `hc label`,
  `hc kill`, `hc rm` work with no herdr-app window.
- `hc connect` speaks JSON-RPC 2.0 over stdin/stdout, one request per line. `terminal.list` with
  params `{"labels":{"k":"v"}}` returns full terminal facts including `labels`, `status`
  (`{"app":"claude-code","state":"working|blocked|done|idle"}` or null), `parent`, `name`, `cwd`,
  `turn`, `state` ("live"|"finished"), `foreground`. `hc ls --json` does NOT include labels.
- `doc.get {"name":"herdr-app"}` returns herdr-app's layout document from the core, window or not:
  `{"value":{"spaces":[{"id","name","folder","tabs":[{"id","name","root":{...tree of blocks
  with "content":{"terminal":"t1"}}}]}]},"version":N}`. A space's display name is `name`, or
  basename(folder) when name is "". Core also adds label `where` = "<space> / <tab>" to placed
  terminals.
- `hc wait` on a freshly launched agent can return `status:"idle", turn:0` before the agent has
  started its task (measured 2/2). A launch task is finished only when `turn >= 1` and status is
  in {idle, done, blocked}.
- `hc send` right after launch can fail with `{"error":{"kind":"unavailable","message":"tN is still
  starting: its output has not settled"}}` (nothing typed). Retrying a few seconds later works.
  `hc send` returns `{"started":true,"status":..,"turn":N}` on success.
- `hc run --bg --parent <t> --outlive-parent --no-notify ...` shows the child under its parent
  (`sub_agents`) in herdr-app when the parent sits in a space.
- `herdr-app do <command> <json>` fails with "no Herdr window at <sock>" when no window runs.
  `herdr-app do terminal.keep {"terminal":"t7","place":"tab"}` needs the address; a name fails.
- hc terminal names: unique among live terminals, 1-32 chars of [a-z0-9-_].

## 1. Backend selection (F0)

- S1.1 A Go interface `herdr.Backend` (new package `internal/herdr`) holds every method the
  non-board callers use today (runner, mention, thread, register, workspace, flowspace, reconcile,
  daemon, tabtitle, pid; construction sites include flow.go, job.go, main.go, commands.go,
  internal/runner/workspace.go, internal/mention/herdr.go). Callers hold the interface, never the
  concrete type (board code may keep the concrete TUI client). Agent launch is ONE method,
  `Launch(ctx, LaunchSpec) (*Launched, error)`, LaunchSpec = {WorkspaceID, TabLabel, CWD, Env,
  AgentName, Kind, AgentArgs, RunID, JobID, Timeout}; the TUI adapter composes today's TabCreate +
  WaitShellPrompt + AgentStart (same args, same retries on agent_pane_busy, identical behaviour);
  the runner calls Launch instead of the three.
- S1.1a Error classes the runner branches on stay `*herdrcli.Error` with Code "timeout",
  "agent_prompt_stalled", "agent_pane_busy" (or an equivalent the runner tests prove identical);
  both backends return them. A gone agent/terminal returns the error class reconcile treats as
  gone today.
- S1.2 `herdr.Select()` picks the backend in this order and reports why:
  1. `BERMUDA_HERDR=tui|hc` exactly (empty string = unset, fall through; any other value, including
     case variants like "HC", is an error naming the allowed values);
  2. `HERDR_BIN_PATH` set -> tui (every existing test pins it, so tests never reach a real core);
  3. `HC_TERMINAL_ID` set -> hc;
  4. `HERDR_PANE_ID` or `HERDR_SOCKET_PATH` set -> tui;
  5. `herdr workspace list` answers within 2 s -> tui;
  6. `hc server status` answers within 2 s -> hc;
  7. otherwise an error: "no herdr found: neither the herdr TUI server nor herdr-core answered".
- S1.3 `bermuda herdr backend` prints one line `<tui|hc> (<reason>)` and exits 0; on S1.2 step 7 it
  prints the error to stderr and exits 1. `--json` prints `{"backend":..,"reason":..}`.
- S1.4 Binaries: `BERMUDA_HC_BIN` (default `hc` on PATH) and `BERMUDA_HERDR_APP_BIN` (default
  `herdr-app`) override the hc and herdr-app executables, as HERDR_BIN_PATH does for herdr.
- S1.5 Every id the hc backend hands out is prefixed `hc:`: pane/agent ids `hc:t7`, real space ids
  `hc:<space id>`, virtual space ids `hc:vs-<slug>`. The TUI backend never produces an `hc:` id.
  A caller holding an id of the other backend treats it as "not mine": reconcile does not resolve,
  close or park runs whose ids belong to the other backend; daemon thread sync never closes a
  thread whose workspace id belongs to the other backend.
- S1.6 With the TUI backend selected, behaviour is byte-for-byte what it is today: the existing
  test suite passes unmodified (no existing test deleted or weakened).
- S1.7 Every hc and herdr-app call has its own deadline (default 10 s, `hc wait` excepted) and an
  error carries the command, exit code and the error JSON's kind/message.

## 2. Thread system on hc (S1 slice)

- S2.1 Self: the speaker is `hc:$HC_TERMINAL_ID`. `mention.Me()` returns it so `@all` skips the
  speaker.
- S2.2 Current space of a terminal, first match wins: (a) its label `bermuda.space`; (b) the space
  whose tab tree contains it in the core doc `herdr-app`; (c) the same lookup on its `parent`
  chain (max 8 hops). None -> no workspace (thread resolution falls back to `global` as today).
- S2.3 One thread per space: workspace id `hc:<space id>`; label = space display name (S0).
  `thread list` SPACE column shows the display name.
- S2.4 `bermuda thread register --as X` sets label `bermuda.name=X` on the speaker's terminal;
  `--clear` removes it (`bermuda.name=`). Without HC_TERMINAL_ID under the hc backend it fails
  with "not inside a herdr terminal (HC_TERMINAL_ID unset)" and exit 1. Implicit announce via
  `--as` / BERMUDA_THREAD_AGENT stays best-effort, as today.
- S2.5 Live agents = live terminals (`state:"live"`) that report an agent status (status != null)
  or carry label `bermuda.name`, excluding terminals labelled `bermuda.board=1`. Fields: name =
  label bermuda.name, else hc terminal name, else ""; cwd; space = S2.2 for that terminal; status.
- S2.6 Target resolution keeps today's rules (exact registered name first, then case-insensitive
  label/name, then cwd basename); "registered name" = bermuda.name label.
- S2.7 Delivery: `hc send <addr> "[thread <id>] <author>: <body>"`. On error kind "unavailable"
  retry every 1 s for up to 15 s. Total per target capped at 20 s. A target that still fails is
  reported "not delivered: <message>"; the post is always kept; other targets still get theirs.
- S2.8 `@all` reaches live agents whose space equals the thread's workspace, minus the speaker.
  A thread with no workspace refuses `@all` as today.
- S2.9 "nobody live answers to @X" when no live agent resolves; "could not ask herdr who is live"
  when hc itself fails. Both keep the post.
- S2.10 Daemon sync (hc backend): live set = every space in the `herdr-app` doc plus every
  virtual space in the `bermuda-spaces` doc. Create the thread for each; close threads of `hc:`
  workspaces not in the live set, but only when the `herdr-app` doc.get succeeded and returned
  >= 1 space. The close is prefix-scoped (a store call that only considers `hc:` workspace ids);
  never touch non-`hc:` threads, and the TUI backend's sync never touches `hc:` threads.
- S2.11 Claim holder id order: BERMUDA_PID, CLAUDE_PID, HERDR_PANE_ID, then `hc:$HC_TERMINAL_ID`.

## 3. Runner on hc (S2 slice)

- S3.1 A job run launches its agent headless:
  `hc run --bg --outlive-parent --no-notify --name <hcname> --cwd <job cwd>
   --label bermuda.run=<run id> --label bermuda.job=<job id> --label bermuda.agent=<agent name>
   [--parent <anchor address>] -- env K=V... <agent argv>`
  where env carries everything the TUI path injects today (BERMUDA_RUN_DIR etc.), and agent argv
  is exactly what `agent start` would run (kind + job.AgentArgs). Works with no window.
- S3.2 hcname = run.AgentName verbatim (agentName() already yields a legal 1-32 char
  [a-z0-9-_] name). A live terminal already holding that name is an error, never a renamed
  launch (persistent-agent reuse depends on the name). Every Agent* method accepts either an
  `hc:tN` id or a bermuda agent name; a name resolves via label `bermuda.agent=<name>` on a live
  terminal, then hc terminal name. Launched returns PaneID/TabID = `hc:tN`, which the runner
  persists as run.TabID; reconcile discriminates backends on that prefix (S1.5).
- S3.2a Every launched terminal also carries `bermuda.space=<workspace id>` when the run has a
  workspace (flow step, job.WorkspaceID, or the job's ensured space).
- S3.2b The plain-job "ensure bermuda's own workspace" path under hc ensures a virtual space
  `hc:vs-bermuda` (S4.1) instead of creating a window space.
- S3.3 Anchor: a live terminal labelled `bermuda.anchor=1`. When one exists the run gets
  `--parent <anchor>` so it shows under the anchor in herdr-app's sidebar. `bermuda board` run
  under the hc backend labels its own terminal `bermuda.anchor=1` and `bermuda.board=1` at start
  and removes both on exit. No anchor -> no --parent; the run still works. Which store's board it
  is decides too (R38).
- S3.4 TabCreate/WaitShellPrompt/AgentStart collapse into the single S3.1 launch: the hc backend
  must not type a command line into a shell.
- S3.5 Prompt (AgentPrompt): record turn T; `hc send` (S2.7 retry rule); then wait until turn > T
  and status in {idle, done, blocked}; return that status. Launch task: settled only when
  turn >= 1 (S0). Deadline passed -> `*herdrcli.Error{Code:"timeout"}`. Nothing could be typed
  (unavailable retries exhausted) -> Code "agent_prompt_stalled" (the runner resends on it).
- S3.6 AgentGet maps status.state to idle/working/blocked/done; status null -> unknown; a
  finished terminal -> StatusDone (not an error, so watchIdle ends); a terminal that does not
  exist at all -> the "gone" error class reconcile already treats as gone.
- S3.7 AgentWait waits until status is in the given set (or settled set) honouring the timeout.
- S3.8 AgentRead = `hc read <addr>` text.
- S3.9 Pane metadata (tagPane) -> labels `bermuda.title`, `bermuda.state` on the terminal.
- S3.10 Closing a run's tab = `hc kill` then `hc rm` of that terminal, and only for terminals
  carrying `bermuda.run`. Never kill a terminal bermuda did not start.
- S3.11 Visibility is best-effort and never fails a run: if a herdr-app window answers and no
  anchor exists, nothing else is done (no terminal.keep, no focus change).

## 4. Flow spaces, reconcile, tab title on hc (S3 slice)

- S4.1 A flow run's space under hc is virtual: id `hc:vs-<slug>` recorded in core doc
  `bermuda-spaces` (`doc.get`/`doc.set` with version check, retry on version conflict) as
  `{"spaces":{"<id>":{"label":..,"cwd":..,"created":..}}}`. Its terminals carry label
  `bermuda.space=<id>`.
- S4.1a Terminals bermuda creates for a flow space that are not job runs (the parked evidence tab,
  root tab) carry `bermuda.space=<id>` and `bermuda.owned=1`; S3.10's owned-kill rule accepts
  `bermuda.run` OR `bermuda.owned=1`. PaneList under hc for a virtual space lists terminals labelled
  with that space.
- S4.2 WorkspaceCreate/Get/Rename/Close for `hc:vs-` ids read and write that doc. Close kills and
  removes every live terminal labelled with the space (S3.10 rule) and deletes the entry. Get on an
  unknown id returns the "no such workspace" error class flowspace already handles.
- S4.3 Space threads work for virtual spaces like real ones (S2.3), label from the doc.
- S4.4 Parking a flow space keeps its terminals and doc entry and relabels it as today's TUI
  path relabels it (label text identical).
- S4.5 reconcile: a run whose agent id is `hc:` and whose terminal is gone -> parked as today;
  a live one -> adopted. Runs with TUI ids are left untouched by an hc-backend reconcile, and the
  reverse.
- S4.6 nameOwnTab under hc: if a herdr-app window answers, `herdr-app do tab.rename` on the tab
  that holds the speaker's terminal (from the doc); else do nothing and exit 0.
- S4.7 `bermuda ensure` and `bermuda daemon` start and work under the hc backend with no herdr TUI
  installed (the herdr binary absent from PATH).

## 5. Non-goals

- No herdr-app mod. The board stays a TUI. No board pinning/sidebar presence on herdr-app.
- No change to herdr-plugin.toml semantics for TUI users.
- No new third-party dependency.

## 6. Done

`go build ./... && go vet ./... && go test -count=1 ./...` green on the Mac; hidden acceptance
suite green; independent review clean; live E2E in herdr-app (register, @mention between two
agents, @all in a space, a job run with the window closed, its agent visible under the anchor once
the window and board are open, a flow space created/closed).

## 7. Slices and file ownership

| id | slice | stories | blocked by | model/effort |
|---|---|---|---|---|
| f0 | Foundation | S1.* + shared hc helpers + fake hc kit | - | sonnet/xhigh |
| s1 | Threads on hc | S2.* | f0 | sonnet/xhigh |
| s2 | Runner on hc | S3.* | f0 | sonnet/xhigh |
| s3 | Flow spaces, reconcile, tab title on hc | S4.* | f0, s2 | sonnet/high |

F0 owns: internal/herdr/* except the three slice files; the interface swap at every call site;
Launch on the TUI adapter; shared hc helpers (JSON-RPC via `hc connect`, doc get/set with version
retry, list-by-label, label set, space-of-terminal, send-with-retry, owned kill+rm, error
constructors); the fake hc + fake herdr-app test kit; `bermuda herdr backend`; the version bump
(herdr-plugin.toml and wherever the version lives) done once; pre-created stub files
internal/herdr/hc_threads.go (s1), hc_run.go (s2), hc_spaces.go (s3) and cmd/bermuda/boardanchor.go
(a no-op hook already called from commands.go, owned by s2). Slices edit only their own files:
- s1: cmd/bermuda/{thread,register,workspace,pid,daemon}.go, internal/mention/*,
  internal/store/workspace.go, internal/herdr/hc_threads.go (+ tests).
- s2: internal/runner/*, cmd/bermuda/boardanchor.go, internal/herdr/hc_run.go (+ tests).
- s3: cmd/bermuda/{flowspace,reconcile,tabtitle}.go, internal/herdr/hc_spaces.go (+ tests).
Helper-name prefixes: s1 `thr`, s2 `run`, s3 `spc`.


## 8. Rulings (bm-orch, 2026-12-21)

Answers to questions raised by the acceptance review and the slices. Each is binding on the slice that owns the file.

- **R1 (S1.5, S4.5).** "Left untouched" is total: under hc, reconcile does not touch a run whose ids belong to the other backend in any way, including adopting its result.json. Such a run stays as it is. (owner s3)
- **R2 (S4.6).** Under hc, the board renames its tab only when the board terminal is the only terminal of its tab, the same rule as the TUI path today. (owner s3)
- **R3 (S2.10, S4.5).** When `doc.get bermuda-spaces` fails or errors, virtual-space threads (`hc:vs-*`) are left as they are: neither closed nor counted live. herdr-app spaces still sync fully, including closing vanished ones: the close is limited to non-`hc:vs-*` ids in that case. (owner s3 for reconcile; fx1 for daemon sync in hc_threads.go/store close; s1 test TestSyncOnHCDoesNotCloseWhenTheVirtualRecordCannotBeRead is replaced by one asserting this)
- **R4 (S2.6).** Two tiers. Tier 1 = registered name = the `bermuda.name` label only; it must never match on the hc terminal name. Tier 2 = one union tier, case-insensitive: hc terminal name (the hc analogue of the TUI pane label) and cwd basename. Other hc label values (bermuda.state etc.) never match. (owner fx1, internal/mention)
- **R5 (S3.6, S4.5).** Reconcile finds a finished terminal through run.TabID `hc:tN` (name fallback via `bermuda.agent` label) and ends the run done, never orphaned. (owner s3)
- **R6 (S3.2, S3.6).** A persistent agent whose terminal has finished (the hc terminal itself exited/finished, not an agent reporting state done in a live terminal) is relaunched, not reused; a live terminal whose agent reports done is reused as before (KeepContext must survive): the runner's reuse switch skips StatusDone when the PaneID starts `hc:`; the finished owned terminal is removed (S3.10 owned kill+rm) and a fresh one launched under the same name. The s2 test pinning the old behaviour (TestHCPersistentFinishedTerminalIsReusedAndFails_RulingPending) is replaced by one asserting relaunch. (owner fx1)
- **R7 (S2.7).** The 20 s per-target cap is a deadline: an attempt still in flight at 20 s is cancelled, and no new attempt starts. (owner fx1)
- **R8 (S3.5, S3.7).** Timeout 0 on hc means no cap, the same as the TUI backend: AgentPrompt/AgentWait wait on ctx only. No default budget is invented. (no change)
- **R9 (test kit).** `herdrtest.Fake` orders call dirs numerically, so Calls()/CLI()/RPC() are in true order past 9 processes. (owner fx1)
- **R11 (S4.4).** "Keeps its terminals" excludes one: the empty root shell bermuda opened with the space. On park it is killed and removed once another terminal exists in the space, exactly as the TUI path closes the workspace's birth tab (`reapRootTab`). Every other terminal, the evidence tab and the doc entry stay. (no code change)
- **R10 (S3.2, S4.5).** The running row is updated with TabID and AgentName right after Launch returns (both backends), not only at the end, so a run whose supervisor was killed can be reconciled through its terminal. (owner fx1, cmd/bermuda/job.go + internal/runner)
- **R12 (S3.3, section 6).** herdr-app's sidebar nests children only under a terminal whose program reports a status (OSC 7501). `bermuda board` under the hc backend therefore reports `ESC ]7501;state=idle:app=bermuda ESC \` on its own terminal once it is the anchor, and withdraws the status when it exits. Only when stdout is that terminal, and never under the TUI backend. The board stays excluded from live agents (S2.5, label `bermuda.board=1`).
- **R13 (S3.5).** What the runner types (prompts, `/clear`) is typed as is: hc wraps a send in `<hc from=..>` when the caller's HC_TERMINAL_ID is an agent's terminal, which turns `/clear` into text. Runner sends run hc without HC_TERMINAL_ID. Thread deliveries (S2.7) keep the caller's identity.
- **R14 (section 0, S2.3).** Correction, measured on herdr-app 0.1.21: an unnamed space is shown under the name herdr-app derives itself, not basename(folder). Display name = `name`; else the space part of the `where` label ("<space> / <tab>", tab name known from the layout) of a live terminal placed in that space; else basename(folder).
- **R15 (S4.4).** A virtual space has no window a person can close, so closing it needs a command: `bermuda flow close <run-id>` closes the space of a parked run through the same path as a flow's own close (S4.2) on either backend, and is refused for a run that is still running. A second close says it is already closed and exits 0. The park message under hc names this command instead of "close the space".
- **R16 (S3.6, review RV1).** A live terminal whose agent reports `done` has ended a turn, not exited: the runner watches it for its result exactly as it watches `idle`. Only a finished terminal ends the watch. The S3.6 status mapping stays; the runner tells the two apart.
- **R17 (S3.5, review RV2).** hc has a fifth state, `error` (a turn that ended on an API error or quota refusal). It settles a turn like `idle` and is handled as `idle` from there, so the run ends `no_result` with the usage-limit note, never as a timeout and never as a hang.
- **R18 (R10, S1.6, review RV9).** S1.6 wins over R10: the running row gets TabID and AgentName at launch only when the id is `hc:`. TUI rows are written as before this branch.
- **R19 (S3.5, review RV4 RV5 RV6 RV8).** A send refused because the agent is `blocked` parks the run `blocked` at once. A send refused because the terminal is `finished` ends the run at once the way a finished terminal does. `started:false` followed by no turn and no working/blocked status within 5 s (or by the deadline, if sooner) is `agent_prompt_stalled`; `started:null` is not. A failed look during a wait (anything but not_found) is retried until the wait's own deadline.
- **R20 (S1.7).** The runner's own sends get a 60 s deadline instead of 10 s: a first prompt to claude took 5 to 6 s live, and a send cut after typing would lose the agent. Thread deliveries keep S2.7.
- **R21 (R5).** Reconcile ends a finished terminal's run as `done` only when the program exited by itself. One that hc reports as ended from outside (reason other than `exited`, for example killed, host_shutdown, holder_lost, stopped_by_restart) and that left no result.json is parked `orphaned` like a gone one. An empty reason counts as exited.
- **R22 (S3.10, S4.5).** When reconcile settles an `hc:` run as done from its result.json and the terminal is still live, it closes that terminal under the S3.10 rule, as the runner would have; never for a persistent job, and never for a parked run.
- **R23 (S1.1, review RV7).** An `hc run` that was cut or failed without a readable answer is looked up by name and `bermuda.run`; a terminal found is returned with the error so the caller closes it.
- **R24 (S3.5, review RV20).** Before the first thing it types in a run (prompt or `/clear`), to a freshly launched or a reused persistent agent alike, the runner waits up to StartTimeout for the terminal to report a status. None by then: nothing is typed and the run parks `blocked`, with a note that the agent never reported a status (it is at a start-up dialog, or its hc integration is missing). A terminal that finishes meanwhile ends the run at once (R19).
- **R25 (S4.1, review RV10).** A virtual space id is unique per run for good, not only among the spaces open now: shortening the slug cuts the flow id, never the run's random suffix.
- **R26 (R15, review RV11).** `flow close` closes a recorded space only while it is still that run's: its label must still be the run's flow label, parked or not. Otherwise it says the space is already closed, closes nothing and exits 0. On hc a resume follows the same check.
- **R27 (R21, review RV12).** "Exited by itself" means reason `exited` or empty, no signal, and exit code 0 or unknown. A signal or a non-zero exit code without a result.json is parked `orphaned`, the note naming which.
- **R28 (S2.5, review RV14).** A terminal whose agent has gone (`status` null, `reported` true) is not a live agent, registered or not: nothing is ever typed into the shell it left behind.
- **R29 (S2.5, R12, review RV18 RV17).** `bermuda.board=1` excludes a terminal only while no other program reports a status there: status app `bermuda` or no status. An anchor counts only while its status app is `bermuda`.
- **R30 (S2.5, S2.6, review RV13).** An agent's cwd is the foreground program's cwd when hc reports one, else the terminal's.
- **R31 (S2.4, review RV15).** Registering a name a different live agent holds is refused with `agent_name_taken`, naming the holder, as on the TUI. A holder that is no longer live (R28) does not block it.
- **R32 (S4.2, review RV16).** For an `hc:` space only the "no such workspace" class means gone. Any other failure is retried briefly and then fails the step or the resume with that error; it never opens a second space or falls back to another one. The TUI path is unchanged (S1.6).
- **R33 (R15, review RV19, E2E BUG 4).** `flow close` typed inside the space does everything else first (entry, other terminals, thread, its message) and leaves the kill and rm of its own terminal to a detached process that outlives it.
- **R34 (S3.1, review RV21).** Kind names map to programs as herdr maps them: `cursor` runs `cursor-agent`, `kiro` runs `kiro-cli`; every other kind is its own name.
- **R35 (S3.2, R24, review RV23).** Resuming a flow step on hc whose earlier attempt left a live terminal of its own (same agent name, same `bermuda.run`): the resume ends that terminal under the S3.10 rule and launches afresh. If its agent is `working` the resume is refused with a message naming the terminal, and nothing is ended. A taken name anywhere else stays an error (no rename, no retry).
- **R36 (R33, review RV22).** The caller's own terminal includes the terminals it is a descendant of within the space: all of them are left to the detached process.
- **R37 (R32, review RV24).** "Retried briefly" means at least two looks, however long one took.
- **R38 (S3.3, R29, review of v4.0.0).** A board belongs to a store. Its terminal carries `bermuda.store=<id>`, the first 8 hex digits of the SHA-256 of the state directory with symlinks resolved, never the path; `bermuda board` sets it with the other two labels and takes it off with them, and a board started for a caller without a TTY has it from `hc run` on. A run gets `--parent` only for an anchor of the store it is recorded in, and `bermuda board` calls only such a board "already open". An anchor without the label counts as the default store's (`~/.bermuda`). The default store's board is named `bermuda-board`, any other's `bermuda-board-<id>`.
- **R38 (S1.5).** Resuming a run whose space belongs to the other backend is refused like `flow close` refuses it, naming the backend to use; no second space is opened.
