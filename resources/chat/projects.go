package chat

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The empty ID is the original workspace. Chats always refer to the stable ID.
type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Archived    bool   `json:"archived,omitempty"`
	NamedFolder bool   `json:"namedFolder,omitempty"`
}

type projectUI struct {
	blanks   map[string]*conversation
	editing  string
	form     bool
	moving   *conversation
	copying  *projectCopy
	previous drawerPage
	reversed bool
}

type projectCopy struct {
	root, source string
	info         os.FileInfo
}

func (s Settings) project(id string) (Project, bool) {
	if id == "" {
		return Project{Name: s.Language.text("project.default")}, true
	}
	for _, p := range s.Projects {
		if p.ID == id && validReplyID(id) {
			return p, true
		}
	}
	return Project{}, false
}

// A project name must be a single portable directory component.
func validProjectName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && utf8.ValidString(name) &&
		utf8.RuneCountInString(name) <= 40 && strings.IndexFunc(name, unicode.IsControl) < 0 &&
		!strings.ContainsAny(name, `/\:*?"<>|`) && !strings.HasSuffix(name, ".") && filepath.IsLocal(name)
}

// Keep the old ID namespace reserved until all legacy directories have moved.
func (s Settings) checkProjectName(id, name string) error {
	if !validProjectName(name) {
		return appError("project.invalid")
	}
	if strings.EqualFold(name, chinese.text("project.default")) || strings.EqualFold(name, english.text("project.default")) {
		return appError("project.duplicate")
	}
	for _, p := range s.Projects {
		if p.ID != id && (strings.EqualFold(name, p.Name) || !p.NamedFolder && strings.EqualFold(name, p.ID)) {
			return appError("project.duplicate")
		}
	}
	return nil
}

func ensureProjectDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return appError("workspace.invalid")
	}
	return nil
}

// Keep project directories outside the legacy tool root.
func (m *Mod) projectsBase() (string, error) {
	if m.loadingDir || m.store == nil || !filepath.IsAbs(m.store.path) {
		return "", appError("workspace.invalid")
	}
	base := filepath.Join(filepath.Dir(m.store.path), "projects")
	if runtime.GOOS != "android" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, "Documents", "Oneach Projects")
	}
	return base, ensureProjectDir(base)
}

func (s Settings) currentProjectDir(base string, p Project) (string, error) {
	name := p.ID
	if p.NamedFolder {
		if err := s.checkProjectName(p.ID, p.Name); err != nil {
			return "", err
		}
		name = p.Name
	}
	dir := filepath.Join(base, name)
	return dir, ensureProjectDir(dir)
}

func (m *Mod) projectDir(id string) (string, error) {
	if id == "" {
		return m.defaultWorkspaceDir()
	}
	p, ok := m.settings.project(id)
	if !ok {
		return "", appError("project.unavailable")
	}
	base, err := m.projectsBase()
	if err != nil {
		return "", err
	}
	current, err := m.settings.currentProjectDir(base, p)
	if err != nil || p.NamedFolder {
		return current, err
	}

	// Legacy names could contain path separators. Keep using the ID folder
	// until a safe name is available, without adopting an unrelated directory.
	if m.settings.checkProjectName(id, p.Name) != nil || m.projectRunning(id) {
		return current, nil
	}
	dir := filepath.Join(base, p.Name)
	if err := m.renameProjectFolder(id, current, dir); err != nil {
		if errors.Is(err, os.ErrExist) {
			return current, nil
		}
		return "", err
	}
	return dir, nil
}

// Publish the new name only after both the directory and settings have moved.
func (m *Mod) renameProjectFolder(id, from, to string) error {
	next := m.settings
	next.Projects = slices.Clone(next.Projects)
	for i, p := range next.Projects {
		if p.ID == id {
			next.Projects[i].Name = filepath.Base(to)
			next.Projects[i].NamedFolder = true
			break
		}
	}
	if from != to {
		if dest, err := os.Lstat(to); err == nil {
			// A case-only rename can address the same directory on macOS.
			src, err := os.Lstat(from)
			if err != nil || !os.SameFile(src, dest) {
				return os.ErrExist
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Rename(from, to); err != nil {
			return err
		}
	}
	if err := m.store.save(next); err != nil {
		if from != to {
			return errors.Join(err, os.Rename(to, from))
		}
		return err
	}
	m.settings = next
	return nil
}

func (m *Mod) projectRunning(id string) bool {
	return slices.ContainsFunc(m.chats, func(c *conversation) bool {
		return c.project == id && c.cancel != nil
	})
}

func (m *Mod) hasOtherProject() bool {
	if m.settings.ActiveProject != "" {
		return true
	}
	return slices.ContainsFunc(m.settings.Projects, func(p Project) bool { return !p.Archived })
}

func (m *Mod) projectCount(id string) int {
	n := 0
	for _, c := range m.chats {
		if c.project == id {
			n++
		}
	}
	return n
}

func (m *Mod) renderProjectTitle() {
	p, _ := m.settings.project(m.settings.ActiveProject)
	m.node("project-title").SetText(p.Name)
	m.node("project-switch").SetAttribute("aria-label", m.tr("project.switch", p.Name))
	m.node("toolbar-project").SetText(p.Name)
	m.node("toolbar-project").SetHidden(p.ID == "" && len(m.settings.Projects) == 0)
}

func (m *Mod) renderProjectHeader() {
	m.renderProjectTitle()
	ws := m.drawerPage == drawerWorkspace
	files := 0
	if ws && m.workspace != nil && m.workspace.dir == "." {
		files = len(m.workspace.allEntries)
	} else if !m.loadingDir {
		if root, err := m.workspaceDir(); err == nil {
			if entries, err := os.ReadDir(root); err == nil {
				for _, entry := range entries {
					if (entry.IsDir() || entry.Type().IsRegular()) && !workspaceTemporary(entry.Name()) {
						files++
					}
				}
			}
		}
	}
	m.node("project-chat-count").SetText(strconv.Itoa(m.projectCount(m.settings.ActiveProject)))
	m.node("project-file-count").SetText(strconv.Itoa(files))
	m.node("project-chats").SetAttribute("aria-pressed", strconv.FormatBool(!ws))
	m.node("open-workspace").SetAttribute("aria-pressed", strconv.FormatBool(ws))
}

func (m *Mod) projectStatus(err error) {
	status := m.node("project-status")
	status.SetHidden(err == nil)
	if err != nil {
		status.SetText(m.settings.Language.errorText(err))
	}
}

// Commit before changing the displayed project. A failed write must not
// silently move the composer or its pending attachments to another directory.
func (m *Mod) saveProjects(settings Settings) error {
	if err := m.store.save(settings); err != nil {
		return err
	}
	old := m.settings.ActiveProject
	m.settings = settings
	if old != settings.ActiveProject {
		if m.projects.blanks == nil {
			m.projects.blanks = make(map[string]*conversation)
		}
		m.projects.blanks[old] = m.blank
		m.blank = m.projects.blanks[settings.ActiveProject]
		if m.blank == nil {
			m.blank = &conversation{project: settings.ActiveProject}
		}
		m.historyQuery = ""
		m.setFormField("history-search", "")
		m.resetListScroll("history-scroll")
		m.showChat(m.blank)
	}
	m.renderProjectTitle()
	return nil
}

func (m *Mod) switchProject(id string) error {
	p, ok := m.settings.project(id)
	if !ok || p.Archived {
		return appError("project.unavailable")
	}
	if m.settings.ActiveProject == id {
		return nil
	}
	if _, err := m.projectDir(id); err != nil {
		return err
	}
	next := m.settings
	next.ActiveProject = id
	return m.saveProjects(next)
}

func (m *Mod) saveProjectName(value string) error {
	name := strings.TrimSpace(value)
	edit := m.projects.editing
	if err := m.settings.checkProjectName(edit, name); err != nil {
		return err
	}
	base, err := m.projectsBase()
	if err != nil {
		return err
	}
	dir := filepath.Join(base, name)
	if edit != "" {
		p, ok := m.settings.project(edit)
		if !ok {
			return appError("project.unavailable")
		}
		if m.projectRunning(edit) {
			return appError("project.running")
		}
		from, err := m.settings.currentProjectDir(base, p)
		if err != nil {
			return err
		}
		if err := m.renameProjectFolder(edit, from, dir); err != nil {
			if errors.Is(err, os.ErrExist) {
				return appError("workspace.exists")
			}
			return err
		}
		m.renderProjectTitle()
		return nil
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return appError("workspace.exists")
		}
		return err
	}
	next := m.settings
	next.ActiveProject = rand.Text()
	next.Projects = append(slices.Clone(next.Projects), Project{ID: next.ActiveProject, Name: name, NamedFolder: true})
	if err := m.saveProjects(next); err != nil {
		return errors.Join(err, os.Remove(dir))
	}
	return nil
}

func (m *Mod) archiveProject(id string, archive bool) error {
	if id == "" {
		return appError("project.unavailable")
	}
	next := m.settings
	next.Projects = slices.Clone(next.Projects)
	for i, p := range next.Projects {
		if p.ID != id {
			continue
		}
		if archive {
			if m.projectRunning(id) {
				return appError("project.running")
			}
			if next.ActiveProject == id {
				next.ActiveProject = ""
			}
		}
		next.Projects[i].Archived = archive
		return m.saveProjects(next)
	}
	return appError("project.unavailable")
}

func (m *Mod) moveConversation(c *conversation, id string) error {
	p, ok := m.settings.project(id)
	if c == nil || c.deleted || c.id == "" || c.project != m.settings.ActiveProject || !ok || p.Archived {
		return appError("project.unavailable")
	}
	if c.cancel != nil {
		return appError("project.running")
	}
	old := c.project
	c.project = id
	if err := m.store.saveChat(c); err != nil {
		c.project = old
		return err
	}
	if m.active == c {
		m.showChat(m.blank)
	}
	return nil
}

func (m *Mod) projectManager(move *conversation, copyFile *projectCopy) {
	m.projects.previous = m.drawerPage
	m.projects.moving = move
	m.projects.copying = copyFile
	m.setDrawerPage(drawerProjects)
	m.renderProjects()
}

func (m *Mod) renderProjects() {
	m.projectStatus(nil)
	m.node("project-form").SetHidden(true)
	m.node("project-list").SetHidden(false)
	m.node("project-create").SetHidden(false)
	m.node("project-save").SetHidden(true)
	m.node("project-archive").SetHidden(true)
	m.node("project-heading").SetText(m.tr("project.manage"))
	list := m.node("project-list")
	list.Clear()
	m.resetListScroll("project-scroll")
	choosing := m.projects.moving != nil || m.projects.copying != nil
	hint := m.tr("project.hint")
	if choosing {
		m.node("project-heading").SetText(m.tr("project.move"))
		hint = m.tr("project.moveHint")
		if m.projects.copying != nil {
			m.node("project-heading").SetText(m.tr("project.copy"))
			hint = m.tr("project.copyHint", m.projects.copying.info.Name())
		}
		m.node("project-create").SetHidden(true)
	}
	m.node("project-hint").SetText(hint)
	defaultProject, _ := m.settings.project("")
	all := append([]Project{defaultProject}, m.settings.Projects...)
	for _, archived := range []bool{false, true} {
		for _, p := range all {
			if p.Archived != archived || choosing && (archived || p.ID == m.settings.ActiveProject) {
				continue
			}
			row := m.template("tpl-project").Clone()
			row.RemoveAttribute("id")
			row.SetHidden(false)
			name := m.child(row, "project-item-name")
			name.RemoveAttribute("id")
			name.SetText(p.Name)
			meta := m.child(row, "project-item-meta")
			meta.RemoveAttribute("id")
			detail := m.count("project.chats", m.projectCount(p.ID))
			if archived {
				detail = m.tr("project.archived") + "  ·  " + detail
			}
			meta.SetText(detail)
			open := m.child(row, "project-open")
			open.SetAttribute("id", "project-open-"+p.ID)
			open.SetAttribute("aria-label", p.Name)
			active := m.settings.ActiveProject == p.ID
			open.SetAttribute("aria-current", strconv.FormatBool(active))
			if active {
				row.SetAttribute("class", "project-row selected-project")
			}
			edit := m.child(row, "project-edit")
			edit.SetAttribute("id", "project-edit-"+p.ID)
			edit.SetAttribute("aria-label", m.tr("project.editNamed", p.Name))
			edit.SetHidden(p.ID == "" || choosing || archived)
			action := m.child(row, "project-item-action")
			action.RemoveAttribute("id")
			if archived {
				action.SetText(m.tr("project.restore"))
			} else if active {
				action.SetText(m.tr("project.current"))
			} else {
				action.SetHidden(true)
			}
			list.Append(row)
		}
	}
	if choosing && !slices.ContainsFunc(all, func(p Project) bool { return !p.Archived && p.ID != m.settings.ActiveProject }) {
		m.node("project-hint").SetText(m.tr("project.needTarget"))
	}
}

func (m *Mod) projectForm(id string) {
	p, ok := m.settings.project(id)
	if !ok || p.Archived {
		return
	}
	m.projectStatus(nil)
	m.projects.editing = id
	creating := id == ""
	m.node("project-form").SetHidden(false)
	m.node("project-list").SetHidden(true)
	m.node("project-create").SetHidden(true)
	m.node("project-save").SetHidden(false)
	m.node("project-archive").SetHidden(creating)
	m.node("project-hint").SetText(m.tr("project.editHint"))
	m.node("project-heading").SetText(m.tr("project.edit"))
	if creating {
		p.Name = ""
		m.node("project-hint").SetText(m.tr("project.newHint"))
		m.node("project-heading").SetText(m.tr("project.new"))
	}
	m.resetListScroll("project-scroll")
	if err := m.context.Content().SyncHTML(); err != nil {
		m.projectStatus(err)
		return
	}
	m.setFormField("project-name", p.Name)
}

func (m *Mod) leaveProjects() {
	prev := m.projects.previous
	if prev == drawerWorkspace {
		m.openWorkspace()
	} else {
		m.setDrawerPage(drawerHistory)
	}
}

func (m *Mod) projectClick(id string) {
	if m.loadingDir || m.workspace != nil && (m.workspace.busy || m.workspace.menuTrigger != "") {
		return
	}
	switch id {
	case "project-switch", "toolbar-project":
		if m.drawerPage == drawerClosed {
			m.setDrawerPage(drawerHistory)
		}
		m.projectManager(nil, nil)
		return
	case "project-chats":
		if m.drawerPage == drawerWorkspace {
			m.setDrawerPage(drawerHistory)
		}
		return
	case "project-new-chat":
		m.openChat(m.blank)
		return
	case "project-order":
		m.projects.reversed = !m.projects.reversed
		m.resetListScroll("history-scroll")
		m.renderHistory()
		return
	}
	if m.drawerPage == drawerHistory {
		for _, c := range m.chats {
			if c.project != m.settings.ActiveProject {
				continue
			}
			if id == "project-move-"+c.id {
				m.projectManager(c, nil)
				return
			}
			if id == "project-link-"+c.id {
				m.openHistoryFile(c)
				return
			}
		}
	}
	if m.drawerPage != drawerProjects {
		return
	}
	var err error
	switch id {
	case "project-back":
		if m.projects.form {
			m.projects.form = false
			m.renderProjects()
		} else {
			m.leaveProjects()
		}
		return
	case "project-create":
		m.projects.form = true
		m.projectForm("")
		return
	case "project-save":
		if !m.projects.form {
			return
		}
		err = m.saveProjectName(m.controlValue("project-name"))
		if err == nil {
			m.projects.form = false
			m.leaveProjects()
			return
		}
	case "project-archive":
		if !m.projects.form {
			return
		}
		err = m.archiveProject(m.projects.editing, true)
		if err == nil {
			m.projects.form = false
			m.renderProjects()
			return
		}
	default:
		if key, ok := strings.CutPrefix(id, "project-edit-"); ok {
			if key != "" {
				m.projects.form = true
				m.projectForm(key)
			}
			return
		}
		key, ok := strings.CutPrefix(id, "project-open-")
		if !ok {
			return
		}
		p, ok := m.settings.project(key)
		if !ok {
			return
		}
		switch {
		case p.Archived:
			err = m.archiveProject(key, false)
			if err == nil {
				m.renderProjects()
				return
			}
		case m.projects.moving != nil:
			err = m.moveConversation(m.projects.moving, key)
		case m.projects.copying != nil:
			m.copyToProject(key)
			return
		default:
			err = m.switchProject(key)
		}
		if err == nil {
			m.leaveProjects()
			return
		}
	}
	m.projectStatus(err)
}

// Import a snapshot without overwriting a file with the same name.
func (m *Mod) copyToProject(id string) {
	src := m.projects.copying
	target, err := m.projectDir(id)
	if err != nil {
		m.projectStatus(err)
		return
	}
	m.leaveProjects()
	w := m.workspace
	if w == nil {
		return
	}
	name := src.info.Name()
	if src.root != w.root {
		m.workspaceError(appError("workspace.changed"))
		return
	}
	m.workspaceJob(func(from *os.Root) error {
		info, err := from.Lstat(src.source)
		if err != nil {
			return err
		}
		if !sameWorkspaceEntry(info, src.info) {
			return appError("workspace.changed")
		}
		to, err := os.OpenRoot(target)
		if err != nil {
			return err
		}
		defer to.Close()
		return copyWorkspaceFile(from, to, src.source, name)
	}, func() {
		p, _ := m.settings.project(id)
		m.workspaceStatus(m.tr("project.copied", p.Name))
	})
}

func (m *Mod) projectPanel(list bool) {
	m.node("history-head").SetHidden(!list)
	if list {
		m.node("drawer").SetAttribute("class", "history-drawer")
		m.renderProjectHeader()
	} else {
		m.node("drawer").RemoveAttribute("class")
	}
	m.renderDrawerLabel()
}

func (m *Mod) sideDrawer() bool {
	w := m.workspace
	return m.drawerPage == drawerHistory || m.drawerPage == drawerWorkspace && w != nil && !w.fromChat && w.form == "" && w.preview == nil
}
