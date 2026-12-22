package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/index"
	"github.com/bon5co/bermuda/v4/internal/lockfile"
	"github.com/bon5co/bermuda/v4/internal/runner"
	"github.com/bon5co/bermuda/v4/internal/sched"
	"github.com/bon5co/bermuda/v4/internal/store"
)

// daemonOpts is what `bermuda daemon` accepts.
type daemonOpts struct {
	tick        *time.Duration
	concurrency *int
	detach      *bool
}

// daemonFlagSet is separate from daemonCmd so a test can ask which flags exist
// without running a scheduler — which is how the plugin manifest came to invoke
// a --detach that nothing defined.
func daemonFlagSet() (*flag.FlagSet, *daemonOpts) {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	return fs, &daemonOpts{
		tick:        fs.Duration("tick", defaultTick, "how often to check for due jobs"),
		concurrency: fs.Int("concurrency", defaultConcurrency, "maximum jobs running at once"),
		detach:      fs.Bool("detach", false, "start the scheduler in the background and return"),
	}
}

// daemonCmd runs the scheduler loop.
//
// The daemon is hosted by the Herdr plugin's startup hook, which fires again
// on live handoff, so it must be safe to start repeatedly: the lock makes
// every start after the first a no-op.
func daemonCmd(argv []string) error {
	fs, opts := daemonFlagSet()
	if err := fs.Parse(argv); err != nil {
		return err
	}
	tick, concurrency, detach := opts.tick, opts.concurrency, opts.detach

	// --detach is what a startup hook needs: the hook is reaped rather than
	// supervised, so a foreground daemon dies with it. The plugin manifest and
	// the README have both asked for this flag since before it existed, which
	// meant one failed hook printing "flag provided but not defined" on every
	// Herdr start.
	if *detach {
		return ensureRunning("--tick", tick.String())
	}

	lock, err := lockfile.Acquire(lockPath(roleDaemon))
	if err != nil {
		var held *lockfile.ErrHeld
		if errors.As(err, &held) {
			// Not an error: repeated starts are how the startup hook, the
			// board, and the sentinel all behave.
			fmt.Println("bermuda:", held.Error())
			return nil
		}
		return err
	}
	defer lock.Release()

	// Record which build is serving this role, so a later `bermuda ensure`
	// can tell a running scheduler from a current one.
	recordBuildStamp(roleDaemon)

	s, err := openStore()
	if err != nil {
		return err
	}
	defer s.Close()

	// Whatever killed the previous daemon may have stranded a run mid-flight,
	// and the sentinel restarts within seconds — so this is the first chance to
	// put those rows right.
	reconcileOnStart(s)

	ctx, stop := signalContext()
	defer stop()

	// The scheduler watches the sentinel just as the sentinel watches it, so
	// killing either one leaves a survivor that restores the pair.
	go watchPeer(ctx, roleDaemon, stop)

	d := &daemon{store: s, tick: *tick, slots: make(chan struct{}, *concurrency)}
	fmt.Printf("bermuda: daemon started (tick %s, concurrency %d, pid %d)\n",
		*tick, *concurrency, os.Getpid())
	d.run(ctx)
	fmt.Println("bermuda: daemon stopped")
	return nil
}

const (
	defaultTick        = 5 * time.Second
	defaultConcurrency = 4
	// defaultReconcileEvery is how often the daemon re-reads parked runs
	// against the disk. It is minutes rather than seconds because a park it
	// corrects is one an agent finished after the supervisor gave up, and an
	// agent that overran by that much is not going to finish within a tick.
	defaultReconcileEvery = 5 * time.Minute
	// defaultIndexEvery is how often the vault is re-hashed against the search
	// index. Minutes, not seconds: the notes are written by people and agents
	// finishing a piece of work, so a change that is five minutes old is still
	// the freshest thing anybody could ask about. The sweep itself is a
	// directory walk and a hash — no helper process starts unless a file
	// actually changed — which is what makes it cheap enough to leave on.
	defaultIndexEvery = 5 * time.Minute
)

// signalContext cancels on interrupt or termination.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
}

// daemon evaluates schedules and launches due runs.
type daemon struct {
	store *store.Store
	tick  time.Duration
	// slots bounds how many jobs run at once.
	slots chan struct{}

	mu sync.Mutex
	// inflight is the set of job ids currently running, which is what enforces
	// the no-overlap rule.
	inflight map[string]bool
	wg       sync.WaitGroup

	// exec runs one job. It is a field so a test can count what a sweep
	// launches without starting agents — the whole execution path was
	// untestable, and a catchup policy that launched one run per sweep instead
	// of the backlog it owed went unnoticed for that reason.
	exec func(context.Context, *store.Store, store.Job, string) (*runner.Run, error)

	// reconcileEvery is how often parked runs are re-read from disk. Zero means
	// the default; a test sets it short.
	reconcileEvery time.Duration
	// reconcile corrects parks the disk contradicts. A field for the same
	// reason exec is one.
	reconcile func(context.Context, *store.Store) (int, error)

	// indexEvery is how often the vault is swept into the search index. Zero
	// means the default; a test sets it short.
	indexEvery time.Duration
	// indexVault brings the search index back in step. A field so a test can
	// drive the ticker without a Python on the machine.
	indexVault func(context.Context) (index.Report, error)
	// indexOff latches once the helper turns out to be missing. Saying it
	// every five minutes forever would be the loudest thing in the log and
	// would still be the same sentence.
	indexOff bool
}

// sweepIndex reindexes whatever changed in the vault since the last sweep.
//
// Nothing here is fatal. A machine with no Python cannot search its notes, and
// that is a smaller problem than a scheduler that stops running jobs because
// of it — so the first refusal turns the sweep off for this process and every
// other failure is reported and retried on the next tick.
func (d *daemon) sweepIndex(ctx context.Context) {
	if d.indexOff {
		return
	}
	d.indexOff = d.performIndexSweep(ctx)
}

// performIndexSweep runs in the index worker and returns the missing-Python
// latch. Only run's event loop owns indexOff during daemon operation.
func (d *daemon) performIndexSweep(ctx context.Context) (off bool) {
	fn := d.indexVault
	if fn == nil {
		c := indexClient()
		if _, err := os.Stat(c.Root()); err != nil {
			// No vault, nothing to index, and no index directory created for
			// an install that never asked for one.
			return false
		}
		fn = func(ctx context.Context) (index.Report, error) { return c.Sweep(ctx, false, nil) }
	}
	rep, err := fn(ctx)
	if err != nil {
		if errors.Is(err, index.ErrNoPython) {
			fmt.Fprintln(os.Stderr, "bermuda: vault search is off —", helperHowTo)
			return true
		}
		if ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "bermuda: index sweep:", err)
		}
		return false
	}
	if rep.Indexed > 0 || rep.Removed > 0 {
		fmt.Printf("bermuda: indexed %d note(s), removed %d, %d chunk(s), %d embedded, %d reused in %s\n",
			rep.Indexed, rep.Removed, rep.Chunks, rep.Embedded, rep.Reused, rep.Took.Round(time.Millisecond))
	}
	return false
}

// reconcileStale corrects the runs that were parked for want of a result which
// has since been written.
//
// A park is a verdict about a moment, and the agent outlives the process that
// passed it: a run whose agent wrote result.json ten minutes after the deadline
// stays filed as broken until someone restarts the daemon or runs the ensure
// hook by hand. Nothing else on this machine looks, so the self-heal shift
// spends an agent every morning re-deciding that a finished job is fine.
func (d *daemon) reconcileStale(ctx context.Context) {
	fn := d.reconcile
	if fn == nil {
		fn = reconcileParked
	}
	n, err := fn(ctx, d.store)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bermuda: reconcile parked:", err)
		return
	}
	if n > 0 {
		fmt.Printf("bermuda: corrected %d park(s) the disk contradicts\n", n)
	}
}

// execute runs one job, through whatever exec is set to.
func (d *daemon) execute(ctx context.Context, j store.Job) (*runner.Run, error) {
	if d.exec != nil {
		return d.exec(ctx, d.store, j, "scheduled")
	}
	return Execute(ctx, d.store, j, "scheduled")
}

func (d *daemon) run(ctx context.Context) {
	d.inflight = map[string]bool{}
	t := time.NewTicker(d.tick)
	defer t.Stop()
	every := d.reconcileEvery
	if every == 0 {
		every = defaultReconcileEvery
	}
	rt := time.NewTicker(every)
	defer rt.Stop()
	indexEvery := d.indexEvery
	if indexEvery == 0 {
		indexEvery = defaultIndexEvery
	}
	it := time.NewTicker(indexEvery)
	defer it.Stop()
	// One worker, one pending bit. The event loop owns both and indexOff;
	// completion carries the worker's result rather than sharing mutable state.
	// This worker never uses the job WaitGroup: shutdown still lets started
	// jobs finish, while cancelling and waiting for indexing independently.
	var indexing chan bool
	pending := false
	startIndex := func() {
		if d.indexOff || ctx.Err() != nil {
			return
		}
		done := make(chan bool, 1)
		indexing = done
		go func() { done <- d.performIndexSweep(ctx) }()
	}
	for {
		select {
		case <-ctx.Done():
			if indexing != nil {
				d.indexOff = <-indexing
			}
			// Let running jobs finish: killing an agent mid-turn would leave a
			// run that is neither done nor parked.
			d.wg.Wait()
			return
		case <-t.C:
			d.sweep(ctx)
		case <-rt.C:
			d.reconcileStale(ctx)
		case <-it.C:
			if indexing != nil {
				pending = true
			} else {
				startIndex()
			}
		case off := <-indexing:
			d.indexOff = off
			indexing = nil
			if pending {
				pending = false
				startIndex()
			}
		}
	}
}

// sweep launches every job that is due and not already running.
func (d *daemon) sweep(ctx context.Context) {
	d.syncWorkspaceThreads(ctx)
	jobs, err := d.store.Jobs(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bermuda: read jobs:", err)
		return
	}
	now := time.Now()
	for _, j := range jobs {
		var anchor time.Time
		if last, err := d.store.LastRun(ctx, j.ID); err == nil {
			anchor = last.StartedAt
		}
		fires, err := sched.Due(j, anchor, now)
		if err != nil {
			// A single malformed schedule must not stop the sweep.
			fmt.Fprintln(os.Stderr, "bermuda:", err)
			continue
		}
		if len(fires) == 0 {
			continue
		}
		if d.stillRunning(ctx, j) {
			// Still running from a previous fire. Skipping is the safe
			// default: a job whose runs outlast its interval would otherwise
			// stack up agents without bound.
			continue
		}
		if !d.claim(j.ID) {
			continue
		}
		// One claim for the whole backlog, and the runs go in series inside
		// it. This loop used to call claim per fire and break as soon as one
		// was refused, so catchup=all launched exactly one run per sweep — and
		// the next sweep measured from that run, which put the rest of the
		// backlog behind the anchor and lost it. Three documented policies,
		// one behaviour.
		if len(fires) > 1 {
			fmt.Printf("bermuda: job %s owes %d fires; replaying them in series\n",
				j.ID, len(fires))
		}
		d.launch(ctx, j, len(fires))
	}
}

// syncWorkspaceThreads opens a thread for every workspace herdr reports, and
// closes the thread of any workspace it no longer reports.
//
// Opening them up front is what puts every space on the board and in `thread
// list`, rather than only the ones an agent has already spoken in.
//
// A workspace thread is created without anyone asking, so it has to be tidied
// without anyone asking too: otherwise `thread list` fills with the spaces of
// every window ever opened, and choosing where to write means reading a list of
// conversations that ended.
//
// Closing is not deleting. The messages stay readable — what changed on this
// machine is still true after the window is shut — the thread just leaves the
// list and stops accepting writes.
//
// Every failure here is silent except an unreachable herdr, and even that only
// skips the sweep. Herdr reporting no workspaces because it is down must never
// be read as every workspace having closed: that would retire every thread on
// the machine at once, and closing is not something a tick should be able to do
// on bad information.
func (d *daemon) syncWorkspaceThreads(ctx context.Context) {
	c := hrdBackend()
	if src, ok := c.(thrSpaceSource); ok && c.Name() == herdr.NameHC {
		d.thrSyncHCThreads(ctx, src)
		return
	}
	spaces, err := c.WorkspaceList(ctx)
	if err != nil || len(spaces) == 0 {
		return
	}
	live := make([]string, 0, len(spaces))
	for _, w := range spaces {
		live = append(live, w.WorkspaceID)
		// Silent, like the rest of this sweep: a failure that persists would
		// otherwise write a line to bermuda.log every tick, and the first agent to
		// post in the space creates the thread anyway.
		_, _ = d.store.EnsureWorkspaceThread(ctx, w.WorkspaceID, w.Label)
	}
	closed, err := d.store.CloseVanishedWorkspaces(ctx, live, time.Now())
	if err != nil {
		fmt.Fprintln(os.Stderr, "bermuda: retire closed workspaces:", err)
		return
	}
	for _, id := range closed {
		fmt.Printf("bermuda: workspace gone, thread %s closed — `bermuda thread log "+
			"--thread %s` still reads it\n", id, id)
	}
}

// thrSyncHCThreads is syncWorkspaceThreads under herdr-core (S2.10).
//
// The live set is every space in herdr-app's layout document plus every virtual
// space in bermuda's own record, and a thread is opened for each. Threads are
// closed only for hc: workspaces that are not in it, and only when the layout
// document was read and held at least one space: an empty layout is core with no
// window state, not every space having closed. The close is scoped to hc: ids in
// the store, so it cannot touch a thread of the TUI backend or one made by hand,
// and the TUI sync above cannot touch these.
func (d *daemon) thrSyncHCThreads(ctx context.Context, src thrSpaceSource) {
	live, err := src.ThrLiveSpaces(ctx)
	if err != nil {
		return
	}
	for _, w := range live.All() {
		_, _ = d.store.EnsureWorkspaceThread(ctx, w.WorkspaceID, w.Label)
	}
	var closed []string
	switch {
	case live.CanClose:
		closed, err = d.store.CloseVanishedHCWorkspaces(ctx, live.IDs(), time.Now())
	case live.FxCanCloseReal:
		// The record of virtual spaces could not be read (R3): a real space that
		// vanished is still closed, and a virtual space's thread is left as it
		// is: neither closed nor counted live.
		closed, err = d.store.FxCloseVanishedHCRealWorkspaces(ctx, live.IDs(), time.Now())
	default:
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "bermuda: retire closed workspaces:", err)
		return
	}
	for _, id := range closed {
		fmt.Printf("bermuda: workspace gone, thread %s closed — `bermuda thread log "+
			"--thread %s` still reads it\n", id, id)
	}
}

// stillRunning reports whether a previous fire of this job is still going.
//
// The in-memory claim below is the fast path and covers the common case, but it
// is rebuilt empty every time the daemon starts. A scheduler that restarts
// while a run is in flight — which the stale-build eviction does on purpose —
// therefore forgets what it was running and launches a second agent on the next
// sweep. For an ordinary job that is a wasted run; for a `--keep-context` job it
// is two agents writing into one conversation, which is the failure that record
// exists to prevent.
//
// So the store is asked as well. A row that says "running" is trusted only
// while it could still be true: a run cannot outlive its job's own timeout, and
// past that it is not a run any more, only a row. Two rows on this machine sat
// at "running" for over a month, and a guard that believed them would disable
// their jobs forever — the same reasoning, and the same bound, as runsInFlight.
func (d *daemon) stillRunning(ctx context.Context, j store.Job) bool {
	runs, err := d.store.JobRuns(ctx, j.ID, inFlightLookback)
	if err != nil {
		// The claim below still guards the common case. Refusing to fire
		// because the store could not be read would turn a transient error
		// into a silently skipped schedule.
		fmt.Fprintln(os.Stderr, "bermuda: check running runs:", err)
		return false
	}
	timeout := j.Timeout
	if timeout <= 0 {
		timeout = defaultJobTimeout
	}
	now := time.Now()
	for _, r := range runs {
		if r.Outcome != store.StepRunning {
			continue
		}
		if r.StartedAt.IsZero() || now.Sub(r.StartedAt) < timeout+inFlightGrace {
			return true
		}
	}
	return false
}

// inFlightLookback bounds how far back stillRunning reads. A job's own recent
// rows are all that can describe a fire still in flight, and the newest rows
// come first.
const inFlightLookback = 5

// claim marks a job as running, reporting false when it already is.
func (d *daemon) claim(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.inflight[id] {
		return false
	}
	d.inflight[id] = true
	return true
}

func (d *daemon) release(id string) {
	d.mu.Lock()
	delete(d.inflight, id)
	d.mu.Unlock()
}

func (d *daemon) launch(ctx context.Context, j store.Job, times int) {
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		defer d.release(j.ID)

		for i := range times {
			// Block until a slot frees. The job is already claimed, so it
			// cannot be launched twice while it waits here.
			select {
			case d.slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			// A backlog stops at shutdown; a run already started does not.
			if i > 0 && ctx.Err() != nil {
				<-d.slots
				return
			}

			// The run gets a context that shutdown does not cancel. The
			// scheduler's ctx reaches exec.CommandContext through herdrcli, so
			// SIGTERM used to kill every agent mid-turn — leaving exactly the
			// run that is neither done nor parked that d.run() claims to
			// prevent by waiting. The run's own timeout still bounds it.
			run, err := d.execute(context.WithoutCancel(ctx), j)
			<-d.slots
			switch {
			case err != nil:
				fmt.Fprintf(os.Stderr, "bermuda: job %s: %v\n", j.ID, err)
			case run != nil:
				fmt.Printf("bermuda: job %s %s (%s)\n", j.ID, run.Outcome, run.RunID)
			}
		}
	}()
}
