package chat

import (
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

const workspaceLinkPrefix = "workspace-file-"

// One reply can mention a file many times as it streams. Only look up explicit
// references, and use successful file operations to recognize names in prose.
type workspaceLinks struct {
	m       *Mod
	checked map[string]string
	saved   map[string]string
}

func (l *workspaceLinks) lookup(name string) string {
	if name == "" || strings.TrimSpace(name) != name || strings.ContainsAny(name, "\n\r\x00") {
		return ""
	}
	if path, ok := l.checked[name]; ok {
		return path
	}
	if l.checked == nil {
		l.checked = make(map[string]string)
	}
	l.checked[name] = ""
	dir, err := l.m.workspaceDir()
	if err != nil {
		return ""
	}
	root, path, err := rootedPath([]string{dir}, filepath.FromSlash(name))
	if err != nil {
		return ""
	}
	defer root.Close()
	if clean, err := workspaceTarget(".", path); err != nil || clean != path {
		return ""
	}
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	l.checked[name] = path
	return path
}

func (l *workspaceLinks) remember(activity toolActivity) {
	if l == nil || activity.Status != toolComplete {
		return
	}
	// A tool can create a file mentioned earlier in this reply.
	clear(l.checked)
	key := activity.caption().Key
	if key == "tool.moveFile" || key == "tool.deleteFile" || key == "tool.patchFiles" {
		for name := range l.saved {
			if l.lookup(name) == "" {
				delete(l.saved, name)
			}
		}
	}
	// Older conversations have a separate caption for each operation.
	switch key {
	case "tool.patchFiles", "tool.createFile", "tool.writeFile", "tool.editFile", "tool.moveFile":
	default:
		return
	}
	for line := range strings.SplitSeq(activity.Output, "\n") {
		name, ok := strings.CutPrefix(line, fileSavedPrefix)
		if !ok {
			name, ok = strings.CutPrefix(line, fileMovedPrefix)
		}
		if !ok {
			continue
		}
		if path := l.lookup(name); path != "" {
			if l.saved == nil {
				l.saved = make(map[string]string)
			}
			l.saved[name] = path
		}
	}
}

func (l *workspaceLinks) link(node module.HTMLNode, path string) {
	if path == "" {
		return
	}
	l.m.workspaceLinkID++
	node.SetAttribute("id", workspaceLinkPrefix+strconv.FormatUint(l.m.workspaceLinkID, 10))
	node.SetAttribute("data-workspace-path", path)
	node.SetAttribute("role", "link")
	node.SetAttribute("tabindex", "0")
}

func (l *workspaceLinks) linkURL(node module.HTMLNode, u *url.URL) {
	if u.User != nil || u.Opaque != "" {
		return
	}
	switch u.Scheme {
	case "fs":
		if u.Host == "read" {
			if q, err := fsQuery(u); err == nil {
				l.link(node, l.lookup(q.Get("file")))
			}
		}
	case "":
		if u.Host == "" && u.Path != "" {
			l.link(node, l.lookup(u.Path))
		}
	}
}

// Don't link notes.md inside other/notes.md, mynotes.md or notes.md.bak.
func (l *workspaceLinks) nextSaved(text string) (int, string) {
	if l == nil {
		return 0, ""
	}
	pathByte := func(b byte) bool {
		return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' ||
			b == '/' || b == '\\' || b == '-' || b == '_'
	}
	at, name := len(text), ""
	for candidate := range l.saved {
		for start := 0; start <= at; {
			i := strings.Index(text[start:], candidate)
			if i < 0 {
				break
			}
			i += start
			end := i + len(candidate)
			start = end
			if i > 0 && (pathByte(text[i-1]) || text[i-1] == '.') ||
				end < len(text) && pathByte(text[end]) ||
				end+1 < len(text) && text[end] == '.' && pathByte(text[end+1]) {
				continue
			}
			if i < at || i == at && len(candidate) > len(name) {
				at, name = i, candidate
			}
			break
		}
	}
	return at, name
}

func (l *workspaceLinks) setText(templates, parent module.HTMLNode, text string) {
	at, name := l.nextSaved(text)
	if name == "" {
		setMessageText(templates, parent, text)
		return
	}
	parent.Clear()
	appendPart := func(tag, label, path string) {
		if label == "" {
			return
		}
		template, _ := templates.FindByID("md-" + tag)
		part := template.Clone()
		part.RemoveAttribute("id")
		l.link(part, path)
		setMessageText(templates, part, label)
		parent.Append(part)
	}
	for name != "" {
		appendPart("span", text[:at], "")
		appendPart("a", name, l.saved[name])
		text = text[at+len(name):]
		at, name = l.nextSaved(text)
	}
	appendPart("span", text, "")
}

// Onix emits HTML clicks for form controls. Inline text and images instead
// point to their focus owner, shared by all the lines of a wrapped link.
func (m *Mod) activateWorkspaceLink(event module.Input) bool {
	if m.selection != nil {
		return false
	}
	c := m.context.Content()
	var target htmlui.Focusable
	switch event.Event.Kind {
	case scene.InputEventTap:
		owner, ok := m.context.Get[htmlui.FocusOwner](event.Target)
		if !ok {
			return false
		}
		target, _ = c.Get[htmlui.Focusable](owner.Entity)
	case scene.InputEventKeyDown:
		if event.Event.Key != input.KeyEnter {
			return false
		}
		target, _ = c.Get[htmlui.Focusable](c.FocusedControl())
	default:
		return false
	}
	if !strings.HasPrefix(target.ID, workspaceLinkPrefix) {
		return false
	}
	m.openWorkspaceLink(target.ID)
	return true
}

func (m *Mod) openWorkspaceLink(id string) {
	if m.loadingDir || m.drawerPage != drawerClosed || m.picker != pickerClosed {
		return
	}
	c := m.context.Content()
	link, ok := c.HTMLNode(c.Root(), id)
	if !ok {
		return
	}
	name, _ := link.Attribute("data-workspace-path")
	path, err := workspaceTarget(".", name)
	if err != nil {
		return
	}
	m.clearSelection()
	m.setDrawerPage(drawerWorkspace)
	dir, err := m.workspaceDir()
	m.workspace = &workspaceView{root: dir, dir: filepath.Dir(path), fromChat: true}
	m.renderWorkspace()
	m.node("ws-title").SetText(filepath.Base(path))
	if err != nil {
		m.workspaceError(err)
		return
	}
	m.previewWorkspaceFile(path)
}
