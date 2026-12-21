package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"
)

// The core documents bermuda reads and writes.
const (
	// AppDocName is herdr-app's own layout document: spaces, their tabs, and the
	// terminals in each tab. The core serves it with or without a window.
	AppDocName = "herdr-app"
	// SpacesDocName is bermuda's record of its virtual spaces (S4.1).
	SpacesDocName = "bermuda-spaces"
)

// Doc is a core document: a JSON value and the version it is at. A document
// that has never been written reads as value null at version 0.
type Doc struct {
	Name    string
	Version int64
	Value   json.RawMessage
}

// DocGet reads a core document.
func (h *HC) DocGet(ctx context.Context, name string) (Doc, error) {
	var out struct {
		Value   json.RawMessage `json:"value"`
		Version int64           `json:"version"`
	}
	if err := h.RPC(ctx, "doc.get", map[string]any{"name": name}, &out); err != nil {
		return Doc{}, err
	}
	return Doc{Name: name, Version: out.Version, Value: out.Value}, nil
}

// DocSet writes a core document, but only if it is still at version: a writer
// that read an older version gets a "conflict" CallError instead of silently
// overwriting what someone else wrote. It returns the new version. Writing null
// empties the document.
func (h *HC) DocSet(ctx context.Context, name string, value any, version int64) (int64, error) {
	var out struct {
		Version int64 `json:"version"`
	}
	err := h.RPC(ctx, "doc.set", map[string]any{"name": name, "value": value, "version": version}, &out)
	if err != nil {
		return 0, err
	}
	return out.Version, nil
}

// ErrDocUnchanged is what a DocUpdate mutator returns when it has nothing to
// write: the document is left alone and no version is spent.
var ErrDocUnchanged = errors.New("document unchanged")

// docRetryDelay is the pause between conflicting attempts. Short: a conflict
// means another writer just finished, so the next read will see its result.
const docRetryDelay = 20 * time.Millisecond

// DocUpdate is a read-modify-write of a core document, retried when another
// writer got in between (the "conflict" kind). mutate receives the current
// value (null when the document is empty) and returns the new one. It returns
// the version written, or the current version when mutate returned
// ErrDocUnchanged.
//
// mutate may run several times and must be a pure function of its argument.
func (h *HC) DocUpdate(ctx context.Context, name string, mutate func(current json.RawMessage) (any, error)) (int64, error) {
	attempts := h.docAttempts()
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		doc, err := h.DocGet(ctx, name)
		if err != nil {
			return 0, err
		}
		next, err := mutate(doc.Value)
		if errors.Is(err, ErrDocUnchanged) {
			return doc.Version, nil
		}
		if err != nil {
			return 0, err
		}
		version, err := h.DocSet(ctx, name, next, doc.Version)
		if err == nil {
			return version, nil
		}
		if !IsKind(err, "conflict") {
			return 0, err
		}
		lastErr = err
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(docRetryDelay):
		}
	}
	return 0, fmt.Errorf("document %q still conflicting after %d attempts: %w", name, attempts, lastErr)
}

// AppDoc is the part of herdr-app's layout document bermuda reads.
type AppDoc struct {
	Spaces []DocSpace `json:"spaces"`
}

// DocSpace is one space in the layout.
type DocSpace struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Folder string   `json:"folder"`
	Tabs   []DocTab `json:"tabs"`
}

// DisplayName is what herdr-app shows for the space: its name, or the folder's
// basename when it has none.
func (s DocSpace) DisplayName() string {
	if s.Name != "" {
		return s.Name
	}
	if s.Folder != "" {
		return filepath.Base(s.Folder)
	}
	return ""
}

// DocTab is one tab: a tree of blocks whose leaves hold terminals.
type DocTab struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Root DocBlock `json:"root"`
}

// DocBlock is a node of a tab's layout tree. A leaf has Content.Terminal.
type DocBlock struct {
	ID       string     `json:"id"`
	Type     string     `json:"type"`
	Children []DocBlock `json:"children"`
	Content  *struct {
		Terminal string `json:"terminal"`
	} `json:"content"`
}

// Holds reports whether the terminal sits anywhere in the tree.
func (b DocBlock) Holds(terminal string) bool {
	if b.Content != nil && b.Content.Terminal == terminal {
		return true
	}
	for _, c := range b.Children {
		if c.Holds(terminal) {
			return true
		}
	}
	return false
}

// Terminals lists every terminal in the tree.
func (b DocBlock) Terminals() []string {
	var out []string
	if b.Content != nil && b.Content.Terminal != "" {
		out = append(out, b.Content.Terminal)
	}
	for _, c := range b.Children {
		out = append(out, c.Terminals()...)
	}
	return out
}

// Locate finds the space and tab holding a terminal address.
func (d AppDoc) Locate(terminal string) (DocSpace, DocTab, bool) {
	for _, s := range d.Spaces {
		for _, t := range s.Tabs {
			if t.Root.Holds(terminal) {
				return s, t, true
			}
		}
	}
	return DocSpace{}, DocTab{}, false
}

// ReadAppDoc reads herdr-app's layout document from the core.
func (h *HC) ReadAppDoc(ctx context.Context) (AppDoc, error) {
	doc, err := h.DocGet(ctx, AppDocName)
	if err != nil {
		return AppDoc{}, err
	}
	var out AppDoc
	if len(doc.Value) == 0 || string(doc.Value) == "null" {
		return out, nil
	}
	if err := json.Unmarshal(doc.Value, &out); err != nil {
		return AppDoc{}, fmt.Errorf("decode %s document: %w", AppDocName, err)
	}
	return out, nil
}
