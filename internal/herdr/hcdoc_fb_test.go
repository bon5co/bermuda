package herdr

import (
	"context"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

// The name of a space nobody named (R14): the one herdr-app shows, read off the
// "where" label of a terminal in it.

// fbDoc is a layout with an unnamed space (two tabs, the second named) in a folder
// whose basename is not what herdr-app shows, and a named one.
const fbDoc = `{"value":{"spaces":[
 {"id":"spa1","name":"","folder":"/Users/x","tabs":[
   {"id":"tb1","name":"","root":{"id":"r1","type":"row","children":[
      {"id":"b1","type":"block","content":{"terminal":"t1"}},{"id":"b2","type":"block","content":{"terminal":"t2"}}]}},
   {"id":"tb2","name":"fix / login","root":{"id":"r2","type":"row","children":[{"id":"b3","type":"block","content":{"terminal":"t3"}}]}},
   {"id":"tb3","name":"","root":{"id":"r3","type":"row","children":[{"id":"b4","type":"block","content":{"terminal":"t4"}}]}}]},
 {"id":"spa2","name":"Docs","folder":"/Users/x/docs","tabs":[
   {"id":"tb4","name":"edit","root":{"id":"r4","type":"row","children":[{"id":"b5","type":"block","content":{"terminal":"t5"}}]}}]}
 ]},"version":12}`

func fbWhere(where string) map[string]string { return map[string]string{"where": where} }

func TestFBUnnamedSpaceIsShownUnderHerdrAppsOwnName(t *testing.T) {
	for _, tc := range []struct {
		name  string
		terms []thrTerm
		want  string
	}{
		{"an unnamed tab is its position", []thrTerm{{addr: "t1", labels: fbWhere("bermuda / 1")}}, "bermuda"},
		{"the position counts from the first tab", []thrTerm{{addr: "t4", labels: fbWhere("bermuda / 3")}}, "bermuda"},
		{"a named tab", []thrTerm{{addr: "t3", labels: fbWhere("bermuda / fix / login")}}, "bermuda"},
		{"a separator in the space's name", []thrTerm{{addr: "t1", labels: fbWhere("api / v2 / 1")}}, "api / v2"},
		{"a separator in both names", []thrTerm{{addr: "t3", labels: fbWhere("api / v2 / fix / login")}}, "api / v2"},
		{"the first terminal has no label", []thrTerm{{addr: "t1"}, {addr: "t2", labels: fbWhere("bermuda / 1")}}, "bermuda"},
		{"the first terminal in the layout wins", []thrTerm{{addr: "t3", labels: fbWhere("later / fix / login")}, {addr: "t1", labels: fbWhere("first / 1")}}, "first"},
		{"a finished terminal says nothing", []thrTerm{{addr: "t1", state: "finished", labels: fbWhere("old / 1")}}, "x"},
		{"a label the layout has moved on from", []thrTerm{{addr: "t1", labels: fbWhere("bermuda / 7")}}, "x"},
		{"no space in the label", []thrTerm{{addr: "t1", labels: fbWhere(" / 1")}}, "x"},
		{"a helper that is in no tab", []thrTerm{{addr: "t9", parent: "t1", labels: fbWhere("bermuda / 1")}}, "x"},
		{"no terminal at all", nil, "x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("doc.get", herdrtest.Result(fbDoc))
			fake.OnRPC("terminal.list", thrList(append(tc.terms, thrTerm{addr: "t5", labels: fbWhere("Wrong / edit")})...))
			doc, err := h.ReadAppDoc(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if got := doc.Spaces[0].DisplayName(); got != tc.want {
				t.Errorf("the unnamed space shows %q, want %q", got, tc.want)
			}
			if got := doc.Spaces[1].DisplayName(); got != "Docs" {
				t.Errorf("the named space shows %q: a name somebody gave is never replaced", got)
			}
			if n := len(fake.RPC("terminal.list")); n != 1 {
				t.Errorf("%d listings, want 1", n)
			}
		})
	}
}

// Every way a space's name leaves this package gives the same one.
func TestFBEveryPathGivesTheShownName(t *testing.T) {
	h, fake := fastHC(t)
	ctx := context.Background()
	fake.OnRPC("doc.get", herdrtest.Result(fbDoc)).Contains("herdr-app")
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":null,"version":0}`)).Contains("bermuda-spaces")
	fake.OnRPC("terminal.list", thrList(thrTerm{addr: "t1", labels: fbWhere("bermuda / 1")}))
	fake.OnRPC("terminal.get", herdrtest.Result(thrTerm{addr: "t1", labels: fbWhere("bermuda / 1")}.json())).Contains(`"t1"`)
	labelled := map[string]string{"bermuda.space": "hc:spa1"}
	fake.OnRPC("terminal.get", herdrtest.Result(thrTerm{addr: "t8", labels: labelled}.json())).Contains(`"t8"`)

	got := map[string]string{}
	if w, err := h.WorkspaceGet(ctx, "hc:spa1"); err == nil {
		got["WorkspaceGet"] = w.Label
	}
	if ws, err := h.WorkspaceList(ctx); err == nil && len(ws) == 2 {
		got["WorkspaceList"] = ws[0].Label
	}
	if live, err := h.ThrLiveSpaces(ctx); err == nil && len(live.Real) == 2 {
		got["ThrLiveSpaces"] = live.Real[0].Label
	}
	if _, name, err := h.ThrCurrentSpace(ctx, "hc:t1"); err == nil {
		got["ThrCurrentSpace, by the layout"] = name
	}
	if _, name, err := h.ThrCurrentSpace(ctx, "hc:t8"); err == nil {
		got["ThrCurrentSpace, by a label"] = name
	}
	if ref, _, err := h.SpaceOfTerminal(ctx, "t1"); err == nil {
		got["SpaceOfTerminal"] = ref.Name
	}
	if tab, _, err := h.SpcTabOf(ctx, "hc:t1"); err == nil {
		got["SpcTabOf"] = tab.SpaceName
	}
	for _, path := range []string{"WorkspaceGet", "WorkspaceList", "ThrLiveSpaces", "ThrCurrentSpace, by the layout",
		"ThrCurrentSpace, by a label", "SpaceOfTerminal", "SpcTabOf"} {
		if got[path] != "bermuda" {
			t.Errorf("%s says %q, want bermuda", path, got[path])
		}
	}
}

// The extra question is asked only when there is a name to find, and an hc that
// will not answer it costs the name and not the layout.
func TestFBNamingASpaceIsCheapAndBestEffort(t *testing.T) {
	t.Run("every space is named", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"spaces":[{"id":"a","name":"A","folder":"/f","tabs":[
			{"id":"tb","name":"","root":{"type":"block","content":{"terminal":"t1"}}}]}]},"version":1}`))
		if _, err := h.ReadAppDoc(context.Background()); err != nil || len(fake.RPC("terminal.list")) != 0 {
			t.Errorf("err %v, %d listings, want none", err, len(fake.RPC("terminal.list")))
		}
	})
	t.Run("an unnamed space holds no terminal", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"spaces":[{"id":"a","name":"","folder":"/f/web","tabs":[]}]},"version":1}`))
		doc, err := h.ReadAppDoc(context.Background())
		if err != nil || len(fake.RPC("terminal.list")) != 0 || doc.Spaces[0].DisplayName() != "web" {
			t.Errorf("err %v, %d listings, name %q", err, len(fake.RPC("terminal.list")), doc.Spaces[0].DisplayName())
		}
	})
	t.Run("the listing fails", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("doc.get", herdrtest.Result(fbDoc))
		fake.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "restarting"))
		doc, err := h.ReadAppDoc(context.Background())
		if err != nil || len(doc.Spaces) != 2 || doc.Spaces[0].DisplayName() != "x" {
			t.Errorf("doc %+v, err %v, want the layout with the folder's basename", doc, err)
		}
	})
}
