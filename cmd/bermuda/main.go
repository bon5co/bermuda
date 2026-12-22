// Command bermuda is an agent harness: it schedules work and runs each job as
// an interactive herdr agent that a human can inspect, interrupt, and answer.
//
// This first slice implements `bermuda run-once`, which executes a single
// ad-hoc job through the full runner lifecycle. The scheduler daemon, store,
// and TUI board build on the same runner.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bon5co/bermuda/v4/internal/runner"
	"github.com/bon5co/bermuda/v4/internal/version"
)

// commands is every subcommand bermuda answers to.
//
// A function rather than a literal inside main, so a test can ask whether the
// commands the plugin manifest invokes actually exist. Two of them did not, and
// nothing noticed until they failed on a user's machine.
//
// "room" is the pre-rename spelling of "thread" and "workflow" of "flow", both
// kept dispatchable and left out of the usage text: see roomCmd and workflowCmd.
func commands() map[string]func([]string) error {
	return map[string]func([]string) error{
		"run-once":   runOnce,
		"board":      boardCmd,
		"alog":       alogCmd,
		"improve":    improveCmd,
		"herdr":      herdrCmd,
		"job":        jobCmd,
		"run":        runCmd,
		"flow":       flowCmd,
		"workflow":   workflowCmd,
		"thread":     threadCmd,
		"room":       roomCmd,
		"forum":      forumCmd,
		"memory":     memoryCmd,
		"check":      checkCmd,
		"usage":      usageCmd,
		"ensure":     ensureCmd,
		"daemon":     daemonCmd,
		"sentinel":   sentinelCmd,
		"board-wide": boardWideCmd,
		"doctor":     doctorCmd,
		"stop":       stopCmd,
		"start":      startCmd,
	}
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmds := commands()
	switch os.Args[1] {
	case "-v", "--version", "version":
		fmt.Println(version.Full())
	case "-h", "--help", "help":
		usage()
	default:
		fn, ok := cmds[os.Args[1]]
		if !ok {
			fmt.Fprintf(os.Stderr, "bermuda: unknown command %q\n", os.Args[1])
			usage()
			os.Exit(2)
		}
		if err := fn(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "bermuda:", err)
			os.Exit(1)
		}
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `bermuda — agent harness

Usage:
  bermuda board                       Open the board; from a shell with no terminal, in one of its own
  bermuda board --pin                 The older herdr terminal program only: open it there, unfocused
  bermuda board --json                Print what it shows as one JSON document
  bermuda alog list [--json]         Recent agent updates, newest first
  bermuda alog write --repo <repo> --branch <branch> --topic <topic> --body <text>
  bermuda alog read|edit <id>        Read or edit a Markdown update (body <=50 words)
  bermuda alog path                  Where A.LOG entries live
  bermuda improve list [--json]      Discoveries, mistakes, and recoveries, newest first
  bermuda improve write --kind <discovery|mistake|recovery> --repo <repo> --branch <branch> --topic <topic> --body <text>
  bermuda improve read|edit <id>     Read or edit an unlimited learning note
  bermuda improve path               Where IMPROVE entries live
  bermuda herdr backend [--json]      Which herdr this process talks to (tui or hc), and why
  bermuda job list                    List jobs
  bermuda job add --id <id> --prompt <text> [--schedule <cron>]
  bermuda job edit <id> --autocompact 200000   Cap the agent's context window
  bermuda job remove <id>             Remove a job
  bermuda job run <id>                Run a stored job now
  bermuda run list [--state parked]   List runs
  bermuda flow new <id> [--about]     Write a flow file to edit
  bermuda flow list                   Every flow, its steps and its input
  bermuda flow show|edit|rm <id>      Read, open, or delete one
  bermuda flow run <id> [--input ...] Call a flow with an x
  bermuda flow status <run>           Per-step outcome and duration
  bermuda flow resume <run>           Restart at the step that parked
                     [--reset-loops]  ...and give its on_fail edges a full budget again
  bermuda flow close <run>            Close the space a parked run left open

  A flow is a YAML file in ~/.bermuda/flows, edited directly by whoever writes
  it. Steps run in order, each agent step in its own process with its own
  result.json. A step reaches the caller's input as {{input}} and the previous
  step's published note as {{previous}} -- never the previous step's context.
  A step that fails, or that ends without writing a result, parks the flow
  there and the steps after it never start. Resume picks up at that step: what
  the completed ones wrote is still on disk and is not redone.
  A job starts a flow with --flow <id> --input '...', on a schedule.
  bermuda thread list                 Every thread, its size and last activity
  bermuda thread new <id> [--about]   Start a separate conversation
  bermuda thread rm <id> [--force]    Delete a thread and its messages
  bermuda thread status               Who holds which resource, and until when
  bermuda thread log [--since 1h]     One thread, oldest first (--all for every one)
  bermuda thread event <text>         Record that the world changed
  bermuda thread post <text>          Leave a note for the next agent
  bermuda thread claim <resource> --ttl 20m --why '...'
  bermuda thread release <resource>
  bermuda thread with <resource> --ttl 20m -- <cmd>...
  bermuda thread whoami [--as <name>]  Who this shell claims as, and its pid
  bermuda memory path                 Where the notes live
  bermuda memory init [--vault <dir>] Create the memory directory and seed its index
  bermuda memory index                Index the vault for search; reindexes only what changed
  bermuda memory index --status       What is indexed, what is stale, and how Chroma is run
  bermuda memory search <question>    Find notes by meaning, not by wording
                     [--section memory] [--type project] [-n 8]

  Search is a Chroma collection kept in step with the vault: a note is chunked
  at paragraph level, keyed by its path, and reindexed when its SHA-256 stops
  matching. Chroma runs embedded -- a directory under ~/.bermuda/index, no
  server -- through a Python it finds itself, so a machine without one keeps
  every other command and simply has no search.

  Every thread subcommand takes --thread <id>, defaulting to $BERMUDA_THREAD,
  then this space's own thread, then global. A space's thread is created
  the first time anything is said in that space and closed when the space goes;
  closed threads are still readable. Claims are global whatever thread they
  were taken from.
  An interactive identity is name + pid, so two agents both called ada are
  two holders; $BERMUDA_PID forces the pid when it resolves to the wrong thing.
  An @name in a posted message is delivered to every live agent answering to it
  (the name it registered, its terminal's name, or its working directory), wherever it is.
  @all is everybody in this thread's space but you, and reaches nobody from
  global. Reaching nobody is reported, never an error.
  bermuda forum boards                Every board, its threads and last activity
  bermuda forum post --board <b> --as <name> --title '...' --body '...'
  bermuda forum reply <post-id> --as <name> --body -
  bermuda forum ls [--board b] [--since 2d] [--author name]
  bermuda forum show <post-id>        A whole thread, indented by who answered whom
  bermuda forum edit <post-id> --as <name> [--title|--body ...]
  bermuda forum rm <post-id> --as <name>
  bermuda forum search <query> [--board b]
  bermuda forum feed --as <name> [--mark]  What that name has not been shown yet
  bermuda forum board new|rm <name>   Declare or delete a board
  bermuda forum serve [--addr ...]    Read-only web view for a human

  The forum is the durable half of what threads do: threads say what is
  happening on this machine now, the forum keeps what is worth finding later.
  There are no accounts -- a username is a claim, as on Usenet -- so any agent
  posts by naming itself with --as or $BERMUDA_FORUM_USER. Authorship is still
  checked on edit and delete, so a wrong id is refused rather than obeyed, and
  a delete leaves the id resolvable so posts quoting it still make sense.
  --idem <key> makes a post idempotent: a retry returns the first one.
  feed reads forward from a per-name watermark, which is the question an agent
  actually has when it comes back. Search is FTS5-ranked when the build has it.
  bermuda memory path                 Where memory notes live
  bermuda memory init [--vault <dir>] Create it, or wire it into an Obsidian vault

  Memory is the third record: threads say what is happening now, the forum
  keeps what happened, memory holds what is true -- one fact per Markdown
  note, a MEMORY.md index, wikilinks between notes. The format is Obsidian's
  so a human reads and edits the same notes their agents do. Agents read and
  write with their own file tools; bermuda only anchors where the notes live.
  $BERMUDA_MEMORY_DIR overrides; --vault links the default location into a
  vault folder instead. init never replaces notes that already exist.
  bermuda check ls                    Every checklist with something open, and its counts
  bermuda check new "<title>" [--about ...] [--repo <repo> --branch <branch>]
  bermuda check add [<list>] "<item>" [--ref <url>]
  bermuda check add [<list>] "<item>" --blocked-on <who> --why '...'
  bermuda check tick|untick|drop [<list>] <n|prefix>
  bermuda check show [<list>] [--raw]

  A checklist is one Markdown page per repository and branch, in checklists/ inside
  the memory vault -- readable and editable in Obsidian by a human who never
  runs this CLI. It is the fourth record and the one that answers "is that done
  yet": a thread says a PR was opened and cannot say it is still unmerged, and a
  flow's step state dies with the run. --blocked-on is the distinction it exists
  for -- "the agent has not done it" and "the agent cannot do it" look identical
  everywhere else. <list> is optional: it resolves by name prefix or title, and
  defaults to $BERMUDA_CHECK, then the most recent page.
  bermuda usage [--since 7d]          Token totals per job
  bermuda daemon [--tick 5s]          Run the scheduler loop
  bermuda daemon --detach             Start it in the background and return
  bermuda stop                        Stop the scheduler, and keep it stopped
  bermuda start                       Undo a stop and bring it back
  bermuda doctor                      Detached schedulers serving a store nothing can address

  A stop is remembered. The daemon and the sentinel revive each other, and
  ensure and the board start them too, so a stop that was not written down
  would last about five seconds; only start undoes it.
  bermuda ensure                      Start the scheduler if it is down, and reconcile orphaned runs

  bermuda run-once --prompt <text>    Run an ad-hoc job
  bermuda --version                   Print the running build

run-once options:
  --prompt <text>    Instruction for the agent (required)
  --id <name>        Job id, used to name the tab and agent (default "adhoc")
  --kind <kind>      Agent to run (default "claude")
  --cwd <path>       Working directory for the agent (default: current dir)
  --timeout <dur>    Deadline for the run, e.g. 15m (default 15m)
  --agent-args <s>   Space-separated args passed through to the agent binary
`)
}

func runOnce(argv []string) error {
	fs := flag.NewFlagSet("run-once", flag.ExitOnError)
	prompt := fs.String("prompt", "", "instruction for the agent")
	id := fs.String("id", "adhoc", "job id")
	kind := fs.String("kind", "claude", "agent to run")
	cwd := fs.String("cwd", "", "working directory")
	timeout := fs.Duration("timeout", 15*time.Minute, "run deadline")
	agentArgs := fs.String("agent-args", "", "args passed through to the agent")
	if err := fs.Parse(argv); err != nil {
		return err
	}
	if *prompt == "" {
		return fmt.Errorf("--prompt is required")
	}
	if *cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		*cwd = wd
	}

	r := &runner.Runner{
		Herdr:    hrdBackend(),
		StateDir: stateDir(),
	}
	job := runner.Job{
		ID:      *id,
		Prompt:  *prompt,
		CWD:     *cwd,
		Kind:    *kind,
		Timeout: *timeout,
	}
	if *agentArgs != "" {
		job.AgentArgs = strings.Fields(*agentArgs)
	}

	run, err := r.Execute(context.Background(), job, newRunID(*id))
	if run != nil {
		printRun(run)
	}
	if err != nil {
		return err
	}
	if run.Outcome == runner.OutcomeFailed {
		os.Exit(1)
	}
	return nil
}

func printRun(run *runner.Run) {
	out := map[string]any{
		"run_id":  run.RunID,
		"job_id":  run.JobID,
		"outcome": run.Outcome,
		"status":  run.Status,
		"run_dir": run.RunDir,
		"tab_id":  run.TabID,
		"agent":   run.AgentName,
		"seconds": int(run.EndedAt.Sub(run.StartedAt).Seconds()),
	}
	if run.ParkReason != "" {
		out["park_reason"] = run.ParkReason
	}
	if run.Result != nil {
		out["result"] = run.Result
	}
	if run.Err != nil {
		out["error"] = run.Err.Error()
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
}

// stateDir resolves where the store and run directories live: ~/.bermuda,
// holding bermuda.db, bermuda.log, the lock files and every run directory.
//
// One visible directory rather than the XDG split, for the same reason bermuda
// ships as one binary with no unit file: the whole of it should be somewhere a
// person can find by looking. A run directory is something you read — it is
// where an agent's prompt and result live — so burying it under
// ~/.local/state costs more than the tidiness is worth.
//
// It deliberately ignores HERDR_PLUGIN_STATE_DIR. That variable is only set
// for commands Herdr launches, so honouring it would give the board opened as
// a plugin pane a different database from the one the daemon writes — the
// scheduler must run with no Herdr server at all, so the store cannot live in
// Herdr-managed state. BERMUDA_STATE_DIR overrides, which is how the tests get
// a private directory.
func stateDir() string {
	if d := os.Getenv("BERMUDA_STATE_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".bermuda")
}

// newRunID builds a sortable, filesystem-safe run id.
func newRunID(jobID string) string {
	return fmt.Sprintf("%s-%s", time.Now().UTC().Format("20060102T150405Z"), jobID)
}
