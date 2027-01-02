package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	htmlui "github.com/onix-engine/onix/ui/html"
)

func projectHarness(t *testing.T) *Mod {
	t.Helper()
	m, _ := newStreamingChat(t)
	m.active.cancel = nil
	m.active.Messages = nil
	content := m.context.Content()
	surface := content.Mut[htmlui.Surface](content.Root())
	surface.Width, surface.Height = 420, 900
	m.renderTranscript()
	m.setPanel(true)
	return m
}

func projectMarkup(t *testing.T, m *Mod, id string) string {
	t.Helper()
	content := m.context.Content()
	if err := content.SyncHTML(); err != nil {
		t.Fatal(err)
	}
	node, ok := content.HTMLNode(content.Root(), id)
	if !ok {
		t.Fatal("missing", id)
	}
	markup, err := node.Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return markup
}

func newTestProject(t *testing.T, m *Mod, name string) string {
	t.Helper()
	previous := m.settings.ActiveProject
	m.onClick("project-switch")
	m.onClick("project-create")
	m.setFormField("project-name", name)
	m.onClick("project-save")
	id := m.settings.ActiveProject
	p, ok := m.settings.project(id)
	if !ok || id == previous || p.Name != name || m.active.project != id {
		t.Fatal(id, p, projectMarkup(t, m, "project-status"))
	}
	return id
}

func TestProjectLegacyCover(t *testing.T) {
	s := &store{path: filepath.Join(t.TempDir(), "settings.json")}
	legacy := `{"activeProject":"Island","projects":[{"id":"Island","name":"海岛","cover":"sunset"},{"id":"Notes","name":"笔记","cover":"coast","archived":true}]}`
	if err := os.WriteFile(s.path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.save(s.load()); err != nil {
		t.Fatal(err)
	}
	saved := s.load()
	active, ok := saved.project(saved.ActiveProject)
	notes, found := saved.project("Notes")
	if !ok || active.ID != "Island" || active.Name != "海岛" || !found || !notes.Archived {
		t.Fatal(saved)
	}
	if data, err := os.ReadFile(s.path); err != nil || strings.Contains(string(data), `"cover"`) {
		t.Fatal("unexpected cover in saved settings", err)
	}
}

func TestProjectLifecycleAndHistoryCompatibility(t *testing.T) {
	m := projectHarness(t)
	m.active.Messages = []message{{Role: "user", Text: "旧聊天"}}
	m.recordTurn(m.active)
	old := m.active
	file := m.store.chatPath(old.id)
	before, err := os.ReadFile(file)
	if err != nil || strings.Contains(string(before), `"project"`) {
		t.Fatal(err, string(before))
	}
	m.setPanel(true)
	m.blank.draft = "original draft"
	id := newTestProject(t, m, "海岛漫游")
	if m.active.draft != "" || strings.Contains(projectMarkup(t, m, "history-list"), "旧聊天") {
		t.Fatal("default content leaked")
	}
	dir, err := m.workspaceDir()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(dir) != "海岛漫游" {
		t.Fatal("expected project name as folder", dir)
	}
	note := filepath.Join(dir, "note.md")
	if err := os.WriteFile(note, []byte("travel"), 0600); err != nil {
		t.Fatal(err)
	}
	m.active.Messages = []message{{Role: "user", Text: "项目聊天"}}
	m.recordTurn(m.active)
	chat := m.active
	m.setPanel(true)
	m.onClick("project-switch")
	m.onClick("project-edit-" + id)
	m.setFormField("project-name", "  ")
	m.onClick("project-save")
	if !m.projects.form || m.drawerPage != drawerProjects {
		t.Fatal("accepted empty name")
	}
	m.setFormField("project-name", "行程安排")
	m.onClick("project-save")
	saved := m.store.load()
	p, ok := saved.project(id)
	if !ok || p.Name != "行程安排" || saved.ActiveProject != id {
		t.Fatal(saved)
	}
	after, err := m.workspaceDir()
	if err != nil || after != filepath.Join(filepath.Dir(dir), "行程安排") {
		t.Fatal("folder did not follow project rename", err, after)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("old folder still exists", err)
	}
	note = filepath.Join(after, "note.md")
	tools := m.toolRuntime()
	defer tools.close()
	if _, err := tools.applyGitPatch(t.Context(), "diff --git a/added.md b/added.md\nnew file mode 100644\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(after, "added.md")); err != nil {
		t.Fatal("file tool did not write to renamed folder", err)
	}
	m.onClick("project-switch")
	m.onClick("project-edit-" + id)
	m.onClick("project-archive")
	if m.store.load().ActiveProject != "" || m.active.draft != "original draft" {
		t.Fatal("default draft missing")
	}
	if err := m.switchProject(id); err == nil {
		t.Fatal("entered archived project")
	}
	m.onClick("project-open-" + id)
	m.onClick("project-open-" + id)
	if m.settings.ActiveProject != id || !strings.Contains(projectMarkup(t, m, "history-list"), "项目聊天") {
		t.Fatal("restore failed")
	}
	if b, err := os.ReadFile(note); err != nil || string(b) != "travel" {
		t.Fatal("project file lost", err)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != string(before) {
		t.Fatal("rewrote legacy history")
	}
	reloaded, err := m.store.loadChat(chat.id, m.store.chatPath(chat.id))
	if err != nil || reloaded.project != id {
		t.Fatal("lost project metadata", err)
	}
	m.onClick("project-move-" + chat.id)
	m.onClick("project-open-")
	if strings.Contains(projectMarkup(t, m, "history-list"), "项目聊天") {
		t.Fatal("moved chat still listed")
	}
	reloaded, err = m.store.loadChat(chat.id, m.store.chatPath(chat.id))
	if err != nil || reloaded.project != "" {
		t.Fatal("move not persisted", err)
	}
	if err := m.archiveProject("", true); err == nil {
		t.Fatal("default project must stay available")
	}
}

func TestProjectLegacyFolderMigration(t *testing.T) {
	m := projectHarness(t)
	base, err := m.projectsBase()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, name string
		migrate  bool
	}{
		{"oldID", "学习 资料", true},
		{"unsafeID", "../outside", false},
		{"occupiedID", "occupied", false},
	} {
		t.Run(tc.id, func(t *testing.T) {
			m.settings.Projects = append(m.settings.Projects, Project{ID: tc.id, Name: tc.name})
			if err := m.store.save(m.settings); err != nil {
				t.Fatal(err)
			}
			old := filepath.Join(base, tc.id)
			if err := os.Mkdir(old, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(old, "note.md"), []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.name == "occupied" {
				if err := os.Mkdir(filepath.Join(base, tc.name), 0700); err != nil {
					t.Fatal(err)
				}
			}
			dir, err := m.projectDir(tc.id)
			if err != nil {
				t.Fatal(err)
			}
			m.settings = m.store.load()
			p, ok := m.settings.project(tc.id)
			if !ok || p.NamedFolder != tc.migrate || p.Name != tc.name {
				t.Fatal("unexpected persisted project", p)
			}
			if tc.migrate {
				if dir != filepath.Join(base, tc.name) {
					t.Fatal(dir)
				}
			} else {
				if dir != old {
					t.Fatal("unsafe migration", dir)
				}
				m.projects.editing = tc.id
				if err := m.saveProjectName("renamed-" + tc.id); err != nil {
					t.Fatal(err)
				}
				dir = filepath.Join(base, "renamed-"+tc.id)
			}
			if _, err := os.Lstat(old); !os.IsNotExist(err) {
				t.Fatal("old folder still exists", err)
			}
			m.settings = m.store.load()
			if got, err := m.projectDir(tc.id); err != nil || got != dir {
				t.Fatal(got, err)
			}
			if data, err := os.ReadFile(filepath.Join(dir, "note.md")); err != nil || string(data) != "original" {
				t.Fatal("missing original file", err)
			}
		})
	}
}

func TestProjectFolderConflictAndRollback(t *testing.T) {
	m := projectHarness(t)
	id := newTestProject(t, m, "Notes")
	dir, err := m.workspaceDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	occupied := filepath.Join(filepath.Dir(dir), "Taken")
	if err := os.Mkdir(occupied, 0700); err != nil {
		t.Fatal(err)
	}
	for _, edit := range []string{"", id} {
		m.projects.editing = edit
		if err := m.saveProjectName("Taken"); err == nil {
			t.Fatal("accepted existing directory")
		}
	}
	if entries, err := os.ReadDir(occupied); err != nil || len(entries) != 0 {
		t.Fatal("modified unrelated directory", err)
	}
	m.store.path = filepath.Join(m.store.path, "unwritable.json")
	for _, edit := range []string{id, ""} {
		m.projects.editing = edit
		if err := m.saveProjectName("New name"); err == nil {
			t.Fatal("expected settings failure")
		}
		if _, err := os.Lstat(filepath.Join(filepath.Dir(dir), "New name")); !os.IsNotExist(err) {
			t.Fatal("failed save left a directory", err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "report.md")); err != nil || string(data) != "keep" {
		t.Fatal("rollback lost project file", err)
	}
	if p, ok := m.settings.project(id); !ok || p.Name != "Notes" || m.settings.ActiveProject != id {
		t.Fatal("failed save changed settings", p)
	}
}

func TestProjectWorkspaceIsolationAndCopy(t *testing.T) {
	m := projectHarness(t)
	legacy, err := m.workspaceDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../unsafe", "a/b", "a\\b", "."} {
		if _, err := m.projectDir(bad); err == nil {
			t.Fatalf("invalid project ID %q", bad)
		}
	}
	first := newTestProject(t, m, "A")
	dir, err := m.workspaceDir()
	if err != nil {
		t.Fatal(err)
	}
	oldRuntime := m.toolRuntime()
	defer oldRuntime.close()
	name := "report.md"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("first project"), 0600); err != nil {
		t.Fatal(err)
	}
	second := newTestProject(t, m, "B")
	dir2, err := m.workspaceDir()
	if err != nil || dir == dir2 || dir2 == legacy {
		t.Fatal(dir2, err)
	}
	current := m.toolRuntime()
	defer current.close()
	if oldRuntime.fileRoots[0] != dir || current.fileRoots[0] != dir2 {
		t.Fatal("tool root changed mid-turn")
	}
	if _, _, err := resolveFilePath(current.fileRoots, filepath.Join(dir, name)); err == nil {
		t.Fatal("file outside project was reachable")
	}
	m.onClick("project-switch")
	m.onClick("project-open-" + first)
	m.onClick("open-workspace")
	m.filterWorkspace("absent")
	if len(m.workspace.entries) != 0 {
		t.Fatal("filter failed")
	}
	m.filterWorkspace("REPORT")
	if len(m.workspace.entries) != 1 {
		t.Fatal("missing file")
	}
	m.onClick("ws-view")
	if !m.store.load().WorkspaceList {
		t.Fatal("lost list preference")
	}
	m.onClick("ws-view")
	m.onClick("ws-order")
	copyFile := func() {
		t.Helper()
		m.onClick("ws-more-0")
		m.onClick("ws-project-copy")
		m.onClick("project-open-" + second)
		select {
		case result := <-m.results:
			m.applyResult(result)
		case <-time.After(3 * time.Second):
			t.Fatal("copy timeout")
		}
	}
	copyFile()
	for _, root := range []string{dir, dir2} {
		if data, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(data) != "first project" {
			t.Fatal("copy failed", root, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir2, name), []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}
	copyFile()
	if data, err := os.ReadFile(filepath.Join(dir2, name)); err != nil || string(data) != "keep me" {
		t.Fatal("overwriting destination", err)
	}
}

func TestProjectsRunningReplyAndAttachment(t *testing.T) {
	m := projectHarness(t)
	id := newTestProject(t, m, "Work")
	c := m.active
	c.Messages = []message{{Role: "user", Text: "check", Files: []attachment{{Name: "notes.txt", Data: []byte("hello attachment")}}}}
	m.recordTurn(c)
	c.cancel = func() {}
	m.projects.editing = id
	if err := m.saveProjectName("Busy"); err == nil {
		t.Fatal("renamed a workspace during a reply")
	}
	if err := m.archiveProject(id, true); err == nil {
		t.Fatal("archived running chat")
	}
	if err := m.moveConversation(c, ""); err == nil {
		t.Fatal("moved running chat")
	}
	c.cancel = nil
	m.renderHistory()
	m.onClick("project-link-" + c.id)
	if m.workspace == nil || !strings.Contains(projectMarkup(t, m, "ws-text"), "hello attachment") {
		t.Fatal("missing attachment")
	}
	m.onClick("ws-back")
	if m.drawerPage != drawerHistory {
		t.Fatal("attachment must return to history")
	}
	if err := m.switchProject(""); err != nil {
		t.Fatal(err)
	}
	requestedReply = c.id
	t.Cleanup(func() { requestedReply = "" })
	m.openRequestedReply()
	if m.active != c || m.settings.ActiveProject != id {
		t.Fatal("notification opened the wrong project")
	}
}

func TestProjectFailedSaveKeepsState(t *testing.T) {
	m := projectHarness(t)
	newTestProject(t, m, "工作")
	before := m.settings.ActiveProject
	m.projects.editing = ""
	for _, name := range []string{"工作", "Default project", "默认项目", strings.Repeat("长", 41), ".", "..", "../other", "a/b", `a\b`, "x:y", "bad.", "a\x00b"} {
		if err := m.saveProjectName(name); err == nil {
			t.Fatal("accepted invalid or duplicate project", name)
		}
	}
	m.store.path = filepath.Join(m.store.path, "unwritable.json")
	if err := m.switchProject(""); err == nil || m.settings.ActiveProject != before || m.active.project != before {
		t.Fatal("failed settings commit switched projects")
	}
}

func TestWorkspaceTileSummary(t *testing.T) {
	if text, _ := tileExcerpt("index.HTML", "<title>Plan &amp; notes</title><script>hidden</script>"); text != "Plan & notes" {
		t.Fatal(text)
	}
	if _, colors := tileExcerpt("style.css", "color:#112233; background:#ABBACC; border:#abbacc;"); len(colors) != 2 || colors[1] != "#abbacc" {
		t.Fatal(colors)
	}
}

func TestProjectGridRejectsLateThumbnail(t *testing.T) {
	m := projectHarness(t)
	root, err := m.workspaceDir()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "test.md"), []byte("original content"), 0600); err != nil {
		t.Fatal(err)
	}
	m.openWorkspace()
	m.startWorkspaceTiles()
	select {
	case result := <-m.results:
		m.filterWorkspace("no match")
		m.applyResult(result)
		if strings.Contains(projectMarkup(t, m, "ws-list"), "original content") {
			t.Fatal("late tile on another view")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("thumbnail timeout")
	}
}
