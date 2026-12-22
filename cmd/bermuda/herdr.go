package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/bon5co/bermuda/v3/internal/herdr"
)

// hrdBackend is the herdr backend this process talks to: herdr.Select's answer,
// reused for a few seconds, or a backend whose every call fails with the reason
// when nothing answered. It is never nil.
//
// Every non-board caller gets its backend here rather than from
// herdrcli.New(), which is how a process inside herdr-core ends up on hc and
// one inside the herdr TUI on the TUI client with no flag from anybody. The
// board is the exception: it decorates a TUI window and keeps the concrete
// client.
func hrdBackend() herdr.Backend { return herdr.Shared() }

// herdrCmd is "bermuda herdr": what bermuda knows about the herdr it is talking
// to.
func herdrCmd(argv []string) error {
	if len(argv) == 0 {
		return errors.New("usage: bermuda herdr backend [--json]")
	}
	switch argv[0] {
	case "backend":
		return hrdBackendCmd(argv[1:])
	default:
		return fmt.Errorf("unknown herdr subcommand %q (usage: bermuda herdr backend [--json])", argv[0])
	}
}

// hrdBackendCmd prints which backend was selected and why (S1.3): one line
// "<tui|hc> (<reason>)", or with --json {"backend":..,"reason":..}. When nothing
// answers it prints the error to stderr and exits 1.
func hrdBackendCmd(argv []string) error {
	code, err := hrdBackendReport(argv, os.Stdout, os.Stderr)
	if err != nil {
		return err
	}
	if code != 0 {
		os.Exit(code)
	}
	return nil
}

// hrdBackendReport is hrdBackendCmd with its streams and exit status passed
// through, so it can be tested without ending the process. A flag error comes
// back as err; nothing answering is reported on stderr with code 1.
func hrdBackendReport(argv []string, stdout, stderr io.Writer) (code int, err error) {
	fs := flag.NewFlagSet("herdr backend", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, `print {"backend":..,"reason":..}`)
	if err := fs.Parse(argv); err != nil {
		return 2, err
	}
	sel, err := herdr.Select()
	if err != nil {
		// Reported here, not returned: main prefixes returned errors with
		// "bermuda:", and S1.3 says the error itself is what goes to stderr.
		fmt.Fprintln(stderr, err)
		return 1, nil
	}
	if *asJSON {
		return 0, json.NewEncoder(stdout).Encode(struct {
			Backend string `json:"backend"`
			Reason  string `json:"reason"`
		}{sel.Name, sel.Reason})
	}
	fmt.Fprintln(stdout, sel)
	return 0, nil
}
