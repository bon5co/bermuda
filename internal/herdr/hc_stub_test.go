package herdr

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

func herdrcliCode(err error, code string) bool { return herdrcli.Code(err, code) }

// Backend methods the follow-on slices own are stubs until their slice lands.
// Each slice deletes its own rows here when it implements the method.
func TestSliceOwnedMethodsAreStubs(t *testing.T) {
	calls := map[string]func() error{
		// s1 (hc_threads.go) landed: its rows are gone.
		// s2 (hc_run.go)
		// s3 (hc_spaces.go) landed: its rows are gone.
	}
	for name, call := range calls {
		err := call()
		if !errors.Is(err, ErrNotImplemented) {
			t.Errorf("%s = %v, want ErrNotImplemented", name, err)
			continue
		}
		if !strings.Contains(err.Error(), "not implemented in hc backend yet") || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: message %q is not a clear stub error naming the method", name, err)
		}
	}
}

// Ids of a virtual space go to the spaces half, every other id to the threads
// half; the two halves never see each other's. Observed through the fake hc:
// which core calls each id caused.
func TestSharedMethodsDispatchOnTheIDKind(t *testing.T) {
	ctx := context.Background()
	docNames := func(f *herdrtest.Fake) []string {
		var names []string
		for _, c := range f.RPC("doc.get") {
			var n string
			if err := c.Param("name", &n); err == nil {
				names = append(names, n)
			}
		}
		return names
	}
	spaceFilters := func(f *herdrtest.Fake) []string {
		var out []string
		for _, c := range f.RPC("terminal.list") {
			var labels map[string]string
			if err := c.Param("labels", &labels); err == nil {
				out = append(out, labels[LabelSpace])
			} else {
				out = append(out, "")
			}
		}
		return out
	}
	setup := func(t *testing.T) (*HC, *herdrtest.Fake) {
		h, f := fastHC(t)
		f.OnRPC("terminal.list", herdrtest.Result(`{"hidden_finished":0,"machines":[],"terminals":[]}`))
		f.OnRPC("doc.get", herdrtest.Result(`{"value":null,"version":0}`))
		return h, f
	}

	t.Run("PaneList of a virtual space asks for its label", func(t *testing.T) {
		h, f := setup(t)
		if _, err := h.PaneList(ctx, VirtualSpaceID("flow")); err != nil {
			t.Fatal(err)
		}
		if got := spaceFilters(f); len(got) != 1 || got[0] != VirtualSpaceID("flow") {
			t.Errorf("terminal.list label filters = %q, want the virtual id", got)
		}
		if got := docNames(f); len(got) != 0 {
			t.Errorf("the spaces half read documents %q; it needs only the label listing", got)
		}
	})
	for _, id := range []string{"", "hc:spa1", "w1R"} {
		t.Run("PaneList of "+id+" goes to the threads half", func(t *testing.T) {
			h, f := setup(t)
			if _, err := h.PaneList(ctx, id); err != nil {
				t.Fatal(err)
			}
			if got := spaceFilters(f); len(got) != 1 || got[0] != "" {
				t.Errorf("terminal.list label filters = %q, want one unfiltered listing", got)
			}
		})
	}
	t.Run("WorkspaceGet of a virtual space reads bermuda-spaces", func(t *testing.T) {
		h, f := setup(t)
		_, err := h.WorkspaceGet(ctx, VirtualSpaceID("flow"))
		if !herdrcliCode(err, CodeWorkspaceGone) {
			t.Errorf("err = %v, want the workspace_not_found class", err)
		}
		if got := docNames(f); len(got) != 1 || got[0] != SpacesDocName {
			t.Errorf("documents read = %q, want [%s]", got, SpacesDocName)
		}
	})
	t.Run("WorkspaceGet of a real space reads herdr-app", func(t *testing.T) {
		h, f := setup(t)
		_, err := h.WorkspaceGet(ctx, "hc:spa1")
		if !herdrcliCode(err, CodeWorkspaceGone) {
			t.Errorf("err = %v, want the workspace_not_found class", err)
		}
		if got := docNames(f); len(got) != 1 || got[0] != AppDocName {
			t.Errorf("documents read = %q, want [%s]", got, AppDocName)
		}
	})
}

func TestMergeWorkspaces(t *testing.T) {
	ctx := context.Background()
	real := func(context.Context) ([]herdrcli.Workspace, error) {
		return []herdrcli.Workspace{{WorkspaceID: "hc:spa1", Label: "bermuda"}}, nil
	}
	virtual := func(context.Context) ([]herdrcli.Workspace, error) {
		return []herdrcli.Workspace{{WorkspaceID: "hc:vs-flow", Label: "flow"}}, nil
	}
	got, err := mergeWorkspaces(ctx, real, virtual)
	if err != nil || len(got) != 2 || got[0].WorkspaceID != "hc:spa1" || got[1].WorkspaceID != "hc:vs-flow" {
		t.Fatalf("merged = %+v, %v", got, err)
	}

	// A virtual half that is not built yet means "no virtual spaces", so the real
	// ones are still listed while the slices land one by one.
	notBuilt := func(context.Context) ([]herdrcli.Workspace, error) { return nil, notImplemented("x") }
	got, err = mergeWorkspaces(ctx, real, notBuilt)
	if err != nil || len(got) != 1 {
		t.Fatalf("with the virtual half unbuilt: %+v, %v", got, err)
	}

	// But a real failure of either half fails the list: half a list is how the
	// daemon would close threads that are alive.
	boom := errors.New("core unreachable")
	failing := func(context.Context) ([]herdrcli.Workspace, error) { return nil, boom }
	if _, err := mergeWorkspaces(ctx, real, failing); !errors.Is(err, boom) {
		t.Errorf("virtual failure: err = %v", err)
	}
	if _, err := mergeWorkspaces(ctx, failing, virtual); !errors.Is(err, boom) {
		t.Errorf("real failure: err = %v", err)
	}
	// An unbuilt REAL half is not skipped.
	if _, err := mergeWorkspaces(ctx, notBuilt, virtual); !errors.Is(err, ErrNotImplemented) {
		t.Errorf("unbuilt real half: err = %v, want it reported", err)
	}
}

// The stub files are where the slices expect them: each owner's methods are
// declared in that owner's file and nowhere else.
func TestStubsLiveInTheirOwnersFiles(t *testing.T) {
	want := map[string][]string{
		"hc_threads.go": {"AgentList", "AgentNotify", "AgentRename", "AgentClearName", "thrPaneList", "thrWorkspaceGet", "thrWorkspaceList"},
		"hc_run.go":     {"Launch", "AgentGet", "AgentPrompt", "AgentWait", "AgentRead", "ReportPaneMetadata", "TabClose"},
		"hc_spaces.go":  {"WorkspaceCreate", "WorkspaceRename", "WorkspaceClose", "TabCreate", "TabRename", "spcPaneList", "spcWorkspaceGet", "spcWorkspaceList"},
	}
	fset := token.NewFileSet()
	owner := map[string]string{}
	for file, methods := range want {
		f, err := parser.ParseFile(fset, file, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if f.Doc == nil && len(f.Comments) == 0 {
			t.Errorf("%s has no owner comment", file)
		}
		declared := map[string]bool{}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv != nil {
				declared[fn.Name.Name] = true
			}
		}
		for _, m := range methods {
			if !declared[m] {
				t.Errorf("%s does not declare %s", file, m)
			}
			if prev, dup := owner[m]; dup {
				t.Errorf("%s declared in both %s and %s", m, prev, file)
			}
			owner[m] = file
		}
	}
}
