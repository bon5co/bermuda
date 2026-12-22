# Building and testing

## A checkout you can work in

```bash
git clone https://github.com/bon5co/bermuda && cd bermuda
make build                       # ./bin/bermuda
```

```bash
make build      # stamps the version from `git describe`
make check      # vet + tests, what must pass before a merge
make version    # show what a build would stamp
```

`make` is a convenience; plain `go build ./cmd/bermuda` works and needs only Go.
`go install …/v4/cmd/bermuda@latest` reports the release tag it was built from, and
`…@<pseudo-version>` reports that revision. A build between releases shows the short
source revision, and one from a modified tree says so. The identity comes from the
binary, without a committed `VERSION` file.

For a release, bump the version in `herdr-plugin.toml`, which is where the release
script reads it, in a reviewed commit, merge it, and run the reusable release
procedure from a clean checkout at `origin/main`:

```bash
scripts/release.sh --check-only v4.0.0
scripts/release.sh --draft v4.0.0 /path/to/release-notes.md "v4.0.0"
scripts/release.sh --publish v4.0.0 /path/to/release-notes.md "v4.0.0"
go install github.com/bon5co/bermuda/v4/cmd/bermuda@v4.0.0
```

The script checks formatting, build, vet, the full test suite and the executable
version before tagging the exact validated commit. Tests use a temporary home
under the original home directory, outside system temporary directories,
clear any inherited `BERMUDA_STATE_DIR`, and retain the existing Go caches;
Git and GitHub CLI keep the original home and credentials. It publishes source-only
releases, refuses to move existing tags, and can resume a draft or a failed
publication safely. Go must be on the validation machine's `PATH`; Git and
GitHub CLI must be on the calling machine's `PATH`.

To run Go validation on another machine, set `BERMUDA_RELEASE_CHECK_RUNNER` to
an executable runner path:

```bash
BERMUDA_RELEASE_CHECK_RUNNER=/path/to/remote-runner \
  scripts/release.sh --publish v4.0.0 /path/to/release-notes.md
```

The runner receives `-- scripts/release.sh --go-checks v4.0.0`. It must synchronize
the current source tree, execute that command from the source root, and return
its exit status. The private `--go-checks` mode needs no Git metadata and runs
formatting, build, vet, the full tests with an isolated home, and a stamped
executable version check on the execution machine. It never tags or publishes.
The outer script still checks the clean commit, fresh `origin/main`, manifest,
and tags locally, and rechecks the commit after validation. With no runner,
validation runs locally as before. A failing runner stops publication.

## Running your checkout

```bash
make build
cp bin/bermuda "$(go env GOPATH)/bin/bermuda"    # over the one on your PATH
bermuda ensure
```

An open board notices the new binary and re-execs itself. The scheduler does not:
`bermuda ensure` replaces it once no run is in flight, but only when it was started
from the same path. If it was started from another copy, `bermuda stop` and
`bermuda start` move it over.

The scheduler keeps the environment it was started with. Started from an agent's
shell it carries that agent's `HC_TERMINAL_ID`, and the runs it launches are listed
under that agent. Restart it from a shell without it: `env -u HC_TERMINAL_ID
bermuda start`.

## Testing against a store that is not yours

The state directory is the whole of Bermuda's state, so point it somewhere else
and nothing can touch the real database:

```bash
export BERMUDA_STATE_DIR=~/scratchpad/bermuda-test
```

There is no `BERMUDA_HOME`. A name Bermuda does not read is silently ignored,
and the test then writes to the live store.

A store under `/tmp`, `/var/tmp` or the system temp directory is a **scratch
store**, and Bermuda refuses to start the daemon or the sentinel detached
against one. A detached pair outlives whatever started it, and when the temp
directory it serves is removed the pair is unreachable — `bermuda stop` writes
its flag into a directory that no longer exists, while each half revives the
other every five seconds. Foreground runs and every other command are
unaffected; a background pair in a temp directory is available on request:

```bash
export BERMUDA_ALLOW_SCRATCH_DAEMON=1
```

Prefer a scratch store somewhere that is not temporary, as above.

Copying a store means copying the **whole directory**. SQLite runs in WAL mode
and the daemon holds the database open, so recent rows are in `bermuda.db-wal`:
`bermuda.db` alone can restore as empty.

## The Herdr app backend

Bermuda drives herdr-core through its `hc` command, and asks the window
(`herdr-app`) only to name a tab. `bermuda herdr backend` prints `hc` and the rule
that chose it, `--json` for a script; it exits 1 with the reason on stderr when
nothing answers. `BERMUDA_HC_BIN` and `BERMUDA_HERDR_APP_BIN` name the two
executables when they are not on `PATH`. What each operation does is written down in
the [backend spec](hc-backend-spec.md).

The backend for the older herdr terminal program is still in the code.
`BERMUDA_HERDR=tui` selects it, and `herdr-plugin.toml` is its plugin manifest.
Without the variable Bermuda also picks it inside that program, and, in a shell that
is inside neither, when that program's server answers; `BERMUDA_HERDR=hc` rules it
out. The full order is S1.2 of the spec. The rest of these docs describe the Herdr
app only.

To try things against a real herdr-core without touching your own terminals, give it
a session of its own. `hc` starts a separate core for it:

```bash
export HC_SESSION=bm-test BERMUDA_STATE_DIR=~/scratch/bermuda-test
unset HC_TERMINAL_ID HC_TERMINAL_SOCKET HC_SCOPE
hc ls                       # empty: none of your terminals are in this session
bermuda herdr backend
hc server stop              # ends this session's core and its terminals only
```

A Go test writes a stub with `internal/herdr/herdrtest`: a fake `hc` and
`herdr-app` that answer from a script and record every argv and stdin they were run
with. Clear the environment first (the `isolate` helper in
`internal/herdr/helpers_test.go` does), or a test run from inside a terminal of the
app reaches the real one.

## The Herdr app mod

`herdr-mods/bermuda` is JavaScript that the app loads, so `go test` does not see it.
Its tests are in `herdr-mods/tests` and need node 22.15 or newer and no packages:

```bash
node --test herdr-mods/tests/
herdr-app check herdr-mods/bermuda/mods/bermuda    # with the app installed
```

They load the real `main.js` with stand-ins for the app's modules
(`mod-harness.mjs`) and press its keys and buttons. How it looks they cannot say:
for that, open it in a window of its own, with another `HERDR_APP_HOME`,
`HC_SESSION` and `BERMUDA_STATE_DIR`, and take a `herdr-app shot`.

## End to end, as a stranger

`demo/e2e.Dockerfile` starts from a bare Ubuntu with Go, git and the older herdr
terminal program, installs Bermuda from GitHub as that program's plugin, and then
uses it: the `go install` line, A.LOG and IMPROVE, flows that really run, a failing
step that parks, loops, threads and claims, the scheduler and its off switch, and an
uninstall that leaves the store behind.

```bash
docker build -f demo/e2e.Dockerfile -t bermuda-e2e .
docker run --rm bermuda-e2e
```

**It does not check the Herdr app.** There is no `hc` in the container, and no herdr
server of either kind is running, so no agent is launched, no mention is delivered
and no space is opened. What it does check for v4 is that the published module
installs under its `/v4` path and that everything that needs no herdr works on a
clean machine. The Herdr app backend is covered by the tests with a fake `hc`, and
by hand on macOS.

## The demo container

`demo/` builds a clean Ubuntu with Bermuda and a demo store in it, and takes the
screenshots of the board in this documentation by driving a real terminal through
[VHS](https://github.com/charmbracelet/vhs):

```bash
docker build --build-arg VERSION=$(git describe --tags --always) \
  -f demo/Dockerfile -t bermuda-demo .
docker run --rm --cap-add SYS_ADMIN -v "$PWD/assets:/out" bermuda-demo
```

Three details the container needs, each of which fails differently:

- `--cap-add SYS_ADMIN` — VHS screenshots through a headless Chromium, which
  cannot start in a default container. Without it: `Failed to launch the
  browser`, then a stack trace.
- **not root** — Chromium refuses to run as root without `--no-sandbox`, which
  VHS gives no way to pass. The image runs as Ubuntu's stock `ubuntu` user
  (uid 1000), which also means files written to a mounted `/out` belong to you.
- `--build-arg VERSION` — the build context has no `.git`, so an unaided build
  stamps every screenshot `dev`.

The demo store is built at run time rather than baked into the image, because
it carries timestamps: a screenshot that says "3 days ago" for something the
image built in March is worse than no screenshot. Every row in it is real —
the jobs are added through the CLI, the runs are `run` steps that execute in
the container, and the parked one actually failed.

## The skill

Bermuda ships two [Agent Skills](https://agentskills.io):

- [bermuda](../skills/bermuda/SKILL.md): A.LOG updates and harness operations,
  including threads, claims, memory, checklists and flows.
- [bermuda-self-improve](../skills/bermuda-self-improve/SKILL.md): retrieve
  relevant lessons, record discoveries, mistakes and verified recoveries in
  IMPROVE, then apply and verify what was learned.

```bash
npx skills add bon5co/bermuda
```

Select both skills for the agent you use. To place them manually, copy or link
both folders into its discovery directory:

| directory | agent and scope |
|---|---|
| `~/.agents/skills/<skill>/` | Codex, every project |
| `<project>/.agents/skills/<skill>/` | Codex, that repository |
| `~/.claude/skills/<skill>/` | Claude Code, every project |
| `<project>/.claude/skills/<skill>/` | Claude Code, that project |

Codex scans repository `.agents/skills` directories from the working directory
up to the repository root, and follows symlinked skill folders. Its user
location is `~/.agents/skills`; see [OpenAI's skill discovery
documentation](https://learn.chatgpt.com/docs/build-skills#where-codex-loads-local-skills).

For example, install both skills for Codex from a checkout:

```bash
git clone https://github.com/bon5co/bermuda
mkdir -p "$HOME/.agents/skills"
ln -s "$PWD/bermuda/skills/bermuda" "$HOME/.agents/skills/bermuda"
ln -s "$PWD/bermuda/skills/bermuda-self-improve" "$HOME/.agents/skills/bermuda-self-improve"
```

For Claude Code, use `~/.claude/skills` as the target directory instead.
Link a checkout when the skills should follow its updates; a copy remains a
snapshot. Verify that each link resolves to the intended `SKILL.md` file.
The repository keeps Claude discovery links under `.claude/skills`.

The shipped [bermuda-install](../skills/bermuda-install/SKILL.md) setup skill
places a short pointer in the user's standing instructions:
`~/.codex/AGENTS.md` for Codex or `~/.claude/CLAUDE.md` for Claude Code, unless
the user names another file. It follows symlinks, updates its managed block
without duplication and leaves execution permissions unchanged. Ask the
agent to set up Bermuda for the agent you use. Manuals remain in the two
skills, rather than being copied into every session's instructions.

## Nice to have

- **Logo.** A terminal bitmap (half-block cells, two pixels per row) can render
  a real image, but at any size that reads clearly it costs more vertical rows
  than a narrow terminal can spare. Parked until there is a version that looks good
  small.

---

[← back to the README](../README.md)

## Profiling the board

An open board is a process that runs for days, so what it costs while idle
matters. To see where that goes, give it a file to write a CPU profile to:

```bash
BERMUDA_CPUPROFILE=/tmp/board.pprof bermuda board   # leave it idle, then quit with q
go tool pprof -top -cum /tmp/board.pprof
```

The profile is written only when the variable is set, and to a file, not a
listening port. It is flushed when the board quits or reloads into a newer build.
