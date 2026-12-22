// Package herdrtest is the test kit for the hc backend: stub executables that
// stand in for hc, herdr-app and herdr, answer from a script, and record what
// they were asked.
//
// The real herdr-core must never be reached from a unit test, so every test of
// code that runs hc points BERMUDA_HC_BIN (and BERMUDA_HERDR_APP_BIN, HERDR_BIN_PATH)
// at one of these. A Fake is a /bin/sh script written into the test's temp
// directory, like the herdr stand-ins the older tests write by hand; it needs
// nothing built and nothing but a POSIX shell and cat.
//
//	hc := herdrtest.NewHC(t).Use("BERMUDA_HC_BIN")
//	hc.OnRPC("terminal.list", herdrtest.Result(`{"terminals":[]}`))
//	hc.OnCLI("send", herdrtest.CLIError("unavailable", "t7 is still starting"), herdrtest.Out(`{"started":true}`))
//	... run the code under test ...
//	hc.CLI("send")  // what it was asked
//
// A rule answers every call that matches it; the n-th matching call gets the
// n-th reply, and the last reply repeats. Rules added later win over earlier
// ones, so a test can override a default. A call no rule matches fails loudly:
// exit 1 with "fake: no rule for ..." on stderr for a CLI call, a JSON-RPC
// unknown_method error for an RPC one.
//
// JSON-RPC requests are matched by the "method" and `contains`, and answered one
// per line. The stub finds id and method by pattern, which holds because
// herdr.HC writes every request as {"jsonrpc":"2.0","id":N,"method":"...",...}
// in that order; a test that sends its own requests must keep it.
package herdrtest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Fake is one stub executable.
type Fake struct {
	t     testing.TB
	dir   string
	bin   string
	rules int
}

// NewHC returns a stub named hc.
func NewHC(t testing.TB) *Fake { return newFake(t, "hc") }

// NewHerdrApp returns a stub named herdr-app.
func NewHerdrApp(t testing.TB) *Fake { return newFake(t, "herdr-app") }

// NewHerdr returns a stub named herdr, for the TUI side of backend selection.
func NewHerdr(t testing.TB) *Fake { return newFake(t, "herdr") }

func newFake(t testing.TB, name string) *Fake {
	t.Helper()
	root := t.TempDir()
	f := &Fake{t: t, dir: filepath.Join(root, "scenario"), bin: filepath.Join(root, "bin", name)}
	for _, d := range []string{filepath.Join(f.dir, "rules"), filepath.Join(f.dir, "calls"), filepath.Dir(f.bin)} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatalf("herdrtest: %v", err)
		}
	}
	if err := os.WriteFile(f.bin, []byte(script), 0o700); err != nil { // #nosec G306 -- a stub the tests execute, owner-only
		t.Fatalf("herdrtest: write stub: %v", err)
	}
	return f
}

// Bin is the path of the stub executable.
func (f *Fake) Bin() string { return f.bin }

// Dir is the directory the stub is in. Put it first on PATH to make the stub
// what a bare "hc" (or "herdr", "herdr-app") resolves to.
func (f *Fake) Dir() string { return filepath.Dir(f.bin) }

// Use points an environment variable at the stub for the length of the test:
// BERMUDA_HC_BIN, BERMUDA_HERDR_APP_BIN or HERDR_BIN_PATH.
func (f *Fake) Use(env string) *Fake {
	f.t.Helper()
	f.t.Setenv(env, f.bin)
	return f
}

// Reply is one scripted answer.
type Reply struct {
	out, err string
	exit     int
	delay    time.Duration
	hang     bool
	rpc      string // the part of a JSON-RPC response after "id":N,
}

// Out answers a CLI call with this stdout and exit 0.
func Out(stdout string) Reply { return Reply{out: stdout} }

// CLIError answers a CLI call the way hc does: {"error":{kind,message,hint}} on
// stderr, exit 3.
func CLIError(kind, message string) Reply {
	b, _ := json.Marshal(map[string]any{"error": map[string]string{"kind": kind, "message": message, "hint": "fake"}})
	return Reply{err: string(b) + "\n", exit: 3}
}

// OutExit answers a CLI call with stdout and a non-zero exit, for a program
// that reports its error on stdout.
func OutExit(stdout string, exit int) Reply { return Reply{out: stdout, exit: exit} }

// Fail answers a CLI call with plain text on stderr and this exit status, for a
// program that prints no JSON.
func Fail(exit int, stderr string) Reply { return Reply{err: stderr + "\n", exit: exit} }

// Result answers an RPC call with this JSON as its result. It is compacted onto
// one line, because hc answers one response per line and a fixture written
// across several would otherwise be read as several responses.
func Result(raw string) Reply { return Reply{rpc: `"result":` + compact(raw) + "}"} }

func compact(raw string) string {
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(raw)); err != nil {
		return raw
	}
	return b.String()
}

// RPCError answers an RPC call with an error carrying data.kind.
func RPCError(kind, message string) Reply {
	b, _ := json.Marshal(map[string]any{"code": -32000, "message": message, "data": map[string]string{"kind": kind, "hint": "fake"}})
	return Reply{rpc: `"error":` + string(b) + "}"}
}

// Hang never answers. The stub sleeps until the caller kills it.
func Hang() Reply { return Reply{hang: true} }

// After delays the answer.
func (r Reply) After(d time.Duration) Reply { r.delay = d; return r }

// Repeat is n copies of a reply, to script "fails three times, then works".
func Repeat(r Reply, n int) []Reply {
	out := make([]Reply, n)
	for i := range out {
		out[i] = r
	}
	return out
}

// Replies flattens replies and slices of replies into one list.
func Replies(parts ...any) []Reply {
	var out []Reply
	for _, p := range parts {
		switch v := p.(type) {
		case Reply:
			out = append(out, v)
		case []Reply:
			out = append(out, v...)
		default:
			panic(fmt.Sprintf("herdrtest.Replies: %T", p))
		}
	}
	return out
}

// Rule scopes one scripted rule, to refine it after OnCLI or OnRPC.
type Rule struct {
	f   *Fake
	dir string
}

// Contains narrows the rule to calls whose arguments (CLI, space-joined) or
// request line (RPC) contain the text.
func (r Rule) Contains(text string) Rule {
	r.write("contains", text)
	return r
}

// ReadStdin makes the stub record its standard input for a CLI rule. Off by
// default: a stub that reads stdin blocks on a caller that never closes it.
func (r Rule) ReadStdin() Rule {
	r.write("stdin", "1")
	return r
}

// FaHeld keeps the rule out of play until the returned function is called. It
// scripts what happens at a moment ("three seconds after the send, the agent goes
// to work") where a list of replies scripts what happens at a count, which depends
// on how often the code under test looks.
func (r Rule) FaHeld() (release func()) {
	r.write("held", "1")
	return func() {
		// Removing one file is atomic, so a stub running now sees either state.
		if err := os.Remove(filepath.Join(r.dir, "held")); err != nil {
			r.f.t.Errorf("herdrtest: release rule: %v", err)
		}
	}
}

func (r Rule) write(name, content string) {
	r.f.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(content), 0o600); err != nil {
		r.f.t.Fatalf("herdrtest: %v", err)
	}
}

// OnCLI scripts the answer to CLI calls whose space-joined arguments start with
// prefix: "send", "send t7", "run --bg".
func (f *Fake) OnCLI(prefix string, replies ...Reply) Rule { return f.rule("cli", prefix, replies) }

// OnRPC scripts the answer to JSON-RPC requests for a method, sent through
// "connect".
func (f *Fake) OnRPC(method string, replies ...Reply) Rule { return f.rule("rpc", method, replies) }

func (f *Fake) rule(kind, key string, replies []Reply) Rule {
	f.t.Helper()
	if len(replies) == 0 {
		f.t.Fatalf("herdrtest: rule %s %q has no replies", kind, key)
	}
	f.rules++
	r := Rule{f: f, dir: filepath.Join(f.dir, "rules", fmt.Sprintf("%04d", f.rules))}
	if err := os.MkdirAll(filepath.Join(r.dir, "replies"), 0o750); err != nil {
		f.t.Fatalf("herdrtest: %v", err)
	}
	r.write("kind", kind)
	r.write("key", key)
	r.write("total", strconv.Itoa(len(replies)))
	r.write("count", "0")
	for i, rep := range replies {
		d := filepath.Join(r.dir, "replies", strconv.Itoa(i+1))
		if err := os.MkdirAll(d, 0o750); err != nil {
			f.t.Fatalf("herdrtest: %v", err)
		}
		put := func(name, content string) {
			if err := os.WriteFile(filepath.Join(d, name), []byte(content), 0o600); err != nil {
				f.t.Fatalf("herdrtest: %v", err)
			}
		}
		put("code", strconv.Itoa(rep.exit))
		if rep.out != "" {
			put("out", rep.out)
		}
		if rep.err != "" {
			put("err", rep.err)
		}
		if rep.rpc != "" {
			put("rpc", rep.rpc)
		}
		if rep.delay > 0 {
			put("delay", strconv.FormatFloat(rep.delay.Seconds(), 'f', 3, 64))
		}
		if rep.hang {
			put("hang", "1")
		}
	}
	return r
}

// Call is one thing the stub was asked: a CLI invocation, or one JSON-RPC
// request read from a "connect".
type Call struct {
	// Args are the arguments after the program name. For an RPC request they are
	// ["connect"].
	Args []string
	// Stdin is what the stub recorded of standard input: the request line for an
	// RPC call, and for a CLI call only when the rule asked for ReadStdin.
	Stdin string
	// RPC is true for a JSON-RPC request.
	RPC bool
	// Method and Params are the request's, for an RPC call.
	Method string
	Params json.RawMessage
}

// Line is a CLI call's arguments joined by spaces, as rules match them.
func (c Call) Line() string { return strings.Join(c.Args, " ") }

// Processes returns one entry per process the stub ran, oldest first, whether
// it was a CLI call or a "connect" carrying several JSON-RPC requests. Stdin is
// everything recorded of the process's standard input.
func (f *Fake) Processes() []Call {
	f.t.Helper()
	entries, err := os.ReadDir(filepath.Join(f.dir, "calls"))
	if err != nil {
		f.t.Fatalf("herdrtest: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	// The stub numbers its call directories in arrival order, so the order is
	// numeric: sorted as strings, the tenth call would come before the second.
	sort.Slice(names, func(i, j int) bool { return fxCallLess(names[i], names[j]) })
	var out []Call
	for _, n := range names {
		dir := filepath.Join(f.dir, "calls", n)
		argvRaw, _ := os.ReadFile(filepath.Join(dir, "argv"))
		stdin, _ := os.ReadFile(filepath.Join(dir, "stdin"))
		var args []string
		if len(argvRaw) > 0 {
			args = strings.Split(strings.TrimSuffix(string(argvRaw), "\x00"), "\x00")
		}
		out = append(out, Call{Args: args, Stdin: string(stdin)})
	}
	return out
}

// fxCallLess orders call directories numerically. A name that is not a number
// (the stub only ever writes numbers) sorts after the numbers, by text, so the
// order is still total.
func fxCallLess(a, b string) bool {
	na, errA := strconv.Atoi(a)
	nb, errB := strconv.Atoi(b)
	switch {
	case errA == nil && errB == nil:
		return na < nb
	case errA == nil:
		return true
	case errB == nil:
		return false
	}
	return a < b
}

// Calls returns every call so far, oldest first: each CLI process as one call,
// and each JSON-RPC request inside a "connect" process as one RPC call.
func (f *Fake) Calls() []Call {
	f.t.Helper()
	var out []Call
	for _, p := range f.Processes() {
		if len(p.Args) != 1 || p.Args[0] != "connect" {
			out = append(out, p)
			continue
		}
		for _, line := range strings.Split(p.Stdin, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var req struct {
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
			}
			_ = json.Unmarshal([]byte(line), &req)
			out = append(out, Call{Args: p.Args, Stdin: line, RPC: true, Method: req.Method, Params: req.Params})
		}
	}
	return out
}

// CLI returns the CLI calls whose space-joined arguments start with prefix, in
// order. An empty prefix returns them all.
func (f *Fake) CLI(prefix string) []Call {
	f.t.Helper()
	var out []Call
	for _, c := range f.Calls() {
		if !c.RPC && strings.HasPrefix(c.Line(), prefix) {
			out = append(out, c)
		}
	}
	return out
}

// RPC returns the JSON-RPC requests for a method, in order. An empty method
// returns them all.
func (f *Fake) RPC(method string) []Call {
	f.t.Helper()
	var out []Call
	for _, c := range f.Calls() {
		if c.RPC && (method == "" || c.Method == method) {
			out = append(out, c)
		}
	}
	return out
}

// Param decodes one key of an RPC call's params into out.
func (c Call) Param(key string, out any) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(c.Params, &m); err != nil {
		return err
	}
	raw, ok := m[key]
	if !ok {
		return fmt.Errorf("param %q not sent in %s", key, c.Params)
	}
	return json.Unmarshal(raw, out)
}

// script is the stub. It finds its scenario directory from the path it was run
// by (<root>/bin/<name> beside <root>/scenario), so every Fake writes the same
// bytes. That is deliberate: macOS scans a newly written executable the first
// time it runs (about a quarter of a second) and remembers the content, so
// identical scripts pay that once per test process instead of once per Fake.
//
// It uses shell builtins wherever it can: every external command costs a
// process start, and a test runs the stub many times.
const script = `#!/bin/sh
case $0 in */*) D=${0%/*}/../scenario ;; *) D=../scenario ;; esac

# rd FILE VAR: read the first line of FILE into VAR, empty when it is missing.
rd() { eval "$2="; IFS= read -r "$2" < "$1" 2>/dev/null || :; }

# One directory per process, numbered in arrival order. mkdir is the lock.
seq=0
while :; do
  seq=$((seq + 1))
  call="$D/calls/$seq"
  [ -e "$call" ] && continue
  mkdir "$call" 2>/dev/null && break
done
: > "$call/argv"
for a in "$@"; do printf '%s\0' "$a" >> "$call/argv"; done

# find_rule KIND KEY RAW: the newest rule of that kind whose key matches; its
# directory in $rule.
find_rule() {
  fr_kind=$1 fr_key=$2 fr_raw=$3
  newest_first=
  for r in "$D"/rules/*; do [ -d "$r" ] && newest_first="$r $newest_first"; done
  for rd_dir in $newest_first; do
    rd "$rd_dir/kind" k
    [ "$k" = "$fr_kind" ] || continue
    [ -f "$rd_dir/held" ] && continue
    rd "$rd_dir/key" key
    if [ "$fr_kind" = rpc ]; then
      [ "$fr_key" = "$key" ] || continue
    else
      case "$fr_key" in "$key"*) ;; *) continue ;; esac
    fi
    if [ -f "$rd_dir/contains" ]; then
      rd "$rd_dir/contains" c
      case "$fr_raw" in *"$c"*) ;; *) continue ;; esac
    fi
    rule=$rd_dir
    return 0
  done
  return 1
}

# pick_reply RULEDIR: the directory of the reply this call gets, in $rep.
pick_reply() {
  rd "$1/count" c
  n=$((c + 1))
  printf '%s' "$n" > "$1/count"
  rd "$1/total" total
  [ "$n" -gt "$total" ] && n=$total
  rep="$1/replies/$n"
}

pause() {
  if [ -f "$rep/delay" ]; then rd "$rep/delay" s; sleep "$s"; fi
  # exec, so the kill that ends a hung call ends the sleep too.
  [ -f "$rep/hang" ] && exec sleep 3600
  return 0
}

if [ "$1" = connect ]; then
  while IFS= read -r line; do
    printf '%s\n' "$line" >> "$call/stdin"
    rest=${line#'{"jsonrpc":"2.0","id":'}
    id=${rest%%,*}
    rest=${rest#*,\"method\":\"}
    method=${rest%%\"*}
    if find_rule rpc "$method" "$line"; then
      pick_reply "$rule"
      pause
      rd "$rep/rpc" payload
      printf '{"jsonrpc":"2.0","id":%s,%s\n' "$id" "$payload"
    else
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"fake: no rule for %s","data":{"kind":"unknown_method"}}}\n' "$id" "$method"
    fi
  done
  exit 0
fi

line="$*"
if find_rule cli "$line" "$line"; then
  [ -f "$rule/stdin" ] && cat > "$call/stdin"
  pick_reply "$rule"
  pause
  [ -f "$rep/out" ] && cat "$rep/out"
  [ -f "$rep/err" ] && cat "$rep/err" >&2
  rd "$rep/code" code
  exit "$code"
fi
echo "fake: no rule for: $line" >&2
exit 1
`
