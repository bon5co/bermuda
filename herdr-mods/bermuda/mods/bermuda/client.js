// Finding the bermuda program, running it, and starting the long ones.

import { exec, hc, home, props, settings, shared, window } from "herdr";

// Where a person's own choice of program is kept, shared by every copy.
export const PATH_KEY = "bermuda.path";
export const INSTALL = "go install github.com/bon5co/bermuda/v4/cmd/bermuda@latest";

const untilde = path => path.replace(/^~(?=[/\\])/, home());

// The prop wins over the saved path: a layout that names a program means it.
export function chosenPath() {
  const path = props()?.bermuda || shared(PATH_KEY);
  return typeof path === "string" && path.trim() ? untilde(path.trim()) : null;
}

// The app can be started with a short PATH (from the Dock), so the two places an
// install lands in are tried as well.
export function candidates() {
  const own = chosenPath();
  return own ? [own] : ["bermuda", `${home()}/.local/bin/bermuda`, `${home()}/go/bin/bermuda`];
}

// This window is herdr-core's, so what is started here belongs there, whatever
// else runs on the machine. Native Windows has no env program to say it with, and
// no other herdr to confuse it with.
const native = () => window()?.platform === "windows" && !settings().wsl;
const withEnv = (vars, argv) => native() ? argv : ["env", ...vars, ...argv];
const HC = "BERMUDA_HERDR=hc";

export class NotFound extends Error {}

export class Client {
  constructor() { this.bin = null; }

  // One short command. Resolves with { code, stdout, stderr }; throws NotFound when
  // there is no bermuda to run.
  async call(args, timeout = 20000) {
    const own = chosenPath(), state = props()?.state;
    if (this.own !== own) { this.own = own; this.bin = null; }
    const vars = state ? [HC, `BERMUDA_STATE_DIR=${untilde(state)}`] : [HC];
    for (const bin of this.bin ? [this.bin] : candidates()) {
      const [command, ...rest] = withEnv(vars, [bin, ...args]);
      let result;
      try { result = await exec(command, rest, { cwd: home(), timeout }); }
      catch (error) {
        if (/time/i.test(String(error))) throw new Error(`bermuda ${args[0]} did not answer within ${timeout / 1000} seconds.`);
        continue;
      }
      // env's own answers for "no such program" and "not a program".
      if (result.code === 127 || result.code === 126) continue;
      this.bin = bin;
      return result;
    }
    this.bin = null;
    throw new NotFound();
  }

  // A command that lasts as long as the work does gets a herdr-core terminal of its
  // own: it outlives this pane and the window, and exec would end it after ten
  // minutes. Resolves once it has ended, with bermuda's message when it failed.
  async launch(args, snap, cwd) {
    const vars = [HC, `BERMUDA_STATE_DIR=${snap.state_dir}`];
    const started = await hc(["run", "--bg", "--no-parent", "--no-notify", "--json", "--cwd", cwd || home(),
      "--label", "bermuda.mod=1", "--", ...withEnv(vars, [snap.bin, ...args])]);
    if (started.code !== 0) throw new Error(said(started));
    const { address } = JSON.parse(started.stdout);
    let end;
    do {
      const waited = await hc(["wait", address, "--timeout", "20", "--json"]);
      if (waited.code !== 0) return null; // Somebody removed it; the run itself is on record.
      end = JSON.parse(waited.stdout);
    } while (!end.ended);
    const screen = end.exit_code === 0 ? null : await hc(["read", address, "--lines", "400"]);
    await hc(["rm", address]);
    if (!screen) return null;
    // A run that parked or failed also ends with a code of its own. That is the run's
    // news, printed as JSON, and it is in the list; only what follows it is an error.
    const report = screen.stdout.lastIndexOf("\n}\n");
    return report < 0 ? said({ code: end.exit_code ?? "none", stdout: screen.stdout, stderr: "" })
      : complaint(screen.stdout.slice(report));
  }

  // The terminals of launches whose pane was closed before they ended. Their runs are
  // on record; a minute leaves another copy of this pane time to read its own.
  async sweep() {
    const mine = JSON.parse((await hc(["ls", "--all", "--label", "bermuda.mod=1", "--json"])).stdout).terminals;
    for (const { address } of mine.filter(one => one.state === "finished")) {
      const { finished_ms } = JSON.parse((await hc(["get", address, "--json"])).stdout);
      if (Date.now() - finished_ms > 60000) await hc(["rm", address]);
    }
  }
}

// What bermuda wrote about a failure. Its own lines start with "bermuda: ".
export function complaint(text) {
  const lines = (text ?? "").split("\n");
  const at = lines.findIndex(line => line.startsWith("bermuda: "));
  if (at < 0) return null;
  return lines.slice(at).map(line => line.replace(/^bermuda: /, "").trim()).filter(Boolean).join("\n").slice(0, 600);
}

export function said({ code, stdout, stderr }) {
  return complaint(stderr) || complaint(stdout) || (stderr || stdout).trim().slice(0, 600) || `It ended with code ${code} and said nothing.`;
}

export const tooOld = result => /flag provided but not defined: -json/.test(result.stderr + result.stdout);
