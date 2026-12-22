package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
)

func TestDocGetReadsValueAndVersion(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"spaces":{}},"version":9}`))
	doc, err := h.DocGet(context.Background(), "bermuda-spaces")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Name != "bermuda-spaces" || doc.Version != 9 || string(doc.Value) != `{"spaces":{}}` {
		t.Errorf("doc = %+v", doc)
	}
	var name string
	if err := fake.RPC("doc.get")[0].Param("name", &name); err != nil || name != "bermuda-spaces" {
		t.Errorf("name param = %q, %v", name, err)
	}
}

func TestDocGetOfAnEmptyDocumentIsNullAtVersionZero(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":null,"version":0}`))
	doc, err := h.DocGet(context.Background(), "new")
	if err != nil || doc.Version != 0 || string(doc.Value) != "null" {
		t.Fatalf("doc = %+v, err = %v", doc, err)
	}
}

func TestDocSetSendsNameValueAndExpectedVersion(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":4}`))
	v, err := h.DocSet(context.Background(), "bermuda-spaces", map[string]any{"spaces": map[string]any{}}, 3)
	if err != nil || v != 4 {
		t.Fatalf("DocSet = %d, %v", v, err)
	}
	call := fake.RPC("doc.set")[0]
	var name string
	var version int64
	var value map[string]any
	if call.Param("name", &name) != nil || call.Param("version", &version) != nil || call.Param("value", &value) != nil {
		t.Fatalf("params = %s", call.Params)
	}
	if name != "bermuda-spaces" || version != 3 || value["spaces"] == nil {
		t.Errorf("params = %s", call.Params)
	}
}

// A document read-modify-write that loses a race re-reads and tries again, and
// the second write carries the version the second read returned.
func TestDocUpdateRetriesOnVersionConflict(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"n":1},"version":1}`), herdrtest.Result(`{"value":{"n":10},"version":2}`))
	fake.OnRPC("doc.set", herdrtest.RPCError("conflict", "document is at version 2, not 1"), herdrtest.Result(`{"version":3}`))

	var seen []string
	v, err := h.DocUpdate(context.Background(), "d", func(cur json.RawMessage) (any, error) {
		seen = append(seen, string(cur))
		var m map[string]int
		_ = json.Unmarshal(cur, &m)
		m["n"]++
		return m, nil
	})
	if err != nil || v != 3 {
		t.Fatalf("DocUpdate = %d, %v", v, err)
	}
	if len(seen) != 2 || seen[0] != `{"n":1}` || seen[1] != `{"n":10}` {
		t.Errorf("mutate saw %v, want the document as re-read after the conflict", seen)
	}
	sets := fake.RPC("doc.set")
	if len(sets) != 2 {
		t.Fatalf("doc.set sent %d times, want 2", len(sets))
	}
	var v1, v2 int64
	var val2 map[string]int
	sets[0].Param("version", &v1)
	sets[1].Param("version", &v2)
	sets[1].Param("value", &val2)
	if v1 != 1 || v2 != 2 || val2["n"] != 11 {
		t.Errorf("first write at version %d, second at version %d writing %v; want 1, 2 and n=11", v1, v2, val2)
	}
}

func TestDocUpdateGivesUpAfterTheAttemptCap(t *testing.T) {
	h, fake := fastHC(t)
	h.DocAttempts = 3
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":null,"version":5}`))
	fake.OnRPC("doc.set", herdrtest.RPCError("conflict", "always"))
	runs := 0
	_, err := h.DocUpdate(context.Background(), "d", func(json.RawMessage) (any, error) { runs++; return 1, nil })
	if err == nil || !strings.Contains(err.Error(), "still conflicting after 3 attempts") {
		t.Fatalf("err = %v", err)
	}
	if !IsKind(err, "conflict") {
		t.Error("the conflict underneath is not reachable")
	}
	if runs != 3 || len(fake.RPC("doc.set")) != 3 {
		t.Errorf("mutate ran %d times, doc.set sent %d times, want 3 and 3", runs, len(fake.RPC("doc.set")))
	}
}

func TestDocUpdateDoesNotRetryOtherErrors(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":null,"version":0}`))
	fake.OnRPC("doc.set", herdrtest.RPCError("unavailable", "core is restarting"))
	_, err := h.DocUpdate(context.Background(), "d", func(json.RawMessage) (any, error) { return 1, nil })
	if !IsKind(err, "unavailable") || len(fake.RPC("doc.set")) != 1 {
		t.Fatalf("err = %v, doc.set sent %d times, want one try", err, len(fake.RPC("doc.set")))
	}
}

func TestDocUpdateWritesNothingWhenUnchanged(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"a":1},"version":7}`))
	v, err := h.DocUpdate(context.Background(), "d", func(json.RawMessage) (any, error) { return nil, ErrDocUnchanged })
	if err != nil || v != 7 {
		t.Fatalf("DocUpdate = %d, %v, want the current version and no error", v, err)
	}
	if len(fake.RPC("doc.set")) != 0 {
		t.Error("an unchanged document was written")
	}
}

func TestDocUpdatePropagatesTheMutatorsError(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":null,"version":0}`))
	boom := errors.New("no such space")
	_, err := h.DocUpdate(context.Background(), "d", func(json.RawMessage) (any, error) { return nil, boom })
	if !errors.Is(err, boom) || len(fake.RPC("doc.set")) != 0 {
		t.Fatalf("err = %v", err)
	}
}

func TestDocUpdateGetFailureStopsBeforeAnyWrite(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "down"))
	_, err := h.DocUpdate(context.Background(), "d", func(json.RawMessage) (any, error) { return 1, nil })
	if !IsKind(err, "unavailable") || len(fake.RPC("doc.set")) != 0 {
		t.Fatalf("err = %v", err)
	}
}

const appDocJSON = `{"value":{"spaces":[
 {"id":"spa1","name":"","folder":"/Users/x/Projects/bermuda","tabs":[
   {"id":"tb1","name":"","root":{"id":"r1","type":"row","children":[
      {"id":"b1","type":"block","content":{"terminal":"t1"}},
      {"id":"c1","type":"column","children":[{"id":"b2","type":"block","content":{"terminal":"t2"}}]}]}}]},
 {"id":"spa2","name":"Docs","folder":"/Users/x/docs","tabs":[
   {"id":"tb2","name":"edit","root":{"id":"r2","type":"row","children":[{"id":"b3","type":"block","content":{"terminal":"t3"}}]}}]}
 ]},"version":12}`

func TestReadAppDocAndLocate(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
	doc, err := h.ReadAppDoc(context.Background())
	if err != nil || len(doc.Spaces) != 2 {
		t.Fatalf("ReadAppDoc = %+v, %v", doc, err)
	}
	if got := doc.Spaces[0].DisplayName(); got != "bermuda" {
		t.Errorf("a space with no name shows %q, want the folder's basename", got)
	}
	if got := doc.Spaces[1].DisplayName(); got != "Docs" {
		t.Errorf("a named space shows %q", got)
	}
	// A terminal nested two blocks deep is still found.
	sp, tab, ok := doc.Locate("t2")
	if !ok || sp.ID != "spa1" || tab.ID != "tb1" {
		t.Errorf("Locate(t2) = %s / %s, %v", sp.ID, tab.ID, ok)
	}
	if sp, tab, ok := doc.Locate("t3"); !ok || sp.ID != "spa2" || tab.Name != "edit" {
		t.Errorf("Locate(t3) = %s / %s, %v", sp.ID, tab.Name, ok)
	}
	if _, _, ok := doc.Locate("t99"); ok {
		t.Error("Locate found a terminal that is in no tab")
	}
	if got := doc.Spaces[0].Tabs[0].Root.Terminals(); len(got) != 2 {
		t.Errorf("Terminals() = %v", got)
	}
	var name string
	if fake.RPC("doc.get")[0].Param("name", &name); name != "herdr-app" {
		t.Errorf("read document %q, want herdr-app", name)
	}
}

func TestReadAppDocOfAnEmptyDocument(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":null,"version":0}`))
	doc, err := h.ReadAppDoc(context.Background())
	if err != nil || len(doc.Spaces) != 0 {
		t.Fatalf("doc = %+v, err = %v", doc, err)
	}
}

func TestReadAppDocRejectsAShapeItCannotRead(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"spaces":"nope"},"version":1}`))
	if _, err := h.ReadAppDoc(context.Background()); err == nil || !strings.Contains(err.Error(), "herdr-app") {
		t.Fatalf("err = %v", err)
	}
}
