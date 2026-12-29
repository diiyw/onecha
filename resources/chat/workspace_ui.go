package chat

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/diiyw/oneach/resources/chat/host"
)

type workspaceView struct {
	root, dir             string
	fromChat, fromHistory bool
	allEntries            []os.FileInfo
	query                 string
	tiles                 *workspaceTiles
	attachment            *attachment
	entries               []os.FileInfo
	shown                 int
	selected              os.FileInfo
	marked                map[string]os.FileInfo
	press                 *workspacePress
	ignoreClick           string
	preview               *workspacePreview
	web                   *workspaceWebView
	canvas                imageCanvas
	raw, busy, fullscreen bool
	menuTrigger, form     string
	modified, nextCheck   time.Time
	zone                  host.TimeZone
}

func (m *Mod) openWorkspace() {
	m.setDrawerPage(drawerWorkspace)
	m.workspace = &workspaceView{dir: "."}
	m.browseWorkspace(".")
}

func (m *Mod) clearWorkspacePreview() {
	m.workspace.cancelPress()
	m.node("ws-delete-items").Clear()
	m.closeWorkspaceWebView()
	m.workspace.fullscreen = false
	m.workspace.preview = nil
	m.resetImageCanvas()
	m.node("ws-image").RemoveAttribute("src")
	m.images.forget("workspace")
	m.node("ws-text").SetText("")
	node := m.node("ws-markdown")
	node.Clear()
	delete(m.messageText, node)
	m.node("ws-editor").SetText("")
	m.setFormField("ws-editor", "")
}

func (m *Mod) workspaceStatus(text string) {
	status := m.node("ws-status")
	status.SetText(text)
	status.SetHidden(text == "")
}

func (m *Mod) workspaceError(err error) {
	m.workspaceStatus(m.settings.Language.errorText(err))
}

func (m *Mod) browseWorkspace(dir string) {
	w := m.workspace
	query := ""
	if w.dir == dir && w.form == "" && !w.fromChat {
		query = w.query
	}
	m.clearWorkspaceTiles()
	m.clearWorkspacePreview()
	*w = workspaceView{dir: dir, zone: host.SystemTimeZone()}
	m.node("ws-list").Clear()
	m.workspaceStatus("")
	m.setFormField("ws-search", query)
	root, err := m.workspaceDir()
	if err == nil {
		w.root = root
		if stat, e := os.Stat(filepath.Join(root, dir)); e == nil {
			w.modified = stat.ModTime()
		}
		w.allEntries, err = listWorkspace(root, dir)
	}
	m.renderWorkspace()
	m.node("ws-empty").SetHidden(err != nil || len(w.allEntries) > 0)
	m.node("ws-load").SetHidden(true)
	m.node("ws-reveal").SetHidden(err != nil || mobileHost() && (len(m.settings.FileRoots) > 0 && m.settings.ActiveProject == "" || runtime.GOOS == "android" && m.settings.ActiveProject != ""))
	p, _ := m.settings.project(m.settings.ActiveProject)
	path := p.Name
	if dir != "." {
		path += "  /  " + filepath.ToSlash(dir)
	}
	m.node("ws-path").SetText(path)
	m.node("ws-path").SetAttribute("title", filepath.Join(root, dir))
	if err != nil {
		m.workspaceError(err)
		return
	}
	m.filterWorkspace(query)
}

// Recheck the directory when returning from Files or receiving a tool result.
// Leave previews, confirmations and unsaved input alone.
func (m *Mod) refreshWorkspace() {
	w := m.workspace
	m.syncWorkspaceWebView()
	m.startWorkspaceTiles()
	if w.imageVisible() {
		m.updateImageCanvas()
	}
	if w == nil || w.busy || w.attachment != nil {
		return
	}
	m.updateWorkspacePress()
	if w.menuTrigger != "" {
		m.positionWorkspaceMenu()
	}
	now := time.Now()
	if now.Before(w.nextCheck) {
		return
	}
	w.nextCheck = now.Add(time.Second)
	if zone := host.SystemTimeZone(); zone != w.zone {
		w.zone = zone
		for i, entry := range w.entries[:w.shown] {
			if !m.settings.WorkspaceList {
				break
			}
			m.node("ws-meta-" + strconv.Itoa(i)).SetText(workspaceDetails(entry, zone))
		}
		if w.preview != nil {
			m.node("ws-info").SetText(workspaceDetails(w.preview.info, zone))
		}
	}
	if w.marked != nil || w.press != nil || w.menuTrigger != "" || w.fromChat || w.preview != nil || w.form != "" || w.root == "" {
		return
	}
	info, err := os.Stat(filepath.Join(w.root, w.dir))
	if err == nil && !info.ModTime().Equal(w.modified) {
		m.browseWorkspace(w.dir)
	}
}

func workspaceDetails(info os.FileInfo, zone host.TimeZone) string {
	date := zone.Local(info.ModTime()).Format("2006-01-02 15:04")
	if info.IsDir() {
		return date
	}
	size := float64(info.Size())
	unit := "B"
	for _, suffix := range []string{"KB", "MB", "GB", "TB"} {
		if size < 1024 {
			break
		}
		size /= 1024
		unit = suffix
	}
	digits := 0
	if unit != "B" && size < 100 {
		digits = 1
	}
	return fmt.Sprintf("%.*f %s  ·  %s", digits, size, unit, date)
}

func (m *Mod) workspaceEntryIcon(entry os.FileInfo) string {
	glyph := "file"
	if entry.IsDir() {
		glyph = "folder"
	} else {
		switch strings.ToLower(filepath.Ext(entry.Name())) {
		case ".jpg", ".jpeg", ".jpe", ".jfif", ".png", ".apng", ".gif", ".webp", ".svg", ".bmp", ".tif", ".tiff":
			glyph = "model-image"
		case ".md", ".markdown", ".mdown", ".htm", ".html":
			glyph = "model-text"
		case ".pdf":
			glyph = "model-pdf"
		}
		if glyph != "file" && m.settings.LightTheme {
			glyph += "-light"
		}
	}
	return iconPrefix + glyph
}

func (m *Mod) appendWorkspaceEntries() {
	w := m.workspace
	list := m.node("ws-list")
	limit := min(w.shown+80, len(w.entries))
	container := list
	for ; w.shown < limit; w.shown++ {
		entry := w.entries[w.shown]
		suffix := strconv.Itoa(w.shown)
		row := m.template("tpl-ws-row").Clone()
		row.SetAttribute("id", "ws-row-"+suffix)
		row.SetHidden(false)
		button := m.child(row, "ws-entry")
		button.SetAttribute("id", "ws-entry-"+suffix)
		button.SetAttribute("aria-label", entry.Name())
		m.child(row, "ws-mark").SetAttribute("id", "ws-mark-"+suffix)
		more := m.child(row, "ws-more")
		more.SetAttribute("id", "ws-more-"+suffix)
		more.SetAttribute("aria-label", m.tr("workspace.optionsFor", entry.Name()))
		name := m.child(row, "ws-filename")
		name.RemoveAttribute("id")
		name.SetText(entry.Name())
		details := m.child(row, "ws-meta")
		details.SetAttribute("id", "ws-meta-"+suffix)
		details.SetText(workspaceDetails(entry, w.zone))
		icon := m.child(row, "ws-icon")
		icon.SetAttribute("id", "ws-glyph-"+suffix)
		icon.SetAttribute("src", m.workspaceEntryIcon(entry))
		excerpt := m.child(row, "ws-excerpt")
		excerpt.SetAttribute("id", "ws-excerpt-"+suffix)
		if !m.settings.WorkspaceList {
			if w.shown%2 == 0 {
				container = m.template("tpl-ws-pair").Clone()
				container.RemoveAttribute("id")
				container.SetHidden(false)
				list.Append(container)
			}
			row.SetAttribute("class", "ws-row ws-tile "+tileStyle(entry))
			if !entry.IsDir() {
				ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(entry.Name()), "."))
				size, _, _ := strings.Cut(workspaceDetails(entry, w.zone), "  ·  ")
				if ext != "" {
					size = historyExcerpt(ext, 6) + "  ·  " + size
				}
				details.SetText(size)
			} else {
				details.SetText(m.tr("project.folder"))
			}
		}
		container.Append(row)
		if w.marked != nil {
			m.renderWorkspaceMark(w.shown)
		}
	}
	m.node("ws-load").SetHidden(limit == len(w.entries))
}

func (w *workspaceView) selectedMarkdown() bool {
	return !w.selected.IsDir() && markdownFile(w.selected.Name()) && (w.preview == nil || w.preview.pixels == nil)
}

func (w *workspaceView) selectedSVG() bool {
	return !w.selected.IsDir() && svgFile(w.selected.Name()) &&
		(w.preview == nil || w.preview.text != "" && w.preview.renderErr == nil)
}

func (m *Mod) renderWorkspace() {
	w := m.workspace
	form := w.form != ""
	preview := w.preview != nil && !form
	list := !preview && !form && !w.fromChat
	showHTML := preview && w.preview.html != "" && !w.raw
	w.fullscreen = w.fullscreen && showHTML
	m.projectPanel(list)
	if w.fullscreen {
		m.node("drawer").SetAttribute("class", "web-fullscreen")
	}
	m.node("ws-safe-area").SetHidden(!w.fullscreen)
	m.node("ws-fullscreen").SetHidden(!showHTML)
	if showHTML {
		icon, label := "expand", "workspace.fullscreen"
		if w.fullscreen {
			icon, label = "collapse", "workspace.exitFullscreen"
		}
		if m.settings.LightTheme {
			icon += "-light"
		}
		m.node("ws-fullscreen-icon").SetAttribute("src", iconPrefix+icon)
		m.node("ws-fullscreen").SetAttribute("aria-label", m.tr(label))
	}
	m.node("ws-view").SetHidden(!list)
	m.node("ws-title").SetHidden(list)
	m.node("ws-filter").SetHidden(!list)
	m.node("ws-order").SetHidden(!list)
	m.resetListScroll("ws-scroll")
	title := m.tr("workspace.title")
	if w.attachment != nil {
		title = w.attachment.Name
	} else if form {
		title = m.tr("workspace." + w.form)
	} else if preview {
		title = w.selected.Name()
	}
	m.node("ws-title").SetText(title)
	m.node("ws-refresh").SetHidden(!list)
	m.node("ws-options").SetHidden(!preview || w.attachment != nil || w.fullscreen)
	m.node("ws-info").SetHidden(w.attachment != nil || w.fullscreen)
	m.node("ws-footer").SetHidden(w.attachment != nil || w.fullscreen)
	m.node("ws-browser").SetHidden(!list)
	m.node("ws-preview").SetHidden(!preview)
	m.node("ws-form").SetHidden(!form)
	m.node("ws-tools").SetHidden(!list)
	m.node("ws-batch-tools").SetHidden(true)
	m.node("ws-select-all").SetHidden(true)
	if list {
		m.renderSelectionBar()
	}
	m.node("ws-file-tools").SetHidden(!preview || w.attachment != nil)
	m.node("ws-form-tools").SetHidden(!form)
	showImage := preview && w.preview.pixels != nil && !w.raw
	m.node("ws-html").SetHidden(!showHTML)
	m.node("ws-web-loading").SetHidden(!showHTML || w.web != nil && w.web.ready.Load())
	m.node("ws-canvas").SetHidden(!showImage)
	m.node("ws-zoom").SetHidden(!showImage)
	if showImage || showHTML {
		m.node("ws-scroll").SetAttribute("class", "settings-form-scroll fixed-view")
	} else {
		m.node("ws-scroll").SetAttribute("class", "settings-form-scroll")
	}
	m.resetImageCanvas()
	if preview {
		img := w.preview.pixels != nil
		md := w.attachment == nil && w.selectedMarkdown()
		svg := w.attachment == nil && w.selectedSVG()
		m.node("ws-image").SetHidden(!img || w.raw)
		m.node("ws-text").SetHidden(showHTML || (img || md) && !w.raw)
		m.node("ws-markdown").SetHidden(!md || w.raw)
		m.node("ws-toggle").SetHidden(!md && !svg && w.preview.html == "")
		m.node("ws-pdf").SetHidden(!md)
		m.node("ws-jpg").SetHidden(!svg)
		m.node("ws-edit").SetHidden(img && !svg)
		label := m.tr("workspace.source")
		if w.raw {
			label = m.tr("workspace.preview")
		}
		m.node("ws-toggle").SetText(label)
	}
	m.syncWorkspaceWebView()
}

func (m *Mod) openWorkspaceMenu(trigger string) {
	w := m.workspace
	m.stopImageGesture()
	w.menuTrigger = trigger
	m.node(trigger).SetAttribute("aria-expanded", "true")
	dir := w.selected.IsDir()
	m.node("ws-copy").SetHidden(dir)
	m.node("ws-project-copy").SetHidden(dir || !m.hasOtherProject())
	m.node("ws-menu-pdf").SetHidden(!w.selectedMarkdown())
	m.node("ws-menu-jpg").SetHidden(!w.selectedSVG())
	m.node("ws-download").SetHidden(dir || runtime.GOOS != "android")
	m.node("ws-export").SetHidden(dir)
	menu := m.node("ws-menu")
	if !mobileHost() && w.web != nil && !w.raw {
		menu.SetAttribute("data-docked", "")
	} else {
		menu.RemoveAttribute("data-docked")
	}
	menu.SetAttribute("aria-label", m.tr("workspace.optionsFor", w.selected.Name()))
	menu.SetHidden(false)
	m.node("ws-menu-scrim").SetHidden(false)
	// Measure the visible actions before choosing which side of the button fits.
	if err := m.context.Content().SyncHTML(); err != nil {
		m.closeWorkspaceMenu()
		m.workspaceError(err)
		return
	}
	m.positionWorkspaceMenu()
	m.syncWorkspaceWebView()
}

func (m *Mod) positionWorkspaceMenu() {
	trigger := m.workspace.menuTrigger
	anchor, ok := m.node(trigger).Bounds()
	if !ok {
		m.closeWorkspaceMenu()
		return
	}
	// Bounds are in layout coordinates. Only row buttons move with the list.
	if trigger != "ws-options" {
		if scroll := m.listScroll("ws-scroll"); scroll != nil {
			anchor.Y += scroll.Position.Y()
		}
	}
	menu := m.node("ws-menu")
	box, _ := menu.Bounds()
	panel, _ := m.node("panel").Bounds()
	top := anchor.Y - panel.Y + anchor.Height + 4
	if top+box.Height > panel.Height-8 {
		top = anchor.Y - panel.Y - box.Height - 4
	}
	top = max(8, min(top, panel.Height-box.Height-8))
	if box.Y != panel.Y+top {
		menu.SetAttribute("style", fmt.Sprintf("top:%.2fpx", top))
	}
}

func (m *Mod) closeWorkspaceMenu() {
	w := m.workspace
	if w.menuTrigger == "" {
		return
	}
	m.node(w.menuTrigger).SetAttribute("aria-expanded", "false")
	w.menuTrigger = ""
	m.node("ws-menu").SetHidden(true)
	m.node("ws-menu-scrim").SetHidden(true)
	m.syncWorkspaceWebView()
}

func (m *Mod) workspaceBack() {
	w := m.workspace
	if w.busy {
		return
	}
	if w.menuTrigger != "" {
		m.closeWorkspaceMenu()
		return
	}
	m.workspaceStatus("")
	switch {
	case w.fullscreen:
		w.fullscreen = false
	case w.form != "":
		if w.form == "delete" {
			m.node("ws-delete-items").Clear()
		}
		m.node("ws-editor").SetText("")
		m.setFormField("ws-editor", "")
		w.form = ""
	case w.marked != nil:
		m.clearWorkspaceSelection()
		return
	case w.fromHistory:
		m.setDrawerPage(drawerHistory)
		return
	case w.fromChat:
		m.setDrawerPage(drawerClosed)
		return
	case w.preview != nil:
		m.clearWorkspacePreview()
	case w.dir != ".":
		m.browseWorkspace(filepath.Dir(w.dir))
		return
	default:
		m.setDrawerPage(drawerHistory)
		return
	}
	m.renderWorkspace()
}

// Expensive I/O and decoding never touch the retained UI. A closed drawer
// invalidates its view, so late replies cannot change a subsequent session.
func (m *Mod) workspaceJob(run func(*os.Root) error, done func()) {
	w := m.workspace
	w.busy = true
	m.workspaceStatus(m.tr("workspace.working"))
	dir := w.root
	go func() {
		root, err := os.OpenRoot(dir)
		if err == nil {
			err = run(root)
			root.Close()
		}
		m.submit(workerResult{kind: "file", fileDone: func() {
			if m.workspace != w {
				return
			}
			w.busy = false
			if err != nil {
				m.workspaceError(err)
				return
			}
			m.workspaceStatus("")
			done()
		}})
	}()
}

func (m *Mod) previewWorkspaceFile(path string) {
	var p *workspacePreview
	m.workspaceJob(func(root *os.Root) error {
		var err error
		p, err = readWorkspacePreview(root, path)
		if errors.Is(err, os.ErrNotExist) {
			return appError("workspace.missing")
		}
		return err
	}, func() {
		w := m.workspace
		w.selected, w.preview, w.raw = p.info, p, false
		m.node("ws-info").SetText(workspaceDetails(p.info, host.SystemTimeZone()))
		if p.pixels != nil {
			m.showPreviewImage(p, p.info.Name())
		}
		if p.pixels == nil || p.text != "" {
			m.node("ws-text").SetText(p.text)
			if markdownFile(p.info.Name()) {
				node := m.node("ws-markdown")
				m.renderMarkdown(node, p.text)
				delete(m.messageText, node)
			}
			if p.renderErr != nil {
				m.workspaceError(p.renderErr)
			} else if p.text == "" {
				m.workspaceStatus(m.tr("workspace.blank"))
			}
		}
		m.renderWorkspace()
	})
	if htmlFile(path) {
		m.workspaceStatus(m.tr("workspace.webLoading"))
	}
}

func (m *Mod) workspaceClick(id string) {
	w := m.workspace
	if id != "" && w.ignoreClick == id {
		w.ignoreClick = ""
		return
	}
	if w.marked != nil && w.form == "" && !w.busy {
		m.workspaceSelectionClick(id)
		return
	}
	if w.busy {
		return
	}
	if w.menuTrigger != "" {
		m.closeWorkspaceMenu()
		switch id {
		case "ws-project-copy":
			m.projectManager(nil, &projectCopy{root: w.root, source: filepath.Join(w.dir, w.selected.Name()), info: w.selected})
		case "ws-export", "ws-download":
			m.exportWorkspace(id == "ws-download")
		case "ws-menu-pdf", "ws-menu-jpg":
			m.workspaceForm(strings.TrimPrefix(id, "ws-menu-"))
		case "ws-rename", "ws-copy", "ws-delete":
			m.workspaceForm(strings.TrimPrefix(id, "ws-"))
		}
		return
	}
	switch id {
	case "ws-fullscreen":
		if w.preview != nil && w.preview.html != "" && !w.raw && w.form == "" {
			w.fullscreen = !w.fullscreen
			m.renderWorkspace()
		}
	case "ws-zoom-in", "ws-zoom-out", "ws-zoom-fit":
		m.zoomWorkspaceImage(id)
	case "ws-back", "ws-cancel":
		m.workspaceBack()
	default:
		if w.attachment == nil {
			m.workspaceFileClick(id)
		}
	}
}

func (m *Mod) workspaceFileClick(id string) {
	w := m.workspace
	switch id {
	case "ws-view":
		next := m.settings
		next.WorkspaceList = !next.WorkspaceList
		if err := m.store.save(next); err != nil {
			m.workspaceError(err)
			return
		}
		m.settings = next
		m.filterWorkspace(w.query)
	case "ws-order":
		m.filesRecent = !m.filesRecent
		m.filterWorkspace(w.query)
	case "ws-refresh":
		m.browseWorkspace(w.dir)
	case "ws-reveal":
		m.revealWorkspace()
	case "ws-load":
		m.appendWorkspaceEntries()
	case "ws-import":
		m.importWorkspace()
	case "ws-options":
		m.openWorkspaceMenu(id)
	case "ws-toggle":
		w.raw = !w.raw
		m.renderWorkspace()
	case "ws-create", "ws-folder", "ws-edit", "ws-pdf", "ws-jpg", "ws-save-as":
		action := strings.TrimPrefix(id, "ws-")
		if action == "save-as" {
			action = "copy"
		}
		m.workspaceForm(action)
	case "ws-confirm":
		m.confirmWorkspace()
	default:
		more := strings.HasPrefix(id, "ws-more-")
		index, ok := w.rowIndex(id)
		if !ok {
			return
		}
		w.selected = w.entries[index]
		if more {
			m.openWorkspaceMenu(id)
			return
		}
		path := filepath.Join(w.dir, w.selected.Name())
		m.workspaceStatus("")
		if w.selected.IsDir() {
			m.browseWorkspace(path)
		} else {
			m.previewWorkspaceFile(path)
		}
	}
}

func (m *Mod) workspaceForm(action string) {
	w := m.workspace
	w.form = action
	m.workspaceStatus("")
	m.renderWorkspace()
	name, body, hint := "", "", m.tr("workspace.hint")
	confirm := m.node("ws-confirm")
	confirm.SetAttribute("class", "primary")
	confirm.SetText(m.tr("save"))
	m.node("ws-editor").SetHidden(action != "create" && action != "edit")
	m.node("ws-name-field").SetHidden(action == "edit")
	m.node("ws-question").SetHidden(action != "delete")
	m.node("ws-fields").SetHidden(action == "delete")
	m.node("ws-name-label").SetText(m.tr("workspace.name"))
	switch action {
	case "folder":
		m.node("ws-name-label").SetText(m.tr("workspace.folderName"))
	case "create":
		hint = m.tr("workspace.createHint")
	case "edit":
		body = w.preview.text
		hint = w.selected.Name()
	case "delete":
		m.renderDeleteConfirmation()
		confirm.SetAttribute("class", "primary danger")
		confirm.SetText(m.tr("delete"))
	case "rename":
		name = w.selected.Name()
	case "copy", "pdf", "jpg":
		original := w.selected.Name()
		ext := filepath.Ext(original)
		base := strings.TrimSuffix(original, ext)
		name = base + " " + m.tr("workspace.duplicate") + ext
		if action != "copy" {
			name = base + "." + action
			hint = m.tr("workspace." + action + "Hint")
		}
	}
	m.node("ws-hint").SetText(hint)
	// Hidden controls have no live field until the surface is synchronized.
	m.node("ws-editor").SetText(body)
	if err := m.context.Content().SyncHTML(); err != nil {
		m.workspaceError(err)
		return
	}
	m.setFormField("ws-name", name)
	m.setFormField("ws-editor", body)
}

func (m *Mod) confirmWorkspace() {
	w := m.workspace
	action, entry := w.form, w.selected
	if action == "delete" && w.marked != nil {
		m.deleteMarkedEntries()
		return
	}
	var source, dest string
	if entry != nil {
		source = filepath.Join(w.dir, entry.Name())
	}
	if action != "edit" && action != "delete" {
		name := m.controlValue("ws-name")
		name = strings.TrimSpace(name)
		if (action == "pdf" || action == "jpg") && name != "" {
			ext := strings.ToLower(filepath.Ext(name))
			if ext != "."+action && !(action == "jpg" && ext == ".jpeg") {
				name += "." + action
			}
		}
		var err error
		dest, err = workspaceTarget(w.dir, name)
		if err != nil {
			m.workspaceError(err)
			return
		}
	}
	body := m.controlValue("ws-editor")
	preview := w.preview
	dir := w.dir
	m.workspaceJob(func(root *os.Root) error {
		switch action {
		case "create":
			return replaceRootFile(root, dest, body, nil)
		case "edit":
			return replaceRootFile(root, source, body, entry)
		case "folder":
			return root.Mkdir(dest, 0700)
		case "rename", "delete":
			return changeWorkspaceEntry(root, source, dest, entry)
		case "copy":
			return copyWorkspaceFile(root, root, source, dest)
		case "pdf", "jpg":
			if preview == nil {
				var err error
				preview, err = readWorkspaceFile(root, source)
				if err != nil {
					return err
				}
				if !sameWorkspaceEntry(preview.info, entry) {
					return appError("workspace.changed")
				}
			}
			if action == "jpg" {
				return createWorkspaceFile(root, dest, func(out io.Writer) error { return workspaceSVGToJPG(out, preview.text) })
			}
			if preview.pixels != nil {
				return appError("workspace.noPreview")
			}
			return createWorkspaceFile(root, dest, func(out io.Writer) error { return markdownPDF(out, preview.text) })
		}
		return appError("workspace.invalid")
	}, func() {
		if dest != "" {
			dir = filepath.Dir(dest)
		}
		m.browseWorkspace(dir)
		if action == "delete" {
			m.workspaceStatus(m.tr("workspace.deleted"))
		} else {
			if dest == "" {
				dest = source
			}
			m.workspaceStatus(m.tr("workspace.saved", filepath.Base(dest)))
		}
	})
}
