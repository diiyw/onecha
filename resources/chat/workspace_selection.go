package chat

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/onix-engine/onix/mgl32"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
)

// A press belongs to one listing. Only the Onix thread mutates the selection.
type workspacePress struct {
	id       string
	point    mgl32.Vec2
	scroll   float32
	deadline time.Time
	timer    *time.Timer
}

func (w *workspaceView) cancelPress() {
	if w != nil && w.press != nil {
		if w.press.timer != nil {
			w.press.timer.Stop()
		}
		w.press = nil
	}
}

func (w *workspaceView) rowIndex(id string) (int, bool) {
	suffix, ok := strings.CutPrefix(id, "ws-entry-")
	if !ok {
		suffix, ok = strings.CutPrefix(id, "ws-more-")
	}
	i, err := strconv.Atoi(suffix)
	return i, ok && err == nil && i >= 0 && i < w.shown
}

func (m *Mod) handleWorkspacePress(event module.Input) {
	w := m.workspace
	if w == nil {
		return
	}
	e := event.Event
	point := mgl32.Vec2{e.X, e.Y}
	switch e.Kind {
	case scene.InputEventPress:
		w.cancelPress()
		w.ignoreClick = ""
		if w.busy || w.form != "" || w.menuTrigger != "" || w.preview != nil || !strings.HasPrefix(event.HTMLID, "ws-entry-") {
			return
		}
		if _, ok := w.rowIndex(event.HTMLID); !ok {
			return
		}
		p := &workspacePress{id: event.HTMLID, point: point, deadline: time.Now().Add(selectionDelay)}
		if scroll := m.listScroll("ws-scroll"); scroll != nil {
			p.scroll = scroll.Position.Y()
		}
		if m.wake != nil {
			p.timer = time.AfterFunc(selectionDelay, m.wake)
		}
		w.press = p
	case scene.InputEventMove, scene.InputEventRelease:
		if p := w.press; p != nil {
			if point.Sub(p.point).Len() > swipeSlop {
				w.ignoreClick = p.id
				w.cancelPress()
			} else if e.Kind == scene.InputEventRelease {
				m.updateWorkspacePress()
				w.cancelPress()
			}
		}
	case scene.InputEventKeyDown, scene.InputEventCancel, scene.InputEventWheel:
		w.cancelPress()
		w.ignoreClick = ""
	}
}

func (m *Mod) updateWorkspacePress() {
	w := m.workspace
	p := w.press
	if p == nil {
		return
	}
	if w.busy || w.form != "" || w.preview != nil || w.menuTrigger != "" || m.dragging || m.closing != nil || m.updates.promptOpen {
		w.cancelPress()
		return
	}
	if scroll := m.listScroll("ws-scroll"); scroll != nil {
		if delta := scroll.Position.Y() - p.scroll; delta > swipeSlop || delta < -swipeSlop {
			w.ignoreClick = p.id
			w.cancelPress()
			return
		}
	}
	if time.Now().Before(p.deadline) {
		return
	}
	w.cancelPress()
	if i, ok := w.rowIndex(p.id); ok {
		// Release can still emit an HTML click on the same control.
		w.ignoreClick = p.id
		m.toggleWorkspaceEntry(i)
	}
}

func (m *Mod) toggleWorkspaceEntry(i int) {
	w := m.workspace
	entry := w.entries[i]
	first := w.marked == nil
	if first {
		w.selected = nil
		w.marked = make(map[string]os.FileInfo)
		m.workspaceStatus("")
	}
	if _, ok := w.marked[entry.Name()]; ok {
		delete(w.marked, entry.Name())
		if len(w.marked) == 0 {
			m.clearWorkspaceSelection()
			return
		}
	} else {
		w.marked[entry.Name()] = entry
	}
	if first {
		m.renderWorkspaceMarks()
	} else {
		m.renderWorkspaceMark(i)
		m.renderSelectionBar()
	}
}

func (m *Mod) clearWorkspaceSelection() {
	m.workspace.marked = nil
	m.renderWorkspaceMarks()
}

func (m *Mod) renderWorkspaceMarks() {
	m.renderSelectionBar()
	for i := 0; i < m.workspace.shown; i++ {
		m.renderWorkspaceMark(i)
	}
}

func (m *Mod) renderSelectionBar() {
	w := m.workspace
	selecting := w.marked != nil
	m.node("ws-title").SetHidden(!selecting)
	m.node("ws-select-all").SetHidden(!selecting)
	m.node("ws-batch-tools").SetHidden(!selecting)
	for _, id := range []string{"ws-filter", "ws-view", "ws-refresh", "ws-tools", "ws-order"} {
		m.node(id).SetHidden(selecting)
	}
	browser := m.node("ws-browser")
	if !selecting {
		browser.RemoveAttribute("data-selecting")
		return
	}
	browser.SetAttribute("data-selecting", "true")
	m.node("ws-title").SetText(m.tr("workspace.selected", len(w.marked)))
	label := m.tr("workspace.selectAll", len(w.entries))
	if len(w.marked) == len(w.entries) {
		label = m.tr("workspace.deselectAll")
	}
	m.node("ws-select-all").SetText(label)
	m.node("ws-batch-delete").SetText(m.tr("workspace.deleteCount", len(w.marked)))
}

func (m *Mod) renderWorkspaceMark(i int) {
	w := m.workspace
	suffix := strconv.Itoa(i)
	row := m.node("ws-row-" + suffix)
	entry := m.node("ws-entry-" + suffix)
	more := m.node("ws-more-" + suffix)
	icon := m.node("ws-mark-" + suffix)
	name := w.entries[i].Name()
	if w.marked == nil {
		icon.SetAttribute("src", iconPrefix+"more")
		more.SetAttribute("aria-label", m.tr("workspace.optionsFor", name))
		more.SetAttribute("aria-controls", "ws-menu")
		more.SetAttribute("aria-expanded", "false")
		more.RemoveAttribute("aria-pressed")
		entry.RemoveAttribute("aria-pressed")
		row.RemoveAttribute("data-checked")
		return
	}
	_, checked := w.marked[name]
	src := "ws-unchecked"
	if checked {
		src = "ws-checked"
		row.SetAttribute("data-checked", "true")
	} else {
		row.RemoveAttribute("data-checked")
	}
	icon.SetAttribute("src", iconPrefix+src)
	more.RemoveAttribute("aria-controls")
	more.RemoveAttribute("aria-expanded")
	more.SetAttribute("aria-label", name)
	more.SetAttribute("aria-pressed", strconv.FormatBool(checked))
	entry.SetAttribute("aria-pressed", strconv.FormatBool(checked))
}

// Keep the filter and sort stable until selection ends. Select all includes
// matches beyond the current 80-row page but never non-matching siblings.
func (m *Mod) workspaceSelectionClick(id string) {
	w := m.workspace
	switch id {
	case "ws-back", "ws-batch-cancel":
		m.clearWorkspaceSelection()
	case "ws-load":
		m.appendWorkspaceEntries()
	case "ws-select-all":
		if len(w.marked) == len(w.entries) {
			m.clearWorkspaceSelection()
			return
		}
		for _, entry := range w.entries {
			w.marked[entry.Name()] = entry
		}
		m.renderWorkspaceMarks()
	case "ws-batch-delete":
		m.workspaceForm("delete")
	default:
		if i, ok := w.rowIndex(id); ok {
			m.toggleWorkspaceEntry(i)
		}
	}
}

func (w *workspaceView) markedEntries() []os.FileInfo {
	items := make([]os.FileInfo, 0, len(w.marked))
	for _, entry := range w.entries {
		if info := w.marked[entry.Name()]; info != nil {
			items = append(items, info)
		}
	}
	return items
}

func (m *Mod) renderDeleteConfirmation() {
	w := m.workspace
	items := []os.FileInfo{w.selected}
	if w.marked != nil {
		items = w.markedEntries()
	}
	list := m.node("ws-delete-items")
	list.Clear()
	template := m.template("tpl-ws-delete-item")
	hasFolder := false
	for _, item := range items {
		row := template.Clone()
		row.RemoveAttribute("id")
		row.SetHidden(false)
		icon := m.child(row, "ws-delete-icon")
		icon.RemoveAttribute("id")
		icon.SetAttribute("src", m.workspaceEntryIcon(item))
		kind := "attachment.file"
		if item.IsDir() {
			kind = "project.folder"
			hasFolder = true
		}
		icon.SetAttribute("alt", m.tr(kind))
		name := m.child(row, "ws-delete-name")
		name.RemoveAttribute("id")
		name.SetText(item.Name())
		list.Append(row)
	}
	m.node("ws-delete-title").SetText(m.count("workspace.confirmBatch", len(items)))
	warning := m.tr("workspace.irreversible")
	if hasFolder {
		if w.marked != nil {
			warning = m.tr("workspace.deleteContents")
		} else {
			warning = m.tr("workspace.emptyOnly")
		}
	}
	m.node("ws-delete-warning").SetText(warning)
}

func (m *Mod) deleteMarkedEntries() {
	w := m.workspace
	items, dir := w.markedEntries(), w.dir
	if len(items) == 0 || len(items) != len(w.marked) {
		m.workspaceError(appError("workspace.changed"))
		return
	}
	var removed int
	var failure error
	m.workspaceJob(func(root *os.Root) error {
		removed, failure = deleteWorkspaceEntries(root, dir, items)
		return nil
	}, func() {
		w.form = ""
		m.browseWorkspace(dir)
		if failure != nil {
			m.workspaceStatus(m.tr("workspace.batchFailed", removed, len(items), failure))
		} else {
			m.workspaceStatus(m.tr("workspace.batchDeleted", removed))
		}
	})
}

// Only a confirmed batch can remove non-empty folders. Pin the displayed
// directory and preflight every entry before starting any destructive work.
func deleteWorkspaceEntries(root *os.Root, dir string, items []os.FileInfo) (int, error) {
	rootFileCommit.Lock()
	defer rootFileCommit.Unlock()
	folder, err := root.OpenRoot(dir)
	if err != nil {
		return 0, err
	}
	defer folder.Close()
	check := func(info os.FileInfo) error {
		name := info.Name()
		if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." || workspaceTemporary(name) || (!info.IsDir() && !info.Mode().IsRegular()) {
			return appError("workspace.invalid")
		}
		current, err := folder.Lstat(name)
		if err != nil || !sameWorkspaceEntry(current, info) {
			return appError("workspace.changed")
		}
		return nil
	}
	for _, info := range items {
		if err := check(info); err != nil {
			return 0, err
		}
	}
	for i, info := range items {
		if err := check(info); err != nil {
			return i, err
		}
		if info.IsDir() {
			err = folder.RemoveAll(info.Name())
		} else {
			err = folder.Remove(info.Name())
		}
		if err != nil {
			return i, err
		}
	}
	return len(items), nil
}

func (w *workspaceView) handlesBack() bool {
	return w != nil && (w.marked != nil || w.web != nil && !w.raw && w.form == "")
}
