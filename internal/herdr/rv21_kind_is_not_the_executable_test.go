package herdr

import (
	"context"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

// S3.1: "agent argv is exactly what `agent start` would run". A kind is herdr's name
// for an agent, and for some agents the program is called something else: herdr 0.9.5
// starts "cursor-agent" for the kind "cursor" and "kiro-cli" for "kiro"
// (src/detect/mod.rs, interactive_agent_executable). "cursor" is the editor.
func TestRV21LaunchRunsTheKindsProgram(t *testing.T) {
	for kind, program := range map[string]string{"claude": "claude", "cursor": "cursor-agent", "kiro": "kiro-cli"} {
		t.Run(kind, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.list", herdrtest.Result(runList()))
			fake.OnCLI("run", herdrtest.Out(runStarted))
			spec := runSpec()
			spec.Kind, spec.AgentArgs = kind, []string{"--flag"}
			if _, err := h.Launch(context.Background(), spec); err != nil {
				t.Fatal(err)
			}
			if line := fake.CLI("run")[0].Line(); !strings.HasSuffix(line, " "+program+" --flag") {
				t.Errorf("a job of kind %s runs %q, want the program %s", kind, line[strings.Index(line, " -- "):], program)
			}
		})
	}
}
