package chat

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func selectionWorkspace(t *testing.T, dir string, list bool) *Mod {
	t.Helper()
	m, _ := newStreamingChat(t)
	content := m.context.Content()
	surface := content.Mut[htmlui.Surface](content.Root())
	surface.Width, surface.Height = 420, 900
	m.settings.FileRoots = []string{dir}
	m.settings.WorkspaceList = list
	m.openWorkspace()
	return m
}

func pressWorkspaceRow(t *testing.T, m *Mod, id string) {
	t.Helper()
	m.handle(module.Input{HTMLID: id, Event: scene.InputEvent{Kind: scene.InputEventPress}})
	if m.workspace.press == nil {
		t.Fatal("press not tracked", id)
	}
	m.workspace.press.deadline = time.Now().Add(-time.Millisecond)
	m.updateWorkspacePress()
	m.handle(module.Input{HTMLID: id, Event: scene.InputEvent{Kind: scene.InputEventRelease}})
	m.onClick(id)
}

func deleteConfirmationMarkup(t *testing.T, m *Mod) string {
	t.Helper()
	content := m.context.Content()
	n, ok := content.HTMLNode(content.Root(), "ws-question")
	if !ok {
		t.Fatal("missing deletion confirmation")
	}
	markup, err := n.Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return markup
}

func TestWorkspaceMixedSelection(t *testing.T) {
	for _, list := range []bool{false, true} {
		t.Run(fmt.Sprintf("list=%t", list), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, "docs", "sub"), 0700); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"docs/sub/one", "a.txt", "b.txt"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
					t.Fatal(err)
				}
			}
			m := selectionWorkspace(t, dir, list)
			w := m.workspace
			pressWorkspaceRow(t, m, "ws-entry-0")
			if len(w.marked) != 1 || w.dir != "." || w.marked["docs"] == nil || !w.handlesBack() {
				t.Fatal("release opened or deselected the folder")
			}
			m.onClick("ws-entry-1")
			m.onClick("ws-more-2")
			if w.menuTrigger != "" || len(w.marked) != 3 || w.preview != nil {
				t.Fatal("selection opened a preview/menu")
			}
			m.onClick("ws-entry-2")
			m.onClick("ws-batch-delete")
			question := deleteConfirmationMarkup(t, m)
			if w.form != "delete" || !strings.Contains(question, "docs") || !strings.Contains(question, "icon://folder") || !strings.Contains(question, "icon://file") || strings.Count(question, `role="listitem"`) != 2 || strings.Contains(question, "•") || !strings.Contains(question, "a.txt") || strings.Contains(question, "b.txt") || !strings.Contains(question, m.tr("workspace.deleteContents")) {
				t.Fatal(question)
			}
			m.onClick("ws-cancel")
			if len(w.marked) != 2 || w.form != "" {
				t.Fatal("confirmation cancel lost selections")
			}
			if _, err := os.Stat(filepath.Join(dir, "docs/sub/one")); err != nil {
				t.Fatal(err)
			}
			m.onClick("ws-batch-delete")
			m.onClick("ws-confirm")
			timeout := time.After(4 * time.Second)
			for w.busy {
				select {
				case result := <-m.results:
					m.applyResult(result)
				case <-timeout:
					t.Fatal("deletion timed out")
				}
			}
			if w.marked != nil || w.handlesBack() || len(w.entries) != 1 || w.entries[0].Name() != "b.txt" {
				t.Fatal("failed to refresh after deleting mixed items")
			}
			for _, name := range []string{"docs", "a.txt"} {
				if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
					t.Fatal("not removed", name, err)
				}
			}
		})
	}
}

func TestWorkspacePressAndFilter(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 82; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("item%03d.log", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "keep.md"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	m := selectionWorkspace(t, dir, true)
	w := m.workspace
	m.filterWorkspace(".log")
	send := func(kind scene.InputEventKind, y float32) {
		m.handle(module.Input{HTMLID: "ws-entry-0", Event: scene.InputEvent{Kind: kind, Y: y}})
	}
	send(scene.InputEventPress, 0)
	send(scene.InputEventMove, 30)
	send(scene.InputEventRelease, 30)
	m.onClick("ws-entry-0")
	if w.press != nil || w.marked != nil || w.busy {
		t.Fatal("scroll triggered long press or click")
	}
	send(scene.InputEventPress, 0)
	send(scene.InputEventCancel, 0)
	if w.press != nil {
		t.Fatal("cancelled press still pending")
	}
	pressWorkspaceRow(t, m, "ws-entry-0")
	m.onClick("ws-select-all")
	if w.shown != 80 || len(w.marked) != 82 || w.marked["keep.md"] != nil {
		t.Fatal("select all did not respect filter and paging")
	}
	m.filterWorkspace("")
	m.onClick("ws-load")
	content := m.context.Content()
	node, _ := content.HTMLNode(content.Root(), "ws-entry-81")
	if checked, _ := node.Attribute("aria-pressed"); checked != "true" || len(w.entries) != 82 {
		t.Fatal("new page lost selection", checked)
	}
	m.workspaceBack()
	if w.marked != nil || m.drawerPage != drawerWorkspace || w.query != ".log" {
		t.Fatal("back left workspace or changed filter")
	}
	pressWorkspaceRow(t, m, "ws-entry-1")
	m.onClick("ws-select-all")
	m.onClick("ws-select-all")
	if w.marked != nil {
		t.Fatal("deselect all failed")
	}
}

func TestWorkspaceBatchPreflight(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"a", "b"} {
		if err := root.WriteFile(name, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := listWorkspace(dir, ".")
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Rename("b", "old"); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("b", []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if removed, err := deleteWorkspaceEntries(root, ".", entries); err == nil || removed != 0 {
		t.Fatal("ignored replacement", removed, err)
	}
	for _, name := range []string{"a", "b", "old"} {
		if _, err := root.Stat(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := root.Mkdir("folder", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../a", filepath.Join(dir, "folder", "link")); err != nil {
		t.Skip(err)
	}
	folder, err := root.Stat("folder")
	if err != nil {
		t.Fatal(err)
	}
	if removed, err := deleteWorkspaceEntries(root, ".", []os.FileInfo{folder}); removed != 1 || err != nil {
		t.Fatal(removed, err)
	}
	if _, err := root.Stat("a"); err != nil {
		t.Fatal("followed sibling symlink", err)
	}
}

func TestWorkspaceDeleteIcons(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "files"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a & b.md", "b.png", "c.pdf"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := selectionWorkspace(t, dir, true)
	for i, glyph := range []string{"folder", "model-text", "model-image", "model-pdf"} {
		m.onClick(fmt.Sprintf("ws-more-%d", i))
		m.onClick("ws-delete")
		question := deleteConfirmationMarkup(t, m)
		if !strings.Contains(question, "icon://"+glyph) || strings.Count(question, `role="listitem"`) != 1 || strings.Contains(question, m.tr("workspace.deleteContents")) || (i == 0) != strings.Contains(question, m.tr("workspace.emptyOnly")) {
			t.Fatal(question)
		}
		if i == 1 && !strings.Contains(question, "a &amp; b.md") {
			t.Fatal(question)
		}
		m.onClick("ws-cancel")
	}
}
