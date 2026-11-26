// Package workspace stores the tab and split-pane layout restored on startup.
// The document contains only IDs and titles; it never holds credentials or
// terminal output.
package workspace

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

const (
	// CurrentVersion is the workspace.json schema version.
	CurrentVersion = 1
	// MaxTabs bounds the number of tabs kept in one workspace.
	MaxTabs = 16
	// MaxPanes bounds panes per tab.
	MaxPanes = 8
	// MaxDepth bounds the split tree depth.
	MaxDepth = 6
	// MaxPanesTotal bounds the whole workspace.
	MaxPanesTotal = 64

	maxTitleLen = 128
	maxIDLen    = 128
	minRatio    = 0.1
	maxRatio    = 0.9
)

var (
	// ErrInvalidWorkspace means the document failed validation.
	ErrInvalidWorkspace = errors.New("workspace: invalid document")
	// ErrNotFound means the requested tab or pane does not exist.
	ErrNotFound = errors.New("workspace: not found")
	// ErrTooManyTabs means the tab limit was reached.
	ErrTooManyTabs = errors.New("workspace: too many tabs")
	// ErrTooManyPanes means a pane limit was reached.
	ErrTooManyPanes = errors.New("workspace: too many panes")
)

// SplitDirection selects how a split is divided.
type SplitDirection string

const (
	// DirectionHorizontal places children side by side.
	DirectionHorizontal SplitDirection = "horizontal"
	// DirectionVertical places children top and bottom.
	DirectionVertical SplitDirection = "vertical"
)

// Pane is one terminal or SFTP cell in a tab.
type Pane struct {
	ID           string `json:"id"`
	HostID       string `json:"host_id,omitempty"`
	Title        string `json:"title,omitempty"`
	Kind         string `json:"kind,omitempty"` // empty = terminal, "sftp" = file manager
	Disconnected bool   `json:"disconnected,omitempty"`
}

// LayoutNode is either a pane leaf or a split with two children.
type LayoutNode struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"`
	Direction SplitDirection `json:"direction,omitempty"`
	Ratio     float64        `json:"ratio,omitempty"`
	Children  []LayoutNode   `json:"children,omitempty"`
	Pane      *Pane          `json:"pane,omitempty"`
}

// Tab is one workspace tab with its layout tree.
type Tab struct {
	ID     string     `json:"id"`
	Title  string     `json:"title"`
	HostID string     `json:"host_id,omitempty"`
	Layout LayoutNode `json:"layout"`
}

// Workspace is the persisted document.
type Workspace struct {
	Version     int    `json:"version"`
	ActiveTabID string `json:"active_tab_id,omitempty"`
	Tabs        []Tab  `json:"tabs"`
}

// New returns an empty workspace.
func New() Workspace {
	return Workspace{Version: CurrentVersion, Tabs: []Tab{}}
}

func newID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("workspace: generate id: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// Validate checks all structural and size constraints.
func (w Workspace) Validate() error {
	if w.Version != CurrentVersion {
		return fmt.Errorf("%w: version %d, want %d", ErrInvalidWorkspace, w.Version, CurrentVersion)
	}
	if len(w.Tabs) > MaxTabs {
		return ErrTooManyTabs
	}

	tabIDs := make(map[string]struct{}, len(w.Tabs))
	active := false
	total := 0
	for _, tab := range w.Tabs {
		if tab.ID == "" || len(tab.ID) > maxIDLen {
			return fmt.Errorf("%w: invalid tab id", ErrInvalidWorkspace)
		}
		if _, exists := tabIDs[tab.ID]; exists {
			return fmt.Errorf("%w: duplicate tab id %q", ErrInvalidWorkspace, tab.ID)
		}
		tabIDs[tab.ID] = struct{}{}
		if tab.ID == w.ActiveTabID {
			active = true
		}
		if err := validateText("tab title", tab.Title, maxTitleLen); err != nil {
			return err
		}
		if len(tab.HostID) > maxIDLen {
			return fmt.Errorf("%w: host id too long", ErrInvalidWorkspace)
		}
		count, err := validateLayout(tab.Layout, 0)
		if err != nil {
			return err
		}
		total += count
	}
	if w.ActiveTabID != "" && !active {
		return fmt.Errorf("%w: active tab does not exist", ErrInvalidWorkspace)
	}
	if w.ActiveTabID == "" && len(w.Tabs) > 0 {
		return fmt.Errorf("%w: active tab is required", ErrInvalidWorkspace)
	}
	if total > MaxPanesTotal {
		return ErrTooManyPanes
	}

	return nil
}

func validateLayout(node LayoutNode, depth int) (int, error) {
	if depth > MaxDepth {
		return 0, ErrTooManyPanes
	}

	switch node.Kind {
	case "pane":
		if node.Pane == nil || node.Pane.ID == "" || len(node.Pane.ID) > maxIDLen {
			return 0, fmt.Errorf("%w: invalid pane", ErrInvalidWorkspace)
		}
		if err := validateText("pane title", node.Pane.Title, maxTitleLen); err != nil {
			return 0, err
		}
		if len(node.Pane.HostID) > maxIDLen || len(node.Children) != 0 || node.Ratio != 0 {
			return 0, fmt.Errorf("%w: invalid pane leaf", ErrInvalidWorkspace)
		}
		return 1, nil

	case "split":
		if node.Pane != nil || len(node.Children) != 2 {
			return 0, fmt.Errorf("%w: split must have two pane children", ErrInvalidWorkspace)
		}
		if node.Direction != DirectionHorizontal && node.Direction != DirectionVertical {
			return 0, fmt.Errorf("%w: invalid split direction %q", ErrInvalidWorkspace, node.Direction)
		}
		if node.Ratio < minRatio || node.Ratio > maxRatio {
			return 0, fmt.Errorf("%w: ratio %v is out of range", ErrInvalidWorkspace, node.Ratio)
		}
		left, err := validateLayout(node.Children[0], depth+1)
		if err != nil {
			return 0, err
		}
		right, err := validateLayout(node.Children[1], depth+1)
		if err != nil {
			return 0, err
		}
		if left+right > MaxPanes {
			return 0, ErrTooManyPanes
		}
		return left + right, nil

	default:
		return 0, fmt.Errorf("%w: unknown node kind %q", ErrInvalidWorkspace, node.Kind)
	}
}

func validateText(field, value string, max int) error {
	if len(value) > max {
		return fmt.Errorf("%w: %s is too long", ErrInvalidWorkspace, field)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: %s contains control characters", ErrInvalidWorkspace, field)
		}
	}
	return nil
}

// AddTab creates a tab with one pane and activates it.
func (w *Workspace) AddTab(title, hostID string) (Tab, error) {
	if len(w.Tabs) >= MaxTabs {
		return Tab{}, ErrTooManyTabs
	}
	if strings.TrimSpace(title) == "" {
		title = hostID
	}
	if strings.TrimSpace(title) == "" {
		title = "新终端"
	}

	tabID, err := newID()
	if err != nil {
		return Tab{}, err
	}
	paneID, err := newID()
	if err != nil {
		return Tab{}, err
	}
	nodeID, err := newID()
	if err != nil {
		return Tab{}, err
	}

	tab := Tab{
		ID:     tabID,
		Title:  title,
		HostID: hostID,
		Layout: LayoutNode{
			ID:   nodeID,
			Kind: "pane",
			Pane: &Pane{ID: paneID, HostID: hostID, Title: title},
		},
	}
	w.Tabs = append(w.Tabs, tab)
	w.ActiveTabID = tab.ID
	if w.Version == 0 {
		w.Version = CurrentVersion
	}
	if w.Tabs == nil {
		w.Tabs = []Tab{}
	}

	return tab, w.Validate()
}

// RemoveTab deletes a tab and selects a neighbor.
func (w *Workspace) RemoveTab(id string) error {
	index := findTab(w.Tabs, id)
	if index < 0 {
		return ErrNotFound
	}
	w.Tabs = append(w.Tabs[:index], w.Tabs[index+1:]...)
	if w.ActiveTabID == id {
		w.ActiveTabID = ""
		if len(w.Tabs) > 0 {
			next := min(index, len(w.Tabs)-1)
			w.ActiveTabID = w.Tabs[next].ID
		}
	}
	return nil
}

// RenameTab changes a tab title; an empty title is rejected.
func (w *Workspace) RenameTab(id, title string) error {
	index := findTab(w.Tabs, id)
	if index < 0 {
		return ErrNotFound
	}
	if strings.TrimSpace(title) == "" {
		return fmt.Errorf("%w: empty title", ErrInvalidWorkspace)
	}
	w.Tabs[index].Title = title
	return w.Validate()
}

// SetActiveTab selects a tab.
func (w *Workspace) SetActiveTab(id string) error {
	if findTab(w.Tabs, id) < 0 {
		return ErrNotFound
	}
	w.ActiveTabID = id
	return nil
}

// SplitPane replaces paneID with a split containing it and a new pane.
func (w *Workspace) SplitPane(tabID, paneID string, direction SplitDirection) (string, error) {
	if direction != DirectionHorizontal && direction != DirectionVertical {
		return "", fmt.Errorf("%w: invalid direction", ErrInvalidWorkspace)
	}

	index := findTab(w.Tabs, tabID)
	if index < 0 {
		return "", ErrNotFound
	}
	tab := &w.Tabs[index]
	original, path, ok := findNode(tab.Layout, paneID)
	if !ok || original.Kind != "pane" || original.Pane == nil {
		return "", ErrNotFound
	}
	if countPanes(tab.Layout) >= MaxPanes {
		return "", ErrTooManyPanes
	}

	newPaneID, err := newID()
	if err != nil {
		return "", err
	}
	splitID, err := newID()
	if err != nil {
		return "", err
	}

	clone := *original.Pane
	clone.ID = newPaneID
	clone.Disconnected = original.Pane.Disconnected
	split := LayoutNode{
		ID:        splitID,
		Kind:      "split",
		Direction: direction,
		Ratio:     0.5,
		Children: []LayoutNode{
			original,
			{ID: newPaneID, Kind: "pane", Pane: &clone},
		},
	}

	if len(path) == 0 {
		tab.Layout = split
	} else {
		replaceNode(&tab.Layout, path, split)
	}
	if err := w.Validate(); err != nil {
		return "", err
	}

	return newPaneID, nil
}

// ClosePane removes one pane. Closing the last pane of a tab removes the tab.
func (w *Workspace) ClosePane(tabID, paneID string) error {
	index := findTab(w.Tabs, tabID)
	if index < 0 {
		return ErrNotFound
	}
	tab := &w.Tabs[index]
	_, path, ok := findNode(tab.Layout, paneID)
	if !ok {
		return ErrNotFound
	}

	if len(path) == 0 {
		return w.RemoveTab(tabID)
	}

	parentPath := path[:len(path)-1]
	parent, ok := nodeAt(tab.Layout, parentPath)
	if !ok || parent.Kind != "split" || len(parent.Children) != 2 {
		return fmt.Errorf("%w: invalid split parent", ErrInvalidWorkspace)
	}
	siblingIndex := 1 - path[len(path)-1]

	if len(parentPath) == 0 {
		tab.Layout = parent.Children[siblingIndex]
	} else {
		replaceNode(&tab.Layout, parentPath, parent.Children[siblingIndex])
	}

	return w.Validate()
}

// SetRatio updates a split's ratio, clamped to [minRatio, maxRatio].
func (w *Workspace) SetRatio(tabID, splitID string, ratio float64) error {
	index := findTab(w.Tabs, tabID)
	if index < 0 {
		return ErrNotFound
	}
	node, _, ok := findNode(w.Tabs[index].Layout, splitID)
	if !ok || node.Kind != "split" {
		return ErrNotFound
	}
	if ratio < minRatio {
		ratio = minRatio
	}
	if ratio > maxRatio {
		ratio = maxRatio
	}

	_, path, _ := findNode(w.Tabs[index].Layout, splitID)
	setRatioNode(&w.Tabs[index].Layout, path, ratio)
	return w.Validate()
}

// MarkAllDisconnected flags every pane as disconnected after a restart.
func (w *Workspace) MarkAllDisconnected() {
	for i := range w.Tabs {
		markDisconnected(&w.Tabs[i].Layout)
	}
}

// SetPaneDisconnected updates a pane's reconnection state.
func (w *Workspace) SetPaneDisconnected(tabID, paneID string, disconnected bool) error {
	index := findTab(w.Tabs, tabID)
	if index < 0 {
		return ErrNotFound
	}
	_, path, ok := findNode(w.Tabs[index].Layout, paneID)
	if !ok {
		return ErrNotFound
	}
	setDisconnected(&w.Tabs[index].Layout, path, disconnected)
	return nil
}

// PaneIDs returns all pane IDs in a tab.
func (w *Workspace) PaneIDs(tabID string) ([]string, error) {
	index := findTab(w.Tabs, tabID)
	if index < 0 {
		return nil, ErrNotFound
	}

	var ids []string
	collectPanes(w.Tabs[index].Layout, &ids)
	return ids, nil
}

func findTab(tabs []Tab, id string) int {
	for i := range tabs {
		if tabs[i].ID == id {
			return i
		}
	}
	return -1
}

func findNode(root LayoutNode, id string) (LayoutNode, []int, bool) {
	if root.ID == id || (root.Pane != nil && root.Pane.ID == id) {
		return root, nil, true
	}
	for i, child := range root.Children {
		node, path, ok := findNode(child, id)
		if ok {
			return node, append([]int{i}, path...), true
		}
	}
	return LayoutNode{}, nil, false
}

func nodeAt(root LayoutNode, path []int) (LayoutNode, bool) {
	node := root
	for _, index := range path {
		if index < 0 || index >= len(node.Children) {
			return LayoutNode{}, false
		}
		node = node.Children[index]
	}
	return node, true
}

func replaceNode(root *LayoutNode, path []int, replacement LayoutNode) {
	if len(path) == 0 {
		*root = replacement
		return
	}
	replaceNode(&root.Children[path[0]], path[1:], replacement)
}

func setRatioNode(root *LayoutNode, path []int, ratio float64) {
	if len(path) == 0 {
		root.Ratio = ratio
		return
	}
	setRatioNode(&root.Children[path[0]], path[1:], ratio)
}

func setDisconnected(root *LayoutNode, path []int, value bool) {
	if len(path) == 0 {
		if root.Pane != nil {
			root.Pane.Disconnected = value
		}
		return
	}
	setDisconnected(&root.Children[path[0]], path[1:], value)
}

func markDisconnected(root *LayoutNode) {
	if root.Pane != nil {
		root.Pane.Disconnected = true
	}
	for i := range root.Children {
		markDisconnected(&root.Children[i])
	}
}

func collectPanes(node LayoutNode, ids *[]string) {
	if node.Pane != nil {
		*ids = append(*ids, node.Pane.ID)
	}
	for _, child := range node.Children {
		collectPanes(child, ids)
	}
}

func countPanes(node LayoutNode) int {
	if node.Kind == "pane" {
		return 1
	}
	count := 0
	for _, child := range node.Children {
		count += countPanes(child)
	}
	return count
}
