// Bermuda's records in the words a person would use.

const REASONS = {
  blocked: "Agent is waiting for your answer",
  timeout: "Ran out of time",
  no_result: "Ended without a result",
  bad_result: "Left a result that can't be read",
  agent_lost: "Its agent went away",
  orphaned: "Its agent went away",
  step_failed: "A step failed",
  loop_exhausted: "Used up its retries",
  loop_stuck: "Retries changed nothing",
  overwatch: "Stopped by its overwatch",
  overwatch_spent: "Its overwatch ran out of tries",
};

export const reason = code => REASONS[code] ?? (code ? code.replace(/_/g, " ").replace(/^./, c => c.toUpperCase()) : "Needs a look");

export const brief = (text, most) => text.length > most ? `${text.slice(0, most - 1).trimEnd()}…` : text;

// A reason in the middle of a sentence.
export const lower = text => text.replace(/^[A-Z](?=[a-z ])/, c => c.toLowerCase());

const OUTCOMES = { running: "Running", done: "Done", failed: "Failed", parked: "Parked", pending: "Not started" };
export const outcome = code => OUTCOMES[code] ?? code;

export const count = (n, one, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

const ms = time => Date.parse(time);

function span(milliseconds) {
  const seconds = Math.max(0, Math.round(milliseconds / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return minutes % 60 && hours < 10 ? `${hours}h ${minutes % 60}m` : `${hours}h`;
  return `${Math.floor(hours / 24)}d`;
}

export function ago(time) {
  if (!time) return "";
  const past = Date.now() - ms(time);
  return past < 60000 ? "now" : span(past).split(" ")[0];
}

export const agoLong = time => { const a = ago(time); return a === "now" ? "just now" : `${a} ago`; };

// How long something took, or has been going.
export const took = (from, to) => from ? span((to ? ms(to) : Date.now()) - ms(from)) : "";

// Bermuda writes times with its own machine's offset, so the clock is in the text.
export const clock = time => time.slice(11, 16);

const DAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

// A clock time near `today` (a snapshot's own time), and a date further out.
export function when(time, today) {
  const day = text => Date.parse(text.slice(0, 10) + "T00:00:00Z") / 86400000;
  const away = day(time) - day(today);
  if (away === 0) return clock(time);
  if (away === 1) return `tomorrow ${clock(time)}`;
  if (away > 1 && away < 7) return `${DAYS[(day(time) + 4) % 7]} ${clock(time)}`;
  return `${MONTHS[Number(time.slice(5, 7)) - 1]} ${Number(time.slice(8, 10))}, ${clock(time)}`;
}

// "every 2h0m0s" is how Go prints two hours.
export const schedule = text => text.replace(/(\d[hm])0m0s$/, "$1").replace(/(\d+m)0s$/, "$1").replace(/^every/, "Every");

// Where a flow run got to: "2 of 4 · verify".
export function progress({ steps, steps_total }) {
  const done = steps.filter(s => s.outcome === "done").length;
  const at = steps.find(s => s.outcome !== "done");
  return `${done} of ${steps_total ?? steps.length}${at ? ` · ${at.id}` : ""}`;
}

// What is wrong with a flow file, without the YAML reader's own preamble.
export const fault = text => text.replace(/^yaml: (unmarshal errors:)?\s*/, "").replace(/ in type [\w.]+/g, "").trim();

// The one line under a run's name.
export function runLine(run) {
  const steps = run.steps?.length ? run.steps : null;
  switch (run.outcome) {
    case "running": return steps ? `Running, ${progress(run)}` : "Running";
    case "parked": {
      const at = steps?.find(s => s.outcome !== "done");
      return at ? `Stopped at ${at.id}: ${at.note || lower(reason(run.park_reason))}` : reason(run.park_reason);
    }
    default: return run.note || outcome(run.outcome);
  }
}
