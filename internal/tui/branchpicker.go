package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"gitdash/internal/cmdlog"
	"gitdash/internal/discovery"
	"gitdash/internal/gitstatus"
)

// Picker modes: switch a branch, create a worktree, or set the sync ref.
const (
	pickerModeCurrent  = "current"
	pickerModeWorktree = "worktree"
	pickerModeSync     = "sync"
)

// The overlay box: width clamps, and the chrome is borders + filter line + hint line.
const (
	pickerBoxMaxWidth = 64
	pickerBoxMinWidth = 24
	pickerBoxChrome   = 4
	pickerMaxRows     = 12
)

// A modal OVERLAY, not a view mode: the table and stats stay visible behind it and the box floats
// centered. The variant key opens it and `enter`/`esc` close it.
type branchPicker struct {
	path        string
	refreshPath string
	mode        string
	variant     string
	branches    []gitstatus.Branch
	current     string
	loading     bool
	err         string
	cursor      int
	// filter narrows the list as you type; j/k only stay navigation while it is empty, since once
	// there is text every letter belongs to the input.
	filter textinput.Model
}

// Kept for the compact arm line the `x` selector paints in keybinds.
func (m Model) branchArmedPrompt() string {
	if m.branchArmed == nil {
		return ""
	}
	variants := make([]string, 0, len(branchOptions))
	for _, o := range branchOptions {
		variants = append(variants, fmt.Sprintf("%s %s", o.key, o.label))
	}
	return fmt.Sprintf("worktree %s: %s · d detach · D detach+branch · esc cancel", m.nameOf(m.branchArmed.path), strings.Join(variants, " · "))
}

// The modal is not a terminal handoff: keys are read here, the text goes to the filter, and only
// the global abort falls through so the terminal is never trapped.
func (m Model) handlePickerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd, bool) {
	key := msg.String()
	if key == "ctrl+c" {
		return m, nil, false
	}
	list := m.picker.filtered()
	switch key {
	case "esc":
		m.picker = nil
		return m, nil, true
	case "up":
		if m.picker.cursor > 0 {
			m.picker.cursor--
		}
		return m, nil, true
	case "down":
		if m.picker.cursor < len(list)-1 {
			m.picker.cursor++
		}
		return m, nil, true
	case "enter":
		out, cmd := m.selectPickerBranch()
		return out, cmd, true
	}
	if (key == "j" || key == "k") && m.picker.filter.Value() == "" {
		if key == "j" && m.picker.cursor < len(list)-1 {
			m.picker.cursor++
		}
		if key == "k" && m.picker.cursor > 0 {
			m.picker.cursor--
		}
		return m, nil, true
	}
	in, cmd := m.picker.filter.Update(msg)
	m.picker.filter = in
	m.picker.cursor = 0
	return m, cmd, true
}

func (m Model) selectPickerBranch() (tea.Model, tea.Cmd) {
	p := m.picker
	if p == nil || p.loading || p.err != "" {
		return m, nil
	}
	list := p.filtered()
	if len(list) == 0 {
		name := strings.TrimSpace(p.filter.Value())
		if name == "" || p.mode == pickerModeSync {
			return m, nil
		}
		m.recordPickerIntent(p, map[string]string{pickerModeCurrent: "switch_create", pickerModeWorktree: "worktree_create"}[p.mode])
		m.picker = nil
		if p.mode == pickerModeWorktree {
			return m, m.openWorktreeCmd(p.path, p.refreshPath, name, true)
		}
		return m, m.startActionArgs(p.path, "switch_create", [][]string{{"switch", "-c", name}})
	}
	b := list[p.cursor]

	if p.mode == pickerModeCurrent {
		// The intent is the confirming key, not the one that armed the selector (same rule as the worktree removal).
		m.recordPickerIntent(p, "switch")
		target := checkoutTarget(b)
		if target == p.current {
			m.picker = nil
			return m, m.toastCmd(toastInfo, fmt.Sprintf("already on %s", target))
		}
		m.picker = nil
		return m, m.startActionArgs(p.path, "switch", [][]string{{"switch", target}})
	}
	if p.mode == pickerModeWorktree {
		target := checkoutTarget(b)
		if wt, ok := m.worktreeForBranch(p.refreshPath, target); ok {
			m.picker = nil
			return m, m.toastCmd(toastInfo, "worktree already exists at "+wt.Path)
		}
		m.recordPickerIntent(p, "worktree_create")
		m.picker = nil
		return m, m.openWorktreeCmd(p.path, p.refreshPath, target, false)
	}

	// A repo declared in [repos."<dir>"] has no marker to write: the config replaces it entirely, so the pick is refused loudly instead of saving a file nothing reads.
	if m.fromConfigOf(p.path) {
		m.picker = nil
		return m, m.toastCmd(toastError, m.nameOf(p.path)+": sync_branch lives in the config [repos] entry, not in the repo")
	}

	// The marker keeps the ref AS PICKED: a remote entry must stay `origin/X`, since the sync
	// comparison resolves it with rev-list/log and `X` alone may not exist locally.
	m.recordPickerIntent(p, "branch_sync")
	err := discovery.SetMarkerSyncBranch(p.path, m.cfg.Marker, b.Name)
	m.picker = nil
	if err != nil {
		return m, m.toastCmd(toastError, fmt.Sprintf("marker write failed: %v", err))
	}
	m.setSyncBranch(p.path, b.Name)
	m.recollectCmd(p.path)
	return m, m.toastCmd(toastSuccess, fmt.Sprintf("sync branch %s → %s", m.nameOf(p.path), b.Name))
}

func (m *Model) recordPickerIntent(p *branchPicker, action string) {
	cmdlog.RecordIntent(cmdlog.Entry{
		Class:  cmdlog.ClassAction,
		Repo:   m.nameOf(p.path),
		Dir:    p.path,
		Key:    m.pickerKey(p),
		Action: action,
	})
}

func (m Model) pickerKey(p *branchPicker) string {
	switch p.mode {
	case pickerModeCurrent:
		return m.cfg.KeyFor("switch")
	case pickerModeWorktree:
		return m.cfg.KeyFor("worktree") + "c"
	default:
		return m.cfg.KeyFor("config") + "s"
	}
}

func (m Model) worktreeForBranch(parent, branch string) (gitstatus.Worktree, bool) {
	for _, wt := range m.states[parent].Worktrees {
		if wt.Branch == branch {
			return wt, true
		}
	}
	return gitstatus.Worktree{}, false
}

// The recollect resolves the ref from the project list, so the in-memory entry has to carry the just-written branch or the UI would keep comparing against the old one.
func (m *Model) setSyncBranch(path, branch string) {
	for i := range m.projects {
		if m.projects[i].Path == path {
			m.projects[i].SyncBranch = branch
		}
	}
}

// A remote ref is checked out through its local name: `git checkout origin/foo` would land detached,
// while the bare name lets git create or use the tracking local branch (DWIM).
func checkoutTarget(b gitstatus.Branch) string {
	if b.Remote {
		return strings.TrimPrefix(b.Name, "origin/")
	}
	return b.Name
}

func (p *branchPicker) filtered() []gitstatus.Branch {
	q := strings.ToLower(strings.TrimSpace(p.filter.Value()))
	if q == "" {
		return p.branches
	}
	out := make([]gitstatus.Branch, 0, len(p.branches))
	for _, b := range p.branches {
		if strings.Contains(strings.ToLower(b.Name), q) {
			out = append(out, b)
		}
	}
	return out
}

func pickerBoxWidth(width int) int {
	return min(pickerBoxMaxWidth, max(pickerBoxMinWidth, width-6))
}

func pickerInputWidth(width int) int {
	return max(8, pickerBoxWidth(width)-4)
}

// The busy/error/empty box is one line; the list box is the filter line, the rows and the hint line.
func (m Model) pickerOverlay(width, height int) []string {
	p := m.picker
	if p == nil {
		return nil
	}
	boxWidth := pickerBoxWidth(width)
	title := "branches · " + m.nameOf(p.path)
	rowsAvail := min(pickerMaxRows, max(1, height-pickerBoxChrome))

	var content []string
	switch {
	case p.err != "":
		content = []string{styleError.Render("  branch list failed: " + p.err)}
	case p.loading:
		content = []string{styleHint.Render("  loading branches…")}
	default:
		list := p.filtered()
		content = append(content, "  "+p.filter.View())
		if len(list) == 0 {
			content = append(content, styleHint.Render("  no matching branches"))
		} else {
			content = append(content, m.branchRows(list, rowsAvail)...)
		}
	}
	if len(p.filtered()) == 0 && strings.TrimSpace(p.filter.Value()) != "" && p.mode != pickerModeSync {
		content = append(content, styleHint.Render("  Enter to create branch"))
	} else {
		content = append(content, styleHint.Render("  ↑/↓ move · type filter · enter select · esc cancel"))
	}

	box := m.section(title, strings.Join(content, "\n"), boxWidth)
	return strings.Split(box, "\n")
}

func (m Model) branchRows(list []gitstatus.Branch, rows int) []string {
	width := max(1, pickerBoxWidth(m.width)-6)
	offset := branchWindow(len(list), m.picker.cursor, rows)
	out := make([]string, 0, rows)
	for i, b := range list[offset:min(offset+rows, len(list))] {
		mark := " "
		if offset+i == m.picker.cursor {
			mark = styleCursor.Render("▸")
		}
		// The style goes on AFTER truncating: ANSI makes the width computation wrong.
		text := truncate(branchLabel(b, m.picker.current), width)
		if b.Name == m.picker.current {
			text = styleDim.Render(text)
		}
		out = append(out, "  "+mark+" "+text)
	}
	return rellenaHasta(out, rows)
}

func branchLabel(b gitstatus.Branch, current string) string {
	switch {
	case b.Name == current:
		return b.Name + " (current)"
	case b.Remote:
		return b.Name + " (remote)"
	case !b.HasUpstream:
		return b.Name + " (no upstream)"
	default:
		return b.Name
	}
}

// Keeps the cursor in the window without storing an offset: the window only has to follow navigation.
func branchWindow(n, cursor, visible int) int {
	if n <= visible {
		return 0
	}
	return min(max(0, cursor-visible+1), n-visible)
}
