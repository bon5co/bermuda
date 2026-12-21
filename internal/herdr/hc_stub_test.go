package herdr

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

func herdrcliCode(err error, code string) bool { return herdrcli.Code(err, code) }

// Backend methods the follow-on slices own are stubs until their slice lands.
// Each slice deletes its own rows here when it implements the method.
func TestSliceOwnedMethodsAreStubs(t *testing.T) {
	ctx := context.Background()
	h := &HC{Bin: "/nonexistent/hc"}
	calls := map[string]func() error{
		// s1 (hc_threads.go)
		"AgentList":      func() error { _, err := h.AgentList(ctx); return err },
		"AgentNotify":    func() error { return h.AgentNotify(ctx, "hc:t1", "x") },
		"AgentRename":    func() error { return h.AgentRename(ctx, "hc:t1", "ada") },
		"AgentClearName": func() error { return h.AgentClearName(ctx, "hc:t1") },
		"PaneList":       func() error { _, err := h.PaneList(ctx, ""); return err },
		"WorkspaceGet":   func() error { _, err := h.WorkspaceGet(ctx, "hc:spa1"); return err },
		"WorkspaceList":  func() error { _, err := h.WorkspaceList(ctx); return err },
		// s2 (hc_run.go)
		"Launch":             func() error { _, err := h.Launch(ctx, LaunchSpec{}); return err },
		"AgentGet":           func() error { _, err := h.AgentGet(ctx, "x"); return err },
		"AgentPrompt":        func() error { _, err := h.AgentPrompt(ctx, "x", "y", time.Second); return err },
		"AgentWait":          func() error { return h.AgentWait(ctx, "x", time.Second) },
		"AgentRead":          func() error { _, err := h.AgentRead(ctx, "x"); return err },
		"ReportPaneMetadata": func() error { return h.ReportPaneMetadata(ctx, "hc:t1", "bermuda", PaneMetadata{}) },
		"TabClose":           func() error { return h.TabClose(ctx, "hc:t1") },
		// s3 (hc_spaces.go)
		"WorkspaceCreate": func() error { _, _, err := h.WorkspaceCreate(ctx, "x", "/", nil); return err },
		"WorkspaceRename": func() error { return h.WorkspaceRename(ctx, "hc:vs-x", "y") },
		"WorkspaceClose":  func() error { return h.WorkspaceClose(ctx, "hc:vs-x") },
		"TabCreate":       func() error { _, err := h.TabCreate(ctx, "hc:vs-x", "l", "/", nil); return err },
		"TabRename":       func() error { return h.TabRename(ctx, "hc:tb1", "x") },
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
// half; the two halves never see each other's.
func TestSharedMethodsDispatchOnTheIDKind(t *testing.T) {
	ctx := context.Background()
	h := &HC{}
	_, err := h.PaneList(ctx, VirtualSpaceID("flow"))
	if err == nil || !strings.Contains(err.Error(), "virtual space") {
		t.Errorf("PaneList(virtual) = %v, want the spaces half", err)
	}
	for _, id := range []string{"", "hc:spa1", "w1R"} {
		_, err = h.PaneList(ctx, id)
		if err == nil || strings.Contains(err.Error(), "virtual") {
			t.Errorf("PaneList(%q) = %v, want the threads half", id, err)
		}
	}
	_, err = h.WorkspaceGet(ctx, VirtualSpaceID("flow"))
	if err == nil || !strings.Contains(err.Error(), "virtual space") {
		t.Errorf("WorkspaceGet(virtual) = %v, want the spaces half", err)
	}
	_, err = h.WorkspaceGet(ctx, "hc:spa1")
	if err == nil || strings.Contains(err.Error(), "virtual") {
		t.Errorf("WorkspaceGet(real) = %v, want the threads half", err)
	}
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
