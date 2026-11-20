package workspace

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func addTestTab(t *testing.T, w *Workspace, title string) Tab {
	t.Helper()

	tab, err := w.AddTab(title, "host-1")
	if err != nil {
		t.Fatalf("AddTab() error = %v", err)
	}
	return tab
}

func TestWorkspace_AddTabAndValidate(t *testing.T) {
	t.Parallel()

	w := New()
	if err := w.Validate(); err != nil {
		t.Fatalf("New().Validate() error = %v", err)
	}

	tab := addTestTab(t, &w, "Production")
	if len(tab.ID) != 32 || tab.Title != "Production" {
		t.Fatalf("AddTab() = %+v", tab)
	}
	if w.ActiveTabID != tab.ID {
		t.Fatalf("ActiveTabID = %q", w.ActiveTabID)
	}
	if tab.Layout.Kind != "pane" || tab.Layout.Pane == nil || len(tab.Layout.Pane.ID) != 32 {
		t.Fatalf("layout = %+v", tab.Layout)
	}
	if err := w.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	empty := addTestTab(t, &w, "  ")
	if empty.Title != "host-1" {
		t.Fatalf("empty title = %q", empty.Title)
	}
}

func TestWorkspace_MaxTabs(t *testing.T) {
	t.Parallel()

	w := New()
	for i := 0; i < MaxTabs; i++ {
		addTestTab(t, &w, fmt.Sprintf("tab-%d", i))
	}
	if _, err := w.AddTab("extra", ""); !errors.Is(err, ErrTooManyTabs) {
		t.Fatalf("AddTab() error = %v, want %v", err, ErrTooManyTabs)
	}
}

func TestWorkspace_TabOperations(t *testing.T) {
	t.Parallel()

	w := New()
	first := addTestTab(t, &w, "first")
	second := addTestTab(t, &w, "second")
	third := addTestTab(t, &w, "third")

	if err := w.SetActiveTab(first.ID); err != nil {
		t.Fatalf("SetActiveTab() error = %v", err)
	}
	if w.ActiveTabID != first.ID {
		t.Fatalf("ActiveTabID = %q", w.ActiveTabID)
	}
	if err := w.SetActiveTab("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetActiveTab(missing) error = %v", err)
	}

	if err := w.RenameTab(second.ID, "renamed"); err != nil {
		t.Fatalf("RenameTab() error = %v", err)
	}
	if w.Tabs[1].Title != "renamed" {
		t.Fatalf("title = %q", w.Tabs[1].Title)
	}
	if err := w.RenameTab(second.ID, "  "); !errors.Is(err, ErrInvalidWorkspace) {
		t.Fatalf("RenameTab(empty) error = %v", err)
	}
	if err := w.RenameTab("missing", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RenameTab(missing) error = %v", err)
	}

	if err := w.RemoveTab(first.ID); err != nil {
		t.Fatalf("RemoveTab() error = %v", err)
	}
	if w.ActiveTabID != second.ID {
		t.Fatalf("ActiveTabID = %q after removing the active tab", w.ActiveTabID)
	}
	if err := w.RemoveTab("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RemoveTab(missing) error = %v", err)
	}

	if err := w.RemoveTab(third.ID); err != nil {
		t.Fatalf("RemoveTab() error = %v", err)
	}
	if len(w.Tabs) != 1 || w.Tabs[0].ID != second.ID {
		t.Fatalf("tabs = %+v", w.Tabs)
	}
	if err := w.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestWorkspace_SplitAndClosePane(t *testing.T) {
	t.Parallel()

	w := New()
	tab := addTestTab(t, &w, "main")
	rootPaneID := tab.Layout.Pane.ID

	newPaneID, err := w.SplitPane(tab.ID, rootPaneID, DirectionVertical)
	if err != nil {
		t.Fatalf("SplitPane() error = %v", err)
	}
	if len(newPaneID) != 32 {
		t.Fatalf("new pane ID = %q", newPaneID)
	}

	tab = w.Tabs[0]
	if tab.Layout.Kind != "split" || tab.Layout.Direction != DirectionVertical || tab.Layout.Ratio != 0.5 {
		t.Fatalf("layout = %+v", tab.Layout)
	}
	if len(tab.Layout.Children) != 2 || tab.Layout.Children[1].Pane.ID != newPaneID {
		t.Fatalf("children = %+v", tab.Layout.Children)
	}

	if err := w.SetRatio(tab.ID, tab.Layout.ID, 5); err != nil {
		t.Fatalf("SetRatio() error = %v", err)
	}
	if got := w.Tabs[0].Layout.Ratio; got != maxRatio {
		t.Fatalf("ratio = %v, want %v", got, maxRatio)
	}
	if err := w.SetRatio(tab.ID, tab.Layout.ID, -1); err != nil {
		t.Fatalf("SetRatio() error = %v", err)
	}
	if got := w.Tabs[0].Layout.Ratio; got != minRatio {
		t.Fatalf("ratio = %v, want %v", got, minRatio)
	}
	if err := w.SetRatio(tab.ID, "missing", 0.5); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetRatio(missing) error = %v", err)
	}

	ids, err := w.PaneIDs(tab.ID)
	if err != nil || len(ids) != 2 {
		t.Fatalf("PaneIDs() = %v, %v", ids, err)
	}
	if _, err := w.PaneIDs("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("PaneIDs(missing) error = %v", err)
	}

	if err := w.ClosePane(tab.ID, newPaneID); err != nil {
		t.Fatalf("ClosePane() error = %v", err)
	}
	if w.Tabs[0].Layout.Kind != "pane" || w.Tabs[0].Layout.Pane.ID != rootPaneID {
		t.Fatalf("layout after ClosePane() = %+v", w.Tabs[0].Layout)
	}
	if err := w.ClosePane(tab.ID, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ClosePane(missing) error = %v", err)
	}
}

func TestWorkspace_NestedSplits(t *testing.T) {
	t.Parallel()

	w := New()
	tab := addTestTab(t, &w, "nested")

	first, err := w.SplitPane(tab.ID, tab.Layout.Pane.ID, DirectionHorizontal)
	if err != nil {
		t.Fatalf("SplitPane() error = %v", err)
	}
	if _, err := w.SplitPane(tab.ID, first, DirectionVertical); err != nil {
		t.Fatalf("SplitPane(nested) error = %v", err)
	}
	if err := w.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	if err := w.ClosePane(tab.ID, first); err != nil {
		t.Fatalf("ClosePane() error = %v", err)
	}
	if got, err := w.PaneIDs(tab.ID); err != nil || len(got) != 2 {
		t.Fatalf("PaneIDs() = %v, %v", got, err)
	}
}

func TestWorkspace_CloseLastPaneRemovesTab(t *testing.T) {
	t.Parallel()

	w := New()
	tab := addTestTab(t, &w, "only")

	if err := w.ClosePane(tab.ID, tab.Layout.Pane.ID); err != nil {
		t.Fatalf("ClosePane() error = %v", err)
	}
	if len(w.Tabs) != 0 || w.ActiveTabID != "" {
		t.Fatalf("workspace = %+v", w)
	}
}

func TestWorkspace_SplitValidation(t *testing.T) {
	t.Parallel()

	w := New()
	tab := addTestTab(t, &w, "main")

	if _, err := w.SplitPane(tab.ID, tab.Layout.Pane.ID, "diagonal"); !errors.Is(err, ErrInvalidWorkspace) {
		t.Fatalf("SplitPane(bad direction) error = %v", err)
	}
	if _, err := w.SplitPane("missing", tab.Layout.Pane.ID, DirectionHorizontal); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SplitPane(missing tab) error = %v", err)
	}
	if _, err := w.SplitPane(tab.ID, "missing", DirectionHorizontal); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SplitPane(missing pane) error = %v", err)
	}

	for i := 0; i < MaxPanes+2; i++ {
		ids, err := w.PaneIDs(tab.ID)
		if err != nil {
			t.Fatalf("PaneIDs() error = %v", err)
		}
		if _, err := w.SplitPane(tab.ID, ids[len(ids)-1], DirectionHorizontal); err != nil {
			if !errors.Is(err, ErrTooManyPanes) {
				t.Fatalf("SplitPane(%d) error = %v", i, err)
			}
			return
		}
	}
	t.Fatal("SplitPane() never reached the pane limit")
}

func TestWorkspace_DisconnectionFlags(t *testing.T) {
	t.Parallel()

	w := New()
	tab := addTestTab(t, &w, "main")
	if _, err := w.SplitPane(tab.ID, tab.Layout.Pane.ID, DirectionHorizontal); err != nil {
		t.Fatalf("SplitPane() error = %v", err)
	}

	w.MarkAllDisconnected()
	ids, err := w.PaneIDs(tab.ID)
	if err != nil {
		t.Fatalf("PaneIDs() error = %v", err)
	}
	for _, id := range ids {
		if err := w.SetPaneDisconnected(tab.ID, id, false); err != nil {
			t.Fatalf("SetPaneDisconnected() error = %v", err)
		}
	}
	if err := w.SetPaneDisconnected(tab.ID, "missing", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetPaneDisconnected(missing) error = %v", err)
	}
	if err := w.SetPaneDisconnected("missing", ids[0], true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetPaneDisconnected(missing tab) error = %v", err)
	}

	node, _, _ := findNode(w.Tabs[0].Layout, ids[0])
	if node.Pane.Disconnected {
		t.Fatal("pane should be reconnected")
	}
	other, _, _ := findNode(w.Tabs[0].Layout, ids[1])
	if other.Pane.Disconnected {
		t.Fatal("all panes should be reconnected")
	}
}

func TestWorkspace_ValidationErrors(t *testing.T) {
	t.Parallel()

	base := func() Workspace {
		w := New()
		addTestTab(t, &w, "main")
		return w
	}

	tests := []struct {
		name   string
		mutate func(*Workspace)
		want   error
	}{
		{name: "version", mutate: func(w *Workspace) { w.Version = 2 }, want: ErrInvalidWorkspace},
		{name: "empty tab id", mutate: func(w *Workspace) { w.Tabs[0].ID = "" }, want: ErrInvalidWorkspace},
		{name: "duplicate tab", mutate: func(w *Workspace) { w.Tabs = append(w.Tabs, w.Tabs[0]) }, want: ErrInvalidWorkspace},
		{name: "bad title", mutate: func(w *Workspace) { w.Tabs[0].Title = "a\x00b" }, want: ErrInvalidWorkspace},
		{name: "bad active", mutate: func(w *Workspace) { w.ActiveTabID = "missing" }, want: ErrInvalidWorkspace},
		{name: "missing active", mutate: func(w *Workspace) { w.ActiveTabID = "" }, want: ErrInvalidWorkspace},
		{name: "missing pane", mutate: func(w *Workspace) { w.Tabs[0].Layout.Pane = nil }, want: ErrInvalidWorkspace},
		{name: "unknown kind", mutate: func(w *Workspace) { w.Tabs[0].Layout.Kind = "other" }, want: ErrInvalidWorkspace},
		{name: "split children", mutate: func(w *Workspace) {
			w.Tabs[0].Layout = LayoutNode{ID: "s", Kind: "split", Direction: DirectionHorizontal, Ratio: 0.5, Children: []LayoutNode{{ID: "p", Kind: "pane", Pane: &Pane{ID: "p"}}}}
		}, want: ErrInvalidWorkspace},
		{name: "split direction", mutate: func(w *Workspace) {
			w.Tabs[0].Layout = LayoutNode{ID: "s", Kind: "split", Direction: "diagonal", Ratio: 0.5, Children: []LayoutNode{
				{ID: "p1", Kind: "pane", Pane: &Pane{ID: "p1"}},
				{ID: "p2", Kind: "pane", Pane: &Pane{ID: "p2"}},
			}}
		}, want: ErrInvalidWorkspace},
		{name: "split ratio", mutate: func(w *Workspace) {
			w.Tabs[0].Layout = LayoutNode{ID: "s", Kind: "split", Direction: DirectionHorizontal, Ratio: 0, Children: []LayoutNode{
				{ID: "p1", Kind: "pane", Pane: &Pane{ID: "p1"}},
				{ID: "p2", Kind: "pane", Pane: &Pane{ID: "p2"}},
			}}
		}, want: ErrInvalidWorkspace},
		{name: "too many tabs", mutate: func(w *Workspace) {
			for i := 0; i < MaxTabs; i++ {
				w.Tabs = append(w.Tabs, Tab{ID: fmt.Sprintf("t%d", i), Title: "t"})
			}
		}, want: ErrTooManyTabs},
		{name: "deep tree", mutate: func(w *Workspace) {
			node := LayoutNode{ID: "leaf", Kind: "pane", Pane: &Pane{ID: "leaf"}}
			for i := 0; i <= MaxDepth; i++ {
				node = LayoutNode{ID: fmt.Sprintf("s%d", i), Kind: "split", Direction: DirectionHorizontal, Ratio: 0.5, Children: []LayoutNode{
					node,
					{ID: fmt.Sprintf("p%d", i), Kind: "pane", Pane: &Pane{ID: fmt.Sprintf("p%d", i)}},
				}}
			}
			w.Tabs[0].Layout = node
		}, want: ErrTooManyPanes},
		{name: "long pane title", mutate: func(w *Workspace) {
			w.Tabs[0].Layout.Pane.Title = strings.Repeat("x", maxTitleLen+1)
		}, want: ErrInvalidWorkspace},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			w := base()
			tt.mutate(&w)
			if err := w.Validate(); !errors.Is(err, tt.want) {
				t.Fatalf("Validate() error = %v, want %v", err, tt.want)
			}
		})
	}
}
